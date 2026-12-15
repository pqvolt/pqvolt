import XCTest

@testable import Nvolt

/// 25.3 disk space: the add field's estimate and free space, the clone size on the repo screen (on open and after
/// every sync) and Go's low-space error shown as it is. The checks themselves are Go's (pkg/mobile space_test.go).
@MainActor
final class SpaceTests: XCTestCase {
    private let repo = "vanlid_nvolt-test-vault"
    private let lowSpace = "not enough free space on this device: 480 MiB free, about 20 MiB more is needed and "
        + "500 MiB must stay free; free up space and try again"
    private var fake: FakeVaultClient!
    /// The device's number format ("1.5 MB" or "1,5 MB").
    private func mb(_ n: Int64) -> String { ByteCountFormatter.string(fromByteCount: n, countStyle: .file) }

    private func makeModel() async -> AppModel {
        let fake = FakeVaultClient()
        self.fake = fake
        let m = AppModel(tokens: MemoryTokenStore(), hostTokens: MemoryHostTokenStore(),
                         identityStore: MemoryIdentityStore(FakeVaultClient.seededIdentities),
                         device: DeviceInfo(model: "iPhone"), biometry: AvailableBiometry()) { _ in fake }
        await m.loadRepos()
        return m
    }

    func testEstimateAndFreeSpaceShown() async {
        let m = await makeModel()
        fake.estimateBytes = 12_000_000
        fake.freeBytes = 32_000_000_000
        await m.estimateAdd(" https://github.com/acme/vault ")
        XCTAssertEqual(m.addSpace?.url, "https://github.com/acme/vault")
        XCTAssertEqual(m.addSpace?.line, "About \(mb(12_000_000)) (at most), \(mb(32_000_000_000)) free on this device")
        XCTAssertEqual(m.addSpace?.refused, false)
        XCTAssertFalse(m.isBusy)
        XCTAssertNil(m.message, "the estimate never shows a banner")

        await m.estimateAdd("acme/vault")
        XCTAssertEqual(m.addSpace?.line, "About \(mb(12_000_000)) (at most), \(mb(32_000_000_000)) free on this device", "owner/repo shorthand")
    }

    func testUnknownEstimateShowsOnlyFreeSpace() async {
        let m = await makeModel()
        fake.freeBytes = 32_000_000_000
        await m.estimateAdd("https://gitlab.com/acme/vault")
        XCTAssertEqual(m.addSpace?.line, "\(mb(32_000_000_000)) free on this device")
        fake.estimateBytes = -1
        await m.estimateAdd("https://github.com/acme/private")
        XCTAssertEqual(m.addSpace?.line, "\(mb(32_000_000_000)) free on this device")
        XCTAssertEqual(m.addSpace?.refused, false)
    }

    func testNothingShownForARefusedURLOrEmptyField() async {
        let m = await makeModel()
        await m.estimateAdd("https://github.com/acme/vault")
        XCTAssertNotNil(m.addSpace)
        fake.estimateError = "not a repo URL"
        await m.estimateAdd("ftp://x")
        XCTAssertNil(m.addSpace)
        XCTAssertNil(m.message)
        fake.estimateError = nil
        await m.estimateAdd("  ")
        XCTAssertNil(m.addSpace)
    }

    func testWarningBelowTheReserve() async {
        let m = await makeModel()
        fake.estimateBytes = 20 << 20
        fake.freeBytes = SpaceText.minFreeBytes + (10 << 20)
        await m.estimateAdd("https://github.com/acme/vault")
        XCTAssertEqual(m.addSpace?.refused, true, "reserve + estimate does not fit")
        fake.estimateBytes = -1
        await m.estimateAdd("https://github.com/acme/vault")
        XCTAssertEqual(m.addSpace?.refused, false, "without an estimate only the reserve counts")
        fake.freeBytes = SpaceText.minFreeBytes - 1
        await m.estimateAdd("https://github.com/acme/vault")
        XCTAssertEqual(m.addSpace?.refused, true)
        // A free space that cannot be read never warns (Go does not block then either).
        fake.freeSpaceError = "statfs failed"
        await m.estimateAdd("https://github.com/acme/vault")
        XCTAssertNil(m.addSpace?.line)
        XCTAssertEqual(m.addSpace?.refused, false)
    }

    func testLowSpaceErrorShownAsItIsWithoutRetry() async {
        let m = await makeModel()
        fake.addRepoError = lowSpace
        await m.addRepo("https://github.com/acme/vault")
        XCTAssertEqual(m.message?.text, lowSpace)
        XCTAssertEqual(m.message?.kind, .error)
        XCTAssertNil(m.message?.retry)

        fake.setSyncError(repo, "sync conflict: " + lowSpace)
        await m.sync(repo)
        XCTAssertEqual(m.message?.kind, .error, "never the conflict path (Discard / Retry)")
        XCTAssertNil(m.message?.retry)
    }

    func testRepoSizeOnOpenAndRefreshedAfterSync() async {
        let m = await makeModel()
        fake.setRepoSize(repo, 1_500_000)
        await m.openRepo(repo)
        XCTAssertEqual(m.repoSizes[repo], 1_500_000)
        XCTAssertEqual(SpaceText.repoSize(1_500_000), "Size on this device: \(mb(1_500_000))")

        fake.setRepoSize(repo, 2_000_000)
        await m.sync(repo)
        XCTAssertEqual(m.repoSizes[repo], 2_000_000)

        fake.repoSizeError = "walk failed"
        await m.sync(repo)
        XCTAssertNil(m.repoSizes[repo], "a failed read shows nothing")
        XCTAssertEqual(m.message?.kind, .info, "and is no error")
    }
}
