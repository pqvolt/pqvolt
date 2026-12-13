package dev.vanlid.pqvolt.ui

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.test.ext.junit.runners.AndroidJUnit4
import dev.vanlid.pqvolt.Screen
import dev.vanlid.pqvolt.UiMessage
import dev.vanlid.pqvolt.hw.BiometricFailure
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/** rc2 K2 / IC3 app part: changed host key (biometric gate), notices, release data, icon pack catalog, app family. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [36], qualifiers = PHONE)
class HostKeyFlowsTest {
    @get:Rule
    val rule = createComposeRule()

    private val changedText = "SSH host key changed: github.com presented ssh-ed25519 SHA256:NEW, but this repo pinned ssh-rsa SHA256:OLDPIN; the sync stopped."

    private fun show(h: Harness): Harness {
        rule.setContent { NvoltRoot(h.state) }
        return h
    }

    private fun sshRepo(h: Harness) {
        h.client.sshKeysSet["https://github.com/acme/vault"] = byteArrayOf(1)
        h.client.sshHostPinned = "changed"
    }

    private fun syncIntoChange(h: Harness) {
        sshRepo(h)
        show(h)
        rule.onNodeWithText("acme_vault").performClick()
        rule.waitForIdle()
        h.client.hostKeyChangedOnSync = changedText
        rule.onNodeWithText("Sync").performClick()
        rule.waitForIdle()
    }

    private fun calls(h: Harness, p: String) = h.client.typedCalls.filter { it.startsWith(p) }

    @Test
    fun theBuildsFamilyIsSetOnEveryNewClient() {
        val h = Harness()
        assertEquals("family and build number are passed", listOf("release@"), h.client.appFamilies)
    }

    @Test
    fun aChangedKeyStopsTheSyncAndOpensTheReviewWithBothKeys() {
        val h = Harness()
        syncIntoChange(h)
        assertNotNull(h.state.hostKeyReview)
        rule.onNodeWithText("Host key changed").assertIsDisplayed()
        rule.onNodeWithTag(HOST_KEY_OLD_TAG).assertTextContains("ssh-rsa", substring = true)
        rule.onNodeWithTag(HOST_KEY_OLD_TAG).assertTextContains("SHA256:OLDPIN", substring = true)
        rule.onNodeWithTag(HOST_KEY_NEW_TAG).assertTextContains("SHA256:FAKEFINGERPRINT", substring = true)
        rule.onNodeWithTag(HOST_KEY_NOT_LISTED_TAG).assertDoesNotExist()
        assertTrue(calls(h, "acceptChangedSshHostKey").isEmpty())
    }

    @Test
    fun aListedHostSaysTheNewKeyIsNotInTheSignedList() {
        val h = Harness()
        h.client.sshListed = true
        syncIntoChange(h)
        rule.onNodeWithTag(HOST_KEY_NOT_LISTED_TAG).assertIsDisplayed()
    }

    @Test
    fun aPinTheSignedListNoLongerHasTakesTheSameBiometricScreen() {
        val h = Harness()
        h.client.sshKeysSet["https://github.com/acme/vault"] = byteArrayOf(1)
        h.client.sshListed = true
        h.client.sshInList = false
        h.client.sshHostPinned = "same"
        h.client.sshNoLongerListed = true
        show(h)
        rule.onNodeWithText("acme_vault").performClick()
        rule.waitForIdle()
        h.client.hostKeyChangedOnSync = "SSH host key changed: github.com still presents the pinned ssh-ed25519 SHA256:X, but the signed list of its host keys no longer has it; the sync stopped."
        rule.onNodeWithText("Sync").performClick()
        rule.waitForIdle()
        assertNotNull(h.state.hostKeyReview)
        rule.onNodeWithTag(HOST_KEY_OLD_TAG).assertTextContains("no longer has it", substring = true)
        rule.onNodeWithTag(HOST_KEY_NOT_LISTED_TAG).assertIsDisplayed()
        rule.onNodeWithTag(HOST_KEY_TRUST_TAG).performClick()
        rule.waitForIdle()
        assertEquals(1, (h.device as FakeDevice).confirms.size)
        assertEquals(1, calls(h, "acceptChangedSshHostKey").size)
        assertNull(h.state.hostKeyReview)
    }

    @Test
    fun cancelKeepsTheOldPinAndTheSyncStopped() {
        val h = Harness()
        syncIntoChange(h)
        rule.onNodeWithTag(HOST_KEY_CANCEL_TAG).performClick()
        rule.waitForIdle()
        assertNull(h.state.hostKeyReview)
        assertTrue(calls(h, "acceptChangedSshHostKey").isEmpty())
        assertTrue((h.device as FakeDevice).confirms.isEmpty())
    }

    @Test
    fun trustAsksForTheFingerprintFirstThenRepinsAndSyncs() {
        val h = Harness()
        syncIntoChange(h)
        val syncsBefore = h.client.calls.count { it == "sync" }
        rule.onNodeWithTag(HOST_KEY_TRUST_TAG).performClick()
        rule.waitForIdle()
        assertEquals(1, (h.device as FakeDevice).confirms.size)
        assertEquals(listOf("acceptChangedSshHostKey:https://github.com/acme/vault:ssh-ed25519 AAAAHOST"), calls(h, "acceptChangedSshHostKey"))
        assertNull(h.state.hostKeyReview)
        assertEquals("the sync runs again after the re-pin", syncsBefore + 1, h.client.calls.count { it == "sync" })
        // Never through the add path.
        assertTrue(calls(h, "acceptSshHostKey").isEmpty() && h.client.calls.none { it.startsWith("addRepo") })
    }

    @Test
    fun aCancelledOrFailedFingerprintChangesNothing() {
        val d = FakeDevice().also { it.confirmError = BiometricFailure(BiometricFailure.Kind.CANCELLED) }
        val h = Harness(device = d)
        syncIntoChange(h)
        rule.onNodeWithTag(HOST_KEY_TRUST_TAG).performClick()
        rule.waitForIdle()
        assertTrue(calls(h, "acceptChangedSshHostKey").isEmpty())
        assertNotNull("the review stays open", h.state.hostKeyReview)
    }

    @Test
    fun aStopClosesTheReview() {
        val h = Harness()
        syncIntoChange(h)
        h.state.onStop()
        rule.waitForIdle()
        assertNull(h.state.hostKeyReview)
    }

    @Test
    fun noticesAreShownAfterASyncAndOncePerRead() {
        val h = Harness()
        show(h)
        h.client.sshNotices += "github.com's SSH host key changed (confirmed by the signed release): pinned ssh-rsa SHA256:a, now ssh-ed25519 SHA256:b"
        rule.onNodeWithText("acme_vault").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("SSH host key notice").assertIsDisplayed()
        rule.onNodeWithText("github.com's SSH host key changed", substring = true).assertIsDisplayed()
        rule.onAllNodes(androidx.compose.ui.test.hasText("OK")).let { it[it.fetchSemanticsNodes().size - 1] }.performClick()
        assertTrue(h.state.notices.isEmpty())
    }

    @Test
    fun noticesAlsoComeOnResume() {
        val h = Harness()
        show(h)
        h.client.sshNotices += "a notice"
        h.state.onStart()
        rule.waitForIdle()
        assertEquals(listOf("a notice"), h.state.notices)
    }

    @Test
    fun updateReleaseDataShowsGosMessageOnlyOnTap() {
        val h = Harness()
        show(h)
        assertTrue(h.client.fetchChannels.isEmpty())
        h.state.open(Screen.Settings)
        rule.waitForIdle()
        assertTrue("nothing is fetched by opening Settings", h.client.fetchChannels.isEmpty())
        rule.onNodeWithTag(UPDATE_RELEASE_DATA_TAG).performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(listOf("stable"), h.client.fetchChannels)
        rule.onNodeWithText("Release data updated: release v1.0.25.3-rc2, 3 hosts, 1 icon pack").assertIsDisplayed()
    }

    @Test
    fun updateReleaseDataShowsAnError() {
        val h = Harness()
        h.client.fetchError = "release data: signature does not verify"
        show(h)
        h.state.open(Screen.Settings)
        rule.onNodeWithTag(UPDATE_RELEASE_DATA_TAG).performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(UiMessage.Kind.ERROR, h.state.message?.kind)
    }

    @Test
    fun catalogListsPacksAndDownloadsOnlyOnTap() {
        val h = Harness()
        show(h)
        h.state.open(Screen.Settings)
        rule.onNodeWithTag(GET_PACKS_TAG).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Brand icons").assertIsDisplayed()
        rule.onNodeWithText("CC0-1.0 · 1.5 KB").assertIsDisplayed()
        rule.onNodeWithText("Not installed").assertIsDisplayed()
        rule.onNodeWithText("https://example.org/brands").assertIsDisplayed()
        assertTrue(calls(h, "downloadIconPack").isEmpty())
        rule.onNodeWithTag(CATALOG_DOWNLOAD_TAG + "u-1").performClick()
        rule.waitForIdle()
        assertEquals(listOf("downloadIconPack:u-1"), calls(h, "downloadIconPack"))
        rule.onNodeWithText("Installed (version 2)").assertIsDisplayed()
        assertNull(h.state.downloading)
    }

    @Test
    fun catalogDownloadErrorIsShown() {
        val h = Harness()
        h.client.downloadError = "icon pack: sha256 does not match the signed list"
        show(h)
        h.state.open(Screen.IconCatalog)
        rule.waitForIdle()
        rule.onNodeWithTag(CATALOG_DOWNLOAD_TAG + "u-1").performClick()
        rule.waitForIdle()
        assertEquals(UiMessage.Kind.ERROR, h.state.message?.kind)
        assertNull(h.state.downloading)
    }
}
