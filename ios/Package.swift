// swift-tools-version:5.9
// SPDX-License-Identifier: GPL-3.0-or-later
// Builds the iPhone app's Foundation-only core (Orbit/Core) and its tests without Xcode, also on Linux:
// `cd ios && swift test`. The app itself is built from project.yml (ios/build.sh); the same tests run there too.
import PackageDescription

let package = Package(
    name: "OrbitCore",
    platforms: [.macOS(.v14), .iOS("26.1")],
    targets: [
        .target(name: "OrbitCore", path: "Orbit/Core"),
        .testTarget(name: "CoreTests", dependencies: ["OrbitCore"], path: "CoreTests"),
    ]
)
