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

/// Waits until the button with this identifier is enabled (a running action keeps the screen's
/// buttons disabled while the model is busy), then taps it.
@MainActor
func tapWhenEnabled<V: View>(_ view: V, _ id: String, file: StaticString = #filePath, line: UInt = #line) async {
    await waitUntil("\(id) enabled", file: file, line: line) {
        (try? element(view, id)?.button().isDisabled()) == false
    }
    tapButton(view, id, file: file, line: line)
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

/// Where the NavigationLink with this identifier goes (nil: no such link).
@MainActor
func route<V: View>(_ view: V, _ id: String) -> Route? {
    try? element(view, id)?.navigationLink().value(Route.self)
}

/// The accessibility value of the element with this identifier ("" when there is none).
@MainActor
func axValue<V: View>(_ view: V, _ id: String) -> String {
    (try? element(view, id)?.accessibilityValue().string()) ?? ""
}

/// The accessibility label of the element with this identifier ("" when there is none).
@MainActor
func axLabel<V: View>(_ view: V, _ id: String) -> String {
    (try? element(view, id)?.accessibilityLabel().string()) ?? ""
}

/// Whether any Text in `view` contains `part`.
@MainActor
func showsText<V: View>(_ view: V, containing part: String) -> Bool {
    (try? view.inspect().find(where: { (try? $0.text().string())?.contains(part) == true })) != nil
}

/// The banner's message text ("" when there is none).
@MainActor
func bannerMessage(_ model: AppModel) -> String {
    text(MessageBanner().environment(model), "messageText")
}

/// Waits until the banner says exactly `expected`.
@MainActor
func waitMessage(_ model: AppModel, _ expected: String, file: StaticString = #filePath, line: UInt = #line) async {
    await waitUntil("message \"\(bannerMessage(model))\" is \"\(expected)\"", file: file, line: line) {
        bannerMessage(model) == expected
    }
}

/// Views with `@State` (JoinView, ReposView) carry an `Inspection` (app target) for hosted inspection.
extension Inspection: InspectionEmissary {}

private final class Flag: @unchecked Sendable { var value = false }

/// Inspects the hosted view again and again (a state change shows on the next pass) until `body`
/// returns true, e.g. a button is enabled after its field was set and it was tapped. `function` must
/// be the test that called ViewHosting.host (its environment, e.g. the AppModel, is keyed by it).
@MainActor
func inspectUntil<V: View>(_ inspection: Inspection<V>, _ what: String, timeout: TimeInterval = 5,
                           function: String = #function, file: StaticString = #filePath, line: UInt = #line,
                           _ body: @escaping @MainActor @Sendable (InspectableView<ViewType.View<V>>) throws -> Bool) async throws {
    let done = Flag()
    let end = Date().addingTimeInterval(timeout)
    while true {
        // The test's own #function: ViewHosting keys the hosted view's environment by it.
        try await inspection.inspect(function: function) { v in done.value = try body(v) }
        if done.value { return }
        if Date() > end { return XCTFail("timed out: \(what)", file: file, line: line) }
        try await Task.sleep(nanoseconds: 20_000_000)
    }
}

/// Settings as the app shows it: its three models in the environment.
@MainActor
func settingsScreen(model: AppModel = .fake(), updates: UpdateModel, appLock: AppLock) -> some View {
    SettingsView().environment(model).environment(updates).environment(appLock)
}

/// The fake client's test vault and its demo/default environment.
let testVault = "vanlid_nvolt-test-vault"
let demoRef = EnvRef(repo: testVault, project: "demo", env: "default")

/// What opening `route` does: the route on the path (as a NavigationLink does), then the
/// destination screen's own `.task` loader.
@MainActor
func navigate(_ model: AppModel, _ route: Route) async {
    model.path.append(route)
    switch route {
    case .repo(let repo): await model.openRepo(repo)
    case .envs(let repo, let project): await model.loadEnvs(repo, project: project)
    case .keys(let ref): await model.loadKeys(ref)
    case .grant(let ref): await model.loadAccess(ref)
    case .repoQR(let repo): await model.loadVaultStatus(repo)
    case .machineQR(let repo): await model.loadOwnMachine(repo)
    case .machines(let repo): await model.loadMachines(repo)
    default: break
    }
}

/// "Taps" the NavigationLink with this identifier on `view`: checks where it goes and opens that.
@MainActor
@discardableResult
func follow<V: View>(_ model: AppModel, _ view: V, _ id: String,
                     file: StaticString = #filePath, line: UInt = #line) async -> Route? {
    guard let r = route(view, id) else {
        XCTFail("no link \(id)", file: file, line: line)
        return nil
    }
    await navigate(model, r)
    return r
}

/// Repos -> the test vault -> project demo -> environment default (the key list), by the links.
@MainActor
func openDemoKeys(_ model: AppModel, file: StaticString = #filePath, line: UInt = #line) async {
    await model.loadRepos() // ReposView's task
    await follow(model, ReposView().environment(model), "repo-\(testVault)", file: file, line: line)
    await follow(model, RepoView(repo: testVault).environment(model), "project-demo", file: file, line: line)
    await follow(model, EnvsView(repo: testVault, project: "demo").environment(model), "env-default",
                 file: file, line: line)
    XCTAssertEqual(model.path.last, .keys(demoRef), file: file, line: line)
}
