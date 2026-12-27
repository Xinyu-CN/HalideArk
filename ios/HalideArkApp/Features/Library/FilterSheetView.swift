import SwiftUI

public struct FilterSheetView: View {
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dismiss) private var dismiss

    public let initialFilter: AssetSearchFilter
    private let folderPath: String?
    public let availableTags: [TagItem]
    public let uploadSources: [String]
    public let onApply: (AssetSearchFilter) -> Void

    @State private var keyword: String
    @State private var includeSubfolders: Bool
    @State private var mediaType: MediaType?
    @State private var uploadSource: String
    @State private var cameraModel: String
    @State private var lensModel: String
    @State private var focalMinText: String
    @State private var focalMaxText: String
    @State private var selectedTags: Set<String>

    public init(
        initialFilter: AssetSearchFilter,
        folderPath: String? = nil,
        availableTags: [TagItem],
        uploadSources: [String],
        onApply: @escaping (AssetSearchFilter) -> Void
    ) {
        self.initialFilter = initialFilter
        self.folderPath = folderPath
        self.availableTags = availableTags
        self.uploadSources = uploadSources
        self.onApply = onApply

        _keyword = State(initialValue: initialFilter.query ?? "")
        _includeSubfolders = State(initialValue: initialFilter.includeSubfolders)
        _mediaType = State(initialValue: initialFilter.mediaType)
        _uploadSource = State(initialValue: initialFilter.uploadSource ?? "")
        _cameraModel = State(initialValue: initialFilter.cameraModel ?? "")
        _lensModel = State(initialValue: initialFilter.lensModel ?? "")
        _focalMinText = State(initialValue: initialFilter.focalMin.map { Self.formatFocal($0) } ?? "")
        _focalMaxText = State(initialValue: initialFilter.focalMax.map { Self.formatFocal($0) } ?? "")
        _selectedTags = State(initialValue: Set(initialFilter.tags))
    }

    private static func formatFocal(_ value: Double) -> String {
        value.rounded() == value ? String(format: "%.0f", value) : String(value)
    }

    public var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.page(scheme)
                    .ignoresSafeArea()

                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        VStack(alignment: .leading, spacing: 12) {
                            Label(folderPath ?? "全部目录", systemImage: "folder")
                                .font(.caption.weight(.semibold))
                                .monospacedDigit()
                                .foregroundStyle(NoirPalette.muted(scheme))
                            Toggle("含子目录", isOn: $includeSubfolders)
                                .font(.subheadline)
                                .tint(NoirPalette.text(scheme))
                            TextField("搜索文件名、标题、器材", text: $keyword)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                .noirInputField()
                        }
                        .noirCard()
                        mediaTypeCard
                        uploadSourceCard
                        gearAndFocalCard
                        tagsCard
                    }
                    .padding(16)
                }
                .scrollDismissesKeyboard(.interactively)
            }
            .navigationTitle("多维交叉筛选")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .foregroundStyle(NoirPalette.text(scheme))
                }
            }
            .safeAreaInset(edge: .bottom) {
                bottomActionBar
            }
        }
    }

    private var mediaTypeCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("媒体类型")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            NoirFlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                NoirFilterPill(title: "全部", isSelected: mediaType == nil) {
                    mediaType = nil
                }
                ForEach(MediaType.allCases, id: \.self) { type in
                    NoirFilterPill(title: type.displayName, isSelected: mediaType == type) {
                        mediaType = type
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .noirCard()
    }

    private var uploadSourceCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("上传源 (upload_source)")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            if uploadSources.isEmpty {
                Text("暂无历史上传源记录")
                    .font(.caption)
                    .foregroundStyle(NoirPalette.muted(scheme))
            } else {
                NoirFlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                    NoirFilterPill(title: "全部来源", isSelected: uploadSource.isEmpty) {
                        uploadSource = ""
                    }
                    ForEach(uploadSources, id: \.self) { source in
                        NoirFilterPill(title: source, isSelected: uploadSource == source) {
                            uploadSource = (uploadSource == source) ? "" : source
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .noirCard()
    }

    private var gearAndFocalCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("机身、镜头与焦段")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            VStack(alignment: .leading, spacing: 6) {
                Text("相机型号")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                TextField("例如 iPhone 16 Pro / Leica Q3 / A7RV", text: $cameraModel)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .noirInputField()
            }

            VStack(alignment: .leading, spacing: 6) {
                Text("镜头型号")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                TextField("例如 FE 35mm F1.4 GM", text: $lensModel)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .noirInputField()
            }

            VStack(alignment: .leading, spacing: 6) {
                Text("焦距范围 (mm)")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))

                HStack(spacing: 10) {
                    TextField("最小 mm", text: $focalMinText)
                        .keyboardType(.decimalPad)
                        .monospacedDigit()
                        .noirInputField()

                    Text("-")
                        .font(.subheadline)
                        .foregroundStyle(NoirPalette.muted(scheme))

                    TextField("最大 mm", text: $focalMaxText)
                        .keyboardType(.decimalPad)
                        .monospacedDigit()
                        .noirInputField()
                }
                if let focalError {
                    NoirInlineErrorBanner(message: focalError)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .noirCard()
    }

    private func focalValue(_ text: String) -> Double? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return Double(trimmed.replacingOccurrences(of: ",", with: "."))
    }

    private var focalError: String? {
        for text in [focalMinText, focalMaxText] where !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            guard let value = focalValue(text), value.isFinite, value >= 0 else {
                return "焦距必须是非负数。"
            }
        }
        if let minimum = focalValue(focalMinText), let maximum = focalValue(focalMaxText), minimum > maximum {
            return "最小焦距不能大于最大焦距。"
        }
        return nil
    }

    private var tagsCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("标签多选")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.muted(scheme))
                Spacer()
                if !selectedTags.isEmpty {
                    Text("已选 \(selectedTags.count)")
                        .font(.caption2.weight(.medium))
                        .monospacedDigit()
                        .foregroundStyle(NoirPalette.text(scheme))
                }
            }

            if availableTags.isEmpty {
                Text("图库暂无可用标签")
                    .font(.caption)
                    .foregroundStyle(NoirPalette.muted(scheme))
            } else {
                NoirFlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                    ForEach(availableTags) { tag in
                        NoirFilterPill(
                            title: tag.name,
                            count: tag.assetCount,
                            isSelected: selectedTags.contains(tag.name)
                        ) {
                            if selectedTags.contains(tag.name) {
                                selectedTags.remove(tag.name)
                            } else {
                                selectedTags.insert(tag.name)
                            }
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .noirCard()
    }

    private var bottomActionBar: some View {
        HStack(spacing: 12) {
            Button("重置筛选") {
                keyword = ""
                includeSubfolders = true
                mediaType = nil
                uploadSource = ""
                cameraModel = ""
                lensModel = ""
                focalMinText = ""
                focalMaxText = ""
                selectedTags = []
            }
            .buttonStyle(NoirSecondaryButtonStyle())

            Button {
                applyAndDismiss()
            } label: {
                Text("应用筛选")
                    .frame(maxWidth: .infinity)
            }
            .buttonStyle(NoirPrimaryButtonStyle())
            .disabled(focalError != nil)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
        .background(NoirPalette.surface(scheme))
        .overlay(alignment: .top) {
            Rectangle()
                .fill(NoirPalette.border(scheme))
                .frame(height: 1)
        }
    }

    private func applyAndDismiss() {
        var next = initialFilter
        let cleanQuery = keyword.trimmingCharacters(in: .whitespacesAndNewlines)
        next.query = cleanQuery.isEmpty ? nil : cleanQuery
        next.includeSubfolders = includeSubfolders
        next.mediaType = mediaType
        let cleanSource = uploadSource.trimmingCharacters(in: .whitespacesAndNewlines)
        next.uploadSource = cleanSource.isEmpty ? nil : cleanSource
        let cleanCamera = cameraModel.trimmingCharacters(in: .whitespacesAndNewlines)
        next.cameraModel = cleanCamera.isEmpty ? nil : cleanCamera
        let cleanLens = lensModel.trimmingCharacters(in: .whitespacesAndNewlines)
        next.lensModel = cleanLens.isEmpty ? nil : cleanLens
        next.focalMin = focalValue(focalMinText)
        next.focalMax = focalValue(focalMaxText)
        next.tags = selectedTags.sorted()
        next.page = 1
        onApply(next)
        dismiss()
    }
}
