package dev.vanlid.pqvolt.hw

import dev.vanlid.pqvolt.vault.SshKey
import dev.vanlid.pqvolt.vault.SshKeyStore
import dev.vanlid.pqvolt.vault.writeAtomic
import java.io.File
import java.security.MessageDigest
import java.util.Base64
import org.json.JSONObject

/**
 * rc2 K: SSH deploy keys, one file per repo URL in [dir], encrypted like the GitHub token (AES-256-GCM under the
 * app's StrongBox key). The file name is the SHA-256 of the URL (no host or repo name on disk); the encrypted JSON holds
 * the URL and the key, and a file whose URL does not match its name is ignored. The directory is app-private and
 * excluded from every backup (data_extraction_rules, allowBackup=false).
 */
class StrongBoxSshKeyStore(private val dir: File) : SshKeyStore {

    /** Every readable key; a file that does not decrypt or parse is skipped (that repo then needs a new key). */
    override fun list(): List<SshKey> =
        (dir.listFiles { f -> f.isFile && f.name.endsWith(EXT) } ?: emptyArray()).mapNotNull { f ->
            try {
                val o = JSONObject(StrongBoxTokenStore.decrypt(f.readBytes()))
                val url = o.getString("url")
                SshKey(url, Base64.getDecoder().decode(o.getString("pem"))).takeIf { fileName(url) == f.name }
            } catch (e: HardwareUnavailable) {
                throw e
            } catch (e: Exception) {
                null
            }
        }

    override fun save(url: String, pem: ByteArray) {
        val json = JSONObject().put("url", url).put("pem", Base64.getEncoder().encodeToString(pem)).toString()
        writeAtomic(File(dir, fileName(url)), StrongBoxTokenStore.encrypt(json))
    }

    override fun remove(url: String) {
        val f = File(dir, fileName(url))
        if (!f.delete() && f.exists()) throw java.io.IOException("could not delete the SSH key")
    }

    companion object {
        private const val EXT = ".enc"
        fun fileName(url: String): String =
            MessageDigest.getInstance("SHA-256").digest(url.toByteArray(Charsets.UTF_8)).joinToString("") { "%02x".format(it) } + EXT
    }
}
