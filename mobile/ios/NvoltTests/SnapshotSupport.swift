import SnapshotTesting
import SwiftUI
import UIKit
import XCTest

@testable import Nvolt

/// Layout snapshots (swift-snapshot-testing) at iPhone and iPad sizes: the iPad leg's layout
/// coverage (2026-12 iOS test speed plan).
///
/// References: NvoltTests/__Snapshots__/<test class>/<name>.png, copied into the test bundle (a
/// simulator process cannot read the SSD checkout, and CI reads them the same way). They are
/// rendered on the "iPhone 17" simulator, where CI runs NvoltTests; on another simulator the
/// snapshot tests skip. Re-record after an Xcode or iOS bump or a deliberate layout change:
/// `NVOLT_SNAPSHOT_RECORD_DIR=<dir on the internal disk> ONLY_TESTING=NvoltTests
/// scripts/ios-build.sh test`, then copy <dir>/<test class>/*.png into
/// NvoltTests/__Snapshots__/<test class>/.
@MainActor
enum Snapshot {
    /// iPhone 17 (402 x 874 pt, @3x), portrait.
    static let iPhone17 = ViewImageConfig(
        safeArea: UIEdgeInsets(top: 62, left: 0, bottom: 34, right: 0), size: CGSize(width: 402, height: 874),
        traits: UITraitCollection { $0.userInterfaceIdiom = .phone; $0.displayScale = 3; $0.userInterfaceStyle = .light })
    /// iPad Air 11-inch (M3) (820 x 1180 pt, @2x), portrait.
    static let iPadAir11 = ViewImageConfig(
        safeArea: UIEdgeInsets(top: 24, left: 0, bottom: 20, right: 0), size: CGSize(width: 820, height: 1180),
        traits: UITraitCollection { $0.userInterfaceIdiom = .pad; $0.displayScale = 2; $0.userInterfaceStyle = .light })

    nonisolated static let referenceSimulator = "iPhone 17"

    /// Skips unless this is the reference simulator.
    nonisolated static func requireReferenceSimulator() throws {
        let sim = ProcessInfo.processInfo.environment["SIMULATOR_DEVICE_NAME"] ?? ""
        try XCTSkipUnless(sim == referenceSimulator, "references are rendered on \(referenceSimulator), this is \(sim)")
    }

    /// Compares `view` (in a NavigationStack, as the app shows it, drawn in the key window so the
    /// navigation bar's Liquid Glass renders as on screen) with the reference `name` of
    /// `testClass`. Every pixel must match up to a colour distance (CIE dE) of 15: Liquid Glass
    /// (the toolbar group, the iPhone's floating search bar) is tinted slightly differently from
    /// one render to the next (measured up to dE 9.7), while a changed button style, text or
    /// missing control differs by far more (a .borderedProminent -> .bordered Join button is
    /// caught). With NVOLT_SNAPSHOT_RECORD_DIR set it records instead.
    static func assert<V: View>(_ view: V, on config: ViewImageConfig, named name: String, testClass: AnyClass,
                                file: StaticString = #filePath, line: UInt = #line) {
        let host = UIHostingController(rootView: NavigationStack { view })
        let className = String(describing: testClass)
        let recordDir = ProcessInfo.processInfo.environment["NVOLT_SNAPSHOT_RECORD_DIR"].flatMap { $0.isEmpty ? nil : $0 }
        let dir = recordDir.map { "\($0)/\(className)" }
            ?? Bundle(for: testClass).resourceURL!.appendingPathComponent("__Snapshots__/\(className)").path
        let failure = verifySnapshot(
            of: host,
            as: .image(on: config, drawHierarchyInKeyWindow: true, precision: 1, perceptualPrecision: 0.85),
            named: name,
            record: recordDir == nil ? .never : .all,
            snapshotDirectory: dir,
            file: file, testName: "screen", line: line)
        if let failure, recordDir == nil { XCTFail(failure, file: file, line: line) }
    }
}
