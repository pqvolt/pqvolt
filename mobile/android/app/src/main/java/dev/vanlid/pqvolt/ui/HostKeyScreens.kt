package dev.vanlid.pqvolt.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import dev.vanlid.pqvolt.AppState

const val HOST_KEY_OLD_TAG = "hostKeyOld"
const val HOST_KEY_NEW_TAG = "hostKeyNew"
const val HOST_KEY_NOT_LISTED_TAG = "hostKeyNotListed"
const val HOST_KEY_TRUST_TAG = "hostKeyTrust"
const val HOST_KEY_CANCEL_TAG = "hostKeyCancel"

/**
 * rc2 K2: a sync or push stopped because the server presents another SSH host key than the one pinned. Shows both keys
 * (type and SHA256 fingerprint) and a strong warning; Cancel keeps the old pin and leaves the sync stopped; "Trust the
 * new key" asks for the fingerprint (BIOMETRIC_STRONG, as Reveal does) before Go re-pins it.
 */
@Composable
fun HostKeyChangedScreen(state: AppState, r: AppState.HostKeyReview) {
    val k = r.key
    Column(Modifier.verticalScroll(rememberScrollState())) {
        Text("Host key changed", style = MaterialTheme.typography.headlineSmall, color = MaterialTheme.colorScheme.error)
        Text("${r.repoId} · ${k.host}", style = MaterialTheme.typography.bodySmall)
        Text(
            "WARNING: the server ${k.host} now presents a different SSH host key than the one this repo pinned. This can be a " +
                "legitimate key change by the host, or someone between you and the server. The sync is stopped. Trust the new " +
                "key only after you checked its fingerprint with the host.",
            Modifier.padding(vertical = 8.dp),
            color = MaterialTheme.colorScheme.error,
        )
        if (k.listed && (!k.inList || k.pinned != "changed")) {
            Text(
                "The new key is NOT in the signed list of this host's keys. Updating the release data (Settings) may show it is a " +
                    "real rotation.",
                Modifier.padding(bottom = 8.dp).testTag(HOST_KEY_NOT_LISTED_TAG),
                style = MaterialTheme.typography.titleSmall,
            )
        }
        if (k.pinned == "changed") {
            Text("Pinned (old)", style = MaterialTheme.typography.titleSmall)
            Text("${k.pinnedType}\n${k.pinnedFingerprint}", Modifier.testTag(HOST_KEY_OLD_TAG), fontFamily = FontFamily.Monospace)
        } else {
            // The server still presents the pinned key, but the signed list of this host's keys no longer has it.
            Text(
                "The server still presents the key this repo pinned, but the signed list of ${k.host}'s keys no longer has it " +
                    "(it may have been revoked). Update the release data, or check with the host.",
                Modifier.testTag(HOST_KEY_OLD_TAG),
                style = MaterialTheme.typography.titleSmall,
            )
        }
        Text(if (k.pinned == "changed") "Presented now (new)" else "Presented now (same as pinned)", Modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleSmall)
        Text("${k.type}\n${k.fingerprint}", Modifier.testTag(HOST_KEY_NEW_TAG), fontFamily = FontFamily.Monospace)
        state.message?.let { Text(it.text, Modifier.padding(top = 8.dp), color = MaterialTheme.colorScheme.error) }
        ActionRow {
            OutlinedButton(onClick = { state.cancelHostKeyReview() }, modifier = Modifier.testTag(HOST_KEY_CANCEL_TAG)) { Text("Cancel") }
            Button(onClick = { state.trustNewHostKey() }, enabled = !state.busy, modifier = Modifier.testTag(HOST_KEY_TRUST_TAG)) { Text("Trust the new key") }
        }
        Text("Trusting asks for your fingerprint first.", style = MaterialTheme.typography.bodySmall)
    }
}

/** Host key changes the signed release data confirmed (Go queues them during syncs). */
@Composable
fun SshNoticesDialog(state: AppState) {
    if (state.notices.isEmpty()) return
    AlertDialog(
        onDismissRequest = { state.dismissNotices() },
        title = { Text("SSH host key notice") },
        text = { Column(Modifier.verticalScroll(rememberScrollState())) { state.notices.forEach { Text(it, Modifier.padding(bottom = 8.dp)) } } },
        confirmButton = { TextButton(onClick = { state.dismissNotices() }) { Text("OK") } },
    )
}

const val CATALOG_PACK_TAG = "catalogPack:"
const val CATALOG_DOWNLOAD_TAG = "catalogDownload:"
const val CATALOG_UPDATE_TAG = "catalogUpdateData"

/** Settings > Icon packs > Get more icon packs (IC3): the signed list; every download is a tap. */
@Composable
fun IconCatalogScreen(state: AppState) {
    val uri = LocalUriHandler.current
    Column(Modifier.verticalScroll(rememberScrollState())) {
        Header(state, "Get more icon packs")
        Text(
            "Packs from the signed release data. Nothing is downloaded until you tap Download; the file is checked (size, SHA-256, pack id and version) before it is installed on this phone.",
            style = MaterialTheme.typography.bodySmall,
        )
        OutlinedButton(onClick = { state.fetchReleaseData() }, enabled = !state.busy, modifier = Modifier.padding(vertical = 8.dp).testTag(CATALOG_UPDATE_TAG)) {
            Text("Update release data")
        }
        if (state.catalog.isEmpty()) Text("No icon pack is listed. Update the release data to refresh the list.")
        state.catalog.forEach { p ->
            Column(Modifier.fillMaxWidth().padding(vertical = 8.dp).testTag(CATALOG_PACK_TAG + p.uuid)) {
                Text(p.name, style = MaterialTheme.typography.titleMedium)
                Text(p.detail, style = MaterialTheme.typography.bodySmall)
                Text(p.status, style = MaterialTheme.typography.bodySmall)
                if (p.homepage.startsWith("https://")) TextButton(onClick = { uri.openUri(p.homepage) }) { Text(p.homepage) }
                if (state.downloading == p.uuid) LinearProgressIndicator(Modifier.fillMaxWidth().padding(vertical = 4.dp))
                OutlinedButton(onClick = { state.downloadPack(p) }, enabled = !state.busy, modifier = Modifier.testTag(CATALOG_DOWNLOAD_TAG + p.uuid)) { Text(p.button) }
            }
        }
    }
}
