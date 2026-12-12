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
}
