package dev.vanlid.pqvolt

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import dev.vanlid.pqvolt.hw.HardwareUnavailable
import dev.vanlid.pqvolt.vault.BlobStore
import dev.vanlid.pqvolt.vault.Device
import dev.vanlid.pqvolt.vault.BranchList
import dev.vanlid.pqvolt.vault.DotEnvPreview
import dev.vanlid.pqvolt.vault.DownloadablePack
import dev.vanlid.pqvolt.vault.ReleaseDataResult
import dev.vanlid.pqvolt.vault.FileInfo
import dev.vanlid.pqvolt.vault.IconPackInfo
import dev.vanlid.pqvolt.vault.GoNaming
import dev.vanlid.pqvolt.vault.GrantInfo
import dev.vanlid.pqvolt.vault.HostToken
import dev.vanlid.pqvolt.vault.HostTokenStore
import dev.vanlid.pqvolt.vault.MemRepoTokenStore
import dev.vanlid.pqvolt.vault.RepoToken
import dev.vanlid.pqvolt.vault.RepoTokenStore
import dev.vanlid.pqvolt.vault.KeyStatus
import dev.vanlid.pqvolt.vault.MachineIdStore
import dev.vanlid.pqvolt.vault.Naming
import dev.vanlid.pqvolt.vault.OnboardingLink
import dev.vanlid.pqvolt.vault.OtpEntry
import dev.vanlid.pqvolt.vault.OtpExport
import dev.vanlid.pqvolt.vault.OtpIcon
import dev.vanlid.pqvolt.vault.OtpImportPreview
import dev.vanlid.pqvolt.vault.OtpImportResult
import dev.vanlid.pqvolt.vault.OtpUriPreview
import dev.vanlid.pqvolt.vault.PackIcon
import dev.vanlid.pqvolt.vault.OwnMachine
import dev.vanlid.pqvolt.vault.Rc1MachineId
import dev.vanlid.pqvolt.vault.RemovalPlan
import dev.vanlid.pqvolt.vault.RepoUrlInfo
import dev.vanlid.pqvolt.vault.RewriteInfo
import dev.vanlid.pqvolt.vault.SecretEntry
import dev.vanlid.pqvolt.vault.MemSshKeyStore
import dev.vanlid.pqvolt.vault.SshHostKey
import dev.vanlid.pqvolt.vault.SshKeyStore
import dev.vanlid.pqvolt.vault.SecretKind
import dev.vanlid.pqvolt.vault.TokenStore
import dev.vanlid.pqvolt.vault.VaultClient
import dev.vanlid.pqvolt.vault.VaultStatus
import kotlin.coroutines.CoroutineContext
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject

/** Where the user is. A back stack of these drives the UI. */
sealed interface Screen {
    data object Repos : Screen
    data object Settings : Screen
    /** The repo's own screen: join status, sync/push, its projects. */
    data class Repo(val repoId: String) : Screen
    data class Envs(val repoId: String, val project: String) : Screen
    data class Keys(val repoId: String, val project: String, val env: String) : Screen
    /** [key] null = add a new secret. */
    data class Secret(val repoId: String, val project: String, val env: String, val key: String?) : Screen
    data class Join(val repoId: String) : Screen
    data class Grant(val repoId: String, val project: String, val env: String) : Screen
    /** Show QR: the repo's onboarding link (`pqvolt mobile link`) as a QR code. */
    data class RepoQr(val repoId: String) : Screen
    /** This phone's machine QR and code in a repo, for another device's "Approve by scan" (25.3). */
    data class MachineQr(val repoId: String) : Screen
    /** The repo's machines with Remove machine (25.3, `pqvolt machine rm`). */
    data class Machines(val repoId: String) : Screen
    /** Paste a .env into an environment (25.3, `pqvolt push -f`). */
    data class ImportDotEnv(val repoId: String, val project: String, val env: String) : Screen
    data object License : Screen
    /** rc2 IC3: Settings > Icon packs > Get more icon packs. */
    data object IconCatalog : Screen
    /** rc2 O9: add an OTP entry (scan or paste an otpauth:// link). */
    data class AddOtp(val repoId: String, val project: String, val env: String) : Screen
    /** rc2 O9: import otpauth-migration / Aegis JSON text. */
    data class ImportOtp(val repoId: String, val project: String, val env: String) : Screen
    /** rc2 O9: "Show as QR": the OTP entry's otpauth:// link as a QR code. */
    data class OtpQr(val repoId: String, val project: String, val env: String, val key: String) : Screen
    /** rc2 O9: "Export OTP codes" of one project's environments (otpauth-migration QR codes, "1 of N"). */
    data class OtpExport(val repoId: String, val project: String) : Screen
    /** rc2 IC4: the Change icon sheet of an OTP entry. */
    data class ChangeIcon(val repoId: String, val project: String, val env: String, val key: String) : Screen
}

/** [branch]: the branch last used (Go ListRepos "branch"); "" from an older core. */
data class RepoInfo(val id: String, val url: String, val kind: String, val branch: String = "")

/** rc2 AP2: a repo URL with more than one branch waits for the user's pick ([default] preselected, [empty]: no commits yet). */
data class BranchChoice(val url: String, val branches: List<String>, val default: String, val empty: Boolean)

/** The current code of one OTP entry and the moment it ends (epoch ms), for the countdown ring. */
data class OtpState(val entry: OtpEntry, val expiresAtMs: Long)

/** What the camera scans for in the OTP screens. */
enum class OtpScanTarget { ADD, IMPORT }
/** [status]/[problem]: signed vaults only (25.4: member, pending, not-member, removed, unverified); "" otherwise. */
data class MachineInfo(
    val id: String,
    val hostname: String,
    val keyType: String,
    val hasPq: Boolean,
    val status: String = "",
    val problem: String = "",
    /** Protection tags from the record (A10, as the CLI's machine list): e.g. hw, pq:strongbox; empty from an older core. */
    val tags: List<String> = emptyList(),
)

/** Tags as the CLI prints them: "[hw, pq:strongbox]" ("" for none). */
fun formatTags(tags: List<String>): String = if (tags.isEmpty()) "" else tags.joinToString(", ", "[", "]")

/** Go's optional "tags" array (empty when absent). */
internal fun org.json.JSONObject.tags(): List<String> =
    optJSONArray("tags")?.let { a -> List(a.length()) { a.getString(it) } } ?: emptyList()

/** One ListAccess entry: [scheme] "v1" | "v2" | ""; [reason] why not grantable (or "has access"). */
data class AccessInfo(
    val id: String,
    val hostname: String,
    val keyType: String,
    val hasAccess: Boolean,
    val scheme: String,
    val canGrant: Boolean,
    val canRewrap: Boolean,
    val reason: String,
    /** classical_alg: rsa-oaep-sha256 | p256-ecdh | p384-ecdh | p521-ecdh | x25519 ("" from older cores). */
    val classicalAlg: String = "",
    val hasPq: Boolean = false,
    /** The machine code of the vault's record ("XXXX-XXXX-XXXX-XXXX-XXXX"; "" when its keys do not decode). */
    val code: String = "",
    /** Signed vaults (25.4): member, pending, not-member, removed, unverified; "" otherwise. A grant of a not-member vouches (asked first). */
    val memberStatus: String = "",
    /** Protection tags from the record (A10); empty from an older core. */
    val tags: List<String> = emptyList(),
) {
    /** wrap_scheme as shown: v1, hybrid v2, classical-v1 (or ""). */
    val wrapLabel: String
        get() = when (scheme) {
            "v1" -> "v1"
            "v2" -> "hybrid v2"
            "classical" -> "classical-v1"
            else -> ""
        }

    /** "has access (hybrid v2, p256-ecdh)" / "(classical-v1, x25519)" / "(v1, rsa-oaep-sha256)". */
    val accessLabel: String
        get() = "has access (" + listOf(wrapLabel, classicalAlg).filter { it.isNotEmpty() }.joinToString(", ").ifEmpty { "unknown" } + ")"

    /** What a grant would write for a machine without access. */
    val willGetLabel: String get() = if (hasPq) "will get a hybrid v2 wrap" else "will get a classical-v1 wrap"
}

/**
 * Approving one machine on the Grant screen (25.3, machine QR for approving): the vault
 * record's [code] is compared with the device, by scanning its machine QR or by eye.
 * Grant is offered while [result] is UNCHECKED (by-eye "Codes match") or MATCH, never
 * after a MISMATCH ([detail] says why).
 */
data class Approval(val machineId: String, val code: String, val result: Result = Result.UNCHECKED, val detail: String = "") {
    enum class Result { UNCHECKED, MATCH, MISMATCH }
}

/** This phone vs one repo: is our machine JSON there, is our sealed blob here. */
enum class JoinStatus {
    UNKNOWN,
    NOT_JOINED,
    JOINED,
    /** Machine JSON pushed but the sealed blob was never stored: offer Redo. */
    INTERRUPTED,
    /** Blob stored but the machine is gone from the repo (removed): offer Re-join. */
    MISSING_REMOTE,
}

/** One environment of one repo. */
data class EnvRef(val repoId: String, val project: String, val env: String)

/** [pushRepo]: a local change in that repo waits for Push (the banner offers "Push now"). */
data class UiMessage(val text: String, val kind: Kind, val repoId: String? = null, val pushRepo: String? = null) {
    /**
     * NOT_TRUSTED (25.4): a signed vault whose vault ID is not confirmed yet: offer Review vault ID (never
     * Discard local changes, never pins). UNVERIFIED (25.4): Go's "signed vault: ..." text, shown as is.
     */
    enum class Kind { INFO, ERROR, BIOMETRIC, CONFLICT, REWRITTEN, NOT_TRUSTED, UNVERIFIED, HOST_KEY_CHANGED }
}

/**
 * A vouch confirmation (25.4, signed vaults): granting a machine that is not a member yet ([Kind.GRANT]: the grant
 * vouches for it) or vouching for a pending machine ([Kind.VOUCH]). Shows its signing, device and PQ key
 * fingerprints; nothing is written before the user confirms.
 */
data class VouchRequest(
    val screen: Screen.Grant,
    val info: GrantInfo,
    val kind: Kind,
    /**
     * The machine code the user confirmed with the device (review 25.4): [Kind.GRANT] the approval's code (scanned or
     * compared by eye), [Kind.VOUCH] the code the dialog shows (compared by eye). Go writes the vouch only when it is
     * still the code of the machine file.
     */
    val code: String,
    /** [Kind.GRANT] after a matching scan of the device's machine QR. */
    val scanned: Boolean = false,
) {
    enum class Kind { GRANT, VOUCH }
}

/** The vouch confirmation's texts (the same on iOS). */
object VouchText {
    fun title(id: String) = "Vouch for $id?"
    const val GRANT_BODY = "This device is not a member of the vault yet. Granting access also vouches for it: it can then " +
        "sign changes. Only continue if this is a device you trust."
    const val VOUCH_BODY = "This machine is pending: it can read what it was granted but cannot sign changes until a member " +
        "vouches for its signing key. Only continue if this is a device you trust."
    const val COMPARE = "Compare the machine code with what that device shows (pqvolt app: This phone's code; a computer: " +
        "`pqvolt machine show`). The code covers its signing key too: vouch only when they are equal."
    const val SCANNED_MATCH = "The scanned machine QR matched this code, which covers the signing key too."
    /** The record changed between the approval and the vouch confirmation. */
    fun codeChanged(id: String) =
        "The vault's record for $id changed since you compared its code: nothing was granted. Compare the code again."
    fun removedHint(id: String) = "Removed. Re-admit it from a computer: pqvolt machine grant $id --readmit"
    fun vouched(id: String) = "Vouched for $id locally. Push to publish it."
}

/** The trust dialog of a signed vault (25.4): first contact or a switch to signed (asks), or read-only vault info. */
data class PendingTrust(val repoId: String, val status: VaultStatus, val readOnly: Boolean = false)

/**
 * All app state and flows. Every [VaultClient] and hardware call runs on [io]
 * (they block: network, git, biometric prompt); state is written on [main].
 * Secret values live only in [revealed]/[draft] and are dropped on [onStop].
 */
class AppState(
    private val clientFactory: (token: String) -> VaultClient,
    private val device: Device,
    private val blobs: BlobStore,
    private val tokens: TokenStore,
    private val ids: MachineIdStore,
    /** Tokens for git hosts other than github.com (25.3), one per host. */
    private val hostTokens: HostTokenStore,
    private val naming: Naming = GoNaming,
    private val main: CoroutineContext = Dispatchers.Main.immediate,
    private val io: CoroutineContext = Dispatchers.IO,
    /** Settings > About > Check for updates (rc3 item 1). */
    val updates: UpdateState = UpdateState.unavailable(main, io),
    /** Settings > Lock app with fingerprint (rc1 A11); off by default. */
    val appLock: AppLock = AppLock.disabled(main, io),
    /** rc2 K: the deploy keys of the SSH repos (encrypted at rest). */
    private val sshKeys: SshKeyStore = MemSshKeyStore(),
    /** rc2: per-repo https tokens (encrypted at rest), used before the host token for that repo only. */
    private val repoTokens: RepoTokenStore = MemRepoTokenStore(),
    /** K2: "release" or "dev", the build's family (the same value the update check uses): which signed data Go trusts. */
    private val appFamily: String = "release",
    /** The app's build number (decimal, "" = unknown): kept release data is used only when newer. */
    private val appBuild: String = "",
    /** Epoch milliseconds; the OTP countdown reads it (tests pass a fake). */
    private val clock: () -> Long = System::currentTimeMillis,
) {
    private val scope = CoroutineScope(SupervisorJob() + main)
    private var client: VaultClient? = null

    val stack = mutableStateListOf<Screen>(Screen.Repos)
    val screen: Screen get() = stack.last()

    /** Ops in flight; buttons are disabled while any runs (overlapping ops never re-enable early). */
    private var activeOps by mutableStateOf(0)
    val busy: Boolean get() = activeOps > 0
    var message by mutableStateOf<UiMessage?>(null); private set
    /** Hardware error: the app cannot work on this phone (no fallback). */
    var fatal by mutableStateOf<String?>(null); private set
    /** The device key's fingerprint ("SHA256:..."): the suffix source of every machine ID of this phone. */
    var fingerprint by mutableStateOf<String?>(null); private set
    /** The device display name (hostname for Join, prefill source). */
    var deviceName by mutableStateOf(""); private set
    private var publicDer: ByteArray? = null
    /** The machine ID this phone has (or had) in the open repo; null = never joined it. */
    var machineId by mutableStateOf<String?>(null); private set
    /** Join screen: the name to prefill (Go SuggestMachineName). */
    var suggestedName by mutableStateOf<String?>(null); private set
    var hasToken by mutableStateOf(false); private set

    /** rc2: https repos with their own token in the running Client: repo URL to user name ("" = host default); never the token. */
    var repoTokenUsers by mutableStateOf<Map<String, String>>(emptyMap()); private set

    /** Hosts with a stored token (Settings list): host to user name; never the token. */
    var hosts by mutableStateOf<List<Pair<String, String>>>(emptyList()); private set
    /**
     * A typed repo URL on a git host without a stored token: the repo screen
     * asks for that host's token (or adds without one) before anything is
     * cloned or stored.
     */
    var pendingHost by mutableStateOf<RepoUrlInfo?>(null); private set

    /**
     * Local changes per repo waiting for Push: the count from the last sync
     * summary (local_unpushed), [UNPUSHED_UNKNOWN] after a local edit since
     * (Go has no cheap count), 0 / absent = nothing to push.
     */
    private val unpushed = mutableStateMapOf<String, Int>()

    /** > 0: that many local changes; [UNPUSHED_UNKNOWN]: some; 0: none known. */
    fun unpushedCount(repoId: String): Int = unpushed[repoId] ?: 0

    /** The repo whose Sync/Push the screen header offers: only the screens below the repo screen. */
    val headerRepo: String?
        get() = when (val s = screen) {
            is Screen.Envs, is Screen.Keys, is Screen.Secret, is Screen.Grant, is Screen.Machines, is Screen.ImportDotEnv,
            is Screen.AddOtp, is Screen.ImportOtp, is Screen.OtpQr, is Screen.OtpExport, is Screen.ChangeIcon -> repoOf(s)
            else -> null
        }

    var repos by mutableStateOf<List<RepoInfo>>(emptyList()); private set
    var projects by mutableStateOf<List<String>>(emptyList()); private set
    var envs by mutableStateOf<List<String>>(emptyList()); private set
    var keys by mutableStateOf<List<String>>(emptyList()); private set
    /** Keys screen of a signed vault (25.4): each key's verification status; empty for unsigned vaults. */
    var keyStatuses by mutableStateOf<List<KeyStatus>>(emptyList()); private set
    /** The environment [keys] / [keyStatuses] belong to. */
    private var keysFor: EnvRef? = null
    /** Whether a repo is signed (from its last VaultStatus); not UI state. */
    private val signedKnown = mutableMapOf<String, Boolean>()

    /** Go's problem text when [key] of the Keys screen's env did not verify (signed vaults); null otherwise. */
    fun unverifiedProblem(key: String): String? =
        keyStatuses.firstOrNull { it.name == key && !it.verified }?.let { it.problem.ifEmpty { "signed vault: $key does not verify" } }
    var machines by mutableStateOf<List<MachineInfo>>(emptyList()); private set
    /** Grant screen: every machine with its access to the env, in Go's order (grantable first). */
    var access by mutableStateOf<List<AccessInfo>>(emptyList()); private set
    /** Keys/Grant screen: machines removed from this env without a rotation (Go RotationPending); empty = none. */
    var rotationPending by mutableStateOf<List<String>>(emptyList()); private set
    var joinStatus by mutableStateOf(JoinStatus.UNKNOWN); private set
    /** Shown on the Join screen once the blob is stored. */
    var grantHint by mutableStateOf<String?>(null); private set

    /**
     * Environments this session unlocked (Go holds their keys; it has no query, so
     * the app tracks it like iOS). Cleared by Lock, onStop, a new Client and
     * DiscardLocal; a Go "locked" error (e.g. key dropped on a remote rotation)
     * removes the entry before the automatic re-unlock.
     */
    var unlocked by mutableStateOf<Set<EnvRef>>(emptySet()); private set

    fun isUnlocked(repoId: String, project: String, env: String) = EnvRef(repoId, project, env) in unlocked

    /**
     * Lock button: zeroes every unlocked environment's key (Go Client.Lock); the next reveal asks again.
     * The shown value (and a draft Edit filled from it) goes too.
     */
    fun lock() = launchOp {
        dropSecrets()
        dropTyped()
        unlocked = emptySet()
        val c = client ?: return@launchOp
        withContext(io) { c.lock() }
    }

    /** Camera scanner shown (Scan QR). */
    var scanning by mutableStateOf(false); private set
    /** A scanned, parsed link awaiting the user's confirmation: nothing is stored before that. */
    var pendingLink by mutableStateOf<OnboardingLink?>(null); private set

    /** The one revealed secret value (auto-hidden by the Secret screen after 30 s). */
    var revealed by mutableStateOf<String?>(null); private set
    /** Bumped on every [onStop]; screens key typed drafts on it so they are dropped too. */
    var stops by mutableStateOf(0); private set

    /**
     * The Secret screen's "New value" draft holds what Edit copied from [revealed].
     * Such a draft lives exactly as long as the value: Hide, the 30 s auto-hide,
     * Lock, stop, leaving the screen and Save drop it ([editDrops]). A draft the
     * user only typed keeps the rc2 behaviour (dropped on stop, leave and Save).
     */
    var editFilled by mutableStateOf(false); private set
    /** Bumped whenever an Edit-filled draft is dropped; the Secret screen keys its draft on it. */
    var editDrops by mutableStateOf(0); private set

    /** The approval dialog of the Grant screen (null = closed). */
    var approval by mutableStateOf<Approval?>(null); private set
    /** The camera is scanning a machine QR (Approve by scan); [approveTarget] the machine it must be, null = any. */
    var machineScanning by mutableStateOf(false); private set
    private var approveTarget: String? = null
    /** This phone's machine QR on [Screen.MachineQr] (null until loaded). */
    var ownMachine by mutableStateOf<OwnMachine?>(null); private set

    /** The vouch confirmation of the Grant screen (25.4, signed vaults); null = closed. */
    var pendingVouch by mutableStateOf<VouchRequest?>(null); private set

    /** The Remove machine confirmation (Machines screen): Go's plan; null = closed. */
    var removalPlan by mutableStateOf<RemovalPlan?>(null); private set
    /** Import .env: the key names the checked text adds / replaces (never values); null = not checked. */
    var dotenvPreview by mutableStateOf<DotEnvPreview?>(null); private set

    /** The trust dialog of a signed vault (25.4): shown while set. Nothing is pinned before [trustVault]. */
    var pendingTrust by mutableStateOf<PendingTrust?>(null); private set
    /** The open repo's signed-vault state (repo screen's vault line, Show QR's vault ID); null until loaded. */
    var vaultStatus by mutableStateOf<VaultStatus?>(null); private set
    /** Why VaultStatus failed for the open repo (e.g. a vault ID mismatch: the repo screen offers Forget trust). */
    var vaultStatusError by mutableStateOf<String?>(null); private set

    /** Show QR: the link drawn (repo only unless [qrIncludeToken]); null when there is none. */
    var qrLink by mutableStateOf<String?>(null); private set
    /** Show QR: "Include this device's token". Off whenever a screen opens and on every stop. */
    var qrIncludeToken by mutableStateOf(false); private set
    /** Show QR: why no code is drawn (vault not checked, or not confirmed yet); null when [qrLink] is set. */
    var qrError by mutableStateOf<String?>(null); private set

    fun start() = launchOp {
        val (der, name) = withContext(io) { device.publicDer() to device.name }
        publicDer = der
        fingerprint = naming.fingerprint(der)
        deviceName = name
        val token = try {
            withContext(io) { tokens.load() }
        } catch (e: HardwareUnavailable) {
            throw e
        } catch (e: Exception) {
            // e.g. the token key was reset: run without a token, ask for it again.
            message = UiMessage(TOKEN_UNREADABLE, UiMessage.Kind.ERROR)
            null
        }
        hasToken = !token.isNullOrEmpty()
        client = withContext(io) { newClient(token.orEmpty()) }
        loadRepos()
    }

    // --- navigation --------------------------------------------------------

    fun open(s: Screen) {
        leave()
        stack.add(s)
        syncTyped()
        load(s)
    }

    fun back(): Boolean {
        if (stack.size <= 1) return false
        leave()
        stack.removeAt(stack.lastIndex)
        syncTyped()
        load(screen)
        return true
    }

    /** Screen change: drop values and per-repo status so no screen shows another repo's state. */
    private fun leave() {
        dropSecrets()
        qrIncludeToken = false
        qrLink = null
        approval = null
        machineScanning = false
        approveTarget = null
        ownMachine = null
        removalPlan = null
        pendingVouch = null
        dotenvPreview = null
        pendingHost = null
        pendingBranch = null
        branches = null
        clearAddSpace()
        repoSize = null
        otpPreview = null
        otpImportPreview = null
        otpImportResult = null
        otpExportPreview = null
        packIcons = emptyList()
        packIconsFor = null
        fileInfo = null
        otpScanning = false
        message = null
        grantHint = null
        joinStatus = JoinStatus.UNKNOWN
        projects = emptyList()
        // Review 25.4 D-L4: never another screen's lists while the next one loads or fails (the key list is
        // dropped when another environment's Keys screen loads: its Secret screens use its statuses).
        envs = emptyList()
        machines = emptyList()
        access = emptyList()
        rotationPending = emptyList()
        machineId = null
        suggestedName = null
        vaultStatus = null
        vaultStatusError = null
        qrError = null
    }

    private fun load(s: Screen) = launchOp(repoOf(s)) {
        val c = requireClient()
        when (s) {
            Screen.Repos -> loadRepos()
            is Screen.Repo -> {
                // Fresh remote state first (machine list for the join check);
                // a failed sync still shows the local clone.
                try {
                    val summary = withContext(io) { c.syncWithSummary(s.repoId) }
                    noteSummary(s.repoId, summary)
                    if (screen == s) message = UiMessage(naming.syncMessage(summary), UiMessage.Kind.INFO)
                } finally {
                    takeNotices()
                    loadVaultStatus(s.repoId)
                    loadRepo(s.repoId)
                    loadBranches(s.repoId)
                }
            }
            is Screen.Envs -> envs = strings(withContext(io) { c.listEnvs(s.repoId, s.project) })
            is Screen.Keys -> {
                // Review 25.4 D-L4: another environment's keys and statuses never show while this one loads or fails.
                val ref = EnvRef(s.repoId, s.project, s.env)
                if (keysFor != ref) {
                    keys = emptyList()
                    keyStatuses = emptyList()
                    keysFor = ref
                }
                // Signed vault (25.4): every key with its verification status (spec 6: unverified files are
                // listed and marked, not failed); unsigned: the names as before.
                if (isSigned(s.repoId)) {
                    val ks = KeyStatus.parseList(withContext(io) { c.listKeysStatus(s.repoId, s.project, s.env) })
                    if (screen != s) return@launchOp
                    keyStatuses = ks
                    keys = ks.map { it.name }
                } else {
                    val ks = strings(withContext(io) { c.listKeys(s.repoId, s.project, s.env) })
                    if (screen != s) return@launchOp
                    keyStatuses = emptyList()
                    keys = ks
                }
                loadPending(s, s.repoId, s.project, s.env)
                // rc2: an environment this session unlocked shows its OTP entries, files and icon packs by type.
                if (ref in unlocked) refreshTypes(ref)
            }
            is Screen.Grant -> {
                // This phone's own ID in the repo, so it is never offered for grant/revoke.
                val id = withContext(io) { ids.load(s.repoId) }
                if (screen == s) machineId = id
                loadAccess(s)
                loadPending(s, s.repoId, s.project, s.env)
            }
            is Screen.Join -> {
                val json = withContext(io) { c.listMachines(s.repoId) }
                val ms = parseMachines(json)
                val id = machineIdFor(s.repoId, ms)
                if (screen != s) return@launchOp
                machines = ms
                machineId = id
                suggestedName = naming.suggestName(json, deviceName)
            }
            is Screen.RepoQr -> {
                loadVaultStatus(s.repoId)
                if (screen == s) showRepoOnlyQr(s.repoId)
            }
            is Screen.MachineQr -> loadOwnMachine(s)
            is Screen.Machines -> {
                val id = withContext(io) { ids.load(s.repoId) }
                val ms = parseMachines(withContext(io) { c.listMachines(s.repoId) })
                if (screen != s) return@launchOp
                machineId = id
                machines = ms
            }
            is Screen.Secret -> {
                val ref = EnvRef(s.repoId, s.project, s.env)
                if (s.key != null && ref in unlocked) {
                    refreshTypes(ref)
                    loadFileInfo(s, ref)
                }
            }
            Screen.Settings -> loadDevicePacks()
            Screen.IconCatalog -> loadCatalog()
            is Screen.OtpQr -> loadOtpQr(s)
            is Screen.ChangeIcon -> loadIconPacks(s)
            is Screen.OtpExport -> loadOtpExportEnvs(s)
            is Screen.ImportDotEnv, Screen.License, is Screen.AddOtp, is Screen.ImportOtp -> Unit
        }
    }

    private suspend fun loadRepos() {
        val c = client ?: return
        repos = withContext(io) { c.listRepos() }.let { json ->
            val a = JSONArray(json)
            List(a.length()) { a.getJSONObject(it).run { RepoInfo(getString("id"), getString("url"), getString("kind"), optString("branch")) } }
        }
    }

    private suspend fun loadRepo(repoId: String) {
        val c = requireClient()
        val ps = strings(withContext(io) { c.listProjects(repoId) })
        val ms = parseMachines(withContext(io) { c.listMachines(repoId) })
        val id = machineIdFor(repoId, ms)
        val present = id != null && ms.any { it.id == id }
        val haveBlob = withContext(io) { blobs.load(repoId) } != null
        val size = runCatching { withContext(io) { c.repoSize(repoId) } }.getOrNull()
        if (repoOf(screen) != repoId) return // the user moved on: never show this repo's state elsewhere
        repoSize = size?.let { repoId to it }
        projects = ps
        machines = ms
        machineId = id
        joinStatus = when {
            present && haveBlob -> JoinStatus.JOINED
            present -> JoinStatus.INTERRUPTED
            haveBlob -> JoinStatus.MISSING_REMOTE
            else -> JoinStatus.NOT_JOINED
        }
    }

    /**
     * The machine ID this phone uses in [repoId]: the one stored at join, else an
     * rc1 join (rc1 stored nothing; its ID was `<prefix>-<8 hex sha256(DER)>`): a
     * repo machine with that suffix whose sealing key exists on this phone is
     * adopted and stored. null = this phone never joined the repo.
     */
    private suspend fun machineIdFor(repoId: String, ms: List<MachineInfo>): String? = withContext(io) {
        ids.load(repoId) ?: run {
            val der = publicDer ?: return@run null
            ms.map { it.id }
                .firstOrNull { Rc1MachineId.matches(it, der) && device.hasSealer(it) }
                ?.also { ids.save(repoId, it) }
        }
    }

    // --- repo actions -------------------------------------------------------

    /**
     * Manual add. GitHub URLs (and hosts with a stored token) are added at
     * once; a URL on another git host without a token becomes [pendingHost]
     * first, so the host is shown before a token is asked for or used.
     */
    fun addRepo(url: String) = launchOp {
        pendingHost = null
        clearAddSpace()
        val info = naming.repoUrlInfo(url.trim())
        if (info.ssh) {
            startSsh(info.url)
            return@launchOp
        }
        if (!info.github && hosts.none { it.first == info.host }) {
            pendingHost = info
            return@launchOp
        }
        val added = addOrAskBranch(info.url) ?: return@launchOp
        finishAdd(added)
    }

    /**
     * rc2 AP1/AP2: what comes after a repo was added from a typed URL: the repo list, the "started" note for a repo
     * that had no commits, and the signed-vault trust question.
     */
    private suspend fun finishAdd(added: AddResult, text: String? = null) {
        loadRepos()
        if (text != null || added.started) {
            message = UiMessage(listOfNotNull(text, if (added.started) REPO_STARTED else null).joinToString(" "), UiMessage.Kind.INFO)
        }
        askTrustIfSigned(added.id)
    }

    /** A repo that was added: its ID, and whether it had no commits (pqvolt started it, AP1). */
    private class AddResult(val id: String, val started: Boolean)

    /**
     * rc2 AP2: lists the remote's branches first (nothing is cloned). More than one branch: [pendingBranch] asks which
     * one (an org vault always uses the default branch: the add refuses another; the picker preselects it). One branch,
     * or none yet (an empty repo is started by the add): added at once on the default branch. null = waiting for the pick.
     */
    private suspend fun addOrAskBranch(url: String): AddResult? {
        val c = requireClient()
        val list = BranchList.parse(withContext(io) { c.listRemoteBranches(url) })
        if (list.branches.size > 1) {
            pendingBranch = BranchChoice(url, list.branches, list.default, list.empty)
            return null
        }
        return AddResult(withContext(io) { c.addRepo(url) }, list.empty)
    }

    /** The branch picker's answer ("" = the default branch). */
    fun confirmBranch(branch: String) {
        val choice = pendingBranch ?: return
        pendingBranch = null
        launchOp {
            val c = requireClient()
            val id = withContext(io) { c.addRepoOnBranch(choice.url, branch) }
            finishAdd(AddResult(id, choice.empty))
        }
    }

    fun cancelBranch() {
        val c = pendingBranch
        pendingBranch = null
        if (c != null) launchOp { dropUnusedSshKey(c.url) }
    }

    // --- rc2 K: SSH deploy keys ----------------------------------------------------------------------------------

    /** Where an SSH add is: showing the new public key, or asking to trust the server's host key. */
    enum class SshPhase { DEPLOY_KEY, HOST_KEY }

    /**
     * The SSH add in progress (null = none). [publicKey] is the line to give the host (not secret); [host] what the server
     * presented (HOST_KEY); [alternative] a port-443 URL to try when port 22 did not connect; [problem] why the last step failed.
     */
    class SshSetup(
        val url: String,
        val publicKey: String,
        val phase: SshPhase,
        val host: SshHostKey? = null,
        val alternative: String = "",
        val problem: String = "",
        /** HOST_KEY of a listed host whose key is NOT in the app's signed list: the biometric path, with the warning. */
        val notInList: Boolean = false,
    )

    var sshSetup by mutableStateOf<SshSetup?>(null); private set
    /** The new private key between "generated" and "stored": memory only, zeroed at the end of the add. */
    private var sshPem: ByteArray? = null

    /** An SSH repo URL was typed: a new Ed25519 deploy key for this repo; the user adds its public line to the host first. */
    private suspend fun startSsh(url: String) {
        endSsh()
        val pair = withContext(io) { requireClient().generateSshKey(sshRepoName(url)) }
        sshPem = pair.privatePem
        sshSetup = SshSetup(url, pair.publicKey, SshPhase.DEPLOY_KEY)
    }

    /**
     * "I added the key": the private key is stored encrypted and given to Go for that URL, then the server's host key
     * is read (nothing is sent to log in). A failure stays on this step (with the port-443 URL when there is one).
     */
    fun sshContinue() {
        val s = sshSetup ?: return
        val pem = sshPem ?: return
        launchOp {
            withContext(io) { sshKeys.save(s.url, pem) }
            sshReadHostKey(s, pem)
        }
    }

    private suspend fun sshReadHostKey(s: SshSetup, pem: ByteArray) {
        val c = requireClient()
        withContext(io) { c.setSshKey(s.url, pem) }
        val hk = try {
            SshHostKey.parse(withContext(io) { c.sshHostKey(s.url) })
        } catch (e: Exception) {
            if (e is kotlin.coroutines.cancellation.CancellationException) throw e
            val alt = runCatching { withContext(io) { c.sshAlternativeUrl(s.url) } }.getOrDefault("")
            sshSetup = SshSetup(s.url, s.publicKey, SshPhase.DEPLOY_KEY, alternative = alt, problem = e.message?.takeIf { it.isNotBlank() } ?: "could not read the host key")
            return
        }
        fun refuse(why: String) {
            sshSetup = SshSetup(s.url, s.publicKey, SshPhase.DEPLOY_KEY, problem = why)
        }
        // The core says what to do ("accept"): nothing, a fingerprint confirm, or the biometric path.
        when {
            hk.pinned == "changed" -> refuse("The host key of ${hk.host} is not the one pinned for this repo: refused.")
            hk.accept == "biometric" -> sshSetup = SshSetup(s.url, s.publicKey, SshPhase.HOST_KEY, host = hk, notInList = true)
            hk.accept == "confirm" -> sshSetup = SshSetup(s.url, s.publicKey, SshPhase.HOST_KEY, host = hk)
            // Nothing to confirm (a listed key): straight to the add, Go pins it itself.
            else -> sshAddNow(s.url)
        }
    }

    /** One tap: the same key, the port-443 URL. The key is stored for that URL too; the port-22 entry goes. */
    fun sshUseAlternative() {
        val s = sshSetup ?: return
        val pem = sshPem ?: return
        if (s.alternative.isEmpty()) return
        launchOp {
            withContext(io) {
                sshKeys.save(s.alternative, pem)
                sshKeys.remove(s.url)
            }
            runCatching { withContext(io) { requireClient().setSshKey(s.url, null) } }
            sshReadHostKey(SshSetup(s.alternative, s.publicKey, SshPhase.DEPLOY_KEY), pem)
        }
    }

    /**
     * "Trust and add": the user compared the fingerprint with the host's published one. Only this accepts the key
     * (Go then connects only to a server presenting exactly it and pins it when the add works); a changed key later is
     * refused by Go with no override. A failed add forgets the stored key.
     */
    fun sshTrust() {
        val s = sshSetup ?: return
        val hk = s.host ?: return
        if (s.phase != SshPhase.HOST_KEY) return
        launchOp {
            val c = requireClient()
            try {
                if (s.notInList) {
                    // The same class of confirmation as Reveal and the changed-key path, before anything is accepted.
                    withContext(io) { device.confirmUser("Trust the SSH host key of ${hk.host}, which is not in the signed list") }
                    sshAcceptNotListed(c, s.url, hk.key)
                } else {
                    withContext(io) { c.acceptSshHostKey(s.url, hk.key) }
                }
            } catch (e: Exception) {
                dropSshKey(s.url)
                endSsh()
                throw e
            }
            sshAddNow(s.url)
        }
    }

    /**
     * The biometric accept of a first-contact key that is not in the signed list of a listed host (the biometric prompt
     * came before): the repo is not added yet, so Go accepts it in memory and the next add pins it with the override flag.
     */
    private suspend fun sshAcceptNotListed(c: VaultClient, url: String, key: String) {
        withContext(io) { c.acceptChangedSshHostKey(url, key) }
    }

    /** The add itself (the host key is accepted or listed); a failed add forgets the stored key. */
    private suspend fun sshAddNow(url: String) {
        val added = try {
            addOrAskBranch(url)
        } catch (e: Exception) {
            // The list changed under us: the add came back "not in the signed list": the biometric step, not a failure.
            if (e.message?.contains(HOST_KEY_NOT_IN_LIST) == true && sshSetup != null) {
                val s = sshSetup!!
                val hk = runCatching { SshHostKey.parse(withContext(io) { requireClient().sshHostKey(url) }) }.getOrNull()
                if (hk != null) {
                    sshSetup = SshSetup(url, s.publicKey, SshPhase.HOST_KEY, host = hk, notInList = true)
                    return
                }
            }
            dropSshKey(url)
            endSsh()
            throw e
        }
        endSsh()
        if (added != null) finishAdd(added)
    }

    /** Cancel at any step: nothing is added and the stored key (if any) is forgotten. */
    fun cancelSsh() {
        val s = sshSetup ?: return
        endSsh()
        launchOp { dropUnusedSshKey(s.url) }
    }

    // --- rc2 K2: a changed host key of an added repo (biometric confirm) -------------------------------------------

    /** What the "Host key changed" screen shows: the repo and what the server presents now ([SshHostKey.pinned] "changed"). */
    class HostKeyReview(val repoId: String, val key: SshHostKey)

    var hostKeyReview by mutableStateOf<HostKeyReview?>(null); private set

    /** Reads what the server presents now (no login) and opens the review. Not "changed" any more: says so. */
    private suspend fun openHostKeyReview(repoId: String) {
        val url = repos.firstOrNull { it.id == repoId }?.url ?: return
        val hk = SshHostKey.parse(withContext(io) { requireClient().sshHostKey(url) })
        // "changed", or the signed list no longer has the pinned key: both are the biometric path.
        if (hk.pinned == "changed" || hk.accept == "biometric") {
            hostKeyReview = HostKeyReview(repoId, hk)
        } else {
            message = UiMessage("The host key is not changed any more. Sync again.", UiMessage.Kind.INFO)
        }
    }

    /** The banner's "Review host key". */
    fun reviewHostKey(repoId: String) = launchOp(repoId) { openHostKeyReview(repoId) }

    /** Cancel: the old pin stays and the sync stays stopped. */
    fun cancelHostKeyReview() {
        hostKeyReview = null
    }

    /**
     * "Trust the new key": only after a fresh BIOMETRIC_STRONG confirmation (the same class as Reveal), then Go re-pins it
     * if the server presents exactly this key. Never through add or sync. A failed or cancelled prompt changes nothing.
     */
    fun trustNewHostKey() {
        val r = hostKeyReview ?: return
        launchOp(r.repoId) {
            val gen = stops
            withContext(io) { device.confirmUser("Trust the new SSH host key of ${r.key.host}") }
            if (stops != gen) return@launchOp
            withContext(io) { requireClient().acceptChangedSshHostKey(r.key.url, r.key.key) }
            hostKeyReview = null
            message = UiMessage("Trusted the new SSH host key of ${r.key.host}. Syncing.", UiMessage.Kind.INFO)
            sync(r.repoId)
        }
    }

    /** SSH host key changes the signed release data confirmed (queued by Go during syncs): shown until dismissed. */
    var notices by mutableStateOf<List<String>>(emptyList()); private set

    private suspend fun takeNotices() {
        val c = client ?: return
        val got = runCatching { strings(withContext(io) { c.takeSshNotices() }) }.getOrDefault(emptyList())
        if (got.isNotEmpty()) notices = notices + got
    }

    fun dismissNotices() {
        notices = emptyList()
    }

    // --- rc2 K2: signed release data, downloadable icon packs --------------------------------------------------------

    /** Settings > Update release data (a user tap): Go fetches, verifies and keeps the signed data; the answer is shown. */
    fun fetchReleaseData() = launchOp {
        val r = ReleaseDataResult.parse(withContext(io) { requireClient().fetchReleaseData(updates.channel) })
        message = UiMessage(r.message.ifEmpty { if (r.updated) "Release data updated (${r.release})" else "Release data is up to date" }, UiMessage.Kind.INFO)
        if (screen == Screen.IconCatalog) loadCatalog()
    }

    /** The catalog of Get more icon packs (no network: the kept data's list, else the baseline's). */
    var catalog by mutableStateOf<List<DownloadablePack>>(emptyList()); private set
    /** The pack being downloaded (uuid), for its progress bar; null = none. */
    var downloading by mutableStateOf<String?>(null); private set

    private suspend fun loadCatalog() {
        val list = DownloadablePack.parseList(withContext(io) { requireClient().listDownloadableIconPacks() })
        if (screen == Screen.IconCatalog) catalog = list
    }

    /** Download (user tap only): size, sha256, uuid and version are checked by Go before it installs on this phone. */
    fun downloadPack(p: DownloadablePack) = launchOp {
        downloading = p.uuid
        try {
            val info = IconPackInfo.parse(withContext(io) { requireClient().downloadIconPack(p.uuid) })
            message = UiMessage("Installed ${info.line} on this phone", UiMessage.Kind.INFO)
        } finally {
            downloading = null
            loadCatalog()
        }
    }

    private fun endSsh() {
        sshSetup = null
        sshPem?.fill(0)
        sshPem = null
    }

    /** Forgets [url]'s stored key and Go's copy. */
    private suspend fun dropSshKey(url: String) {
        withContext(io) {
            runCatching { sshKeys.remove(url) }
            runCatching { client?.setSshKey(url, null) }
        }
    }

    /** [dropSshKey] unless a repo with that URL exists (a cancelled add must not delete a working repo's key). */
    private suspend fun dropUnusedSshKey(url: String) {
        if (repos.none { it.url == url }) dropSshKey(url)
    }

    /** Every new Client gets the deploy key of each SSH repo again (Go keeps them in memory only). */
    private suspend fun applySshKeys(c: VaultClient) {
        val stored = try {
            withContext(io) { sshKeys.list() }
        } catch (e: HardwareUnavailable) {
            throw e
        } catch (e: Exception) {
            message = UiMessage("The stored SSH keys could not be read: SSH repos need a new deploy key", UiMessage.Kind.ERROR)
            return
        }
        for (k in stored) {
            try {
                withContext(io) { c.setSshKey(k.url, k.pem) }
            } catch (e: Exception) {
                message = UiMessage("The SSH key of ${k.url} was not used: ${e.message}", UiMessage.Kind.ERROR)
            } finally {
                k.pem.fill(0)
            }
        }
    }

    /**
     * The user gave [pendingHost]'s token: Go checks it, it is stored
     * (StrongBox-encrypted) for that host only, then the repo is added.
     * [username] "" = the host's default.
     */
    fun saveHostTokenAndAdd(username: String, token: String) {
        val info = pendingHost ?: return
        pendingHost = null
        launchOp {
            val c = requireClient()
            val user = username.trim().ifEmpty { info.username }
            val t = HostToken(info.host, user, token.trim())
            withContext(io) {
                c.setHostToken(t.host, t.username, t.token)
                hostTokens.save(t)
            }
            loadHosts()
            val added = try {
                addOrAskBranch(info.url)
            } catch (e: Exception) {
                if (e is kotlin.coroutines.cancellation.CancellationException) throw e
                // The add failed: the token typed for it is not kept (nothing stored before this add is touched).
                withContext(io) {
                    hostTokens.delete(info.host)
                    c.setHostToken(info.host, "", "")
                }
                loadHosts()
                val m = classify(e, null, machineId ?: "<machine-id>")
                message = m.copy(text = m.text + "\n\nThe token for ${info.host} was not kept.")
                return@launchOp
            }
            if (added == null) {
                message = UiMessage("Token for ${info.host} saved. Pick the branch to add.", UiMessage.Kind.INFO)
                return@launchOp
            }
            finishAdd(added, "Added ${added.id}; token for ${info.host} saved.")
        }
    }

    /** Adds [pendingHost]'s repo without a token (public repos only). */
    fun addPendingWithoutToken() {
        val info = pendingHost ?: return
        pendingHost = null
        launchOp {
            val added = addOrAskBranch(info.url) ?: return@launchOp
            finishAdd(added)
        }
    }

    fun dismissHostToken() {
        pendingHost = null
    }

    /** Settings: forget [host]'s token (on this phone and in the running Client). Its repos stay. */
    fun removeHostToken(host: String) = launchOp {
        withContext(io) {
            hostTokens.delete(host)
            client?.setHostToken(host, "", "")
        }
        loadHosts()
        message = UiMessage("Token for $host removed", UiMessage.Kind.INFO)
    }

    private suspend fun loadHosts() {
        hosts = withContext(io) { hostTokens.list() }.map { it.host to it.username }
    }

    /**
     * A Client with the GitHub [token] and every stored host token. A host
     * token Go refuses (or that cannot be read) is skipped and reported; the
     * GitHub token never depends on them.
     */
    private suspend fun newClient(token: String): VaultClient {
        val c = withContext(io) { clientFactory(token) }
        applyStored(c)
        return c
    }

    /**
     * What Go keeps in memory only, set again on EVERY new Client (start, a new GitHub token, the foreground token
     * reload): host tokens, per-repo tokens, SSH deploy keys and the app family.
     */
    private suspend fun applyStored(c: VaultClient) {
        applyHostTokens(c)
        applyRepoTokens(c)
        applySshKeys(c)
        runCatching { withContext(io) { c.setAppFamily(appFamily, appBuild) } }
    }

    private suspend fun applyHostTokens(c: VaultClient) {
        val stored = try {
            withContext(io) { hostTokens.list() }
        } catch (e: HardwareUnavailable) {
            throw e
        } catch (e: Exception) {
            message = UiMessage("The stored tokens for other git hosts could not be read: add them again", UiMessage.Kind.ERROR)
            emptyList()
        }
        val applied = stored.filter { t ->
            try {
                withContext(io) { c.setHostToken(t.host, t.username, t.token) }
                true
            } catch (e: Exception) {
                message = UiMessage("The stored token for ${t.host} was not used: ${e.message}", UiMessage.Kind.ERROR)
                false
            }
        }
        hosts = applied.map { it.host to it.username }
    }

    /** Every stored repo token; one Go refuses (or that cannot be read) is skipped and reported, the others still apply. */
    private suspend fun applyRepoTokens(c: VaultClient) {
        val stored = try {
            withContext(io) { repoTokens.list() }
        } catch (e: HardwareUnavailable) {
            throw e
        } catch (e: Exception) {
            message = UiMessage("The stored repo tokens could not be read: add them again", UiMessage.Kind.ERROR)
            emptyList()
        }
        val applied = stored.filter { t ->
            try {
                withContext(io) { c.setRepoToken(t.url, t.username, t.token) }
                true
            } catch (e: Exception) {
                message = UiMessage("The stored token for ${t.url} was not used: ${e.message}", UiMessage.Kind.ERROR)
                false
            }
        }
        repoTokenUsers = applied.associate { it.url to it.username }
    }

    /**
     * Settings > Token for one repo (https repos only): Go checks the token first, then it is stored
     * (StrongBox-encrypted) for [url] only. [username] "" = the host's default. Replaces an earlier token.
     */
    fun saveRepoToken(url: String, username: String, token: String) = launchOp {
        val c = requireClient()
        val t = RepoToken(url, username.trim(), token.trim())
        withContext(io) {
            c.setRepoToken(t.url, t.username, t.token)
            try {
                repoTokens.save(t)
            } catch (e: Exception) {
                // not stored: the running Client must not keep it either (it would be gone after a restart)
                runCatching { c.setRepoToken(t.url, "", "") }
                throw e
            }
        }
        repoTokenUsers = repoTokenUsers + (t.url to t.username)
        message = UiMessage("Token for ${t.url} saved. Sync uses it.", UiMessage.Kind.INFO)
    }

    /** Settings: forget [url]'s own token (on this phone and in the running Client); the host token is used again. */
    fun removeRepoToken(url: String) = launchOp {
        dropRepoToken(url)
        message = UiMessage("Token for $url removed", UiMessage.Kind.INFO)
    }

    /** Only an https repo can have its own token (Go refuses SSH URLs): Settings lists these only. */
    fun isHttpsRepo(url: String): Boolean = url.startsWith("https://")

    private suspend fun dropRepoToken(url: String) {
        withContext(io) {
            repoTokens.remove(url)
            client?.setRepoToken(url, "", "")
        }
        repoTokenUsers = repoTokenUsers - url
    }

    /** The repo screen's Sync, also offered in the header of the screens below it (no fingerprint). */
    fun sync(repoId: String) = launchOp(repoId) {
        try {
            val summary = withContext(io) { requireClient().syncWithSummary(repoId) }
            noteSummary(repoId, summary)
            message = UiMessage(naming.syncMessage(summary), UiMessage.Kind.INFO)
        } finally {
            takeNotices()
            refreshAfterGit(repoId)
        }
    }

    /** The repo screen's Push, also in the header below it while [unpushedCount] is not 0. */
    fun push(repoId: String) = launchOp(repoId) {
        withContext(io) { requireClient().push(repoId, "pqvolt mobile: update from ${deviceName.ifBlank { "phone" }}") }
        unpushed.remove(repoId)
        message = UiMessage("Pushed", UiMessage.Kind.INFO)
        takeNotices()
        refreshAfterGit(repoId)
    }

    /** After Sync/Push: the repo state, plus the lower screen the user is on (its list may have changed). */
    private suspend fun refreshAfterGit(repoId: String) {
        loadRepo(repoId)
        val s = screen
        if (s !is Screen.Repo && repoOf(s) == repoId) load(s)
    }

    private fun noteSummary(repoId: String, summary: String) {
        val n = try { JSONObject(summary).optInt("local_unpushed", -1) } catch (e: Exception) { -1 }
        if (n >= 0) unpushed[repoId] = n
    }

    /** A local edit happened in [repoId]: Push has something to publish. */
    private fun markUnpushed(repoId: String) {
        unpushed[repoId] = UNPUSHED_UNKNOWN
    }

    /** The conflict way out: drop local edits, keep the remote. Confirmed in the UI first. */
    fun discardLocal(repoId: String) = launchOp(repoId) {
        withContext(io) { requireClient().discardLocal(repoId) }
        unpushed.remove(repoId)
        unlocked = unlocked.filterTo(mutableSetOf()) { it.repoId != repoId } // Go dropped the repo's keys
        message = UiMessage("Local changes discarded", UiMessage.Kind.INFO)
        reloadCurrent()
    }

    /** The rewrite review dialog: shown while set. */
    var pendingRewrite by mutableStateOf<Pair<String, RewriteInfo>?>(null); private set

    /** Loads what the rewrite would drop and opens the review dialog. */
    fun reviewRewrite(repoId: String) = launchOp(repoId) {
        val info = withContext(io) { RewriteInfo.parse(requireClient().rewriteStatus(repoId)) }
        if (info.rewritten) {
            pendingRewrite = repoId to info
        } else {
            message = UiMessage("The remote history is no longer rewritten. Sync again.", UiMessage.Kind.INFO)
        }
    }

    /** Confirmed in the dialog: follow the rewritten history (local changes not pushed are discarded). */
    fun acceptRewrite() {
        val (repoId, info) = pendingRewrite ?: return
        pendingRewrite = null
        launchOp(repoId) {
            withContext(io) { requireClient().acceptRewrite(repoId, info.remote) }
            unpushed.remove(repoId)
            unlocked = unlocked.filterTo(mutableSetOf()) { it.repoId != repoId } // Go dropped the repo's keys
            message = UiMessage("Now following the rewritten history of ${info.branch}", UiMessage.Kind.INFO)
            reloadCurrent()
        }
    }

    fun cancelRewrite() {
        pendingRewrite = null
    }

    /** Join screen: null when [name] is usable, else the reason (Go's ValidateMachineName). */
    fun nameError(name: String): String? = naming.nameError(name)

    /** Join screen: the machine ID [name] gives on this phone (Go MachineID). */
    fun previewMachineId(name: String): String? =
        fingerprint?.takeIf { nameError(name) == null }?.let { naming.machineId(name, it) }

    /**
     * Joins this phone. [name] given (Join screen): the machine ID is
     * Go MachineID(name, fingerprint). [name] null (Redo / Re-join): the ID this
     * phone already has in the repo, so a re-join never creates a second identity.
     * The ID is stored before Join pushes; the sealed blob is stored before
     * anything else afterwards; only then is the grant hint shown.
     */
    fun join(repoId: String, name: String? = null) = launchOp(repoId) {
        val gen = stops
        val c = requireClient()
        val id = if (name == null) {
            requireNotNull(machineId ?: withContext(io) { ids.load(repoId) }) { "no machine ID for this repo yet: use Join" }
        } else {
            nameError(name)?.let { throw IllegalArgumentException(it) }
            naming.machineId(name, requireNotNull(fingerprint) { "not ready yet" })
        }
        withContext(io) { ids.save(repoId, id) }
        machineId = id
        val blob = withContext(io) { c.join(repoId, id, deviceName, device) }
        withContext(io) { blobs.save(repoId, blob) } // always persisted, even if the user left meanwhile
        if (stops != gen || repoOf(screen) != repoId) return@launchOp
        val orgVault = repos.firstOrNull { it.id == repoId }?.kind != "project"
        grantHint = "pqvolt machine grant $id " + (if (orgVault) "-p <project> " else "") + "-e <environment>"
        if (screen != Screen.Join(repoId)) stack.add(Screen.Join(repoId))
        loadRepo(repoId)
    }

    // --- secrets --------------------------------------------------------------

    fun reveal(s: Screen.Secret) = launchOp(s.repoId) {
        val key = requireNotNull(s.key)
        // An unverified secret (signed vault) is never decrypted or shown.
        unverifiedProblem(key)?.let {
            message = UiMessage(it, UiMessage.Kind.UNVERIFIED, s.repoId)
            return@launchOp
        }
        val gen = stops
        // rc2: Reveal refuses typed (pqvolt:) values, so what the secret is comes first (one unlock for both).
        val r = withUnlock(s.repoId, s.project, s.env) { c ->
            val types = SecretEntry.parseList(c.listSecretTypes(s.repoId, s.project, s.env))
            val e = types.firstOrNull { it.key == key }
            // A plain secret, or one that did not decrypt or verify (Reveal says why): Reveal. Typed: never as text.
            if (e == null || e.isPlain || e.type.isEmpty()) TypedReveal(types, c.reveal(s.repoId, s.project, s.env, key)) else TypedReveal(types, null)
        }
        if (stops != gen || screen != s) return@launchOp // the value must not appear later
        if (r.value != null) {
            revealed = r.value
            return@launchOp
        }
        adoptTypes(EnvRef(s.repoId, s.project, s.env), r.types)
        if (typeOf(key)?.isUnknown == true) message = UiMessage(UNSUPPORTED_TYPE, UiMessage.Kind.ERROR, s.repoId)
    }

    /** [value] null: the secret is typed (its screen shows it by type). */
    private class TypedReveal(val types: List<SecretEntry>, val value: String?)

    fun hide() {
        dropSecrets()
    }

    /**
     * Edit: the revealed value for the "New value" draft (null when nothing is
     * revealed: the button is shown only while it is). The draft it fills is
     * dropped together with the value ([editDrops]).
     */
    fun edit(): String? {
        val v = revealed ?: return null
        val k = (screen as? Screen.Secret)?.key
        if (k != null && unverifiedProblem(k) != null) return null
        editFilled = true
        return v
    }

    /** Put in the local clone (Push publishes it). */
    /** [onSaved] runs only on success (the screen clears its draft then; a failed save keeps it). */
    fun save(s: Screen.Secret, key: String, value: String, onSaved: () -> Unit = {}) = launchOp(s.repoId) {
        val gen = stops
        withUnlock(s.repoId, s.project, s.env) { it.put(s.repoId, s.project, s.env, key, value) }
        dropSecrets()
        markUnpushed(s.repoId)
        message = UiMessage("Saved $key locally, not pushed yet", UiMessage.Kind.INFO, pushRepo = s.repoId)
        if (stops != gen || screen != s) return@launchOp
        onSaved()
        if (s.key == null) {
            stack[stack.lastIndex] = s.copy(key = key)
        }
    }

    fun delete(s: Screen.Secret) = launchOp(s.repoId) {
        val key = requireNotNull(s.key)
        val gen = stops
        withUnlock(s.repoId, s.project, s.env) { it.delete(s.repoId, s.project, s.env, key) }
        if (stops == gen && screen == s) back()
        markUnpushed(s.repoId)
        message = UiMessage("Deleted $key locally, not pushed yet", UiMessage.Kind.INFO, pushRepo = s.repoId)
    }

    fun grant(s: Screen.Grant, machine: String) = grantWith(s, machine, null, "")

    /**
     * [allowVouch] null: Go Grant (unsigned vaults, as before); else Go GrantSigned (true only after the vouch dialog),
     * with the machine [code] the user confirmed (review 25.4).
     */
    private fun grantWith(s: Screen.Grant, machine: String, allowVouch: Boolean?, code: String) = launchOp(s.repoId) {
        withUnlock(s.repoId, s.project, s.env) {
            if (allowVouch == null) it.grant(s.repoId, s.project, s.env, machine)
            else it.grantSigned(s.repoId, s.project, s.env, machine, allowVouch, code)
        }
        markUnpushed(s.repoId)
        message = UiMessage("Granted $machine on ${s.env} locally, not pushed yet", UiMessage.Kind.INFO, pushRepo = s.repoId)
        if (screen == s) loadAccess(s)
    }

    // --- approving a machine (25.3: machine QR / machine code) ------------------

    /** Tap on a grantable machine: opens its approval (the code is compared before Grant). */
    fun startApprove(machine: String) {
        val row = access.firstOrNull { it.id == machine && it.canGrant } ?: return
        message = null
        approval = Approval(row.id, row.code)
    }

    fun cancelApprove() {
        approval = null
    }

    /** "Approve by scan": the camera reads the device's machine QR; [machine] null = any pending machine. */
    fun approveByScan(machine: String? = approval?.machineId) {
        message = null
        approveTarget = machine
        machineScanning = true
    }

    fun cancelMachineScan() {
        machineScanning = false
    }

    /**
     * A decoded machine QR (the scan seam). Parsed by Go ParseMachineLink only; the
     * scanned ID is looked up in the pulled access list and the codes compared. A match
     * offers Grant; a different code (or another machine than the one being approved) is a
     * MISMATCH that never offers Grant. Nothing is granted here.
     */
    fun onMachineScanned(text: String) {
        machineScanning = false
        val target = approveTarget
        approveTarget = null
        val scanned = try {
            naming.parseMachineLink(text)
        } catch (e: Exception) {
            message = UiMessage("Not a pqvolt machine QR: " + (e.message ?: "unreadable"), UiMessage.Kind.ERROR)
            return
        }
        if (target != null && scanned.id != target) {
            val code = access.firstOrNull { it.id == target }?.code.orEmpty()
            approval = Approval(target, code, Approval.Result.MISMATCH,
                "The scanned QR is machine ${scanned.id}, not $target. Do not grant $target on the strength of this scan.")
            return
        }
        val row = access.firstOrNull { it.id == scanned.id }
        when {
            row == null -> message = UiMessage(
                "Machine ${scanned.id} is not in this repo's machine list. Sync, or let that device join first.", UiMessage.Kind.ERROR)
            row.id == machineId -> message = UiMessage("That is this phone's own machine QR.", UiMessage.Kind.ERROR)
            row.hasAccess -> message = UiMessage("${row.id} already has access to this environment.", UiMessage.Kind.INFO)
            !row.canGrant -> message = UiMessage("${row.id} cannot be granted: ${row.reason.ifEmpty { "refused" }}", UiMessage.Kind.ERROR)
            row.code.isEmpty() || row.code != scanned.code -> approval = Approval(row.id, row.code, Approval.Result.MISMATCH,
                "The codes differ: the vault's record for ${row.id} is not the device you scanned. Do not grant it; " +
                    "someone may have changed the record. Ask that device to join again, or remove the record.")
            else -> approval = Approval(row.id, row.code, Approval.Result.MATCH)
        }
    }

    /** Grant from the approval dialog: after a matching scan, or the by-eye "Codes match". Never after a mismatch. */
    fun confirmApprove(s: Screen.Grant) {
        val a = approval ?: return
        if (a.result == Approval.Result.MISMATCH || a.code.isEmpty()) return
        approval = null
        // Review 25.4 D-N3: the listed record must still have the code the user compared.
        if (access.firstOrNull { it.id == a.machineId }?.code != a.code) {
            message = UiMessage(VouchText.codeChanged(a.machineId), UiMessage.Kind.ERROR, s.repoId)
            return
        }
        val status = access.firstOrNull { it.id == a.machineId }?.memberStatus.orEmpty()
        if (status == "not-member") {
            // Signed vault: this grant would vouch for the machine: ask first.
            launchOp(s.repoId) {
                val info = GrantInfo.parse(withContext(io) { requireClient().grantInfo(s.repoId, a.machineId) })
                // The code the user confirmed must still be the record's (review 25.4 C-M2 / D-N3).
                if (info.code != a.code) throw IllegalStateException(VouchText.codeChanged(a.machineId))
                if (screen == s) {
                    pendingVouch = VouchRequest(s, info, VouchRequest.Kind.GRANT, a.code, scanned = a.result == Approval.Result.MATCH)
                }
            }
            return
        }
        // Signed vault: a member or pending member, never a vouch; unsigned: Grant as before.
        grantWith(s, a.machineId, if (status.isEmpty()) null else false, a.code)
    }

    // --- signed vaults: vouch (25.4) ------------------------------------------------

    /** "Vouch" on a pending machine: its fingerprints first (no unlock yet). */
    fun startVouch(s: Screen.Grant, machine: String) = launchOp(s.repoId) {
        message = null
        val info = GrantInfo.parse(withContext(io) { requireClient().grantInfo(s.repoId, machine) })
        if (screen == s) pendingVouch = VouchRequest(s, info, VouchRequest.Kind.VOUCH, info.code)
    }

    fun cancelVouch() {
        pendingVouch = null
    }

    /**
     * Confirmed: grant with the vouch (allowVouch true: the only call that passes it), or vouch for a pending
     * machine. Local until Push; unlocks the environment (fingerprint) only when it is locked.
     */
    fun confirmVouch() {
        val v = pendingVouch ?: return
        if (v.code.isEmpty()) return
        pendingVouch = null
        when (v.kind) {
            VouchRequest.Kind.GRANT -> grantWith(v.screen, v.info.id, true, v.code)
            VouchRequest.Kind.VOUCH -> launchOp(v.screen.repoId) {
                val s = v.screen
                withUnlock(s.repoId, s.project, s.env) { it.vouch(s.repoId, v.info.id, v.code) }
                markUnpushed(s.repoId)
                message = UiMessage(VouchText.vouched(v.info.id), UiMessage.Kind.INFO, pushRepo = s.repoId)
                if (screen == s) loadAccess(s)
            }
        }
    }

    /**
     * This phone's machine QR (Go OwnMachine): the code from the phone's own keys, which
     * needs the ML-KEM seed unsealed (one fingerprint). Not joined: says so.
     */
    private suspend fun loadOwnMachine(s: Screen.MachineQr) {
        val c = requireClient()
        val id = withContext(io) { ids.load(s.repoId) }
        val blob = withContext(io) { blobs.load(s.repoId) }
        if (id == null || blob == null) {
            if (screen == s) message = UiMessage("This phone has not joined this repo yet: Join it first", UiMessage.Kind.ERROR)
            return
        }
        val gen = stops
        val own = OwnMachine.parse(withContext(io) { c.ownMachine(s.repoId, id, device, blob) })
        if (stops == gen && screen == s) ownMachine = own
    }

    /** Explicit "re-wrap as v2" for a machine whose wrap is v1 (Go Rewrap; needs the env unlocked, like Grant). */
    fun rewrap(s: Screen.Grant, machine: String) = launchOp(s.repoId) {
        withUnlock(s.repoId, s.project, s.env) { it.rewrap(s.repoId, s.project, s.env, machine) }
        markUnpushed(s.repoId)
        message = UiMessage("Re-wrapped $machine as hybrid v2 on ${s.env} locally, not pushed yet", UiMessage.Kind.INFO, pushRepo = s.repoId)
        if (screen == s) loadAccess(s)
    }

    /**
     * Revokes [machines]' access to the env (Go Revoke; one fingerprint via the
     * automatic unlock), then pushes. A refusal shows Go's message and nothing
     * is pushed; a failed push keeps the change local and offers Push now
     * (a conflict keeps its Discard way out instead).
     */
    fun revoke(s: Screen.Grant, machines: List<String>, rotate: Boolean) = launchOp(s.repoId) {
        if (machines.isEmpty()) return@launchOp
        val ids = JSONArray(machines).toString()
        withUnlock(s.repoId, s.project, s.env) { it.revoke(s.repoId, s.project, s.env, ids, rotate) }
        val what = "Revoked ${machines.joinToString(", ")} from ${s.env}" +
            if (rotate) " and rotated its key" else " without rotating (rotation pending)"
        try {
            withContext(io) { requireClient().push(s.repoId, "pqvolt mobile: revoke ${machines.joinToString(" ")} from ${s.project}/${s.env}") }
            unpushed.remove(s.repoId)
            message = UiMessage("$what; pushed", UiMessage.Kind.INFO)
        } catch (e: Exception) {
            markUnpushed(s.repoId)
            val m = classify(e, s.repoId, machineId ?: "<machine-id>")
            message = if (m.kind == UiMessage.Kind.CONFLICT) m else m.copy(text = "$what locally, push failed: ${m.text}", pushRepo = s.repoId)
        }
        if (screen == s) {
            loadAccess(s)
            loadPending(s, s.repoId, s.project, s.env)
        }
    }

    private suspend fun loadPending(s: Screen, repoId: String, project: String, env: String) {
        val json = withContext(io) { requireClient().rotationPending(repoId, project, env) }
        val o = org.json.JSONObject(json)
        val ids = if (!o.optBoolean("pending")) emptyList() else o.optJSONArray("removed")?.let { a ->
            List(a.length()) { a.getJSONObject(it).optString("machine_id") }.filter { it.isNotEmpty() }
        }.orEmpty()
        if (screen == s) rotationPending = ids
    }

    private suspend fun loadAccess(s: Screen.Grant) {
        val list = parseAccess(withContext(io) { requireClient().listAccess(s.repoId, s.project, s.env) })
        if (screen == s) access = list
    }

    /** Runs [op]; if the environment is locked, unlocks it (fingerprint) and retries once. */
    private suspend fun <T> withUnlock(repoId: String, project: String, env: String, op: (VaultClient) -> T): T {
        val c = requireClient()
        val ref = EnvRef(repoId, project, env)
        val gen = stops
        var sawLocked = false
        val result = try {
            withContext(io) { unlockingOp(c, repoId, project, env, op) { sawLocked = true } }
        } catch (e: Exception) {
            if (sawLocked) unlocked = unlocked - ref
            throw e
        }
        // Stopped meanwhile: onStop locked (or is locking) the Client, never show Unlocked.
        if (stops == gen) unlocked = unlocked + ref
        return result
    }

    private suspend fun <T> unlockingOp(c: VaultClient, repoId: String, project: String, env: String, op: (VaultClient) -> T, onLocked: () -> Unit): T {
        return run {
            try {
                op(c)
            } catch (e: Exception) {
                if (e.message?.contains(VaultClient.LOCKED) != true) throw e
                onLocked()
                val blob = blobs.load(repoId)
                    ?: throw IllegalStateException("this phone has not joined this repo yet: Join it first")
                val id = ids.load(repoId) ?: machineIdFor(repoId, parseMachines(c.listMachines(repoId)))
                    ?: throw IllegalStateException("this phone has not joined this repo yet: Join it first")
                c.unlock(repoId, project, env, id, device, blob)
                op(c)
            }
        }
    }

    // --- 25.3 app gaps: new project / environment, rotate, remove machine, .env ---

    /** New project: the name it is saved as (Go's rule), or null with [projectNameError]. */
    fun projectNameFor(raw: String): String? = runCatching { naming.projectName(raw) }.getOrNull()

    fun projectNameError(raw: String): String? =
        runCatching { naming.projectName(raw) }.exceptionOrNull()?.let { it.message ?: "invalid project name" }

    /** New environment: null when [name] is usable, else Go's reason. */
    fun envNameError(name: String): String? = naming.envNameError(name)

    /** Pushes right after a change made here; a failed push keeps it local with Push now. */
    private suspend fun pushNow(repoId: String, what: String, commit: String) {
        try {
            withContext(io) { requireClient().push(repoId, "pqvolt mobile: $commit") }
            unpushed.remove(repoId)
            message = UiMessage("$what; pushed", UiMessage.Kind.INFO)
        } catch (e: Exception) {
            markUnpushed(repoId)
            val m = classify(e, repoId, machineId ?: "<machine-id>")
            message = if (m.kind == UiMessage.Kind.CONFLICT) m else m.copy(text = "$what locally, push failed: ${m.text}", pushRepo = repoId)
        }
    }

    /**
     * Creates [project]/[env] (a new project of an org vault, or a new environment; project "" in a
     * project vault): one fingerprint checks this phone's record against its own keys, then a new key
     * is wrapped for this phone only and kept unlocked. Pushed at once (another device creating the
     * same name meanwhile would otherwise end up with a second key), then its key list opens.
     * [project] must already be [projectNameFor]'s form.
     */
    fun createEnvironment(repoId: String, project: String, env: String) = launchOp(repoId) {
        naming.envNameError(env)?.let { throw IllegalArgumentException(it) }
        val id = withContext(io) { ids.load(repoId) }
        val blob = withContext(io) { blobs.load(repoId) }
        if (id == null || blob == null) throw IllegalStateException("this phone has not joined this repo yet: Join it first")
        val gen = stops
        withContext(io) { requireClient().createEnvironment(repoId, project, env, id, device, blob) }
        val ref = EnvRef(repoId, project, env)
        if (stops == gen) unlocked = unlocked + ref
        val title = if (project.isEmpty()) env else "$project/$env"
        if (repoOf(screen) == repoId) open(Screen.Keys(repoId, project, env))
        pushNow(repoId, "Created $title with a new key for this phone only", "create $title")
    }

    /** Rotates the env's key (one fingerprint if locked; clears rotation pending), then pushes. */
    fun rotate(repoId: String, project: String, env: String) = launchOp(repoId) {
        withUnlock(repoId, project, env) { it.rotate(repoId, project, env) }
        val title = if (project.isEmpty()) env else "$project/$env"
        val s = screen
        if (repoOf(s) == repoId) loadPending(s, repoId, project, env)
        pushNow(repoId, "Rotated the key of $title", "rotate $title")
    }

    /** Machines screen: opens the Remove machine confirmation with Go's plan (no unlock). */
    fun startRemoveMachine(s: Screen.Machines, machine: String) = launchOp(s.repoId) {
        val self = withContext(io) { ids.load(s.repoId) }.orEmpty()
        val plan = RemovalPlan.parse(withContext(io) { requireClient().removeMachinePlan(s.repoId, machine, self) })
        if (screen == s) removalPlan = plan
    }

    fun cancelRemoveMachine() {
        removalPlan = null
    }

    /**
     * Removes the planned machine (record + every wrap), rotating each affected key once (one
     * fingerprint for the environments not unlocked yet) or recording rotation pending (one fingerprint:
     * Go unseals this phone's keys to check its own record, review 25.4 D-M1), then pushes.
     */
    fun confirmRemoveMachine(s: Screen.Machines, rotate: Boolean) {
        val plan = removalPlan ?: return
        removalPlan = null
        launchOp(s.repoId) {
            val id = withContext(io) { ids.load(s.repoId) }
            val blob = withContext(io) { blobs.load(s.repoId) }
            if (id == null || blob == null) throw IllegalStateException("this phone has not joined this repo yet: Join it first")
            val gen = stops
            withContext(io) { requireClient().removeMachine(s.repoId, plan.machineId, id, rotate, device, blob) }
            if (rotate && stops == gen) unlocked = unlocked + plan.refs.map { EnvRef(s.repoId, it.first, it.second) }
            val what = "Removed ${plan.machineId}" + when {
                plan.envs.isEmpty() -> ""
                rotate -> " and rotated the key of ${plan.envs.joinToString(", ")}"
                else -> " without rotating (rotation pending)"
            }
            if (screen == s) machines = parseMachines(withContext(io) { requireClient().listMachines(s.repoId) })
            pushNow(s.repoId, what, "remove machine ${plan.machineId}" + if (rotate && plan.envs.isNotEmpty()) " (keys rotated)" else "")
        }
    }

    /** Import .env: Go's parse of [text] (key names only; no unlock). Errors name line numbers, never text. */
    fun previewDotEnv(s: Screen.ImportDotEnv, text: String) = launchOp(s.repoId) {
        dotenvPreview = null
        val p = DotEnvPreview.parse(withContext(io) { requireClient().previewDotEnv(s.repoId, s.project, s.env, text) })
        if (screen == s) dotenvPreview = p
    }

    /** Typing again invalidates the check. */
    fun clearDotEnvPreview() {
        dotenvPreview = null
    }

    /** Encrypts every KEY=VALUE of [text] locally (one fingerprint if locked), back to the key list. */
    fun importDotEnv(s: Screen.ImportDotEnv, text: String, count: Int) = launchOp(s.repoId) {
        val gen = stops
        withUnlock(s.repoId, s.project, s.env) { it.importDotEnv(s.repoId, s.project, s.env, text) }
        markUnpushed(s.repoId)
        if (stops == gen && screen == s) back()
        val title = if (s.project.isEmpty()) s.env else "${s.project}/${s.env}"
        message = UiMessage("Imported $count secret(s) into $title locally, not pushed yet", UiMessage.Kind.INFO, pushRepo = s.repoId)
    }

    /**
     * Copy as .env: every secret of the env (one fingerprint if locked) handed to [copy] (the UI's
     * SecretClipboard: sensitive clip, cleared after 60 s). Never kept in state or shown.
     */
    fun copyDotEnv(s: Screen.Keys, copy: (String) -> Unit) = launchOp(s.repoId) {
        val gen = stops
        val export = withUnlock(s.repoId, s.project, s.env) { it.exportDotEnvWithNote(s.repoId, s.project, s.env) }
        if (stops != gen || screen != s) return@launchOp // stopped or left meanwhile: nothing reaches the clipboard
        copy(export.text)
        val title = if (s.project.isEmpty()) s.env else "${s.project}/${s.env}"
        // rc2 F1: OTP entries, icon packs and files are never in the text; the note says what was skipped.
        val count = (keys.size - export.skipped).coerceAtLeast(0)
        message = UiMessage(
            "Copied $count secret(s) of $title as .env. The clipboard clears in 60 s." +
                if (export.note.isNotEmpty()) " Skipped: ${export.note.removePrefix("skipped ")}." else "",
            UiMessage.Kind.INFO,
        )
    }

    // --- rc2: typed secrets (OTP, icon packs, files), icons, branches ---------------------------------------------------

    /** What each secret of the environment [typesFor] is (ListSecretTypes); empty while locked or not asked yet. */
    var secretTypes by mutableStateOf<List<SecretEntry>>(emptyList()); private set
    private var typesFor: EnvRef? = null
    /** The environment's own icon packs (ListIconPacks, source vault) by secret name. */
    var vaultPacks by mutableStateOf<List<IconPackInfo>>(emptyList()); private set
    /** Current OTP codes by secret name, with the moment each ends; refreshed by [tickOtp]. */
    val otp = mutableStateMapOf<String, OtpState>()
    /** Why an OTP entry has no code (its own error text), by secret name. Never a seed. */
    val otpErrors = mutableStateMapOf<String, String>()
    /** The row icons (OTPIconFor) by secret name. */
    val otpIcons = mutableStateMapOf<String, OtpIcon>()
    /** The clock the countdown ring reads (epoch ms), updated by every [tickOtp]. */
    var nowMs by mutableLongStateOf(clock()); private set

    /** The screen's environment, for the screens that work on one. */
    private fun envOf(s: Screen): EnvRef? = when (s) {
        is Screen.Keys -> EnvRef(s.repoId, s.project, s.env)
        is Screen.Secret -> EnvRef(s.repoId, s.project, s.env)
        is Screen.AddOtp -> EnvRef(s.repoId, s.project, s.env)
        is Screen.ImportOtp -> EnvRef(s.repoId, s.project, s.env)
        is Screen.OtpQr -> EnvRef(s.repoId, s.project, s.env)
        is Screen.ChangeIcon -> EnvRef(s.repoId, s.project, s.env)
        else -> null
    }

    fun typeOf(key: String): SecretEntry? = secretTypes.firstOrNull { it.key == key }

    /** Another environment's types never show on this one. */
    private fun syncTyped() {
        if (envOf(screen) != typesFor) dropTyped()
    }

    private fun dropTyped() {
        secretTypes = emptyList()
        vaultPacks = emptyList()
        typesFor = null
        otp.clear()
        otpErrors.clear()
        otpIcons.clear()
    }

    /** Keys screen "Unlock": the one fingerprint, then the environment's entries by type. */
    fun unlockEnv(s: Screen.Keys) = launchOp(s.repoId) {
        val ref = EnvRef(s.repoId, s.project, s.env)
        val types = withUnlock(s.repoId, s.project, s.env) { SecretEntry.parseList(it.listSecretTypes(s.repoId, s.project, s.env)) }
        if (screen == s) adoptTypes(ref, types)
    }

    /** The types of an environment this session unlocked; a Go "locked" answer (key dropped meanwhile) forgets the unlock. */
    private suspend fun refreshTypes(ref: EnvRef) {
        val types = try {
            SecretEntry.parseList(withContext(io) { requireClient().listSecretTypes(ref.repoId, ref.project, ref.env) })
        } catch (e: Exception) {
            if (e.message?.contains(VaultClient.LOCKED) == true) {
                unlocked = unlocked - ref
                return
            }
            throw e
        }
        if (envOf(screen) == ref) adoptTypes(ref, types)
    }

    /** Keeps [types] for [ref] and loads what the rows draw: icons of the OTP entries and the environment's packs. */
    private suspend fun adoptTypes(ref: EnvRef, types: List<SecretEntry>) {
        if (typesFor != ref) {
            otp.clear()
            otpErrors.clear()
            otpIcons.clear()
        }
        typesFor = ref
        secretTypes = types
        val c = requireClient()
        val names = types.map { it.key }.toSet()
        otp.keys.filter { it !in names }.forEach { otp.remove(it) }
        otpIcons.keys.filter { it !in names }.forEach { otpIcons.remove(it) }
        vaultPacks = if (types.any { it.isIconPack && it.error.isEmpty() }) {
            runCatching { IconPackInfo.parseList(withContext(io) { c.listIconPacks(ref.repoId, ref.project, ref.env) }).filter { it.isVault } }
                .getOrDefault(emptyList())
        } else emptyList()
        for (e in types.filter { it.isOtp && it.error.isEmpty() }) {
            runCatching { withContext(io) { c.otpIconFor(ref.repoId, ref.project, ref.env, e.key, ICON_ROW_PX) } }
                .onSuccess { otpIcons[e.key] = it }
        }
        if (envOf(screen) != ref) return
        tickOtp()
    }

    /** True while an OTP entry of the open environment is listed (the screens run [tickOtp] once a second then). */
    val hasOtp: Boolean get() = typesFor in unlocked && secretTypes.any { it.isOtp && it.error.isEmpty() }

    /**
     * Once a second while an OTP row is on screen: moves the clock, and asks Go for a new code only when the code
     * of that entry has ended (OTPCode, at the second the period changes). No seed ever passes here.
     */
    suspend fun tickOtp() {
        val now = clock()
        nowMs = now
        val ref = typesFor ?: return
        if (ref !in unlocked) return
        val c = client ?: return
        for (e in secretTypes.filter { it.isOtp && it.error.isEmpty() }) {
            val cur = otp[e.key]
            if (cur != null && now < cur.expiresAtMs) continue
            try {
                val entry = withContext(io) { c.otpCode(ref.repoId, ref.project, ref.env, e.key, now / 1000) }
                otp[e.key] = OtpState(entry, (now / 1000 + entry.secondsLeft) * 1000)
                otpErrors.remove(e.key)
            } catch (ex: Exception) {
                if (ex is kotlin.coroutines.cancellation.CancellationException) throw ex
                if (ex.message?.contains(VaultClient.LOCKED) == true) unlocked = unlocked - ref
                otp.remove(e.key)
                otpErrors[e.key] = ex.message?.takeIf { it.isNotBlank() } ?: "no code"
            }
        }
    }

    // --- OTP: reveal seed, show as QR -------------------------------------------------------------------------------

    /** The OTP seed (base32) as an explicit Reveal: the same unlock, the same 30 s display as a secret value. */
    fun revealSeed(s: Screen.Secret) = launchOp(s.repoId) {
        val key = requireNotNull(s.key)
        val gen = stops
        val seed = withUnlock(s.repoId, s.project, s.env) { it.revealOtpSeed(s.repoId, s.project, s.env, key) }
        if (stops == gen && screen == s) revealed = seed
    }

    /** Reveal the full stored link (otpauth://, with icon and image parts): same unlock, same 30 s display as the seed. */
    fun revealLink(s: Screen.Secret) = launchOp(s.repoId) {
        val key = requireNotNull(s.key)
        val gen = stops
        val uri = withUnlock(s.repoId, s.project, s.env) { it.revealOtpUri(s.repoId, s.project, s.env, key) }
        if (stops == gen && screen == s) revealed = uri
    }

    /** "Show as QR": the otpauth:// link of the entry (holds the seed), dropped with the screen and on every stop. */
    var otpQrUri by mutableStateOf<String?>(null); private set

    private suspend fun loadOtpQr(s: Screen.OtpQr) {
        val gen = stops
        val uri = withUnlock(s.repoId, s.project, s.env) { it.otpShareUri(s.repoId, s.project, s.env, s.key) }
        if (stops == gen && screen == s) otpQrUri = uri
    }

    // --- OTP: add by scan / paste ---------------------------------------------------------------------------------------

    /** The camera scans an OTP QR (otpauth:// for Add, otpauth-migration:// for Import). */
    var otpScanning by mutableStateOf(false); private set
    private var otpScanTarget = OtpScanTarget.ADD
    /** The decoded text of the last OTP scan for the screen to take (it holds a seed): see [takeScannedOtp]. */
    var scannedOtp by mutableStateOf<String?>(null); private set

    fun startOtpScan(target: OtpScanTarget) {
        message = null
        otpScanTarget = target
        otpScanning = true
    }

    fun cancelOtpScan() {
        otpScanning = false
    }

    /** The scanned text (nothing is parsed or stored here); the screen shows it in its secret field. */
    fun onOtpScanned(text: String) {
        otpScanning = false
        scannedOtp = text
    }

    fun takeScannedOtp(): String? = scannedOtp.also { scannedOtp = null }

    /** What the pasted or scanned link would store (no seed, no unlock): shown for confirmation before Add. */
    var otpPreview by mutableStateOf<OtpUriPreview?>(null); private set

    fun previewOtp(uri: String) = launchOp {
        otpPreview = null
        val p = OtpUriPreview.parse(withContext(io) { requireClient().previewOtpUri(uri.trim()) })
        otpPreview = p
    }

    fun clearOtpPreview() {
        otpPreview = null
    }

    /** The default secret name for a previewed entry: OTP_ + its name in capitals (Go checks the final name). */
    fun suggestOtpKey(p: OtpUriPreview): String = otpKeyFor(p.name.ifEmpty { p.issuer.ifEmpty { p.account } })

    /** Add after the confirmation: stored locally (one fingerprint if locked). [replace]: overwrite an entry of that name. */
    fun addOtp(s: Screen.AddOtp, key: String, uri: String, replace: Boolean) = launchOp(s.repoId) {
        val gen = stops
        withUnlock(s.repoId, s.project, s.env) { it.addOtp(s.repoId, s.project, s.env, key, uri.trim(), replace) }
        markUnpushed(s.repoId)
        if (stops == gen && screen == s) back()
        message = UiMessage("Added OTP entry $key locally, not pushed yet", UiMessage.Kind.INFO, pushRepo = s.repoId)
    }

    // --- OTP: import ---------------------------------------------------------------------------------------------------------

    var otpImportPreview by mutableStateOf<OtpImportPreview?>(null); private set
    var otpImportResult by mutableStateOf<OtpImportResult?>(null); private set

    fun previewOtpImport(text: String, prefix: String) = launchOp {
        otpImportPreview = null
        otpImportResult = null
        otpImportPreview = OtpImportPreview.parse(withContext(io) { requireClient().previewOtpImport(text, prefix.trim()) })
    }

    fun clearOtpImportPreview() {
        otpImportPreview = null
    }

    fun importOtp(s: Screen.ImportOtp, text: String, prefix: String) = launchOp(s.repoId) {
        val gen = stops
        val r = OtpImportResult.parse(withUnlock(s.repoId, s.project, s.env) { it.importOtp(s.repoId, s.project, s.env, text, prefix.trim()) })
        markUnpushed(s.repoId)
        if (stops == gen && screen == s) {
            otpImportPreview = null
            otpImportResult = r
        }
        message = UiMessage(r.summary, UiMessage.Kind.INFO, pushRepo = s.repoId)
    }

    // --- OTP: export ----------------------------------------------------------------------------------------------------------

    /** The environments of the export screen's project, with the checked ones (all start checked). */
    var exportEnvs by mutableStateOf<List<String>>(emptyList()); private set
    var otpExportPreview by mutableStateOf<OtpExport?>(null); private set
    /** The confirmed export with its "1 of N" links (seeds): dropped with the screen and on every stop. */
    var otpExportCodes by mutableStateOf<OtpExport?>(null); private set

    private suspend fun loadOtpExportEnvs(s: Screen.OtpExport) {
        val list = strings(withContext(io) { requireClient().listEnvs(s.repoId, s.project) })
        if (screen == s) exportEnvs = list
    }

    /**
     * Step 1 of Export OTP codes: unlocks every chosen environment (one fingerprint each when locked: Go skips an
     * environment that is not unlocked), then asks Go what the export would hold (no seed) for the confirmation.
     */
    fun previewOtpExport(s: Screen.OtpExport, environments: List<String>) = launchOp(s.repoId) {
        if (environments.isEmpty()) throw IllegalArgumentException("pick at least one environment")
        otpExportPreview = null
        otpExportCodes = null
        for (env in environments) {
            withUnlock(s.repoId, s.project, env) { it.listSecretTypes(s.repoId, s.project, env) }
        }
        val p = OtpExport.parse(withContext(io) { requireClient().previewOtpExport(s.repoId, s.project, JSONArray(environments).toString()) })
        if (screen == s) otpExportPreview = p
    }

    fun cancelOtpExport() {
        otpExportPreview = null
    }

    /** Step 2, after the user confirmed the preview: the QR links ("1 of N"). */
    fun confirmOtpExport(s: Screen.OtpExport, environments: List<String>) = launchOp(s.repoId) {
        val gen = stops
        val x = OtpExport.parse(withContext(io) { requireClient().exportOtp(s.repoId, s.project, JSONArray(environments).toString()) })
        if (stops == gen && screen == s) {
            otpExportPreview = null
            otpExportCodes = x
        }
    }

    /** Done with the codes: they leave the screen. */
    fun closeOtpExport() {
        otpExportCodes = null
    }

    // --- icons (IC4/IC5) -------------------------------------------------------------------------------------------------

    /** Change icon: the packs the environment can use (its own, then this phone's). */
    var iconPacks by mutableStateOf<List<IconPackInfo>>(emptyList()); private set
    /** The icons of the pack the Change icon sheet opened ([packIconsFor]). */
    var packIcons by mutableStateOf<List<PackIcon>>(emptyList()); private set
    var packIconsFor by mutableStateOf<IconPackInfo?>(null); private set

    private suspend fun loadIconPacks(s: Screen.ChangeIcon) {
        val list = IconPackInfo.parseList(withUnlock(s.repoId, s.project, s.env) { it.listIconPacks(s.repoId, s.project, s.env) })
        if (screen == s) {
            iconPacks = list
            packIcons = emptyList()
            packIconsFor = null
        }
    }

    fun openPack(s: Screen.ChangeIcon, pack: IconPackInfo) = launchOp(s.repoId) {
        val list = PackIcon.parseList(withUnlock(s.repoId, s.project, s.env) { it.iconPackIcons(s.repoId, s.project, s.env, pack.uuid) })
        if (screen == s) {
            packIcons = list
            packIconsFor = pack
        }
    }

    fun closePack() {
        packIcons = emptyList()
        packIconsFor = null
    }

    /** One picker thumbnail (PNG); null = draw the letter. Never prompts: only what the unlocked environment can give. */
    suspend fun iconThumb(s: Screen.ChangeIcon, ref: String): ByteArray? =
        runCatching { withContext(io) { requireClient().iconPng(s.repoId, s.project, s.env, ref, ICON_GRID_PX) } }.getOrNull()?.takeIf { it.isNotEmpty() }

    /** Picks an icon of a pack ([ref] "<uuid>/<file>"). */
    fun pickIcon(s: Screen.ChangeIcon, ref: String) = launchOp(s.repoId) { setIcon(s, ref, null, "Icon changed") }

    /**
     * Own image: [makePng] reads the picked picture and scales it to a small PNG (at most 128 px, off the main thread);
     * Go checks the size again. A picture that cannot be used is an error message, nothing is stored.
     */
    fun useOwnImage(s: Screen.ChangeIcon, makePng: () -> ByteArray) = launchOp(s.repoId) {
        val png = withContext(io) { makePng() }
        setIcon(s, "", png, "Own image set as the icon")
    }

    /** Back to the default icon (issuer, then the first letter). */
    fun resetIcon(s: Screen.ChangeIcon) = launchOp(s.repoId) { setIcon(s, "", null, "Icon reset") }

    private suspend fun setIcon(s: Screen.ChangeIcon, icon: String, png: ByteArray?, done: String) {
        withUnlock(s.repoId, s.project, s.env) { it.setOtpIcon(s.repoId, s.project, s.env, s.key, icon, png) }
        markUnpushed(s.repoId)
        val ref = EnvRef(s.repoId, s.project, s.env)
        runCatching { withContext(io) { requireClient().otpIconFor(s.repoId, s.project, s.env, s.key, ICON_ROW_PX) } }
            .onSuccess { if (typesFor == ref) otpIcons[s.key] = it }
        if (screen == s) back()
        message = UiMessage("$done locally, not pushed yet", UiMessage.Kind.INFO, pushRepo = s.repoId)
    }

    /** The environment's pack as the picker line "Icon pack: name, N icons" ("" when unknown yet). */
    fun packLineFor(key: String): String =
        vaultPacks.firstOrNull { it.key == key }?.line ?: typeOf(key)?.let { dev.vanlid.pqvolt.vault.packLine(it.label.ifEmpty { key }, 0) }.orEmpty()

    /**
     * Add icon pack (ZIP from Files, at most [MAX_PACK_BYTES]): stored as secret [key]; [replace] overwrites that name.
     * [readZip] reads the picked file (off the main thread).
     */
    fun addIconPackFrom(s: Screen.Keys, key: String, replace: Boolean, readZip: () -> ByteArray) = launchOp(s.repoId) {
        val zip = withContext(io) { readZip() }
        val gen = stops
        val p = IconPackInfo.parse(withUnlock(s.repoId, s.project, s.env) { it.addIconPack(s.repoId, s.project, s.env, key, zip, replace) })
        markUnpushed(s.repoId)
        if (stops == gen && screen == s) reloadCurrent() // the new secret joins the key list
        message = UiMessage("Added ${p.line} as $key locally, not pushed yet", UiMessage.Kind.INFO, pushRepo = s.repoId)
    }

    /** Replace the pack stored as [Screen.Secret.key] with another ZIP ([readZip] reads the picked file, off the main thread). */
    fun replaceIconPackFrom(s: Screen.Secret, readZip: () -> ByteArray) = launchOp(s.repoId) {
        val key = requireNotNull(s.key)
        val zip = withContext(io) { readZip() }
        val gen = stops
        val p = IconPackInfo.parse(withUnlock(s.repoId, s.project, s.env) { it.addIconPack(s.repoId, s.project, s.env, key, zip, true) })
        markUnpushed(s.repoId)
        if (stops == gen && screen == s) refreshTypes(EnvRef(s.repoId, s.project, s.env))
        message = UiMessage("Replaced $key: ${p.line}. Locally, not pushed yet", UiMessage.Kind.INFO, pushRepo = s.repoId)
    }

    fun removeIconPack(s: Screen.Secret) = launchOp(s.repoId) {
        val key = requireNotNull(s.key)
        val gen = stops
        withUnlock(s.repoId, s.project, s.env) { it.removeIconPack(s.repoId, s.project, s.env, key) }
        markUnpushed(s.repoId)
        if (stops == gen && screen == s) back()
        message = UiMessage("Removed icon pack $key locally, not pushed yet", UiMessage.Kind.INFO, pushRepo = s.repoId)
    }

    // --- device icon packs (Settings > Icon packs) ---------------------------------------------------------------

    var devicePacks by mutableStateOf<List<IconPackInfo>>(emptyList()); private set

    private suspend fun loadDevicePacks() {
        val list = IconPackInfo.parseList(withContext(io) { requireClient().listDeviceIconPacks() })
        if (screen == Screen.Settings) devicePacks = list
    }

    /** Settings > Icon packs > Import: a ZIP kept on this phone (at most 20 MB, same or newer version replaces). */
    fun importDevicePackFrom(readZip: () -> ByteArray) = launchOp {
        val zip = withContext(io) { readZip() }
        val p = IconPackInfo.parse(withContext(io) { requireClient().importDeviceIconPack(zip) })
        loadDevicePacks()
        message = UiMessage("Imported ${p.line} on this phone", UiMessage.Kind.INFO)
    }

    fun removeDevicePack(uuid: String) = launchOp {
        withContext(io) { requireClient().removeDeviceIconPack(uuid) }
        loadDevicePacks()
        message = UiMessage("Icon pack removed from this phone", UiMessage.Kind.INFO)
    }

    // --- files (F1) and pack export ---------------------------------------------------------------------------------

    /** "File: name, size" of the open file secret (FileSecretInfo); null until loaded. */
    var fileInfo by mutableStateOf<FileInfo?>(null); private set

    private suspend fun loadFileInfo(s: Screen.Secret, ref: EnvRef) {
        val key = s.key ?: return
        if (typeOf(key)?.isFile != true) return
        val info = FileInfo.parse(withContext(io) { requireClient().fileSecretInfo(ref.repoId, ref.project, ref.env, key) })
        if (screen == s) fileInfo = info
    }

    /**
     * Save to Files (and the pack's Export): the bytes of a file secret or an icon pack ZIP go to [write] (the UI's
     * Storage Access Framework stream) and are zeroed afterwards. Nothing is decoded before the user asks, and
     * the same unlock as Reveal comes first. [what] names the result in the message.
     */
    fun saveBytes(s: Screen.Secret, what: String, write: (ByteArray) -> Unit) = launchOp(s.repoId) {
        val key = requireNotNull(s.key)
        val gen = stops
        val bytes = withUnlock(s.repoId, s.project, s.env) { it.secretBytes(s.repoId, s.project, s.env, key) }
        try {
            if (stops != gen) return@launchOp // stopped meanwhile: nothing is written
            withContext(io) { write(bytes) }
        } finally {
            bytes.fill(0)
        }
        message = UiMessage("Saved $what", UiMessage.Kind.INFO)
    }

    // --- branches (AP1/AP2) ---------------------------------------------------------------------------------------

    /** A typed repo URL with several branches: the picker is shown while set. */
    var pendingBranch by mutableStateOf<BranchChoice?>(null); private set
    /** The open project vault's branches (ListBranches); null for org vaults and while loading. */
    var branches by mutableStateOf<BranchList?>(null); private set

    // --- 25.3 disk space ------------------------------------------------------------------------------------------

    /** What a typed GitHub repo URL would take: [estimate] -1 = unknown, [free] null = unreadable. */
    data class AddSpace(val url: String, val estimate: Long, val free: Long?, val minFree: Long) {
        /** The add will be refused: Go keeps [minFree] free (plus the estimate when known). */
        val tooLittle: Boolean get() = free != null && free < minFree + estimate.coerceAtLeast(0)
    }

    /** The add form's size line for the typed URL; null = nothing to show. */
    var addSpace by mutableStateOf<AddSpace?>(null); private set
    private var addSpaceJob: Job? = null

    /** The add form's URL is being typed: the old size line goes until [estimateAdd] runs for the new text. */
    fun clearAddSpace() {
        addSpaceJob?.cancel()
        addSpace = null
    }

    /**
     * The add form's URL changed (the screen calls this after a short pause in typing): for an https github.com repo
     * (or owner/repo) the estimate and the free space are read off the main thread. Never busy, never an error:
     * Add stays usable, and the add itself refuses when space is short.
     */
    fun estimateAdd(url: String) {
        clearAddSpace()
        val typed = url.trim()
        val info = runCatching { naming.repoUrlInfo(typed) }.getOrNull()
        val c = client
        if (typed.isEmpty() || info == null || !info.github || info.ssh || c == null) return
        addSpaceJob = scope.launch {
            val estimate = runCatching { withContext(io) { c.estimateRepoSize(info.url) } }.getOrDefault(-1L)
            val free = runCatching { withContext(io) { c.freeSpace() } }.getOrNull()
            if (estimate < 0 && free == null) return@launch
            addSpace = AddSpace(info.url, estimate, free, c.minFreeBytes)
        }
    }

    /** The open repo's clone size on this device (after open, sync and push); null = not read or unreadable. */
    var repoSize by mutableStateOf<Pair<String, Long>?>(null); private set

    private suspend fun loadBranches(repoId: String) {
        val kind = repos.firstOrNull { it.id == repoId }?.kind
        if (kind != "project") return
        val b = runCatching { BranchList.parse(withContext(io) { requireClient().listBranches(repoId) }) }.getOrNull()
        if (repoOf(screen) == repoId) branches = b
    }

    /**
     * Repo screen > Switch branch (project vaults): Go refuses with local changes not pushed; otherwise the clone moves
     * to [branch] and syncs with the history check. That sync's error ("history rewritten": Review rewrite) comes with the
     * clone already on the branch, so the lists are reloaded either way. The repo's unlocked keys are dropped by Go.
     */
    fun switchBranch(repoId: String, branch: String) = launchOp(repoId) {
        try {
            withContext(io) { requireClient().switchBranch(repoId, branch) }
            message = UiMessage("Now on branch $branch", UiMessage.Kind.INFO)
        } finally {
            unlocked = unlocked.filterTo(mutableSetOf()) { it.repoId != repoId }
            unpushed.remove(repoId)
            loadRepos()
            loadBranches(repoId)
            if (repoOf(screen) == repoId) loadRepo(repoId)
        }
    }

    // --- settings / lifecycle ----------------------------------------------

    /** Stores the token (StrongBox-encrypted) and recreates the Client with it. */
    fun saveToken(token: String) = launchOp {
        val t = token.trim()
        storeToken(t)
        message = UiMessage(if (t.isEmpty()) "Token removed" else "Token saved", UiMessage.Kind.INFO)
        loadRepos()
    }

    private suspend fun storeToken(t: String) {
        withContext(io) { if (t.isEmpty()) tokens.clear() else tokens.save(t) }
        useToken(t)
        hasToken = t.isNotEmpty()
    }

    /** A new Client with [t] (nothing stored): every key is locked first. */
    private suspend fun useToken(t: String) {
        unlocked = emptySet()
        withContext(io) { client?.lock() }
        client = newClient(t)
    }

    // --- Show QR (the same link as `pqvolt mobile link`) --------------------------

    /** Whether [repoId] has a QR: GitHub repos only (the link format is GitHub-only). */
    fun canShowQr(repoId: String): Boolean {
        val url = repos.firstOrNull { it.id == repoId }?.url ?: return false
        return runCatching { naming.repoLink(url, null) }.isSuccess
    }

    private fun repoLinkFor(repoId: String, token: String?): String {
        val url = repos.firstOrNull { it.id == repoId }?.url
            ?: throw IllegalStateException("unknown repo $repoId")
        // Review 25.4 D-L1: without a vault status (still loading, or it failed: e.g. the vault ID no longer
        // matches) no code is drawn, never one silently without the vault ID.
        val status = vaultStatus ?: throw IllegalStateException(
            vaultStatusError?.let { "The vault could not be checked, so no QR code is shown: $it" } ?: "Checking the vault…")
        // Signed vault (25.4): the link carries the vault ID this phone pinned, so the scanning device pins it
        // too (never an ID this phone has not trusted).
        val st = status.takeIf { it.signed }
        if (st != null && !st.pinned) {
            throw IllegalStateException("Confirm this vault's ID first (tap its vault line on the repo screen): the QR code carries it.")
        }
        return naming.repoLink(url, token, st?.vaultId)
    }

    /**
     * The "Include this device's token" switch. On: after a fresh fingerprint
     * (the token cannot otherwise be read out of the app) the GitHub token
     * stored on this phone goes into the QR (Go BuildLink checks it); without
     * a stored token, on cancel or failure the switch stays off and says why.
     * On lasts for this screen visit only. Off: repo only again.
     */
    fun includeTokenInQr(on: Boolean) {
        val s = screen as? Screen.RepoQr ?: return
        if (!on) {
            qrIncludeToken = false
            showRepoOnlyQr(s.repoId)
            return
        }
        launchOp(s.repoId) {
            val gen = stops
            val token = withContext(io) { tokens.load() }
            if (token.isNullOrEmpty()) {
                message = UiMessage("No GitHub token is stored on this phone: set one in Settings first", UiMessage.Kind.ERROR)
                return@launchOp
            }
            try {
                withContext(io) { device.confirmUser("Show this phone's GitHub token in a QR code") }
            } catch (e: Exception) {
                if (e is HardwareUnavailable) throw e
                val kind = (e as? dev.vanlid.pqvolt.hw.BiometricFailure)?.kind
                message = if (kind == dev.vanlid.pqvolt.hw.BiometricFailure.Kind.CANCELLED) {
                    UiMessage("Fingerprint cancelled. The QR code stays without the token.", UiMessage.Kind.INFO)
                } else {
                    UiMessage("Fingerprint: " + (e.message ?: "failed").removePrefix("biometric:").trim() +
                        ". The QR code stays without the token.", UiMessage.Kind.BIOMETRIC)
                }
                return@launchOp
            }
            val link = repoLinkFor(s.repoId, token)
            // Stopped or navigated away meanwhile: never show the token later.
            if (stops != gen || screen != s) return@launchOp
            qrLink = link
            qrIncludeToken = true
        }
    }

    /** Back to the repo-only QR (stop): the token never stays on screen in the background. */
    private fun dropQrToken() {
        if (!qrIncludeToken) return
        qrIncludeToken = false
        val s = screen as? Screen.RepoQr
        if (s != null) showRepoOnlyQr(s.repoId) else qrLink = null
    }

    /** The repo-only code of [repoId], or [qrError] saying why there is none. */
    private fun showRepoOnlyQr(repoId: String) {
        val r = runCatching { repoLinkFor(repoId, null) }
        qrLink = r.getOrNull()
        qrError = r.exceptionOrNull()?.let { it.message ?: it.javaClass.simpleName }
    }

    // --- QR onboarding ------------------------------------------------------------

    fun startScan() {
        message = null
        pendingLink = null
        scanning = true
    }

    fun cancelScan() {
        scanning = false
    }

    /**
     * A decoded QR text. Parsed by Go ParseLink only; anything else is refused
     * with Go's message (which never contains the token) and changes no state.
     * A valid link only becomes [pendingLink]: nothing is stored until [confirmLink].
     */
    fun onScanned(text: String) {
        scanning = false
        pendingLink = try {
            naming.parseLink(text)
        } catch (e: Exception) {
            message = UiMessage("Not a pqvolt link: " + (e.message ?: "unreadable"), UiMessage.Kind.ERROR)
            null
        }
    }

    fun dismissLink() {
        pendingLink = null
    }

    /**
     * The user confirmed [pendingLink]: add the repo, with the link's token (if any) in the Client; the token is
     * stored only once the add succeeded. A failed add (e.g. the QR's vault ID does not match) puts the Client back
     * on the stored token (review 25.4 D-L2).
     */
    fun confirmLink() {
        val link = pendingLink ?: return
        pendingLink = null
        launchOp {
            link.token?.let { useToken(it) }
            val c = requireClient()
            // A QR with a vault ID: Go pins it after checking the clone is that vault (no dialog).
            val id = try {
                withContext(io) { c.addRepo(link.repo, link.vaultId) }
            } catch (e: Exception) {
                if (link.token != null) {
                    // The stored token was never touched: back to it.
                    val stored = runCatching { withContext(io) { tokens.load() } }.getOrNull()
                    runCatching { useToken(stored.orEmpty()) }
                }
                throw e
            }
            link.token?.let { t ->
                withContext(io) { tokens.save(t) }
                hasToken = true
            }
            if (link.vaultId != null) {
                val st = VaultStatus.parse(withContext(io) { c.vaultStatus(id) })
                message = UiMessage("Signed vault ${st.short} added." + (if (link.hasToken) " Token saved." else ""), UiMessage.Kind.INFO)
                loadRepos()
                return@launchOp
            }
            message = UiMessage(
                "Added ${link.repo}" + (if (link.hasToken) "; token saved" else ""),
                UiMessage.Kind.INFO,
            )
            loadRepos()
            askTrustIfSigned(id)
        }
    }

    // --- signed vaults: trust (25.4) ------------------------------------------------

    /** After an add without a QR vault ID: a signed vault this phone has not pinned opens the trust dialog. */
    private suspend fun askTrustIfSigned(repoId: String) {
        val st = VaultStatus.parse(withContext(io) { requireClient().vaultStatus(repoId) })
        signedKnown[repoId] = st.signed
        if (st.signed && !st.pinned) pendingTrust = PendingTrust(repoId, st)
    }

    /** Whether [repoId] is a signed vault (cached from its last VaultStatus, else loaded). */
    private suspend fun isSigned(repoId: String): Boolean = signedKnown[repoId]
        ?: VaultStatus.parse(withContext(io) { requireClient().vaultStatus(repoId) }).signed.also { signedKnown[repoId] = it }

    /** The open repo's signed-vault state (errors kept for the vault line; nothing is pinned). */
    private suspend fun loadVaultStatus(repoId: String) {
        val r = runCatching { VaultStatus.parse(withContext(io) { requireClient().vaultStatus(repoId) }) }
        // Review 25.4 D-L7: a failed status forgets the cached signed/unsigned answer, so the next key list asks
        // again (and fails closed) instead of listing a now-signed vault without its Unverified markers.
        r.getOrNull()?.let { signedKnown[repoId] = it.signed } ?: signedKnown.remove(repoId)
        if (repoOf(screen) != repoId) return
        vaultStatus = r.getOrNull()
        vaultStatusError = r.exceptionOrNull()?.let { it.message ?: it.javaClass.simpleName }
    }

    /**
     * "Review vault ID" (banner) / the vault line: the dialog with the vault ID and members. Pinned: read-only
     * info; else it asks (first contact, or "switched" when the vault was switched to signed elsewhere).
     */
    fun reviewVaultId(repoId: String) = launchOp(repoId) {
        val st = VaultStatus.parse(withContext(io) { requireClient().vaultStatus(repoId) })
        signedKnown[repoId] = st.signed
        if (repoOf(screen) == repoId) vaultStatus = st
        if (!st.signed) {
            message = UiMessage("$repoId is not a signed vault.", UiMessage.Kind.INFO)
            return@launchOp
        }
        pendingTrust = PendingTrust(repoId, st, readOnly = st.pinned)
    }

    /**
     * "Trust this vault": pins the vault ID the dialog showed (Go refuses another one), with this phone's
     * machine ID (a pending phone then publishes its signing key), then reloads the repo.
     */
    fun trustVault() {
        val t = pendingTrust ?: return
        if (t.readOnly) return
        pendingTrust = null
        launchOp(t.repoId) {
            val id = withContext(io) { ids.load(t.repoId) }.orEmpty()
            withContext(io) { requireClient().trustVault(t.repoId, t.status.vaultId, id) }
            if (repoOf(screen) == t.repoId) {
                val summary = withContext(io) { requireClient().syncWithSummary(t.repoId) }
                noteSummary(t.repoId, summary)
                loadVaultStatus(t.repoId)
                reloadCurrent()
            }
            message = UiMessage("Trusted signed vault ${t.status.short}.", UiMessage.Kind.INFO)
        }
    }

    /** Cancel / Close: nothing is pinned; a banner stays as it was. */
    fun cancelTrust() {
        pendingTrust = null
    }

    /** "Forget trust for this vault" (confirmed): Go forgets the pinned ID; the next use asks again. */
    /**
     * Remove repo (V15, confirmed): Go forgets the repo on this phone; then this phone's identity for it goes too
     * (machine ID, sealed blob, and the sealing key unless another repo uses the same machine ID). The device key
     * stays (every repo uses it). Nothing is pushed: the machine record stays in the vault.
     */
    fun removeRepo(repoId: String) = launchOp(repoId) {
        val c = requireClient()
        val mid = withContext(io) { ids.load(repoId) }
        val url = repos.firstOrNull { it.id == repoId }?.url
        withContext(io) { c.removeRepo(repoId) }
        if (url != null) dropSshKey(url) // an SSH repo's deploy key goes with it
        val others = repos.map { it.id }.filter { it != repoId }
        withContext(io) {
            blobs.remove(repoId)
            ids.remove(repoId)
            if (mid != null && others.none { ids.load(it) == mid }) device.deleteSealer(mid)
        }
        // rc2: and an https repo's own token (Go's RemoveRepo already cleared its copy); a failed delete is reported
        if (url != null && isHttpsRepo(url)) dropRepoToken(url)
        leave()
        stack.clear()
        stack.add(Screen.Repos)
        machineId = null
        loadRepos()
        message = UiMessage(
            "Removed $repoId from this phone." +
                (mid?.let { " Its machine record stays in the vault: on a computer run pqvolt machine rm $it" } ?: ""),
            UiMessage.Kind.INFO,
        )
    }

    fun forgetTrust(repoId: String) {
        pendingTrust = null
        launchOp(repoId) {
            withContext(io) { requireClient().forgetTrust(repoId) }
            unlocked = unlocked.filterTo(mutableSetOf()) { it.repoId != repoId }
            dropSecrets()
            loadVaultStatus(repoId)
            message = UiMessage("Forgot the vault ID of $repoId. The app shows it again and asks before using the vault.", UiMessage.Kind.INFO)
        }
    }

    /**
     * Activity started (foreground again). The token is read once in [start]; if that
     * read failed (e.g. a StrongBox error) the app would run without a token until it
     * is killed. Read it again and recreate the client if it is there now. Same as
     * iOS `AppModel.reloadTokenIfMissing`.
     */
    fun onStart() {
        appLock.onStart()
        if (client != null) scope.launch { takeNotices() }
        val old = client ?: return // start() still running, or it failed
        if (hasToken) return
        scope.launch {
            val token = try {
                withContext(io) { tokens.load() }
            } catch (e: Exception) {
                return@launch // still not readable: try again next time
            }
            if (token.isNullOrEmpty()) return@launch
            val fresh = try {
                withContext(io) { clientFactory(token) }
            } catch (e: Exception) {
                return@launch
            }
            unlocked = emptySet()
            dropSecrets()
            runCatching { applyStored(fresh) }
            client = fresh
            withContext(io) { old.lock() }
            hasToken = true
            if (message?.text == TOKEN_UNREADABLE) message = null
        }
    }

    /** Activity stopped (background, screen off): zero master keys, drop shown values. */
    fun onStop() {
        appLock.onStop()
        dropSecrets()
        dropTyped()
        dropQrToken()
        cancelSsh()
        hostKeyReview = null
        // Review 25.4 D-N5 / D-N6: the .env check of a dropped text, and a scanned link (it may hold a token).
        dotenvPreview = null
        pendingLink = null
        unlocked = emptySet()
        stops++
        val c = client ?: return
        scope.launch(io) { c.lock() }
    }

    /** A short note in the banner (e.g. a code was copied). */
    fun showInfo(text: String) {
        message = UiMessage(text, UiMessage.Kind.INFO)
    }

    fun dismissMessage() {
        message = null
    }

    private fun dropSecrets() {
        revealed = null
        // rc2: what holds an OTP seed leaves with the shown values.
        otpQrUri = null
        otpExportCodes = null
        scannedOtp = null
        if (editFilled) {
            editFilled = false
            editDrops++
        }
    }

    private suspend fun reloadCurrent() {
        when (val s = screen) {
            is Screen.Repo -> loadRepo(s.repoId)
            else -> load(s)
        }
    }

    // --- plumbing --------------------------------------------------------------

    private fun requireClient(): VaultClient = client ?: throw IllegalStateException("not ready yet")

    private fun repoOf(s: Screen): String? = when (s) {
        is Screen.Repo -> s.repoId
        is Screen.Envs -> s.repoId
        is Screen.Keys -> s.repoId
        is Screen.Secret -> s.repoId
        is Screen.Join -> s.repoId
        is Screen.Grant -> s.repoId
        is Screen.RepoQr -> s.repoId
        is Screen.MachineQr -> s.repoId
        is Screen.Machines -> s.repoId
        is Screen.ImportDotEnv -> s.repoId
        is Screen.AddOtp -> s.repoId
        is Screen.ImportOtp -> s.repoId
        is Screen.OtpQr -> s.repoId
        is Screen.OtpExport -> s.repoId
        is Screen.ChangeIcon -> s.repoId
        Screen.Repos, Screen.Settings, Screen.License, Screen.IconCatalog -> null
    }

    private fun launchOp(repoId: String? = null, op: suspend () -> Unit) {
        scope.launch {
            activeOps++
            try {
                op()
            } catch (e: HardwareUnavailable) {
                fatal = e.message ?: "StrongBox is not available"
            } catch (e: Exception) {
                val m = classify(e, repoId, machineId ?: "<machine-id>")
                message = m
                // K2: a changed host key stops the sync and opens the review screen at once.
                if (m.kind == UiMessage.Kind.HOST_KEY_CHANGED && repoId != null) runCatching { openHostKeyReview(repoId) }
            } finally {
                activeOps--
            }
        }
    }

    companion object {
        /** [unpushedCount] after a local edit: some change waits for Push, how many is unknown. */
        const val UNPUSHED_UNKNOWN = -1

        /** Row icon size (px) asked of Go, the picker's grid size, and the largest icon pack ZIP (Go checks both again). */
        const val ICON_ROW_PX = 96
        const val ICON_GRID_PX = 64
        const val MAX_PACK_BYTES = 10 * 1024 * 1024
        const val MAX_DEVICE_PACK_BYTES = 20 * 1024 * 1024

        /** OTP_ plus [name] in capitals with every other character an underscore ("GitHub: me" -> OTP_GITHUB_ME). */
        fun otpKeyFor(name: String): String {
            val body = name.uppercase().map { if (it in 'A'..'Z' || it in '0'..'9') it else '_' }.joinToString("")
                .replace(Regex("_+"), "_").trim('_')
            return "OTP_" + body.ifEmpty { "ENTRY" }
        }

        /** AP1: shown after a repo without commits was added (Go started it). */
        /** The repo name an SSH URL ends in ("git@host:o/r.git" -> "r"), for the deploy key's comment. */
        fun sshRepoName(url: String): String = url.trimEnd('/').substringAfterLast('/').substringAfterLast(':').removeSuffix(".git")

        /** Go's errHostKeyChanged text: a sync or push stopped because the server presented another host key. */
        const val HOST_KEY_CHANGED = "SSH host key changed"
        /** Go's errHostKeyNotInList prefix: a first connect to a listed host with a key the signed list does not have. */
        const val HOST_KEY_NOT_IN_LIST = "SSH host key not in the signed list"

        const val REPO_STARTED = "This repository had no commits, so pqvolt started it: one empty first commit, pushed to the branch."
        const val UNSUPPORTED_TYPE = "This is a value of a newer pqvolt type that this app cannot show: update pqvolt."

        const val TOKEN_UNREADABLE = "The stored GitHub token could not be read: set it again in Settings"

        /** Maps a Go/Kotlin error to what the UI shows. Messages never carry secret values. */
        fun classify(e: Throwable, repoId: String?, machineId: String): UiMessage {
            val text = e.message?.takeIf { it.isNotBlank() } ?: e.javaClass.simpleName
            return when {
                text.contains("biometric:") ->
                    UiMessage("Fingerprint: " + text.substringAfter("biometric:").trim() + ". Nothing was unlocked.", UiMessage.Kind.BIOMETRIC)
                // Review 25.4: a link in the clone or a changed layout of a pinned vault.
                VaultClient.isRepoBroken(text) -> UiMessage("$text\n\n${VaultClient.REPO_BROKEN_HINT}", UiMessage.Kind.ERROR, repoId)
                // Signed vaults, before the conflict check: never Discard local changes.
                VaultClient.isNotTrusted(text) ->
                    UiMessage(text, if (repoId != null) UiMessage.Kind.NOT_TRUSTED else UiMessage.Kind.UNVERIFIED, repoId)
                text.contains(HOST_KEY_CHANGED) -> UiMessage(text.substring(text.indexOf(HOST_KEY_CHANGED)), UiMessage.Kind.HOST_KEY_CHANGED, repoId)
                text.contains(HOST_KEY_NOT_IN_LIST) && repoId != null ->
                    UiMessage(text.substring(text.indexOf(HOST_KEY_NOT_IN_LIST)), UiMessage.Kind.HOST_KEY_CHANGED, repoId)
                VaultClient.isSignedVault(text) -> UiMessage(text, UiMessage.Kind.UNVERIFIED, repoId)
                // Before the conflict check: a rewrite must never offer Discard local changes.
                text.contains(VaultClient.REWRITTEN) ->
                    UiMessage(text.substring(text.indexOf(VaultClient.REWRITTEN)), UiMessage.Kind.REWRITTEN, repoId)
                text.contains(VaultClient.CONFLICT) ->
                    UiMessage(text.substring(text.indexOf(VaultClient.CONFLICT)), UiMessage.Kind.CONFLICT, repoId)
                text.contains("join this phone again") || text.contains("does not match this phone's sealing key") ||
                    text.contains("already joined and was granted") ->
                    UiMessage("$text\n\nOn another machine run: pqvolt machine rm $machineId\nthen Join again here.", UiMessage.Kind.ERROR)
                else -> UiMessage(text, UiMessage.Kind.ERROR)
            }
        }

        fun strings(json: String): List<String> {
            val a = JSONArray(json)
            return List(a.length()) { a.getString(it) }
        }

        fun parseAccess(json: String): List<AccessInfo> {
            val a = JSONArray(json)
            return List(a.length()) {
                a.getJSONObject(it).run {
                    AccessInfo(
                        getString("id"), optString("hostname"), optString("key_type"), optBoolean("has_access"),
                        optString("wrap_scheme"), optBoolean("can_grant"), optBoolean("can_rewrap"), optString("reason"),
                        optString("classical_alg"), optBoolean("has_pq"), optString("code"), optString("member_status"), tags(),
                    )
                }
            }
        }

        fun parseMachines(json: String): List<MachineInfo> {
            val a = JSONArray(json)
            return List(a.length()) {
                a.getJSONObject(it).run {
                    MachineInfo(
                        getString("id"), optString("hostname"), optString("key_type"), optBoolean("has_pq"),
                        optString("status"), optString("problem"), tags(),
                    )
                }
            }
        }
    }
}
