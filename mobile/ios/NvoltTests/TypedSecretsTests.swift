import UIKit
import XCTest

@testable import Nvolt

/// rc2 typed secrets (O9 OTP, IC4/IC5 icons, F1 files) and branches (AP1/AP2): the display logic, the JSON
/// shapes, and the model flows on the fake client; Go's own rules are tested in pkg/mobile
/// (typed_test.go, otpapi_test.go, iconapi_test.go, branch_test.go).
@MainActor
final class TypedSecretsTests: XCTestCase {
    private var fake: FakeVaultClient!
    private let repo = "vanlid_nvolt-test-vault"
    private var ref: EnvRef { EnvRef(repo: repo, project: "demo", env: "default") }

    private func makeModel() -> AppModel {
        let fake = FakeVaultClient()
        self.fake = fake
        return AppModel(tokens: MemoryTokenStore(), hostTokens: MemoryHostTokenStore(),
                        identityStore: MemoryIdentityStore(FakeVaultClient.seededIdentities),
                        device: DeviceInfo(model: "iPhone"), biometry: AvailableBiometry()) { _ in fake }
    }

    // Copies are captured, never put on the simulator's pasteboard (SecretPasteboard.testCopies).
    override func setUp() {
        super.setUp()
        SecretPasteboard.testCopies = []
    }

    override func tearDown() {
        SecretPasteboard.testCopies = nil
        super.tearDown()
    }

    // MARK: OTP display logic

    func testCountdownAndRefreshAtThePeriodBoundary() {
        let e = OTPCodeInfo(code: "123456", secondsLeft: 20)
        XCTAssertEqual(OTPDisplay.remaining(e, elapsed: 5), 15)
        XCTAssertFalse(OTPDisplay.expired(e, elapsed: 19.9))
        XCTAssertTrue(OTPDisplay.expired(e, elapsed: 20), "regenerated at the boundary")
        XCTAssertEqual(OTPDisplay.remaining(e, elapsed: 99), 0, "never negative")
        XCTAssertEqual(OTPDisplay.fraction(e, elapsed: 0), 20.0 / 30.0, accuracy: 0.0001)
        XCTAssertEqual(OTPDisplay.fraction(OTPCodeInfo(code: "1", secondsLeft: 30), elapsed: 0), 1)
        XCTAssertEqual(OTPDisplay.secondsText(e, elapsed: 0.4), "20", "rounded up while time is left")
        XCTAssertEqual(OTPDisplay.fraction(OTPCodeInfo(period: 0, code: "1", secondsLeft: 5), elapsed: 0), 0)
    }

    func testCodeGrouping() {
        XCTAssertEqual(OTPDisplay.grouped("123456", steam: false), "123 456")
        XCTAssertEqual(OTPDisplay.grouped("12345678", steam: false), "1234 5678")
        XCTAssertEqual(OTPDisplay.grouped("1234567", steam: false), "1234 567")
        XCTAssertEqual(OTPDisplay.grouped("2BKXY", steam: true), "2BKXY", "Steam codes are letters, kept as is")
        XCTAssertEqual(OTPDisplay.grouped("12", steam: false), "12")
    }

    func testRowTitleAndSubtitle() {
        let e = OTPCodeInfo(issuer: "GitHub", account: "me@example.com", code: "111111", secondsLeft: 3)
        XCTAssertEqual(e.title, "GitHub")
        XCTAssertEqual(e.subtitle, "me@example.com")
        let noIssuer = OTPCodeInfo(account: "bob", name: "bob", code: "1", secondsLeft: 3)
        XCTAssertEqual(noIssuer.title, "bob")
        XCTAssertEqual(noIssuer.subtitle, "bob" == noIssuer.title ? "" : "bob")
    }

    func testSuggestedKeyNameFollowsTheImportRule() {
        XCTAssertEqual(OTPKeyName.suggest(issuer: "GitHub", account: "me@example.com"), "OTP_GITHUB_ME_EXAMPLE_COM")
        XCTAssertEqual(OTPKeyName.suggest(issuer: "", account: ""), "OTP_ENTRY")
        XCTAssertEqual(OTPKeyName.suggest(issuer: "A  b--c", account: "", prefix: "X_"), "X_A_B_C")
        XCTAssertLessThanOrEqual(OTPKeyName.suggest(issuer: String(repeating: "x", count: 300), account: "").count, 100)
    }

    // MARK: JSON shapes of Go

    func testGoJSONDecodes() throws {
        let types = try JSONDecoder().decode([SecretTypeInfo].self, from: Data("""
        [{"key":"A","type":"plain"},{"key":"OTP_X","type":"otp","label":"GitHub (me)"},
         {"key":"F","type":"file","name":"cert.pem","size":2048},{"key":"BAD","type":"","error":"does not verify"},
         {"key":"U","type":"unknown"}]
        """.utf8))
        XCTAssertEqual(types.map(\.type), ["plain", "otp", "file", "", "unknown"])
        XCTAssertTrue(types[1].isOTP && types[2].isFile && types[4].isUnknown && types[4].isTyped)
        XCTAssertFalse(types[0].isTyped)
        XCTAssertEqual(types[3].error, "does not verify")
        XCTAssertEqual(FileText.line(name: types[2].name, size: types[2].size), "File: cert.pem, 2 KB")

        let export = try JSONDecoder().decode(OTPExportInfo.self, from: Data("""
        {"count":3,"environments":["default"],"qr_codes":1,"left_out":[{"label":"Steam (me)","reason":"Steam Guard"}],
         "skipped_environments":["prod"],"not_otp":["API_KEY"],"uris":["otpauth-migration://offline?data=x"]}
        """.utf8))
        XCTAssertEqual(export.count, 3)
        XCTAssertEqual(export.leftOut.map(\.label), ["Steam (me)"])
        XCTAssertEqual(export.skippedEnvironments, ["prod"])
        XCTAssertEqual(export.pageTitle(0), "QR code 1 of 1")

        let repos = try JSONDecoder().decode([RepoInfo].self, from: Data("""
        [{"id":"a_b","url":"https://x/a/b","kind":"project","branch":"dev"},{"id":"c_d","url":"https://x/c/d","kind":"org"}]
        """.utf8))
        XCTAssertEqual(repos.map(\.branch), ["dev", ""], "an older core sends no branch")

        let remote = try JSONDecoder().decode(RemoteBranches.self, from: Data(#"{"default":"main","branches":["main","dev"],"empty":false}"#.utf8))
        XCTAssertTrue(remote.offersChoice)
        XCTAssertFalse(RemoteBranches(default: "main", branches: ["main"]).offersChoice)
        XCTAssertFalse(RemoteBranches(default: "", branches: [], empty: true).offersChoice)

        let pack = try JSONDecoder().decode(IconPackInfo.self, from: Data(#"{"source":"device","uuid":"u1","name":"Brands","version":2,"icons":1,"size":10}"#.utf8))
        XCTAssertEqual(pack.line, "Icon pack: Brands, 1 icon")
        XCTAssertTrue(pack.isDevice)
    }

    // MARK: The real Go core through the bindings (no vault needed)

    func testRealCorePreviewsAnOTPURI() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("otp-real-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let client = try GoVaultClient(dataDir: dir, token: "")
        let p = try await client.previewOTPURI("otpauth://totp/Example:alice@example.com?secret=JBSWY3DPEHPK3PXP&issuer=Example")
        XCTAssertEqual(p.issuer, "Example")
        XCTAssertEqual(p.account, "alice@example.com")
        XCTAssertEqual(p.digits, 6)
        XCTAssertEqual(p.period, 30)
        XCTAssertFalse(p.detail.isEmpty)
        do {
            _ = try await client.previewOTPURI("https://example.com")
            XCTFail("not an otpauth URI")
        } catch {
            XCTAssertFalse(error.localizedDescription.isEmpty)
        }
        let packs = try await client.listDeviceIconPacks()
        XCTAssertEqual(packs, [], "no device icon packs yet")
        let branches = try await client.listRepos()
        XCTAssertEqual(branches, [])
    }

    // MARK: Reveal and the types

    func testRevealAsksTheTypesFirstAndNeverFetchesATypedValue() async {
        let model = makeModel()
        fake.seedOTP(ref, key: "OTP_GITHUB", issuer: "GitHub", account: "me")
        fake.seedFile(ref, key: "CERT", name: "cert.pem", bytes: Data(repeating: 1, count: 2048))
        await model.unlock(ref)
        XCTAssertEqual(model.secretType(ref, key: "OTP_GITHUB")?.type, "otp", "types load with the unlock")
        await model.reveal(ref, key: "OTP_GITHUB")
        XCTAssertNil(model.revealed)
        XCTAssertEqual(model.message?.text, TypedText.otpIsTyped("OTP_GITHUB"))
        await model.reveal(ref, key: "CERT")
        XCTAssertNil(model.revealed)
        XCTAssertEqual(model.message?.text, TypedText.fileIsTyped("CERT"))
        XCTAssertEqual(fake.revealCalls, 0, "Reveal never reached the core for a typed value")
        await model.reveal(ref, key: "API_KEY")
        XCTAssertEqual(model.revealed?.value, "s3cret-value-123")
        XCTAssertEqual(fake.revealCalls, 1)
    }

    func testRevealOfALockedEnvironmentUnlocksThenRefuses() async {
        let model = makeModel()
        fake.seedOTP(ref, key: "OTP_X", issuer: "X", account: "y")
        XCTAssertFalse(model.isUnlocked(ref))
        await model.reveal(ref, key: "OTP_X")
        XCTAssertTrue(model.isUnlocked(ref), "one unlock (Face ID)")
        XCTAssertNil(model.revealed)
        XCTAssertEqual(model.message?.text, TypedText.otpIsTyped("OTP_X"))
    }

    func testUnknownTypeIsNotRevealed() async {
        let model = makeModel()
        fake.seedUnknown(ref, key: "FUTURE")
        await model.reveal(ref, key: "FUTURE")
        XCTAssertNil(model.revealed)
        XCTAssertEqual(model.message?.text, TypedText.unknownIsTyped("FUTURE"))
        XCTAssertTrue(TypedText.unknownIsTyped("FUTURE").contains("update pqvolt"))
    }

    func testTypesDropWithTheLock() async {
        let model = makeModel()
        fake.seedOTP(ref, key: "OTP_X", issuer: "X", account: "y")
        await model.unlock(ref)
        XCTAssertNotNil(model.secretType(ref, key: "OTP_X"))
        model.lock()
        XCTAssertNil(model.secretType(ref, key: "OTP_X"), "a locked list shows names only")
        XCTAssertTrue(model.secretTypes.isEmpty)
    }

    // MARK: OTP flows

    func testCodeCopyAndSeedReveal() async throws {
        let model = makeModel()
        fake.seedOTP(ref, key: "OTP_X", issuer: "GitHub", account: "me", seed: "SEEDSEEDSEED")
        await model.unlock(ref)
        let e = try await model.otpCode(ref, key: "OTP_X")
        XCTAssertEqual(e.title, "GitHub")
        XCTAssertEqual(e.code.count, 6)
        XCTAssertTrue((1...30).contains(e.secondsLeft))
        model.copyOTPCode(e.code, title: e.title)
        let pasted = copiedText()
        XCTAssertEqual(pasted, e.code)
        XCTAssertTrue(model.message?.text.hasPrefix("Copied the code of GitHub") ?? false)
        XCTAssertFalse(model.message?.text.contains(e.code) ?? true, "the banner never shows the code")
        await model.revealOTPSeed(ref, key: "OTP_X")
        XCTAssertEqual(model.revealed, RevealedValue(ref: ref, key: "OTP_X", value: "SEEDSEEDSEED"))
        model.scenePhaseChanged(.background)
        XCTAssertNil(model.revealed, "dropped in the background like a revealed value")
        await model.unlock(ref)
        await model.revealOTPURI(ref, key: "OTP_X")
        XCTAssertTrue(model.revealed?.value.hasPrefix("otpauth://totp/") ?? false, "the full link, same revealed state")
        model.hide()
        XCTAssertNil(model.revealed)
    }

    func testShowAsQRHoldsTheURIOnlyWhileTheScreenIsOpen() async {
        let model = makeModel()
        fake.seedOTP(ref, key: "OTP_X", issuer: "GitHub", account: "me", seed: "SEEDSEEDSEED")
        model.path = [.keys(ref), .otpQR(ref, key: "OTP_X")]
        await model.loadOTPShare(ref, key: "OTP_X")
        XCTAssertEqual(model.otpShare?.key, "OTP_X")
        XCTAssertTrue(model.otpShare?.uri.hasPrefix("otpauth://totp/") ?? false)
        XCTAssertFalse(model.otpShare?.uri.contains("icon=") ?? true)
        model.path.removeLast()
        XCTAssertNil(model.otpShare, "leaving the screen drops the seed URI")
        model.path.append(.otpQR(ref, key: "OTP_X"))
        await model.loadOTPShare(ref, key: "OTP_X")
        model.lock()
        XCTAssertNil(model.otpShare, "Lock drops it too")
    }

    func testAddOTPChecksThenStoresLocally() async {
        let model = makeModel()
        model.path = [.keys(ref), .addOTP(ref)]
        let uri = "otpauth://totp/Example:alice@example.com?secret=JBSWY3DPEHPK3PXP&issuer=Example&foo=bar"
        let p = await model.previewOTPURI(uri)
        XCTAssertEqual(p?.issuer, "Example")
        XCTAssertEqual(p?.ignored, ["foo"], "parameters that are not used are shown")
        XCTAssertTrue(fake.typedCalls.isEmpty, "the preview stores nothing")
        let ok = await model.addOTP(ref, key: "OTP_EXAMPLE", uri: uri, replace: false)
        XCTAssertTrue(ok, model.message?.text ?? "")
        XCTAssertEqual(model.path.last, .keys(ref), "back to the list")
        XCTAssertEqual(model.secretType(ref, key: "OTP_EXAMPLE")?.type, "otp")
        XCTAssertEqual(model.unpushedCount(repo), AppModel.unpushedUnknown)
        // an existing key is refused unless replace
        let again = await model.addOTP(ref, key: "OTP_EXAMPLE", uri: uri, replace: false)
        XCTAssertFalse(again)
        XCTAssertTrue(model.message?.text.contains("already exists") ?? false)
        let replaced = await model.addOTP(ref, key: "OTP_EXAMPLE", uri: uri, replace: true)
        XCTAssertTrue(replaced)
    }

    func testAddOTPRefusesAnythingButAnOTPURI() async {
        let model = makeModel()
        let p = await model.previewOTPURI("https://example.com")
        XCTAssertNil(p)
        XCTAssertEqual(model.message?.kind, .error)
    }

    func testImportOTPPreviewThenImport() async {
        let model = makeModel()
        model.path = [.keys(ref), .importOTP(ref)]
        let text = "otpauth://totp/A:one?secret=JBSWY3DPEHPK3PXP&issuer=A\nnot a uri"
        let preview = await model.previewOTPImport(text, prefix: "OTP_")
        XCTAssertEqual(preview?.importable.map(\.key), ["OTP_A_ONE"])
        XCTAssertEqual(preview?.entries.count, 2)
        let ok = await model.importOTP(ref, text: text, prefix: "OTP_")
        XCTAssertTrue(ok)
        XCTAssertTrue(model.message?.text.hasPrefix("Imported 1 OTP entry locally.") ?? false, model.message?.text ?? "")
        XCTAssertTrue(model.message?.text.contains("Refused: line") ?? false)
        // a second import: the key exists and is never replaced
        let again = await model.importOTP(ref, text: "otpauth://totp/A:one?secret=JBSWY3DPEHPK3PXP&issuer=A", prefix: "OTP_")
        XCTAssertFalse(again, "nothing stored is an error")
    }

    func testExportUnlocksChosenEnvironmentsAndListsWhatIsLeftOut() async {
        let model = makeModel()
        let prod = EnvRef(repo: repo, project: "demo", env: "prod")
        fake.seedOTP(ref, key: "OTP_A", issuer: "A", account: "a")
        fake.seedOTP(ref, key: "OTP_STEAM", issuer: "Steam", account: "s", steam: true)
        fake.seedOTP(prod, key: "OTP_B", issuer: "B", account: "b")
        let info = await model.previewOTPExport(repo: repo, project: "demo", environments: ["default", "prod"])
        XCTAssertTrue(model.isUnlocked(ref) && model.isUnlocked(prod), "each environment is unlocked first")
        XCTAssertEqual(info?.count, 2)
        XCTAssertEqual(info?.leftOut.map(\.label), ["Steam (s)"], "left out by name")
        XCTAssertEqual(info?.notOTP, [])
        XCTAssertTrue(info?.uris.isEmpty ?? false, "the preview carries no seeds")
        XCTAssertNil(model.otpExportShown)
        await model.exportOTP(repo: repo, project: "demo", environments: ["default", "prod"])
        XCTAssertEqual(model.otpExportShown?.info.uris.count, 1)
        XCTAssertEqual(fake.typedCalls.filter { $0 == "exportOTP" }.count, 1)
        model.scenePhaseChanged(.inactive)
        XCTAssertNil(model.otpExportShown, "the QR codes do not outlive the screen")
    }

    func testExportWithNoOTPIsAnError() async {
        let model = makeModel()
        let info = await model.previewOTPExport(repo: repo, project: "demo", environments: ["default"])
        XCTAssertNil(info)
        XCTAssertEqual(model.message?.kind, .error)
    }

    // MARK: Icons

    func testSetIconBumpsTheRevisionAndResetClearsIt() async throws {
        let model = makeModel()
        fake.seedOTP(ref, key: "OTP_X", issuer: "X", account: "y")
        let before = model.iconRevision
        let ok = await model.setOTPIcon(ref, key: "OTP_X", icon: "uuid-P/github.png", png: nil)
        XCTAssertTrue(ok)
        XCTAssertEqual(model.iconRevision, before + 1)
        let icon = try await model.otpIcon(ref, key: "OTP_X")
        XCTAssertEqual(icon.source, "icon")
        let reset = await model.setOTPIcon(ref, key: "OTP_X", icon: "", png: nil)
        XCTAssertTrue(reset)
        let letter = try await model.otpIcon(ref, key: "OTP_X")
        XCTAssertEqual(letter.source, "letter")
        XCTAssertEqual(letter.letter, "X")
    }

    func testPackListShowsNameAndCountNeverContent() async {
        let model = makeModel()
        fake.seedPack(ref, key: "ICONS_BRANDS", name: "Brands", icons: ["a.png", "b.png", "c.png"])
        await model.unlock(ref)
        XCTAssertEqual(model.secretType(ref, key: "ICONS_BRANDS")?.type, "iconpack")
        await model.reveal(ref, key: "ICONS_BRANDS")
        XCTAssertNil(model.revealed)
        let packs = await model.iconPacks(ref)
        XCTAssertEqual(packs.map(\.line), ["Icon pack: Brands, 3 icons"])
        let icons = await model.iconPackIcons(ref, uuid: packs[0].uuid)
        XCTAssertEqual(icons.map(\.filename), ["a.png", "b.png", "c.png"])
        XCTAssertEqual(icons[0].ref(uuid: packs[0].uuid), "uuid-ICONS_BRANDS/a.png")
        let ok = await model.addIconPack(ref, key: "ICONS_NEW", zip: Data([1, 2, 3]), replace: false)
        XCTAssertTrue(ok)
        await model.removeIconPack(ref, key: "ICONS_NEW")
        XCTAssertNil(model.secretType(ref, key: "ICONS_NEW"))
        XCTAssertEqual(PickedFile.packKeyName("My Brand Pack.zip"), "ICONS_MY_BRAND_PACK")
    }

    func testDevicePacksAreListedAddedAndRemoved() async {
        let model = makeModel()
        await model.loadDeviceIconPacks()
        XCTAssertEqual(model.deviceIconPacks, [])
        await model.importDeviceIconPack(Data([1]))
        XCTAssertEqual(model.deviceIconPacks.count, 1)
        XCTAssertTrue(model.message?.text.hasPrefix("Icon pack: ") ?? false)
        await model.removeDeviceIconPack(model.deviceIconPacks[0])
        XCTAssertEqual(model.deviceIconPacks, [])
    }

    func testIconScalerKeepsWithinTheLimits() throws {
        let bf = UIGraphicsImageRendererFormat(); bf.scale = 1
        let big = UIGraphicsImageRenderer(size: CGSize(width: 600, height: 300), format: bf).image { ctx in
            UIColor.red.setFill()
            ctx.fill(CGRect(x: 0, y: 0, width: 600, height: 300))
        }
        let png = try XCTUnwrap(IconScaler.iconPNG(from: try XCTUnwrap(big.pngData())))
        XCTAssertLessThanOrEqual(png.count, IconScaler.maxBytes)
        let out = try XCTUnwrap(UIImage(data: png)?.cgImage)
        XCTAssertLessThanOrEqual(max(out.width, out.height), 128)
        XCTAssertEqual(out.width, 128)
        XCTAssertEqual(out.height, 64, "aspect kept")
        // small images are not scaled up
        let f = UIGraphicsImageRendererFormat(); f.scale = 1
        let small = UIGraphicsImageRenderer(size: CGSize(width: 20, height: 20), format: f).image { _ in }
        let smallPNG = try XCTUnwrap(IconScaler.png(from: try XCTUnwrap(small.pngData()), side: 128))
        XCTAssertEqual(UIImage(data: smallPNG)?.cgImage?.width, 20)
        XCTAssertNil(IconScaler.iconPNG(from: Data("not an image".utf8)))
    }

    // MARK: Files and .env

    func testFileInfoSaveAndCopyAsEnvNote() async throws {
        let model = makeModel()
        let bytes = Data((0..<2048).map { UInt8($0 % 251) })
        fake.seedFile(ref, key: "CERT", name: "cert.pem", bytes: bytes)
        fake.seedOTP(ref, key: "OTP_X", issuer: "X", account: "y")
        await model.unlock(ref)
        let t = try XCTUnwrap(model.secretType(ref, key: "CERT"))
        XCTAssertEqual(FileText.line(name: t.name, size: t.size), "File: cert.pem, 2 KB")
        XCTAssertFalse(fake.typedCalls.contains("secretBytes CERT"), "nothing is fetched until asked")
        let data = await model.secretBytes(ref, key: "CERT")
        XCTAssertEqual(data, bytes)
        let url = await model.sharedFileURL(ref, key: "CERT")
        let shared = try XCTUnwrap(url)
        XCTAssertEqual(shared.lastPathComponent, "cert.pem", "the stored name")
        XCTAssertEqual(try Data(contentsOf: shared), bytes)
        AppModel.removeShared(shared)
        XCTAssertFalse(FileManager.default.fileExists(atPath: shared.deletingLastPathComponent().path))

        await model.copyDotEnv(ref)
        let text = model.message?.text ?? ""
        XCTAssertTrue(text.hasPrefix("Copied 2 secret(s) of demo/default as .env."), text)
        XCTAssertTrue(text.contains("Note: skipped 1 OTP entry"), "the note is shown: \(text)")
        XCTAssertTrue(text.contains("1 icon pack(s) and file(s)"), text)
        let pasted = copiedText()
        XCTAssertFalse(pasted?.contains("OTP_X") ?? true, "typed values are not in the text")
    }

    func testDotEnvMessageWithoutANote() {
        XCTAssertEqual(AppModel.dotEnvCopied(count: 2, title: "demo/default", note: ""),
                       "Copied 2 secret(s) of demo/default as .env. The clipboard clears in 60 s.")
    }

    // MARK: Branches (AP1 / AP2)

    private let projectURL = "https://github.com/vanlid/proj-vault"

    func testAddWithSeveralBranchesAsksFirstWithTheDefaultSelected() async {
        let model = makeModel()
        fake.setRemoteBranches(projectURL, RemoteBranches(default: "main", branches: ["dev", "main", "release"]))
        await model.addRepo(projectURL)
        XCTAssertEqual(model.pendingBranch?.selected, "main", "the default is preselected")
        XCTAssertFalse(model.repos.contains { $0.id == "vanlid_proj-vault" }, "nothing is added before the choice")
        model.selectBranch("dev")
        await model.confirmBranchChoice()
        XCTAssertNil(model.pendingBranch)
        let added = model.repos.first { $0.id == "vanlid_proj-vault" }
        XCTAssertEqual(added?.kind, "project")
        XCTAssertEqual(added?.branch, "dev", "the branch is the core's: ListRepos")
        XCTAssertEqual(fake.typedCalls.last, "addRepoOnBranch \(projectURL) dev")
    }

    func testDefaultBranchChoiceAddsOnTheDefault() async {
        let model = makeModel()
        fake.setRemoteBranches(projectURL, RemoteBranches(default: "main", branches: ["dev", "main"]))
        await model.addRepo(projectURL)
        await model.confirmBranchChoice()
        XCTAssertEqual(model.repos.first { $0.id == "vanlid_proj-vault" }?.branch, "main")
        XCTAssertTrue(model.repos.contains { $0.id == "vanlid_proj-vault" })
    }

    func testOneBranchOrAnOrgVaultShowsNoPicker() async {
        let model = makeModel()
        fake.setRemoteBranches("https://github.com/vanlid/one", RemoteBranches(default: "main", branches: ["main"]))
        await model.addRepo("https://github.com/vanlid/one")
        XCTAssertNil(model.pendingBranch)
        XCTAssertTrue(model.repos.contains { $0.id == "vanlid_one" })
    }

    func testCancelledBranchChoiceAddsNothing() async {
        let model = makeModel()
        fake.setRemoteBranches(projectURL, RemoteBranches(default: "main", branches: ["dev", "main"]))
        await model.addRepo(projectURL)
        model.cancelBranchChoice()
        XCTAssertNil(model.pendingBranch)
        XCTAssertFalse(model.repos.contains { $0.id == "vanlid_proj-vault" })
    }

    func testOrgVaultOnAnotherBranchIsRefused() async {
        let model = makeModel()
        fake.setRemoteBranches("https://github.com/vanlid/orgv", RemoteBranches(default: "main", branches: ["dev", "main"]), project: false)
        await model.addRepo("https://github.com/vanlid/orgv")
        model.selectBranch("dev")
        await model.confirmBranchChoice()
        XCTAssertEqual(model.message?.kind, .error)
        XCTAssertTrue(model.message?.text.contains("org vaults use the default branch") ?? false, model.message?.text ?? "")
        XCTAssertFalse(model.repos.contains { $0.id == "vanlid_orgv" }, "the clone is removed")
    }

    func testEmptyRepoIsStartedAndSaysSo() async {
        let model = makeModel()
        fake.setRemoteBranches("https://github.com/vanlid/fresh", RemoteBranches(default: "", branches: [], empty: true), project: false)
        await model.addRepo("https://github.com/vanlid/fresh")
        XCTAssertNil(model.pendingBranch)
        XCTAssertTrue(model.repos.contains { $0.id == "vanlid_fresh" })
        XCTAssertEqual(model.message?.text, TypedText.emptyRepoStarted)
    }

    func testSwitchBranchRefusedWithLocalChangesShowsTheHint() async {
        let model = makeModel()
        fake.setRemoteBranches(projectURL, RemoteBranches(default: "main", branches: ["dev", "main"]))
        await model.addRepo(projectURL)
        await model.confirmBranchChoice()
        let id = "vanlid_proj-vault"
        let list = await model.loadBranches(id)
        XCTAssertEqual(list?.current, "main")
        fake.addLocalChange(id)
        await model.switchBranch(id, to: "dev")
        XCTAssertEqual(model.message?.kind, .error)
        XCTAssertTrue(model.message?.text.contains("local changes not pushed") ?? false)
        XCTAssertTrue(model.message?.text.hasSuffix(TypedText.switchRefusedHint) ?? false, "the hint is added")
        XCTAssertEqual(model.repos.first { $0.id == id }?.branch, "main")
    }

    func testSwitchBranchSucceedsAndLocks() async {
        let model = makeModel()
        fake.setRemoteBranches(projectURL, RemoteBranches(default: "main", branches: ["dev", "main"]))
        await model.addRepo(projectURL)
        await model.confirmBranchChoice()
        let id = "vanlid_proj-vault"
        model.path = [.repo(id), .branches(id)]
        await model.switchBranch(id, to: "dev")
        XCTAssertEqual(model.repos.first { $0.id == id }?.branch, "dev")
        XCTAssertEqual(model.path, [.repo(id)], "back to the repo screen")
        XCTAssertEqual(model.message?.text, "Switched \(id) to branch dev.")
    }

    func testSwitchBranchHistoryRewrittenOffersReviewRewrite() async {
        let model = makeModel()
        fake.setRemoteBranches(projectURL, RemoteBranches(default: "main", branches: ["dev", "main"]))
        await model.addRepo(projectURL)
        await model.confirmBranchChoice()
        let id = "vanlid_proj-vault"
        fake.setSwitchError(id, "history rewritten: the remote branch was force-pushed")
        await model.switchBranch(id, to: "dev")
        XCTAssertEqual(model.message?.kind, .rewritten(repo: id), "S0: Review rewrite, never Discard local changes")
        XCTAssertEqual(model.repos.first { $0.id == id }?.branch, "dev", "the clone is on the branch already")
    }

    // MARK: AP7: the dev family

    func testDevVersionStringAndMarker() {
        XCTAssertFalse(DevFamily.isDev(), "the unit-test host is the release family")
        XCTAssertFalse(DevFamily.versionText().contains("-dev"))
        XCTAssertTrue(DevFamily.versionText().hasSuffix(")"))
        // The Info.plist keys the dev family sets (project.yml configuration Dev).
        let dev = AppUpdateIdentity(family: "dev", base: "1.0.25.3", build: "5", commit: "")
        XCTAssertTrue(dev.isDev)
        XCTAssertTrue(DevFamily.aboutText.contains("dev.vanlid.pqvolt.dev"))
    }
}
