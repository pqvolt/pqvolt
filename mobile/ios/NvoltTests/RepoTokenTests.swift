import XCTest

@testable import Nvolt

/// rc2 per-repo tokens: one token per https repo in the Keychain stand-in, set on every new client next to the
/// host tokens, removed with the repo, never shown; SSH repos have none. The auth order (repo token, then host
/// token) is Go's (pkg/mobile repotoken_test.go).
@MainActor
final class RepoTokenTests: XCTestCase {
    private let repo = "vanlid_nvolt-test-vault"
    private let url = "https://github.com/vanlid/nvolt-test-vault"
    private let other = "vanlid_new-vault"
    private var fake: FakeVaultClient!
    private var store: MemoryRepoTokenStore!
    private var clientTokens: [String] = []

    private func makeModel(_ stored: [RepoToken] = []) async -> AppModel {
        let fake = FakeVaultClient()
        self.fake = fake
        store = MemoryRepoTokenStore(stored)
        clientTokens = []
        let m = AppModel(tokens: MemoryTokenStore(), hostTokens: MemoryHostTokenStore(),
                         identityStore: MemoryIdentityStore(FakeVaultClient.seededIdentities),
                         device: DeviceInfo(model: "iPhone"), biometry: AvailableBiometry(),
                         repoTokens: store) { [weak self] t in
            self?.clientTokens.append(t)
            return fake
        }
        await m.loadRepos()
        return m
    }

    func testSaveChecksWithGoThenStoresForThisRepoOnly() async throws {
        let m = await makeModel()
        XCTAssertTrue(m.canHaveRepoToken(repo))
        XCTAssertFalse(m.hasRepoToken(repo))
        await m.saveRepoToken(repo, username: " ", token: " github_pat_REPO ")
        XCTAssertEqual(fake.repoTokenCalls, ["\(url)||github_pat_REPO"])
        XCTAssertEqual(try store.all(), [RepoToken(url: url, username: "", token: "github_pat_REPO")])
        XCTAssertTrue(m.hasRepoToken(repo))
        XCTAssertFalse(m.hasRepoToken(other))
        XCTAssertEqual(m.message?.kind, .info)
        XCTAssertFalse(m.message?.text.contains("REPO") ?? true, "the token is never shown")

        await m.saveRepoToken(repo, username: "bot", token: "github_pat_NEW")
        XCTAssertEqual(try store.all(), [RepoToken(url: url, username: "bot", token: "github_pat_NEW")], "replaced")
    }

    func testStoredTokensAreSetOnEveryNewClientAndARefusedOneIsSkipped() async throws {
        let good = RepoToken(url: "https://github.com/vanlid/new-vault", username: "", token: "good")
        let bad = RepoToken(url: url, username: "", token: "bad")
        let fake = FakeVaultClient()
        fake.refusedRepoToken = "bad"
        let store = MemoryRepoTokenStore([good, bad])
        let m = AppModel(tokens: MemoryTokenStore(), hostTokens: MemoryHostTokenStore(),
                         identityStore: MemoryIdentityStore([:]), device: .current, biometry: AvailableBiometry(),
                         repoTokens: store) { _ in fake }
        await m.loadRepos()
        XCTAssertEqual(fake.repoTokenCalls, ["https://github.com/vanlid/new-vault||good"], "the others still apply")
        XCTAssertTrue(m.hasRepoToken(other))
        XCTAssertFalse(m.hasRepoToken(repo))
        let msg = try XCTUnwrap(m.message)
        XCTAssertTrue(msg.text.contains("The stored token for \(url) was not used"), msg.text)
        XCTAssertFalse(msg.text.contains("bad"))

        await m.saveToken("github_pat_new") // a new GitHub token makes a new client
        XCTAssertEqual(fake.repoTokenCalls.filter { $0 == "https://github.com/vanlid/new-vault||good" }.count, 2,
                       "set again on the new client")
    }

    func testARefusedTokenIsNotStored() async throws {
        let m = await makeModel()
        fake.refusedRepoToken = "bad"
        await m.saveRepoToken(repo, username: "", token: "bad")
        XCTAssertTrue(try store.all().isEmpty)
        XCTAssertFalse(m.hasRepoToken(repo))
        XCTAssertEqual(m.message?.kind, .error)
    }

    func testRemoveTokenForgetsItInTheStoreAndTheClient() async throws {
        let m = await makeModel([RepoToken(url: url, username: "", token: "t1")])
        XCTAssertTrue(m.hasRepoToken(repo))
        await m.removeRepoToken(repo)
        XCTAssertFalse(m.hasRepoToken(repo))
        XCTAssertTrue(try store.all().isEmpty)
        XCTAssertEqual(fake.repoTokenCalls.last, "\(url)||")
    }

    func testRemoveRepoDeletesItsToken() async throws {
        let keep = RepoToken(url: "https://github.com/vanlid/new-vault", username: "", token: "t2")
        let m = await makeModel([RepoToken(url: url, username: "", token: "t1"), keep])
        await m.removeRepo(repo)
        XCTAssertEqual(try store.all(), [keep], "only the removed repo's token goes")
        XCTAssertEqual(fake.repoTokenCalls.last, "\(url)||")
        XCTAssertTrue(m.hasRepoToken(other))
    }

    func testSSHRepoHasNoTokenRow() async throws {
        let m = await makeModel()
        m.repos.append(RepoInfo(id: "o_vault", url: "ssh://git@example.com/o/vault", kind: "org"))
        XCTAssertFalse(m.canHaveRepoToken("o_vault"))
        XCTAssertFalse(m.canHaveRepoToken("unknown_repo"))
        await m.saveRepoToken("o_vault", username: "", token: "tok")
        XCTAssertTrue(try store.all().isEmpty)
        XCTAssertTrue(fake.repoTokenCalls.isEmpty)
        XCTAssertEqual(m.message?.kind, .error)
    }

    func testDescriptionHidesToken() {
        let t = RepoToken(url: url, username: "bot", token: "github_pat_SECRET")
        for s in [String(describing: t), String(reflecting: t), "\(t)", String(describing: Mirror(reflecting: t).children.map(\.value))] {
            XCTAssertFalse(s.contains("SECRET"), s)
        }
    }
}
