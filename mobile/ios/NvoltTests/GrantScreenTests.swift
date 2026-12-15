import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// The Grant screen on the fake client: the access list (order, refused reasons, granted greyed,
/// v1 re-wrap), granting through the approval, and revoking with and without rotation. Moved from
/// NvoltUITests (testGrantScreenShowsAccess, testRevokeWithRotation,
/// testRevokeWithoutRotationShowsPending, testApproveByScanMatchGrants,
/// testApproveByScanMismatchRefuses, testRotateNowResolvesPending); AccessSyncTests,
/// RevokeAboutTests, MachineQRTests and AppGapsTests have the model.
@MainActor
final class GrantScreenTests: XCTestCase {
    private var model: AppModel!
    private var grant: some View { GrantView(ref: demoRef).environment(model) }

    override func setUp() async throws {
        try await super.setUp()
        model = AppModel.fake()
        await openDemoKeys(model)
        await follow(model, KeysView(ref: demoRef).environment(model), "grantLink")
    }

    override func tearDown() async throws {
        model = nil
        try await super.tearDown()
    }

    /// The Grant screen again on a model whose fake scanner delivers `scan`.
    private func reopen(scan: String) async {
        model = AppModel.fake(scanResult: scan)
        await openDemoKeys(model)
        await follow(model, KeysView(ref: demoRef).environment(model), "grantLink")
    }

    private static let laptopQR = "nvolt://machine?id=acme-laptop-Lp0p%2Bx1&fp=PX2W-YMBW-CDFX-KMH8-YBF0"

    /// Approve by scan (the fake scanner delivers the laptop's machine QR): the codes match, Grant
    /// is offered and grants.
    func testApproveByScanMatchGrants() async {
        await reopen(scan: Self.laptopQR)
        tapButton(grant, "approveByScanButton")
        await waitUntil("the scanner") { has(self.grant, "fakeMachineScanDeliver") }
        tapButton(grant, "fakeMachineScanDeliver")
        await waitUntil("the match") { has(self.grant, "approveMatch") }
        XCTAssertFalse(has(grant, "approveByEyeButton"))
        tapButton(grant, "approveGrantButton")
        await waitUntil("granted: \(bannerMessage(model))") {
            bannerMessage(self.model).hasPrefix("Granted acme-laptop-Lp0p+x1")
        }
    }

    /// A QR with another code than the record: no Grant, only Close; nothing granted.
    func testApproveByScanMismatchRefuses() async {
        await reopen(scan: "nvolt://machine?id=acme-laptop-Lp0p%2Bx1&fp=7151-T4PN-RHHE-HTWG-N2VY")
        tapButton(grant, "machine-acme-laptop-Lp0p+x1")
        await waitUntil("the approval") { has(self.grant, "approveScanButton") }
        tapButton(grant, "approveScanButton")
        await waitUntil("the scanner") { has(self.grant, "fakeMachineScanDeliver") }
        tapButton(grant, "fakeMachineScanDeliver")
        await waitUntil("the mismatch") { has(self.grant, "approveMismatch") }
        XCTAssertTrue(showsText(grant, containing: "The codes differ"), "mismatch reason shown")
        XCTAssertFalse(has(grant, "approveGrantButton"))
        XCTAssertFalse(has(grant, "approveByEyeButton"))
        tapButton(grant, "approveCloseButton")
        await waitUntil("closed") { !has(self.grant, "approveCloseButton") }
        XCTAssertTrue(has(grant, "machine-acme-laptop-Lp0p+x1"), "still not granted")
    }

    func testGrantScreenShowsAccess() async {
        XCTAssertTrue(has(grant, "machine-acme-laptop-Lp0p+x1"))
        XCTAssertFalse(try element(grant, "machine-acme-laptop-Lp0p+x1")?.button().isDisabled() ?? true)
        XCTAssertTrue(text(grant, "reason-acme-pc-NoPQ123").contains("pqvolt machine upgrade"))
        XCTAssertFalse(has(grant, "machine-acme-pc-NoPQ123"), "refused machines are not selectable")
        XCTAssertEqual(text(grant, "access-acme-mac-AbC12_x"), "has access (v1, rsa-oaep-sha256)")
        // The classical scheme per machine: in the access label, or (no access) in the machine caption.
        XCTAssertEqual(text(grant, "access-acme-srv-X25k9q1"), "has access (classical-v1, x25519)")
        XCTAssertFalse(has(grant, "rewrap-acme-srv-X25k9q1"), "no ML-KEM: no re-wrap")
        XCTAssertTrue(text(grant, "machineInfo-acme-pc-NoPQ123").hasSuffix("· rsa-oaep-sha256"),
                      text(grant, "machineInfo-acme-pc-NoPQ123"))
        XCTAssertFalse(has(grant, "machine-acme-mac-AbC12_x"), "granted machines are not selectable")
        XCTAssertFalse(has(grant, "grantButton"), "a tap on the machine grants it, no extra button")

        // The machine code is on every row; a tap opens the approval, it does not grant yet.
        XCTAssertEqual(text(grant, "machineCode-acme-laptop-Lp0p+x1"), "code PX2W-YMBW-CDFX-KMH8-YBF0")
        tapButton(grant, "machine-acme-laptop-Lp0p+x1")
        await waitUntil("the approval") { has(self.grant, "approveCode") }
        XCTAssertEqual(text(grant, "approveCode"), "PX2W-YMBW-CDFX-KMH8-YBF0")
        tapButton(grant, "approveByEyeButton")
        await waitUntil("granted") { bannerMessage(self.model).hasPrefix("Granted acme-laptop-Lp0p+x1") }
        await waitUntil("the laptop's access") {
            text(self.grant, "access-acme-laptop-Lp0p+x1") == "has access (hybrid v2, p256-ecdh)"
        }

        await tapWhenEnabled(grant, "rewrap-acme-mac-AbC12_x")
        await waitUntil("re-wrapped") { bannerMessage(self.model).hasPrefix("Re-wrapped acme-mac-AbC12_x as v2") }
        await waitUntil("the mac's access") {
            text(self.grant, "access-acme-mac-AbC12_x") == "has access (hybrid v2, rsa-oaep-sha256)"
        }
        XCTAssertFalse(has(grant, "rewrap-acme-mac-AbC12_x"))
    }

    /// Selects acme-mac and opens the revoke sheet (GrantView's @State: hosted).
    /// `function`: the hosting test (ViewHosting keys the hosted environment by it).
    private func selectMacAndOpenRevoke(_ view: GrantView, function: String = #function) async throws {
        try await view.inspection.inspect(function: function) { v in
            XCTAssertTrue(try v.find(viewWithAccessibilityIdentifier: "revokeButton").button().isDisabled(),
                          "nothing selected yet")
            XCTAssertThrowsError(try v.find(button: "Revoke without rotating"), "one button; the sheet's switch chooses")
            try v.find(viewWithAccessibilityIdentifier: "select-acme-mac-AbC12_x").button().tap()
        }
        try await inspectUntil(view.inspection, "selected, Revoke enabled", function: function) { v in
            let select = try v.find(viewWithAccessibilityIdentifier: "select-acme-mac-AbC12_x")
            guard try select.accessibilityValue().string() == "selected" else { return false }
            let revoke = try v.find(viewWithAccessibilityIdentifier: "revokeButton").button()
            guard try !revoke.isDisabled() else { return false }
            try revoke.tap()
            return true
        }
        try await inspectUntil(view.inspection, "the revoke sheet", function: function) { v in
            (try? v.find(viewWithAccessibilityIdentifier: "revokeConfirmButton")) != nil
        }
    }

    func testRevokeWithRotation() async throws {
        let view = GrantView(ref: demoRef)
        try await ViewHosting.host(view.environment(model)) {
            try await selectMacAndOpenRevoke(view)
            try await view.inspection.inspect { v in
                XCTAssertTrue(try v.find(viewWithAccessibilityIdentifier: "rotateToggle").toggle().isOn(),
                              "rotation is the default")
                XCTAssertTrue(try v.find(viewWithAccessibilityIdentifier: "revokeExplanation").text().string()
                    .contains("rotated"))
                try v.find(viewWithAccessibilityIdentifier: "revokeConfirmButton").button().tap()
            }
            await waitUntil("revoked") { bannerMessage(self.model).hasPrefix("Revoked acme-mac-AbC12_x") }
        }
        XCTAssertFalse(has(grant, "access-acme-mac-AbC12_x"))
        XCTAssertFalse(has(grant, "rotationPending"))
    }

    func testRevokeWithoutRotationShowsPending() async throws {
        let view = GrantView(ref: demoRef)
        try await ViewHosting.host(view.environment(model)) {
            try await selectMacAndOpenRevoke(view)
            try await view.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "rotateToggle").toggle().tap()
            }
            try await inspectUntil(view.inspection, "rotation off, the warning") { v in
                guard try !v.find(viewWithAccessibilityIdentifier: "rotateToggle").toggle().isOn() else { return false }
                return try v.find(viewWithAccessibilityIdentifier: "revokeExplanation").text().string()
                    .contains("still know the old key until you rotate")
            }
            try await view.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "revokeConfirmButton").button().tap()
            }
            await waitUntil("revoked") { !bannerMessage(self.model).isEmpty }
        }
        await waitUntil("the banner") { has(self.grant, "rotationPending") }
        XCTAssertEqual(text(grant, "rotationPending"), "Rotation pending: acme-mac-AbC12_x")
        // Back on the key list too.
        model.path.removeLast()
        XCTAssertTrue(has(KeysView(ref: demoRef).environment(model), "rotationPending"))
    }

    /// Revoke without rotation, then "Rotate key now" on the key list's banner clears it.
    func testRotateNowResolvesPending() async throws {
        let view = GrantView(ref: demoRef)
        try await ViewHosting.host(view.environment(model)) {
            try await selectMacAndOpenRevoke(view)
            try await view.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "rotateToggle").toggle().tap()
            }
            try await inspectUntil(view.inspection, "rotation off, Revoke tapped") { v in
                guard try !v.find(viewWithAccessibilityIdentifier: "rotateToggle").toggle().isOn() else { return false }
                try v.find(viewWithAccessibilityIdentifier: "revokeConfirmButton").button().tap()
                return true
            }
            await waitUntil("revoked") { bannerMessage(self.model).hasPrefix("Revoked acme-mac-AbC12_x") }
        }
        model.path.removeLast() // back to the key list
        let keys = KeysView(ref: demoRef).environment(model)
        XCTAssertTrue(has(keys, "rotationPending"))
        await tapWhenEnabled(keys, "rotateNowButton")
        await waitUntil("rotated: \(bannerMessage(model))") {
            bannerMessage(self.model).hasPrefix("Rotated the key of demo/default")
        }
        await waitUntil("the banner gone") { !has(keys, "rotationPending") }
    }
}
