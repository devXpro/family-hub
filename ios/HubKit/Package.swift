// swift-tools-version: 6.2
import PackageDescription

// HubKit: the core of the Family Hub app. No UI and no third-party dependencies. See README.md.
let package = Package(
    name: "HubKit",
    platforms: [.iOS(.v26), .macOS(.v26)],
    products: [
        .library(name: "HubKit", targets: ["HubKit"]),
    ],
    targets: [
        .target(name: "HubKit"),
        .testTarget(name: "HubKitTests", dependencies: ["HubKit"]),
    ],
    swiftLanguageModes: [.v6]
)
