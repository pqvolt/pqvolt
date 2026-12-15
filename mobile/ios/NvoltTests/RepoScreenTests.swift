import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// The repo list's Add estimate, the repo screen's size and Sync, and Settings > About / License,
/// on the fake client. Moved from NvoltUITests (testAddShowsEstimateAndRepoShowsSize,
/// testSyncShowsSummary, testAboutAndLicense); SpaceTests, AccessSyncTests and RevokeAboutTests
/// have the model.
@MainActor
final class RepoScreenTests: XCTestCase {
    private var model: AppModel!

    override func setUp() async throws {
        try await super.setUp()
        model = AppModel.fake()
        await model.loadRepos() // ReposView's task
    }

    override func tearDown() async throws {
        model = nil
        try await super.tearDown()
    }

    private func mb(_ n: Int64) -> String { ByteCountFormatter.string(fromByteCount: n, countStyle: .file) }

    func testAddShowsEstimateAndRepoShowsSize() async throws {
        // The typed URL is ReposView's @State and the estimate its `.task(id: url)`: hosted.
        let view = ReposView()
        try await ViewHosting.host(view.environment(model)) {
            try await view.inspection.inspect { v in
                try v.find(viewWithAccessibilityIdentifier: "repoURLField").textField()
                    .setInput("https://github.com/acme/vault")
            }
            let expected = "About \(mb(12_000_000)) (at most), \(mb(32_000_000_000)) free on this device"
            try await inspectUntil(view.inspection, "the estimate") { v in
                (try? v.find(viewWithAccessibilityIdentifier: "addSpaceLabel").text().string()) == expected
            }
            try await view.inspection.inspect { v in
                XCTAssertThrowsError(try v.find(viewWithAccessibilityIdentifier: "addSpaceWarning"))
                XCTAssertFalse(try v.find(viewWithAccessibilityIdentifier: "addRepoButton").button().isDisabled())
            }
        }
        await follow(model, ReposView().environment(model), "repo-\(testVault)")
        XCTAssertEqual(text(RepoView(repo: testVault).environment(model), "repoSizeLabel"),
                       "Size on this device: \(mb(1_500_000))")
    }

    func testSyncShowsSummary() async {
        await follow(model, ReposView().environment(model), "repo-\(testVault)")
        let message = bannerMessage(model)
        XCTAssertTrue(message.hasPrefix("Updated: 2 new change(s)"), "message was \(message)")
        tapButton(RepoView(repo: testVault).environment(model), "syncButton")
        await waitMessage(model, "Already up to date")
    }

    func testAboutAndLicense() async {
        XCTAssertEqual(Brand.name, "pqvolt", "the repo list's title")
        XCTAssertEqual(route(ReposView().environment(model), "settingsButton"), .settings)
        let settings = settingsScreen(
            model: model,
            updates: UpdateModel(checker: FakeUpdateChecker(mode: "none"), channels: MemoryUpdateChannelStore(), isDev: false),
            appLock: AppLock(store: MemoryAppLockStore(), auth: FakeAppLockAuth()))
        XCTAssertEqual(text(settings, "aboutAttribution"),
                       "pqvolt by vanlid, based on nvolt by iluxav (nvolt.io). Not affiliated with or endorsed by nvolt.io.")
        XCTAssertTrue(has(settings, "aboutRepoLink"))
        XCTAssertEqual(route(settings, "licenseLink"), .license)
        XCTAssertTrue(text(LicenseView(), "licenseText").contains("Portions Copyright (c) 2025-2026 vanlid"))
    }
}
