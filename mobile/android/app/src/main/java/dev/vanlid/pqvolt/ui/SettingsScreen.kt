package dev.vanlid.pqvolt.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Button
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.TextButton
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.material3.Switch
import androidx.compose.ui.platform.testTag
import dev.vanlid.pqvolt.AppLock
import dev.vanlid.pqvolt.AppLockText
import dev.vanlid.pqvolt.AppState
import dev.vanlid.pqvolt.BuildConfig
import dev.vanlid.pqvolt.Screen
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.ui.platform.LocalContext

const val ABOUT_TEXT = "pqvolt by vanlid, based on nvolt by iluxav (nvolt.io). Not affiliated with or endorsed by nvolt.io."
const val REPO_URL = "https://github.com/pqvolt/pqvolt"
/** D1: About in the dev family. */
const val DEV_ABOUT_TEXT = "Development build (dev.vanlid.pqvolt.dev): a separate app next to pqvolt, signed with the dev key, " +
    "built from develop. Its keys and data are its own."

/** GitHub fine-grained token (contents read/write on the vault repos), stored StrongBox-encrypted. */
@Composable
fun SettingsScreen(state: AppState) {
    // Review 25.4 D-L5: the typed token is dropped on every stop, like the other secret drafts.
    var token by remember(state.stops) { mutableStateOf("") }
    Column(Modifier.verticalScroll(rememberScrollState())) {
        Header(state, "Settings")
        Text(if (state.hasToken) "A token is stored." else "No token stored.", Modifier.padding(vertical = 4.dp))
        SecretTextField(
            value = token,
            onValueChange = { token = it },
            label = "GitHub token",
            singleLine = true,
            modifier = Modifier.fillMaxWidth(),
        )
        Text(
            "Fine-grained token with Contents: read and write on the vault repos only.",
            Modifier.padding(vertical = 4.dp),
        )
        ActionRow {
            Button(onClick = { state.saveToken(token); token = "" }, enabled = token.isNotBlank() && !state.busy) { Text("Save token") }
            Button(onClick = { state.saveToken("") }, enabled = state.hasToken && !state.busy) { Text("Remove token") }
        }
        Text(
            "Or scan the QR code from `pqvolt mobile link --repo <org/repo> --with-token` (repo + token).",
            Modifier.padding(top = 8.dp),
        )
        OutlinedButton(onClick = { state.startScan() }, enabled = !state.busy) { Text("Scan QR") }
        Text("Other git hosts", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(top = 24.dp))
        if (state.hosts.isEmpty()) {
            Text("No tokens for other git hosts. Adding a repo on another host asks for its token.", Modifier.padding(vertical = 4.dp))
        }
        for ((host, user) in state.hosts) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("$host (user $user)", Modifier.weight(1f))
                TextButton(onClick = { state.removeHostToken(host) }, enabled = !state.busy) { Text("Remove") }
            }
        }
        Text(
            "Each token is sent only to its own host over https. Removing a token keeps the repos (public repos still sync).",
            style = MaterialTheme.typography.bodySmall,
        )
        state.fingerprint?.let { Text("This phone's key: $it", Modifier.padding(top = 16.dp)) }

        DeviceIconPacks(state)

        Text("Release data", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(top = 24.dp))
        OutlinedButton(onClick = { state.fetchReleaseData() }, enabled = !state.busy, modifier = Modifier.testTag(UPDATE_RELEASE_DATA_TAG)) {
            Text("Update release data")
        }
        Text(
            "Fetches the signed list of git hosts' SSH host keys and downloadable icon packs from the pqvolt releases. Only when you tap; " +
                "it is checked against pqvolt's release keys and never replaces a newer copy.",
            style = MaterialTheme.typography.bodySmall,
        )

        AppLockSetting(state.appLock)
        // rc2: per-repo tokens (https repos only: an SSH repo uses its deploy key). Here, not on the repo screen: that
        // screen does not scroll and its project list needs the room on small phones. Below the other sections: it can be long.
        val httpsRepos = state.repos.filter { state.isHttpsRepo(it.url) }
        if (httpsRepos.isNotEmpty()) {
            Text("Token for one repo", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(top = 24.dp))
            for (r in httpsRepos) RepoTokenRow(state, r.id, r.url)
            Text(
                "Safest: a fine-grained token limited to that one repo. It is sent only to that repo over https, before the " +
                    "host token. Without one, the host token is used.",
                style = MaterialTheme.typography.bodySmall,
            )
        }

        Text("About", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(top = 24.dp))
        Text(ABOUT_TEXT, Modifier.padding(vertical = 4.dp))
        Text("Version ${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})", style = MaterialTheme.typography.bodySmall)
        UpdateSection(state.updates)
        if (LocalDevFamily.current) Text(DEV_ABOUT_TEXT, style = MaterialTheme.typography.bodySmall)
        val uri = LocalUriHandler.current
        TextButton(onClick = { uri.openUri(REPO_URL) }) { Text(REPO_URL) }
        Text("Questions and issues: open an issue there.", style = MaterialTheme.typography.bodySmall)
        TextButton(onClick = { state.open(Screen.License) }) { Text("License") }
    }
}

const val APP_LOCK_TAG = "appLockSwitch"
const val REPO_TOKEN_LINE_TAG = "repoTokenLine:"

/**
 * rc2: the token of ONE https repo: set / not set, never the value. The typed token is dropped on save, cancel and
 * every stop, like the other token fields.
 */
@Composable
private fun RepoTokenRow(state: AppState, repoId: String, url: String) {
    var editing by remember(url, state.stops) { mutableStateOf(false) }
    var user by remember(url, state.stops) { mutableStateOf("") }
    var token by remember(url, state.stops) { mutableStateOf("") }
    val stored = state.repoTokenUsers[url]
    val close = { token = ""; user = ""; editing = false }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(
            when {
                stored == null -> "$repoId: not set"
                stored.isEmpty() -> "$repoId: set"
                else -> "$repoId: set (user $stored)"
            },
            Modifier.weight(1f).testTag(REPO_TOKEN_LINE_TAG + repoId),
        )
        if (!editing) {
            TextButton(onClick = { editing = true }, enabled = !state.busy) { Text(if (stored == null) "Add token" else "Replace token") }
            if (stored != null) TextButton(onClick = { state.removeRepoToken(url) }, enabled = !state.busy) { Text("Remove") }
        }
    }
    if (!editing) return
    Text(url, style = MaterialTheme.typography.bodySmall)
    OutlinedTextField(
        value = user,
        onValueChange = { user = it },
        label = { Text("User name") },
        placeholder = { Text("host default") },
        singleLine = true,
        modifier = Modifier.fillMaxWidth(),
    )
    SecretTextField(
        value = token,
        onValueChange = { token = it },
        label = "Repo token",
        singleLine = true,
        modifier = Modifier.fillMaxWidth(),
    )
    ActionRow {
        Button(onClick = { state.saveRepoToken(url, user, token); close() }, enabled = token.isNotBlank() && !state.busy) {
            Text("Save repo token")
        }
        TextButton(onClick = close) { Text("Cancel") }
    }
}

/** Settings > Lock app with fingerprint (rc1 A11): off by default; turning it on asks once first. */
@Composable
private fun AppLockSetting(lock: AppLock) {
    Text("App lock", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(top = 24.dp))
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(AppLockText.TOGGLE, Modifier.weight(1f))
        Switch(
            checked = lock.enabled,
            onCheckedChange = { lock.setLockEnabled(it) },
            enabled = !lock.prompting,
            modifier = Modifier.testTag(APP_LOCK_TAG),
        )
    }
    lock.settingMessage?.let { Text(it, color = MaterialTheme.colorScheme.error) }
    Text(AppLockText.FOOTER, style = MaterialTheme.typography.bodySmall)
}

const val GET_PACKS_TAG = "getMorePacks"
const val UPDATE_RELEASE_DATA_TAG = "updateReleaseData"
const val IMPORT_DEVICE_PACK_TAG = "importDevicePack"
const val DEVICE_PACK_TAG = "devicePack:"

/** Settings > Icon packs (IC5): packs kept on this phone, for every environment's OTP entries. */
@Composable
private fun DeviceIconPacks(state: AppState) {
    val context = LocalContext.current
    val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) state.importDevicePackFrom { readPicked(context, uri, AppState.MAX_DEVICE_PACK_BYTES, "icon pack") }
    }
    Text("Icon packs", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(top = 24.dp))
    if (state.devicePacks.isEmpty()) {
        Text("No icon pack on this phone.", Modifier.padding(vertical = 4.dp))
    }
    for (p in state.devicePacks) {
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.testTag(DEVICE_PACK_TAG + p.uuid)) {
            Text(p.line + if (p.error.isNotEmpty()) " (${p.error})" else "", Modifier.weight(1f))
            TextButton(onClick = { state.removeDevicePack(p.uuid) }, enabled = !state.busy) { Text("Remove") }
        }
    }
    OutlinedButton(onClick = { pick.launch(arrayOf("application/zip", "application/octet-stream")) }, enabled = !state.busy, modifier = Modifier.testTag(IMPORT_DEVICE_PACK_TAG)) {
        Text("Import icon pack...")
    }
    OutlinedButton(onClick = { state.open(Screen.IconCatalog) }, enabled = !state.busy, modifier = Modifier.testTag(GET_PACKS_TAG)) {
        Text("Get more icon packs")
    }
    Text(
        "A ZIP of icons (at most 20 MB), kept on this phone only. An entry's own icon, then its environment's packs, come first.",
        style = MaterialTheme.typography.bodySmall,
    )
}
