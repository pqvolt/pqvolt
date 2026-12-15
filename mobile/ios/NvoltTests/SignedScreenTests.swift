import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// S5 (signed vaults, 25.4) on the fake client: the QR's vault ID pins without a sheet, a manual
/// add shows the trust sheet, unverified keys are marked, a grant of a non-member asks before it
/// vouches, a pending machine can be vouched for. Moved from SignedUITests; SignedClientTests,
/// VaultTrustTests and UnverifiedTests have the model, the RealCore signed XCUITests the real core.
///
/// Navigation: a NavigationLink is checked on its screen, then the destination's own `.task`
/// loader runs (what opening it does); the real navigation stays in testNavigatesRepoToKeys.
@MainActor
final class SignedScreenTests: XCTestCase {
    private static let vaultID = "pqv1-qvna2j467lhwrkmfolqcw72p3p7d56bmjbt5g7up5b77bfv3j6da"
    private static let short = "QVNA-2J46-7LHW-RKMF-OLQC"
    private let repo = FakeVaultClient.signedRepoID
    private var ref: EnvRef { EnvRef(repo: repo, project: "app", env: "default") }

    private var model: AppModel!
    private var repos: some View { ReposView().environment(model) }
    private var banner: some View { MessageBanner().environment(model) }
    private var grant: some View { GrantView(ref: ref).environment(model) }

    override func tearDown() async throws {
        model = nil
        try await super.tearDown()
    }

    private func launch(scan: String? = nil, signedRepo: String? = nil) async {
        model = AppModel.fake(scanResult: scan, signedRepo: signedRepo)
        await model.loadRepos() // ReposView's task
    }

    /// What a tapped NavigationLink does: the route on the path, then the destination's `.task`.
    private func open(_ route: Route, _ task: () async -> Void) async {
        model.path.append(route)
        await task()
    }

    /// Repo -> project app -> environment default -> keys, as the screens' links and tasks do.
    private func openKeys(file: StaticString = #filePath, line: UInt = #line) async {
        XCTAssertTrue(has(repos, "repo-\(repo)"), file: file, line: line)
        await open(.repo(repo)) { await self.model.openRepo(self.repo) }
        XCTAssertTrue(has(RepoView(repo: repo).environment(model), "project-app"), file: file, line: line)
        await open(.envs(repo: repo, project: "app")) { await self.model.loadEnvs(self.repo, project: "app") }
        XCTAssertTrue(has(EnvsView(repo: repo, project: "app").environment(model), "env-default"), file: file, line: line)
        await open(.keys(ref)) { await self.model.loadKeys(self.ref) }
    }

    /// Keys -> Grant another machine (the link, then GrantView's task).
    private func openGrant(file: StaticString = #filePath, line: UInt = #line) async {
        await openKeys(file: file, line: line)
        XCTAssertTrue(has(KeysView(ref: ref).environment(model), "grantLink"), file: file, line: line)
        await open(.grant(ref)) { await self.model.loadAccess(self.ref) }
    }

    func testScanQRWithVaultIDAddsWithoutSheet() async {
        await launch(scan: "nvolt://add?repo=https%3A%2F%2Fgithub.com%2Fvanlid%2Fsigned-vault&vault=\(Self.vaultID)")
        tapButton(repos, "scanQRButton")
        let sheet = OnboardingSheet().environment(model)
        tapButton(sheet, "fakeScanDeliver")
        XCTAssertTrue(has(sheet, "linkVaultID"))
        tapButton(sheet, "confirmLinkButton")
        await waitMessage(model, "Signed vault \(Self.short) added.")
        XCTAssertFalse(has(repos, "trustVaultButton"), "no sheet when the QR carried the vault ID")
        XCTAssertTrue(has(repos, "repo-vanlid_signed-vault"))
    }

    func testManualAddShowsTrustSheet() async throws {
        await launch()
        let view = ReposView()
        try await ViewHosting.host(view.environment(model)) {
            try await view.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "repoURLField").textField()
                    .setInput("https://github.com/vanlid/signed-vault")
            }
            try await inspectUntil(view.inspection, "Add repo enabled") { v in
                let add = try v.find(viewWithAccessibilityIdentifier: "addRepoButton").button()
                guard try !add.isDisabled() else { return false }
                try add.tap()
                return true
            }
            await waitUntil("the trust sheet") { self.model.pendingTrust != nil }
            // The sheet's title (not readable by ViewInspector as a plain navigationTitle).
            XCTAssertEqual(self.model.pendingTrust.map { VaultTrustSheet.title($0.status) }, "Signed vault")
            try await view.inspection.inspect { v in
                XCTAssertEqual(try v.find(viewWithAccessibilityIdentifier: "vaultShortID").text().string(), Self.short)
                XCTAssertEqual(try v.find(viewWithAccessibilityIdentifier: "vaultFullID").text().string(), Self.vaultID)
                XCTAssertNoThrow(try v.find(viewWithAccessibilityIdentifier: "trustHelp"))
                try v.find(viewWithAccessibilityIdentifier: "trustVaultButton").button().tap()
            }
            await waitMessage(model, "Trusted signed vault \(Self.short).")
        }
    }

    func testUnpinnedRepoOffersReviewVaultID() async {
        await launch(signedRepo: "unpinned")
        XCTAssertTrue(has(repos, "repo-\(repo)"))
        await open(.repo(repo)) { await self.model.openRepo(self.repo) }
        XCTAssertTrue(has(banner, "reviewVaultIDButton"))
        XCTAssertFalse(has(banner, "discardLocalButton"))
        tapButton(banner, "reviewVaultIDButton")
        await waitUntil("the trust sheet") { has(self.repos, "cancelTrustButton") }
        tapButton(repos, "cancelTrustButton")
        XCTAssertFalse(has(repos, "cancelTrustButton"))
        XCTAssertTrue(has(banner, "reviewVaultIDButton"), "the banner stays after Cancel")
        tapButton(banner, "reviewVaultIDButton")
        await waitUntil("the trust sheet") { has(self.repos, "trustVaultButton") }
        tapButton(repos, "trustVaultButton")
        await waitMessage(model, "Trusted signed vault \(Self.short).")
        await waitUntil("project app") { has(RepoView(repo: self.repo).environment(self.model), "project-app") }
    }

    func testUnverifiedKeyIsMarked() async {
        await launch(signedRepo: "pinned")
        await openKeys()
        XCTAssertTrue(has(RepoView(repo: repo).environment(model), "vaultLine"))
        let keys = KeysView(ref: ref).environment(model)
        XCTAssertTrue(has(keys, "unverifiedBadge"))
        XCTAssertTrue(has(keys, "unverifiedKey-FORGED"))
        XCTAssertFalse(has(keys, "key-FORGED"), "an unverified key cannot be opened")
        XCTAssertTrue(has(keys, "key-API_KEY"))
        let secret = SecretView(ref: ref, key: "API_KEY").environment(model)
        tapButton(secret, "revealButton")
        await waitUntil("the value") { has(secret, "secretValue") }
    }

    func testGrantNonMemberAsksBeforeVouching() async {
        await launch(signedRepo: "pinned")
        await openGrant()
        tapButton(grant, "machine-acme-pc-9zY+1Qa")
        await waitUntil("the approval") { has(self.grant, "approveByEyeButton") }
        tapButton(grant, "approveByEyeButton")
        await waitUntil("the vouch dialog") { has(self.grant, "vouchCode") }
        // The dialog's title (a plain navigationTitle is not readable by ViewInspector: the
        // title function and the machine it is for).
        XCTAssertEqual(VouchText.title(model.pendingVouch?.info.id ?? ""), "Vouch for acme-pc-9zY+1Qa?")
        XCTAssertEqual(text(grant, "vouchBody"), VouchText.grantBody)
        // Review 25.4: the code (it covers the signing key) is what the user compares.
        XCTAssertEqual(text(grant, "vouchCode"), "HXHP-H8SP-9P1S-2RX5-1VPR")
        XCTAssertTrue(text(grant, "vouchCompare").contains("covers its signing key"))
        XCTAssertFalse(has(grant, "vouchScanned"), "compared by eye")
        XCTAssertTrue(has(grant, "vouchSigningFP"))
        XCTAssertTrue(has(grant, "vouchDeviceFP"))
        XCTAssertTrue(has(grant, "vouchPQFP"))
        tapButton(grant, "vouchGrantButton")
        await waitMessage(model, "Granted acme-pc-9zY+1Qa on app/default locally. Push to publish it.")
    }

    /// Review 25.4 D-M2: a matching scan of the device's machine QR leads to the vouch dialog,
    /// which says the scan covered the signing key.
    func testScanMatchThenVouchAndGrant() async {
        await launch(scan: "nvolt://machine?id=acme-pc-9zY%2B1Qa&fp=HXHP-H8SP-9P1S-2RX5-1VPR", signedRepo: "pinned")
        await openGrant()
        tapButton(grant, "machine-acme-pc-9zY+1Qa")
        await waitUntil("the approval") { has(self.grant, "approveScanButton") }
        tapButton(grant, "approveScanButton")
        await waitUntil("the scanner") { has(self.grant, "fakeMachineScanDeliver") }
        tapButton(grant, "fakeMachineScanDeliver")
        await waitUntil("the match") { has(self.grant, "approveGrantButton") }
        tapButton(grant, "approveGrantButton")
        await waitUntil("the vouch dialog") { has(self.grant, "vouchCode") }
        // The dialog's title (a plain navigationTitle is not readable by ViewInspector: the
        // title function and the machine it is for).
        XCTAssertEqual(VouchText.title(model.pendingVouch?.info.id ?? ""), "Vouch for acme-pc-9zY+1Qa?")
        XCTAssertEqual(text(grant, "vouchBody"), VouchText.grantBody)
        XCTAssertEqual(text(grant, "vouchCode"), "HXHP-H8SP-9P1S-2RX5-1VPR")
        XCTAssertTrue(has(grant, "vouchScanned"))
        tapButton(grant, "vouchGrantButton")
        await waitMessage(model, "Granted acme-pc-9zY+1Qa on app/default locally. Push to publish it.")
    }

    func testVouchPendingMachine() async {
        await launch(signedRepo: "pinned")
        await openGrant()
        tapButton(grant, "vouchButton")
        await waitUntil("the vouch dialog") { has(self.grant, "vouchCode") }
        // The dialog's title (a plain navigationTitle is not readable by ViewInspector: the
        // title function and the machine it is for).
        XCTAssertEqual(VouchText.title(model.pendingVouch?.info.id ?? ""), "Vouch for acme-laptop-Lp0p+x1?")
        XCTAssertEqual(text(grant, "vouchBody"), VouchText.vouchBody)
        XCTAssertEqual(text(grant, "vouchCode"), "PX2W-YMBW-CDFX-KMH8-YBF0")
        tapButton(grant, "vouchConfirmButton")
        await waitMessage(model, "Vouched for acme-laptop-Lp0p+x1 locally. Push to publish it.")
    }
}
