import XCTest

/// Drives the real SwiftUI screens against the in-app fake client
/// (launch argument `-uiTestFakeClient`, ruling R5): no Secure Enclave, no
/// network. Fake data: see Nvolt/Client/FakeVaultClient.swift.
@MainActor
final class NvoltUITests: XCTestCase {
    private let timeout: TimeInterval = 10
    private var app: XCUIApplication!

    override func setUp() async throws {
        try await super.setUp()
        continueAfterFailure = false
        app = XCUIApplication()
    }

    /// Launches on the fake client; `scan` is what the fake QR scanner
    /// delivers (launch argument `-uiTestScanResult`).
    private func launch(scan: String? = nil, extra: [String] = []) {
        app.launchArguments = ["-uiTestFakeClient"] + (scan.map { ["-uiTestScanResult", $0] } ?? []) + extra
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

    /// Scrolls the list up until `element` is on screen (List rows below the
    /// fold are not created yet; the Grant list is longer than a phone screen).
    private func scrollTo(_ element: XCUIElement) {
        app.scrollClear(element)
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

    /// Without a stored GitHub token the toggle stays off and says why.
    func testShowQRWithoutTokenStaysRepoOnly() {
        launch()
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        tap(app.buttons["showQRButton"])
        let toggle = app.switches["includeTokenToggle"]
        XCTAssertTrue(toggle.waitForExistence(timeout: timeout))
        toggle.coordinate(withNormalizedOffset: CGVector(dx: 0.93, dy: 0.5)).tap()
        let message = app.staticTexts["messageText"]
        XCTAssertTrue(message.waitForExistence(timeout: timeout))
        XCTAssertTrue(message.label.contains("No GitHub token"), "message was \(message.label)")
        XCTAssertEqual(toggle.value as? String, "0")
    }

    // MARK: - 25.3 machine QR for approving

    private static let laptopQR = "nvolt://machine?id=acme-laptop-Lp0p%2Bx1&fp=PX2W-YMBW-CDFX-KMH8-YBF0"

    private func openGrant(scan: String) {
        launch(scan: scan)
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        tap(app.buttons["project-demo"])
        tap(app.buttons["env-default"])
        tap(app.buttons["grantLink"])
    }

    /// Approve by scan (the fake scanner delivers the laptop's machine QR):
    /// the codes match, Grant is offered and grants.
    func testApproveByScanMatchGrants() {
        openGrant(scan: Self.laptopQR)
        tap(app.buttons["approveByScanButton"])
        tap(app.buttons["fakeMachineScanDeliver"])
        XCTAssertTrue(app.descendants(matching: .any).matching(identifier: "approveMatch").firstMatch.waitForExistence(timeout: timeout))
        XCTAssertFalse(app.buttons["approveByEyeButton"].exists)
        tap(app.buttons["approveGrantButton"])
        let message = app.staticTexts["messageText"]
        XCTAssertTrue(message.waitForExistence(timeout: timeout))
        XCTAssertTrue(message.label.hasPrefix("Granted acme-laptop-Lp0p+x1"), "message was \(message.label)")
    }

    /// A QR with another code than the record: no Grant, only Close; nothing granted.
    func testApproveByScanMismatchRefuses() {
        openGrant(scan: "nvolt://machine?id=acme-laptop-Lp0p%2Bx1&fp=7151-T4PN-RHHE-HTWG-N2VY")
        tap(app.buttons["machine-acme-laptop-Lp0p+x1"])
        tap(app.buttons["approveScanButton"])
        tap(app.buttons["fakeMachineScanDeliver"])
        XCTAssertTrue(app.descendants(matching: .any).matching(identifier: "approveMismatch").firstMatch
            .waitForExistence(timeout: timeout))
        let why = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "The codes differ")).firstMatch
        XCTAssertTrue(why.waitForExistence(timeout: timeout), "mismatch reason shown")
        XCTAssertFalse(app.buttons["approveGrantButton"].exists)
        XCTAssertFalse(app.buttons["approveByEyeButton"].exists)
        tap(app.buttons["approveCloseButton"])
        XCTAssertTrue(app.buttons["machine-acme-laptop-Lp0p+x1"].waitForExistence(timeout: timeout), "still not granted")
    }

    /// This device's code: QR and code from its own keys (fake: one "Face ID").
    func testMachineQRShowsOwnCode() {
        launch()
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        tap(app.buttons["machineQRButton"])
        let code = app.staticTexts["ownMachineCode"]
        XCTAssertTrue(code.waitForExistence(timeout: timeout))
        XCTAssertEqual(code.label, "S3TT-JA99-0ZVC-ZBZF-X15A")
        XCTAssertTrue(app.descendants(matching: .any)["machineQRCode"].exists)
        XCTAssertFalse(app.descendants(matching: .any)["ownMachineWarning"].exists)
        // A10: this device's protection tags (fake: Secure Enclave + Keychain sealer)
        XCTAssertEqual(app.staticTexts["ownProtectionTags"].label, "Protection: [hw, pq:keychain]")
    }

    /// V15: Remove repo asks first, then the repo is gone from the list.
    func testRemoveRepo() {
        launch()
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        let remove = app.buttons["removeRepoButton"]
        XCTAssertTrue(app.staticTexts["joinedAs"].waitForExistence(timeout: timeout))
        app.swipeUp() // the last row: off the home-indicator edge
        scrollTo(remove)
        let enabled = XCTNSPredicateExpectation(predicate: NSPredicate(format: "enabled == true"), object: remove)
        XCTAssertEqual(XCTWaiter().wait(for: [enabled], timeout: timeout), .completed, "Remove repo stays disabled")
        tap(remove)
        tap(app.buttons["removeRepoConfirmButton"].firstMatch)
        XCTAssertTrue(app.buttons["repo-vanlid_new-vault"].waitForExistence(timeout: timeout))
        XCTAssertFalse(app.buttons["repo-vanlid_nvolt-test-vault"].exists)
    }

    // MARK: 25.3 app gaps (new project / environment, rotate, remove machine, .env)

    private func waitForMessage(beginning prefix: String, file: StaticString = #filePath, line: UInt = #line) {
        let message = app.staticTexts["messageText"]
        let done = XCTNSPredicateExpectation(predicate: NSPredicate(format: "label BEGINSWITH %@", prefix), object: message)
        XCTAssertEqual(XCTWaiter().wait(for: [done], timeout: timeout), .completed,
                       "message: \(message.exists ? message.label : "none")", file: file, line: line)
    }

    /// New environment: name checked live by Go's rule, created (one Face ID
    /// in the app, none on the fake), pushed, and its key list opens unlocked.
    func testNewEnvironmentCreatesAndOpensKeys() {
        launch()
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        tap(app.buttons["project-demo"])
        tap(app.buttons["newEnvButton"])
        let field = app.textFields["newEnvField"]
        XCTAssertTrue(field.waitForExistence(timeout: timeout))
        field.tap()
        field.typeText("a/b")
        XCTAssertTrue(app.staticTexts["envError"].waitForExistence(timeout: timeout))
        XCTAssertFalse(app.buttons["createEnvButton"].isEnabled)
        for _ in 0..<3 { field.typeText(XCUIKeyboardKey.delete.rawValue) }
        field.typeText("staging")
        tap(app.buttons["createEnvButton"])
        waitForMessage(beginning: "Created demo/staging")
        XCTAssertTrue(app.navigationBars["demo/staging"].waitForExistence(timeout: timeout))
        XCTAssertEqual(app.staticTexts["lockState"].label, "Unlocked")
    }

    /// New project: the name is shown as Go will save it.
    func testNewProjectShowsSavedName() {
        launch()
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        tap(app.buttons["newProjectButton"])
        let field = app.textFields["newProjectField"]
        XCTAssertTrue(field.waitForExistence(timeout: timeout))
        field.tap()
        field.typeText("My App")
        let preview = app.staticTexts["projectPreview"]
        XCTAssertTrue(preview.waitForExistence(timeout: timeout))
        XCTAssertEqual(preview.label, "Saved as my-app")
        XCTAssertEqual(app.textFields["newEnvField"].value as? String, "default")
        tap(app.buttons["createEnvButton"])
        waitForMessage(beginning: "Created my-app/default")
        XCTAssertTrue(app.navigationBars["my-app/default"].waitForExistence(timeout: timeout))
    }

    /// Revoke without rotation, then "Rotate key now" on the banner clears it.
    func testRotateNowResolvesPending() {
        openKeys()
        tap(app.buttons["grantLink"])
        tap(app.buttons["select-acme-mac-AbC12_x"])
        scrollTo(app.buttons["revokeButton"])
        tap(app.buttons["revokeButton"])
        let toggle = app.switches["rotateToggle"]
        XCTAssertTrue(toggle.waitForExistence(timeout: timeout))
        toggle.coordinate(withNormalizedOffset: CGVector(dx: 0.93, dy: 0.5)).tap()
        tap(app.buttons["revokeConfirmButton"])
        waitForMessage(beginning: "Revoked acme-mac-AbC12_x")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.staticTexts["rotationPending"].waitForExistence(timeout: timeout))
        tap(app.buttons["rotateNowButton"])
        waitForMessage(beginning: "Rotated the key of demo/default")
        let gone = XCTNSPredicateExpectation(predicate: NSPredicate(format: "exists == false"),
                                             object: app.staticTexts["rotationPending"])
        XCTAssertEqual(XCTWaiter().wait(for: [gone], timeout: timeout), .completed)
    }

    /// Rotate key from the key list asks first.
    func testRotateKeyAsksFirst() {
        openKeys()
        let rotate = app.buttons["rotateKeyButton"]
        scrollTo(rotate)
        tap(rotate)
        tap(app.buttons["rotateConfirmButton"].firstMatch)
        waitForMessage(beginning: "Rotated the key of demo/default and pushed")
    }

    /// Machines > Remove: the sheet names what it touches, rotation on by
    /// default; the machine is gone afterwards. This device has no Remove.
    func testRemoveMachineEverywhere() {
        launch()
        tap(app.buttons["repo-vanlid_nvolt-test-vault"])
        let machines = app.buttons["machinesButton"]
        XCTAssertTrue(machines.waitForExistence(timeout: timeout))
        machines.tap()
        XCTAssertTrue(app.buttons["remove-acme-mac-AbC12_x"].waitForExistence(timeout: timeout))
        XCTAssertFalse(app.buttons["remove-acme-iphone-0f1e2d3c"].exists, "no Remove for this device")
        tap(app.buttons["remove-acme-mac-AbC12_x"])
        XCTAssertTrue(app.navigationBars["Remove machine?"].waitForExistence(timeout: timeout))
        XCTAssertTrue(app.staticTexts["removeEnv-demo/default"].exists)
        XCTAssertEqual(app.switches["removeRotateToggle"].value as? String, "1", "rotation is the default")
        XCTAssertTrue(app.staticTexts["removeExplanation"].label.contains("rotated once"))
        scrollTo(app.buttons["removeConfirmButton"])
        tap(app.buttons["removeConfirmButton"])
        waitForMessage(beginning: "Removed acme-mac-AbC12_x and rotated the key of demo/default; pushed")
        let gone = XCTNSPredicateExpectation(predicate: NSPredicate(format: "exists == false"),
                                             object: app.buttons["remove-acme-mac-AbC12_x"])
        XCTAssertEqual(XCTWaiter().wait(for: [gone], timeout: timeout), .completed)
    }

    /// Paste a .env, Check lists the names (new / replaced), Import writes them locally.
    func testImportDotEnv() {
        openKeys()
        let link = app.buttons["importDotEnvLink"]
        scrollTo(link)
        tap(link)
        let field = app.textFields["dotenvField"]
        XCTAssertTrue(field.waitForExistence(timeout: timeout))
        field.tap()
        field.typeText("# pasted\nexport NEW_ONE=x\nAPI_KEY='y'")
        tap(app.buttons["checkDotEnvButton"])
        XCTAssertTrue(app.staticTexts["dotenvNew"].waitForExistence(timeout: timeout))
        XCTAssertEqual(app.staticTexts["dotenvNew"].label, "New: NEW_ONE")
        XCTAssertEqual(app.staticTexts["dotenvReplace"].label, "Replaces: API_KEY")
        tap(app.buttons["importDotEnvButton"])
        waitForMessage(beginning: "Imported 2 secret(s) into demo/default locally")
        XCTAssertTrue(app.buttons["key-NEW_ONE"].waitForExistence(timeout: timeout))
    }

    /// Copy as .env warns first, then copies (expiring); the value is never on screen.
    func testCopyDotEnv() {
        UIPasteboard.general.items = []
        openKeys()
        let copy = app.buttons["copyDotEnvButton"]
        scrollTo(copy)
        tap(copy)
        tap(app.buttons["copyDotEnvConfirmButton"].firstMatch) // the action sheet lists it twice on some devices
        waitForMessage(beginning: "Copied 2 secret(s) of demo/default as .env")
        XCTAssertTrue(UIPasteboard.general.hasStrings)
        XCTAssertFalse(app.staticTexts["s3cret-value-123"].exists)
    }
}
