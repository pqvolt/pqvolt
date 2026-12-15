import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// Screen tests (the XCUITests moved in-process, 2026-12 iOS test speed plan): the app's own
/// views, inspected with ViewInspector against the same fakes the XCUITests launched with
/// (FakeVaultClient, FakeUpdateChecker, FakeAppLockAuth). They check the same texts,
/// accessibility identifiers and button actions; buttons are tapped through ViewInspector, which
/// calls the view's own action. Launch, background, the app-lock cover window, the system
/// pasteboard and the real Go core stay in NvoltUITests.

/// The view's element with this accessibility identifier, or nil (`view` is inspected afresh,
/// so it shows the model's current state).
@MainActor
func element<V: View>(_ view: V, _ id: String) -> InspectableView<ViewType.ClassifiedView>? {
    try? view.inspect().find(viewWithAccessibilityIdentifier: id)
}

/// Whether the view has an element with this identifier (short failure messages, unlike
/// XCTAssertNil on the element, which prints the whole view tree).
@MainActor
func has<V: View>(_ view: V, _ id: String) -> Bool {
    element(view, id) != nil
}

/// The text of the element with this identifier ("" when there is none).
@MainActor
func text<V: View>(_ view: V, _ id: String) -> String {
    (try? element(view, id)?.text().string()) ?? ""
}

/// Taps the button with this identifier (its own action; refused when it is disabled).
@MainActor
func tapButton<V: View>(_ view: V, _ id: String, file: StaticString = #filePath, line: UInt = #line) {
    do {
        guard let b = element(view, id) else { return XCTFail("no button \(id)", file: file, line: line) }
        try b.button().tap()
    } catch {
        XCTFail("tap \(id): \(error)", file: file, line: line)
    }
}

/// Button actions start a Task: wait (on the main actor, letting it run) until `cond` holds.
@MainActor
func waitUntil(_ what: @autoclosure () -> String, timeout: TimeInterval = 5,
               file: StaticString = #filePath, line: UInt = #line, _ cond: () -> Bool) async {
    let end = Date().addingTimeInterval(timeout)
    while !cond() {
        if Date() > end { return XCTFail("timed out: \(what())", file: file, line: line) }
        try? await Task.sleep(nanoseconds: 5_000_000)
    }
}

/// Settings as the app shows it: its three models in the environment.
@MainActor
func settingsScreen(model: AppModel = .fake(), updates: UpdateModel, appLock: AppLock) -> some View {
    SettingsView().environment(model).environment(updates).environment(appLock)
}
