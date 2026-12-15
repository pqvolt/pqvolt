import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// Show QR (the repo's onboarding code) on the fake client with a stored GitHub token: repo only by
/// default, the token toggle's warning, off again when reopened, refused without the
/// screenshot-hidden layer, and a cancelled Face ID keeps it repo only. Moved from NvoltUITests
/// (testShowQRTokenToggleDefaultsOff, testShowQRTokenRefusedWithoutScreenshotHiding,
/// testShowQRTokenNeedsFaceID, testShowQRWithoutTokenStaysRepoOnly); EditQRTests has the model.
@MainActor
final class ShowQRScreenTests: XCTestCase {
    private var model: AppModel!
    private var qr: some View { RepoQRView(repo: testVault).environment(model) }
    private var code: String { axValue(qr, "repoQRCode") }
    private var tokenOn: Bool { (try? element(qr, "includeTokenToggle")?.toggle().isOn()) ?? false }

    override func tearDown() async throws {
        model = nil
        UserDefaults.standard.removeObject(forKey: "uiTestNoScreenshotHiding")
        try await super.tearDown()
    }

    private func open(token: String? = "github_pat_UITEST123", confirmCancels: Bool = false,
                      file: StaticString = #filePath, line: UInt = #line) async {
        model = AppModel.fake(token: token, confirmCancels: confirmCancels)
        await model.loadRepos()
        await follow(model, ReposView().environment(model), "repo-\(testVault)", file: file, line: line)
        await follow(model, RepoView(repo: testVault).environment(model), "showQRButton", file: file, line: line)
        XCTAssertEqual(model.path.last, .repoQR(testVault), file: file, line: line)
    }

    private func toggleToken() {
        do {
            try XCTUnwrap(element(qr, "includeTokenToggle")).toggle().tap()
        } catch {
            XCTFail("toggle: \(error)")
        }
    }

    /// Show QR: repo only by default; the token toggle shows the warning and is off again when the
    /// screen is opened again.
    func testShowQRTokenToggleDefaultsOff() async {
        await open()
        XCTAssertEqual(code, "repo only")
        XCTAssertTrue(has(qr, "includeTokenToggle"))
        XCTAssertFalse(tokenOn, "off when the screen opens")
        XCTAssertFalse(has(qr, "tokenWarning"))

        toggleToken()
        await waitUntil("on") { self.tokenOn }
        XCTAssertTrue(text(qr, "tokenWarning").contains("photographs"))
        XCTAssertEqual(code, "repo and token")
        // The token is never on screen as text.
        XCTAssertFalse(showsText(qr, containing: "UITEST123"))

        // Back, then Show QR again.
        model.path.removeLast()
        await follow(model, RepoView(repo: testVault).environment(model), "showQRButton")
        XCTAssertFalse(tokenOn, "off again when the screen opens again")
        XCTAssertEqual(code, "repo only")
    }

    /// Review 25.4 D-L6: where iOS gives no screenshot-hidden layer, the token QR is not drawn and a
    /// visible warning says why; repo-only still draws. The layer's availability seam is the
    /// Debug default `uiTestNoScreenshotHiding` (ScreenshotHidden.isAvailable), removed in tearDown.
    func testShowQRTokenRefusedWithoutScreenshotHiding() async {
        UserDefaults.standard.set(true, forKey: "uiTestNoScreenshotHiding")
        await open()
        XCTAssertEqual(code, "repo only")
        toggleToken()
        await waitUntil("refused, value \(code)") { self.code == "not shown" }
        let label = axLabel(qr, "repoQRCode")
        XCTAssertTrue(label.contains("does not let pqvolt keep the code out of screenshots"), label)
    }

    /// Cancelling the Face ID confirmation leaves the code repo-only.
    func testShowQRTokenNeedsFaceID() async {
        await open(confirmCancels: true)
        toggleToken()
        await waitUntil("the message") { !bannerMessage(self.model).isEmpty }
        let message = bannerMessage(model)
        XCTAssertTrue(message.contains("Face ID cancelled"), "message was \(message)")
        XCTAssertFalse(tokenOn)
        XCTAssertFalse(has(qr, "tokenWarning"))
        XCTAssertEqual(code, "repo only")
    }

    /// Without a stored GitHub token the toggle stays off and says why.
    func testShowQRWithoutTokenStaysRepoOnly() async {
        await open(token: nil)
        toggleToken()
        await waitUntil("the message") { !bannerMessage(self.model).isEmpty }
        let message = bannerMessage(model)
        XCTAssertTrue(message.contains("No GitHub token"), "message was \(message)")
        XCTAssertFalse(tokenOn)
    }
}
