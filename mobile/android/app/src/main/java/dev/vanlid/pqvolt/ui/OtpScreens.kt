package dev.vanlid.pqvolt.ui

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import dev.vanlid.pqvolt.AppState
import dev.vanlid.pqvolt.OtpScanTarget
import dev.vanlid.pqvolt.Screen
import dev.vanlid.pqvolt.vault.IconPackInfo
import dev.vanlid.pqvolt.vault.OtpExport
import dev.vanlid.pqvolt.vault.PackIcon
import kotlinx.coroutines.delay

// rc2 O9 (OTP) and IC4/IC5 (icons). The codes shown here are the current one-time codes only; a seed appears
// only after an explicit Reveal, in "Show as QR" and in the export (every screen is FLAG_SECURE, MainActivity).

const val OTP_ROW_TAG = "otpRow:"
const val OTP_CODE_TAG = "otpCode:"
const val OTP_RING_TAG = "otpRing:"
const val OTP_DETAILS_TAG = "otpDetails:"
const val OTP_QR_TAG = "otpQr"
const val OTP_EXPORT_QR_TAG = "otpExportQr"
const val OTP_LINK_FIELD_LABEL = "OTP link"
const val OTP_TEXT_FIELD_LABEL = "OTP import text"

/** The OTP QR warning (the same meaning as the token QR's). */
const val OTP_QR_WARNING =
    "WARNING: this QR code contains the secret seed of this OTP entry. Anyone who photographs it (or this " +
        "screen) can create its codes. Scan it only with your own device."

/** Runs [AppState.tickOtp] once a second while an OTP entry of the open environment is listed. */
@Composable
fun OtpTicker(state: AppState) {
    val on = state.hasOtp
    LaunchedEffect(on) {
        if (on) while (true) {
            state.tickOtp()
            delay(1000)
        }
    }
}

/** The countdown ring: the seconds left in this code's period. */
@Composable
private fun CountdownRing(secondsLeft: Int, period: Int, tag: String) {
    val total = period.coerceAtLeast(1)
    Box(
        Modifier.size(40.dp).testTag(tag).semantics {
            contentDescription = "Code ends in $secondsLeft seconds"
            stateDescription = "$secondsLeft of $total"
        },
        contentAlignment = Alignment.Center,
    ) {
        CircularProgressIndicator(progress = { (secondsLeft.toFloat() / total).coerceIn(0f, 1f) }, modifier = Modifier.fillMaxSize(), strokeWidth = 3.dp)
        Text(secondsLeft.toString(), style = MaterialTheme.typography.labelSmall)
    }
}

/**
 * One OTP entry as a row: icon, "Issuer: account", the current code, the countdown ring. A tap copies the code
 * ([onCopy], the default action); [onDetails] (null: none) opens the entry. Never shows a seed.
 */
@Composable
fun OtpRow(state: AppState, key: String, onCopy: (String) -> Unit, onDetails: (() -> Unit)?) {
    val st = state.otp[key]
    val icon = state.otpIcons[key]
    val title = st?.entry?.title ?: state.typeOf(key)?.label?.ifEmpty { key } ?: key
    val left = if (st == null) 0 else (((st.expiresAtMs - state.nowMs).coerceAtLeast(0) + 999) / 1000).toInt()
    Row(
        Modifier.fillMaxWidth()
            .clickable(enabled = st != null, onClickLabel = "Copy code") { st?.let { onCopy(it.entry.code) } }
            .padding(vertical = 10.dp)
            .testTag(OTP_ROW_TAG + key),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        IconTile(icon?.png, icon?.letter?.ifEmpty { null } ?: title, 40.dp, "Icon of $title")
        Column(Modifier.weight(1f).padding(horizontal = 12.dp)) {
            Text(title, style = MaterialTheme.typography.bodyLarge)
            Text(
                st?.entry?.spaced ?: "••••••",
                Modifier.testTag(OTP_CODE_TAG + key),
                style = MaterialTheme.typography.titleLarge,
                fontFamily = FontFamily.Monospace,
            )
            state.otpErrors[key]?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error) }
        }
        if (st != null) CountdownRing(left, st.entry.period, OTP_RING_TAG + key)
        if (onDetails != null) TextButton(onClick = onDetails, modifier = Modifier.testTag(OTP_DETAILS_TAG + key)) { Text("Details") }
    }
}

/** A secret of type OTP: its row, Copy / Show as QR / Reveal seed, Change icon, Delete. */
@Composable
fun OtpDetail(state: AppState, s: Screen.Secret) {
    val key = requireNotNull(s.key)
    val context = LocalContext.current
    val revealed = state.revealed
    var confirmDelete by remember(s) { mutableStateOf(false) }
    OtpTicker(state)
    OtpRow(state, key, onCopy = { copyCode(state, context, it) }, onDetails = null)
    state.otp[key]?.entry?.let {
        Text(
            "${it.algorithm} · ${it.digits} digits · ${it.period} s" + if (it.steam) " · Steam" else "",
            style = MaterialTheme.typography.bodySmall,
        )
    }
    FlowActionRow {
        OutlinedButton(onClick = { state.otp[key]?.let { copyCode(state, context, it.entry.code) } }, enabled = state.otp[key] != null) { Text("Copy code") }
        OutlinedButton(onClick = { state.open(Screen.OtpQr(s.repoId, s.project, s.env, key)) }, enabled = !state.busy) { Text("Show as QR") }
        OutlinedButton(onClick = { state.open(Screen.ChangeIcon(s.repoId, s.project, s.env, key)) }, enabled = !state.busy) { Text("Change icon") }
    }
    if (revealed == null) {
        ActionRow {
            Button(onClick = { state.revealSeed(s) }, enabled = !state.busy) { Text("Reveal seed") }
            OutlinedButton(onClick = { state.revealLink(s) }, enabled = !state.busy) { Text("Reveal full link") }
        }
    } else {
        Text(revealed, Modifier.padding(vertical = 8.dp), fontFamily = FontFamily.Monospace)
        Text("Hidden again in 30 s. Copied values leave the clipboard after 60 s.", style = MaterialTheme.typography.bodySmall)
        ActionRow {
            OutlinedButton(onClick = { SecretClipboard.copy(context, revealed) }) { Text("Copy") }
            OutlinedButton(onClick = { state.hide() }) { Text("Hide") }
        }
    }
    DeleteSecretRow(state, s, confirmDelete) { confirmDelete = it }
}

/** Copies a code (sensitive clip, cleared after 60 s) and says so. */
private fun copyCode(state: AppState, context: android.content.Context, code: String) {
    SecretClipboard.copy(context, code)
    state.showInfo("Code copied. The clipboard clears in 60 s.")
}

/** Delete with its confirmation, as on the plain secret screen. */
@Composable
fun DeleteSecretRow(state: AppState, s: Screen.Secret, confirming: Boolean, setConfirming: (Boolean) -> Unit) {
    val key = s.key ?: return
    if (!confirming) {
        TextButton(onClick = { setConfirming(true) }, enabled = !state.busy) { Text("Delete") }
    } else {
        Text("Delete $key? It is removed locally; Push publishes it.")
        ActionRow {
            Button(onClick = { setConfirming(false); state.delete(s) }) { Text("Yes, delete") }
            TextButton(onClick = { setConfirming(false) }) { Text("Cancel") }
        }
    }
}

/** "Show as QR": the entry's otpauth:// link as a QR code; the link itself is never shown or described. */
@Composable
fun OtpQrScreen(state: AppState, s: Screen.OtpQr) {
    Header(state, "Show as QR", "${s.repoId} · ${s.key}")
    Column(Modifier.verticalScroll(rememberScrollState())) {
        state.otpQrUri?.let { uri ->
            QrCode(
                uri,
                Modifier.padding(vertical = 8.dp).size(280.dp).align(Alignment.CenterHorizontally).testTag(OTP_QR_TAG)
                    .semantics { contentDescription = "QR code" },
            )
        }
        Text(OTP_QR_WARNING, color = MaterialTheme.colorScheme.error, modifier = Modifier.padding(vertical = 8.dp))
        Text(
            "Scan it with an authenticator app (or the pqvolt app: Add OTP > Scan QR). The code leaves the screen when you leave it.",
            style = MaterialTheme.typography.bodySmall,
        )
    }
}

/** Add OTP: scan or paste an otpauth:// link, check what it holds, then add. */
@Composable
fun AddOtpScreen(state: AppState, s: Screen.AddOtp) {
    var uri by remember(s, state.stops) { mutableStateOf("") }
    var key by remember(s, state.stops) { mutableStateOf("") }
    var replace by remember(s, state.stops) { mutableStateOf(false) }
    val scanned = state.scannedOtp
    LaunchedEffect(scanned) {
        if (scanned != null) {
            uri = state.takeScannedOtp().orEmpty()
            key = ""
            state.previewOtp(uri)
        }
    }
    val preview = state.otpPreview
    LaunchedEffect(preview) {
        if (preview != null && key.isEmpty()) key = state.suggestOtpKey(preview)
    }
    Column(Modifier.verticalScroll(rememberScrollState())) {
        Header(state, "Add OTP", "${s.repoId} · ${envTitle(s.project, s.env)}")
        Text(
            "Scan the QR code from the service, or paste its otpauth:// link. It holds the seed, so it is masked.",
            style = MaterialTheme.typography.bodySmall,
        )
        SecretTextField(
            value = uri,
            onValueChange = { uri = it; key = ""; state.clearOtpPreview() },
            label = "OTP link",
            modifier = Modifier.fillMaxWidth().padding(vertical = 8.dp),
        )
        ActionRow {
            OutlinedButton(onClick = { state.startOtpScan(OtpScanTarget.ADD) }, enabled = !state.busy) { Text("Scan QR") }
            Button(onClick = { state.previewOtp(uri) }, enabled = uri.isNotBlank() && !state.busy) { Text("Check") }
        }
        if (preview != null) {
            Card(Modifier.fillMaxWidth().padding(vertical = 8.dp)) {
                Column(Modifier.padding(12.dp)) {
                    Text(listOf(preview.issuer, preview.account).filter { it.isNotEmpty() }.joinToString(": ").ifEmpty { preview.name }, style = MaterialTheme.typography.titleMedium)
                    Text(
                        "${preview.algorithm} · ${preview.digits} digits · ${preview.period} s" + if (preview.steam) " · Steam" else "",
                        style = MaterialTheme.typography.bodySmall,
                    )
                    if (preview.icon.isNotEmpty()) Text("Icon: ${preview.icon}", style = MaterialTheme.typography.bodySmall)
                    if (preview.hasImage) Text("Contains its own small image: kept.", style = MaterialTheme.typography.bodySmall)
                    if (preview.ignored.isNotEmpty()) {
                        Text("Not stored: " + preview.ignored.joinToString(", "), style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
            OutlinedTextField(
                value = key,
                onValueChange = { key = it },
                label = { Text("Key name") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth(),
            )
            Row(Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                Text("Replace an entry of this name", Modifier.weight(1f))
                Switch(checked = replace, onCheckedChange = { replace = it })
            }
            Button(onClick = { state.addOtp(s, key.trim(), uri, replace) }, enabled = key.isNotBlank() && !state.busy) { Text("Add OTP entry") }
        }
    }
}

/** Import: otpauth-migration:// and otpauth:// links, or an unencrypted Aegis JSON export. */
@Composable
fun ImportOtpScreen(state: AppState, s: Screen.ImportOtp) {
    var text by remember(s, state.stops) { mutableStateOf("") }
    var prefix by remember(s) { mutableStateOf("OTP_") }
    val scanned = state.scannedOtp
    LaunchedEffect(scanned) {
        if (scanned != null) {
            val t = state.takeScannedOtp().orEmpty()
            text = if (text.isEmpty()) t else text + "\n" + t
            state.clearOtpImportPreview()
        }
    }
    val preview = state.otpImportPreview
    val result = state.otpImportResult
    Column(Modifier.verticalScroll(rememberScrollState())) {
        Header(state, "Import OTP", "${s.repoId} · ${envTitle(s.project, s.env)}")
        if (result != null) {
            Text(result.summary, Modifier.padding(vertical = 4.dp))
            result.added.forEach { Text("Added ${it.key} (${it.name})", style = MaterialTheme.typography.bodySmall) }
            result.refused.forEach { Text("Refused ${it.name}: ${it.error}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error) }
            result.warnings.forEach { Text(it, style = MaterialTheme.typography.bodySmall) }
            Button(onClick = { state.back() }, modifier = Modifier.padding(top = 8.dp)) { Text("Done") }
            return@Column
        }
        Text(
            "Paste otpauth-migration:// or otpauth:// links (one per line) or an unencrypted Aegis JSON export, or scan " +
                "an authenticator's export QR code. The text holds seeds, so it is masked.",
            style = MaterialTheme.typography.bodySmall,
        )
        SecretTextField(
            value = text,
            onValueChange = { text = it; state.clearOtpImportPreview() },
            label = "OTP import text",
            modifier = Modifier.fillMaxWidth().padding(vertical = 8.dp),
        )
        OutlinedTextField(
            value = prefix,
            onValueChange = { prefix = it; state.clearOtpImportPreview() },
            label = { Text("Key prefix") },
            singleLine = true,
            modifier = Modifier.fillMaxWidth(),
        )
        ActionRow {
            OutlinedButton(onClick = { state.startOtpScan(OtpScanTarget.IMPORT) }, enabled = !state.busy) { Text("Scan QR") }
            Button(onClick = { state.previewOtpImport(text, prefix) }, enabled = text.isNotBlank() && !state.busy) { Text("Check") }
        }
        if (preview != null) {
            Text("${preview.ok.size} of ${preview.entries.size} entries can be imported", Modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleSmall)
            preview.entries.forEach {
                if (it.error.isEmpty()) Text("${it.key}  (${it.name})", style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
                else Text("${it.name}: ${it.error}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }
            preview.warnings.forEach { Text(it, style = MaterialTheme.typography.bodySmall) }
            Text("Entries whose key name already exists are kept as they are, never replaced.", style = MaterialTheme.typography.bodySmall)
            Button(
                onClick = { state.importOtp(s, text, prefix) },
                enabled = preview.ok.isNotEmpty() && !state.busy,
                modifier = Modifier.padding(top = 8.dp),
            ) { Text("Import ${preview.ok.size} OTP entr${if (preview.ok.size == 1) "y" else "ies"}") }
        }
    }
}

/**
 * Export OTP codes of a project's environments: pick the environments, check what would be exported (no seed), then
 * confirm; the otpauth-migration QR codes ("1 of N") follow. Unlocking each environment is the same fingerprint as
 * Reveal. Entries the format cannot carry are listed by name, never converted.
 */
@Composable
fun OtpExportScreen(state: AppState, s: Screen.OtpExport) {
    val checked = remember(state.exportEnvs) { mutableStateListOf<String>().apply { addAll(state.exportEnvs) } }
    val preview = state.otpExportPreview
    val codes = state.otpExportCodes
    Column(Modifier.verticalScroll(rememberScrollState())) {
        Header(state, "Export OTP codes", "${s.repoId} · ${s.project.ifEmpty { "(project vault)" }}")
        if (codes != null) {
            OtpExportCodes(state, codes)
            return@Column
        }
        Text(
            "Makes otpauth-migration QR codes of the OTP entries in these environments, for another authenticator app. " +
                "Each environment is unlocked first (your fingerprint).",
            style = MaterialTheme.typography.bodySmall,
        )
        state.exportEnvs.forEach { env ->
            Row(
                Modifier.fillMaxWidth().clickable(enabled = preview == null) { if (env in checked) checked.remove(env) else checked.add(env) },
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Checkbox(checked = env in checked, onCheckedChange = null, enabled = preview == null)
                Text(env, Modifier.padding(start = 8.dp, top = 8.dp, bottom = 8.dp))
            }
        }
        if (preview == null) {
            Button(
                onClick = { state.previewOtpExport(s, state.exportEnvs.filter { it in checked }) },
                enabled = checked.isNotEmpty() && !state.busy,
                modifier = Modifier.padding(top = 8.dp),
            ) { Text("Check export") }
        } else {
            ExportPreviewCard(preview)
            ActionRow {
                Button(
                    onClick = { state.confirmOtpExport(s, state.exportEnvs.filter { it in checked }) },
                    enabled = preview.count > 0 && !state.busy,
                ) { Text("Export") }
                TextButton(onClick = { state.cancelOtpExport() }) { Text("Cancel") }
            }
        }
    }
}

@Composable
private fun ExportPreviewCard(p: OtpExport) {
    Card(Modifier.fillMaxWidth().padding(vertical = 8.dp)) {
        Column(Modifier.padding(12.dp)) {
            if (p.count > 0) Text(p.question) else Text("There is no OTP entry to export in these environments.")
            LeftOutList(p)
            if (p.skippedEnvironments.isNotEmpty()) {
                Text("Not unlocked, skipped: " + p.skippedEnvironments.joinToString(", "), Modifier.padding(top = 8.dp), style = MaterialTheme.typography.bodySmall)
            }
            if (p.notOtp.isNotEmpty()) {
                Text("Plain otpauth:// values, not exported: " + p.notOtp.joinToString(", "), Modifier.padding(top = 8.dp), style = MaterialTheme.typography.bodySmall)
            }
        }
    }
}

/** The entries the export left out, one by one, by name. */
@Composable
private fun LeftOutList(p: OtpExport) {
    if (p.leftOut.isEmpty()) return
    Text("Left out (the format cannot carry them):", Modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleSmall)
    p.leftOut.forEach { Text("${it.label}: ${it.reason}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error) }
}

/** The "1 of N" QR codes; the links (seeds) leave with the screen. */
@Composable
private fun androidx.compose.foundation.layout.ColumnScope.OtpExportCodes(state: AppState, codes: OtpExport) {
    var index by remember(codes) { mutableIntStateOf(0) }
    val n = codes.uris.size
    Text("QR code ${index + 1} of $n", Modifier.padding(vertical = 4.dp), style = MaterialTheme.typography.titleMedium)
    QrCode(
        codes.uris[index],
        Modifier.padding(vertical = 8.dp).size(280.dp).align(Alignment.CenterHorizontally).testTag(OTP_EXPORT_QR_TAG)
            .semantics { contentDescription = "QR code ${index + 1} of $n" },
    )
    ActionRow {
        OutlinedButton(onClick = { index-- }, enabled = index > 0) { Text("Previous") }
        OutlinedButton(onClick = { index++ }, enabled = index < n - 1) { Text("Next") }
        Button(onClick = { state.closeOtpExport() }) { Text("Done") }
    }
    Text(OTP_QR_WARNING, color = MaterialTheme.colorScheme.error, modifier = Modifier.padding(vertical = 4.dp))
    Text("Scan every code, in order, with the other app. ${codes.count} accounts in $n code${if (n == 1) "" else "s"}.", style = MaterialTheme.typography.bodySmall)
    LeftOutList(codes)
}

/**
 * Change icon: an icon of an installed pack, an own image from Photos or Files (scaled to at most 128 px first),
 * or Reset to the default (issuer, then the first letter).
 */
@Composable
fun ChangeIconScreen(state: AppState, s: Screen.ChangeIcon) {
    val context = LocalContext.current
    val open = state.packIconsFor
    val pickImage = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { uri ->
        if (uri != null) state.useOwnImage(s) { readPicked(context, uri, OWN_IMAGE_READ_MAX, "image").let(OtpImage::scaleToPng) }
    }
    Column(Modifier.fillMaxSize()) {
        Header(state, "Change icon", "${s.repoId} · ${s.key}")
        ActionRow {
            OutlinedButton(onClick = { pickImage.launch("image/*") }, enabled = !state.busy) { Text("Choose own image") }
            OutlinedButton(onClick = { state.resetIcon(s) }, enabled = !state.busy) { Text("Reset icon") }
        }
        if (open == null) {
            Text("Icon packs", Modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleMedium)
            if (state.iconPacks.isEmpty()) {
                Text(
                    "No icon pack is installed. Add one in this environment (Keys > Add icon pack) or on this phone (Settings > Icon packs).",
                    style = MaterialTheme.typography.bodySmall,
                )
            }
            state.iconPacks.forEach { p ->
                Column(Modifier.fillMaxWidth().clickable(enabled = !state.busy) { state.openPack(s, p) }.padding(vertical = 12.dp)) {
                    Text(p.line, style = MaterialTheme.typography.bodyLarge)
                    Text(if (p.isVault) "this environment" else "this phone", style = MaterialTheme.typography.bodySmall)
                }
                HorizontalDivider()
            }
        } else {
            Row(verticalAlignment = Alignment.CenterVertically) {
                TextButton(onClick = { state.closePack() }) { Text("Packs") }
                Text(open.line, Modifier.weight(1f), style = MaterialTheme.typography.titleSmall)
            }
            LazyVerticalGrid(GridCells.Adaptive(72.dp), Modifier.weight(1f).testTag(ICON_GRID_TAG)) {
                items(state.packIcons, key = { it.filename }) { icon -> PackIconCell(state, s, open, icon) }
            }
        }
    }
}

const val ICON_GRID_TAG = "iconGrid"
const val ICON_CELL_TAG = "iconCell:"
/** An own image is read at most this far (it is scaled to a few KB right away). */
private const val OWN_IMAGE_READ_MAX = 12 * 1024 * 1024

@Composable
private fun PackIconCell(state: AppState, s: Screen.ChangeIcon, pack: IconPackInfo, icon: PackIcon) {
    val ref = icon.ref(pack.uuid)
    val png by produceState<ByteArray?>(null, ref) { value = state.iconThumb(s, ref) }
    val label = icon.name.ifEmpty { icon.filename }
    Box(
        Modifier.padding(4.dp).clickable(enabled = !state.busy) { state.pickIcon(s, ref) }.testTag(ICON_CELL_TAG + icon.filename),
        contentAlignment = Alignment.Center,
    ) {
        IconTile(png, label, 56.dp, "Icon $label")
    }
}

internal fun envTitle(project: String, env: String) = if (project.isEmpty()) env else "$project/$env"
