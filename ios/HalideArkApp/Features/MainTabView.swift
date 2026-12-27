import SwiftUI

public struct MainTabView: View {
    @Bindable var session: AppSessionViewModel
    let user: AdminUser

    @Environment(\.colorScheme) private var scheme
    @State private var selectedTab: Tab = .gallery

    public enum Tab: Hashable {
        case gallery
        case library
        case upload
        case storage
    }

    public init(session: AppSessionViewModel, user: AdminUser) {
        self.session = session
        self.user = user
    }

    public var body: some View {
        TabView(selection: $selectedTab) {
            GalleryTabView(session: session)
                .tabItem {
                    Label("画廊", systemImage: "photo.on.rectangle.angled")
                }
                .tag(Tab.gallery)

            LibraryTabView(session: session)
                .tabItem {
                    Label("图库", systemImage: "folder")
                }
                .tag(Tab.library)

            UploadTabView(session: session)
                .tabItem {
                    Label("上传", systemImage: "arrow.up.doc")
                }
                .tag(Tab.upload)

            StorageTabView(session: session, user: user)
                .tabItem {
                    Label("存储", systemImage: "externaldrive.badge.checkmark")
                }
                .tag(Tab.storage)
        }
        .tint(NoirPalette.text(scheme))
        .monospacedDigit()
    }
}

#Preview("HalideArk") {
    let session = AppSessionViewModel(dependencies: .previewStub)
    let user = AdminUser(id: "preview", username: "admin", lastLoginAt: nil)
    MainTabView(session: session, user: user)
        .preferredColorScheme(session.appearance.colorScheme)
}
