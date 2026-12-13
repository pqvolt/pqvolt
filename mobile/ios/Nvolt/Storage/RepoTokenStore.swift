import Foundation
import Security

/// The https token of one repo (rc2 per-repo tokens): `url` is the repo URL as ListRepos returns it; Go sends
/// the token only for that repo (before the host token). The token never appears in descriptions.
struct RepoToken: Equatable, Sendable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    let url: String
    /// "" = the host's default user name (Go).
    let username: String
    let token: String

    var description: String { "RepoToken(url: \(url), username: \(username), token: <hidden>)" }
    var debugDescription: String { description }
    var customMirror: Mirror { Mirror(self, children: ["url": url, "username": username]) }
}

/// Tokens for single repos, one per repo URL.
protocol RepoTokenStore: Sendable {
    /// Every stored token, sorted by URL.
    func all() throws -> [RepoToken]
    /// Adds or replaces the token of `token.url`.
    func save(_ token: RepoToken) throws
    func delete(url: String) throws
}

/// Keychain generic passwords like the host tokens (data-protection keychain, `WhenUnlockedThisDeviceOnly`:
/// this device only, never in a backup or iCloud Keychain; no user presence, sync must work without Face ID),
/// service `com.vanlid.nvolt.repotoken`, account = repo URL, data = JSON {username, token}.
struct KeychainRepoTokenStore: RepoTokenStore {
    static let service = "com.vanlid.nvolt.repotoken"

    private struct Stored: Codable {
        let username: String
        let token: String
    }

    private func base(_ url: String? = nil) -> [String: Any] {
        var q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: Self.service,
            kSecUseDataProtectionKeychain as String: true,
        ]
        if let url { q[kSecAttrAccount as String] = url }
        return q
    }

    func all() throws -> [RepoToken] {
        var q = base()
        q[kSecReturnAttributes as String] = true
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitAll
        var out: CFTypeRef?
        let st = SecItemCopyMatching(q as CFDictionary, &out)
        if st == errSecItemNotFound { return [] }
        guard st == errSecSuccess, let items = out as? [[String: Any]] else { throw VaultError(HWError.message(st)) }
        return items.compactMap { item -> RepoToken? in
            guard let url = item[kSecAttrAccount as String] as? String,
                  let data = item[kSecValueData as String] as? Data,
                  let s = try? JSONDecoder().decode(Stored.self, from: data) else { return nil }
            return RepoToken(url: url, username: s.username, token: s.token)
        }.sorted { $0.url < $1.url }
    }

    func save(_ token: RepoToken) throws {
        let data = try JSONEncoder().encode(Stored(username: token.username, token: token.token))
        let attrs: [String: Any] = [
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
        ]
        var st = SecItemUpdate(base(token.url) as CFDictionary, attrs as CFDictionary)
        if st == errSecItemNotFound {
            var q = base(token.url)
            q.merge(attrs) { _, new in new }
            st = SecItemAdd(q as CFDictionary, nil)
        }
        guard st == errSecSuccess else { throw VaultError(HWError.message(st)) }
    }

    func delete(url: String) throws {
        let st = SecItemDelete(base(url) as CFDictionary)
        guard st == errSecSuccess || st == errSecItemNotFound else { throw VaultError(HWError.message(st)) }
    }
}

/// Tests and the fake UI mode: nothing touches the Keychain.
final class MemoryRepoTokenStore: RepoTokenStore, @unchecked Sendable {
    // @unchecked Sendable: `tokens` is guarded by `mu`.
    private let mu = NSLock()
    private var tokens: [String: RepoToken]

    init(_ initial: [RepoToken] = []) {
        tokens = Dictionary(initial.map { ($0.url, $0) }, uniquingKeysWith: { _, b in b })
    }

    func all() throws -> [RepoToken] { mu.withLock { tokens.values.sorted { $0.url < $1.url } } }
    func save(_ token: RepoToken) throws { mu.withLock { tokens[token.url] = token } }
    func delete(url: String) throws { _ = mu.withLock { tokens.removeValue(forKey: url) } }
}
