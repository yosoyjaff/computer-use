// swift-tools-version:5.9
import PackageDescription

let package = Package(
    name: "ComputerUse",
    platforms: [
        .macOS(.v13)  // AXUIElement / CGEvent 全可用；ScreenCaptureKit 需 12.3+
    ],
    products: [
        .library(name: "ComputerUseCore", targets: ["ComputerUseCore"]),
        .executable(name: "computer-use", targets: ["ComputerUseMCP"]),
        .executable(name: "computer-use-cli", targets: ["ComputerUseCLI"]),
        .executable(name: "computer-use-overlay-helper", targets: ["ComputerUseOverlayHelper"])
    ],
    targets: [
        .target(
            name: "ComputerUseCore",
            path: "Sources/ComputerUseCore"
        ),
        .executableTarget(
            name: "ComputerUseMCP",
            dependencies: ["ComputerUseCore"],
            path: "Sources/ComputerUseMCP"
        ),
        .executableTarget(
            name: "ComputerUseCLI",
            dependencies: ["ComputerUseCore"],
            path: "Sources/ComputerUseCLI"
        ),
        .executableTarget(
            name: "ComputerUseOverlayHelper",
            dependencies: ["ComputerUseCore"],
            path: "Sources/ComputerUseOverlayHelper"
        )
    ]
)
