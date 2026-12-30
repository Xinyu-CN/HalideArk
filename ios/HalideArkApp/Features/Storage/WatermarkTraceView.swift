import PhotosUI
import SwiftUI
import UniformTypeIdentifiers
#if canImport(UIKit)
import UIKit
#endif

public struct WatermarkTraceView: View {
    @Environment(\.colorScheme) private var scheme

    public let dependencies: AppDependencies

    @State private var selectedPhoto: PhotosPickerItem?
    @State private var rawImageData: Data?
    @State private var filename: String = ""
    @State private var previewImage: PlatformImage?

    @State private var isLoadingFile = false
    @State private var isExtracting = false
    @State private var result: WatermarkTraceResponse?
    @State private var errorMessage: String?

    public init(dependencies: AppDependencies) {
        self.dependencies = dependencies
    }

    public var body: some View {
        ZStack {
            NoirPalette.page(scheme)
                .ignoresSafeArea()

            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    pickerCard

                    if let errorMessage {
                        NoirInlineErrorBanner(message: errorMessage)
                    }

                    if let result {
                        resultSection(result)
                    }
                }
                .padding(14)
            }
        }
        .navigationTitle("随身盲水印溯源")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: selectedPhoto) {
            guard let item = selectedPhoto else { return }
            await loadPickedImageBytes(item)
            selectedPhoto = nil
        }
    }

    private var pickerCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("选择疑似外泄图片")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            Text("直接读取图片原始字节提交服务端进行 DWT-DCT 频域解码与 RS 纠错提取，不经过二次压缩重编码。")
                .font(.caption)
                .foregroundStyle(NoirPalette.muted(scheme))

            let loading = isLoadingFile
            let spinnerColor = NoirPalette.text(scheme)
            let pickerTitle = rawImageData == nil ? "从相册选取待检图片" : "重新选取图片"
            PhotosPicker(
                selection: $selectedPhoto,
                matching: .images,
                preferredItemEncoding: .current,
                photoLibrary: .shared()
            ) {
                HStack(spacing: 8) {
                    if loading {
                        ProgressView()
                            .controlSize(.small)
                            .tint(spinnerColor)
                    } else {
                        Image(systemName: "photo.badge.magnifyingglass")
                    }
                    Text(pickerTitle)
                }
                .frame(maxWidth: .infinity)
            }
            .buttonStyle(NoirSecondaryButtonStyle())
            .disabled(isLoadingFile || isExtracting)

            if let rawImageData {
                HStack(spacing: 12) {
                    if let previewImage {
                        platformSwiftUIImage(previewImage)
                            .resizable()
                            .scaledToFill()
                            .frame(width: 64, height: 64)
                            .clipShape(.rect(cornerRadius: 12, style: .continuous))
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .stroke(NoirPalette.border(scheme), lineWidth: 1)
                            )
                    }

                    VStack(alignment: .leading, spacing: 4) {
                        Text(filename)
                            .monospacedDigit()
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(NoirPalette.text(scheme))
                            .lineLimit(1)
                        Text(HalideFormat.bytes(Int64(rawImageData.count)))
                            .font(.caption)
                            .monospacedDigit()
                            .foregroundStyle(NoirPalette.muted(scheme))
                    }

                    Spacer()
                }
                .padding(10)
                .background(NoirPalette.surface(scheme))
                .clipShape(.rect(cornerRadius: 12, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .stroke(NoirPalette.border(scheme), lineWidth: 1)
                )

                Button {
                    Task { await runExtract() }
                } label: {
                    HStack(spacing: 8) {
                        if isExtracting {
                            ProgressView()
                                .controlSize(.small)
                                .tint(NoirPalette.primaryButtonFg(scheme))
                        } else {
                            Image(systemName: "waveform.and.magnifyingglass")
                        }
                        Text(isExtracting ? "正在频域解码溯源" : "开始盲水印溯源")
                    }
                    .frame(maxWidth: .infinity)
                }
                .buttonStyle(NoirPrimaryButtonStyle())
                .disabled(isLoadingFile || isExtracting)
            }
        }
        .noirCard()
    }

    @ViewBuilder
    private func resultSection(_ res: WatermarkTraceResponse) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                NoirMonoBadge(res.found ? "命中频域盲水印" : "未检测到盲水印")
                Spacer()
                Text(res.method)
                    .monospacedDigit()
                    .font(.caption2.monospaced())
                    .foregroundStyle(NoirPalette.muted(scheme))
            }

            if let shareCode = res.shareCode, !shareCode.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Text("解码溯源编号 (Share Code)")
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                    Text(shareCode)
                        .font(.title2.weight(.bold).monospaced())
                        .monospacedDigit()
                        .foregroundStyle(NoirPalette.text(scheme))
                        .textSelection(.enabled)
                }
            }

            HStack(spacing: 10) {
                traceMetricBox(
                    label: "置信度",
                    value: String(format: "%.1f%%", res.confidence * 100.0)
                )
                traceMetricBox(
                    label: "RS 纠错符号",
                    value: "\(res.correctedSymbols)"
                )
                if let scale = res.scale {
                    traceMetricBox(
                        label: "缩放比",
                        value: String(format: "%.2fx", scale)
                    )
                }
            }

            if let ox = res.offsetX, let oy = res.offsetY {
                Text("同步偏移校正: X \(ox) px, Y \(oy) px")
                    .font(.caption2)
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.muted(scheme))
            }
        }
        .noirCard()

        if let share = res.shareLink {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text("关联分享记录")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(NoirPalette.muted(scheme))
                    Spacer()
                    NoirMonoBadge(shareStatus(share))
                }

                traceDetailRow(label: "分享标题", value: share.title)
                if !share.remark.isEmpty {
                    traceDetailRow(label: "接收方备注", value: share.remark)
                }
                traceDetailRow(label: "创建时间", value: HalideFormat.dateTime(share.createdAt))
                traceDetailRow(
                    label: "访问统计",
                    value: share.maxViews.map { "\(share.viewCount) / \($0) 次" } ?? "\(share.viewCount) 次"
                )
                if let folderPath = share.folderPath, !folderPath.isEmpty {
                    traceDetailRow(label: "目录路径", value: folderPath)
                }
            }
            .noirCard()
        }

        if let logs = res.accessLogs, !logs.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text("分享访问审计日志")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(NoirPalette.muted(scheme))
                    Spacer()
                    Text("\(logs.count) 条")
                        .font(.caption2)
                        .monospacedDigit()
                        .foregroundStyle(NoirPalette.muted(scheme))
                }

                VStack(spacing: 8) {
                    ForEach(logs) { log in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                NoirMonoBadge(log.action)
                                Text(log.ipAddress)
                                    .font(.caption.weight(.medium).monospaced())
                                    .monospacedDigit()
                                    .foregroundStyle(NoirPalette.text(scheme))
                                Spacer()
                                Text(HalideFormat.dateTime(log.createdAt))
                                    .font(.caption2)
                                    .monospacedDigit()
                                    .foregroundStyle(NoirPalette.muted(scheme))
                            }

                            if !log.userAgent.isEmpty {
                                Text(log.userAgent)
                                    .monospacedDigit()
                                    .font(.caption2)
                                    .foregroundStyle(NoirPalette.muted(scheme))
                                    .lineLimit(2)
                            }
                        }
                        .padding(10)
                        .background(NoirPalette.surface(scheme))
                        .clipShape(.rect(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(NoirPalette.border(scheme), lineWidth: 1)
                        )
                    }
                }
            }
            .noirCard()
        }
    }

    private func shareStatus(_ share: ShareLinkItem) -> String {
        if share.isRevoked { return "已撤销" }
        if let expiry = share.expiresAt, expiry <= Date() { return "已过期" }
        if let limit = share.maxViews, share.viewCount >= limit { return "已达访问上限" }
        return "生效中"
    }

    private func traceMetricBox(label: String, value: String) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label)
                .font(.caption2)
                .foregroundStyle(NoirPalette.muted(scheme))
            Text(value)
                .font(.subheadline.weight(.semibold))
                .monospacedDigit()
                .foregroundStyle(NoirPalette.text(scheme))
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(10)
        .background(NoirPalette.surface(scheme))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.border(scheme), lineWidth: 1)
        )
    }

    private func traceDetailRow(label: String, value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(label)
                .font(.caption)
                .foregroundStyle(NoirPalette.muted(scheme))
            Spacer()
            Text(value)
                .font(.caption.weight(.medium))
                .monospacedDigit()
                .foregroundStyle(NoirPalette.text(scheme))
                .multilineTextAlignment(.trailing)
        }
    }

    private func loadPickedImageBytes(_ item: PhotosPickerItem) async {
        isLoadingFile = true
        rawImageData = nil
        previewImage = nil
        filename = ""
        errorMessage = nil
        result = nil
        defer { isLoadingFile = false }

        do {
            guard let data = try await item.loadTransferable(type: Data.self), !data.isEmpty else {
                errorMessage = "无法读取所选图片的原始字节。"
                return
            }
            try Task.checkCancellation()
            let ext = item.supportedContentTypes.compactMap(\.preferredFilenameExtension).first ?? "jpg"
            rawImageData = data
            filename = "trace_\(UUID().uuidString.prefix(8)).\(ext)"
            previewImage = await DownsampledImageDecoder.decode(data: data, maxPixelSize: 256)
        } catch {
            if !Task.isCancelled { errorMessage = error.localizedDescription }
        }
    }

    private func runExtract() async {
        guard let rawImageData else { return }
        isExtracting = true
        result = nil
        errorMessage = nil
        defer { isExtracting = false }

        do {
            result = try await dependencies.api.extractWatermark(
                imageData: rawImageData,
                filename: filename.isEmpty ? "suspect.jpg" : filename
            )
        } catch {
            if !Task.isCancelled { errorMessage = error.localizedDescription }
        }
    }

    private func platformSwiftUIImage(_ image: PlatformImage) -> Image {
        #if canImport(UIKit)
        Image(uiImage: image)
        #elseif canImport(AppKit)
        Image(nsImage: image)
        #endif
    }
}
