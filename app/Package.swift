// swift-tools-version:6.0
import PackageDescription

let package = Package(
    name: "Todown",
    platforms: [.macOS(.v14)],
    targets: [
        .executableTarget(
            name: "Todown",
            path: "Sources/Todown",
            swiftSettings: [.unsafeFlags(["-Osize"])]
        ),
    ],
    swiftLanguageModes: [.v5]
)
