import Observation
import SwiftUI

@MainActor
@Observable
final class StorageTabViewModel {
    private let dependencies: AppDependencies

    var endpoints: [StorageEndpoint] = []
    var anomalies: [AssetReplica] = []
    var scrubJobs: [ScrubJob] = []

    var testingEndpointIDs: Set<String> = []
    var testResults: [String: StorageTestResult] = [:]

    var selectedEndpointFilterID: String? = nil
    var deepSampleRate: Double = 0.25
    var runningScrub: ScrubJobType?

    var healingReplicaIDs: Set<String> = []
    var isHealingAll = false

    var isLoading = false
    var hasLoaded = false
    private var requestID = UUID()

    var hasActiveJobs: Bool {
        scrubJobs.contains { $0.status == .pending || $0.status == .running }
    }

    var errorMessage: String?

    init(dependencies: AppDependencies) {
        self.dependencies = dependencies
    }

    func loadAll() async {
        let id = UUID()
        requestID = id
        isLoading = true
        errorMessage = nil
        defer {
            if requestID == id { isLoading = false }
        }

        do {
            async let endpointsReq = dependencies.api.fetchStorageEndpoints()
            async let anomaliesReq = dependencies.api.fetchAnomalies()
            async let jobsReq = dependencies.api.fetchScrubJobs()

            let snapshot = try await (endpointsReq, anomaliesReq, jobsReq)
            guard requestID == id, !Task.isCancelled else { return }
            (endpoints, anomalies, scrubJobs) = snapshot
            if !endpoints.contains(where: { $0.id == selectedEndpointFilterID }) {
                selectedEndpointFilterID = nil
            }
            hasLoaded = true
        } catch {
            guard requestID == id, !Task.isCancelled else { return }
            errorMessage = error.localizedDescription
        }
    }

    func testEndpoint(id: String) async {
        guard testingEndpointIDs.insert(id).inserted else { return }
        testResults[id] = nil
        defer { testingEndpointIDs.remove(id) }

        do {
            let result = try await dependencies.api.testStorageEndpoint(id: id)
            testResults[id] = result
            if let refreshed = try? await dependencies.api.fetchStorageEndpoints() {
                endpoints = refreshed
            }
        } catch {
            testResults[id] = StorageTestResult(ok: false, latencyMS: 0, message: error.localizedDescription)
        }
    }

    func triggerScrub(jobType: ScrubJobType) async -> ScrubJob? {
        guard runningScrub == nil else { return nil }
        runningScrub = jobType
        errorMessage = nil
        defer { runningScrub = nil }

        do {
            let rate = jobType == .deepBlake3 ? deepSampleRate : 1.0
            let job = try await dependencies.api.triggerScrub(
                jobType: jobType,
                endpointID: selectedEndpointFilterID,
                sampleRate: rate
            )
            await loadAll()
            return job
        } catch {
            errorMessage = error.localizedDescription
            return nil
        }
    }

    func healReplica(_ replica: AssetReplica) async -> Bool {
        guard !isHealingAll, healingReplicaIDs.insert(replica.id).inserted else { return false }
        errorMessage = nil
        defer { healingReplicaIDs.remove(replica.id) }

        do {
            _ = try await dependencies.api.triggerHeal(replicaIDs: [replica.id], endpointID: nil)
            await loadAll()
            return true
        } catch {
            errorMessage = error.localizedDescription
            return false
        }
    }

    func healAllAnomalies() async -> Bool {
        guard !anomalies.isEmpty, healingReplicaIDs.isEmpty, !isHealingAll else { return false }
        isHealingAll = true
        errorMessage = nil
        defer { isHealingAll = false }

        do {
            _ = try await dependencies.api.triggerHeal(replicaIDs: nil, endpointID: nil)
            await loadAll()
            return true
        } catch {
            errorMessage = error.localizedDescription
            return false
        }
    }
}

public struct StorageTabView: View {
    @Bindable var session: AppSessionViewModel
    let user: AdminUser

    @Environment(\.colorScheme) private var scheme
    @State private var viewModel: StorageTabViewModel
    @State private var showSettingsSheet = false

    private let sampleRates: [Double] = [0.10, 0.25, 0.50, 1.0]

    public init(session: AppSessionViewModel, user: AdminUser) {
        self.session = session
        self.user = user
        _viewModel = State(initialValue: StorageTabViewModel(dependencies: session.dependencies))
    }

    public var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.page(scheme)
                    .ignoresSafeArea()

                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        if let errorMessage = viewModel.errorMessage {
                            NoirInlineErrorBanner(message: errorMessage)
                        }

                        if viewModel.hasLoaded || viewModel.isLoading {
                            endpointsSection
                        }
                        if viewModel.hasLoaded {
                            scrubControlsSection
                            anomaliesSection
                        }
                        watermarkTraceLinkCard
                        if viewModel.hasLoaded {
                            scrubHistorySection
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                }
                .refreshable {
                    await viewModel.loadAll()
                }
            }
            .navigationTitle("存储与巡检")
            .navigationBarTitleDisplayMode(.large)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button {
                        showSettingsSheet = true
                    } label: {
                        Image(systemName: "gearshape")
                            .foregroundStyle(NoirPalette.text(scheme))
                            .accessibilityLabel("设置")
                    }
                }
            }
            .sheet(isPresented: $showSettingsSheet) {
                SettingsSheetView(session: session, user: user)
                    .preferredColorScheme(session.appearance.colorScheme)
                    .monospacedDigit()
            }
        }
        .task {
            await viewModel.loadAll()
        }
        .task(id: viewModel.hasActiveJobs) {
            while viewModel.hasActiveJobs && !Task.isCancelled {
                do {
                    try await Task.sleep(for: .seconds(5))
                } catch {
                    break
                }
                if !viewModel.isLoading { await viewModel.loadAll() }
                if viewModel.errorMessage != nil { break }
            }
        }
    }

    // MARK: - 1. Storage Endpoint Cards

    private var endpointsSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("多存储节点状态")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.muted(scheme))
                Spacer()
                Text("\(viewModel.endpoints.count) 个存储池")
                    .font(.caption2)
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.muted(scheme))
            }

            if viewModel.isLoading && viewModel.endpoints.isEmpty {
                ProgressView()
                    .tint(NoirPalette.text(scheme))
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 24)
            } else if viewModel.endpoints.isEmpty {
                NoirEmptyStateView(
                    systemImage: "externaldrive",
                    title: "暂无存储节点",
                    subtitle: "请先在服务端配置 Local / S3 / Alist 存储池。"
                )
            } else {
                VStack(spacing: 10) {
                    ForEach(viewModel.endpoints) { endpoint in
                        endpointCard(endpoint)
                    }
                }
            }
        }
    }

    private func endpointCard(_ ep: StorageEndpoint) -> some View {
        let isTesting = viewModel.testingEndpointIDs.contains(ep.id)
        let testResult = viewModel.testResults[ep.id]

        return VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .center, spacing: 8) {
                Circle()
                    .fill(NoirPalette.endpointHealthColor(for: ep.status, scheme: scheme))
                    .frame(width: 8, height: 8)

                Text(ep.name)
                    .monospacedDigit()
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(NoirPalette.text(scheme))
                    .lineLimit(1)

                NoirMonoBadge(ep.driverType.rawValue.uppercased())

                if ep.isPublicEdge {
                    NoirMonoBadge("Public Edge")
                }

                Spacer()
            }

            HStack(spacing: 14) {
                metricInline(label: "副本", value: ep.replicaCount.map(String.init) ?? "-")
                metricInline(label: "异常", value: ep.anomalyCount.map(String.init) ?? "-")
                metricInline(label: "状态", value: ep.status.rawValue)
                Spacer()
            }

            if let lastError = ep.lastError, !lastError.isEmpty {
                Text(lastError)
                    .monospacedDigit()
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.text(scheme))
                    .lineLimit(2)
            }

            HStack(spacing: 10) {
                Button {
                    Task { await viewModel.testEndpoint(id: ep.id) }
                } label: {
                    HStack(spacing: 6) {
                        if isTesting {
                            ProgressView()
                                .controlSize(.small)
                                .tint(NoirPalette.text(scheme))
                        } else {
                            Image(systemName: "bolt.horizontal")
                                .font(.caption)
                        }
                        Text("连通性测试")
                    }
                }
                .buttonStyle(NoirSecondaryButtonStyle())
                .disabled(isTesting)

                if let testResult {
                    HStack(spacing: 6) {
                        Circle()
                            .fill(testResult.ok ? NoirPalette.statusHealthy : NoirPalette.statusAnomaly)
                            .frame(width: 6, height: 6)
                        VStack(alignment: .leading, spacing: 3) {
                            Text(testResult.ok ? "正常" : "连通失败")
                                .font(.caption.weight(.medium))
                            if testResult.ok || testResult.latencyMS > 0 {
                                Text("\(testResult.latencyMS) ms")
                                    .font(.caption)
                                    .monospacedDigit()
                            }
                            if !testResult.ok && !testResult.message.isEmpty {
                                Text(testResult.message)
                                    .font(.caption2)
                                    .monospacedDigit()
                                    .lineLimit(3)
                            }
                        }
                        .foregroundStyle(NoirPalette.text(scheme))
                    }
                }

                Spacer()
            }
        }
        .noirCard()
    }

    private func metricInline(label: String, value: String) -> some View {
        HStack(spacing: 4) {
            Text(label)
                .font(.caption2)
                .foregroundStyle(NoirPalette.muted(scheme))
            Text(value)
                .font(.caption.weight(.semibold))
                .monospacedDigit()
                .foregroundStyle(NoirPalette.text(scheme))
        }
    }

    // MARK: - 2. Dual-Layer Scrubbing Controls

    private var scrubControlsSection: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("双层防静默腐坏巡检")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            // Optional endpoint filter
            Menu {
                Button("全部存储池") {
                    viewModel.selectedEndpointFilterID = nil
                }
                ForEach(viewModel.endpoints) { ep in
                    Button {
                        viewModel.selectedEndpointFilterID = ep.id
                    } label: {
                        Text(ep.name).monospacedDigit()
                    }
                }
            } label: {
                HStack {
                    Text("巡检范围")
                        .font(.caption)
                        .foregroundStyle(NoirPalette.muted(scheme))
                    Spacer()
                    Text(selectedEndpointName)
                        .monospacedDigit()
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(NoirPalette.text(scheme))
                    Image(systemName: "chevron.up.chevron.down")
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
                .noirInputField()
            }
            .buttonStyle(.plain)

            // Deep scrub sample rate picker
            VStack(alignment: .leading, spacing: 6) {
                Text("深度 BLAKE3 抽检比例")
                    .monospacedDigit()
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))

                Picker("抽检比例", selection: $viewModel.deepSampleRate) {
                    ForEach(sampleRates, id: \.self) { rate in
                        Text("\(Int((rate * 100).rounded()))%")
                            .monospacedDigit()
                            .tag(rate)
                    }
                }
                .pickerStyle(.segmented)
            }

            HStack(spacing: 10) {
                Button {
                    Task {
                        if await viewModel.triggerScrub(jobType: .lightMetadata) != nil {
                            session.showBanner("已触发轻量字节巡检任务")
                        }
                    }
                } label: {
                    HStack(spacing: 6) {
                        if viewModel.runningScrub == .lightMetadata {
                            ProgressView()
                                .controlSize(.small)
                                .tint(NoirPalette.text(scheme))
                        }
                        Text("轻量字节巡检")
                    }
                    .frame(maxWidth: .infinity)
                }
                .buttonStyle(NoirSecondaryButtonStyle())
                .disabled(viewModel.runningScrub != nil)

                Button {
                    Task {
                        if await viewModel.triggerScrub(jobType: .deepBlake3) != nil {
                            session.showBanner("已触发深度 BLAKE3 抽检任务")
                        }
                    }
                } label: {
                    HStack(spacing: 6) {
                        if viewModel.runningScrub == .deepBlake3 {
                            ProgressView()
                                .controlSize(.small)
                                .tint(NoirPalette.primaryButtonFg(scheme))
                        }
                        Text("深度 BLAKE3 抽检")
                            .monospacedDigit()
                    }
                    .frame(maxWidth: .infinity)
                }
                .buttonStyle(NoirPrimaryButtonStyle())
                .disabled(viewModel.runningScrub != nil)
            }
        }
        .noirCard()
    }

    private var selectedEndpointName: String {
        guard let id = viewModel.selectedEndpointFilterID,
              let ep = viewModel.endpoints.first(where: { $0.id == id }) else {
            return "全部存储池"
        }
        return ep.name
    }

    // MARK: - 3. Anomalies & One-Click Self-Healing

    private var anomaliesSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                HStack(spacing: 6) {
                    Text("异常副本与自愈")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(NoirPalette.muted(scheme))
                    NoirMonoBadge(
                        "\(viewModel.anomalies.count)",
                        statusColor: viewModel.anomalies.isEmpty ? NoirPalette.statusHealthy : NoirPalette.statusAnomaly
                    )
                }

                Spacer()

                if !viewModel.anomalies.isEmpty {
                    Button {
                        Task {
                            if await viewModel.healAllAnomalies() {
                                session.showBanner("已提交全部异常副本自愈任务")
                            }
                        }
                    } label: {
                        HStack(spacing: 5) {
                            if viewModel.isHealingAll {
                                ProgressView()
                                    .controlSize(.mini)
                                    .tint(NoirPalette.primaryButtonFg(scheme))
                            }
                            Text("修复全部异常")
                                .font(.caption.weight(.semibold))
                        }
                        .foregroundStyle(NoirPalette.primaryButtonFg(scheme))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(NoirPalette.primaryButtonBg(scheme))
                        .clipShape(.rect(cornerRadius: 12, style: .continuous))
                    }
                    .buttonStyle(.plain)
                    .disabled(viewModel.isHealingAll || !viewModel.healingReplicaIDs.isEmpty)
                }
            }

            if viewModel.anomalies.isEmpty {
                HStack(spacing: 10) {
                    Circle()
                        .fill(NoirPalette.statusHealthy)
                        .frame(width: 8, height: 8)
                    Text("未发现异常副本。")
                        .font(.caption)
                        .foregroundStyle(NoirPalette.muted(scheme))
                    Spacer()
                }
                .noirCard()
            } else {
                VStack(spacing: 10) {
                    ForEach(viewModel.anomalies) { rep in
                        anomalyRow(rep)
                    }
                }
            }
        }
    }

    private func anomalyRow(_ rep: AssetReplica) -> some View {
        let isHealing = viewModel.healingReplicaIDs.contains(rep.id)

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(rep.assetFilename ?? rep.storageRelPath)
                        .monospacedDigit()
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(NoirPalette.text(scheme))
                        .lineLimit(1)

                    HStack(spacing: 6) {
                        Text(rep.endpointName)
                            .monospacedDigit()
                            .font(.caption)
                            .foregroundStyle(NoirPalette.muted(scheme))
                        NoirMonoBadge(rep.componentType.rawValue)
                    }
                }

                Spacer()

                NoirMonoBadge(rep.status.rawValue, statusColor: NoirPalette.statusAnomaly)
            }

            HStack(spacing: 12) {
                Text("预期: \(HalideFormat.bytes(rep.expectedSize))")
                    .font(.caption2)
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.muted(scheme))

                if let actual = rep.actualSize {
                    Text("实际: \(HalideFormat.bytes(actual))")
                        .font(.caption2)
                        .monospacedDigit()
                        .foregroundStyle(NoirPalette.text(scheme))
                }

                Spacer()
            }

            if let errorMessage = rep.errorMessage, !errorMessage.isEmpty {
                Text(errorMessage)
                    .monospacedDigit()
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                    .lineLimit(2)
            }

            Button {
                Task {
                    if await viewModel.healReplica(rep) {
                        session.showBanner("已触发副本补传修复")
                    }
                }
            } label: {
                HStack(spacing: 6) {
                    if isHealing {
                        ProgressView()
                            .controlSize(.small)
                            .tint(NoirPalette.text(scheme))
                    } else {
                        Image(systemName: "arrow.triangle.2.circlepath")
                            .font(.caption)
                    }
                    Text("从存活副本补传修复")
                }
                .frame(maxWidth: .infinity)
            }
            .buttonStyle(NoirSecondaryButtonStyle())
            .disabled(isHealing || viewModel.isHealingAll)
        }
        .noirCard()
    }

    // MARK: - 4. Watermark Trace Link

    private var watermarkTraceLinkCard: some View {
        NavigationLink {
            WatermarkTraceView(dependencies: session.dependencies)
        } label: {
            HStack(spacing: 12) {
                ZStack {
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .fill(NoirPalette.surface(scheme))
                        .frame(width: 40, height: 40)
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(NoirPalette.border(scheme), lineWidth: 1)
                        )
                    Image(systemName: "waveform.and.magnifyingglass")
                        .font(.subheadline)
                        .foregroundStyle(NoirPalette.text(scheme))
                }

                VStack(alignment: .leading, spacing: 3) {
                    Text("随身盲水印溯源")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(NoirPalette.text(scheme))
                    Text("从相册选取疑似外泄图，直接提取 DWT-DCT 暗水印并定位分享记录")
                        .font(.caption2)
                        .foregroundStyle(NoirPalette.muted(scheme))
                }

                Spacer()

                Image(systemName: "chevron.right")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.muted(scheme))
            }
            .noirCard()
        }
        .buttonStyle(.plain)
    }

    // MARK: - 5. Recent Scrub Job History

    private var scrubHistorySection: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("近期巡检与自愈记录")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.muted(scheme))
                Spacer()
                Text("\(viewModel.scrubJobs.count) 条")
                    .font(.caption2)
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.muted(scheme))
            }

            if viewModel.scrubJobs.isEmpty {
                Text("暂无巡检执行记录。")
                    .font(.caption)
                    .foregroundStyle(NoirPalette.muted(scheme))
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .noirCard()
            } else {
                VStack(spacing: 10) {
                    ForEach(viewModel.scrubJobs) { job in
                        scrubJobCard(job)
                    }
                }
            }
        }
    }

    private func scrubJobCard(_ job: ScrubJob) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(scrubJobTitle(job.jobType))
                    .monospacedDigit()
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(NoirPalette.text(scheme))

                if job.jobType == .deepBlake3 {
                    NoirMonoBadge("\(Int((job.sampleRate * 100).rounded()))%")
                }

                Spacer()

                NoirMonoBadge(job.status.rawValue)
            }

            HStack(spacing: 8) {
                scrubMetric(label: "已检", value: "\(job.checkedReplicas)/\(job.totalReplicas)")
                scrubMetric(label: "健康", value: "\(job.healthyCount)")
                scrubMetric(label: "异常", value: "\(job.anomalyCount)")
                scrubMetric(label: "已修复", value: "\(job.healedCount)")
            }

            if !job.summary.isEmpty {
                Text(job.summary)
                    .monospacedDigit()
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
            }

            if let err = job.errorMessage, !err.isEmpty {
                Text(err)
                    .monospacedDigit()
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.text(scheme))
            }

            Text(HalideFormat.dateTime(job.createdAt))
                .font(.caption2)
                .monospacedDigit()
                .foregroundStyle(NoirPalette.muted(scheme))
        }
        .noirCard()
    }

    private func scrubMetric(label: String, value: String) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label)
                .font(.caption2)
                .foregroundStyle(NoirPalette.muted(scheme))
            Text(value)
                .font(.caption.weight(.semibold))
                .monospacedDigit()
                .foregroundStyle(NoirPalette.text(scheme))
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(8)
        .background(NoirPalette.surface(scheme))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.border(scheme), lineWidth: 1)
        )
    }

    private func scrubJobTitle(_ type: ScrubJobType) -> String {
        switch type {
        case .lightMetadata: return "轻量字节巡检"
        case .deepBlake3: return "深度 BLAKE3 抽检"
        case .heal: return "异常副本自愈"
        }
    }
}
