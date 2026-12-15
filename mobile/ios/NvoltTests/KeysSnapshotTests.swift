import SwiftUI
import XCTest

@testable import Nvolt

/// The key list's layout as RootView shows it (with the repo's Sync / Push toolbar) at iPhone and
/// iPad sizes: the visible "Add secret" row and the toolbar "+" (once missing on the iPad), Sync in
/// the toolbar, and Push next to it once a local change waits. KeysScreenTests has the behaviour;
/// SnapshotSupport.swift has where the references live and how to re-record them.
@MainActor
final class KeysSnapshotTests: XCTestCase {
    private func keys(localChange: Bool, device: String) async -> some View {
        let model = AppModel.fake(device: DeviceInfo(model: device))
        await openDemoKeys(model)
        if localChange {
            let saved = await model.save(demoRef, key: "TOOLBAR_KEY", value: "v")
            XCTAssertTrue(saved)
            XCTAssertNotNil(model.unpushedHint(testVault), "a local change waits")
        }
        return KeysView(ref: demoRef).repoActionsToolbar(testVault).readableWidth().environment(model)
    }

    func testKeysIPhone() async throws {
        try Snapshot.requireReferenceSimulator()
        let view = await keys(localChange: false, device: "iPhone")
        Snapshot.assert(view, on: Snapshot.iPhone17, named: "iphone", testClass: Self.self)
    }

    func testKeysIPad() async throws {
        try Snapshot.requireReferenceSimulator()
        let view = await keys(localChange: false, device: "iPad")
        Snapshot.assert(view, on: Snapshot.iPadAir11, named: "ipad", testClass: Self.self)
    }

    /// The toolbar with Push (a local change waits) next to Sync and "+".
    func testKeysToolbarWithPushIPhone() async throws {
        try Snapshot.requireReferenceSimulator()
        let view = await keys(localChange: true, device: "iPhone")
        Snapshot.assert(view, on: Snapshot.iPhone17, named: "push-iphone", testClass: Self.self)
    }

    func testKeysToolbarWithPushIPad() async throws {
        try Snapshot.requireReferenceSimulator()
        let view = await keys(localChange: true, device: "iPad")
        Snapshot.assert(view, on: Snapshot.iPadAir11, named: "push-ipad", testClass: Self.self)
    }
}
