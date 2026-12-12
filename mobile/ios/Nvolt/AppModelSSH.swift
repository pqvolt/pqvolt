import Foundation

/// rc2 K: adding a repo over SSH with a per-repo deploy key. Flow: SSH URL -> new Ed25519 key -> the user adds its
/// public half at the host (write access) -> the private half goes to the Keychain and to Go (memory) -> the
/// host key is read and shown -> the user confirms its fingerprint (first contact) -> accepted -> AddRepo.
/// A changed host key is refused by Go and shown as an error: there is no override (remove the repo, add again).
extension AppModel {
    /// Step 1 (from `addRepo`): a fresh key, or the one stored for this URL (a re-add).
    func startSSH(_ info: RepoURLInfo) throws {
        pendingSSH = nil
        pendingSSHKey = nil
        if let stored = try sshKeys.load(url: info.url) {
            // The key of an earlier try or of a removed repo of the same URL: go on with the host key.
            try client.setSSHKey(url: info.url, pem: stored)
            pendingSSH = PendingSSH(info: info, publicKey: "", stage: .deployKey)
            return
        }
        let pair = try SSHKeys.generate(name: SSHText.repoName(info.url))
        pendingSSHKey = pair.privatePEM
        pendingSSH = PendingSSH(info: info, publicKey: pair.publicKey, stage: .deployKey,
                                alternative: nil, problem: nil)
    }

    /// "I added it": keep the private key (Keychain, this device only), give it to Go, read the host key.
    func continueSSH() async {
        guard var p = pendingSSH, p.stage == .deployKey else { return }
        await perform {
            if let pem = self.pendingSSHKey {
                try self.sshKeys.save(url: p.info.url, pem: pem)
                self.pendingSSHKey = nil
            }
            guard let stored = try self.sshKeys.load(url: p.info.url) else { throw VaultError("The SSH key is gone: start again.") }
            try self.client.setSSHKey(url: p.info.url, pem: stored)
            do {
                let hk = try await self.client.sshHostKey(p.info.url)
                p.problem = nil
                p.alternative = nil
                if hk.accept.isEmpty {
                    // Nothing to confirm (a key of the signed list for github.com / gitlab.com, or already trusted):
                    // no fingerprint to compare and no accept call; AddRepo pins it.
                    self.pendingSSH = nil
                    do {
                        try await self.addWithBranchChoice(p.info.url)
                    } catch {
                        self.cleanupUnaddedSSHKey(p.info.url)
                        throw error
                    }
                    return
                }
                if hk.needsBiometric {
                    // A listed host presented a key that is not in the active list: fingerprint + warning, biometric accept.
                    p.stage = .hostKeyNotInList(hk)
                    self.pendingSSH = p
                    return
                }
                p.stage = .hostKey(hk)
                self.pendingSSH = p
            } catch {
                // Port 22 may be blocked: github.com / gitlab.com have a port-443 form.
                let alt = SSHKeys.alternativeURL(p.info.url)
                p.problem = error.localizedDescription
                p.alternative = alt.isEmpty ? nil : alt
                self.pendingSSH = p
            }
        }
    }

    /// One tap: the same key on the port-443 URL (the key is bound to one URL, so it is stored under the new one).
    func useSSHAlternative() async {
        guard var p = pendingSSH, let alt = p.alternative else { return }
        await perform {
            let info = try RepoURLInfo.check(alt)
            guard let pem = try self.sshKeys.load(url: p.info.url) ?? self.pendingSSHKey else {
                throw VaultError("The SSH key is gone: start again.")
            }
            try self.sshKeys.save(url: info.url, pem: pem)
            try? self.sshKeys.delete(url: p.info.url)
            try? self.client.setSSHKey(url: p.info.url, pem: nil)
            self.pendingSSHKey = nil
            p.info = info
            p.alternative = nil
            p.problem = nil
            p.stage = .deployKey
            self.pendingSSH = p
            await self.continueSSH()
        }
    }

    /// The user compared the fingerprint and trusts it: Go holds it for the add (the pin is stored by AddRepo).
    /// A changed key (`pinned == "changed"`) is never accepted here.
    func confirmSSHHostKey() async {
        guard let p = pendingSSH, case .hostKey(let hk) = p.stage, !hk.changed else { return }
        pendingSSH = nil
        await perform {
            do {
                try await self.client.acceptSSHHostKey(p.info.url, key: hk.key)
                try await self.addWithBranchChoice(p.info.url)
            } catch {
                self.cleanupUnaddedSSHKey(p.info.url)
                throw error
            }
            // Picker pending: the key stays for the add that follows; a cancel there removes it too.
        }
    }

    /// First connect to a listed host with a key that is NOT in the active signed list: Face ID / Touch ID, then
    /// AcceptChangedSSHHostKey (repo not added yet: Go accepts in memory), and only then the add, which pins it.
    func confirmNotInListHostKey() async {
        guard let p = pendingSSH, case .hostKeyNotInList(let hk) = p.stage else { return }
        await perform {
            try await self.biometry.confirm(reason: SSHText.trustNotListedReason)
            guard self.pendingSSH == p else { return }
            self.pendingSSH = nil
            do {
                try await self.client.acceptChangedSSHHostKey(p.info.url, key: hk.key)
                try await self.addWithBranchChoice(p.info.url)
            } catch {
                self.cleanupUnaddedSSHKey(p.info.url)
                throw error
            }
        }
    }

    func cancelSSH() {
        guard let p = pendingSSH else { pendingSSHKey = nil; return }
        pendingSSH = nil
        pendingSSHKey = nil
        cleanupUnaddedSSHKey(p.info.url)
    }

    /// Forgets the stored key of a URL that is not an added repo (a cancelled or failed add).
    func cleanupUnaddedSSHKey(_ url: String) {
        guard !repos.contains(where: { $0.url == url }) else { return }
        try? sshKeys.delete(url: url)
        try? client.setSSHKey(url: url, pem: nil)
    }

    /// Remove repo: its deploy key goes too (Keychain and Go).
    func dropSSHKey(ofRepo repo: String) {
        guard let url = repos.first(where: { $0.id == repo })?.url else { return }
        try? sshKeys.delete(url: url)
        try? client.setSSHKey(url: url, pem: nil)
    }

    /// Every new client and every start: the stored keys go to Go again (it keeps them in memory only).
    /// Returns a banner when a stored key is refused or cannot be read.
    func applySSHKeys(to client: VaultClient) -> UIMessage? {
        let stored: [(url: String, pem: Data)]
        do {
            stored = try sshKeys.all()
        } catch {
            return UIMessage(text: "The stored SSH keys could not be read: SSH repos will not sync.", kind: .error)
        }
        var problem: UIMessage?
        for k in stored {
            do {
                try client.setSSHKey(url: k.url, pem: k.pem)
            } catch {
                problem = UIMessage(text: "The stored SSH key for \(k.url) was not used: \(error.localizedDescription)", kind: .error)
            }
        }
        return problem
    }

    /// Branch picker cancelled after an SSH confirm: the key of the never-added repo goes.
    func cancelBranchChoiceCleaningSSH() {
        if let c = pendingBranch { pendingBranch = nil; cleanupUnaddedSSHKey(c.url) }
    }

    // MARK: - Notices and the changed host key (K2)

    /// Tests: swap the biometric confirmation.
    func biometryForTest(_ b: BiometryCheck) { biometry = b }

    /// Rotations re-pinned because the new key is in the signed list (Go queues them; they are cleared on read).
    func sshNotices() -> [String] { (try? client.takeSSHNotices()) ?? [] }

    /// After a sync: the notices go under the sync message.
    func appendSSHNotices() {
        let n = sshNotices()
        guard !n.isEmpty, let m = message else { return }
        message = UIMessage(text: m.text + "\n" + n.joined(separator: "\n"), kind: m.kind)
    }

    /// App foreground: any notice is shown as a banner of its own.
    func showSSHNotices() async {
        let n = sshNotices()
        guard !n.isEmpty else { return }
        message = UIMessage(text: n.joined(separator: "\n"), kind: .info)
    }

    /// A sync or push stopped on a changed host key: reads the old and new key from the host (no login) and opens the screen.
    func openHostKeyChange(_ repo: String) async {
        guard let url = repos.first(where: { $0.id == repo })?.url else { return }
        do {
            let hk = try await client.sshHostKey(url)
            if hk.needsBiometric || hk.changed {
                pendingHostKey = HostKeyChange(repo: repo, url: url, info: hk)
            }
        } catch {
            // The host cannot be reached now: the banner stays; "Review host key" tries again.
        }
    }

    func reviewHostKey(_ repo: String) async { await openHostKeyChange(repo) }

    /// Cancel: the old pin stays and the sync stays stopped.
    func cancelHostKeyChange() { pendingHostKey = nil }

    /// "Trust the new key": Face ID / Touch ID first (the same class as Reveal), then, and only then, Go re-pins it
    /// (AcceptChangedSSHHostKey; never AddRepo or Sync).
    func trustChangedHostKey() async {
        guard let c = pendingHostKey, c.info.needsBiometric || c.info.changed else { return }
        await perform(c.repo) {
            do {
                try await self.biometry.confirm(reason: SSHText.trustReason)
            } catch {
                // Cancelled or failed: nothing changes; the old pin stays.
                throw error
            }
            guard self.pendingHostKey == c else { return }
            try await self.client.acceptChangedSSHHostKey(c.url, key: c.info.key)
            self.pendingHostKey = nil
            self.message = UIMessage(text: "Pinned the new host key of \(c.info.host) (\(c.info.type) \(c.info.fingerprint)). "
                + "Sync again.", kind: .info)
        }
    }

    // MARK: - Release data (K2) and downloadable icon packs (IC3)

    /// Settings > Update release data: user tap only.
    func fetchReleaseData(channel: String) async {
        guard !fetchingReleaseData else { return }
        fetchingReleaseData = true
        defer { fetchingReleaseData = false }
        releaseDataStatus = "Fetching…"
        await perform {
            do {
                let r = try await self.client.fetchReleaseData(channel: channel)
                self.releaseDataStatus = r.text
            } catch {
                self.releaseDataStatus = "Release data not updated: \(error.localizedDescription)"
                throw error
            }
        }
    }

    func loadDownloadablePacks() async {
        await perform { self.downloadablePacks = try await self.client.listDownloadableIconPacks() }
    }

    /// Download button of one pack: user tap only; Go checks the size, SHA-256 and version of the signed list.
    func downloadIconPack(_ pack: DownloadablePack) async {
        guard !downloadingPacks.contains(pack.uuid) else { return }
        downloadingPacks.insert(pack.uuid)
        defer { downloadingPacks.remove(pack.uuid) }
        await perform {
            let p = try await self.client.downloadIconPack(uuid: pack.uuid)
            self.downloadablePacks = try await self.client.listDownloadableIconPacks()
            self.deviceIconPacks = try await self.client.listDeviceIconPacks()
            self.iconRevision += 1
            self.message = UIMessage(text: "\(p.line) downloaded to this \(self.device.noun).", kind: .info)
        }
    }
}
