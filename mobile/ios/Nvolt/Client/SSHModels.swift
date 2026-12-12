import Foundation
import NvoltCore

/// SSHHostKey: the server's host key, read before any login (nothing is sent but the key exchange).
struct SSHHostKeyInfo: Decodable, Equatable, Sendable {
    let url: String
    let host: String
    let port: Int
    let type: String
    /// "SHA256:..." as ssh-keygen -l shows it.
    let fingerprint: String
    /// "<type> <base64>": handed back to AcceptSSHHostKey.
    let key: String
    /// "" (repo not added yet), "same" or "changed".
    let pinned: String
    /// The host has a signed list of host keys (github.com, ssh.github.com:443, gitlab.com), and the presented key is in it.
    let listed: Bool
    let inList: Bool
    /// When `pinned` is "changed": the key type and fingerprint this repo pinned.
    let pinnedType: String
    let pinnedFingerprint: String
    /// What the app does: "" nothing to confirm, "confirm" a new repo on an unlisted host (fingerprint, then
    /// AcceptSSHHostKey), "biometric" Face ID / Touch ID, then AcceptChangedSSHHostKey.
    let accept: String

    init(url: String, host: String, port: Int = 22, type: String, fingerprint: String, key: String, pinned: String = "",
         listed: Bool = false, inList: Bool = false, pinnedType: String = "", pinnedFingerprint: String = "", accept: String = "") {
        self.accept = accept
        self.listed = listed
        self.inList = inList
        self.pinnedType = pinnedType
        self.pinnedFingerprint = pinnedFingerprint
        self.url = url
        self.host = host
        self.port = port
        self.type = type
        self.fingerprint = fingerprint
        self.key = key
        self.pinned = pinned
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        url = try c.decodeIfPresent(String.self, forKey: .url) ?? ""
        host = try c.decodeIfPresent(String.self, forKey: .host) ?? ""
        port = try c.decodeIfPresent(Int.self, forKey: .port) ?? 22
        type = try c.decodeIfPresent(String.self, forKey: .type) ?? ""
        fingerprint = try c.decodeIfPresent(String.self, forKey: .fingerprint) ?? ""
        key = try c.decodeIfPresent(String.self, forKey: .key) ?? ""
        pinned = try c.decodeIfPresent(String.self, forKey: .pinned) ?? ""
        listed = try c.decodeIfPresent(Bool.self, forKey: .listed) ?? false
        inList = try c.decodeIfPresent(Bool.self, forKey: .inList) ?? false
        pinnedType = try c.decodeIfPresent(String.self, forKey: .pinnedType) ?? ""
        pinnedFingerprint = try c.decodeIfPresent(String.self, forKey: .pinnedFingerprint) ?? ""
        accept = try c.decodeIfPresent(String.self, forKey: .accept) ?? ""
    }

    enum CodingKeys: String, CodingKey {
        case url, host, port, type, fingerprint, key, pinned, listed, accept
        case inList = "in_list"
        case pinnedType = "pinned_type"
        case pinnedFingerprint = "pinned_fingerprint"
    }

    var changed: Bool { pinned == "changed" }
    var needsConfirm: Bool { accept == "confirm" }
    /// A changed key, a key the signed list does not have (new repo or an old pin): Face ID, then AcceptChangedSSHHostKey.
    var needsBiometric: Bool { accept == "biometric" }
}

/// A new deploy key: the public line to add at the host, the private key to keep.
struct SSHKeyPair: Sendable {
    let publicKey: String
    let privatePEM: Data
}

/// The 'Host key changed' screen: a sync or push stopped because the repo's host presented another key.
struct HostKeyChange: Equatable {
    let repo: String
    let url: String
    let info: SSHHostKeyInfo
}

/// FetchReleaseData's answer.
struct ReleaseDataResult: Decodable, Equatable, Sendable {
    let updated: Bool
    let release: String
    let build: Int
    let kept: Int
    let hosts: Int
    let iconPacks: Int
    let message: String

    enum CodingKeys: String, CodingKey {
        case updated, release, build, kept, hosts, message
        case iconPacks = "icon_packs"
    }

    init(updated: Bool, release: String = "", build: Int = 0, kept: Int = 0, hosts: Int = 0, iconPacks: Int = 0, message: String = "") {
        self.updated = updated
        self.release = release
        self.build = build
        self.kept = kept
        self.hosts = hosts
        self.iconPacks = iconPacks
        self.message = message
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        updated = try c.decodeIfPresent(Bool.self, forKey: .updated) ?? false
        release = try c.decodeIfPresent(String.self, forKey: .release) ?? ""
        build = try c.decodeIfPresent(Int.self, forKey: .build) ?? 0
        kept = try c.decodeIfPresent(Int.self, forKey: .kept) ?? 0
        hosts = try c.decodeIfPresent(Int.self, forKey: .hosts) ?? 0
        iconPacks = try c.decodeIfPresent(Int.self, forKey: .iconPacks) ?? 0
        message = try c.decodeIfPresent(String.self, forKey: .message) ?? ""
    }

    /// What Settings shows after the tap: Go's message when it sent one, else what is kept now.
    var text: String {
        if !message.isEmpty { return message }
        let what = "release data \(release.isEmpty ? "(built in)" : release) (build \(kept)), \(hosts) SSH hosts, \(iconPacks) icon packs"
        return updated ? "Updated: now using \(what)." : "Already current: \(what)."
    }
}

/// ListDownloadableIconPacks entry (the signed list of curated packs).
struct DownloadablePack: Decodable, Equatable, Sendable, Identifiable {
    let uuid: String
    let name: String
    let version: Int
    let homepage: String
    let licence: String
    let size: Int
    /// The version on this device (0: not installed).
    let installed: Int
    var id: String { uuid }

    init(uuid: String, name: String, version: Int, homepage: String = "", licence: String = "", size: Int = 0, installed: Int = 0) {
        self.uuid = uuid
        self.name = name
        self.version = version
        self.homepage = homepage
        self.licence = licence
        self.size = size
        self.installed = installed
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        uuid = try c.decode(String.self, forKey: .uuid)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        version = try c.decodeIfPresent(Int.self, forKey: .version) ?? 0
        homepage = try c.decodeIfPresent(String.self, forKey: .homepage) ?? ""
        licence = try c.decodeIfPresent(String.self, forKey: .licence) ?? ""
        size = try c.decodeIfPresent(Int.self, forKey: .size) ?? 0
        installed = try c.decodeIfPresent(Int.self, forKey: .installed) ?? 0
    }

    enum CodingKeys: String, CodingKey { case uuid, name, version, homepage, licence, size, installed }

    var isInstalled: Bool { installed >= version && installed > 0 }
    var needsUpdate: Bool { installed > 0 && installed < version }
    /// Only an https page is offered as a link.
    var homepageURL: URL? {
        guard homepage.hasPrefix("https://") else { return nil }
        return URL(string: homepage)
    }
    var detail: String { "\(licence.isEmpty ? "licence not stated" : licence) · \(FileText.size(size))" }
}

/// Where the SSH add flow is (nothing is added to the repo list before the last step).
struct PendingSSH: Equatable {
    enum Stage: Equatable {
        /// Show the public key; the user adds it at the host (with write access).
        case deployKey
        /// Show the host key; the user compares the fingerprint and confirms.
        case hostKey(SSHHostKeyInfo)
        /// A listed host presented a key that is NOT in the app's signed list: shown with a warning and accepted only
        /// after a Face ID / Touch ID confirmation (the same path as a changed key).
        case hostKeyNotInList(SSHHostKeyInfo)
    }

    var info: RepoURLInfo
    var publicKey: String
    var stage: Stage
    /// Port 22 did not connect and the host has a port-443 form (SSHAlternativeURL).
    var alternative: String?
    /// Go's text for the last failure of this step.
    var problem: String?
}

enum SSHText {
    static let deployKeyHint = "Add this public key as a deploy key WITH WRITE ACCESS in the repo's settings on the host "
        + "(GitHub: Settings > Deploy keys > Add deploy key > Allow write access). The private key never leaves this device."
    static let hostKeyHint = "Compare this fingerprint with the one the host publishes (GitHub: docs.github.com > SSH key "
        + "fingerprints; GitLab and others: their docs, or ask the admin). Trust it only if they are equal: a changed key "
        + "later is refused, never silently accepted."
    /// The marker of Go's errHostKeyChanged: a sync or push stopped on a changed host key.
    static let changedMarker = "SSH host key changed"
    static let notInListMarker = "SSH host key not in the signed list"
    static func isChanged(_ text: String) -> Bool { text.contains(changedMarker) || text.contains(notInListMarker) }
    /// A listed host (github.com, gitlab.com) presented a key that is not in the signed list (first connect).
    static func notInList(_ host: String) -> String {
        "The key \(host) presented is NOT in the signed list of its host keys. Tap Update release data in Settings first: "
            + "your list may be older than the host's keys. Trust it only if its fingerprint equals the one the host publishes."
    }
    static let trustNotListedReason = "Trust an SSH host key that is not in the signed list"
    static func noLongerListed(_ host: String) -> String {
        "The signed list of host keys no longer has the key this repo pinned for \(host), and the sync was stopped. "
            + "Update the release data first; trust the key only after you checked its fingerprint with the host."
    }
    static func changedWarning(listed: Bool, host: String) -> String {
        "The host key of \(host) is not the one pinned for this repo, and the sync was stopped. "
            + (listed ? "The new key is NOT in the signed list of this host's keys. " : "")
            + "This can mean someone is intercepting the connection. Trust the new key only after you checked its "
            + "fingerprint with the host's own publication or its admin."
    }
    static let trustReason = "Trust a changed SSH host key"

    static func altOffer(_ url: String) -> String { "Port 22 did not connect. Use \(url) (SSH over port 443) instead?" }

    /// The repo name of an SSH URL, for the key comment: the last path part without ".git".
    static func repoName(_ url: String) -> String {
        var last = url.split(whereSeparator: { $0 == "/" || $0 == ":" }).last.map(String.init) ?? ""
        if last.hasSuffix(".git") { last.removeLast(4) }
        return last
    }
}
