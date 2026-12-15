import SwiftUI
import ViewInspector
import XCTest

@testable import Nvolt

/// S0: a sync refused because the remote history was rewritten (force push, reset) offers
/// "Review rewrite", never "Discard local changes"; the review sheet lists the dropped commits
/// and what accepting discards; Cancel changes nothing, Accept follows the rewritten history.
/// The fake client of AppModel.fake(rewrittenRepo:) (FakeVaultClient.rewrite,
/// branch "main", dropped FakeVaultClient.uiTestRewriteDropped, 2 local changes). Moved from
/// RewriteUITests; RewriteTests has the model, RealCoreUITests the same flow on the real Go core.
@MainActor
final class RewriteScreenTests: XCTestCase {
    private let repo = "vanlid_nvolt-test-vault"
    /// FakeVaultClient.uiTestRewriteDropped.
    private let dropped = "abc1234 add machine acme-old-phone"

    private var model: AppModel!
    /// The banner below every screen (it presents the review sheet).
    private var banner: some View { MessageBanner().environment(model) }
    /// The repo screen (its Sync button).
    private var repoScreen: some View { RepoView(repo: repo).environment(model) }
    private var message: String { text(banner, "messageText") }

    override func setUp() async throws {
        try await super.setUp()
        model = AppModel.fake(rewrittenRepo: repo)
    }

    override func tearDown() async throws {
        model = nil
        try await super.tearDown()
    }

    /// Opens the repo (RepoView's task syncs): the refused sync's banner.
    private func openRewritten(file: StaticString = #filePath, line: UInt = #line) async {
        await model.openRepo(repo)
        XCTAssertTrue(message.hasPrefix("history rewritten"), "message was \(message)", file: file, line: line)
    }

    private func openReview(file: StaticString = #filePath, line: UInt = #line) async {
        tapButton(banner, "reviewRewriteButton", file: file, line: line)
        await waitUntil("the review sheet", file: file, line: line) { has(banner, "acceptRewriteButton") }
        XCTAssertEqual(text(banner, "rewriteRepo"), repo, file: file, line: line)
    }

    /// Taps the repo screen's Sync and waits for the new banner (the old one is dropped first,
    /// so the one seen afterwards is the new sync's).
    private func sync(file: StaticString = #filePath, line: UInt = #line) async {
        model.message = nil
        tapButton(repoScreen, "syncButton", file: file, line: line)
        await waitUntil("the sync's banner", file: file, line: line) { !model.isBusy && model.message != nil }
    }

    private func label(_ id: String) -> String {
        (try? element(banner, id)?.button().labelView().find(ViewType.Text.self).string()) ?? ""
    }

    func testRewrittenSyncOffersReviewNotDiscard() async {
        await openRewritten()
        XCTAssertTrue(message.contains("tap Review rewrite"), "message was \(message)")
        XCTAssertTrue(has(banner, "reviewRewriteButton"))
        XCTAssertEqual(label("reviewRewriteButton"), "Review rewrite")
        XCTAssertFalse(has(banner, "discardLocalButton"), "a rewrite must never offer Discard local changes")
        XCTAssertTrue((try? banner.inspect().find(button: "Discard local changes")) == nil)
        XCTAssertFalse(has(banner, "retryButton"), "no conflict Retry either")
    }

    func testReviewListsDroppedCommitAndDiscardCount() async {
        await openRewritten()
        await openReview()
        XCTAssertNotNil(try? banner.inspect().find(text: "main"), "the branch")
        XCTAssertNotNil(try? banner.inspect().find(text: dropped), "the dropped commit")
        XCTAssertEqual(text(banner, "rewriteDiscardText"), "2 local changes not pushed will be discarded")
        XCTAssertEqual(label("acceptRewriteButton"), "Accept rewritten history")
        XCTAssertTrue(has(banner, "cancelRewriteButton"))
    }

    func testCancelClosesReviewWithoutChange() async {
        await openRewritten()
        await openReview()
        tapButton(banner, "cancelRewriteButton")
        await waitUntil("the review sheet closed") { !has(banner, "acceptRewriteButton") }
        XCTAssertNil(model.pendingRewrite)
        // Nothing accepted: the banner still offers the review, and a new Sync still refuses the
        // rewritten history.
        XCTAssertTrue(message.hasPrefix("history rewritten"), "message was \(message)")
        XCTAssertTrue(has(banner, "reviewRewriteButton"))
        await sync()
        XCTAssertTrue(message.hasPrefix("history rewritten"), "message was \(message)")
        XCTAssertTrue(has(banner, "reviewRewriteButton"))
        // The review opens again with the same content.
        await openReview()
        XCTAssertNotNil(try? banner.inspect().find(text: dropped), "the dropped commit")
    }

    func testAcceptFollowsRewrittenHistory() async {
        await openRewritten()
        await openReview()
        tapButton(banner, "acceptRewriteButton")
        await waitUntil("the review sheet closed") { !has(banner, "acceptRewriteButton") }
        await waitUntil("message \(message)") { message == "Now following the rewritten history of main" }
        XCTAssertFalse(has(banner, "reviewRewriteButton"))
        // The next Sync pulls normally again.
        await sync()
        XCTAssertTrue(message.hasPrefix("Updated: 2 new change(s)"), "message was \(message)")
        XCTAssertFalse(has(banner, "reviewRewriteButton"))
    }
}
