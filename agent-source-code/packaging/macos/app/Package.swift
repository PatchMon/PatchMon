// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "PatchMonAgentApp",
    platforms: [.macOS(.v13)],
    products: [
        .executable(name: "PatchMonAgent", targets: ["PatchMonAgent"]),
    ],
    targets: [
        .target(name: "PatchMonAgentCore"),
        .executableTarget(
            name: "PatchMonAgent",
            dependencies: ["PatchMonAgentCore"]
        ),
        .testTarget(
            name: "PatchMonAgentCoreTests",
            dependencies: ["PatchMonAgentCore"]
        ),
    ]
)
