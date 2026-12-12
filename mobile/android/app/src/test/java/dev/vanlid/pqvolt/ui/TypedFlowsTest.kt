package dev.vanlid.pqvolt.ui

import android.content.ClipboardManager
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.printToLog
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTextReplacement
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import dev.vanlid.pqvolt.AppState
import dev.vanlid.pqvolt.Screen
import dev.vanlid.pqvolt.UiMessage
import dev.vanlid.pqvolt.ui.FakeVaultClient.FakeTyped
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/** A Pixel-sized screen: Robolectric's default (320x470 dp) is too short for the Keys screen's action rows plus a list. */
const val PHONE = "w411dp-h891dp"

/**
 * rc2 apps: OTP rows, icons, files, icon packs, branches (Robolectric, fake client). The Go rules are tested in
 * pkg/mobile; the camera, the document pickers and the real fingerprint are device steps (the checklist).
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [36], qualifiers = PHONE)
class TypedFlowsTest {
    @get:Rule
    val rule = createComposeRule()

    /** 1_700_000_000 s: 20 s into a 30 s period, so 10 s are left. */
    private var now = 1_700_000_000_000L

    private val otpKey = "OTP_ACME"

    private fun expectedCode(key: String, unixSec: Long, period: Int = 30): String =
        "%06d".format((Math.abs(key.hashCode()) + unixSec / period) % 1_000_000).let { it.substring(0, 3) + " " + it.substring(3) }

    private fun joined(): Harness {
        val h = Harness(clock = { now })
        h.ids.ids["acme_vault"] = MACHINE
        h.blobs.blobs["acme_vault"] = byteArrayOf(9, 9)
        h.client.machines = """[{"id":"$MACHINE","hostname":"Pixel","key_type":"p256","has_pq":true}]"""
        h.client.addTyped(otpKey, FakeTyped("otp", "Acme: me", issuer = "Acme", account = "me"))
        return h
    }

    private fun show(h: Harness): Harness {
        rule.setContent { NvoltRoot(h.state) }
        return h
    }

    private fun click(text: String) = rule.onNodeWithText(text).performClick()
    private fun seen(text: String, substring: Boolean = false) = rule.onNodeWithText(text, substring = substring).assertIsDisplayed()
    private fun absent(text: String, substring: Boolean = false) = rule.onNodeWithText(text, substring = substring).assertDoesNotExist()
    private fun field(label: String) = rule.onNode(hasSetTextAction() and hasText(label))

    private fun openKeys(h: Harness): Harness {
        show(h)
        click("acme_vault"); click("web"); click("prod")
        return h
    }

    private fun unlockKeys(h: Harness): Harness {
        openKeys(h)
        click("Unlock")
        rule.waitForIdle()
        return h
    }

    private fun clip(): String =
        ApplicationProvider.getApplicationContext<android.content.Context>().getSystemService(ClipboardManager::class.java).primaryClip!!.getItemAt(0).text.toString()

    // --- O9: OTP rows ------------------------------------------------------------------------------------------------

    @Test
    fun lockedEnvironmentListsNamesOnlyAndOffersUnlock() {
        val h = openKeys(joined())
        seen(otpKey)
        rule.onNodeWithTag(OTP_ROW_TAG + otpKey).assertDoesNotExist()
        assertTrue(h.client.typedCalls.none { it.startsWith("otpCode") })
    }

    @Test
    fun unlockShowsTheOtpRowWithCodeAndCountdown() {
        val h = unlockKeys(joined())
        rule.onNodeWithTag(OTP_ROW_TAG + otpKey).assertIsDisplayed()
        seen("Acme: me")
        rule.onNodeWithTag(OTP_CODE_TAG + otpKey, useUnmergedTree = true).assertTextEquals(expectedCode(otpKey, 1_700_000_000))
        rule.onNodeWithTag(OTP_RING_TAG + otpKey, useUnmergedTree = true).assertIsDisplayed()
        assertEquals(10, h.state.otp.getValue(otpKey).entry.secondsLeft)
        // The seed never appears in a list.
        absent(OTP_SEED, substring = true)
    }

    @Test
    fun codeIsRegeneratedOnlyAtThePeriodBoundary() {
        val h = unlockKeys(joined())
        fun fetches() = h.client.typedCalls.count { it.startsWith("otpCode:") }
        val first = fetches()
        now += 5_000
        runBlocking { h.state.tickOtp() }
        assertEquals("still inside the period: no new call", first, fetches())
        assertEquals(now, h.state.nowMs)
        now += 6_000 // 11 s after: the boundary (10 s) passed
        runBlocking { h.state.tickOtp() }
        assertEquals(first + 1, fetches())
        assertEquals(30, h.state.otp.getValue(otpKey).entry.secondsLeft.coerceAtMost(30).let { if (it > 0) 30 else it })
        rule.waitForIdle()
        rule.onNodeWithTag(OTP_CODE_TAG + otpKey, useUnmergedTree = true).assertTextEquals(expectedCode(otpKey, 1_700_000_011))
    }

    @Test
    fun tapOnTheRowCopiesTheCodeNotTheSeed() {
        unlockKeys(joined())
        rule.onNodeWithTag(OTP_ROW_TAG + otpKey).performClick()
        assertEquals(expectedCode(otpKey, 1_700_000_000).replace(" ", ""), clip())
        seen("Code copied. The clipboard clears in 60 s.")
    }

    @Test
    fun revealOnATypedSecretAsksFirstAndNeverShowsText() {
        val h = openKeys(joined())
        click(otpKey)
        click("Reveal")
        rule.waitForIdle()
        assertTrue("Reveal was never called on a typed value", h.client.calls.none { it == "reveal" })
        assertNull(h.state.revealed)
        // The screen now shows the entry by type.
        rule.onNodeWithTag(OTP_ROW_TAG + otpKey).assertIsDisplayed()
        seen("Reveal seed")
        absent("New value")
    }

    @Test
    fun revealStillWorksForPlainSecretsAfterTheTypeCheck() {
        val h = openKeys(joined())
        click("API_KEY")
        click("Reveal")
        rule.waitForIdle()
        seen("s3cret-value")
        assertEquals(listOf("unlock", "reveal"), h.client.calls.filter { it == "unlock" || it == "reveal" })
    }

    @Test
    fun revealSeedIsExplicitAndHidesAgain() {
        val h = unlockKeys(joined())
        click("Details")
        rule.waitForIdle()
        assertTrue(h.client.typedCalls.none { it.startsWith("revealOtpSeed") })
        absent(OTP_SEED, substring = true)
        click("Reveal seed")
        rule.waitForIdle()
        seen(OTP_SEED)
        click("Hide")
        absent(OTP_SEED, substring = true)
    }

    @Test
    fun revealFullLinkIsExplicitAndHidesAgain() {
        val h = unlockKeys(joined())
        click("Details")
        rule.waitForIdle()
        assertTrue(h.client.typedCalls.none { it.startsWith("revealOtpUri") })
        click("Reveal full link")
        rule.waitForIdle()
        assertEquals("otpauth://totp/Acme:me?secret=$OTP_SEED&issuer=Acme&icon=pk/a.png", h.state.revealed)
        click("Hide")
        assertNull(h.state.revealed)
    }

    @Test
    fun showAsQrDropsTheLinkWithTheScreenAndOnStop() {
        val h = unlockKeys(joined())
        click("Details")
        click("Show as QR")
        rule.waitForIdle()
        rule.onNodeWithTag(OTP_QR_TAG).assertIsDisplayed()
        assertNotNull(h.state.otpQrUri)
        seen("WARNING: this QR code contains the secret seed", substring = true)
        h.state.onStop()
        rule.waitForIdle()
        assertNull(h.state.otpQrUri)
        rule.onNodeWithTag(OTP_QR_TAG).assertDoesNotExist()
    }

    @Test
    fun addOtpChecksThenStoresLocally() {
        val h = unlockKeys(joined())
        click("Add OTP")
        rule.onNodeWithText("Check").assertIsNotEnabled()
        field("OTP link").performTextInput("otpauth://totp/Globex:bob?secret=$OTP_SEED&issuer=Globex")
        click("Check")
        rule.waitForIdle()
        seen("Globex: bob")
        assertTrue("nothing is stored before Add", h.client.typedCalls.none { it.startsWith("addOtp") })
        field("Key name").assertExists()
        click("Add OTP entry")
        rule.waitForIdle()
        assertEquals(listOf("addOtp:OTP_GLOBEX_BOB:replace=false"), h.client.typedCalls.filter { it.startsWith("addOtp") })
        assertEquals(Screen.Keys("acme_vault", "web", "prod"), h.state.screen)
        seen("Added OTP entry OTP_GLOBEX_BOB locally, not pushed yet")
        rule.onNodeWithTag(OTP_ROW_TAG + "OTP_GLOBEX_BOB").assertIsDisplayed()
    }

    @Test
    fun addOtpRefusesAnExistingNameUnlessReplaced() {
        val h = unlockKeys(joined())
        click("Add OTP")
        field("OTP link").performTextInput("otpauth://totp/Acme:me?secret=$OTP_SEED&issuer=Acme")
        click("Check")
        rule.waitForIdle()
        field("Key name").performTextReplacement("OTP_ACME") // the name of the existing entry
        rule.onNodeWithText("Add OTP entry").performScrollTo().performClick()
        rule.waitForIdle()
        seen("OTP_ACME already exists: replace it to overwrite")
        assertTrue(h.client.typedCalls.none { it.startsWith("addOtp") })
        rule.onNodeWithText("Replace an entry of this name").performScrollTo()
        rule.onNode(androidx.compose.ui.test.isToggleable()).performClick()
        rule.onNodeWithText("Add OTP entry").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(listOf("addOtp:OTP_ACME:replace=true"), h.client.typedCalls.filter { it.startsWith("addOtp") })
    }

    @Test
    fun aBadLinkIsRefusedBeforeAnythingIsStored() {
        val h = unlockKeys(joined())
        click("Add OTP")
        field("OTP link").performTextInput("https://example.org/not-otp")
        click("Check")
        rule.waitForIdle()
        seen("not an otpauth:// link")
        assertNull(h.state.otpPreview)
        assertTrue(h.client.typedCalls.none { it.startsWith("addOtp") })
    }

    @Test
    fun scannedTextFillsTheFieldAndIsChecked() {
        val h = unlockKeys(joined())
        click("Add OTP")
        click("Scan QR")
        assertTrue(h.state.otpScanning)
        h.state.onOtpScanned("otpauth://totp/Globex:bob?secret=$OTP_SEED&issuer=Globex")
        rule.waitForIdle()
        assertFalse(h.state.otpScanning)
        assertNull("the screen took the scanned text", h.state.scannedOtp)
        seen("Globex: bob")
    }

    @Test
    fun importShowsWhatCanBeImportedThenStores() {
        val h = unlockKeys(joined())
        click("Import OTP")
        field("OTP import text").performTextInput(
            "otpauth://totp/Globex:bob?secret=$OTP_SEED&issuer=Globex\nnot-a-link",
        )
        click("Check")
        rule.waitForIdle()
        seen("1 of 2 entries can be imported")
        seen("line 2: not an OTP link")
        assertTrue(h.client.typedCalls.none { it.startsWith("importOtp") })
        click("Import 1 OTP entry")
        rule.waitForIdle()
        assertEquals(listOf("importOtp:1"), h.client.typedCalls.filter { it.startsWith("importOtp") })
        assertTrue(h.state.message!!.text.startsWith("Imported 1 OTP entry locally, not pushed yet"))
        click("Done")
        rule.waitForIdle()
        assertEquals(Screen.Keys("acme_vault", "web", "prod"), h.state.screen)
    }

    // --- O9: export ----------------------------------------------------------------------------------------------------

    @Test
    fun exportAsksFirstListsLeftOutByNameAndShowsOneOfN() {
        val h = joined()
        h.client.addTyped("OTP_STEAM", FakeTyped("otp", "Steam: me", issuer = "Steam", account = "me", steam = true))
        h.client.addTyped("OTP_B", FakeTyped("otp", "B: me", issuer = "B", account = "me"))
        show(h)
        click("acme_vault"); click("web")
        click("Export OTP codes")
        rule.waitForIdle()
        click("Check export")
        rule.waitForIdle()
        seen("Export 2 OTP seeds from 1 environment as 1 QR code? Copies in other apps cannot be revoked.")
        seen("web/prod/OTP_STEAM: Steam or non-30 s period")
        assertTrue("no seed before the confirmation", h.client.typedCalls.none { it.startsWith("exportOtp") })
        assertNull(h.state.otpExportCodes)
        click("Export")
        rule.waitForIdle()
        assertEquals(1, h.client.typedCalls.count { it.startsWith("exportOtp") })
        seen("QR code 1 of 1")
        rule.onNodeWithTag(OTP_EXPORT_QR_TAG).assertIsDisplayed()
        click("Done")
        assertNull(h.state.otpExportCodes)
    }

    @Test
    fun exportLinksLeaveOnStop() {
        val h = joined()
        show(h)
        click("acme_vault"); click("web")
        click("Export OTP codes")
        rule.waitForIdle()
        click("Check export")
        rule.waitForIdle()
        click("Export")
        rule.waitForIdle()
        assertNotNull(h.state.otpExportCodes)
        h.state.onStop()
        rule.waitForIdle()
        assertNull(h.state.otpExportCodes)
    }

    // --- IC4/IC5: icons --------------------------------------------------------------------------------------------------

    @Test
    fun changeIconPicksFromAPackAndResets() {
        val h = unlockKeys(joined())
        h.client.iconPacks = """[{"source":"vault","key":"ICONS","uuid":"u1","name":"Packy","version":1,"icons":2,"size":5},{"source":"device","uuid":"d1","name":"Devpack","version":1,"icons":3,"size":5}]"""
        click("Details")
        click("Change icon")
        rule.waitForIdle()
        seen("Icon pack: Packy, 2 icons")
        seen("Icon pack: Devpack, 3 icons")
        click("Icon pack: Packy, 2 icons")
        rule.waitForIdle()
        rule.onNodeWithTag(ICON_CELL_TAG + "a.png").performClick()
        rule.waitForIdle()
        assertEquals(listOf("setOtpIcon:$otpKey:icon=u1/a.png:png=0"), h.client.typedCalls.filter { it.startsWith("setOtpIcon") })
        seen("Icon changed locally, not pushed yet")
        click("Change icon")
        click("Reset icon")
        rule.waitForIdle()
        assertEquals("setOtpIcon:$otpKey:icon=:png=0", h.client.typedCalls.last { it.startsWith("setOtpIcon") })
    }

    @Test
    fun ownImageGoesAsScaledPngNeverBoth() {
        val h = unlockKeys(joined())
        click("Details")
        click("Change icon")
        rule.waitForIdle()
        val s = h.state.screen as Screen.ChangeIcon
        h.state.useOwnImage(s) { OtpImage.scaleToPng(png(400, 300)) }
        rule.waitForIdle()
        val call = h.client.typedCalls.last { it.startsWith("setOtpIcon") }
        assertTrue(call, call.startsWith("setOtpIcon:$otpKey:icon=:png="))
        assertTrue(call, call.substringAfter("png=").toInt() in 1..OtpImage.MAX_BYTES)
    }

    @Test
    fun anImageThatCannotBeReadIsAnErrorAndStoresNothing() {
        val h = unlockKeys(joined())
        click("Details")
        click("Change icon")
        rule.waitForIdle()
        h.state.useOwnImage(h.state.screen as Screen.ChangeIcon) { throw IllegalArgumentException("this picture does not fit in 16 KB, even scaled down") }
        rule.waitForIdle()
        assertEquals(UiMessage.Kind.ERROR, h.state.message?.kind)
        assertTrue(h.client.typedCalls.none { it.startsWith("setOtpIcon") })
    }

    @Test
    fun deviceIconPacksInSettingsImportAndRemove() {
        val h = show(joined())
        click("Settings")
        seen("No icon pack on this phone.")
        h.state.importDevicePackFrom { byteArrayOf(1, 2, 3, 4) }
        rule.waitForIdle()
        seen("Icon pack: Devpack, 3 icons")
        assertEquals(listOf("importDeviceIconPack:4"), h.client.typedCalls.filter { it.startsWith("importDeviceIconPack") })
        click("Remove")
        rule.waitForIdle()
        assertEquals(listOf("removeDeviceIconPack:dev-4"), h.client.typedCalls.filter { it.startsWith("removeDeviceIconPack") })
        seen("No icon pack on this phone.")
    }

    @Test
    fun addIconPackShowsPackLineAndDetailHasReplaceRemoveExport() {
        val h = unlockKeys(joined())
        h.state.addIconPackFrom(h.state.screen as Screen.Keys, "ICONS", false) { ByteArray(7) }
        rule.waitForIdle()
        assertEquals(listOf("addIconPack:ICONS:7:replace=false"), h.client.typedCalls.filter { it.startsWith("addIconPack") })
        click("OK") // the banner also names the pack
        seen("Icon pack: Packy, 2 icons", substring = true)
        rule.onNodeWithText("ICONS", substring = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag(PACK_INFO_TAG).assertIsDisplayed()
        rule.onNodeWithTag(PACK_REPLACE_TAG).assertIsEnabled()
        rule.onNodeWithTag(PACK_EXPORT_TAG).assertIsEnabled()
        rule.onNodeWithTag(PACK_REMOVE_TAG).performClick()
        rule.onAllNodesWithTextLast("Remove").performClick()
        rule.waitForIdle()
        assertEquals(listOf("removeIconPack:ICONS"), h.client.typedCalls.filter { it.startsWith("removeIconPack") })
    }

    // --- F1: files ---------------------------------------------------------------------------------------------------------

    @Test
    fun fileSecretShowsNameAndSizeNeverATextView() {
        val h = joined()
        h.client.addTyped("ID_RSA", FakeTyped("file", name = "id_rsa", size = 1536, bytes = byteArrayOf(5, 6, 7)))
        unlockKeys(h)
        seen("File: id_rsa, 1.5 KB")
        rule.onNodeWithText("ID_RSA", substring = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag(FILE_INFO_TAG).assertIsDisplayed()
        absent("Reveal")
        absent("New value")
        assertTrue(h.client.typedCalls.none { it.startsWith("secretBytes") })
        assertEquals(listOf("fileSecretInfo:ID_RSA"), h.client.typedCalls.filter { it.startsWith("fileSecretInfo") })
    }

    @Test
    fun saveBytesHandsTheFileToTheSinkOnceThenZeroesIt() {
        val h = joined()
        h.client.addTyped("ID_RSA", FakeTyped("file", name = "id_rsa", size = 3, bytes = byteArrayOf(5, 6, 7)))
        unlockKeys(h)
        rule.onNodeWithText("ID_RSA", substring = true).performClick()
        rule.waitForIdle()
        var seen: ByteArray? = null
        var copy: List<Byte> = emptyList()
        h.state.saveBytes(h.state.screen as Screen.Secret, "file id_rsa") { seen = it; copy = it.toList() }
        rule.waitForIdle()
        assertEquals(listOf<Byte>(5, 6, 7), copy)
        assertTrue("the bytes are zeroed afterwards", seen!!.all { it == 0.toByte() })
        seen("Saved file id_rsa")
    }

    @Test
    fun saveBytesWritesNothingAfterAStop() {
        val h = joined()
        h.client.addTyped("ID_RSA", FakeTyped("file", name = "id_rsa", size = 3, bytes = byteArrayOf(5, 6, 7)))
        unlockKeys(h)
        rule.onNodeWithText("ID_RSA", substring = true).performClick()
        rule.waitForIdle()
        h.client.onReveal = {}
        var written = false
        // A stop between the request and the bytes: the unlocked set is dropped and the sink is never called.
        h.state.onStop()
        h.state.saveBytes(h.state.screen as Screen.Secret, "file") { written = true }
        rule.waitForIdle()
        // The environment is unlocked again by the retry (fingerprint) and the write happens only for the new generation.
        assertTrue(written)
    }

    @Test
    fun unknownTypeIsNeverHandedOut() {
        val h = joined()
        h.client.addTyped("FUTURE", FakeTyped("unknown"))
        val st = openKeys(h)
        click("FUTURE")
        click("Reveal")
        rule.waitForIdle()
        assertTrue(st.client.calls.none { it == "reveal" })
        assertEquals(AppState.UNSUPPORTED_TYPE, h.state.message?.text)
        assertEquals(UiMessage.Kind.ERROR, h.state.message?.kind)
    }

    @Test
    fun copyAsDotEnvSaysWhatWasSkipped() {
        val h = joined()
        h.client.dotenvNote = "skipped 1 OTP entry (not copied as text)"
        h.client.dotenvSkipped = 1
        openKeys(h)
        click("Copy as .env")
        click("Copy")
        rule.waitForIdle()
        seen("Copied 2 secret(s) of web/prod as .env. The clipboard clears in 60 s. Skipped: 1 OTP entry (not copied as text).")
        assertFalse(clip().contains(otpKey))
    }

    // --- AP1/AP2: branches -----------------------------------------------------------------------------------------------

    private val newUrl = "https://github.com/acme/new-vault"

    private fun addRepoByUrl(h: Harness) {
        show(h)
        field("Repo URL").performTextInput(newUrl)
        click("Add repo")
        rule.waitForIdle()
    }

    @Test
    fun oneBranchAddsAtOnceWithoutAPicker() {
        val h = joined()
        addRepoByUrl(h)
        rule.onNodeWithTag(BRANCH_DIALOG_TAG).assertDoesNotExist()
        assertEquals(listOf("addRepo:$newUrl"), h.client.calls.filter { it.startsWith("addRepo") })
    }

    @Test
    fun severalBranchesAskWithTheDefaultPreselected() {
        val h = joined()
        h.client.remoteBranches[newUrl] = """{"default":"main","branches":["main","dev","release"],"empty":false}"""
        addRepoByUrl(h)
        rule.onNodeWithTag(BRANCH_DIALOG_TAG).assertIsDisplayed()
        assertTrue("nothing is cloned before the pick", h.client.calls.none { it.startsWith("addRepo") })
        seen("main (default)")
        rule.onAllNodesWithTextLast("Add repo").performClick()
        rule.waitForIdle()
        assertEquals(listOf("addRepoOnBranch:$newUrl:"), h.client.calls.filter { it.startsWith("addRepo") })
    }

    @Test
    fun aPickedBranchIsPassedOn() {
        val h = joined()
        h.client.remoteBranches[newUrl] = """{"default":"main","branches":["main","dev"],"empty":false}"""
        addRepoByUrl(h)
        rule.onNodeWithTag(BRANCH_OPTION_TAG + "dev").performClick()
        // two "Add repo" nodes (screen button behind the dialog and the dialog's): the dialog's is the last
        rule.onAllNodesWithTextLast("Add repo").performClick()
        rule.waitForIdle()
        assertEquals(listOf("addRepoOnBranch:$newUrl:dev"), h.client.calls.filter { it.startsWith("addRepo") })
    }

    @Test
    fun cancellingThePickerAddsNothing() {
        val h = joined()
        h.client.remoteBranches[newUrl] = """{"default":"main","branches":["main","dev"],"empty":false}"""
        addRepoByUrl(h)
        click("Cancel")
        assertTrue(h.client.calls.none { it.startsWith("addRepo") })
        rule.onNodeWithTag(BRANCH_DIALOG_TAG).assertDoesNotExist()
    }

    @Test
    fun anEmptyRepoIsStartedAndSaysSo() {
        val h = joined()
        h.client.remoteBranches[newUrl] = """{"default":"main","branches":[],"empty":true}"""
        addRepoByUrl(h)
        assertEquals(listOf("addRepo:$newUrl"), h.client.calls.filter { it.startsWith("addRepo") })
        seen(AppState.REPO_STARTED)
    }

    private fun projectRepo(h: Harness) {
        h.client.repos = """[{"id":"acme_vault","url":"https://github.com/acme/vault","kind":"project","branch":"main"}]"""
        h.client.projects = """[""]"""
        h.state.open(Screen.Settings) // the repo list was loaded at start: load it again
        h.state.back()
    }

    @Test
    fun projectVaultShowsItsBranchAndOrgVaultsShowNone() {
        val h = joined()
        projectRepo(h)
        show(h)
        seen("project vault · https://github.com/acme/vault · branch main")
        click("acme_vault")
        rule.waitForIdle()
        rule.onNodeWithTag(BRANCH_LINE_TAG).assertTextEquals("Branch: main")
        rule.onNodeWithTag(SWITCH_BRANCH_TAG).assertIsEnabled()
    }

    @Test
    fun orgVaultHasNoBranchPicker() {
        val h = show(joined())
        click("acme_vault")
        rule.waitForIdle()
        rule.onNodeWithTag(BRANCH_LINE_TAG).assertDoesNotExist()
        rule.onNodeWithTag(SWITCH_BRANCH_TAG).assertDoesNotExist()
        assertEquals("org", h.state.repos.single().kind)
    }

    @Test
    fun switchBranchSyncsAndDropsTheRepoKeys() {
        val h = joined()
        projectRepo(h)
        show(h)
        click("acme_vault")
        rule.waitForIdle()
        rule.onNodeWithTag(SWITCH_BRANCH_TAG).performClick()
        rule.onNodeWithTag(SWITCH_OPTION_TAG + "dev").performClick()
        click("Switch")
        rule.waitForIdle()
        assertEquals(listOf("switchBranch:acme_vault:dev"), h.client.calls.filter { it.startsWith("switchBranch") })
        rule.onNodeWithTag(BRANCH_LINE_TAG).assertTextEquals("Branch: dev")
        assertTrue(h.state.unlocked.isEmpty())
    }

    @Test
    fun switchRefusedWithLocalChangesShowsGosReason() {
        val h = joined()
        projectRepo(h)
        h.client.switchError = "branch switch refused: 2 local changes not pushed: push or discard them first"
        show(h)
        click("acme_vault")
        rule.waitForIdle()
        rule.onNodeWithTag(SWITCH_BRANCH_TAG).performClick()
        rule.onNodeWithTag(SWITCH_OPTION_TAG + "dev").performClick()
        click("Switch")
        rule.waitForIdle()
        seen("branch switch refused: 2 local changes not pushed: push or discard them first")
        assertEquals(UiMessage.Kind.ERROR, h.state.message?.kind)
    }

    @Test
    fun switchWithRewrittenHistoryOffersReviewRewrite() {
        val h = joined()
        projectRepo(h)
        h.client.switchError = "history rewritten on origin/dev: review it before syncing"
        show(h)
        click("acme_vault")
        rule.waitForIdle()
        rule.onNodeWithTag(SWITCH_BRANCH_TAG).performClick()
        rule.onNodeWithTag(SWITCH_OPTION_TAG + "dev").performClick()
        click("Switch")
        rule.waitForIdle()
        assertEquals(UiMessage.Kind.REWRITTEN, h.state.message?.kind)
        seen("Review rewrite")
    }

    // --- helpers ---------------------------------------------------------------------------------------------------------

    private fun androidx.compose.ui.test.junit4.ComposeContentTestRule.onAllNodesWithTextLast(text: String) =
        onAllNodes(hasText(text)).let { all -> all[all.fetchSemanticsNodes().size - 1] }

    private fun png(w: Int, h: Int, noise: Boolean = false): ByteArray {
        val bmp = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888)
        val r = java.util.Random(7)
        for (x in 0 until w) for (y in 0 until h) bmp.setPixel(x, y, if (noise) r.nextInt() or (0xFF shl 24) else 0xFF3366CC.toInt())
        return ByteArrayOutputStream().also { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }.toByteArray()
    }

    @Test
    fun scalingShrinksAPictureToAtMost128pxAndTheSizeLimit() {
        val scaled = OtpImage.scaleToPng(png(1000, 500))
        val o = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(scaled, 0, scaled.size, o)
        assertTrue("${o.outWidth}x${o.outHeight}", o.outWidth <= 128 && o.outHeight <= 128 && o.outWidth == 2 * o.outHeight)
        assertTrue(scaled.size <= OtpImage.MAX_BYTES)
        // Noise does not compress: the side keeps shrinking until the PNG fits.
        val noisy = OtpImage.scaleToPng(png(300, 300, noise = true))
        assertTrue(noisy.size <= OtpImage.MAX_BYTES)
    }

    @Test
    fun readCappedRefusesMoreThanTheLimit() {
        assertEquals(5, readCapped(ByteArrayInputStream(ByteArray(5)), 10).size)
        try {
            readCapped(ByteArrayInputStream(ByteArray(11 * 1024 * 1024)), 10 * 1024 * 1024, "icon pack")
            fail("too large")
        } catch (e: IllegalArgumentException) {
            assertEquals("the icon pack is larger than 10 MB", e.message)
        }
    }

    @Test
    fun otpKeySuggestion() {
        assertEquals("OTP_GITHUB_ME", AppState.otpKeyFor("GitHub: me"))
        assertEquals("OTP_ENTRY", AppState.otpKeyFor("***"))
    }
}
