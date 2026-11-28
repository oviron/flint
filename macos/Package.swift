// swift-tools-version:5.9
import PackageDescription

// The engine is the Go library in Bridge/, built by `make bridge`.
let package = Package(
    name: "Flint",
    platforms: [.macOS("15.0")],
    targets: [
        .target(name: "CFlint"),
        .executableTarget(
            name: "Flint",
            dependencies: ["CFlint"],
            linkerSettings: [
                .unsafeFlags(["-LBridge", "-lflint"]),
                .linkedFramework("CoreFoundation"),
                .linkedFramework("Security"),
                .linkedLibrary("resolv"),
            ]
        ),
    ]
)
