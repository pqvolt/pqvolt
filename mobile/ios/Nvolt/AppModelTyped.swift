import Foundation
import SwiftUI

/// rc2 flows of AppModel: typed secrets (OTP, files, icon packs, F1/O9/IC4/IC5) and branches (AP1/AP2).
/// Every call that decrypts goes through `withUnlock` (one Face ID when locked), as Reveal does. Nothing
/// here keeps a seed or file content longer than its screen: `otpShare`, `otpExportShown` and `revealed`
/// are dropped on navigation, Lock and background.
extension AppModel {
    // MARK: - Types

    nonisolated static func typeMap(_ list: [SecretTypeInfo]) -> [String: SecretTypeInfo] {
        Dictionary(list.map { ($0.key, $0) }, uniquingKeysWith: { a, _ in a })
    }

    /// What `key` is, while the environment is unlocked (nil: unknown / locked: shown as a plain name).
    func secretType(_ ref: EnvRef, key: String) -> SecretTypeInfo? {
        isUnlocked(ref) ? secretTypes[ref]?[key] : nil
    }

    /// Re-reads the types of an unlocked environment (a locked one lists names only).
    func refreshTypes(_ ref: EnvRef) async {
        guard unlocked.contains(ref) else { return }
        guard let list = try? await client.listSecretTypes(ref.repo, project: ref.project, environment: ref.env),
              unlocked.contains(ref) else { return }
        secretTypes[ref] = Self.typeMap(list)
    }

    /// The text for a Reveal tap on a typed secret.
    nonisolated static func typedRefusal(_ t: SecretTypeInfo) -> String {
        if t.isOTP { return TypedText.otpIsTyped(t.key) }
        if t.isFile { return TypedText.fileIsTyped(t.key) }
        if t.isIconPack { return TypedText.packIsTyped(t.key) }
        return TypedText.unknownIsTyped(t.key)
    }

    // MARK: - OTP rows

    /// The current code and period of `key` (no unlock prompt: a locked environment is an error the row shows).
    func otpCode(_ ref: EnvRef, key: String) async throws -> OTPCodeInfo {
        try await client.otpCode(ref.repo, project: ref.project, environment: ref.env, key: key, unixTime: 0)
    }

    /// What the row draws for `key` (no unlock prompt).
    func otpIcon(_ ref: EnvRef, key: String, size: Int = 96) async throws -> OTPIconData {
        try await client.otpIconFor(ref.repo, project: ref.project, environment: ref.env, key: key, size: size)
    }

    /// Tap = Copy (the default action): this device only, expires like every copied secret.
    func copyOTPCode(_ code: String, title: String) {
        SecretPasteboard.copy(code)
        message = UIMessage(text: "Copied the code of \(title). The clipboard clears in \(Int(SecretPasteboard.seconds)) s.",
                            kind: .info)
    }

    /// Reveal action: the base32 seed as the revealed value (the existing Reveal unlock and its 30 s auto-hide).
    func revealOTPSeed(_ ref: EnvRef, key: String) async {
        await perform(ref.repo) {
            let epoch = self.backgroundEpoch
            let seed = try await self.withUnlock(ref) {
                try await $0.revealOTPSeed(ref.repo, project: ref.project, environment: ref.env, key: key)
            }
            guard self.backgroundEpoch == epoch else { return }
            self.revealed = RevealedValue(ref: ref, key: key, value: seed)
        }
    }

    /// Reveal action, full link: the whole stored otpauth URI (with icon= / image=), same unlock and hide rules
    /// as the seed (it holds the seed).
    func revealOTPURI(_ ref: EnvRef, key: String) async {
        await perform(ref.repo) {
            let epoch = self.backgroundEpoch
            let uri = try await self.withUnlock(ref) {
                try await $0.revealOTPURI(ref.repo, project: ref.project, environment: ref.env, key: key)
            }
            guard self.backgroundEpoch == epoch else { return }
            self.revealed = RevealedValue(ref: ref, key: key, value: uri)
        }
    }

    /// Show as QR: the share URI for the QR screen (behind the unlock).
    func loadOTPShare(_ ref: EnvRef, key: String) async {
        await perform(ref.repo) {
            let epoch = self.backgroundEpoch
            let uri = try await self.withUnlock(ref) {
                try await $0.otpShareURI(ref.repo, project: ref.project, environment: ref.env, key: key)
            }
            guard self.backgroundEpoch == epoch, case .otpQR(let r, let k) = self.path.last, r == ref, k == key else { return }
            self.otpShare = OTPShare(ref: ref, key: key, uri: uri)
        }
    }

    // MARK: - Add and import

    /// "Check": what an otpauth:// URI holds (no seed shown, nothing stored).
    func previewOTPURI(_ uri: String) async -> OTPPreview? {
        var out: OTPPreview?
        await perform { out = try await self.client.previewOTPURI(uri.trimmingCharacters(in: .whitespacesAndNewlines)) }
        return out
    }

    /// Stores `uri` as `key` (after the confirmation of its preview). Local until Push.
    func addOTP(_ ref: EnvRef, key: String, uri: String, replace: Bool) async -> Bool {
        var ok = false
        await perform(ref.repo) {
            let p = try await self.withUnlock(ref) {
                try await $0.addOTP(ref.repo, project: ref.project, environment: ref.env, key: key,
                                    uri: uri.trimmingCharacters(in: .whitespacesAndNewlines), replace: replace)
            }
            self.markUnpushed(ref.repo)
            try await self.fetchKeys(ref)
            if case .addOTP(let r) = self.path.last, r == ref { self.path.removeLast() }
            self.message = UIMessage(text: "Added \(p.name.isEmpty ? key : p.name) as \(key) locally. Push to publish it.",
                                     kind: .pushHint(repo: ref.repo))
            ok = true
        }
        return ok
    }

    func previewOTPImport(_ text: String, prefix: String) async -> OTPImportPreview? {
        var out: OTPImportPreview?
        await perform { out = try await self.client.previewOTPImport(text, prefix: prefix) }
        return out
    }

    func importOTP(_ ref: EnvRef, text: String, prefix: String) async -> Bool {
        var ok = false
        await perform(ref.repo) {
            let r = try await self.withUnlock(ref) {
                try await $0.importOTP(ref.repo, project: ref.project, environment: ref.env, text: text, prefix: prefix)
            }
            self.markUnpushed(ref.repo)
            try await self.fetchKeys(ref)
            if case .importOTP(let e) = self.path.last, e == ref { self.path.removeLast() }
            self.message = UIMessage(text: r.summary + " Push to publish them.", kind: .pushHint(repo: ref.repo))
            ok = true
        }
        return ok
    }

    // MARK: - Export OTP codes

    /// Unlocks every chosen environment that is not (one Face ID each: Go reads only unlocked ones), then
    /// previews: entries, QR codes, what is left out by name. No seed in the answer.
    func previewOTPExport(repo: String, project: String, environments: [String]) async -> OTPExportInfo? {
        var out: OTPExportInfo?
        await perform(repo) {
            for env in environments {
                let ref = EnvRef(repo: repo, project: project, env: env)
                if !self.unlocked.contains(ref) { try await self.unlockNow(ref) }
            }
            out = try await self.client.previewOTPExport(repo, project: project, environments: environments)
        }
        return out
    }

    /// After the user confirmed the preview: the migration QR codes (they hold the seeds).
    func exportOTP(repo: String, project: String, environments: [String]) async {
        await perform(repo) {
            let epoch = self.backgroundEpoch
            let info = try await self.client.exportOTP(repo, project: project, environments: environments)
            guard self.backgroundEpoch == epoch else { return }
            self.otpExportShown = OTPExportShown(repo: repo, project: project, info: info)
        }
    }

    func clearOTPExport() { otpExportShown = nil }

    // MARK: - Icons (IC4 / IC5)

    /// Own image or pack icon (`icon` = "<uuid>/<filename>"), or both empty = Reset.
    func setOTPIcon(_ ref: EnvRef, key: String, icon: String, png: Data?) async -> Bool {
        var ok = false
        await perform(ref.repo) {
            try await self.withUnlock(ref) {
                try await $0.setOTPIcon(ref.repo, project: ref.project, environment: ref.env, key: key, icon: icon, png: png)
            }
            self.markUnpushed(ref.repo)
            self.iconRevision += 1
            self.message = UIMessage(text: "Icon of \(key) saved locally. Push to publish it.", kind: .pushHint(repo: ref.repo))
            ok = true
        }
        return ok
    }

    func iconPacks(_ ref: EnvRef) async -> [IconPackInfo] {
        var out: [IconPackInfo] = []
        await perform(ref.repo) {
            out = try await self.withUnlock(ref) {
                try await $0.listIconPacks(ref.repo, project: ref.project, environment: ref.env)
            }
        }
        return out
    }

    func iconPackIcons(_ ref: EnvRef, uuid: String) async -> [IconPackIcon] {
        var out: [IconPackIcon] = []
        await perform(ref.repo) {
            out = try await self.withUnlock(ref) {
                try await $0.iconPackIcons(ref.repo, project: ref.project, environment: ref.env, uuid: uuid)
            }
        }
        return out
    }

    /// One grid cell (no banner on failure: the cell draws the letter).
    func iconPNG(_ ref: EnvRef, ref iconRef: String, size: Int = 64) async -> Data? {
        try? await client.iconPNG(ref.repo, project: ref.project, environment: ref.env, ref: iconRef, size: size)
    }

    func addIconPack(_ ref: EnvRef, key: String, zip: Data, replace: Bool) async -> Bool {
        var ok = false
        await perform(ref.repo) {
            let p = try await self.withUnlock(ref) {
                try await $0.addIconPack(ref.repo, project: ref.project, environment: ref.env, key: key, zip: zip,
                                         replace: replace)
            }
            self.markUnpushed(ref.repo)
            try await self.fetchKeys(ref)
            self.iconRevision += 1
            self.message = UIMessage(text: "\(p.line) saved as \(key) locally. Push to publish it.",
                                     kind: .pushHint(repo: ref.repo))
            ok = true
        }
        return ok
    }

    func removeIconPack(_ ref: EnvRef, key: String) async {
        await perform(ref.repo) {
            try await self.withUnlock(ref) {
                try await $0.removeIconPack(ref.repo, project: ref.project, environment: ref.env, key: key)
            }
            self.markUnpushed(ref.repo)
            try await self.fetchKeys(ref)
            self.iconRevision += 1
            self.message = UIMessage(text: "Removed the icon pack \(key) locally. Push to publish it.",
                                     kind: .pushHint(repo: ref.repo))
        }
    }

    // Device packs (Settings > Icon packs): kept on this device only, never in a vault.

    func loadDeviceIconPacks() async {
        await perform { self.deviceIconPacks = try await self.client.listDeviceIconPacks() }
    }

    func importDeviceIconPack(_ zip: Data) async {
        await perform {
            let p = try await self.client.importDeviceIconPack(zip)
            self.deviceIconPacks = try await self.client.listDeviceIconPacks()
            self.iconRevision += 1
            self.message = UIMessage(text: "\(p.line) added to this \(self.device.noun).", kind: .info)
        }
    }

    func removeDeviceIconPack(_ pack: IconPackInfo) async {
        await perform {
            try await self.client.removeDeviceIconPack(uuid: pack.uuid)
            self.deviceIconPacks = try await self.client.listDeviceIconPacks()
            self.iconRevision += 1
            self.message = UIMessage(text: "Removed the icon pack \(pack.name) from this \(self.device.noun).", kind: .info)
        }
    }

    // MARK: - File secrets (F1) and pack export

    /// The bytes of a file secret or icon pack ZIP, only behind an explicit Save / Share / Export (the unlock
    /// is the Reveal unlock). Never decoded here.
    func secretBytes(_ ref: EnvRef, key: String) async -> Data? {
        var out: Data?
        await perform(ref.repo) {
            let epoch = self.backgroundEpoch
            let data = try await self.withUnlock(ref) {
                try await $0.secretBytes(ref.repo, project: ref.project, environment: ref.env, key: key)
            }
            guard self.backgroundEpoch == epoch else { return }
            out = data
        }
        return out
    }

    /// Share: Go writes the file (0600, its stored name) into a fresh temp folder; the share sheet gets that URL.
    /// The caller deletes the folder with `Self.removeShared` when the sheet closes.
    func sharedFileURL(_ ref: EnvRef, key: String) async -> URL? {
        var out: URL?
        await perform(ref.repo) {
            let dir = FileManager.default.temporaryDirectory.appendingPathComponent("pqvolt-share-\(UUID().uuidString)",
                                                                                    isDirectory: true)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true,
                                                    attributes: [.protectionKey: FileProtectionType.complete])
            do {
                let path = try await self.withUnlock(ref) {
                    try await $0.saveSecretFile(ref.repo, project: ref.project, environment: ref.env, key: key,
                                                path: dir.path, overwrite: false)
                }
                out = URL(fileURLWithPath: path)
            } catch {
                try? FileManager.default.removeItem(at: dir)
                throw error
            }
        }
        return out
    }

    /// Deletes what `sharedFileURL` wrote (its folder).
    nonisolated static func removeShared(_ url: URL) {
        try? FileManager.default.removeItem(at: url.deletingLastPathComponent())
    }

    func reportSaved(_ what: String) {
        message = UIMessage(text: "Saved \(what).", kind: .info)
    }

    // MARK: - Branches (AP1 / AP2)

    /// Adds `url`: asks which branch first when the remote has several (project vaults; an org vault is
    /// refused on any but the default), starts an empty repo (AddRepo does) and says so.
    func addWithBranchChoice(_ url: String) async throws {
        let remote = try await client.listRemoteBranches(url)
        if remote.offersChoice {
            let first = remote.default.isEmpty || !remote.branches.contains(remote.default) ? remote.branches[0] : remote.default
            pendingBranch = PendingBranchChoice(url: url, branches: remote, selected: first)
            return
        }
        try await finishAdd(url, branch: "", empty: remote.empty)
    }

    private func finishAdd(_ url: String, branch: String, empty: Bool) async throws {
        let id = branch.isEmpty ? try await client.addRepo(url, vaultID: nil)
            : try await client.addRepoOnBranch(url, branch: branch)
        repos = try await client.listRepos()
        try await askTrustIfSigned(id)
        if empty { message = UIMessage(text: TypedText.emptyRepoStarted, kind: .info) }
    }

    func selectBranch(_ branch: String) {
        pendingBranch?.selected = branch
    }

    /// "Add" in the branch picker.
    func confirmBranchChoice() async {
        guard let choice = pendingBranch else { return }
        pendingBranch = nil
        await perform {
            let branch = choice.selected == choice.branches.default ? "" : choice.selected
            try await self.finishAdd(choice.url, branch: branch, empty: false)
        }
    }

    func cancelBranchChoice() { cancelBranchChoiceCleaningSSH() }

    func loadBranches(_ repo: String) async -> RepoBranches? {
        var out: RepoBranches?
        await perform(repo) { out = try await self.client.listBranches(repo) }
        return out
    }

    /// Repo settings: switch a project vault to `branch`. Go refuses with local changes not pushed (hint added)
    /// and may report "history rewritten" after switching (S0: the banner offers Review rewrite).
    func switchBranch(_ repo: String, to branch: String) async {
        await perform(repo) {
            do {
                try await self.client.switchBranch(repo, branch: branch)
            } catch {
                // The clone may be on the branch already (S0): keep the lists current, and lock the repo.
                self.unlocked = self.unlocked.filter { $0.repo != repo }
                self.repos = (try? await self.client.listRepos()) ?? self.repos
                let text = error.localizedDescription
                if text.contains("local changes not pushed") { throw VaultError(text + "\n\n" + TypedText.switchRefusedHint) }
                throw error
            }
            self.unlocked = self.unlocked.filter { $0.repo != repo }
            self.secretTypes = self.secretTypes.filter { $0.key.repo != repo }
            self.keys = self.keys.filter { $0.key.repo != repo }
            self.envs = self.envs.filter { !$0.key.hasPrefix(repo + "\u{0}") }
            self.unpushed[repo] = nil
            self.repos = try await self.client.listRepos()
            try await self.loadRepo(repo)
            await self.loadVaultStatus(repo)
            if case .branches(let r) = self.path.last, r == repo { self.path.removeLast() }
            self.message = UIMessage(text: "Switched \(repo) to branch \(branch).", kind: .info)
        }
    }
}
