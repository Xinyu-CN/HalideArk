import SwiftUI

public struct ServerConnectView: View {
    @Bindable var session: AppSessionViewModel
    @Environment(\.colorScheme) private var scheme

    @State private var serverInput: String = ""
    @State private var username: String = "admin"
    @State private var password: String = ""

    @State private var isTestingHealth = false
    @State private var healthResult: (HealthResponse, Int)?
    @State private var healthError: String?

    @State private var isLoggingIn = false
    @State private var loginError: String?

    @FocusState private var focusedField: Field?

    private enum Field {
        case server
        case username
        case password
    }

    public init(session: AppSessionViewModel) {
        self.session = session
    }

    public var body: some View {
        ZStack {
            NoirPalette.page(scheme)
                .ignoresSafeArea()

            ScrollView {
                VStack(alignment: .leading, spacing: 24) {
                    headerSection
                        .padding(.top, 28)

                    VStack(alignment: .leading, spacing: 18) {
                        serverSection
                        Divider()
                            .overlay(NoirPalette.border(scheme))
                        credentialsSection
                    }
                    .noirCard(padding: 18)

                    if let loginError {
                        NoirInlineErrorBanner(message: loginError)
                    }

                    Button {
                        Task { await performLogin() }
                    } label: {
                        HStack(spacing: 8) {
                            if isLoggingIn {
                                ProgressView()
                                    .tint(NoirPalette.primaryButtonFg(scheme))
                                    .controlSize(.small)
                            }
                            Text(isLoggingIn ? "正在连接并验证" : "连接并登录")
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(NoirPrimaryButtonStyle())
                    .disabled(isLoggingIn || serverInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || username.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || password.isEmpty)

                    Text("凭据仅保存在本机系统钥匙串，仅用于连接自托管 HalideArk 服务端。")
                        .font(.caption)
                        .foregroundStyle(NoirPalette.muted(scheme))
                        .frame(maxWidth: .infinity, alignment: .center)
                        .multilineTextAlignment(.center)
                }
                .padding(.horizontal, 20)
                .padding(.bottom, 32)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .onAppear {
            if serverInput.isEmpty && !session.serverURLString.isEmpty {
                serverInput = session.serverURLString
            }
        }
    }

    private var headerSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 12) {
                ZStack {
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .fill(NoirPalette.card(scheme))
                        .frame(width: 44, height: 44)
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(NoirPalette.border(scheme), lineWidth: 1)
                        )
                    Image(systemName: "camera.aperture")
                        .font(.title3.weight(.regular))
                        .foregroundStyle(NoirPalette.text(scheme))
                }

                VStack(alignment: .leading, spacing: 3) {
                    Text("HALIDEARK")
                        .font(.title2.weight(.semibold))
                        .tracking(3.0)
                        .foregroundStyle(NoirPalette.text(scheme))
                    Text("个人摄影画廊与多存储暗房")
                        .font(.footnote)
                        .foregroundStyle(NoirPalette.muted(scheme))
                }
            }
        }
    }

    private var serverSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("服务器地址")
                .font(.caption.weight(.medium))
                .foregroundStyle(NoirPalette.muted(scheme))

            TextField("https://gallery.example.com 或 http://192.168.1.10:8080", text: $serverInput)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .keyboardType(.URL)
                .textContentType(.URL)
                .focused($focusedField, equals: .server)
                .submitLabel(.next)
                .onSubmit { focusedField = .username }
                .noirInputField()

            HStack(spacing: 10) {
                Button {
                    Task { await performHealthCheck() }
                } label: {
                    HStack(spacing: 6) {
                        if isTestingHealth {
                            ProgressView()
                                .controlSize(.small)
                                .tint(NoirPalette.text(scheme))
                        } else {
                            Image(systemName: "waveform.path.ecg")
                                .font(.caption.weight(.medium))
                        }
                        Text("测试连通性")
                    }
                }
                .buttonStyle(NoirSecondaryButtonStyle())
                .disabled(isTestingHealth || serverInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)

                Spacer()
            }

            if let atsHint = nonLocalCleartextWarning {
                NoirInlineErrorBanner(message: atsHint)
            }

            if let (health, latencyMS) = healthResult {
                healthStatusCard(health: health, latencyMS: latencyMS)
            } else if let healthError {
                NoirInlineErrorBanner(message: healthError)
            }
        }
    }

    private func healthStatusCard(health: HealthResponse, latencyMS: Int) -> some View {
        let isOK = health.status.lowercased() == "ok" && health.database.lowercased() == "ok"
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: isOK ? "checkmark.circle" : "exclamationmark.circle")
                    .foregroundStyle(NoirPalette.text(scheme))
                Text(isOK ? "服务器与数据库正常" : "服务器或数据库状态异常")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(NoirPalette.text(scheme))
                Spacer()
                Text("\(latencyMS) ms")
                    .font(.caption.weight(.semibold))
                    .monospacedDigit()
                    .foregroundStyle(NoirPalette.text(scheme))
            }

            HStack(spacing: 14) {
                statusMetric(label: "状态", value: health.status)
                statusMetric(label: "数据库", value: health.database)
                statusMetric(label: "版本", value: health.version)
            }
        }
        .padding(12)
        .background(NoirPalette.surface(scheme))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.border(scheme), lineWidth: 1)
        )
    }

    private func statusMetric(label: String, value: String) -> some View {
        HStack(spacing: 4) {
            Text("\(label):")
                .font(.caption2)
                .foregroundStyle(NoirPalette.muted(scheme))
            Text(value)
                .font(.caption2.weight(.medium))
                .monospacedDigit()
                .foregroundStyle(NoirPalette.text(scheme))
        }
    }

    private var credentialsSection: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("管理员凭据")
                .font(.caption.weight(.medium))
                .foregroundStyle(NoirPalette.muted(scheme))

            VStack(alignment: .leading, spacing: 6) {
                Text("用户名")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                TextField("admin", text: $username)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .textContentType(.username)
                    .focused($focusedField, equals: .username)
                    .submitLabel(.next)
                    .onSubmit { focusedField = .password }
                    .noirInputField()
            }

            VStack(alignment: .leading, spacing: 6) {
                Text("密码")
                    .font(.caption2)
                    .foregroundStyle(NoirPalette.muted(scheme))
                SecureField("输入管理员密码", text: $password)
                    .textContentType(.password)
                    .focused($focusedField, equals: .password)
                    .submitLabel(.go)
                    .onSubmit { Task { await performLogin() } }
                    .noirInputField()
            }
        }
    }

    private func parseServerURL() -> URL? {
        let trimmed = serverInput.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let normalized: String
        if trimmed.hasPrefix("http://") || trimmed.hasPrefix("https://") {
            normalized = trimmed
        } else {
            normalized = "https://\(trimmed)"
        }
        guard let url = URL(string: normalized), let scheme = url.scheme, let host = url.host,
              (scheme == "http" || scheme == "https"), !host.isEmpty else {
            return nil
        }
        return url
    }

    private var nonLocalCleartextWarning: String? {
        guard let url = parseServerURL(),
              url.scheme?.lowercased() == "http",
              let host = url.host?.lowercased(),
              !Self.isLocalOrPrivateHost(host) else {
            return nil
        }
        return "iOS 安全传输策略要求公网域名使用 https:// 连接；仅局域网 IP 与 .local 主机支持 http:// 直连。"
    }

    private static func isLocalOrPrivateHost(_ host: String) -> Bool {
        if host == "localhost" || host == "127.0.0.1" || host == "::1" || host.hasSuffix(".local") {
            return true
        }
        let parts = host.split(separator: ".").compactMap { Int($0) }
        if parts.count == 4 {
            if parts[0] == 10 || parts[0] == 127 { return true }
            if parts[0] == 192 && parts[1] == 168 { return true }
            if parts[0] == 172 && (16...31).contains(parts[1]) { return true }
        }
        return false
    }

    private func performHealthCheck() async {
        focusedField = nil
        healthError = nil
        healthResult = nil

        guard let url = parseServerURL() else {
            healthError = HalideAPIError.invalidBaseURL.localizedDescription
            return
        }

        isTestingHealth = true
        defer { isTestingHealth = false }

        do {
            let result = try await session.dependencies.api.checkHealth(serverURL: url)
            healthResult = result
        } catch {
            healthError = error.localizedDescription
        }
    }

    private func performLogin() async {
        focusedField = nil
        loginError = nil

        guard let url = parseServerURL() else {
            loginError = HalideAPIError.invalidBaseURL.localizedDescription
            return
        }

        let trimmedUser = username.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedUser.isEmpty, !password.isEmpty else {
            loginError = "请输入用户名和密码。"
            return
        }

        isLoggingIn = true
        defer { isLoggingIn = false }

        do {
            let response = try await session.dependencies.api.login(
                serverURL: url,
                username: trimmedUser,
                password: password
            )
            session.didLogin(user: response.user, serverURL: url)
        } catch {
            loginError = error.localizedDescription
        }
    }
}
