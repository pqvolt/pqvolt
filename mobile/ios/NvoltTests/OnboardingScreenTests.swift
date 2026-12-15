import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// Join (name prefill with the device word, validation, the machine ID), adding a repo from a QR
/// code (fake scanner, the token never shown) and the token error's way to Settings, on the fake
/// client. Moved from NvoltUITests (testJoinShowsMachineId, testJoinNameIsEditableAndValidated,
/// testScanQRConfirmAddsRepo, testScanBadQRFromSettingsChangesNothing,
/// testTokenErrorPointsToSettings); OnboardingTests and RepoTokenTests have the model.
/// JoinSnapshotTests has the Join layout at iPhone and iPad sizes.
@MainActor
final class OnboardingScreenTests: XCTestCase {
    private let newVault = "vanlid_new-vault"
    private var model: AppModel!
    private var repos: some View { ReposView().environment(model) }
    private var banner: some View { MessageBanner().environment(model) }
    private var sheet: some View { OnboardingSheet().environment(model) }
    private var settings: some View {
        settingsScreen(model: model,
                       updates: UpdateModel(checker: FakeUpdateChecker(mode: "none"), channels: MemoryUpdateChannelStore(),
                                            isDev: false),
                       appLock: AppLock(store: MemoryAppLockStore(), auth: FakeAppLockAuth()))
    }

    override func tearDown() async throws {
        model = nil
        try await super.tearDown()
    }

    private func launch(scan: String? = nil, device: String = "iPhone") async {
        model = AppModel.fake(scanResult: scan, device: DeviceInfo(model: device))
        await model.loadRepos() // ReposView's task
    }

    /// Repos -> the new vault (RepoView's task) -> Join.
    private func openJoin(file: StaticString = #filePath, line: UInt = #line) async {
        XCTAssertTrue(has(repos, "repo-\(newVault)"), file: file, line: line)
        model.path.append(.repo(newVault)) // the tapped link
        await model.openRepo(newVault) // RepoView's task
        XCTAssertTrue(has(RepoView(repo: newVault).environment(model), "joinButton"), file: file, line: line)
    }

    /// The device word Go derives from UIDevice.model: "iphone" on an iPhone, "ipad" on an iPad,
    /// where the app runs natively (rc2 item 23 B). Both, on every run.
    func testJoinShowsMachineId() async throws {
        for (device, word) in [("iPhone", "iphone"), ("iPad", "ipad")] {
            await launch(device: device)
            await openJoin()
            let view = JoinView(repo: newVault)
            try await ViewHosting.host(view.environment(model)) {
                // Prefilled from the repo's shared prefix ("acme-") + the device word.
                try await inspectUntil(view.inspection, "the name acme-\(word)") { v in
                    let name = try v.find(viewWithAccessibilityIdentifier: "machineNameField").textField().input()
                    guard name == "acme-\(word)" else { return false }
                    try v.find(viewWithAccessibilityIdentifier: "confirmJoinButton").button().tap()
                    return true
                }
                await waitUntil("joined") { self.model.justJoined[self.newVault] != nil }
                try await view.inspection.inspect { v in
                    let id = try v.find(viewWithAccessibilityIdentifier: "joinMachineID").text().string()
                    XCTAssertTrue(id.hasPrefix("acme-\(word)-"), "machine ID was \(id)")
                    XCTAssertEqual(id.count, "acme-\(word)-".count + 7, "machine ID was \(id)")
                    let hint = try v.find(viewWithAccessibilityIdentifier: "grantHint").text().string()
                    XCTAssertTrue(hint.contains("grant \(id)"), "hint was \(hint)")
                }
            }
        }
    }

    func testJoinNameIsEditableAndValidated() async throws {
        await launch()
        await openJoin()
        let view = JoinView(repo: newVault)
        try await ViewHosting.host(view.environment(model)) {
            try await view.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "machineNameField").textField().setInput("my/phone")
            }
            try await inspectUntil(view.inspection, "the name error") { v in
                (try? v.find(viewWithAccessibilityIdentifier: "machineNameError")) != nil
            }
            try await view.inspection.inspect { v in
                XCTAssertTrue(try v.find(viewWithAccessibilityIdentifier: "confirmJoinButton").button().isDisabled())
                try v.find(viewWithAccessibilityIdentifier: "machineNameField").textField().setInput("my-phone")
            }
            try await inspectUntil(view.inspection, "the name error gone, Join enabled") { v in
                guard (try? v.find(viewWithAccessibilityIdentifier: "machineNameError")) == nil else { return false }
                let join = try v.find(viewWithAccessibilityIdentifier: "confirmJoinButton").button()
                guard try !join.isDisabled() else { return false }
                try join.tap()
                return true
            }
            await waitUntil("joined") { self.model.justJoined[self.newVault] != nil }
            try await view.inspection.inspect { v in
                let id = try v.find(viewWithAccessibilityIdentifier: "joinMachineID").text().string()
                XCTAssertTrue(id.hasPrefix("my-phone-"), "machine ID was \(id)")
            }
        }
    }

    func testScanQRConfirmAddsRepo() async {
        await launch(scan: "nvolt://add?repo=https%3A%2F%2Fgithub.com%2Fvanlid%2Fqr-vault&token=ghp_uiTestToken123")
        tapButton(repos, "scanQRButton")
        XCTAssertTrue(model.scanning, "the scanner sheet")
        tapButton(sheet, "fakeScanDeliver")
        XCTAssertEqual(text(sheet, "linkRepo"), "https://github.com/vanlid/qr-vault")
        XCTAssertTrue(has(sheet, "linkTokenNotice"))
        for (name, view) in [("sheet", AnyView(sheet)), ("repos", AnyView(repos)), ("banner", AnyView(banner))] {
            XCTAssertFalse(showsText(view, containing: "ghp_uiTestToken123"), "the token must never be shown (\(name))")
        }
        // Nothing is added before confirming.
        XCTAssertFalse(has(repos, "repo-vanlid_qr-vault"))
        tapButton(sheet, "confirmLinkButton")
        await waitUntil("the repo is added") { has(self.repos, "repo-vanlid_qr-vault") }
        XCTAssertTrue(text(settings, "tokenStatus").hasPrefix("A token is stored"), text(settings, "tokenStatus"))
    }

    func testScanBadQRFromSettingsChangesNothing() async {
        await launch(scan: "https://example.com/not-nvolt")
        tapButton(settings, "scanQRSettingsButton")
        XCTAssertTrue(model.scanning, "the scanner sheet")
        tapButton(sheet, "fakeScanDeliver")
        let message = bannerMessage(model)
        XCTAssertTrue(message.contains("not a pqvolt QR code"), "message was \(message)")
        XCTAssertFalse(has(sheet, "linkRepo"))
        XCTAssertTrue(text(settings, "tokenStatus").hasPrefix("No token stored"), text(settings, "tokenStatus"))
    }

    func testTokenErrorPointsToSettings() async {
        await launch()
        XCTAssertTrue(has(repos, "repo-vanlid_broken-token"))
        model.path.append(.repo("vanlid_broken-token")) // the tapped link
        await model.openRepo("vanlid_broken-token") // RepoView's task
        let message = bannerMessage(model)
        XCTAssertTrue(message.contains("GitHub token"), "message was \(message)")
        tapButton(banner, "openSettingsButton")
        XCTAssertEqual(model.path.last, .settings)
        XCTAssertTrue(has(settings, "tokenField"))
    }
}
