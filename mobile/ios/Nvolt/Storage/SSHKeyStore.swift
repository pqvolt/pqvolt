import Foundation
import NvoltCore
import Security

/// Per-repo SSH deploy keys (rc2 K): the OpenSSH private key (Ed25519, no passphrase) of one repo URL.
/// Keychain, data-protection keychain, `WhenUnlockedThisDeviceOnly` (this device only, never in a backup,
/// iCloud Keychain or UserDefaults), the class of the GitHub token: sync must work without a prompt per
/// sync. Never logged; read back only to hand to Go (`SetSSHKey`, memory only).
protocol SSHKeyStore: Sendable {
    func load(url: String) throws -> Data?
    func save(url: String, pem: Data) throws
    func delete(url: String) throws
    /// Every stored (url, key).
    func all() throws -> [(url: String, pem: Data)]
}

struct KeychainSSHKeyStore: SSHKeyStore {
    static let service = "com.vanlid.nvolt.sshkey"

    private func base(_ url: String?) -> [String: Any] {
        var q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: Self.service,
            kSecUseDataProtectionKeychain as String: true,
        ]
        if let url { q[kSecAttrAccount as String] = url }
        return q
    }

    func load(url: String) throws -> Data? {
        var q = base(url)
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: CFTypeRef?
        let st = SecItemCopyMatching(q as CFDictionary, &out)
        if st == errSecItemNotFound { return nil }
        guard st == errSecSuccess, let data = out as? Data else { throw VaultError(HWError.message(st)) }
        return data
    }

    func save(url: String, pem: Data) throws {
        let attrs: [String: Any] = [
            kSecValueData as String: pem,
            kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
        ]
        var st = SecItemUpdate(base(url) as CFDictionary, attrs as CFDictionary)
        if st == errSecItemNotFound {
            var q = base(url)
            q.merge(attrs) { _, new in new }
            st = SecItemAdd(q as CFDictionary, nil)
        }
        guard st == errSecSuccess else { throw VaultError(HWError.message(st)) }
    }

    func delete(url: String) throws {
        let st = SecItemDelete(base(url) as CFDictionary)
        guard st == errSecSuccess || st == errSecItemNotFound else { throw VaultError(HWError.message(st)) }
    }

    func all() throws -> [(url: String, pem: Data)] {
        var q = base(nil)
        q[kSecReturnAttributes as String] = true
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitAll
        var out: CFTypeRef?
        let st = SecItemCopyMatching(q as CFDictionary, &out)
        if st == errSecItemNotFound { return [] }
        guard st == errSecSuccess, let rows = out as? [[String: Any]] else { throw VaultError(HWError.message(st)) }
        return rows.compactMap { r in
            guard let url = r[kSecAttrAccount as String] as? String, let pem = r[kSecValueData as String] as? Data else { return nil }
            return (url, pem)
        }
    }
}

/// Unit and UI tests: nothing touches the Keychain.
final class MemorySSHKeyStore: SSHKeyStore, @unchecked Sendable {
    private let mu = NSLock()
    private var keys: [String: Data] = [:]
    func load(url: String) throws -> Data? { mu.withLock { keys[url] } }
    func save(url: String, pem: Data) throws { mu.withLock { keys[url] = pem } }
    func delete(url: String) throws { mu.withLock { keys[url] = nil } }
    func all() throws -> [(url: String, pem: Data)] { mu.withLock { keys.map { ($0.key, $0.value) } } }
}
