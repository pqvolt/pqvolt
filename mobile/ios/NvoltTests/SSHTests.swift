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

    // MARK: K2

    private func syncedRepoModel(biometry: BiometryCheck = AvailableBiometry()) async throws -> (AppModel, String) {
        let fake = FakeVaultClient()
        self.fake = fake
        let keys = MemorySSHKeyStore()
        self.keys = keys
        let model = AppModel(tokens: MemoryTokenStore(), hostTokens: MemoryHostTokenStore(),
                             identityStore: MemoryIdentityStore(FakeVaultClient.seededIdentities),
                             device: DeviceInfo(model: "iPhone"), biometry: biometry, sshKeys: keys) { _ in fake }
        await model.addRepo(url)
        await model.continueSSH()
        await model.confirmSSHHostKey()
        return (model, try XCTUnwrap(model.repos.first { $0.url == url }?.id))
    }

    func testAppFamilyAndBuildAreSetAtStart() {
        _ = makeModel()
        XCTAssertEqual(fake.appFamily, "release", "the unit-test host is the release family")
        XCTAssertEqual(fake.appBuild, AppUpdateIdentity.fromBundle().build, "the build number CheckUpdate uses")
    }

    func testListedHostInListSkipsTheFingerprintConfirm() async throws {
        let model = makeModel()
        fake.setHostKey(url, SSHHostKeyInfo(url: url, host: "github.com", type: "ssh-ed25519", fingerprint: "SHA256:x",
                                            key: "ssh-ed25519 AAAA", listed: true, inList: true, accept: ""))
        await model.addRepo(url)
        await model.continueSSH()
        XCTAssertNil(model.pendingSSH, "no confirm step")
        XCTAssertTrue(fake.acceptedKeys.isEmpty, "AcceptSSHHostKey is not called: the list decides")
        XCTAssertTrue(model.repos.contains { $0.url == url })
    }

    func testListedHostNotInListNeedsBiometricAccept() async throws {
        let model = makeModel()
        fake.setHostKey(url, SSHHostKeyInfo(url: url, host: "github.com", type: "ssh-ed25519", fingerprint: "SHA256:x",
                                            key: "ssh-ed25519 AAAA", listed: true, inList: false, accept: "biometric"))
        await model.addRepo(url)
        await model.continueSSH()
        guard case .hostKeyNotInList? = model.pendingSSH?.stage else { return XCTFail("warning stage") }
        XCTAssertTrue(SSHText.notInList("github.com").contains("NOT in the signed list"))
        XCTAssertTrue(SSHText.notInList("github.com").contains("Update release data"))
        XCTAssertTrue(fake.changedKeysAccepted.isEmpty, "nothing accepted before Face ID")
        await model.confirmNotInListHostKey()
        XCTAssertEqual(fake.changedKeysAccepted[url], "ssh-ed25519 AAAA", "AcceptChangedSSHHostKey, before AddRepo")
        XCTAssertTrue(fake.acceptedKeys.isEmpty, "never the plain accept")
        XCTAssertTrue(model.repos.contains { $0.url == url }, "then the add pins it")
    }

    func testNotInListCancelledBiometricChangesNothing() async throws {
        let model = makeModel()
        model.biometryForTest(AvailableBiometry(confirmError: HWError.cancelled))
        fake.setHostKey(url, SSHHostKeyInfo(url: url, host: "github.com", type: "ssh-ed25519", fingerprint: "SHA256:x",
                                            key: "ssh-ed25519 AAAA", listed: true, inList: false, accept: "biometric"))
        await model.addRepo(url)
        await model.continueSSH()
        await model.confirmNotInListHostKey()
        XCTAssertNotNil(model.pendingSSH, "still waiting")
        XCTAssertFalse(model.repos.contains { $0.url == url })
    }

    func testNoticesAreShownAfterSyncAndOnForeground() async throws {
        let (model, id) = try await syncedRepoModel()
        fake.queueNotices(["github.com's SSH host key changed (confirmed by the signed release): pinned a, now b"])
        await model.sync(id)
        XCTAssertTrue(model.message?.text.contains("confirmed by the signed release") ?? false, model.message?.text ?? "")
        XCTAssertTrue(model.sshNotices().isEmpty, "cleared on read")
        fake.queueNotices(["second notice"])
        await model.showSSHNotices()
        XCTAssertEqual(model.message?.text, "second notice")
    }

    func testChangedHostKeyStopsTheSyncAndAsksForABiometricConfirm() async throws {
        let (model, id) = try await syncedRepoModel()
        fake.setSyncHostKeyChanged(id, url: url)
        fake.setHostKey(url, SSHHostKeyInfo(url: url, host: "example.com", type: "ssh-ed25519", fingerprint: "SHA256:new",
                                            key: "ssh-ed25519 NEWKEY", pinned: "changed", pinnedType: "ssh-rsa",
                                            pinnedFingerprint: "SHA256:old", accept: "biometric"))
        await model.sync(id)
        XCTAssertEqual(model.message?.kind, .hostKeyChanged(repo: id))
        let change = try XCTUnwrap(model.pendingHostKey, "the Host key changed screen opens")
        XCTAssertEqual(change.info.pinnedFingerprint, "SHA256:old")
        XCTAssertEqual(change.info.fingerprint, "SHA256:new")
        XCTAssertTrue(fake.changedKeysAccepted.isEmpty, "nothing is re-pinned by the sync or the screen")
        // Cancel keeps the pin.
        model.cancelHostKeyChange()
        XCTAssertNil(model.pendingHostKey)
        XCTAssertTrue(fake.changedKeysAccepted.isEmpty)
        // Trust: only after the biometric confirm, and only the call for changed keys.
        await model.reviewHostKey(id)
        await model.trustChangedHostKey()
        XCTAssertEqual(fake.changedKeysAccepted[url], "ssh-ed25519 NEWKEY")
        XCTAssertNil(model.pendingHostKey)
        await model.sync(id)
        XCTAssertNotEqual(model.message?.kind, .hostKeyChanged(repo: id), "the sync works again")
    }

    func testCancelledBiometricDoesNotRepin() async throws {
        let (model, id) = try await syncedRepoModel()
        model.biometryForTest(AvailableBiometry(confirmError: HWError.cancelled))
        fake.setSyncHostKeyChanged(id, url: url)
        fake.setHostKey(url, SSHHostKeyInfo(url: url, host: "example.com", type: "ssh-ed25519", fingerprint: "SHA256:new",
                                            key: "ssh-ed25519 NEWKEY", pinned: "changed", pinnedType: "ssh-rsa",
                                            pinnedFingerprint: "SHA256:old", accept: "biometric"))
        await model.sync(id)
        await model.trustChangedHostKey()
        XCTAssertTrue(fake.changedKeysAccepted.isEmpty, "no Face ID, no re-pin")
        XCTAssertNotNil(model.pendingHostKey)
    }

    func testPinnedKeyTheListNoLongerHasStopsTheSyncSameScreen() async throws {
        let (model, id) = try await syncedRepoModel()
        fake.setSyncHostKeyChanged(id, url: url)
        fake.setHostKey(url, SSHHostKeyInfo(url: url, host: "github.com", type: "ssh-ed25519", fingerprint: "SHA256:same",
                                            key: "ssh-ed25519 KEY", pinned: "same", listed: true, inList: false, accept: "biometric"))
        await model.sync(id)
        let change = try XCTUnwrap(model.pendingHostKey, "pinned == presented, but the list lacks it: same screen")
        XCTAssertFalse(change.info.changed)
        XCTAssertTrue(SSHText.noLongerListed("github.com").contains("no longer has the key"))
        await model.trustChangedHostKey()
        XCTAssertEqual(fake.changedKeysAccepted[url], "ssh-ed25519 KEY")
    }

    func testAcceptFieldDrivesTheAddFlow() async throws {
        let model = makeModel()
        await model.addRepo(url)
        await model.continueSSH()
        guard case .hostKey(let hk)? = model.pendingSSH?.stage else { return XCTFail("unlisted host: confirm") }
        XCTAssertTrue(hk.needsConfirm)
    }

    func testChangedWarningNamesTheSignedList() {
        XCTAssertTrue(SSHText.changedWarning(listed: true, host: "github.com").contains("NOT in the signed list"))
        XCTAssertFalse(SSHText.changedWarning(listed: false, host: "example.com").contains("signed list"))
        XCTAssertTrue(SSHText.isChanged("SSH host key changed: example.com presented ..."))
    }

    // MARK: release data and downloadable packs

    func testReleaseDataFetchShowsTheResult() async {
        let model = makeModel()
        await model.fetchReleaseData(channel: "stable")
        XCTAssertTrue(model.releaseDataStatus?.hasPrefix("Updated: now using release data v1.0.25.3-rc2") ?? false, model.releaseDataStatus ?? "")
        XCTAssertEqual(fake.typedCalls.last, "fetchReleaseData stable")
        fake.setReleaseData(ReleaseDataResult(updated: false, kept: 7, message: "Kept build 7: the newest release has nothing newer."))
        await model.fetchReleaseData(channel: "rc")
        XCTAssertEqual(model.releaseDataStatus, "Kept build 7: the newest release has nothing newer.")
        fake.setReleaseData(ReleaseDataResult(updated: false), error: "release-data.json.sig: signature does not verify")
        await model.fetchReleaseData(channel: "stable")
        XCTAssertTrue(model.releaseDataStatus?.contains("not updated: release-data.json.sig") ?? false)
        XCTAssertEqual(model.message?.kind, .error)
    }

    func testDownloadablePacksDownloadOnTapOnly() async {
        let model = makeModel()
        let p = DownloadablePack(uuid: "u1", name: "Brands", version: 2, homepage: "https://example.com/p", licence: "CC0-1.0", size: 2_000_000)
        fake.setDownloadable([p, DownloadablePack(uuid: "u2", name: "Bad", version: 1, homepage: "http://x")])
        await model.loadDownloadablePacks()
        XCTAssertEqual(model.downloadablePacks.count, 2)
        XCTAssertFalse(fake.typedCalls.contains("downloadIconPack u1"), "nothing downloads by itself")
        XCTAssertNotNil(p.homepageURL)
        XCTAssertNil(model.downloadablePacks[1].homepageURL, "only https links")
        XCTAssertTrue(p.detail.hasPrefix("CC0-1.0 · "))
        await model.downloadIconPack(p)
        XCTAssertEqual(fake.typedCalls.last, "downloadIconPack u1")
        XCTAssertTrue(model.downloadablePacks.first { $0.uuid == "u1" }?.isInstalled ?? false)
        XCTAssertTrue(model.downloadingPacks.isEmpty)
        XCTAssertEqual(model.deviceIconPacks.count, 1)
        fake.setDownloadable(model.downloadablePacks, error: "icon pack: sha256 does not match the signed list")
        await model.downloadIconPack(DownloadablePack(uuid: "u2", name: "Bad", version: 1))
        XCTAssertEqual(model.message?.kind, .error, "errors are shown")
    }

    func testGoJSONOfReleaseDataAndHostKey() throws {
        let k = try JSONDecoder().decode(SSHHostKeyInfo.self, from: Data("""
        {"url":"u","host":"github.com","port":22,"type":"ssh-ed25519","fingerprint":"SHA256:n","key":"k","pinned":"changed",
         "listed":true,"in_list":false,"pinned_type":"ssh-rsa","pinned_fingerprint":"SHA256:o","accept":"biometric"}
        """.utf8))
        XCTAssertTrue(k.changed && k.listed && !k.inList && k.needsBiometric)
        XCTAssertEqual(k.pinnedType, "ssh-rsa")
        let r = try JSONDecoder().decode(ReleaseDataResult.self, from: Data(#"{"updated":true,"release":"v1","build":3,"kept":3,"hosts":3,"icon_packs":1}"#.utf8))
        XCTAssertEqual(r.text, "Updated: now using release data v1 (build 3), 3 SSH hosts, 1 icon packs.")
        let d = try JSONDecoder().decode([DownloadablePack].self, from: Data(#"[{"uuid":"u","name":"N","version":2,"homepage":"https://h","licence":"MIT","size":10,"installed":1,"url":"x","sha256":"y"}]"#.utf8))
        XCTAssertTrue(d[0].needsUpdate)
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
