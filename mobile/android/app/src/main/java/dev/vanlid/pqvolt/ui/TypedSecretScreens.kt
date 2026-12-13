package dev.vanlid.pqvolt.ui

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import dev.vanlid.pqvolt.AppState
import dev.vanlid.pqvolt.Screen
import dev.vanlid.pqvolt.vault.SecretEntry
import dev.vanlid.pqvolt.vault.humanSize

// rc2 F1 and IC5: the secrets that are not text. Nothing is decoded or shown until the user asks (Save, Export), and
// the same unlock as Reveal comes first.

const val FILE_INFO_TAG = "fileInfo"
const val SAVE_FILE_TAG = "saveFile"
const val PACK_INFO_TAG = "packInfo"
const val PACK_REPLACE_TAG = "packReplace"
const val PACK_REMOVE_TAG = "packRemove"
const val PACK_EXPORT_TAG = "packExport"

/** The secret screen of a typed secret: by type, never a text view. */
@Composable
fun TypedSecretScreen(state: AppState, s: Screen.Secret, type: SecretEntry) {
    val key = requireNotNull(s.key)
    var confirmDelete by remember(s) { mutableStateOf(false) }
    Column(Modifier.verticalScroll(rememberScrollState())) {
        Header(state, key, "${s.repoId} · ${s.project.ifEmpty { "(project vault)" }} · ${s.env}")
        when {
            type.isOtp -> OtpDetail(state, s)
            type.isFile -> {
                FileDetail(state, s, type)
                DeleteSecretRow(state, s, confirmDelete) { confirmDelete = it }
            }
            type.isIconPack -> {
                IconPackDetail(state, s, type)
                DeleteSecretRow(state, s, confirmDelete) { confirmDelete = it }
            }
            else -> {
                Text(AppState.UNSUPPORTED_TYPE, Modifier.padding(vertical = 8.dp), color = MaterialTheme.colorScheme.error)
                DeleteSecretRow(state, s, confirmDelete) { confirmDelete = it }
            }
        }
    }
}

/** A suggested file name for the Save dialog: the stored name without any path part. */
fun safeFileName(name: String, fallback: String): String =
    name.substringAfterLast('/').substringAfterLast('\\').trim().trim('.').ifEmpty { fallback }

/** "File: name, size" and Save to Files (the destination is chosen first, then the unlock, then the bytes are written). */
@Composable
private fun FileDetail(state: AppState, s: Screen.Secret, type: SecretEntry) {
    val context = LocalContext.current
    val info = state.fileInfo
    val name = info?.name ?: type.name
    val line = info?.line ?: dev.vanlid.pqvolt.vault.FileInfo(type.name, type.size).line
    val save = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/octet-stream")) { uri ->
        if (uri != null) state.saveBytes(s, "file ${name.ifEmpty { s.key.orEmpty() }}") { writePicked(context, uri, it) }
    }
    Text(line, Modifier.padding(vertical = 8.dp).testTag(FILE_INFO_TAG), style = MaterialTheme.typography.bodyLarge)
    Text(
        "A file is never shown as text. Save to Files asks for your fingerprint, then writes it where you choose.",
        style = MaterialTheme.typography.bodySmall,
    )
    Button(
        onClick = { save.launch(safeFileName(name, s.key.orEmpty())) },
        enabled = !state.busy,
        modifier = Modifier.padding(top = 8.dp).testTag(SAVE_FILE_TAG),
    ) { Text("Save to Files") }
}

/** "Icon pack: name, N icons" with Replace, Remove and Export (the pack's ZIP). */
@Composable
private fun IconPackDetail(state: AppState, s: Screen.Secret, type: SecretEntry) {
    val key = requireNotNull(s.key)
    val context = LocalContext.current
    var confirmRemove by remember(s) { mutableStateOf(false) }
    val export = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/zip")) { uri ->
        if (uri != null) state.saveBytes(s, "icon pack $key") { writePicked(context, uri, it) }
    }
    val replace = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) state.replaceIconPackFrom(s) { readPicked(context, uri, AppState.MAX_PACK_BYTES, "icon pack") }
    }
    Text(state.packLineFor(key).ifEmpty { type.label }, Modifier.padding(vertical = 8.dp).testTag(PACK_INFO_TAG), style = MaterialTheme.typography.bodyLarge)
    Text("${humanSize(type.size)}. Entries choose their icon from the packs of their environment, then of this phone.", style = MaterialTheme.typography.bodySmall)
    FlowActionRow {
        OutlinedButton(onClick = { replace.launch(arrayOf("application/zip", "application/octet-stream")) }, enabled = !state.busy, modifier = Modifier.testTag(PACK_REPLACE_TAG)) { Text("Replace") }
        OutlinedButton(onClick = { export.launch("$key.zip") }, enabled = !state.busy, modifier = Modifier.testTag(PACK_EXPORT_TAG)) { Text("Export") }
        OutlinedButton(onClick = { confirmRemove = true }, enabled = !state.busy, modifier = Modifier.testTag(PACK_REMOVE_TAG)) { Text("Remove") }
    }
    if (confirmRemove) {
        AlertDialog(
            onDismissRequest = { confirmRemove = false },
            title = { Text("Remove $key?") },
            text = { Text("The icon pack is removed locally; Push publishes it. Entries using its icons show their default icon.") },
            confirmButton = { TextButton(onClick = { confirmRemove = false; state.removeIconPack(s) }) { Text("Remove", color = MaterialTheme.colorScheme.error) } },
            dismissButton = { TextButton(onClick = { confirmRemove = false }) { Text("Cancel") } },
        )
    }
}
