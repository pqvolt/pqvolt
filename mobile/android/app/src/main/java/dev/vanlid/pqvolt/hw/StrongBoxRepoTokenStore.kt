package dev.vanlid.pqvolt.hw

import dev.vanlid.pqvolt.vault.RepoToken
import dev.vanlid.pqvolt.vault.RepoTokenStore
import dev.vanlid.pqvolt.vault.writeAtomic
import java.io.File
import java.security.MessageDigest
import org.json.JSONObject

/**
 * rc2: per-repo https tokens, one file per repo URL in [dir], encrypted like the GitHub and host tokens (AES-256-GCM
 * under the app's StrongBox key). The file name is the SHA-256 of the URL (no host or repo name on disk, like the SSH
 * keys); the encrypted JSON holds url, username and token, and a file whose URL does not match its name is ignored.
 * The directory is app-private and excluded from every backup (data_extraction_rules, allowBackup=false).
 */
class StrongBoxRepoTokenStore(private val dir: File) : RepoTokenStore {

    /** Every readable token; a file that does not decrypt or parse is skipped (that repo then needs its token again). */
    override fun list(): List<RepoToken> =
        (dir.listFiles { f -> f.isFile && f.name.endsWith(EXT) } ?: emptyArray()).mapNotNull { f ->
            try {
                val o = JSONObject(StrongBoxTokenStore.decrypt(f.readBytes()))
                RepoToken(o.getString("url"), o.optString("username"), o.getString("token")).takeIf { fileName(it.url) == f.name }
            } catch (e: HardwareUnavailable) {
                throw e
            } catch (e: Exception) {
                null
            }
        }

    override fun save(t: RepoToken) {
        val json = JSONObject().put("url", t.url).put("username", t.username).put("token", t.token).toString()
        writeAtomic(File(dir, fileName(t.url)), StrongBoxTokenStore.encrypt(json))
    }

    override fun remove(url: String) {
        val f = File(dir, fileName(url))
        if (!f.delete() && f.exists()) throw java.io.IOException("could not delete the repo token")
    }

    companion object {
        private const val EXT = ".enc"
        fun fileName(url: String): String =
            MessageDigest.getInstance("SHA-256").digest(url.toByteArray(Charsets.UTF_8)).joinToString("") { "%02x".format(it) } + EXT
    }
}
