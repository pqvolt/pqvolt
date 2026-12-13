package dev.vanlid.pqvolt.vault

import java.io.File

/** The sealed seed blob Join returned, one per repo (needed by every Unlock). */
interface BlobStore {
    fun load(repoId: String): ByteArray?
    fun save(repoId: String, blob: ByteArray)
    /** Forgets [repoId]'s blob (Remove repo); a missing one is fine. */
    fun remove(repoId: String)
}

/**
 * The machine ID this phone joined each repo as (chosen on the Join screen).
 * Written before Join pushes anything, so an interrupted join is recognised.
 */
interface MachineIdStore {
    fun load(repoId: String): String?
    fun save(repoId: String, machineId: String)
    /** Forgets [repoId]'s machine ID (Remove repo); a missing one is fine. */
    fun remove(repoId: String)
}

/** The GitHub token, encrypted at rest. */
interface TokenStore {
    fun load(): String?
    fun save(token: String)
    fun clear()
}

/**
 * A token for one git host other than github.com (25.3). [host] is Go's
 * NormalizeHost form; Go sends the token only to https://[host]. [token]
 * never appears in [toString].
 */
class HostToken(val host: String, val username: String, val token: String) {
    override fun toString(): String = "HostToken(host=$host, username=$username, token=<hidden>)"
}

/** Tokens for other git hosts, one per host, encrypted at rest. */
interface HostTokenStore {
    /** Every stored token, sorted by host. */
    fun list(): List<HostToken>
    /** Adds or replaces the token of [t].host. */
    fun save(t: HostToken)
    fun delete(host: String)
}

/**
 * rc2: a token for ONE https repo, keyed by the repo URL as ListRepos returns it (Go's SetRepoToken key). Go uses it
 * before the host token for that repo only. [username] "" = the host's default. [token] never appears in [toString].
 */
class RepoToken(val url: String, val username: String, val token: String) {
    override fun toString(): String = "RepoToken(url=$url, username=$username, token=<hidden>)"
}

/** Per-repo tokens, one per repo URL, encrypted at rest. */
interface RepoTokenStore {
    /** Every readable token. */
    fun list(): List<RepoToken>
    /** Adds or replaces the token of [t].url. */
    fun save(t: RepoToken)
    /** Forgets [url]'s token (Remove token, Remove repo); a missing one is fine. */
    fun remove(url: String)
}

/** Memory only (tests and the default of callers without per-repo tokens). */
class MemRepoTokenStore(vararg initial: RepoToken) : RepoTokenStore {
    val tokens = linkedMapOf<String, RepoToken>().apply { initial.forEach { put(it.url, it) } }
    override fun list() = tokens.values.toList()
    override fun save(t: RepoToken) { tokens[t.url] = t }
    override fun remove(url: String) { tokens.remove(url) }
}

/** One file per repo in app-private storage, written atomically. */
class FileBlobStore(private val dir: File) : BlobStore {
    private fun file(repoId: String): File = repoFile(dir, repoId, ".sealed")

    override fun load(repoId: String): ByteArray? = file(repoId).takeIf { it.isFile }?.readBytes()

    override fun save(repoId: String, blob: ByteArray) = writeAtomic(file(repoId), blob)

    override fun remove(repoId: String) = deleteIfThere(file(repoId))
}

/** One small UTF-8 file per repo in app-private storage (no backup: see data_extraction_rules). */
class FileMachineIdStore(private val dir: File) : MachineIdStore {
    override fun load(repoId: String): String? =
        repoFile(dir, repoId, ".id").takeIf { it.isFile }?.readText(Charsets.UTF_8)?.takeIf { it.isNotEmpty() }

    override fun save(repoId: String, machineId: String) =
        writeAtomic(repoFile(dir, repoId, ".id"), machineId.toByteArray(Charsets.UTF_8))

    override fun remove(repoId: String) = deleteIfThere(repoFile(dir, repoId, ".id"))
}

private fun deleteIfThere(f: File) {
    if (!f.delete() && f.exists()) throw java.io.IOException("could not delete ${f.name}")
}

private fun repoFile(dir: File, repoId: String, ext: String): File {
    require(repoId.isNotEmpty() && repoId.none { it == '/' || it == '\\' } && repoId != "." && repoId != "..") { "bad repo id" }
    return File(dir, repoId + ext)
}

/** Writes via a temp file + fsync + rename, so a crash never leaves a half file. */
internal fun writeAtomic(target: File, data: ByteArray) {
    target.parentFile?.mkdirs()
    val tmp = File(target.parentFile, target.name + ".tmp")
    java.io.FileOutputStream(tmp).use { out ->
        out.write(data)
        out.fd.sync()
    }
    if (!tmp.renameTo(target)) {
        tmp.delete()
        throw java.io.IOException("could not save ${target.name}")
    }
}

/**
 * rc2 K: the deploy key (OpenSSH private key PEM) of each SSH repo, keyed by the repo's canonical URL (the same key
 * Go's SetSSHKey uses). Encrypted at rest, never in plaintext prefs, logs or backups. [pem] is the caller's to zero.
 */
interface SshKeyStore {
    /** Every stored (url, pem). */
    fun list(): List<SshKey>
    fun save(url: String, pem: ByteArray)
    /** Forgets [url]'s key (Remove repo, a cancelled or failed add); a missing one is fine. */
    fun remove(url: String)
}

/** One stored deploy key; [pem] never appears in [toString]. */
class SshKey(val url: String, val pem: ByteArray) {
    override fun toString(): String = "SshKey(url=$url, pem=<hidden>)"
}

/** Memory only (tests and the default of screens without SSH). */
class MemSshKeyStore : SshKeyStore {
    val keys = linkedMapOf<String, ByteArray>()
    override fun list() = keys.map { SshKey(it.key, it.value.copyOf()) }
    override fun save(url: String, pem: ByteArray) { keys[url] = pem.copyOf() }
    override fun remove(url: String) { keys.remove(url)?.fill(0) }
}
