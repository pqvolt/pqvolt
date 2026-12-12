import XCTest

@testable import Nvolt

/// rc2 K app part: the SSH deploy-key add flow on the fake client and the Keychain stand-in. Go's rules (host
/// key pinning, refusals) are tested in pkg/mobile (ssh_test.go).
@MainActor
final class SSHTests: XCTestCase {
    private var fake: FakeVaultClient!
    private var keys: MemorySSHKeyStore!
    private let url = "ssh://git@example.com/o/vault"

    private func makeModel(keys: MemorySSHKeyStore = MemorySSHKeyStore()) -> AppModel {
        let fake = FakeVaultClient()
        self.fake = fake
        self.keys = keys
        return AppModel(tokens: MemoryTokenStore(), hostTokens: MemoryHostTokenStore(),
                        identityStore: MemoryIdentityStore(FakeVaultClient.seededIdentities),
                        device: DeviceInfo(model: "iPhone"), biometry: AvailableBiometry(), sshKeys: keys) { _ in fake }
    }

    func testRealCoreDetectsSSHURLsAndMakesAKey() throws {
        let info = try RepoURLInfo.check("git@github.com:owner/repo.git")
        XCTAssertTrue(info.ssh)
        XCTAssertFalse(info.github, "no GitHub token for SSH")
        XCTAssertEqual(info.url, "ssh://git@github.com/owner/repo.git")
        XCTAssertFalse(try RepoURLInfo.check("https://github.com/owner/repo").ssh)
        let pair = try SSHKeys.generate(name: "repo")
        XCTAssertTrue(pair.publicKey.hasPrefix("ssh-ed25519 "))
        XCTAssertTrue(pair.publicKey.hasSuffix("pqvolt-repo"))
        XCTAssertTrue(String(decoding: pair.privatePEM, as: UTF8.self).contains("OPENSSH PRIVATE KEY"))
        XCTAssertEqual(SSHKeys.alternativeURL("ssh://git@github.com/o/r.git"), "ssh://git@ssh.github.com:443/o/r.git")
        XCTAssertEqual(SSHKeys.alternativeURL("ssh://git@example.com/o/r"), "")
        XCTAssertEqual(SSHText.repoName("ssh://git@github.com/o/my-repo.git"), "my-repo")
    }

    func testFlowStoresKeyThenAsksForTheFingerprintBeforeAdding() async throws {
        let model = makeModel()
        await model.addRepo(url)
        XCTAssertEqual(model.pendingSSH?.stage, .deployKey)
        XCTAssertTrue(model.pendingSSH?.publicKey.hasPrefix("ssh-ed25519 ") ?? false)
        XCTAssertTrue(try keys.all().isEmpty, "nothing is stored before the user continues")
        XCTAssertFalse(model.repos.contains { $0.url == url })

        await model.continueSSH()
        XCTAssertEqual(try keys.all().count, 1, "the private key is in the store, per URL")
        XCTAssertNotNil(fake.heldSSHKeys[url], "and in Go (memory)")
        guard case .hostKey(let hk)? = model.pendingSSH?.stage else { return XCTFail("host key stage") }
        XCTAssertEqual(hk.type, "ssh-ed25519")
        XCTAssertTrue(fake.acceptedKeys.isEmpty, "nothing accepted before the explicit confirm")
        XCTAssertFalse(model.repos.contains { $0.url == url })

        await model.confirmSSHHostKey()
        XCTAssertEqual(fake.acceptedKeys[url], hk.key)
        XCTAssertNil(model.pendingSSH)
        XCTAssertTrue(model.repos.contains { $0.url == url }, "added after the confirm")
        XCTAssertNotNil(try keys.load(url: url), "the key stays for the added repo")
    }

    func testPublicKeyIsTheOnlyThingShownAndPrivateKeyNeverInTheBanner() async {
        let model = makeModel()
        await model.addRepo(url)
        let pem = String(decoding: model.pendingSSHKey ?? Data(), as: UTF8.self)
        XCTAssertFalse(pem.isEmpty)
        XCTAssertFalse(model.pendingSSH?.publicKey.contains("PRIVATE") ?? true)
        await model.continueSSH()
        XCTAssertNil(model.pendingSSHKey, "the in-memory copy is dropped once stored")
        XCTAssertFalse(model.message?.text.contains("PRIVATE") ?? false)
    }

    func testCancelRemovesTheStoredKeyOfAnUnaddedRepo() async throws {
        let model = makeModel()
        await model.addRepo(url)
        await model.continueSSH()
        XCTAssertEqual(try keys.all().count, 1)
        model.cancelSSH()
        XCTAssertNil(model.pendingSSH)
        XCTAssertTrue(try keys.all().isEmpty)
        XCTAssertNil(fake.heldSSHKeys[url], "Go forgets it too")
    }

    func testChangedHostKeyOffersNoConfirm() async {
        let model = makeModel()
        fake.setHostKey(url, SSHHostKeyInfo(url: url, host: "example.com", type: "ssh-ed25519", fingerprint: "SHA256:x",
                                            key: "ssh-ed25519 AAAA", pinned: "changed"))
        await model.addRepo(url)
        await model.continueSSH()
        await model.confirmSSHHostKey()
        XCTAssertTrue(fake.acceptedKeys.isEmpty, "a changed key is never accepted by the app")
        XCTAssertNotNil(model.pendingSSH, "the refusal stays on screen")
        XCTAssertTrue(SSHText.changedRefusal("example.com").contains("remove the repo and add it again"))
    }

    func testUnreachablePort22OffersTheAlternative() async throws {
        let model = makeModel()
        let gh = "ssh://git@github.com/o/vault"
        fake.setSSHUnreachable(gh)
        await model.addRepo(gh)
        await model.continueSSH()
        XCTAssertNotNil(model.pendingSSH?.problem)
        XCTAssertEqual(model.pendingSSH?.alternative, "ssh://git@ssh.github.com:443/o/vault")
        await model.useSSHAlternative()
        guard case .hostKey(let hk)? = model.pendingSSH?.stage else { return XCTFail("moved on to the host key") }
        XCTAssertEqual(hk.url, "ssh://git@ssh.github.com:443/o/vault")
        XCTAssertNil(try keys.load(url: gh), "the key moved to the new URL")
        XCTAssertNotNil(try keys.load(url: "ssh://git@ssh.github.com:443/o/vault"))
        XCTAssertNil(fake.heldSSHKeys[gh])
    }

    func testStoredKeysAreGivenToGoAtEveryClient() throws {
        let store = MemorySSHKeyStore()
        try store.save(url: url, pem: Data("PEM".utf8))
        let model = makeModel(keys: store)
        XCTAssertEqual(fake.heldSSHKeys[url], Data("PEM".utf8), "set again when the model starts")
        XCTAssertNil(model.applySSHKeys(to: fake))
    }

    func testRemovingTheRepoRemovesItsKey() async throws {
        let store = MemorySSHKeyStore()
        let model = makeModel(keys: store)
        await model.addRepo(url)
        await model.continueSSH()
        await model.confirmSSHHostKey()
        let id = try XCTUnwrap(model.repos.first { $0.url == url }?.id)
        await model.removeRepo(id)
        XCTAssertTrue(try store.all().isEmpty)
        XCTAssertNil(fake.heldSSHKeys[url])
    }

    func testAddWithoutAcceptedHostKeyIsRefused() async {
        let model = makeModel()
        do { _ = try await fake.addRepo(url, vaultID: nil); XCTFail("refused") } catch {
            XCTAssertTrue(error.localizedDescription.contains("no SSH key"), error.localizedDescription)
        }
    }
}
