// swift-tools-version: 6.0
import PackageDescription

// Everything the iOS app is made of except its few lines of entry point
// (App/). Built this way, most of the app compiles and is tested on a Mac
// with `swift build` and `swift test`, without Xcode.
//
// Run ../scripts/build-ios.sh first: it builds the Rust core into
// Frameworks/ and writes the generated Swift into Sources/ForgeBBSCore.
let package = Package(
    name: "ForgeBBS",
    // Keep in step with ../scripts/build-ios.sh and App/project.yml.
    platforms: [.iOS(.v17), .macOS(.v14)],
    products: [
        .library(name: "ForgeBBSKit", targets: ["ForgeBBSKit"]),
        .library(name: "ForgeBBSUI", targets: ["ForgeBBSUI"]),
    ],
    targets: [
        // The Rust core, compiled, with its C header.
        .binaryTarget(name: "ForgeBBSCoreFFI", path: "Frameworks/ForgeBBSCoreFFI.xcframework"),
        // The Swift that UniFFI generates over it. Nothing here is written
        // by hand, and it is compiled the way its generator expects.
        .target(
            name: "ForgeBBSCore",
            dependencies: ["ForgeBBSCoreFFI"],
            swiftSettings: [.swiftLanguageMode(.v5)]
        ),
        // The wrapper: the core as Swift wants it. async calls, events as
        // an AsyncStream, the session in the keychain.
        .target(name: "ForgeBBSKit", dependencies: ["ForgeBBSCore"]),
        // The screens.
        .target(name: "ForgeBBSUI", dependencies: ["ForgeBBSKit"]),
        .testTarget(name: "ForgeBBSKitTests", dependencies: ["ForgeBBSKit"]),
    ]
)
