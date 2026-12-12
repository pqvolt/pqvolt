import Foundation
import NvoltCore

/// A typed repo URL checked by Go (`MobileRepoURLInfo`, the same rules as
/// AddRepo): the canonical URL, the git host whose token AddRepo uses,
/// whether it is GitHub (the app's GitHub token) and the host's default
/// token user name.
struct RepoURLInfo: Decodable, Equatable, Sendable {
    let url: String
    let host: String
    let github: Bool
    let username: String
    /// An SSH URL (git@host:owner/repo.git, ssh://...): a deploy key, no token (rc2 K).
    let ssh: Bool
    let port: Int

    init(url: String, host: String, github: Bool, username: String, ssh: Bool = false, port: Int = 0) {
        self.url = url
        self.host = host
        self.github = github
        self.username = username
        self.ssh = ssh
        self.port = port
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        url = try c.decode(String.self, forKey: .url)
        host = try c.decodeIfPresent(String.self, forKey: .host) ?? ""
        github = try c.decodeIfPresent(Bool.self, forKey: .github) ?? false
        username = try c.decodeIfPresent(String.self, forKey: .username) ?? ""
        ssh = try c.decodeIfPresent(Bool.self, forKey: .ssh) ?? false
        port = try c.decodeIfPresent(Int.self, forKey: .port) ?? 0
    }

    enum CodingKeys: String, CodingKey { case url, host, github, username, ssh, port }

    /// Throws Go's refusal text (it never echoes a token typed into the URL).
    static func check(_ raw: String) throws -> RepoURLInfo {
        var err: NSError?
        let json = MobileRepoURLInfo(raw, &err)
        if let err { throw VaultError(err.localizedDescription) }
        return try JSONDecoder().decode(RepoURLInfo.self, from: Data(json.utf8))
    }
}
