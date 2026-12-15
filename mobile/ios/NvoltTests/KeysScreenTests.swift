import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// The key list (Add secret in the list and in the toolbar, the Sync / Push toolbar below the repo)
/// and one secret (Reveal behind the unlock, Edit's draft dropped by Hide and Lock), on the fake
/// client. Moved from NvoltUITests (testAddSecretButtonInList, testToolbarSyncAndPushBelowRepo,
/// testRevealRequiresUnlock, testEditFillsNewValueAndHideClearsIt); AppGapsTests, AccessSyncTests,
/// LifecycleTests and EditQRTests have the model. KeysSnapshotTests has the layout at iPhone and
/// iPad sizes (the toolbar "+" once missing on the iPad).
@MainActor
final class KeysScreenTests: XCTestCase {
    private let secret = "s3cret-value-123"
    private var model: AppModel!
    /// The key list as RootView shows it: with the repo's Sync / Push toolbar.
    private var keys: some View { KeysView(ref: demoRef).repoActionsToolbar(testVault).environment(model) }

    override func setUp() async throws {
        try await super.setUp()
        model = AppModel.fake()
        await openDemoKeys(model)
    }

    override func tearDown() async throws {
        model = nil
        try await super.tearDown()
    }

    func testAddSecretButtonInList() {
        XCTAssertTrue(has(keys, "addSecretListButton"))
        XCTAssertEqual(try element(keys, "addSecretListButton")?.navigationLink().labelView()
            .find(ViewType.Text.self).string(), "Add secret")
        XCTAssertEqual(route(keys, "addSecretListButton"), .secret(demoRef, key: nil))
        XCTAssertTrue(has(SecretView(ref: demoRef, key: nil).environment(model), "newKeyField"))
        // The toolbar "+" opens the same screen.
        XCTAssertEqual(route(keys, "addSecretButton"), .secret(demoRef, key: nil))
    }

    func testToolbarSyncAndPushBelowRepo() async throws {
        XCTAssertTrue(has(keys, "headerSyncButton"))
        XCTAssertFalse(has(keys, "headerPushButton"), "nothing to push yet")
        tapButton(keys, "headerSyncButton")
        await waitMessage(model, "Already up to date")
        await follow(model, keys, "addSecretListButton")
        // The add screen as RootView shows it, with the toolbar; its fields are @State: hosted.
        let add = SecretView(ref: demoRef, key: nil)
        let addScreen = add.repoActionsToolbar(testVault).environment(model)
        XCTAssertTrue(has(addScreen, "headerSyncButton"))
        try await ViewHosting.host(add.environment(model)) {
            try await add.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "newKeyField").textField().setInput("TOOLBAR_KEY")
                try v.find(viewWithAccessibilityIdentifier: "valueField").textField().setInput("v")
            }
            try await inspectUntil(add.inspection, "Save enabled") { v in
                let save = try v.find(viewWithAccessibilityIdentifier: "saveButton").button()
                guard try !save.isDisabled() else { return false }
                try save.tap()
                return true
            }
        }
        await waitUntil("the Push button") { has(addScreen, "headerPushButton") }
        await tapWhenEnabled(addScreen, "headerPushButton")
        await waitMessage(model, "Pushed")
        XCTAssertFalse(has(addScreen, "headerPushButton"))
    }

    func testRevealRequiresUnlock() async {
        await follow(model, keys, "key-API_KEY")
        let screen = SecretView(ref: demoRef, key: "API_KEY").environment(model)
        XCTAssertEqual(text(screen, "lockState"), "Locked")
        XCTAssertFalse(has(screen, "secretValue"))
        XCTAssertFalse(showsText(screen, containing: secret))

        tapButton(screen, "revealButton")
        await waitUntil("the value") { has(screen, "secretValue") }
        XCTAssertEqual(text(screen, "secretValue"), secret)
        XCTAssertEqual(text(screen, "lockState"), "Unlocked")

        // Background (NvoltApp's scenePhase hook): master keys are dropped and the value is cleared.
        // The real background stays in RealCoreUITests testRevealOnRealCoreAndLockOnBackground.
        model.scenePhaseChanged(.background)
        await waitUntil("locked") { text(screen, "lockState") == "Locked" }
        XCTAssertFalse(has(screen, "secretValue"))
    }

    /// Edit copies the revealed value into New value; Hide drops that draft (and Edit is gone with
    /// the value), Lock drops it too. The draft is SecretView's @State: hosted.
    func testEditFillsNewValueAndHideClearsIt() async throws {
        await follow(model, keys, "key-API_KEY")
        let view = SecretView(ref: demoRef, key: "API_KEY")
        func draft(_ v: InspectableView<ViewType.View<SecretView>>) throws -> String {
            try v.find(viewWithAccessibilityIdentifier: "valueField").textField().input()
        }
        try await ViewHosting.host(view.environment(model)) {
            try await view.inspection.inspect { v in
                XCTAssertNoThrow(try v.find(viewWithAccessibilityIdentifier: "revealButton"))
                XCTAssertThrowsError(try v.find(viewWithAccessibilityIdentifier: "editButton"),
                                     "Edit is shown only while the value is revealed")
                try v.find(viewWithAccessibilityIdentifier: "revealButton").button().tap()
            }
            try await inspectUntil(view.inspection, "Edit") { v in
                guard let edit = try? v.find(viewWithAccessibilityIdentifier: "editButton").button() else { return false }
                try edit.tap()
                return true
            }
            try await inspectUntil(view.inspection, "Edit fills New value") { v in try draft(v) == self.secret }
            try await view.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "hideButton").button().tap()
            }
            try await inspectUntil(view.inspection, "Hide drops the draft") { v in try draft(v) != self.secret }
            try await view.inspection.inspect { v in
                XCTAssertThrowsError(try v.find(viewWithAccessibilityIdentifier: "editButton"))
                try v.find(viewWithAccessibilityIdentifier: "revealButton").button().tap()
            }
            try await inspectUntil(view.inspection, "Edit again") { v in
                guard let edit = try? v.find(viewWithAccessibilityIdentifier: "editButton").button() else { return false }
                try edit.tap()
                return true
            }
            try await inspectUntil(view.inspection, "the draft again") { v in try draft(v) == self.secret }
            try await view.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "lockButton").button().tap()
            }
            try await inspectUntil(view.inspection, "Lock drops the draft") { v in try draft(v) != self.secret }
            try await view.inspection.inspect { v in
                XCTAssertThrowsError(try v.find(viewWithAccessibilityIdentifier: "secretValue"))
            }
        }
    }
}
