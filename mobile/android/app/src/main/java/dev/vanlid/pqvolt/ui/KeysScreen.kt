package dev.vanlid.pqvolt.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.HorizontalDivider
import androidx.compose.ui.platform.testTag
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import android.net.Uri
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.ui.text.font.FontFamily
import dev.vanlid.pqvolt.AppState
import dev.vanlid.pqvolt.Screen
import dev.vanlid.pqvolt.vault.FileInfo

/**
 * Secret names only; values are revealed one at a time on the Secret screen.
 * Shows whether this environment is unlocked in this session, with Lock
 * (unlocking happens automatically on Reveal/Save, with the fingerprint).
 * 25.3: Import .env, Copy as .env (clipboard only, warned first), Rotate key.
 */
@Composable
fun KeysScreen(state: AppState, s: Screen.Keys) {
    val context = LocalContext.current
    var confirmRotate by remember(s) { mutableStateOf(false) }
    var confirmCopy by remember(s) { mutableStateOf(false) }
    var packUri by remember(s) { mutableStateOf<Uri?>(null) }
    val pickPack = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { packUri = it }
    val title = if (s.project.isEmpty()) s.env else "${s.project}/${s.env}"
    Column {
        Header(state, s.env, "${s.repoId} · ${s.project.ifEmpty { "(project vault)" }}")
        RotationPendingBanner(state.rotationPending, enabled = !state.busy) { state.rotate(s.repoId, s.project, s.env) }
        val open = state.isUnlocked(s.repoId, s.project, s.env)
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                if (open) "Unlocked" else "Locked",
                Modifier.weight(1f).padding(vertical = 4.dp),
                style = MaterialTheme.typography.bodyLarge,
            )
            if (!open) OutlinedButton(onClick = { state.unlockEnv(s) }, enabled = !state.busy, modifier = Modifier.testTag(UNLOCK_ENV_TAG)) { Text("Unlock") }
            OutlinedButton(onClick = { state.lock() }, enabled = open && !state.busy) { Text("Lock") }
        }
        // rc2 O9/IC5: OTP entries, files and icon packs show by type once the environment is unlocked.
        OtpTicker(state)
        ActionRow {
            OutlinedButton(onClick = { state.open(Screen.Secret(s.repoId, s.project, s.env, null)) }) { Text("Add secret") }
            OutlinedButton(onClick = { state.open(Screen.Grant(s.repoId, s.project, s.env)) }) { Text("Grant access") }
        }
        ActionRow {
            OutlinedButton(onClick = { state.open(Screen.ImportDotEnv(s.repoId, s.project, s.env)) }) { Text("Import .env") }
            OutlinedButton(onClick = { confirmCopy = true }, enabled = state.keys.isNotEmpty() && !state.busy) { Text("Copy as .env") }
            OutlinedButton(onClick = { confirmRotate = true }, enabled = !state.busy) { Text("Rotate key") }
        }
        FlowActionRow {
            OutlinedButton(onClick = { state.open(Screen.AddOtp(s.repoId, s.project, s.env)) }, enabled = !state.busy) { Text("Add OTP") }
            OutlinedButton(onClick = { state.open(Screen.ImportOtp(s.repoId, s.project, s.env)) }, enabled = !state.busy) { Text("Import OTP") }
            OutlinedButton(
                onClick = { pickPack.launch(arrayOf("application/zip", "application/octet-stream")) },
                enabled = !state.busy,
                modifier = Modifier.testTag(ADD_PACK_TAG),
            ) { Text("Add icon pack...") }
        }
        if (state.keyStatuses.none { !it.verified } && !(open && state.secretTypes.isNotEmpty())) {
            ItemList(state.keys, label = { it }) { state.open(Screen.Secret(s.repoId, s.project, s.env, it)) }
        } else {
            KeyListWithUnverified(state, s, open)
        }
    }
    packUri?.let { uri -> AddPackDialog(state, s, uri) { packUri = null } }
    if (confirmRotate) {
        AlertDialog(
            onDismissRequest = { confirmRotate = false },
            title = { Text("Rotate key?") },
            text = { Text(rotateText(title)) },
            confirmButton = {
                TextButton(onClick = { confirmRotate = false; state.rotate(s.repoId, s.project, s.env) }) { Text("Rotate and push") }
            },
            dismissButton = { TextButton(onClick = { confirmRotate = false }) { Text("Cancel") } },
        )
    }
    if (confirmCopy) {
        AlertDialog(
            onDismissRequest = { confirmCopy = false },
            title = { Text("Copy as .env?") },
            text = {
                Text(
                    "Copies every plain value of $title to the clipboard as text (OTP entries, icon packs and files are " +
                        "skipped). Anything that can read the clipboard during the next 60 s can read them.",
                )
            },
            confirmButton = {
                TextButton(onClick = {
                    confirmCopy = false
                    state.copyDotEnv(s) { SecretClipboard.copy(context, it) }
                }) { Text("Copy") }
            },
            dismissButton = { TextButton(onClick = { confirmCopy = false }) { Text("Cancel") } },
        )
    }
}

/**
 * A signed vault's key list with files that do not verify (25.4): those rows show the "Unverified" badge
 * and Go's reason and cannot be opened (no reveal, copy or edit); the others open as usual.
 */
@Composable
private fun KeyListWithUnverified(state: AppState, s: Screen.Keys, unlocked: Boolean) {
    val context = LocalContext.current
    LazyColumn(Modifier.fillMaxWidth()) {
        items(state.keys) { key ->
            val problem = state.unverifiedProblem(key)
            val type = if (unlocked) state.typeOf(key) else null
            if (problem == null && type?.isOtp == true && type.error.isEmpty()) {
                OtpRow(
                    state, key,
                    onCopy = { SecretClipboard.copy(context, it); state.showInfo("Code copied. The clipboard clears in 60 s.") },
                    onDetails = { state.open(Screen.Secret(s.repoId, s.project, s.env, key)) },
                )
            } else if (problem == null) {
                Column(Modifier.fillMaxWidth().clickable { state.open(Screen.Secret(s.repoId, s.project, s.env, key)) }.padding(vertical = 12.dp)) {
                    Text(key, style = MaterialTheme.typography.bodyLarge)
                    typedDetail(state, key)?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
                    if (type != null && type.error.isNotEmpty()) {
                        Text(type.error, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                    }
                }
            } else {
                Column(Modifier.fillMaxWidth().padding(vertical = 12.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text(key, Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        Text(
                            "Unverified",
                            Modifier.testTag(UNVERIFIED_BADGE_TAG),
                            style = MaterialTheme.typography.labelMedium,
                            color = MaterialTheme.colorScheme.error,
                        )
                    }
                    Text(problem, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                }
            }
            HorizontalDivider()
        }
    }
}

const val UNVERIFIED_BADGE_TAG = "unverifiedBadge"
const val UNLOCK_ENV_TAG = "unlockEnv"
const val ADD_PACK_TAG = "addIconPack"

/** The second line of a typed key's row: "File: name, size", "Icon pack: name, N icons", or the unsupported hint. */
private fun typedDetail(state: AppState, key: String): String? {
    val t = state.typeOf(key) ?: return null
    return when {
        t.isFile -> FileInfo(t.name, t.size).line
        t.isIconPack -> state.packLineFor(key)
        t.isUnknown -> "Unsupported type: update pqvolt"
        else -> null
    }
}

/**
 * Add icon pack: the ZIP is picked first; the secret name it is stored under (and whether it may replace an entry
 * of that name) is asked here. At most 10 MB; Go checks the pack before storing it.
 */
@Composable
private fun AddPackDialog(state: AppState, s: Screen.Keys, uri: Uri, onDismiss: () -> Unit) {
    val context = LocalContext.current
    var key by remember(uri) { mutableStateOf("ICONS") }
    var replace by remember(uri) { mutableStateOf(false) }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Add icon pack") },
        text = {
            Column {
                OutlinedTextField(
                    value = key,
                    onValueChange = { key = it },
                    label = { Text("Key name") },
                    singleLine = true,
                )
                Row(Modifier.fillMaxWidth().padding(top = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text("Replace a pack of this name", Modifier.weight(1f))
                    Switch(checked = replace, onCheckedChange = { replace = it })
                }
                Text(
                    "A ZIP of PNG icons with a pack.json, at most 10 MB. Stored encrypted in this environment; Push publishes it.",
                    Modifier.padding(top = 8.dp),
                    style = MaterialTheme.typography.bodySmall,
                )
            }
        },
        confirmButton = {
            TextButton(
                onClick = {
                    onDismiss()
                    state.addIconPackFrom(s, key.trim(), replace) { readPicked(context, uri, AppState.MAX_PACK_BYTES, "icon pack") }
                },
                enabled = key.isNotBlank() && !state.busy,
            ) { Text("Add") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}

/** What Rotate key does, in plain words (the same on iOS). */
fun rotateText(env: String) =
    "Rotate the key of $env? Every secret is re-encrypted with a new key, wrapped for the same machines; " +
        "machines removed earlier cannot read anything afterwards. Pushed at once."
