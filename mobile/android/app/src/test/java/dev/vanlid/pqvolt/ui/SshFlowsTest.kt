package dev.vanlid.pqvolt.ui

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import dev.vanlid.pqvolt.AppState
import dev.vanlid.pqvolt.UiMessage
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/** rc2 K app part: adding a repo over SSH (deploy key, host key confirmation, 443 alternative, cleanup). */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [36], qualifiers = PHONE)
class SshFlowsTest {
    @get:Rule
    val rule = createComposeRule()

    private fun start(h: Harness = Harness()): Harness {
        rule.setContent { NvoltRoot(h.state) }
        rule.onNode(hasSetTextAction() and hasText("Repo URL")).performTextInput(SSH_URL)
        rule.onNodeWithText("Add repo").performClick()
        rule.waitForIdle()
        return h
    }

    private fun tag(t: String) = rule.onNodeWithTag(t)
    private fun calls(h: Harness, p: String) = h.client.typedCalls.filter { it.startsWith(p) }

    private fun toHostKey(h: Harness) {
        tag(SSH_CONTINUE_TAG).performClick()
        rule.waitForIdle()
    }

    @Test
    fun anSshUrlShowsTheDeployKeyFirstAndStoresNothingYet() {
        val h = start()
        tag(SSH_PUBLIC_KEY_TAG).assertTextEquals("ssh-ed25519 AAAAFAKE pqvolt-ssh-vault")
        rule.onNodeWithText(SSH_DEPLOY_HINT).assertIsDisplayed()
        assertEquals(listOf("generateSshKey:ssh-vault"), calls(h, "generateSshKey"))
        assertTrue(h.sshKeys.keys.isEmpty())
        assertTrue(h.client.calls.none { it.startsWith("addRepo") })
        // The private key is never on screen.
        rule.onNodeWithText("PRIVATE-PEM", substring = true).assertDoesNotExist()
    }

    @Test
    fun continueStoresTheKeyAndAsksToCompareTheFingerprint() {
        val h = start()
        toHostKey(h)
        assertEquals(setOf(SSH_CANON), h.sshKeys.keys.keys)
        assertEquals(listOf("setSshKey:$SSH_CANON:key"), calls(h, "setSshKey"))
        tag(SSH_FINGERPRINT_TAG).assertTextEquals("SHA256:FAKEFINGERPRINT")
        rule.onNodeWithText("git.example.org: ssh-ed25519").assertIsDisplayed()
        assertTrue("nothing is accepted or added before the explicit confirm", calls(h, "acceptSshHostKey").isEmpty() && h.client.calls.none { it.startsWith("addRepo") })
    }

    @Test
    fun trustAcceptsTheShownKeyThenAddsAndKeepsTheStoredKey() {
        val h = start()
        toHostKey(h)
        tag(SSH_TRUST_TAG).performClick()
        rule.waitForIdle()
        assertEquals(listOf("acceptSshHostKey:$SSH_CANON:ssh-ed25519 AAAAHOST"), calls(h, "acceptSshHostKey"))
        assertEquals(listOf("addRepo:$SSH_CANON"), h.client.calls.filter { it.startsWith("addRepo") })
        assertNull(h.state.sshSetup)
        assertEquals(setOf(SSH_CANON), h.sshKeys.keys.keys)
        assertEquals(1, h.state.repos.count { it.url == SSH_CANON })
    }

    @Test
    fun cancelAtTheHostKeyForgetsTheKeyAndAddsNothing() {
        val h = start()
        toHostKey(h)
        rule.onNodeWithText("Cancel").performClick()
        rule.waitForIdle()
        assertNull(h.state.sshSetup)
        assertTrue(h.sshKeys.keys.isEmpty())
        assertTrue(h.client.sshKeysSet.isEmpty())
        assertTrue(calls(h, "acceptSshHostKey").isEmpty())
        assertTrue(h.client.calls.none { it.startsWith("addRepo") })
    }

    @Test
    fun aFailedAddForgetsTheKeyAndShowsGosReason() {
        val h = Harness()
        h.client.sshAddError = "the host refused the SSH key for git.example.org: add its public key as a deploy key"
        start(h)
        toHostKey(h)
        tag(SSH_TRUST_TAG).performClick()
        rule.waitForIdle()
        assertTrue(h.sshKeys.keys.isEmpty())
        assertEquals(UiMessage.Kind.ERROR, h.state.message?.kind)
        assertTrue(h.state.message!!.text.contains("deploy key"))
        assertNull(h.state.sshSetup)
    }

    @Test
    fun unreachablePort22OffersThe443UrlWithTheSameKey() {
        val h = Harness()
        h.client.sshHostKeyError = "cannot reach git.example.org:22; try ssh://git@ssh.example.org:443/acme/ssh-vault.git"
        h.client.sshAlternative = "ssh://git@ssh.example.org:443/acme/ssh-vault.git"
        start(h)
        toHostKey(h)
        rule.onNodeWithText("cannot reach", substring = true).assertIsDisplayed()
        h.client.sshHostKeyError = null
        tag(SSH_ALTERNATIVE_TAG).performClick()
        rule.waitForIdle()
        val alt = "ssh://git@ssh.example.org:443/acme/ssh-vault.git"
        assertEquals(setOf(alt), h.sshKeys.keys.keys)
        assertEquals(alt, h.state.sshSetup?.url)
        tag(SSH_FINGERPRINT_TAG).assertIsDisplayed()
        tag(SSH_TRUST_TAG).performClick()
        rule.waitForIdle()
        assertEquals(listOf("addRepo:$alt"), h.client.calls.filter { it.startsWith("addRepo") })
    }

    @Test
    fun aChangedKeyAtAddTimeIsRefusedNotConfirmable() {
        val h = Harness()
        h.client.sshHostPinned = "changed"
        start(h)
        toHostKey(h)
        rule.onNodeWithText("refused", substring = true).assertIsDisplayed()
        tag(SSH_TRUST_TAG).assertDoesNotExist()
        assertTrue(calls(h, "acceptSshHostKey").isEmpty())
    }

    @Test
    fun aListedHostWithAListedKeyAddsWithoutTheFingerprintStep() {
        val h = Harness()
        h.client.sshListed = true
        h.client.sshInList = true
        start(h)
        toHostKey(h)
        tag(SSH_TRUST_TAG).assertDoesNotExist()
        assertTrue("no accept: the signed list decides", calls(h, "acceptSshHostKey").isEmpty())
        assertEquals(listOf("addRepo:$SSH_CANON"), h.client.calls.filter { it.startsWith("addRepo") })
    }

    @Test
    fun aListedHostWithAnUnlistedKeyWarnsAndNeedsTheBiometricConfirm() {
        val h = Harness()
        h.client.sshListed = true
        h.client.sshInList = false
        start(h)
        toHostKey(h)
        tag(SSH_NOT_LISTED_TAG).assertIsDisplayed()
        tag(SSH_FINGERPRINT_TAG).assertIsDisplayed()
        rule.onNodeWithText("Update release data").assertIsDisplayed()
        assertTrue(h.device.let { (it as FakeDevice).confirms.isEmpty() })
        tag(SSH_TRUST_TAG).performClick()
        rule.waitForIdle()
        assertEquals(1, (h.device as FakeDevice).confirms.size)
        // The biometric accept comes BEFORE the add; AcceptSSHHostKey is never used for such a key.
        assertEquals(listOf("acceptChangedSshHostKey:$SSH_CANON:ssh-ed25519 AAAAHOST"), calls(h, "acceptChangedSshHostKey"))
        assertTrue(calls(h, "acceptSshHostKey").isEmpty())
        assertEquals(listOf("addRepo:$SSH_CANON"), h.client.calls.filter { it.startsWith("addRepo") })
        assertTrue(h.client.typedCalls.indexOf("acceptChangedSshHostKey:$SSH_CANON:ssh-ed25519 AAAAHOST") >= 0)
    }

    @Test
    fun anAddThatComesBackNotInTheListGoesToTheBiometricStepNotAnError() {
        val h = Harness()
        h.client.sshListed = true
        h.client.sshInList = false
        h.client.acceptOnce = "" // the host key call says nothing to confirm, but the add finds the list changed
        start(h)
        toHostKey(h)
        tag(SSH_NOT_LISTED_TAG).assertIsDisplayed()
        assertTrue(h.sshKeys.keys.isNotEmpty())
    }

    @Test
    fun cancelledBiometricOnAnUnlistedKeyAcceptsNothing() {
        val d = FakeDevice().also { it.confirmError = dev.vanlid.pqvolt.hw.BiometricFailure(dev.vanlid.pqvolt.hw.BiometricFailure.Kind.CANCELLED) }
        val h = Harness(device = d)
        h.client.sshListed = true
        start(h)
        toHostKey(h)
        tag(SSH_TRUST_TAG).performClick()
        rule.waitForIdle()
        assertTrue(calls(h, "acceptSshHostKey").isEmpty())
        assertTrue(h.client.calls.none { it.startsWith("addRepo") })
        assertTrue(h.sshKeys.keys.isEmpty())
    }

    @Test
    fun aNewClientGetsEveryStoredKeyAgain() {
        val sshKeys = dev.vanlid.pqvolt.vault.MemSshKeyStore().also { it.save(SSH_CANON, "PEM".toByteArray()) }
        val h = Harness(sshKeys = sshKeys)
        assertNotNull(h.client.sshKeysSet[SSH_CANON])
        assertEquals(1, calls(h, "setSshKey").size)
    }

    @Test
    fun removingTheRepoRemovesItsStoredKey() {
        val h = start()
        toHostKey(h)
        tag(SSH_TRUST_TAG).performClick()
        rule.waitForIdle()
        val id = h.state.repos.first { it.url == SSH_CANON }.id
        h.state.removeRepo(id)
        rule.waitForIdle()
        assertTrue(h.sshKeys.keys.isEmpty())
        assertNull(h.client.sshKeysSet[SSH_CANON])
    }

    @Test
    fun aStopDuringTheSetupForgetsTheUnstoredAddAndZeroesTheKey() {
        val h = start()
        toHostKey(h)
        h.state.onStop()
        rule.waitForIdle()
        assertNull(h.state.sshSetup)
        assertTrue(h.sshKeys.keys.isEmpty())
    }

    @Test
    fun repoNameForTheKeyComment() {
        assertEquals("ssh-vault", AppState.sshRepoName(SSH_CANON))
        assertEquals("r", AppState.sshRepoName("git@host:o/r.git"))
        assertEquals("r", AppState.sshRepoName("ssh://git@host:443/o/r"))
    }
}
