import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

public enum ShareTargetContext: Sendable, Equatable, Identifiable {
    case assets(ids: [String], suggestedTitle: String)
    case folder(id: String, name: String, displayPath: String)
    case album(id: String, title: String)

    public var id: String {
        switch self {
        case .assets(let ids, _): return "assets_\(ids.joined(separator: ","))"
        case .folder(let id, _, _): return "folder_\(id)"
        case .album(let id, _): return "album_\(id)"
        }
    }

    public var sourceType: ShareSourceType {
        switch self {
        case .assets: return .assets
        case .folder: return .folder
        case .album: return .album
        }
    }

    public var defaultTitle: String {
        switch self {
        case .assets(let ids, let suggested):
            return suggested.isEmpty ? "精选分享 (\(ids.count) 项)" : suggested
        case .folder(_, let name, _):
            return "目录分享 - \(name)"
        case .album(_, let title):
            return "相册分享 - \(title)"
        }
    }
}

public struct ShareConfigSheetView: View {
    public enum ExpiryOption: String, CaseIterable, Identifiable {
        case hours24
        case days7
        case days30
        case never

        public var id: String { rawValue }

        public var label: String {
            switch self {
            case .hours24: return "24 小时"
            case .days7: return "7 天"
            case .days30: return "30 天"
            case .never: return "永不过期"
            }
        }

        public func resolveDate() -> Date? {
            let now = Date()
            switch self {
            case .hours24: return now.addingTimeInterval(24 * 3600)
            case .days7: return now.addingTimeInterval(7 * 24 * 3600)
            case .days30: return now.addingTimeInterval(30 * 24 * 3600)
            case .never: return nil
            }
        }
    }

    @Environment(\.colorScheme) private var scheme
    @Environment(\.dismiss) private var dismiss

    public let target: ShareTargetContext
    public let dependencies: AppDependencies
    public let serverURLString: String
    public var onCreated: ((ShareLinkItem) -> Void)?

    @State private var title: String
    @State private var remark: String = ""
    @State private var folderMode: ShareFolderMode = .dynamic
    @State private var password: String = ""
    @State private var expiry: ExpiryOption = .days7
    @State private var maxViewsText: String = ""
    @State private var enableVisibleWatermark: Bool = true
    @State private var watermarkText: String = ""
    @State private var enableBlindWatermark: Bool = true
    @State private var allowOriginal: Bool = false
    @State private var allowDownload: Bool = true

    @State private var isSubmitting = false
    @State private var errorMessage: String?
    @State private var createdShare: ShareLinkItem?
    @State private var resolvedShareURL: URL?
    @State private var copiedFeedback = false

    public init(
        target: ShareTargetContext,
        dependencies: AppDependencies,
        serverURLString: String,
        onCreated: ((ShareLinkItem) -> Void)? = nil
    ) {
        self.target = target
        self.dependencies = dependencies
        self.serverURLString = serverURLString
        self.onCreated = onCreated
        _title = State(initialValue: target.defaultTitle)
    }

    public var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.page(scheme)
                    .ignoresSafeArea()

                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        if let createdShare, let shareURL = resolvedShareURL {
                            createdShareView(share: createdShare, shareURL: shareURL)
                        } else {
                            formContent
                        }
                    }
                    .padding(16)
                }
                .scrollDismissesKeyboard(.interactively)
            }
            .navigationTitle(createdShare == nil ? "创建私密分享" : "分享已生成")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(createdShare == nil ? "取消" : "完成") {
                        dismiss()
                    }
                    .foregroundStyle(NoirPalette.text(scheme))
                }
            }
        }
    }

    @ViewBuilder
    private var formContent: some View {
        targetSummaryCard

        if case .folder = target {
            VStack(alignment: .leading, spacing: 10) {
                Text("目录同步模式")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.muted(scheme))

                Picker("目录同步模式", selection: $folderMode) {
                    Text("动态跟随新增 (DYNAMIC)").tag(ShareFolderMode.dynamic)
                    Text("当前静态快照 (SNAPSHOT)").tag(ShareFolderMode.snapshot)
                }
                .pickerStyle(.segmented)

                Text(folderMode == .dynamic ? "后续上传至该目录的新素材将自动纳入此分享链接。" : "仅锁定当前时刻目录内已有素材，后续新增不可见。")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
            }
            .noirCard()
        }

        VStack(alignment: .leading, spacing: 12) {
            Text("基础信息")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            VStack(alignment: .leading, spacing: 6) {
                Text("分享标题")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                TextField("输入标题", text: $title)
                    .noirInputField()
            }

            VStack(alignment: .leading, spacing: 6) {
                Text("接收方备注 (用于水印溯源核对)")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                TextField("例如：客户 A 选片 / 杂志编辑审片", text: $remark)
                    .noirInputField()
            }
        }
        .noirCard()

        VStack(alignment: .leading, spacing: 12) {
            Text("访问控制")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            VStack(alignment: .leading, spacing: 6) {
                Text("访问密码 (留空则无需密码)")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                SecureField("可选访问口令", text: $password)
                    .noirInputField()
            }

            VStack(alignment: .leading, spacing: 6) {
                Text("有效期")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                Picker("有效期", selection: $expiry) {
                    ForEach(ExpiryOption.allCases) { option in
                        Text(option.label)
                            .monospacedDigit()
                            .tag(option)
                    }
                }
                .pickerStyle(.segmented)
            }

            VStack(alignment: .leading, spacing: 6) {
                Text("最大访问次数 (留空不限制)")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                TextField("例如 50", text: $maxViewsText)
                    .keyboardType(.numberPad)
                    .monospacedDigit()
                    .noirInputField()
            }
        }
        .noirCard()

        VStack(alignment: .leading, spacing: 14) {
            Text("水印与原片输出权限")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            Toggle(isOn: $enableVisibleWatermark) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("开启明水印")
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(NoirPalette.text(scheme))
                    Text("在分享预览图上叠加可见文字水印")
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
            }
            .tint(NoirPalette.text(scheme))

            if enableVisibleWatermark {
                TextField("自定义明水印文案 (留空使用默认)", text: $watermarkText)
                    .noirInputField()
            }

            Divider()
                .overlay(NoirPalette.border(scheme))

            Toggle(isOn: $enableBlindWatermark) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("开启 DWT-DCT 频域暗水印")
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(NoirPalette.text(scheme))
                    Text("动态合成不可见频域识别码，支持事后二次截屏溯源")
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
            }
            .tint(NoirPalette.text(scheme))

            Divider()
                .overlay(NoirPalette.border(scheme))

            VStack(alignment: .leading, spacing: 8) {
                Text("图像交付级别")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))

                Picker("图像交付级别", selection: $allowOriginal) {
                    Text("仅压缩水印图").tag(false)
                    Text("允许查看/下载无损原片").tag(true)
                }
                .pickerStyle(.segmented)
            }

            Toggle(isOn: $allowDownload) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("允许下载")
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(NoirPalette.text(scheme))
                    Text("关闭后仅允许在线浏览")
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
            }
            .tint(NoirPalette.text(scheme))
        }
        .noirCard()

        if let errorMessage {
            NoirInlineErrorBanner(message: errorMessage)
        }

        Button {
            Task { await submitShare() }
        } label: {
            HStack(spacing: 8) {
                if isSubmitting {
                    ProgressView()
                        .controlSize(.small)
                        .tint(NoirPalette.primaryButtonFg(scheme))
                }
                Text(isSubmitting ? "正在生成分享链接" : "生成分享链接")
            }
            .frame(maxWidth: .infinity)
        }
        .buttonStyle(NoirPrimaryButtonStyle())
        .disabled(isSubmitting || title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
    }

    private var targetSummaryCard: some View {
        HStack(spacing: 12) {
            Image(systemName: summaryIcon)
                .font(.title3)
                .foregroundStyle(NoirPalette.text(scheme))

            VStack(alignment: .leading, spacing: 3) {
                Text(summaryHeading)
                    .font(.subheadline.weight(.semibold))
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.text(scheme))
                Text(summaryDetail)
                    .font(.caption)
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.muted(scheme))
                    .lineLimit(2)
            }

            Spacer()
        }
        .noirCard()
    }

    private var summaryIcon: String {
        switch target {
        case .assets: return "photo.on.rectangle"
        case .folder: return "folder"
        case .album: return "rectangle.stack"
        }
    }

    private var summaryHeading: String {
        switch target {
        case .assets(let ids, _): return "分享 \(ids.count) 项素材"
        case .folder(_, let name, _): return "分享目录：\(name)"
        case .album(_, let title): return "分享相册：\(title)"
        }
    }

    private var summaryDetail: String {
        switch target {
        case .assets: return "类型: ASSETS"
        case .folder(_, _, let displayPath): return "路径: \(displayPath)"
        case .album: return "类型: ALBUM"
        }
    }

    private func createdShareView(share: ShareLinkItem, shareURL: URL) -> some View {
        VStack(alignment: .leading, spacing: 16) {
            VStack(alignment: .leading, spacing: 12) {
                HStack {
                    NoirMonoBadge("溯源编号")
                    Spacer()
                    Text(HalideFormat.dateTime(share.createdAt))
                        .font(.caption2)
                        .monospacedDigit()
                        .foregroundStyle(NoirPalette.muted(scheme))
                }

                Text(share.shareCode)
                    .font(.title2.weight(.bold).monospaced())
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.text(scheme))
                    .textSelection(.enabled)

                VStack(alignment: .leading, spacing: 6) {
                    Text("分享链接")
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                    Text(shareURL.absoluteString)
                        .monospacedDigit()
                        .font(.footnote.monospaced())
                        .foregroundStyle(NoirPalette.text(scheme))
                        .textSelection(.enabled)
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(NoirPalette.surface(scheme))
                        .clipShape(.rect(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(NoirPalette.border(scheme), lineWidth: 1)
                        )
                }

                NoirFlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                    NoirMonoBadge(share.enableBlindWatermark ? "频域暗水印: 开启" : "频域暗水印: 关闭")
                    NoirMonoBadge(share.allowOriginal ? "原片权限: 允许" : "原片权限: 仅水印预览")
                    if let expiresAt = share.expiresAt {
                        NoirMonoBadge("截止: \(HalideFormat.dateTime(expiresAt))")
                    } else {
                        NoirMonoBadge("有效期: 永久")
                    }
                    if let maxViews = share.maxViews {
                        NoirMonoBadge("限次: \(maxViews)")
                    }
                }
            }
            .noirCard(padding: 16)

            HStack(spacing: 12) {
                Button {
                    #if canImport(UIKit)
                    UIPasteboard.general.string = shareURL.absoluteString
                    #endif
                    copiedFeedback = true
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: copiedFeedback ? "checkmark" : "doc.on.doc")
                        Text(copiedFeedback ? "已复制链接" : "复制链接")
                    }
                    .frame(maxWidth: .infinity)
                }
                .buttonStyle(NoirSecondaryButtonStyle())

                ShareLink(item: shareURL) {
                    HStack(spacing: 6) {
                        Image(systemName: "square.and.arrow.up")
                        Text("系统分享")
                    }
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(NoirPalette.primaryButtonFg(scheme))
                    .padding(.horizontal, 16)
                    .padding(.vertical, 11)
                    .frame(maxWidth: .infinity)
                    .background(NoirPalette.primaryButtonBg(scheme))
                    .clipShape(.rect(cornerRadius: 12, style: .continuous))
                }
            }
        }
    }

    private func submitShare() async {
        errorMessage = nil
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedTitle.isEmpty else {
            errorMessage = "请输入分享标题。"
            return
        }

        let trimmedMax = maxViewsText.trimmingCharacters(in: .whitespacesAndNewlines)
        var parsedMaxViews: Int?
        if !trimmedMax.isEmpty {
            guard let val = Int(trimmedMax), val > 0 else {
                errorMessage = "最大访问次数必须为正整数。"
                return
            }
            parsedMaxViews = val
        }

        let cleanPassword = password.trimmingCharacters(in: .whitespacesAndNewlines)
        let input: ShareCreateInput
        switch target {
        case .assets(let ids, _):
            input = ShareCreateInput(
                title: trimmedTitle,
                remark: remark.trimmingCharacters(in: .whitespacesAndNewlines),
                sourceType: .assets,
                assetIDs: ids,
                password: cleanPassword.isEmpty ? nil : cleanPassword,
                expiresAt: expiry.resolveDate(),
                maxViews: parsedMaxViews,
                enableVisibleWatermark: enableVisibleWatermark,
                watermarkText: watermarkText.trimmingCharacters(in: .whitespacesAndNewlines),
                enableBlindWatermark: enableBlindWatermark,
                allowOriginal: allowOriginal,
                allowDownload: allowDownload
            )
        case .folder(let id, _, _):
            input = ShareCreateInput(
                title: trimmedTitle,
                remark: remark.trimmingCharacters(in: .whitespacesAndNewlines),
                sourceType: .folder,
                folderID: id,
                folderMode: folderMode,
                password: cleanPassword.isEmpty ? nil : cleanPassword,
                expiresAt: expiry.resolveDate(),
                maxViews: parsedMaxViews,
                enableVisibleWatermark: enableVisibleWatermark,
                watermarkText: watermarkText.trimmingCharacters(in: .whitespacesAndNewlines),
                enableBlindWatermark: enableBlindWatermark,
                allowOriginal: allowOriginal,
                allowDownload: allowDownload
            )
        case .album(let id, _):
            input = ShareCreateInput(
                title: trimmedTitle,
                remark: remark.trimmingCharacters(in: .whitespacesAndNewlines),
                sourceType: .album,
                albumID: id,
                password: cleanPassword.isEmpty ? nil : cleanPassword,
                expiresAt: expiry.resolveDate(),
                maxViews: parsedMaxViews,
                enableVisibleWatermark: enableVisibleWatermark,
                watermarkText: watermarkText.trimmingCharacters(in: .whitespacesAndNewlines),
                enableBlindWatermark: enableBlindWatermark,
                allowOriginal: allowOriginal,
                allowDownload: allowDownload
            )
        }

        isSubmitting = true
        defer { isSubmitting = false }

        do {
            guard let base = await dependencies.api.currentServerURL() ?? URL(string: serverURLString),
                  base.host() != nil else {
                errorMessage = HalideAPIError.invalidBaseURL.localizedDescription
                return
            }
            let share = try await dependencies.api.createShare(input)
            resolvedShareURL = base.appending(path: "s").appending(component: share.token)
            createdShare = share
            onCreated?(share)
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
