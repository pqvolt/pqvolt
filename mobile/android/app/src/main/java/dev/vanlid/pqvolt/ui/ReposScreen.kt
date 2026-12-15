package dev.vanlid.pqvolt.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.RadioButton
import androidx.compose.ui.Alignment
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import dev.vanlid.pqvolt.AppState
import dev.vanlid.pqvolt.Screen
import dev.vanlid.pqvolt.vault.RepoUrlInfo
import dev.vanlid.pqvolt.vault.humanBytes
import kotlinx.coroutines.delay

/**
 * Vault repos (org vault or project repo, detected from the clone); add by
 * https URL (GitHub or another git host) or QR (`pqvolt mobile link`, GitHub only).
 */
@Composable
fun ReposScreen(state: AppState) {
    var url by rememberSaveable { mutableStateOf("") }
    Column {
        Header(state, "pqvolt", state.deviceName.takeIf { it.isNotBlank() }?.let { "This phone: $it" })
        ActionRow {
            TextButton(onClick = { state.open(Screen.Settings) }) { Text("Settings") }
            TextButton(onClick = { state.startScan() }, enabled = !state.busy) { Text("Scan QR") }
        }
        val pending = state.pendingHost
        if (pending != null) {
            // one step at a time: the host and its token question replace the list until answered
            HostTokenForm(state, pending)
            return@Column
        }
        val ssh = state.sshSetup
        if (ssh != null) {
            SshSetupForm(state, ssh)
            return@Column
        }
        if (!state.hasToken) Text("Set a GitHub token in Settings first.", Modifier.padding(vertical = 4.dp))
        OutlinedTextField(
            value = url,
            onValueChange = { url = it },
            label = { Text("Repo URL") },
            singleLine = true,
            modifier = Modifier.fillMaxWidth(),
        )
        Button(
            onClick = { state.addRepo(url); url = "" },
            enabled = url.isNotBlank() && !state.busy,
            modifier = Modifier.padding(vertical = 4.dp),
        ) { Text("Add repo") }
        LaunchedEffect(url) {
            // A short pause in typing, then the estimate (off the main thread; Add never waits for it).
            state.clearAddSpace()
            if (url.isNotBlank()) {
                delay(ADD_ESTIMATE_PAUSE_MS)
                state.estimateAdd(url)
            }
        }
        state.addSpace?.let { AddSpaceLine(it) }
        Text(
            "GitHub: https://github.com/owner/repo. Other git hosts (GitLab, Gitea, Bitbucket, self-hosted): their https URL. " +
                "Or an SSH URL (git@host:owner/repo.git): pqvolt makes a deploy key for it.",
            style = MaterialTheme.typography.bodySmall,
        )
        ItemList(
            state.repos,
            label = { it.id },
            detail = { "${it.kind} vault · ${it.url}" + if (it.kind == "project" && it.branch.isNotEmpty()) " · branch ${it.branch}" else "" },
        ) { state.open(Screen.Repo(it.id)) }
    }
    state.pendingBranch?.let { BranchPickerDialog(it, onPick = { b -> state.confirmBranch(b) }, onCancel = { state.cancelBranch() }) }
}

const val ADD_SPACE_TAG = "addSpace"
const val ADD_SPACE_WARNING_TAG = "addSpaceWarning"
const val ADD_ESTIMATE_PAUSE_MS = 600L

/** "About X (at most), Y free on this device", and a warning when Go will refuse the add for lack of space. */
@Composable
private fun AddSpaceLine(space: AppState.AddSpace) {
    val parts = listOfNotNull(
        space.estimate.takeIf { it >= 0 }?.let { "About ${humanBytes(it)} (at most)" },
        space.free?.let { "${humanBytes(it)} free on this device" },
    )
    Text(parts.joinToString(", "), Modifier.padding(vertical = 2.dp).testTag(ADD_SPACE_TAG), style = MaterialTheme.typography.bodySmall)
    if (space.tooLittle) {
        Text(
            "Not enough free space: the add will be refused (pqvolt keeps ${humanBytes(space.minFree)} free). Free up space first.",
            Modifier.padding(vertical = 2.dp).testTag(ADD_SPACE_WARNING_TAG),
            color = MaterialTheme.colorScheme.error,
            style = MaterialTheme.typography.bodySmall,
        )
    }
}

const val SSH_PUBLIC_KEY_TAG = "sshPublicKey"
const val SSH_COPY_TAG = "sshCopyKey"
const val SSH_CONTINUE_TAG = "sshContinue"
const val SSH_ALTERNATIVE_TAG = "sshAlternative"
const val SSH_NOT_LISTED_TAG = "sshNotListed"
const val SSH_TRUST_TAG = "sshTrust"
const val SSH_FINGERPRINT_TAG = "sshFingerprint"

/** What the deploy-key step tells the user to do (the same meaning on iOS). */
const val SSH_DEPLOY_HINT = "Add this public key as a deploy key WITH WRITE ACCESS in the repo's settings (GitHub: Settings > " +
    "Deploy keys > Add deploy key, tick Allow write access). Its private half stays on this phone, encrypted."

/**
 * rc2 K: adding a repo over SSH, one step at a time (inline, not a dialog: the window is FLAG_SECURE). Step 1 shows the
 * new deploy key's public line (not secret) to give the host; step 2 shows the server's host key type and fingerprint
 * and asks to compare it with the host's published one. A host key that changes later is refused, with no override.
 */
@Composable
private fun SshSetupForm(state: AppState, s: AppState.SshSetup) {
    val context = androidx.compose.ui.platform.LocalContext.current
    Column(Modifier.padding(vertical = 8.dp).verticalScroll(rememberScrollState())) {
        Text("SSH repo", style = MaterialTheme.typography.titleMedium)
        Text(s.url, style = MaterialTheme.typography.bodySmall)
        if (s.phase == AppState.SshPhase.DEPLOY_KEY) {
            Text("Deploy key", Modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleSmall)
            Text(s.publicKey, Modifier.padding(vertical = 4.dp).testTag(SSH_PUBLIC_KEY_TAG), style = MaterialTheme.typography.bodySmall, fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace)
            Text(SSH_DEPLOY_HINT, style = MaterialTheme.typography.bodySmall)
            if (s.problem.isNotEmpty()) Text(s.problem, Modifier.padding(top = 8.dp), color = MaterialTheme.colorScheme.error)
            ActionRow {
                OutlinedButton(
                    onClick = {
                        context.getSystemService(android.content.ClipboardManager::class.java)
                            .setPrimaryClip(android.content.ClipData.newPlainText("pqvolt deploy key (public)", s.publicKey))
                    },
                    modifier = Modifier.testTag(SSH_COPY_TAG),
                ) { Text("Copy key") }
                Button(onClick = { state.sshContinue() }, enabled = !state.busy, modifier = Modifier.testTag(SSH_CONTINUE_TAG)) { Text("I added the key") }
            }
            if (s.alternative.isNotEmpty()) {
                OutlinedButton(onClick = { state.sshUseAlternative() }, enabled = !state.busy, modifier = Modifier.testTag(SSH_ALTERNATIVE_TAG)) {
                    Text("Try port 443 instead")
                }
                Text(s.alternative, style = MaterialTheme.typography.bodySmall)
            }
        } else {
            val h = s.host
            Text("Server host key", Modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleSmall)
            if (h != null) {
                Text("${h.host}: ${h.type}", Modifier.padding(top = 4.dp))
                Text(h.fingerprint, Modifier.testTag(SSH_FINGERPRINT_TAG), fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace)
            }
            if (s.notInList) {
                Text(
                    "WARNING: this key is NOT in the signed list of ${h?.host ?: "this host"}'s host keys. The list in this app may be " +
                        "older than the host's current keys: tap Update release data in Settings first, or check the fingerprint with the host.",
                    Modifier.padding(top = 8.dp).testTag(SSH_NOT_LISTED_TAG),
                    color = MaterialTheme.colorScheme.error,
                )
            }
            Text(
                "Compare this fingerprint with the one your git host publishes. Trust it only if they are equal: it is pinned " +
                    "for this repo, and a different key later is refused (remove the repo and add it again).",
                Modifier.padding(top = 8.dp),
                style = MaterialTheme.typography.bodySmall,
            )
            ActionRow {
                Button(onClick = { state.sshTrust() }, enabled = !state.busy, modifier = Modifier.testTag(SSH_TRUST_TAG)) { Text("Trust and add") }
                if (s.notInList) OutlinedButton(onClick = { state.fetchReleaseData() }, enabled = !state.busy) { Text("Update release data") }
            }
        }
        TextButton(onClick = { state.cancelSsh() }) { Text("Cancel") }
    }
}

const val BRANCH_DIALOG_TAG = "branchPicker"
const val BRANCH_OPTION_TAG = "branch:"

/**
 * rc2 AP2: the repo has several branches. A project vault keeps its secrets on the branch picked here (the default
 * is preselected); an org vault always uses the default branch and refuses another. Nothing is cloned before Add.
 */
@Composable
private fun BranchPickerDialog(choice: dev.vanlid.pqvolt.BranchChoice, onPick: (String) -> Unit, onCancel: () -> Unit) {
    var selected by remember(choice) { mutableStateOf(choice.default) }
    AlertDialog(
        onDismissRequest = onCancel,
        modifier = Modifier.testTag(BRANCH_DIALOG_TAG),
        title = { Text("Which branch?") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState())) {
                Text(
                    "${choice.url} has ${choice.branches.size} branches. A project repo keeps its secrets on the branch you pick. " +
                        "An org vault always uses the default branch (${choice.default}): pick another only for a project repo.",
                    style = MaterialTheme.typography.bodySmall,
                )
                choice.branches.forEach { b ->
                    Row(
                        Modifier.fillMaxWidth().selectable(selected = b == selected, role = Role.RadioButton) { selected = b }.padding(vertical = 4.dp)
                            .testTag(BRANCH_OPTION_TAG + b),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        RadioButton(selected = b == selected, onClick = null)
                        Text(b + if (b == choice.default) " (default)" else "", Modifier.padding(start = 8.dp))
                    }
                }
            }
        },
        confirmButton = { TextButton(onClick = { onPick(if (selected == choice.default) "" else selected) }) { Text("Add repo") } },
        dismissButton = { TextButton(onClick = onCancel) { Text("Cancel") } },
    )
}

/**
 * A repo URL on a git host without a stored token: shows the host and asks
 * for its token once (inline, not a dialog: the activity's FLAG_SECURE
 * covers it). Nothing is stored or cloned before a button is pressed.
 */
@Composable
private fun HostTokenForm(state: AppState, info: RepoUrlInfo) {
    var user by remember(info) { mutableStateOf("") }
    var token by remember(info, state.stops) { mutableStateOf("") }
    Column(Modifier.padding(vertical = 8.dp)) {
        Text("Token for ${info.host}", style = MaterialTheme.typography.titleMedium)
        Text(
            "${info.url} is on ${info.host}, not GitHub. pqvolt sends this token only to https://${info.host}, " +
                "never to GitHub or another host. Use a token with read/write access to the vault repo only. " +
                "No token: public repos only.",
            Modifier.padding(vertical = 4.dp),
        )
        OutlinedTextField(
            value = user,
            onValueChange = { user = it },
            label = { Text("User name") },
            placeholder = { Text(info.username) },
            singleLine = true,
            modifier = Modifier.fillMaxWidth(),
        )
        SecretTextField(
            value = token,
            onValueChange = { token = it },
            label = "Host token",
            singleLine = true,
            modifier = Modifier.fillMaxWidth(),
        )
        ActionRow {
            Button(onClick = { state.saveHostTokenAndAdd(user, token); token = "" }, enabled = token.isNotBlank() && !state.busy) {
                Text("Save token and add")
            }
            OutlinedButton(onClick = { state.addPendingWithoutToken() }, enabled = !state.busy) { Text("Add without token") }
            TextButton(onClick = { state.dismissHostToken() }) { Text("Cancel") }
        }
    }
}
