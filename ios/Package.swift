// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "HalideArkCore",
    platforms: [.iOS(.v17), .macOS(.v14)],
    products: [.library(name: "HalideArkCore", targets: ["HalideArkCore"])],
    targets: [
        .target(
            name: "HalideArkCore",
            path: "HalideArkApp",
            exclude: ["App", "Resources", "Features", "Info.plist", "Shared/NoirTheme.swift", "Core/Upload"],
            sources: [
                "Shared/Models.swift", "Shared/Protocols.swift",
                "Core/Security", "Core/Crypto", "Core/Media", "Core/Networking"
            ]
        ),
        .testTarget(
            name: "HalideArkCoreTests",
            dependencies: ["HalideArkCore"],
            path: "HalideArkAppTests",
            exclude: ["BaselineTests.swift", "UploadQueueCoordinatorTests.swift"]
        )
    ]
)
