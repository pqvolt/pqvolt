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

    init(url: String, host: String, port: Int = 22, type: String, fingerprint: String, key: String, pinned: String = "") {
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
    }

    enum CodingKeys: String, CodingKey { case url, host, port, type, fingerprint, key, pinned }

    var changed: Bool { pinned == "changed" }
}

/// A new deploy key: the public line to add at the host, the private key to keep.
struct SSHKeyPair: Sendable {
    let publicKey: String
    let privatePEM: Data
}

/// Where the SSH add flow is (nothing is added to the repo list before the last step).
struct PendingSSH: Equatable {
    enum Stage: Equatable {
        /// Show the public key; the user adds it at the host (with write access).
        case deployKey
        /// Show the host key; the user compares the fingerprint and confirms.
        case hostKey(SSHHostKeyInfo)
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
    static func changedRefusal(_ host: String) -> String {
        "The host key of \(host) is not the one pinned for this repo: refused. If the server was really re-installed, "
            + "remove the repo and add it again (the new key is checked like a first contact)."
    }
    static func altOffer(_ url: String) -> String { "Port 22 did not connect. Use \(url) (SSH over port 443) instead?" }

    /// The repo name of an SSH URL, for the key comment: the last path part without ".git".
    static func repoName(_ url: String) -> String {
        var last = url.split(whereSeparator: { $0 == "/" || $0 == ":" }).last.map(String.init) ?? ""
        if last.hasSuffix(".git") { last.removeLast(4) }
        return last
    }
}
