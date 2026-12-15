import SnapshotTesting
import SwiftUI
import UIKit
import XCTest

@testable import Nvolt

/// The Join screen's layout at iPhone and iPad sizes (the iPad leg's layout coverage, 2026-12 iOS
/// test speed plan): the name field prefilled with the device word ("iphone" / "ipad"), the fill-in
/// rule and the Join button. OnboardingScreenTests has the behaviour.
///
/// References: NvoltTests/__Snapshots__/JoinSnapshotTests, copied into the test bundle (a
/// simulator process cannot read the SSD checkout, and CI reads them the same way). They are
/// rendered on the "iPhone 17" simulator, where CI runs NvoltTests; on another simulator these
/// tests skip. Re-record after an Xcode or iOS bump: `NVOLT_SNAPSHOT_RECORD_DIR=<dir on the
/// internal disk> scripts/ios-build.sh test` (ONLY_TESTING=NvoltTests/JoinSnapshotTests), then
/// copy <dir>/*.png to NvoltTests/__Snapshots__/JoinSnapshotTests.
@MainActor
final class JoinSnapshotTests: XCTestCase {
    /// iPhone 17 (402 x 874 pt, @3x) and iPad Air 11-inch (M3) (820 x 1180 pt, @2x), portrait.
    private static let iPhone17 = ViewImageConfig(
        safeArea: UIEdgeInsets(top: 62, left: 0, bottom: 34, right: 0), size: CGSize(width: 402, height: 874),
        traits: UITraitCollection { $0.userInterfaceIdiom = .phone; $0.displayScale = 3; $0.userInterfaceStyle = .light })
    private static let iPadAir11 = ViewImageConfig(
        safeArea: UIEdgeInsets(top: 24, left: 0, bottom: 20, right: 0), size: CGSize(width: 820, height: 1180),
        traits: UITraitCollection { $0.userInterfaceIdiom = .pad; $0.displayScale = 2; $0.userInterfaceStyle = .light })

    private static let referenceSimulator = "iPhone 17"

    private func snapshot(device: String, config: ViewImageConfig, name: String,
                          file: StaticString = #filePath, line: UInt = #line) async throws {
        let sim = ProcessInfo.processInfo.environment["SIMULATOR_DEVICE_NAME"] ?? ""
        try XCTSkipUnless(sim == Self.referenceSimulator,
                          "references are rendered on \(Self.referenceSimulator), this is \(sim)")
        let model = AppModel.fake(device: DeviceInfo(model: device))
        await model.loadRepos()
        await model.openRepo("vanlid_new-vault")
        let host = UIHostingController(rootView: NavigationStack { JoinView(repo: "vanlid_new-vault").readableWidth() }
            .environment(model))
        let recordDir = ProcessInfo.processInfo.environment["NVOLT_SNAPSHOT_RECORD_DIR"].flatMap { $0.isEmpty ? nil : $0 }
        let dir = recordDir ?? Bundle(for: Self.self).resourceURL!
            .appendingPathComponent("__Snapshots__/JoinSnapshotTests").path
        let failure = verifySnapshot(
            of: host,
            as: .image(on: config, precision: 1, perceptualPrecision: 0.98),
            named: name,
            record: recordDir == nil ? .never : .all,
            snapshotDirectory: dir,
            file: file, testName: "join", line: line)
        if let failure, recordDir == nil { XCTFail(failure, file: file, line: line) }
    }

    func testJoinIPhone() async throws {
        try await snapshot(device: "iPhone", config: Self.iPhone17, name: "iphone")
    }

    func testJoinIPad() async throws {
        try await snapshot(device: "iPad", config: Self.iPadAir11, name: "ipad")
    }
}
