import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// Settings > Updates (rc3 item 1, iOS checks only) with the fake update checker (none, available,
/// error; no network). Moved from UpdateUITests (with its `-uiTestUpdate` launch argument);
/// UpdateTests has the model.
@MainActor
final class UpdateScreenTests: XCTestCase {
    private func screen(_ mode: String) -> (view: some View, updates: UpdateModel) {
        let updates = UpdateModel(checker: FakeUpdateChecker(mode: mode), channels: MemoryUpdateChannelStore(), isDev: false)
        let lock = AppLock(store: MemoryAppLockStore(), auth: FakeAppLockAuth())
        return (settingsScreen(updates: updates, appLock: lock), updates)
    }

    /// Taps Check for updates and returns the status text once it no longer says Checking.
    private func check(_ view: some View, _ updates: UpdateModel,
                       file: StaticString = #filePath, line: UInt = #line) async -> String {
        tapButton(view, "checkUpdatesButton", file: file, line: line)
        await waitUntil("status \(String(describing: updates.status))", file: file, line: line) {
            !updates.working && !text(view, "updateStatus").isEmpty && !text(view, "updateStatus").hasPrefix("Checking")
        }
        return text(view, "updateStatus")
    }

    func testUpToDate() async {
        let (view, updates) = screen("none")
        let status = await check(view, updates)
        XCTAssertEqual(status, "Up to date: v1.0.25.3 (build 5, g0000005) (stable).")
        XCTAssertFalse(has(view, "updateReleaseLink"))
    }

    func testUpdateAvailableSaysReinstallWithSideloadly() async throws {
        let (view, updates) = screen("available")
        let toggle = try XCTUnwrap(element(view, "includeRCToggle"))
        XCTAssertFalse(try toggle.toggle().isOn())
        let status = await check(view, updates)
        XCTAssertTrue(status.hasPrefix("Update available: v1.0.25.3-rc2 (reinstall with Sideloadly)."), status)
        XCTAssertTrue(has(view, "updateReleaseLink"))
    }

    func testCheckFailureIsShown() async {
        let (view, updates) = screen("error")
        let status = await check(view, updates)
        XCTAssertTrue(status.hasPrefix("Update check failed: release v1.0.25.3-rc2: release.json.sig"), status)
    }
}
