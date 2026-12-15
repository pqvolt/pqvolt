package dev.vanlid.pqvolt.vault

import mobile.Client
import mobile.Mobile

/**
 * The UI's view of the gomobile [Client] (pkg/mobile), so screens can be
 * tested with a fake. Every call may block (network, git, the biometric prompt
 * inside [unlock]/[join]): call them off the main thread only. Errors are
 * exceptions whose message is the Go error text (never a secret value).
 */
interface VaultClient {
    /**
     * Adds (clones) a repo. [vaultId] (from a QR link, 25.4): Go checks the clone is that signed vault
     * and pins it (AddRepoWithVault); null = AddRepo.
     */
    fun addRepo(url: String, vaultId: String? = null): String
    /**
     * The token Go sends to the git host [host] (not github.com: that is the
     * Client's GitHub token); [username] "" = the host's default, [token] ""
     * removes it. In memory only: set again for every new Client.
     */
    fun setHostToken(host: String, username: String, token: String)
    /**
     * rc2: the token Go sends for ONE https repo ([repo] = the URL ListRepos returns), before the host token;
     * [username] "" = the host's default, [token] "" removes it. Go refuses SSH URLs. In memory only: set again
     * for every new Client.
     */
    fun setRepoToken(repo: String, username: String, token: String)
    /** Whether [repo] has a token in this Client (never the value). */
    fun hasRepoToken(repo: String): Boolean
    fun listRepos(): String
    fun listProjects(repoId: String): String
    fun listEnvs(repoId: String, project: String): String
    fun listKeys(repoId: String, project: String, environment: String): String
    fun reveal(repoId: String, project: String, environment: String, key: String): String
    fun put(repoId: String, project: String, environment: String, key: String, value: String)
    fun delete(repoId: String, project: String, environment: String, key: String)
    fun listMachines(repoId: String): String
    fun join(repoId: String, machineId: String, hostname: String, device: Device): ByteArray
    fun unlock(repoId: String, project: String, environment: String, machineId: String, device: Device, sealedBlob: ByteArray)
    fun grant(repoId: String, project: String, environment: String, machineId: String)
    /**
     * This phone's own machine QR for [repoId] (Go OwnMachine): the machine code from the
     * device's own keys (unseals the ML-KEM seed: biometric prompt). JSON
     * {"id","code","link","in_vault","vault_code"}; parse it with [OwnMachine.parse].
     */
    fun ownMachine(repoId: String, machineId: String, device: Device, sealedBlob: ByteArray): String
    /** Sync (unchanged semantics and errors) returning pkg/mobile's summary JSON; render it with [Naming.syncMessage]. */
    fun syncWithSummary(repoId: String): String
    /** Per machine: access to project/environment, wrap scheme, can_grant/can_rewrap/reason (Go order). No Unlock needed. */
    fun listAccess(repoId: String, project: String, environment: String): String
    /** Replaces machineId's v1 wrap with a hybrid v2 wrap locally (needs Unlock); Push publishes it. */
    fun rewrap(repoId: String, project: String, environment: String, machineId: String)
    /**
     * Removes the machines' access to one environment locally (needs Unlock). rotate=true rotates its key once
     * (and clears rotation-pending); rotate=false records rotation-pending. Push publishes it.
     */
    fun revoke(repoId: String, project: String, environment: String, machineIdsJson: String, rotate: Boolean)
    /** {"pending":bool,"removed":[{"machine_id","removed_at","removed_by"}]}; needs no Unlock. */
    fun rotationPending(repoId: String, project: String, environment: String): String
    /**
     * New project / environment (25.3, the CLI's first `push -p -e`): after a sync, checks this phone's
     * record against its own keys (unseals the ML-KEM seed: fingerprint), then makes a new master key
     * wrapped for this phone only and keeps it unlocked. Local until Push.
     */
    fun createEnvironment(repoId: String, project: String, environment: String, machineId: String, device: Device, sealedBlob: ByteArray)
    /** Rotates the environment's key (needs Unlock; clears rotation-pending). Local until Push. */
    fun rotate(repoId: String, project: String, environment: String)
    /** Go RemoveMachinePlan JSON; parse with [RemovalPlan.parse]. No Unlock. */
    fun removeMachinePlan(repoId: String, machineId: String, selfId: String): String
    /**
     * Removes [machineId] from the repo (record + every wrap): rotate=true rotates each affected key once
     * (environments not unlocked are unlocked with one fingerprint), rotate=false records rotation-pending.
     * Local until Push.
     */
    fun removeMachine(repoId: String, machineId: String, selfId: String, rotate: Boolean, device: Device, sealedBlob: ByteArray)
    /** Go PreviewDotEnv JSON {"new":[..],"replace":[..]} (key names only); parse with [DotEnvPreview.parse]. No Unlock. */
    fun previewDotEnv(repoId: String, project: String, environment: String, text: String): String
    /** Encrypts every KEY=VALUE of [text] (needs Unlock). Local until Push. */
    fun importDotEnv(repoId: String, project: String, environment: String, text: String)
    /**
     * Every plain secret as .env text (needs Unlock): for the clipboard only, never shown or logged. Typed values (OTP
     * entries, icon packs, files) are skipped and counted in the note ("skipped ..."); only typed values = Go's error.
     */
    fun exportDotEnvWithNote(repoId: String, project: String, environment: String): DotEnvExport
    fun push(repoId: String, message: String)
    fun discardLocal(repoId: String)
    /** Fetches and returns pkg/mobile's RewriteStatus JSON; parse it with [RewriteInfo.parse]. */
    fun rewriteStatus(repoId: String): String
    /** Follows the rewritten history (discards local changes not pushed); refuses when the remote head is no longer [expectRemote]. */
    fun acceptRewrite(repoId: String, expectRemote: String)
    fun lock()

    // --- signed vaults (25.4) ---------------------------------------------------

    /** Go VaultStatus JSON; parse with [VaultStatus.parse]. Nothing is pinned. */
    fun vaultStatus(repoId: String): String
    /**
     * The user confirmed [vaultId] (shown by the trust dialog): Go pins it. [machineId]: this phone's
     * machine in the repo ("" when none): a pending phone publishes its signing key.
     */
    fun trustVault(repoId: String, vaultId: String, machineId: String)
    /** Forgets the pinned vault ID (a vault deliberately re-created at the same remote). */
    fun forgetTrust(repoId: String)
    /**
     * Remove repo (V15): Go forgets the repo on this phone (clone, trust store, signing-seed copy, unlocked keys,
     * entry). Nothing is pushed. The caller removes this phone's identity for it (machine ID, blob, sealing key).
     */
    fun removeRepo(repoId: String)
    /** Go ListKeysStatus JSON; parse with [KeyStatus.parseList]. No Unlock. */
    fun listKeysStatus(repoId: String, project: String, environment: String): String
    /** Go GrantInfo JSON; parse with [GrantInfo.parse]. No Unlock. */
    fun grantInfo(repoId: String, machineId: String): String
    /**
     * Grant; [allowVouch] only after the user confirmed the vouch dialog (needs Unlock). [code]: the machine code the
     * user confirmed on the device (review 25.4); Go writes a vouch only when it is the code of the machine file at the
     * time of the write. Local until Push.
     */
    fun grantSigned(repoId: String, project: String, environment: String, machineId: String, allowVouch: Boolean, code: String)
    /** Vouches for a pending machine's signing key (needs an unlocked environment); [code] as for [grantSigned]. Local until Push. */
    fun vouch(repoId: String, machineId: String, code: String)

    // --- rc2 typed secrets: OTP, icon packs, files (pkg/mobile typed.go, otp.go, iconpack.go) ------------------------
    // Every call that decrypts needs the environment unlocked (the app unlocks it first, like Reveal).

    /** Go ListSecretTypes JSON; parse with [SecretEntry.parseList]. Never a value. Reveal refuses typed values: ask this first. */
    fun listSecretTypes(repoId: String, project: String, environment: String): String
    /** The current code of an OTP entry at [unixTime] (0 = now); no seed. */
    fun otpCode(repoId: String, project: String, environment: String, key: String, unixTime: Long): OtpEntry
    /** The OTP seed (base32): only after an explicit Reveal. */
    fun revealOtpSeed(repoId: String, project: String, environment: String, key: String): String
    /** The full stored otpauth:// URI (with icon=/image=; holds the seed): only after an explicit Reveal. */
    fun revealOtpUri(repoId: String, project: String, environment: String, key: String): String
    /** The otpauth:// URI for "Show as QR" (holds the seed; no icon/image parts). */
    fun otpShareUri(repoId: String, project: String, environment: String, key: String): String
    /** Go PreviewOTPURI JSON (no seed); parse with [OtpUriPreview.parse]. No unlock. */
    fun previewOtpUri(uri: String): String
    /** Stores an otpauth:// URI as an OTP entry; an existing [key] is refused unless [replace]. Returns the preview JSON plus "key". Local until Push. */
    fun addOtp(repoId: String, project: String, environment: String, key: String, uri: String, replace: Boolean): String
    /** Own icon: [icon] a pack reference "<uuid>/<file>" OR [png] (at most 128x128, 16 KB); both null/empty = reset. */
    fun setOtpIcon(repoId: String, project: String, environment: String, key: String, icon: String, png: ByteArray?)
    /** Go PreviewOTPImport JSON (otpauth-migration:// and otpauth:// lines, or unencrypted Aegis JSON); no unlock. */
    fun previewOtpImport(text: String, prefix: String): String
    /** Go ImportOTP JSON; existing keys are never replaced. Local until Push. */
    fun importOtp(repoId: String, project: String, environment: String, text: String, prefix: String): String
    /** Go PreviewOTPExport JSON (no seed) for the environments (a JSON array of names); parse with [OtpExport.parse]. */
    fun previewOtpExport(repoId: String, project: String, environmentsJson: String): String
    /** Go ExportOTP JSON with the "uris": only after the user confirmed the preview. */
    fun exportOtp(repoId: String, project: String, environmentsJson: String): String
    /** What the entry's row draws (image / icon / issuer / letter), [size] px square (0 = 128). */
    fun otpIconFor(repoId: String, project: String, environment: String, key: String, size: Int): OtpIcon
    /** Go ListIconPacks JSON (vault packs of the environment, then device packs); parse with [IconPackInfo.parseList]. */
    fun listIconPacks(repoId: String, project: String, environment: String): String
    /** Go IconPackIcons JSON of the pack [uuid]; parse with [PackIcon.parseList]. */
    fun iconPackIcons(repoId: String, project: String, environment: String, uuid: String): String
    /** One icon of a pack ([ref] "<uuid>/<file>") as PNG for the picker grid; an error = draw the letter. */
    fun iconPng(repoId: String, project: String, environment: String, ref: String, size: Int): ByteArray
    /** Stores a ZIP (at most 10 MB, checked by Go) as the icon pack secret [key]; returns the pack JSON. Local until Push. */
    fun addIconPack(repoId: String, project: String, environment: String, key: String, zip: ByteArray, replace: Boolean): String
    fun removeIconPack(repoId: String, project: String, environment: String, key: String)
    /** Device icon packs (kept on this phone, any environment can use them). ZIP at most 20 MB; returns the pack JSON. No unlock. */
    fun importDeviceIconPack(zip: ByteArray): String
    fun listDeviceIconPacks(): String
    fun removeDeviceIconPack(uuid: String)
    /** Go FileSecretInfo JSON {"name","size"}; never the content. */
    fun fileSecretInfo(repoId: String, project: String, environment: String, key: String): String
    /** A file secret's bytes or an icon pack's ZIP: handed to a save sink at once and zeroed; anything else is refused. */
    fun secretBytes(repoId: String, project: String, environment: String, key: String): ByteArray

    // --- rc2 K: SSH deploy keys ------------------------------------------------------------------------------------

    /** A new Ed25519 deploy key for ONE repo named [name]: the public line to show and the private PEM to store. */
    fun generateSshKey(name: String): SshKeyPair
    /** Sets the deploy key of exactly that SSH repo URL (memory only); null/empty removes it. */
    fun setSshKey(url: String, pem: ByteArray?)
    /** Go SSHHostKey JSON: reads the server's host key without logging in; parse with [SshHostKey.parse]. */
    fun sshHostKey(url: String): String
    /** The explicit accept step: the next add of [url] connects only to a server presenting exactly [key]. */
    fun acceptSshHostKey(url: String, key: String)
    /** The port-443 URL for github.com / gitlab.com on port 22, else "". */
    fun sshAlternativeUrl(url: String): String

    // --- rc2 K2/IC3: signed release data, changed host keys, downloadable icon packs -----------------------------

    /**
     * Which signed data this Client trusts: [family] "release" or "dev" (the same value as the update check's) and the
     * app's [build] number as a decimal string ("" = unknown): kept data counts only when newer than the built-in copy.
     */
    fun setAppFamily(family: String, build: String)
    /** User request only: Go FetchReleaseData JSON {"updated","release","build","kept","hosts","icon_packs","message"}. */
    fun fetchReleaseData(channel: String): String
    /** Go TakeSSHNotices JSON [string]: host key changes confirmed by the signed list; cleared on read. */
    fun takeSshNotices(): String
    /**
     * The one biometric accept, ONLY after the BIOMETRIC_STRONG confirmation: re-pins an added repo's changed (or no longer
     * listed) host key to [key]; for a repo not added yet it accepts in memory and the next add pins it. Never via sync.
     */
    fun acceptChangedSshHostKey(url: String, key: String)
    /** Go ListDownloadableIconPacks JSON; parse with [DownloadablePack.parseList]. No network. */
    fun listDownloadableIconPacks(): String
    /** User tap only: downloads, checks (size, sha256, uuid, version) and installs the pack on this phone; returns the pack JSON. */
    fun downloadIconPack(uuid: String): String

    // --- rc2 branches (AP1/AP2) -------------------------------------------------------------------------------------

    /** Go ListRemoteBranches JSON {"default","branches","empty"} (nothing cloned); parse with [BranchList.parse]. */
    fun listRemoteBranches(url: String): String
    /** AddRepo on [branch] ("" = the default branch); an org vault on another branch is refused. A repo without commits is started. */
    fun addRepoOnBranch(url: String, branch: String): String
    /** Go ListBranches JSON (default, branches, empty, current, kind); parse with [BranchList.parse]. */
    fun listBranches(repoId: String): String
    /** Project vaults only: refused with local changes not pushed; then a sync with the history check (its error may follow). */
    fun switchBranch(repoId: String, branch: String)

    // --- 25.3 disk space ---------------------------------------------------------------------------------------------

    /** Free bytes on the volume of the app's data dir (Go FreeSpace). */
    fun freeSpace(): Long
    /** Bytes the clone of [repoId] takes on this device (Go RepoSize: walks the clone, call it per repo). */
    fun repoSize(repoId: String): Long
    /**
     * GitHub's size of an https github.com repo (whole history: the partial clone is usually smaller), or -1 = unknown
     * (another host, SSH, no access, timeout). Network (api.github.com, 10 s). The next add of [url] then also needs
     * room for it. Throws only for a URL the add would refuse.
     */
    fun estimateRepoSize(url: String): Long
    /** Go MinFreeBytes: the free space every download leaves on the device. */
    val minFreeBytes: Long get() = MIN_FREE_BYTES

    companion object {
        /** Go MinFreeBytes (500 MiB); [GoVaultClient] reads Go's own value. */
        const val MIN_FREE_BYTES = 500L shl 20
        /** Substring of pkg/mobile's errLocked: the environment needs Unlock first. */
        const val LOCKED = "environment is locked"
        /** Every pkg/mobile sync/push conflict error contains this. */
        const val CONFLICT = "sync conflict"
        /** pkg/mobile errHistoryRewritten prefix. */
        const val REWRITTEN = "history rewritten"
        /** Signed vaults (25.4): every S2/S4 error starts with this (shown as is). */
        const val SIGNED_VAULT = "signed vault:"
        /** The vault ID is not pinned yet: the trust dialog decides. */
        val NOT_TRUSTED = listOf("not trusted yet", "confirm the vault ID first")


        fun isSignedVault(text: String) = text.contains(SIGNED_VAULT)
        fun isNotTrusted(text: String) = NOT_TRUSTED.any { text.contains(it) }

        /**
         * Review 25.4: the clone holds a symbolic link, or a pinned vault's layout (org / project) changed in git.
         * Every operation on the repo fails until it is removed and added again.
         */
        val REPO_BROKEN = listOf("symbolic link in the repository", "vault layout changed")
        fun isRepoBroken(text: String) = REPO_BROKEN.any { text.contains(it) }
        const val REPO_BROKEN_HINT = "This device's copy of the repo cannot be used as it is: remove the repo (Remove repo " +
            "on its screen) and add it again (fix the repository on a computer first, unless the change was intended)."
    }
}

/** Signing-key fingerprints as the apps show them: the first 12 characters after "SHA256:" (the same on iOS). */
object SigningText {
    fun short(fp: String): String = fp.removePrefix("SHA256:").take(12)
}

/** Go VaultStatus: a repo's signed-vault state for the trust dialog. */
data class VaultStatus(
    val signed: Boolean,
    /** The full vault ID ("pqv1-..."); [short] its 20-character grouped form. */
    val vaultId: String,
    val short: String,
    val pinned: Boolean,
    /** Added unsigned, signed now: another machine switched it. */
    val switched: Boolean,
    val members: List<Member>,
) {
    /** [status]: member, pending, not-member, removed, unverified. */
    data class Member(val id: String, val status: String, val signingFp: String) {
        /** The dialog's line: "signing <first 12>" for a member, else its status. */
        val line: String
            get() = when (status) {
                "member" -> if (signingFp.isEmpty()) "member" else "signing ${SigningText.short(signingFp)}"
                "not-member" -> "not a member yet"
                else -> status
            }
    }

    companion object {
        val UNSIGNED = VaultStatus(false, "", "", false, false, emptyList())

        fun parse(json: String): VaultStatus = org.json.JSONObject(json).let { o ->
            val a = o.optJSONArray("members")
            VaultStatus(
                o.optBoolean("signed"), o.optString("vault_id"), o.optString("short"), o.optBoolean("pinned"), o.optBoolean("switched"),
                List(a?.length() ?: 0) { i -> a!!.getJSONObject(i).run { Member(getString("id"), optString("status"), optString("signing_fp")) } },
            )
        }
    }
}

/** Go ListKeysStatus: one secret name with its verification status ([problem] is Go's text, "" when verified). */
data class KeyStatus(val name: String, val verified: Boolean, val problem: String) {
    companion object {
        fun parseList(json: String): List<KeyStatus> = org.json.JSONArray(json).let { a ->
            List(a.length()) { i -> a.getJSONObject(i).run { KeyStatus(getString("name"), optBoolean("verified", false), optString("problem")) } }
        }
    }
}

/** Go GrantInfo: what the grant / vouch confirmation shows. [needsVouch]: a grant would vouch for it (ask first). */
data class GrantInfo(
    val id: String,
    val hostname: String,
    val status: String,
    val needsVouch: Boolean,
    val readmit: Boolean,
    val signingFp: String,
    val publicKeyFp: String,
    val pqFp: String,
    /**
     * The record's machine code (review 25.4: v2 in signed vaults, covering [signingFp] too): the device must show the
     * same code, and the app passes the code the user confirmed to GrantSigned / Vouch. "" from older cores.
     */
    val code: String = "",
) {
    companion object {
        fun parse(json: String): GrantInfo = org.json.JSONObject(json).let { o ->
            GrantInfo(
                o.getString("id"), o.optString("hostname"), o.optString("status"), o.optBoolean("needs_vouch"), o.optBoolean("readmit"),
                o.optString("signing_fp"), o.optString("public_key_fp"), o.optString("pq_fp"), o.optString("code"),
            )
        }
    }
}

/** pkg/mobile RewriteStatus: whether the remote history was rewritten and what accepting it would drop. */
data class RewriteInfo(
    val rewritten: Boolean,
    val branch: String,
    val seen: String,
    /** Remote head hash; AcceptRewrite refuses when it moved since. */
    val remote: String,
    /** "<7 hex> <subject>" of the commits this device had and the remote lost. */
    val dropped: List<String>,
    val localChanges: Int,
) {
    /** "N local changes not pushed will be discarded"; null when N is 0. */
    val discardText: String?
        get() = if (localChanges > 0) "$localChanges local ${if (localChanges == 1) "change" else "changes"} not pushed will be discarded" else null

    companion object {
        fun parse(json: String): RewriteInfo = org.json.JSONObject(json).let { o ->
            val a = o.optJSONArray("dropped")
            RewriteInfo(
                o.optBoolean("rewritten"), o.optString("branch"), o.optString("seen"), o.optString("remote"),
                List(a?.length() ?: 0) { a!!.getString(it) }, o.optInt("local_changes"),
            )
        }
    }
}

/**
 * Go OwnMachine: this phone's [id] in a repo, its machine [code] (from its own keys) and the
 * machine QR [link]; [inVault] whether the repo lists it, [vaultCode] the code of that record
 * ("" when not listed). [vaultCode] != [code] means the record in git is not this phone's keys.
 */
data class OwnMachine(
    val id: String,
    val code: String,
    val link: String,
    val inVault: Boolean,
    val vaultCode: String,
    /** Signed vaults (25.4): this phone's own signing key (its local seed) and the one its machine file publishes; "" otherwise. */
    val signingFp: String = "",
    val vaultSigningFp: String = "",
    /**
     * Signed vaults (review 25.4 D-M3): Go's signing state: "ok" (the vault publishes this phone's own signing key),
     * "mismatch", "not-in-vault", "none" (no local copy), "unreadable" (the copy does not open); "" in an unsigned vault.
     * Every state but "ok" means: nobody may vouch for this phone. [warning] is Go's explanation ("" for "ok").
     */
    val signing: String = "",
    val warning: String = "",
    /** This phone's protection tags from its own sealer (A10): hw, pq:strongbox; empty from an older core. */
    val tags: List<String> = emptyList(),
) {
    val recordMatches: Boolean get() = inVault && vaultCode == code
    /** A signed vault (Go reports a signing state only there). */
    val signedVault: Boolean get() = signing.isNotEmpty()
    /** Signed vaults: a member may vouch for this phone only in state "ok" (replaces the older signingMatches, D-M3). */
    val signingOk: Boolean get() = signing == "ok"
    /** The warning "This device's code" shows for the signing state (signed vaults, any state but "ok"). */
    val signingWarning: String?
        get() = if (!signedVault || signingOk) null
        else warning.ifEmpty { "This device's signing key is not the vault's ($signing): do not let anyone vouch for it." }

    companion object {
        fun parse(json: String): OwnMachine = org.json.JSONObject(json).let { o ->
            OwnMachine(
                o.getString("id"), o.getString("code"), o.getString("link"), o.optBoolean("in_vault"), o.optString("vault_code"),
                o.optString("signing_fp"), o.optString("vault_signing_fp"), o.optString("signing"), o.optString("warning"),
                o.optJSONArray("tags")?.let { a -> List(a.length()) { a.getString(it) } } ?: emptyList(),
            )
        }
    }
}

/** Go RemoveMachinePlan: what removing [machineId] touches ([envs] labels "project/env"), and whether it may. */
data class RemovalPlan(
    val machineId: String,
    val hostname: String,
    val envs: List<String>,
    val canRemove: Boolean,
    val reason: String,
    val canRotate: Boolean,
    val rotateReason: String,
    val managed: Boolean,
    /** project to env of each affected environment (same order as [envs]). */
    val refs: List<Pair<String, String>> = emptyList(),
) {
    companion object {
        fun parse(json: String): RemovalPlan = org.json.JSONObject(json).let { o ->
            val a = o.optJSONArray("envs")
            val es = List(a?.length() ?: 0) { a!!.getJSONObject(it) }
            RemovalPlan(
                o.getString("machine_id"), o.optString("hostname"), es.map { it.optString("label") },
                o.optBoolean("can_remove"), o.optString("reason"), o.optBoolean("can_rotate"), o.optString("rotate_reason"),
                o.optBoolean("managed"), es.map { it.optString("project") to it.optString("env") },
            )
        }
    }
}

/** Go PreviewDotEnv: the key names a pasted .env adds ([new]) and overwrites ([replace]); never values. */
data class DotEnvPreview(val new: List<String>, val replace: List<String>) {
    val count: Int get() = new.size + replace.size

    companion object {
        fun parse(json: String): DotEnvPreview = org.json.JSONObject(json).let { o ->
            fun list(k: String) = o.optJSONArray(k)?.let { a -> List(a.length()) { a.getString(it) } }.orEmpty()
            DotEnvPreview(list("new"), list("replace"))
        }
    }
}

/** [VaultClient] over the real gomobile Client. */
class GoVaultClient(dataDir: String, githubToken: String) : VaultClient {
    private val c: Client = Mobile.newClient(dataDir, githubToken)

    override fun addRepo(url: String, vaultId: String?): String =
        if (vaultId.isNullOrEmpty()) c.addRepo(url) else c.addRepoWithVault(url, vaultId)
    override fun setHostToken(host: String, username: String, token: String) = c.setHostToken(host, username, token)
    override fun setRepoToken(repo: String, username: String, token: String) = c.setRepoToken(repo, username, token)
    override fun hasRepoToken(repo: String): Boolean = c.hasRepoToken(repo)
    override fun listRepos(): String = c.listRepos()
    override fun listProjects(repoId: String): String = c.listProjects(repoId)
    override fun listEnvs(repoId: String, project: String): String = c.listEnvs(repoId, project)
    override fun listKeys(repoId: String, project: String, environment: String): String = c.listKeys(repoId, project, environment)
    override fun reveal(repoId: String, project: String, environment: String, key: String): String =
        c.reveal(repoId, project, environment, key)
    override fun put(repoId: String, project: String, environment: String, key: String, value: String) =
        c.put(repoId, project, environment, key, value)
    override fun delete(repoId: String, project: String, environment: String, key: String) =
        c.delete(repoId, project, environment, key)
    override fun listMachines(repoId: String): String = c.listMachines(repoId)
    override fun join(repoId: String, machineId: String, hostname: String, device: Device): ByteArray =
        c.join(repoId, machineId, hostname, device.classicalKey(), device.sealer(machineId))
    override fun unlock(repoId: String, project: String, environment: String, machineId: String, device: Device, sealedBlob: ByteArray) =
        c.unlock(repoId, project, environment, machineId, device.classicalKey(), device.sealer(machineId), sealedBlob)
    override fun grant(repoId: String, project: String, environment: String, machineId: String) =
        c.grant(repoId, project, environment, machineId)
    override fun ownMachine(repoId: String, machineId: String, device: Device, sealedBlob: ByteArray): String =
        c.ownMachine(repoId, machineId, device.classicalKey(), device.sealer(machineId), sealedBlob)
    override fun syncWithSummary(repoId: String): String = c.syncWithSummary(repoId)
    override fun listAccess(repoId: String, project: String, environment: String): String = c.listAccess(repoId, project, environment)
    override fun rewrap(repoId: String, project: String, environment: String, machineId: String) =
        c.rewrap(repoId, project, environment, machineId)
    override fun revoke(repoId: String, project: String, environment: String, machineIdsJson: String, rotate: Boolean) =
        c.revoke(repoId, project, environment, machineIdsJson, rotate)
    override fun rotationPending(repoId: String, project: String, environment: String): String =
        c.rotationPending(repoId, project, environment)
    override fun createEnvironment(repoId: String, project: String, environment: String, machineId: String, device: Device, sealedBlob: ByteArray) =
        c.createEnvironment(repoId, project, environment, machineId, device.classicalKey(), device.sealer(machineId), sealedBlob)
    override fun rotate(repoId: String, project: String, environment: String) = c.rotate(repoId, project, environment)
    override fun removeMachinePlan(repoId: String, machineId: String, selfId: String): String = c.removeMachinePlan(repoId, machineId, selfId)
    override fun removeMachine(repoId: String, machineId: String, selfId: String, rotate: Boolean, device: Device, sealedBlob: ByteArray) =
        // The sealer prompts only if Go needs to unseal: rotation of an environment not unlocked yet, and (review 25.4
        // D-M1) every removal without rotation in an unsigned vault.
        c.removeMachine(repoId, machineId, selfId, rotate, device.classicalKey(), device.sealer(selfId), sealedBlob)
    override fun previewDotEnv(repoId: String, project: String, environment: String, text: String): String =
        c.previewDotEnv(repoId, project, environment, text)
    override fun importDotEnv(repoId: String, project: String, environment: String, text: String) =
        c.importDotEnv(repoId, project, environment, text)
    override fun exportDotEnvWithNote(repoId: String, project: String, environment: String): DotEnvExport =
        c.exportDotEnvWithNote(repoId, project, environment).let { DotEnvExport(it.text, it.note, it.skipped.toInt()) }
    override fun push(repoId: String, message: String) = c.push(repoId, message)
    override fun discardLocal(repoId: String) = c.discardLocal(repoId)
    override fun rewriteStatus(repoId: String): String = c.rewriteStatus(repoId)
    override fun acceptRewrite(repoId: String, expectRemote: String) = c.acceptRewrite(repoId, expectRemote)
    override fun lock() = c.lock()
    override fun vaultStatus(repoId: String): String = c.vaultStatus(repoId)
    override fun trustVault(repoId: String, vaultId: String, machineId: String) = c.trustVault(repoId, vaultId, machineId)
    override fun forgetTrust(repoId: String) = c.forgetTrust(repoId)
    override fun removeRepo(repoId: String) = c.removeRepo(repoId)
    override fun listKeysStatus(repoId: String, project: String, environment: String): String =
        c.listKeysStatus(repoId, project, environment)
    override fun grantInfo(repoId: String, machineId: String): String = c.grantInfo(repoId, machineId)
    override fun grantSigned(repoId: String, project: String, environment: String, machineId: String, allowVouch: Boolean, code: String) =
        c.grantSigned(repoId, project, environment, machineId, allowVouch, code)
    override fun vouch(repoId: String, machineId: String, code: String) = c.vouch(repoId, machineId, code)

    override fun listSecretTypes(repoId: String, project: String, environment: String): String =
        c.listSecretTypes(repoId, project, environment)
    override fun otpCode(repoId: String, project: String, environment: String, key: String, unixTime: Long): OtpEntry =
        c.otpCode(repoId, project, environment, key, unixTime).let {
            OtpEntry(
                it.issuer, it.account, it.name, it.algorithm, it.digits.toInt(), it.period.toInt(), it.steam, it.icon, it.hasImage,
                it.code, it.secondsLeft.toInt(),
            )
        }
    override fun revealOtpSeed(repoId: String, project: String, environment: String, key: String): String =
        c.revealOTPSeed(repoId, project, environment, key)
    override fun revealOtpUri(repoId: String, project: String, environment: String, key: String): String =
        c.revealOTPURI(repoId, project, environment, key)
    override fun otpShareUri(repoId: String, project: String, environment: String, key: String): String =
        c.otpShareURI(repoId, project, environment, key)
    override fun previewOtpUri(uri: String): String = Mobile.previewOTPURI(uri)
    override fun addOtp(repoId: String, project: String, environment: String, key: String, uri: String, replace: Boolean): String =
        c.addOTP(repoId, project, environment, key, uri, replace)
    override fun setOtpIcon(repoId: String, project: String, environment: String, key: String, icon: String, png: ByteArray?) =
        c.setOTPIcon(repoId, project, environment, key, icon, png ?: ByteArray(0))
    override fun previewOtpImport(text: String, prefix: String): String = Mobile.previewOTPImport(text, prefix)
    override fun importOtp(repoId: String, project: String, environment: String, text: String, prefix: String): String =
        c.importOTP(repoId, project, environment, text, prefix)
    override fun previewOtpExport(repoId: String, project: String, environmentsJson: String): String =
        c.previewOTPExport(repoId, project, environmentsJson)
    override fun exportOtp(repoId: String, project: String, environmentsJson: String): String =
        c.exportOTP(repoId, project, environmentsJson)
    override fun otpIconFor(repoId: String, project: String, environment: String, key: String, size: Int): OtpIcon =
        c.otpIconFor(repoId, project, environment, key, size.toLong()).let { OtpIcon(it.source, it.png ?: ByteArray(0), it.letter) }
    override fun listIconPacks(repoId: String, project: String, environment: String): String = c.listIconPacks(repoId, project, environment)
    override fun iconPackIcons(repoId: String, project: String, environment: String, uuid: String): String =
        c.iconPackIcons(repoId, project, environment, uuid)
    override fun iconPng(repoId: String, project: String, environment: String, ref: String, size: Int): ByteArray =
        c.iconPNG(repoId, project, environment, ref, size.toLong())
    override fun addIconPack(repoId: String, project: String, environment: String, key: String, zip: ByteArray, replace: Boolean): String =
        c.addIconPack(repoId, project, environment, key, zip, replace)
    override fun removeIconPack(repoId: String, project: String, environment: String, key: String) =
        c.removeIconPack(repoId, project, environment, key)
    override fun importDeviceIconPack(zip: ByteArray): String = c.importDeviceIconPack(zip)
    override fun listDeviceIconPacks(): String = c.listDeviceIconPacks()
    override fun removeDeviceIconPack(uuid: String) = c.removeDeviceIconPack(uuid)
    override fun fileSecretInfo(repoId: String, project: String, environment: String, key: String): String =
        c.fileSecretInfo(repoId, project, environment, key)
    override fun secretBytes(repoId: String, project: String, environment: String, key: String): ByteArray =
        c.secretBytes(repoId, project, environment, key)
    override fun generateSshKey(name: String): SshKeyPair =
        Mobile.generateSSHKey(name).let { SshKeyPair(it.publicKey, it.privatePEM) }
    override fun setSshKey(url: String, pem: ByteArray?) = c.setSSHKey(url, pem)
    override fun sshHostKey(url: String): String = c.sshHostKey(url)
    override fun acceptSshHostKey(url: String, key: String) = c.acceptSSHHostKey(url, key)
    override fun sshAlternativeUrl(url: String): String = Mobile.sshAlternativeURL(url)
    override fun setAppFamily(family: String, build: String) = c.setAppFamily(family, build)
    override fun fetchReleaseData(channel: String): String = c.fetchReleaseData(channel)
    override fun takeSshNotices(): String = c.takeSSHNotices()
    override fun acceptChangedSshHostKey(url: String, key: String) = c.acceptChangedSSHHostKey(url, key)
    override fun listDownloadableIconPacks(): String = c.listDownloadableIconPacks()
    override fun downloadIconPack(uuid: String): String = c.downloadIconPack(uuid)
    override fun listRemoteBranches(url: String): String = c.listRemoteBranches(url)
    override fun addRepoOnBranch(url: String, branch: String): String = c.addRepoOnBranch(url, branch)
    override fun listBranches(repoId: String): String = c.listBranches(repoId)
    override fun switchBranch(repoId: String, branch: String) = c.switchBranch(repoId, branch)
    override fun freeSpace(): Long = c.freeSpace()
    override fun repoSize(repoId: String): Long = c.repoSize(repoId)
    override fun estimateRepoSize(url: String): Long = c.estimateRepoSize(url)
    override val minFreeBytes: Long get() = Mobile.MinFreeBytes
}

/** Bytes as a short binary size ("512 B", "3.4 MiB", "1.2 GiB"), the units Go's low-space errors use. */
fun humanBytes(n: Long): String {
    if (n < 1024) return "$n B"
    val units = listOf("KiB", "MiB", "GiB", "TiB")
    var v = n / 1024.0
    var i = 0
    while (v >= 1024 && i < units.lastIndex) {
        v /= 1024
        i++
    }
    return if (v >= 100) "${v.toLong()} ${units[i]}" else String.format(java.util.Locale.ROOT, "%.1f %s", v, units[i])
}
