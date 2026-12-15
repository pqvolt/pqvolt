import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// Settings > Lock app with Face ID (rc1 A11) with the fake prompt the app uses under
/// `-uiTestFakeClient` (FakeAppLockAuth: succeeds, or cancels like `-uiTestConfirmCancels YES`).
/// Moved from AppLockUITests (testOffByDefault, testEnableCancelledStaysOff); AppLockTests has
/// the model. The cover at launch (testOnUnlocksAtStart, testCancelKeepsLocked) stays an XCUITest:
/// it is a window of its own.
@MainActor
final class AppLockScreenTests: XCTestCase {
    private func settings(_ lock: AppLock) -> some View {
        settingsScreen(updates: UpdateModel(checker: FakeUpdateChecker(mode: "none"), channels: MemoryUpdateChannelStore(),
                                            isDev: false),
                       appLock: lock)
    }

    /// Off by default: no cover (not locked, no Unlock); the toggle is in Settings, off.
    func testOffByDefault() throws {
        let lock = AppLock(store: MemoryAppLockStore(), auth: FakeAppLockAuth())
        XCTAssertFalse(lock.locked)
        XCTAssertFalse(has(AppLockCover().environment(lock), "appUnlockButton"))
        let toggle = try XCTUnwrap(element(settings(lock), "appLockToggle"))
        XCTAssertFalse(try toggle.toggle().isOn())
    }

    /// Turning it on with a cancelled prompt leaves it off and says why.
    func testEnableCancelledStaysOff() async throws {
        let lock = AppLock(store: MemoryAppLockStore(), auth: FakeAppLockAuth(error: HWError.cancelled))
        let view = settings(lock)
        try XCTUnwrap(element(view, "appLockToggle")).toggle().tap()
        await waitUntil("the app lock message") { has(view, "appLockMessage") }
        XCTAssertEqual(text(view, "appLockMessage"), "The app lock stays off: cancelled")
        XCTAssertFalse(try XCTUnwrap(element(view, "appLockToggle")).toggle().isOn())
        XCTAssertFalse(lock.enabled)
    }
}
