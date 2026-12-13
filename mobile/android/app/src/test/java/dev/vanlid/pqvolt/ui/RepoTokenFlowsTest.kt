package dev.vanlid.pqvolt.ui

import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import dev.vanlid.pqvolt.vault.MemRepoTokenStore
import dev.vanlid.pqvolt.vault.RepoToken
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/** rc2: per-repo https tokens (stored per repo, set on every new Client, removed with the repo, never shown). */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [36], qualifiers = PHONE)
class RepoTokenFlowsTest {
    @get:Rule
    val rule = createComposeRule()

    private val url = "https://github.com/acme/vault"

    private fun show(h: Harness): Harness {
        rule.setContent { NvoltRoot(h.state) }
        return h
    }

    private fun click(text: String) = rule.onNodeWithText(text).performClick()
    private fun line(id: String = "acme_vault") = rule.onNodeWithTag(REPO_TOKEN_LINE_TAG + id)

    private fun scrollClick(text: String) = rule.onNodeWithText(text).performScrollTo().performClick()
    private fun type(label: String, text: String) =
        rule.onNode(hasSetTextAction() and hasText(label)).performScrollTo().performTextInput(text)

    @Test
    fun addReplaceAndRemoveInSettingsNeverShowTheValue() {
        val h = show(Harness())
        click("Settings")
        line().performScrollTo().assertTextEquals("acme_vault: not set")
        scrollClick("Add token")
        type("User name", "alice")
        type("Repo token", "github_pat_REPO1")
        scrollClick("Save repo token")
        rule.waitForIdle()
        assertEquals(listOf("$url|alice|github_pat_REPO1"), h.client.repoTokenCalls)
        assertEquals("github_pat_REPO1", h.repoTokens.tokens.getValue(url).token)
        assertEquals("alice", h.repoTokens.tokens.getValue(url).username)
        line().assertTextEquals("acme_vault: set (user alice)")
        rule.onNodeWithText("github_pat_REPO1", substring = true).assertDoesNotExist()
        assertEquals("the GitHub token is untouched", "github_pat_x", h.tokens.token)

        scrollClick("Replace token")
        type("Repo token", "github_pat_REPO2")
        scrollClick("Save repo token")
        rule.waitForIdle()
        assertEquals("github_pat_REPO2", h.repoTokens.tokens.getValue(url).token)
        assertEquals("", h.repoTokens.tokens.getValue(url).username)
        line().assertTextEquals("acme_vault: set")

        scrollClick("Remove")
        rule.waitForIdle()
        assertTrue(h.repoTokens.tokens.isEmpty())
        assertEquals("$url||", h.client.repoTokenCalls.last())
        line().assertTextEquals("acme_vault: not set")
    }

    @Test
    fun aTokenGoRefusesIsNotStored() {
        val h = Harness()
        h.client.refuseRepoToken = "bad"
        show(h)
        click("Settings")
        scrollClick("Add token")
        type("Repo token", "bad")
        scrollClick("Save repo token")
        rule.waitForIdle()
        rule.onNodeWithText("invalid token", substring = true).assertExists()
        assertTrue(h.repoTokens.tokens.isEmpty())
        line().assertTextEquals("acme_vault: not set")
    }

    @Test
    fun everyNewClientGetsTheStoredTokensIncludingTheForegroundReload() {
        val tokens = MemTokenStore().apply { failLoad = true }
        val other = "https://gitlab.com/acme/other"
        val h = Harness(
            client = FakeVaultClient().apply { refuseRepoToken = "bad" },
            tokens = tokens,
            repoTokens = MemRepoTokenStore(RepoToken(url, "", "github_pat_R"), RepoToken(other, "oauth2", "bad")),
        )
        assertEquals("applied at start", listOf("$url||github_pat_R"), h.client.repoTokenCalls)
        tokens.failLoad = false
        h.state.onStart() // the foreground reload makes a new Client: the token is set again
        assertEquals(listOf("", "github_pat_x"), h.tokensSeen)
        assertEquals(listOf("$url||github_pat_R", "$url||github_pat_R"), h.client.repoTokenCalls)
        assertEquals("a refused one is skipped, the others apply", mapOf(url to ""), h.state.repoTokenUsers)
        assertTrue("and it stays stored", other in h.repoTokens.tokens)

        // a new GitHub token makes a new Client too
        show(h)
        click("Settings")
        rule.onNodeWithText("GitHub token").performTextInput("github_pat_new")
        click("Save token")
        rule.waitForIdle()
        assertEquals(3, h.client.repoTokenCalls.count { it == "$url||github_pat_R" })
    }

    @Test
    fun aStoredTokenGoRefusesIsReported() {
        val h = Harness(client = FakeVaultClient().apply { refuseRepoToken = "bad" }, repoTokens = MemRepoTokenStore(RepoToken(url, "", "bad")))
        assertTrue(h.state.repoTokenUsers.isEmpty())
        assertTrue(h.state.message!!.text.startsWith("The stored token for $url was not used"))
    }

    @Test
    fun removingTheRepoRemovesItsToken() {
        val h = Harness(repoTokens = MemRepoTokenStore(RepoToken(url, "", "github_pat_R")))
        assertTrue(h.client.hasRepoToken(url))
        h.state.removeRepo("acme_vault")
        assertTrue(h.repoTokens.tokens.isEmpty())
        assertFalse(h.client.hasRepoToken(url))
        assertTrue(h.state.repoTokenUsers.isEmpty())
    }

    @Test
    fun anSshRepoHasNoTokenRow() {
        val h = Harness(client = FakeVaultClient().apply { repos = """[{"id":"ssh-vault","url":"git@git.example.org:acme/ssh-vault.git","kind":"org"}]""" })
        show(h)
        click("Settings")
        line("ssh-vault").assertDoesNotExist()
        rule.onNodeWithText("Token for one repo").assertDoesNotExist()
    }
}
