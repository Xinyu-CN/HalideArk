import SwiftUI

public struct SettingsSheetView: View {
    @Bindable var session: AppSessionViewModel
    let user: AdminUser

    @Environment(\.colorScheme) private var scheme
    @Environment(\.dismiss) private var dismiss

    @State private var isLoggingOut = false

    public init(session: AppSessionViewModel, user: AdminUser) {
        self.session = session
        self.user = user
    }

    public var body: some View {
        NavigationStack {
            ZStack {
                NoirPalette.page(scheme)
                    .ignoresSafeArea()

                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        appearanceCard
                        connectionInfoCard
                        logoutCard
                    }
                    .padding(16)
                }
            }
            .navigationTitle("设置")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { dismiss() }
                        .foregroundStyle(NoirPalette.text(scheme))
                }
            }
        }
        .preferredColorScheme(session.appearance.colorScheme)
    }

    private var appearanceCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("主题外观")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            Picker("主题外观", selection: $session.appearance) {
                ForEach(AppAppearance.allCases) { item in
                    Text(item.label).tag(item)
                }
            }
            .pickerStyle(.segmented)

            Text("暗房深色提供沉浸式黑白单色审片环境，展厅浅色适合明亮环境浏览，暗房大图页始终锁定深色背景。")
                .font(.caption2)
                .foregroundStyle(NoirPalette.muted(scheme))
        }
        .noirCard()
    }

    private var connectionInfoCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("当前连接信息")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.muted(scheme))

            infoRow(label: "服务器地址", value: session.serverURLString.isEmpty ? "-" : session.serverURLString)
            Divider().overlay(NoirPalette.border(scheme))
            infoRow(label: "管理员账号", value: user.username)
            Divider().overlay(NoirPalette.border(scheme))
            infoRow(label: "最近登录", value: HalideFormat.dateTime(user.lastLoginAt))
        }
        .noirCard()
    }

    private func infoRow(label: String, value: String) -> some View {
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
                .textSelection(.enabled)
        }
    }

    private var logoutCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button {
                Task {
                    isLoggingOut = true
                    await session.logout()
                    isLoggingOut = false
                    dismiss()
                }
            } label: {
                HStack(spacing: 8) {
                    if isLoggingOut {
                        ProgressView()
                            .controlSize(.small)
                            .tint(NoirPalette.text(scheme))
                    } else {
                        Image(systemName: "rectangle.portrait.and.arrow.right")
                    }
                    Text("退出登录")
                }
                .frame(maxWidth: .infinity)
            }
            .buttonStyle(NoirSecondaryButtonStyle())
            .disabled(isLoggingOut)

            Text("退出后将清除本机钥匙串中的访问令牌与刷新令牌。")
                .font(.caption2)
                .foregroundStyle(NoirPalette.muted(scheme))
        }
    }
}
