import XCTest

/// Drives the real SwiftUI screens against the in-app fake client
/// (launch argument `-uiTestFakeClient`, ruling R5): no Secure Enclave, no
/// network. Fake data: see Nvolt/Client/FakeVaultClient.swift.
/// Only what needs the real app process stays here: launch and navigation, the
/// system pasteboard's expiry, the real background and the cover window. The
/// screens' behaviour and layout are NvoltTests screen and snapshot tests
/// (*ScreenTests, *SnapshotTests; 2026-12 iOS test speed plan).
@MainActor
final class NvoltUITests: XCTestCase {
    private let timeout: TimeInterval = 10
    private var app: XCUIApplication!

    override func setUp() async throws {
        try await super.setUp()
        continueAfterFailure = false
        app = XCUIApplication()
    }

    /// Launches on the fake client, with `extra` launch arguments.
    private func launch(extra: [String] = []) {
        app.launchArguments = ["-uiTestFakeClient"] + extra
        app.launch()
    }

    override func tearDown() async throws {
        app.terminate()
        app = nil
        try await super.tearDown()
    }

    private func tap(_ element: XCUIElement, file: StaticString = #filePath, line: UInt = #line) {
        XCTAssertTrue(element.waitForExistence(timeout: timeout), "missing \(element)", file: file, line: line)
        element.tap()
    }

    /// Repos -> repo -> project -> environment -> keys of the fake test vault.
    private func openKeys() {
        launch()
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        tap(app.buttons["project-demo"])
        tap(app.buttons["env-default"])
    }

    func testNavigatesRepoToKeys() {
        openKeys()
        XCTAssertTrue(app.buttons["key-API_KEY"].waitForExistence(timeout: timeout))
        XCTAssertTrue(app.buttons["key-DB_URL"].exists)
        // Names only: no value is on screen in the key list.
        XCTAssertFalse(app.staticTexts["s3cret-value-123"].exists)
    }

    /// Copy puts the value on the pasteboard with an expiry; it is gone after
    /// the timeout (shortened to 3 s by `-uiTestClipboardSeconds`; 60 s in
    /// the app). rc2 item 27 G.
    func testCopyExpiresFromClipboard() {
        UIPasteboard.general.items = [] // the runner may write; only reading prompts
        launch(extra: ["-uiTestClipboardSeconds", "3"])
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        tap(app.buttons["project-demo"])
        tap(app.buttons["env-default"])
        tap(app.buttons["key-API_KEY"])
        tap(app.buttons["revealButton"])
        XCTAssertTrue(app.staticTexts["secretValue"].waitForExistence(timeout: timeout))
        tap(app.buttons["copyButton"])
        let message = app.staticTexts["messageText"]
        XCTAssertTrue(message.waitForExistence(timeout: timeout))
        XCTAssertEqual(message.label, "Copied. The clipboard clears in 3 s.")
        // hasStrings is a detection API: no paste prompt for the runner.
        XCTAssertTrue(UIPasteboard.general.hasStrings, "the copied value is on the pasteboard")
        let gone = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in !UIPasteboard.general.hasStrings },
                                             object: nil)
        XCTAssertEqual(XCTWaiter().wait(for: [gone], timeout: 15), .completed, "the pasteboard item did not expire")
    }
    // MARK: - 25.3 Edit and Show QR

    /// The "New value" text view (vertical-axis TextField).
    private var valueField: XCUIElement {
        app.descendants(matching: .any).matching(identifier: "valueField").firstMatch
    }

    /// Waits until the New value draft no longer holds the secret.
    private func waitDraftCleared(_ why: String, file: StaticString = #filePath, line: UInt = #line) {
        let cleared = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
            (self.valueField.value as? String) != "s3cret-value-123"
        }, object: nil)
        XCTAssertEqual(XCTWaiter().wait(for: [cleared], timeout: timeout), .completed,
                       "\(why): draft still \(String(describing: valueField.value))", file: file, line: line)
    }

    private func openSecretAndEdit() {
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        tap(app.buttons["project-demo"])
        tap(app.buttons["env-default"])
        tap(app.buttons["key-API_KEY"])
        XCTAssertTrue(app.buttons["revealButton"].waitForExistence(timeout: timeout))
        XCTAssertFalse(app.buttons["editButton"].exists, "Edit is shown only while the value is revealed")
        tap(app.buttons["revealButton"])
        tap(app.buttons["editButton"])
        XCTAssertEqual(valueField.value as? String, "s3cret-value-123", "Edit fills New value")
    }

    /// The 30 s auto-hide (3 s here) drops the Edit draft; background does too.
    func testEditDraftClearedOnAutoHideAndBackground() {
        launch(extra: ["-uiTestRevealSeconds", "3"])
        openSecretAndEdit()
        waitDraftCleared("auto-hide")
        XCTAssertFalse(app.staticTexts["secretValue"].exists)

        tap(app.buttons["revealButton"])
        tap(app.buttons["editButton"])
        XCUIDevice.shared.press(.home)
        app.activate()
        waitDraftCleared("background")
    }

    /// Review 25.4 D-L3: with a sheet open, leaving and coming back to the
    /// app drops the cover window again: the sheet is usable.
    func testSheetUsableAfterBackground() {
        launch()
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        tap(app.buttons["machinesButton"])
        tap(app.buttons["remove-acme-mac-AbC12_x"])
        XCTAssertTrue(app.navigationBars["Remove machine?"].waitForExistence(timeout: timeout))
        XCUIDevice.shared.press(.home)
        XCTAssertTrue(app.wait(for: .runningBackground, timeout: timeout))
        app.activate()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: timeout))
        XCTAssertFalse(app.otherElements["privacyCover"].waitForExistence(timeout: 2), "cover gone when active")
        let toggle = app.switches["removeRotateToggle"]
        XCTAssertTrue(toggle.waitForExistence(timeout: timeout))
        XCTAssertTrue(toggle.isHittable, "the sheet is not covered")
    }
}
