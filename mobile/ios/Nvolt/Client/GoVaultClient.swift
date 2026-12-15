import Foundation
import LocalAuthentication
import NvoltCore

/// `VaultClient` over the gomobile `MobileClient` and the hardware layer.
///
/// Every Go call runs on one serial dispatch queue, never on the main actor:
/// they block on git, the network and the Secure Enclave, and pkg/mobile holds
/// its repo mutex during Unlock. `lock()` bypasses the queue on purpose: Go's
/// Lock only takes the key mutex, so it never waits behind a running call.
final class GoVaultClient: VaultClient, @unchecked Sendable {
    // @unchecked Sendable: `client` is immutable and the Go Client is safe for
    // concurrent use (pkg/mobile serializes repo operations itself).
    private let client: MobileClient
    private let queue = DispatchQueue(label: "com.vanlid.nvolt.client", qos: .userInitiated)
    /// FreeSpace and EstimateRepoSize take no repo lock in Go: they run here, so the up to 10 s GitHub
    /// request of an estimate never holds up Add or any other call on `queue`.
    private let spaceQueue = DispatchQueue(label: "com.vanlid.nvolt.space", qos: .utility, attributes: .concurrent)

    init(dataDir: URL, token: String) throws {
        guard let c = MobileNewClient(dataDir.path, token) else {
            throw VaultError("could not create the vault client")
        }
        client = c
        #if DEBUG
        testKey = nil
        #endif
    }

    #if DEBUG
    /// UI tests on the fixture vault only (`AppModel.fixture`): Unlock uses
    /// this software key and the "fake" sealer instead of Face ID and the
    /// Secure Enclave. Debug builds only; nil in the app.
    private let testKey: SoftwareClassicalKey?

    init(dataDir: URL, token: String, testKey: SoftwareClassicalKey) throws {
        guard let c = MobileNewClient(dataDir.path, token) else {
            throw VaultError("could not create the vault client")
        }
        client = c
        self.testKey = testKey
    }
    #endif

    /// Runs `body` on the client queue; Go errors become `VaultError` (their
    /// message), `HWError` stays typed.
    private func run<T: Sendable>(_ body: @escaping @Sendable (MobileClient) throws -> T) async throws -> T {
        try await run(on: queue, body)
    }

    private func run<T: Sendable>(on queue: DispatchQueue,
                                  _ body: @escaping @Sendable (MobileClient) throws -> T) async throws -> T {
        try await withCheckedThrowingContinuation { cont in
            queue.async {
                do {
                    cont.resume(returning: try body(self.client))
                } catch let hw as HWError {
                    cont.resume(throwing: hw)
                } catch {
                    cont.resume(throwing: VaultError((error as NSError).localizedDescription))
                }
            }
        }
    }

    /// gomobile's String methods report errors through an NSError pointer
    /// and return "" instead of throwing.
    private static func string(_ body: (NSErrorPointer) -> String) throws -> String {
        var err: NSError?
        let s = body(&err)
        if let err { throw VaultError(err.localizedDescription) }
        return s
    }

    private static func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try JSONDecoder().decode(type, from: Data(json.utf8))
    }

    func addRepo(_ url: String, vaultID: String?) async throws -> String {
        guard let vaultID, !vaultID.isEmpty else {
            return try await run { c in try Self.string { c.addRepo(url, error: $0) } }
        }
        return try await run { c in try Self.string { c.addRepo(withVault: url, vaultID: vaultID, error: $0) } }
    }

    func setHostToken(host: String, username: String, token: String) throws {
        try client.setHostToken(host, username: username, token: token)
    }

    func setRepoToken(repo: String, username: String, token: String) throws {
        try client.setRepoToken(repo, username: username, token: token)
    }

    func listRepos() async throws -> [RepoInfo] {
        try await run { c in try Self.decode([RepoInfo].self, Self.string { c.listRepos($0) }) }
    }

    func listProjects(_ repoID: String) async throws -> [String] {
        try await run { c in try Self.decode([String].self, Self.string { c.listProjects(repoID, error: $0) }) }
    }

    func listEnvs(_ repoID: String, project: String) async throws -> [String] {
        try await run { c in
            try Self.decode([String].self, Self.string { c.listEnvs(repoID, project: project, error: $0) })
        }
    }

    func listKeys(_ repoID: String, project: String, environment: String) async throws -> [String] {
        try await run { c in
            try Self.decode([String].self, Self.string {
                c.listKeys(repoID, project: project, environment: environment, error: $0)
            })
        }
    }

    func listMachines(_ repoID: String) async throws -> [MachineInfo] {
        try await run { c in try Self.decode([MachineInfo].self, Self.string { c.listMachines(repoID, error: $0) }) }
    }

    func reveal(_ repoID: String, project: String, environment: String, key: String) async throws -> String {
        try await run { c in
            try Self.string { c.reveal(repoID, project: project, environment: environment, key: key, error: $0) }
        }
    }

    func put(_ repoID: String, project: String, environment: String, key: String, value: String) async throws {
        try await run { c in try c.put(repoID, project: project, environment: environment, key: key, value: value) }
    }

    func delete(_ repoID: String, project: String, environment: String, key: String) async throws {
        try await run { c in try c.delete(repoID, project: project, environment: environment, key: key) }
    }

    func grant(_ repoID: String, project: String, environment: String, machineID: String) async throws {
        try await run { c in try c.grant(repoID, project: project, environment: environment, machineID: machineID) }
    }

    func sync(_ repoID: String) async throws -> String {
        try await run { c in try Self.string { c.sync(withSummary: repoID, error: $0) } }
    }

    func listAccess(_ repoID: String, project: String, environment: String) async throws -> [AccessInfo] {
        try await run { c in
            try Self.decode([AccessInfo].self, Self.string {
                c.listAccess(repoID, project: project, environment: environment, error: $0)
            })
        }
    }

    func revoke(_ repoID: String, project: String, environment: String, machineIDs: [String], rotate: Bool) async throws {
        let json = String(decoding: try JSONEncoder().encode(machineIDs), as: UTF8.self)
        try await run { c in
            try c.revoke(repoID, project: project, environment: environment, machineIDsJSON: json, rotate: rotate)
        }
    }

    func rotationPending(_ repoID: String, project: String, environment: String) async throws -> RotationStatus {
        try await run { c in
            try Self.decode(RotationStatus.self, Self.string {
                c.rotationPending(repoID, project: project, environment: environment, error: $0)
            })
        }
    }

    func rewrap(_ repoID: String, project: String, environment: String, machineID: String) async throws {
        try await run { c in try c.rewrap(repoID, project: project, environment: environment, machineID: machineID) }
    }

    func discardLocal(_ repoID: String) async throws {
        try await run { c in try c.discardLocal(repoID) }
    }

    func rewriteStatus(_ repoID: String) async throws -> RewriteInfo {
        try await run { c in try Self.decode(RewriteInfo.self, Self.string { c.rewriteStatus(repoID, error: $0) }) }
    }

    func acceptRewrite(_ repoID: String, expectRemote: String) async throws {
        try await run { c in try c.acceptRewrite(repoID, expectRemote: expectRemote) }
    }

    func push(_ repoID: String, message: String) async throws {
        try await run { c in try c.push(repoID, message: message) }
    }

    func join(_ repoID: String, machineName: String, hostname: String) async throws -> RepoIdentity {
        if let problem = MachineNaming.validationError(machineName) { throw VaultError(problem) }
        return try await run { c in
            // No prompt: Join seals the seed but never unseals it.
            let (key, sealer) = try HWIdentity.createForJoin(machineName: machineName)
            do {
                let blob = try c.join(repoID, machineID: key.machineID, hostname: hostname, ck: key, s: sealer)
                return RepoIdentity(machineID: key.machineID, sealedBlob: blob)
            } catch {
                try? HWIdentity.deleteIdentity(machineID: key.machineID)
                throw HWIdentity.diagnose(error, key: key, sealer: sealer)
            }
        }
    }

    func unlock(_ repoID: String, project: String, environment: String, identity: RepoIdentity,
                reason: String) async throws {
        #if DEBUG
        if let key = testKey {
            try await run { c in
                try c.unlock(repoID, project: project, environment: environment, machineID: identity.machineID,
                             ck: key, s: FakeSealer(), sealedBlob: identity.sealedBlob)
            }
            return
        }
        #endif
        // Exactly one Face ID: the evaluated context serves the Secure Enclave
        // key and the Keychain read of the sealed seed.
        let ctx = UncheckedSendable(try await HWIdentity.authenticatedContext(reason: reason))
        try await run { c in
            let (key, sealer) = try HWIdentity.loadForUnlock(machineID: identity.machineID, context: ctx.value)
            do {
                try c.unlock(repoID, project: project, environment: environment, machineID: identity.machineID,
                             ck: key, s: sealer, sealedBlob: identity.sealedBlob)
            } catch {
                throw HWIdentity.diagnose(error, key: key, sealer: sealer)
            }
        }
    }

    func ownMachine(_ repoID: String, identity: RepoIdentity, reason: String) async throws -> OwnMachine {
        #if DEBUG
        if let key = testKey {
            return try await run { c in
                try Self.decode(OwnMachine.self, Self.string {
                    c.ownMachine(repoID, machineID: identity.machineID, ck: key, s: FakeSealer(),
                                 sealedBlob: identity.sealedBlob, error: $0)
                })
            }
        }
        #endif
        // One Face ID, as for Unlock: the sealed seed is read to compute the
        // ML-KEM half of the code.
        let ctx = UncheckedSendable(try await HWIdentity.authenticatedContext(reason: reason))
        return try await run { c in
            let (key, sealer) = try HWIdentity.loadForUnlock(machineID: identity.machineID, context: ctx.value)
            do {
                return try Self.decode(OwnMachine.self, Self.string {
                    c.ownMachine(repoID, machineID: identity.machineID, ck: key, s: sealer,
                                 sealedBlob: identity.sealedBlob, error: $0)
                })
            } catch {
                throw HWIdentity.diagnose(error, key: key, sealer: sealer)
            }
        }
    }

    /// Loads this device's keys for `identity` behind one Face ID (or the
    /// UI-test software key) and runs `body` with them on the client queue.
    private func withDeviceKeys<T: Sendable>(_ identity: RepoIdentity, reason: String,
                                             _ body: @escaping @Sendable (MobileClient, MobileClassicalKeyProtocol, MobileSealerProtocol) throws -> T)
        async throws -> T {
        #if DEBUG
        if let key = testKey {
            return try await run { c in try body(c, key, FakeSealer()) }
        }
        #endif
        let ctx = UncheckedSendable(try await HWIdentity.authenticatedContext(reason: reason))
        return try await run { c in
            let (key, sealer) = try HWIdentity.loadForUnlock(machineID: identity.machineID, context: ctx.value)
            do {
                return try body(c, key, sealer)
            } catch {
                throw HWIdentity.diagnose(error, key: key, sealer: sealer)
            }
        }
    }

    func createEnvironment(_ repoID: String, project: String, environment: String, identity: RepoIdentity,
                           reason: String) async throws {
        try await withDeviceKeys(identity, reason: reason) { c, key, sealer in
            try c.createEnvironment(repoID, project: project, environment: environment, machineID: identity.machineID,
                                    ck: key, s: sealer, sealedBlob: identity.sealedBlob)
        }
    }

    func rotate(_ repoID: String, project: String, environment: String) async throws {
        try await run { c in try c.rotate(repoID, project: project, environment: environment) }
    }

    func removeMachinePlan(_ repoID: String, machineID: String, selfID: String) async throws -> RemovalPlan {
        try await run { c in
            try Self.decode(RemovalPlan.self, Self.string {
                c.removeMachinePlan(repoID, machineID: machineID, selfID: selfID, error: $0)
            })
        }
    }

    func removeMachine(_ repoID: String, machineID: String, identity: RepoIdentity, rotate: Bool,
                       unlockReason: String?) async throws {
        guard let reason = unlockReason else {
            // Nothing to unlock: every affected env is unlocked and rotated (unsigned), or signs (signed).
            // Unsigned without rotation Go refuses nil keys (review 25.4 D-M1): the model always asks then.
            try await run { c in
                try c.removeMachine(repoID, machineID: machineID, selfID: identity.machineID, rotate: rotate,
                                    ck: nil, s: nil, sealedBlob: identity.sealedBlob)
            }
            return
        }
        try await withDeviceKeys(identity, reason: reason) { c, key, sealer in
            try c.removeMachine(repoID, machineID: machineID, selfID: identity.machineID, rotate: rotate,
                                ck: key, s: sealer, sealedBlob: identity.sealedBlob)
        }
    }

    func previewDotEnv(_ repoID: String, project: String, environment: String, text: String) async throws -> DotEnvPreview {
        try await run { c in
            try Self.decode(DotEnvPreview.self, Self.string {
                c.previewDotEnv(repoID, project: project, environment: environment, text: text, error: $0)
            })
        }
    }

    func importDotEnv(_ repoID: String, project: String, environment: String, text: String) async throws {
        try await run { c in try c.importDotEnv(repoID, project: project, environment: environment, text: text) }
    }

    func exportDotEnv(_ repoID: String, project: String, environment: String) async throws -> String {
        try await run { c in
            try Self.string { c.exportDotEnv(repoID, project: project, environment: environment, error: $0) }
        }
    }

    func forgetIdentity(machineID: String) async throws {
        try await run { _ in try HWIdentity.deleteIdentity(machineID: machineID) }
    }

    func lock() {
        client.lock()
    }

    // MARK: Signed vaults (25.4)

    func vaultStatus(_ repoID: String) async throws -> VaultStatus {
        try await run { c in try Self.decode(VaultStatus.self, Self.string { c.vaultStatus(repoID, error: $0) }) }
    }

    func trustVault(_ repoID: String, vaultID: String, machineID: String) async throws {
        try await run { c in try c.trustVault(repoID, vaultID: vaultID, machineID: machineID) }
    }

    func forgetTrust(_ repoID: String) async throws {
        try await run { c in try c.forgetTrust(repoID) }
    }

    func removeRepo(_ repoID: String) async throws {
        try await run { c in try c.removeRepo(repoID) }
    }

    func listKeysStatus(_ repoID: String, project: String, environment: String) async throws -> [KeyStatus] {
        try await run { c in
            try Self.decode([KeyStatus].self, Self.string {
                c.listKeysStatus(repoID, project: project, environment: environment, error: $0)
            })
        }
    }

    func grantInfo(_ repoID: String, machineID: String) async throws -> GrantInfo {
        try await run { c in try Self.decode(GrantInfo.self, Self.string { c.grantInfo(repoID, machineID: machineID, error: $0) }) }
    }

    func grantSigned(_ repoID: String, project: String, environment: String, machineID: String,
                     allowVouch: Bool, code: String) async throws {
        try await run { c in
            try c.grantSigned(repoID, project: project, environment: environment, machineID: machineID, allowVouch: allowVouch,
                              code: code)
        }
    }

    func vouch(_ repoID: String, machineID: String, code: String) async throws {
        try await run { c in try c.vouch(repoID, machineID: machineID, code: code) }
    }

    // MARK: rc2 typed secrets, icons, branches

    func listSecretTypes(_ repoID: String, project: String, environment: String) async throws -> [SecretTypeInfo] {
        try await run { c in
            try Self.decode([SecretTypeInfo].self, Self.string {
                c.listSecretTypes(repoID, project: project, environment: environment, error: $0)
            })
        }
    }

    func fileSecretInfo(_ repoID: String, project: String, environment: String, key: String) async throws -> FileSecretInfo {
        try await run { c in
            try Self.decode(FileSecretInfo.self, Self.string {
                c.fileSecretInfo(repoID, project: project, environment: environment, key: key, error: $0)
            })
        }
    }

    func secretBytes(_ repoID: String, project: String, environment: String, key: String) async throws -> Data {
        try await run { c in
            try c.secretBytes(repoID, project: project, environment: environment, key: key)
        }
    }

    func saveSecretFile(_ repoID: String, project: String, environment: String, key: String, path: String,
                        overwrite: Bool) async throws -> String {
        try await run { c in
            try Self.string {
                c.saveSecretFile(repoID, project: project, environment: environment, key: key, path: path,
                                 overwrite: overwrite, error: $0)
            }
        }
    }

    func exportDotEnvWithNote(_ repoID: String, project: String, environment: String) async throws -> DotEnvExport {
        try await run { c in
            let e = try c.exportDotEnv(withNote: repoID, project: project, environment: environment)
            return DotEnvExport(text: e.text, note: e.note, skipped: e.skipped)
        }
    }

    func otpCode(_ repoID: String, project: String, environment: String, key: String, unixTime: Int64) async throws -> OTPCodeInfo {
        try await run { c in
            OTPCodeInfo(try c.otpCode(repoID, project: project, environment: environment, key: key, unixTime: unixTime))
        }
    }

    func revealOTPSeed(_ repoID: String, project: String, environment: String, key: String) async throws -> String {
        try await run { c in
            try Self.string { c.revealOTPSeed(repoID, project: project, environment: environment, key: key, error: $0) }
        }
    }

    func otpShareURI(_ repoID: String, project: String, environment: String, key: String) async throws -> String {
        try await run { c in
            try Self.string { c.otpShareURI(repoID, project: project, environment: environment, key: key, error: $0) }
        }
    }

    func revealOTPURI(_ repoID: String, project: String, environment: String, key: String) async throws -> String {
        try await run { c in
            try Self.string { c.revealOTPURI(repoID, project: project, environment: environment, key: key, error: $0) }
        }
    }

    func previewOTPURI(_ uri: String) async throws -> OTPPreview {
        try await run { _ in try Self.decode(OTPPreview.self, Self.string { MobilePreviewOTPURI(uri, $0) }) }
    }

    func addOTP(_ repoID: String, project: String, environment: String, key: String, uri: String,
                replace: Bool) async throws -> OTPPreview {
        try await run { c in
            try Self.decode(OTPPreview.self, Self.string {
                c.addOTP(repoID, project: project, environment: environment, key: key, uri: uri, replace: replace, error: $0)
            })
        }
    }

    func setOTPIcon(_ repoID: String, project: String, environment: String, key: String, icon: String,
                    png: Data?) async throws {
        try await run { c in
            try c.setOTPIcon(repoID, project: project, environment: environment, key: key, icon: icon, png: png)
        }
    }

    func previewOTPImport(_ text: String, prefix: String) async throws -> OTPImportPreview {
        try await run { _ in try Self.decode(OTPImportPreview.self, Self.string { MobilePreviewOTPImport(text, prefix, $0) }) }
    }

    func importOTP(_ repoID: String, project: String, environment: String, text: String,
                   prefix: String) async throws -> OTPImportResult {
        try await run { c in
            try Self.decode(OTPImportResult.self, Self.string {
                c.importOTP(repoID, project: project, environment: environment, text: text, prefix: prefix, error: $0)
            })
        }
    }

    private static func json(_ names: [String]) -> String {
        String(decoding: (try? JSONEncoder().encode(names)) ?? Data("[]".utf8), as: UTF8.self)
    }

    func previewOTPExport(_ repoID: String, project: String, environments: [String]) async throws -> OTPExportInfo {
        let envs = Self.json(environments)
        return try await run { c in
            try Self.decode(OTPExportInfo.self, Self.string {
                c.previewOTPExport(repoID, project: project, environmentsJSON: envs, error: $0)
            })
        }
    }

    func exportOTP(_ repoID: String, project: String, environments: [String]) async throws -> OTPExportInfo {
        let envs = Self.json(environments)
        return try await run { c in
            try Self.decode(OTPExportInfo.self, Self.string {
                c.exportOTP(repoID, project: project, environmentsJSON: envs, error: $0)
            })
        }
    }

    func otpIconFor(_ repoID: String, project: String, environment: String, key: String, size: Int) async throws -> OTPIconData {
        try await run { c in
            OTPIconData(try c.otpIcon(for: repoID, project: project, environment: environment, key: key, size: size))
        }
    }

    func listIconPacks(_ repoID: String, project: String, environment: String) async throws -> [IconPackInfo] {
        try await run { c in
            try Self.decode([IconPackInfo].self, Self.string {
                c.listIconPacks(repoID, project: project, environment: environment, error: $0)
            })
        }
    }

    func iconPackIcons(_ repoID: String, project: String, environment: String, uuid: String) async throws -> [IconPackIcon] {
        try await run { c in
            try Self.decode([IconPackIcon].self, Self.string {
                c.iconPackIcons(repoID, project: project, environment: environment, uuid: uuid, error: $0)
            })
        }
    }

    func iconPNG(_ repoID: String, project: String, environment: String, ref: String, size: Int) async throws -> Data {
        try await run { c in
            try c.iconPNG(repoID, project: project, environment: environment, ref: ref, size: size)
        }
    }

    func addIconPack(_ repoID: String, project: String, environment: String, key: String, zip: Data,
                     replace: Bool) async throws -> IconPackInfo {
        try await run { c in
            try Self.decode(IconPackInfo.self, Self.string {
                c.addIconPack(repoID, project: project, environment: environment, key: key, zip: zip, replace: replace, error: $0)
            })
        }
    }

    func removeIconPack(_ repoID: String, project: String, environment: String, key: String) async throws {
        try await run { c in try c.removeIconPack(repoID, project: project, environment: environment, key: key) }
    }

    func importDeviceIconPack(_ zip: Data) async throws -> IconPackInfo {
        try await run { c in try Self.decode(IconPackInfo.self, Self.string { c.importDeviceIconPack(zip, error: $0) }) }
    }

    func listDeviceIconPacks() async throws -> [IconPackInfo] {
        try await run { c in try Self.decode([IconPackInfo].self, Self.string { c.listDeviceIconPacks($0) }) }
    }

    func removeDeviceIconPack(uuid: String) async throws {
        try await run { c in try c.removeDeviceIconPack(uuid) }
    }

    func listRemoteBranches(_ url: String) async throws -> RemoteBranches {
        try await run { c in try Self.decode(RemoteBranches.self, Self.string { c.listRemoteBranches(url, error: $0) }) }
    }

    func addRepoOnBranch(_ url: String, branch: String) async throws -> String {
        try await run { c in try Self.string { c.addRepo(onBranch: url, branch: branch, error: $0) } }
    }

    func listBranches(_ repoID: String) async throws -> RepoBranches {
        try await run { c in try Self.decode(RepoBranches.self, Self.string { c.listBranches(repoID, error: $0) }) }
    }

    func setSSHKey(url: String, pem: Data?) throws {
        try client.setSSHKey(url, privPEM: pem)
    }

    func sshHostKey(_ url: String) async throws -> SSHHostKeyInfo {
        try await run { c in try Self.decode(SSHHostKeyInfo.self, Self.string { c.sshHostKey(url, error: $0) }) }
    }

    func setAppFamily(_ family: String, build: String) throws { try client.setAppFamily(family, build: build) }

    func fetchReleaseData(channel: String) async throws -> ReleaseDataResult {
        try await run { c in try Self.decode(ReleaseDataResult.self, Self.string { c.fetchReleaseData(channel, error: $0) }) }
    }

    func takeSSHNotices() throws -> [String] {
        try Self.decode([String].self, Self.string { client.takeSSHNotices($0) })
    }

    func acceptChangedSSHHostKey(_ url: String, key: String) async throws {
        try await run { c in try c.acceptChangedSSHHostKey(url, key: key) }
    }

    func listDownloadableIconPacks() async throws -> [DownloadablePack] {
        try await run { c in try Self.decode([DownloadablePack].self, Self.string { c.listDownloadableIconPacks($0) }) }
    }

    func downloadIconPack(uuid: String) async throws -> IconPackInfo {
        try await run { c in try Self.decode(IconPackInfo.self, Self.string { c.downloadIconPack(uuid, error: $0) }) }
    }

    func acceptSSHHostKey(_ url: String, key: String) async throws {
        try await run { c in try c.acceptSSHHostKey(url, key: key) }
    }

    func switchBranch(_ repoID: String, branch: String) async throws {
        try await run { c in try c.switchBranch(repoID, branch: branch) }
    }

    func freeSpace() async throws -> Int64 {
        try await run(on: spaceQueue) { c in
            var n: Int64 = 0
            try c.freeSpace(&n)
            return n
        }
    }

    func repoSize(_ repoID: String) async throws -> Int64 {
        try await run { c in
            var n: Int64 = 0
            try c.repoSize(repoID, ret0_: &n)
            return n
        }
    }

    func estimateRepoSize(_ url: String) async throws -> Int64 {
        try await run(on: spaceQueue) { c in
            var n: Int64 = -1
            try c.estimateRepoSize(url, ret0_: &n)
            return n
        }
    }
}

/// Moves a value the compiler cannot prove Sendable across one hop. Used for
/// the evaluated LAContext: it is only read after evaluation (see
/// KeychainSealer's Sendable note).
struct UncheckedSendable<T>: @unchecked Sendable {
    let value: T
    init(_ value: T) { self.value = value }
}
