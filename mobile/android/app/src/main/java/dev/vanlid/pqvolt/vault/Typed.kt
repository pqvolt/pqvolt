package dev.vanlid.pqvolt.vault

import org.json.JSONArray
import org.json.JSONObject

// rc2 typed secrets (pkg/mobile typed.go, otp.go, iconpack.go, branch.go): the parsers of the JSON the Go core
// returns. None of them ever holds a seed or a file's content; only labels, counts and names.

private fun JSONObject.strings(k: String): List<String> =
    optJSONArray(k)?.let { a -> List(a.length()) { a.getString(it) } }.orEmpty()

private inline fun <T> JSONArray.map(f: (JSONObject) -> T): List<T> = List(length()) { f(getJSONObject(it)) }

/** What a secret is (Go ListSecretTypes "type"). */
object SecretKind {
    const val PLAIN = "plain"
    const val OTP = "otp"
    const val ICON_PACK = "iconpack"
    const val FILE = "file"
    const val UNKNOWN = "unknown"
}

/**
 * One ListSecretTypes entry. [type] "" with an [error]: the secret does not decrypt or verify. [label]: an OTP
 * entry's display name or an icon pack's name; [name]/[size]: a file's stored name and byte size (a pack's size).
 * Never a value, a seed or a content.
 */
data class SecretEntry(val key: String, val type: String, val label: String, val name: String, val size: Int, val error: String) {
    val isPlain: Boolean get() = type == SecretKind.PLAIN
    val isOtp: Boolean get() = type == SecretKind.OTP
    val isFile: Boolean get() = type == SecretKind.FILE
    val isIconPack: Boolean get() = type == SecretKind.ICON_PACK
    /** A pqvolt value this build does not know: never handed out. */
    val isUnknown: Boolean get() = type == SecretKind.UNKNOWN

    companion object {
        fun parseList(json: String): List<SecretEntry> = JSONArray(json).map {
            SecretEntry(it.getString("key"), it.optString("type"), it.optString("label"), it.optString("name"), it.optInt("size"), it.optString("error"))
        }
    }
}

/** Go OTPEntry without the seed: what the row shows. [code] is the current code, [secondsLeft] its remaining seconds at fetch time. */
data class OtpEntry(
    val issuer: String,
    val account: String,
    val name: String,
    val algorithm: String,
    val digits: Int,
    val period: Int,
    val steam: Boolean,
    val icon: String,
    val hasImage: Boolean,
    val code: String,
    val secondsLeft: Int,
) {
    /** "Issuer: account" as the row shows it (the entry name when both are empty). */
    val title: String
        get() = when {
            issuer.isNotEmpty() && account.isNotEmpty() -> "$issuer: $account"
            issuer.isNotEmpty() -> issuer
            account.isNotEmpty() -> account
            else -> name
        }

    /** A code in groups for reading ("123 456"); Steam codes (letters) stay as they are. */
    val spaced: String
        get() = if (steam || code.length < 6) code else code.substring(0, code.length / 2) + " " + code.substring(code.length / 2)
}

/** Go OTPIcon: [source] image / icon / issuer / letter; [png] may be empty (draw [letter]). */
class OtpIcon(val source: String, val png: ByteArray, val letter: String) {
    override fun toString() = "OtpIcon($source, ${png.size} bytes, $letter)"
}

/** Go PreviewOTPURI / AddOTP answer: what the confirmation shows. No seed. */
data class OtpUriPreview(
    val key: String,
    val name: String,
    val issuer: String,
    val account: String,
    val algorithm: String,
    val digits: Int,
    val period: Int,
    val steam: Boolean,
    val icon: String,
    val hasImage: Boolean,
    /** Parts of the URI that are not stored (e.g. an image URL: never fetched). */
    val ignored: List<String>,
) {
    companion object {
        fun parse(json: String): OtpUriPreview = JSONObject(json).let {
            OtpUriPreview(
                it.optString("key"), it.optString("name"), it.optString("issuer"), it.optString("account"), it.optString("algorithm"),
                it.optInt("digits"), it.optInt("period"), it.optBoolean("steam"), it.optString("icon"), it.optBoolean("has_image"),
                it.strings("ignored"),
            )
        }
    }
}

/** One line of an import preview / result: [key] is the secret name it would get, [error] why it is refused ("" = fine). */
data class OtpImportLine(val key: String, val name: String, val error: String)

/** Go PreviewOTPImport. */
data class OtpImportPreview(val entries: List<OtpImportLine>, val warnings: List<String>) {
    val ok: List<OtpImportLine> get() = entries.filter { it.error.isEmpty() }

    companion object {
        fun parse(json: String): OtpImportPreview = JSONObject(json).let { o ->
            OtpImportPreview(
                (o.optJSONArray("entries") ?: JSONArray()).map { OtpImportLine(it.optString("key"), it.optString("name"), it.optString("error")) },
                o.strings("warnings"),
            )
        }
    }
}

/** Go ImportOTP. [existing] keys were kept as they are (never replaced). */
data class OtpImportResult(val added: List<OtpImportLine>, val existing: List<String>, val refused: List<OtpImportLine>, val warnings: List<String>) {
    /** One line for the banner. */
    val summary: String
        get() = "Imported ${added.size} OTP entr${if (added.size == 1) "y" else "ies"} locally, not pushed yet" +
            (if (existing.isNotEmpty()) "; kept ${existing.size} that already exist (${existing.joinToString(", ")})" else "") +
            (if (refused.isNotEmpty()) "; refused ${refused.size}" else "")

    companion object {
        fun parse(json: String): OtpImportResult = JSONObject(json).let { o ->
            fun lines(k: String) = (o.optJSONArray(k) ?: JSONArray()).map { OtpImportLine(it.optString("key"), it.optString("name"), it.optString("error")) }
            OtpImportResult(lines("added"), o.strings("existing"), lines("refused"), o.strings("warnings"))
        }
    }
}

/** An entry the export format cannot carry (Steam, period other than 30, 7 digits, too large): never converted. */
data class OtpLeftOut(val label: String, val reason: String)

/**
 * Go PreviewOTPExport / ExportOTP. [uris] (only after ExportOTP) hold the seeds: the "1 of N" otpauth-migration URIs,
 * one QR code each; they live in memory for the export screen only.
 */
class OtpExport(
    val count: Int,
    val environments: List<String>,
    val qrCodes: Int,
    val leftOut: List<OtpLeftOut>,
    val skippedEnvironments: List<String>,
    val notOtp: List<String>,
    val uris: List<String>,
) {
    /** The confirmation text (the same meaning on iOS). */
    val question: String
        get() = "Export $count OTP seed${if (count == 1) "" else "s"} from ${environments.size} environment${if (environments.size == 1) "" else "s"} " +
            "as $qrCodes QR code${if (qrCodes == 1) "" else "s"}? Copies in other apps cannot be revoked."

    companion object {
        fun parse(json: String): OtpExport = JSONObject(json).let { o ->
            OtpExport(
                o.optInt("count"), o.strings("environments"), o.optInt("qr_codes"),
                (o.optJSONArray("left_out") ?: JSONArray()).map { OtpLeftOut(it.optString("label"), it.optString("reason")) },
                o.strings("skipped_environments"), o.strings("not_otp"), o.strings("uris"),
            )
        }
    }
}

/** Go ListIconPacks entry: [source] vault (a secret, [key]) or device ([uuid] only). */
data class IconPackInfo(
    val source: String,
    val key: String,
    val uuid: String,
    val name: String,
    val version: Long,
    val icons: Int,
    val size: Int,
    val error: String,
) {
    val isVault: Boolean get() = source == "vault"

    /** "Icon pack: name, N icons". */
    val line: String get() = packLine(name.ifEmpty { key }, icons)

    companion object {
        fun parseList(json: String): List<IconPackInfo> = JSONArray(json).map { parse(it) }
        fun parse(json: String): IconPackInfo = parse(JSONObject(json))
        private fun parse(o: JSONObject) = IconPackInfo(
            o.optString("source"), o.optString("key"), o.optString("uuid"), o.optString("name"),
            o.optLong("version"), o.optInt("icons"), o.optInt("size"), o.optString("error"),
        )
    }
}

fun packLine(name: String, icons: Int) = "Icon pack: $name, $icons icon${if (icons == 1) "" else "s"}"

/** Go IconPackIcons entry; the icon= reference of a pick is "<pack uuid>/<filename>". */
data class PackIcon(val filename: String, val name: String, val issuers: List<String>) {
    fun ref(uuid: String) = "$uuid/$filename"

    companion object {
        fun parseList(json: String): List<PackIcon> = JSONArray(json).map {
            PackIcon(it.getString("filename"), it.optString("name"), it.strings("issuers"))
        }
    }
}

/** Go FileSecretInfo: the stored name and size of a file secret. */
data class FileInfo(val name: String, val size: Int) {
    /** "File: name, size". */
    val line: String get() = "File: ${name.ifEmpty { "(no name)" }}, ${humanSize(size)}"

    companion object {
        fun parse(json: String): FileInfo = JSONObject(json).let { FileInfo(it.optString("name"), it.optInt("size")) }
    }
}

/** 1536 -> "1.5 KB". */
fun humanSize(bytes: Int): String = when {
    bytes < 1024 -> "$bytes B"
    bytes < 1024 * 1024 -> "%.1f KB".format(java.util.Locale.ROOT, bytes / 1024.0)
    else -> "%.1f MB".format(java.util.Locale.ROOT, bytes / (1024.0 * 1024.0))
}

/** Go ExportDotEnvWithNote: the text goes to the clipboard only; [note] ("skipped ...") is shown. */
class DotEnvExport(val text: String, val note: String, val skipped: Int)

/** Go ListRemoteBranches / ListBranches. [current] and [kind] only from ListBranches. */
data class BranchList(val default: String, val branches: List<String>, val empty: Boolean, val current: String, val kind: String) {
    companion object {
        fun parse(json: String): BranchList = JSONObject(json).let {
            BranchList(it.optString("default"), it.strings("branches"), it.optBoolean("empty"), it.optString("current"), it.optString("kind"))
        }
    }
}

/** Go GenerateSSHKey: the public line (shown, not secret) and the private key PEM (stored encrypted, then zeroed). */
class SshKeyPair(val publicKey: String, val privatePem: ByteArray) {
    override fun toString() = "SshKeyPair(publicKey=$publicKey, privatePem=<hidden>)"
}

/** Go SSHHostKey: what the server presented. [pinned] "" (not added), "same" or "changed". */
data class SshHostKey(
    val url: String,
    val host: String,
    val port: Int,
    val type: String,
    val fingerprint: String,
    val key: String,
    val pinned: String,
    /** The host has a signed list of host keys (github.com, ssh.github.com:443, gitlab.com); [inList]: this key is in it. */
    val listed: Boolean = false,
    val inList: Boolean = false,
    /** When [pinned] is "changed": the key this repo pinned. */
    val pinnedType: String = "",
    val pinnedFingerprint: String = "",
    /** What the UI must do: "" nothing, "confirm" (fingerprint, then AcceptSSHHostKey), "biometric" (BiometricPrompt, then AcceptChangedSSHHostKey). */
    val accept: String = "",
) {
    companion object {
        fun parse(json: String): SshHostKey = JSONObject(json).let {
            SshHostKey(it.optString("url"), it.optString("host"), it.optInt("port"), it.optString("type"), it.optString("fingerprint"), it.optString("key"), it.optString("pinned"),
                it.optBoolean("listed"), it.optBoolean("in_list"), it.optString("pinned_type"), it.optString("pinned_fingerprint"), it.optString("accept"))
        }
    }
}

/** Go ListDownloadableIconPacks entry; [installed] is the version on this phone (0 = not installed). */
data class DownloadablePack(
    val uuid: String,
    val name: String,
    val version: Long,
    val homepage: String,
    val licence: String,
    val url: String,
    val size: Int,
    val installed: Long,
) {
    /** "licence · 1.2 MB". */
    val detail: String get() = "$licence · ${humanSize(size)}"
    /** "Installed v2" / "Not installed" / "Update to v3 (installed v2)". */
    val status: String
        get() = when {
            installed <= 0 -> "Not installed"
            installed >= version -> "Installed (version $installed)"
            else -> "Update to version $version (installed $installed)"
        }
    val button: String get() = if (installed in 1 until version) "Update" else if (installed > 0) "Download again" else "Download"

    companion object {
        fun parseList(json: String): List<DownloadablePack> = JSONArray(json).map {
            DownloadablePack(it.getString("uuid"), it.optString("name"), it.optLong("version"), it.optString("homepage"), it.optString("licence"), it.optString("url"), it.optInt("size"), it.optLong("installed"))
        }
    }
}

/** Go FetchReleaseData answer: [message] is what the user is told. */
data class ReleaseDataResult(val updated: Boolean, val release: String, val kept: Int, val hosts: Int, val iconPacks: Int, val message: String) {
    companion object {
        fun parse(json: String): ReleaseDataResult = JSONObject(json).let {
            ReleaseDataResult(it.optBoolean("updated"), it.optString("release"), it.optInt("kept"), it.optInt("hosts"), it.optInt("icon_packs"), it.optString("message"))
        }
    }
}
