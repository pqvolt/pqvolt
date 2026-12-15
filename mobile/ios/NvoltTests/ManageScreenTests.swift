import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// The repo and key list management screens on the fake client: this device's machine code,
/// Remove repo, New environment / New project, Rotate key, Remove machine, Import .env and
/// Copy as .env. Moved from NvoltUITests (testMachineQRShowsOwnCode, testRemoveRepo,
/// testNewEnvironmentCreatesAndOpensKeys, testNewProjectShowsSavedName, testRotateKeyAsksFirst,
/// testRemoveMachineEverywhere, testImportDotEnv, testCopyDotEnv); MachineQRTests,
/// RemoveRepoTests and AppGapsTests have the model, the RealCore tests the real core.
/// Dialogs, sheets and typed fields are @State of their screens: those screens are hosted.
@MainActor
final class ManageScreenTests: XCTestCase {
    private var model: AppModel!
    private var repoScreen: some View { RepoView(repo: testVault).environment(model) }
    private var keys: some View { KeysView(ref: demoRef).environment(model) }

    override func setUp() async throws {
        try await super.setUp()
        // Copies are captured, never put on the simulator's pasteboard (SecretPasteboard.testCopies).
        SecretPasteboard.testCopies = []
        model = AppModel.fake()
        await model.loadRepos()
    }

    override func tearDown() async throws {
        SecretPasteboard.testCopies = nil
        model = nil
        try await super.tearDown()
    }

    private func openRepo() async {
        await follow(model, ReposView().environment(model), "repo-\(testVault)")
    }

    /// This device's code: QR and code from its own keys (fake: one "Face ID").
    func testMachineQRShowsOwnCode() async {
        await openRepo()
        let r = await follow(model, repoScreen, "machineQRButton")
        XCTAssertEqual(r, .machineQR(testVault))
        let screen = MachineQRView(repo: testVault).environment(model)
        XCTAssertEqual(text(screen, "ownMachineCode"), "S3TT-JA99-0ZVC-ZBZF-X15A")
        XCTAssertTrue(has(screen, "machineQRCode"))
        XCTAssertFalse(has(screen, "ownMachineWarning"))
        // A10: this device's protection tags (fake: Secure Enclave + Keychain sealer)
        XCTAssertEqual(text(screen, "ownProtectionTags"), "Protection: [hw, pq:keychain]")
    }

    /// V15: Remove repo asks first, then the repo is gone from the list.
    func testRemoveRepo() async throws {
        await openRepo()
        XCTAssertTrue(has(repoScreen, "joinedAs"))
        let view = RepoView(repo: testVault)
        try await ViewHosting.host(view.environment(model)) {
            try await inspectUntil(view.inspection, "Remove repo enabled, tapped") { v in
                let remove = try v.find(viewWithAccessibilityIdentifier: "removeRepoButton").button()
                guard try !remove.isDisabled() else { return false }
                try remove.tap()
                return true
            }
            try await inspectUntil(view.inspection, "the confirmation, Remove tapped") { v in
                guard let confirm = try? v.find(viewWithAccessibilityIdentifier: "removeRepoConfirmButton").button()
                else { return false }
                try confirm.tap()
                return true
            }
            await waitUntil("the repo is gone") { !self.model.repos.contains { $0.id == testVault } }
        }
        let repos = ReposView().environment(model)
        XCTAssertTrue(has(repos, "repo-vanlid_new-vault"))
        XCTAssertFalse(has(repos, "repo-\(testVault)"))
    }

    /// Opens the New environment / New project sheet from its button (the screen's @State) and
    /// checks that the sheet with `field` comes up.
    private func openSheet<V: View>(_ view: V, _ inspection: Inspection<V>, button: String, field: String,
                                    function: String = #function) async throws {
        try await ViewHosting.host(view.environment(model), function: function) {
            // Hosted, the screen's own `.task` loads first (busy: its buttons are disabled meanwhile).
            try await inspectUntil(inspection, "\(button) enabled, tapped", function: function) { v in
                let b = try v.find(viewWithAccessibilityIdentifier: button).button()
                guard try !b.isDisabled() else { return false }
                try b.tap()
                return true
            }
            try await inspectUntil(inspection, "the sheet with \(field)", function: function) { v in
                (try? v.find(viewWithAccessibilityIdentifier: field)) != nil
            }
        }
    }

    /// New environment: name checked live by Go's rule, created (one Face ID in the app, none on
    /// the fake), pushed, and its key list opens unlocked.
    func testNewEnvironmentCreatesAndOpensKeys() async throws {
        await openRepo()
        await follow(model, repoScreen, "project-demo")
        let envs = EnvsView(repo: testVault, project: "demo")
        try await openSheet(envs, envs.inspection, button: "newEnvButton", field: "newEnvField")
        let sheet = NewEnvironmentSheet(repo: testVault, project: "demo")
        try await ViewHosting.host(sheet.environment(model)) {
            try await sheet.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "newEnvField").textField().setInput("a/b")
            }
            try await inspectUntil(sheet.inspection, "the name error, Create disabled") { v in
                guard (try? v.find(viewWithAccessibilityIdentifier: "envError")) != nil else { return false }
                return try v.find(viewWithAccessibilityIdentifier: "createEnvButton").button().isDisabled()
            }
            try await sheet.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "newEnvField").textField().setInput("staging")
            }
            try await inspectUntil(sheet.inspection, "Create enabled, tapped") { v in
                let create = try v.find(viewWithAccessibilityIdentifier: "createEnvButton").button()
                guard try !create.isDisabled() else { return false }
                try create.tap()
                return true
            }
            await waitUntil("created") { bannerMessage(self.model).hasPrefix("Created demo/staging") }
        }
        let staging = EnvRef(repo: testVault, project: "demo", env: "staging")
        XCTAssertEqual(model.path.last, .keys(staging), "the key list demo/staging opens")
        XCTAssertEqual(text(KeysView(ref: staging).environment(model), "lockState"), "Unlocked")
    }

    /// New project: the name is shown as Go will save it.
    func testNewProjectShowsSavedName() async throws {
        await openRepo()
        let repo = RepoView(repo: testVault)
        try await openSheet(repo, repo.inspection, button: "newProjectButton", field: "newProjectField")
        let sheet = NewEnvironmentSheet(repo: testVault, project: nil)
        try await ViewHosting.host(sheet.environment(model)) {
            try await sheet.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "newProjectField").textField().setInput("My App")
            }
            try await inspectUntil(sheet.inspection, "the saved name") { v in
                (try? v.find(viewWithAccessibilityIdentifier: "projectPreview").text().string()) == "Saved as my-app"
            }
            try await sheet.inspection.inspect { v in
                XCTAssertEqual(try v.find(viewWithAccessibilityIdentifier: "newEnvField").textField().input(), "default")
                try v.find(viewWithAccessibilityIdentifier: "createEnvButton").button().tap()
            }
            await waitUntil("created") { bannerMessage(self.model).hasPrefix("Created my-app/default") }
        }
        XCTAssertEqual(model.path.last, .keys(EnvRef(repo: testVault, project: "my-app", env: "default")))
    }

    /// Opens the key list, then taps the button that opens `dialog`'s confirmation and its button.
    private func confirmOnKeys(_ button: String, _ confirm: String, function: String = #function) async throws {
        await openDemoKeys(model)
        let view = KeysView(ref: demoRef)
        try await ViewHosting.host(view.environment(model), function: function) {
            try await inspectUntil(view.inspection, "\(button) enabled, tapped", function: function) { v in
                let b = try v.find(viewWithAccessibilityIdentifier: button).button()
                guard try !b.isDisabled() else { return false }
                try b.tap()
                return true
            }
            try await inspectUntil(view.inspection, "the confirmation, \(confirm) tapped", function: function) { v in
                guard let c = try? v.find(viewWithAccessibilityIdentifier: confirm).button() else { return false }
                try c.tap()
                return true
            }
            await waitUntil("the action ran") { !bannerMessage(self.model).isEmpty }
        }
    }

    /// Rotate key from the key list asks first.
    func testRotateKeyAsksFirst() async throws {
        try await confirmOnKeys("rotateKeyButton", "rotateConfirmButton")
        await waitUntil("rotated: \(bannerMessage(model))") {
            bannerMessage(self.model).hasPrefix("Rotated the key of demo/default and pushed")
        }
    }

    /// Copy as .env warns first, then copies (expiring); the value is never on screen.
    func testCopyDotEnv() async throws {
        try await confirmOnKeys("copyDotEnvButton", "copyDotEnvConfirmButton")
        await waitUntil("copied: \(bannerMessage(model))") {
            bannerMessage(self.model).hasPrefix("Copied 2 secret(s) of demo/default as .env")
        }
        XCTAssertNotNil(copiedText(), "copied")
        XCTAssertFalse(showsText(keys, containing: "s3cret-value-123"))
        XCTAssertFalse(showsText(MessageBanner().environment(model), containing: "s3cret-value-123"))
    }

    /// Machines > Remove: the sheet names what it touches, rotation on by default; the machine is
    /// gone afterwards. This device has no Remove. The switch is MachinesView's @State: hosted.
    func testRemoveMachineEverywhere() async throws {
        await openRepo()
        let r = await follow(model, repoScreen, "machinesButton")
        XCTAssertEqual(r, .machines(testVault))
        let view = MachinesView(repo: testVault)
        try await ViewHosting.host(view.environment(model)) {
            try await inspectUntil(view.inspection, "Remove acme-mac enabled, tapped") { v in
                XCTAssertThrowsError(try v.find(viewWithAccessibilityIdentifier: "remove-acme-iphone-0f1e2d3c"),
                                     "no Remove for this device")
                guard let remove = try? v.find(viewWithAccessibilityIdentifier: "remove-acme-mac-AbC12_x").button(),
                      try !remove.isDisabled() else { return false }
                try remove.tap()
                return true
            }
            try await inspectUntil(view.inspection, "the sheet") { v in
                (try? v.find(viewWithAccessibilityIdentifier: "removeConfirmButton")) != nil
            }
            try await view.inspection.inspect { v in
                XCTAssertNoThrow(try v.find(viewWithAccessibilityIdentifier: "removeEnv-demo/default"))
                XCTAssertTrue(try v.find(viewWithAccessibilityIdentifier: "removeRotateToggle").toggle().isOn(),
                              "rotation is the default")
                XCTAssertTrue(try v.find(viewWithAccessibilityIdentifier: "removeExplanation").text().string()
                    .contains("rotated once"))
                try v.find(viewWithAccessibilityIdentifier: "removeConfirmButton").button().tap()
            }
            await waitUntil("removed: \(bannerMessage(self.model))") {
                bannerMessage(self.model).hasPrefix("Removed acme-mac-AbC12_x and rotated the key of demo/default; pushed")
            }
        }
        await waitUntil("the machine is gone") {
            !has(MachinesView(repo: testVault).environment(self.model), "remove-acme-mac-AbC12_x")
        }
    }

    /// Paste a .env, Check lists the names (new / replaced), Import writes them locally.
    func testImportDotEnv() async throws {
        await openDemoKeys(model)
        let r = await follow(model, keys, "importDotEnvLink")
        XCTAssertEqual(r, .importDotEnv(demoRef))
        let view = ImportDotEnvView(ref: demoRef)
        try await ViewHosting.host(view.environment(model)) {
            try await view.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "dotenvField").textField()
                    .setInput("# pasted\nexport NEW_ONE=x\nAPI_KEY='y'")
            }
            try await inspectUntil(view.inspection, "Check enabled, tapped") { v in
                let check = try v.find(viewWithAccessibilityIdentifier: "checkDotEnvButton").button()
                guard try !check.isDisabled() else { return false }
                try check.tap()
                return true
            }
            try await inspectUntil(view.inspection, "the preview") { v in
                (try? v.find(viewWithAccessibilityIdentifier: "dotenvNew")) != nil
            }
            try await view.inspection.inspect { v in
                XCTAssertEqual(try v.find(viewWithAccessibilityIdentifier: "dotenvNew").text().string(), "New: NEW_ONE")
                XCTAssertEqual(try v.find(viewWithAccessibilityIdentifier: "dotenvReplace").text().string(),
                               "Replaces: API_KEY")
                try v.find(viewWithAccessibilityIdentifier: "importDotEnvButton").button().tap()
            }
            await waitUntil("imported: \(bannerMessage(model))") {
                bannerMessage(self.model).hasPrefix("Imported 2 secret(s) into demo/default locally")
            }
        }
        await waitUntil("NEW_ONE listed") { has(self.keys, "key-NEW_ONE") }
    }
}
