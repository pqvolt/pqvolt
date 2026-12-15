import SnapshotTesting
import SwiftUI
import XCTest

@testable import Nvolt

/// The Join screen's layout at iPhone and iPad sizes: the name field prefilled with the device word
/// ("iphone" / "ipad"), the fill-in rule and the Join button. OnboardingScreenTests has the
/// behaviour; SnapshotSupport.swift has where the references live and how to re-record them.
@MainActor
final class JoinSnapshotTests: XCTestCase {
    private func snapshot(device: String, name: String, on config: ViewImageConfig,
                          file: StaticString = #filePath, line: UInt = #line) async throws {
        try Snapshot.requireReferenceSimulator()
        let model = AppModel.fake(device: DeviceInfo(model: device))
        await model.loadRepos()
        await model.openRepo("vanlid_new-vault")
        Snapshot.assert(JoinView(repo: "vanlid_new-vault").readableWidth().environment(model),
                        on: config, named: name, testClass: Self.self, file: file, line: line)
    }

    func testJoinIPhone() async throws {
        try await snapshot(device: "iPhone", name: "iphone", on: Snapshot.iPhone17)
    }

    func testJoinIPad() async throws {
        try await snapshot(device: "iPad", name: "ipad", on: Snapshot.iPadAir11)
    }
}
