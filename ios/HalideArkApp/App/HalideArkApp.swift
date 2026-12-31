import SwiftUI

@main
struct HalideArkApp: App {
    @State private var session: AppSessionViewModel

    init() {
        if ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil {
            let dependencies = AppDependencies.previewStub
            _session = State(initialValue: AppSessionViewModel(dependencies: dependencies))
            return
        }
        let keychain = KeychainStore()
        let api = HalideArkAPIClient(keychain: keychain)
        let thumbCache = ThumbnailDiskCache()
        let thumbHash = ThumbHashDecoder()
        let uploadEngine: any UploadEngineProtocol = (try? UploadQueueCoordinator(api: api)) ?? StubUploadEngine()
        let dependencies = AppDependencies(
            api: api,
            uploadEngine: uploadEngine,
            thumbCache: thumbCache,
            thumbHash: thumbHash
        )
        dependencies.uploadEngine.registerBackgroundTask()
        _session = State(initialValue: AppSessionViewModel(dependencies: dependencies))
    }

    var body: some Scene {
        WindowGroup {
            RootView(session: session)
        }
    }
}

public struct RootView: View {
    @Bindable var session: AppSessionViewModel
    @Environment(\.colorScheme) private var scheme

    public init(session: AppSessionViewModel) {
        self.session = session
    }

    public var body: some View {
        ZStack(alignment: .top) {
            Group {
                switch session.state {
                case .restoring:
                    RestoringDarkroomView()
                case .disconnected:
                    ServerConnectView(session: session)
                case .authenticated(let user):
                    MainTabView(session: session, user: user)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)

            if let message = session.bannerMessage {
                NoirBannerView(message: message) {
                    session.dismissBanner()
                }
                .padding(.horizontal, 16)
                .padding(.top, 10)
                .transition(.move(edge: .top).combined(with: .opacity))
            }
        }
        .animation(.easeInOut(duration: 0.2), value: session.bannerMessage)
        .monospacedDigit()
        .tint(NoirPalette.text(scheme))
        .preferredColorScheme(session.appearance.colorScheme)
        .task {
            if session.state == .restoring {
                await session.restoreSession()
            }
        }
    }
}

private struct RestoringDarkroomView: View {
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        ZStack {
            NoirPalette.page(scheme)
                .ignoresSafeArea()

            VStack(spacing: 16) {
                Image(systemName: "camera.aperture")
                    .font(.system(size: 36, weight: .light))
                    .foregroundStyle(NoirPalette.text(scheme))

                Text("HALIDEARK")
                    .font(.title3.weight(.semibold))
                    .tracking(3.5)
                    .foregroundStyle(NoirPalette.text(scheme))

                ProgressView()
                    .tint(NoirPalette.text(scheme))
                    .padding(.top, 4)

                Text("正在恢复暗房会话")
                    .font(.footnote)
                    .foregroundStyle(NoirPalette.muted(scheme))
            }
        }
    }
}

private struct NoirBannerView: View {
    @Environment(\.colorScheme) private var scheme
    let message: String
    let onDismiss: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "info.circle")
                .font(.subheadline)
                .foregroundStyle(NoirPalette.text(scheme))

            Text(message)
                .monospacedDigit()
                .font(.footnote.weight(.medium))
                .foregroundStyle(NoirPalette.text(scheme))
                .lineLimit(2)

            Spacer(minLength: 8)

            Button(action: onDismiss) {
                Image(systemName: "xmark")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.muted(scheme))
            }
            .buttonStyle(.plain)
            .accessibilityLabel("关闭提示")
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(NoirPalette.surface(scheme))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.border(scheme), lineWidth: 1)
        )
    }
}
