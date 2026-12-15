package dev.vanlid.pqvolt.ui

import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import dev.vanlid.pqvolt.vault.humanBytes
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/** 25.3: the add form's size estimate and free space, the repo's size on the device, and the low-space error. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [36], qualifiers = PHONE)
class SpaceFlowsTest {
    @get:Rule
    val rule = createComposeRule()

    private val newVault = "https://github.com/acme/new-vault"

    private fun show(h: Harness = Harness()): Harness {
        rule.setContent { NvoltRoot(h.state) }
        return h
    }

    private fun typeUrl(url: String) {
        rule.onNode(hasSetTextAction() and hasText("Repo URL")).performTextInput(url)
        rule.mainClock.advanceTimeBy(ADD_ESTIMATE_PAUSE_MS + 100) // the typing pause
        rule.waitForIdle()
    }

    private fun tag(t: String) = rule.onNodeWithTag(t)
    private fun estimates(h: Harness) = h.client.typedCalls.filter { it.startsWith("estimateRepoSize:") }

    @Test
    fun theEstimateAndTheFreeSpaceAreShownForAGitHubRepo() {
        val h = Harness().apply {
            client.estimates[newVault] = 12L shl 20
            client.freeBytes = 4L shl 30
        }
        show(h)
        typeUrl("acme/new-vault")
        tag(ADD_SPACE_TAG).assertTextEquals("About 12.0 MiB (at most), 4.0 GiB free on this device")
        tag(ADD_SPACE_WARNING_TAG).assertDoesNotExist()
        assertEquals("the shorthand is asked as its https URL", listOf("estimateRepoSize:$newVault"), estimates(h))
    }

    @Test
    fun anUnknownEstimateShowsOnlyTheFreeSpace() {
        val h = show(Harness().apply { client.freeBytes = 4L shl 30 })
        typeUrl(newVault)
        tag(ADD_SPACE_TAG).assertTextEquals("4.0 GiB free on this device")
    }

    @Test
    fun aFailedEstimateAndFreeSpaceReadShowNothing() {
        val h = Harness().apply {
            client.estimateError = "bad url"
            client.freeSpaceError = "statfs failed"
        }
        show(h)
        typeUrl(newVault)
        tag(ADD_SPACE_TAG).assertDoesNotExist()
        rule.onNodeWithText("statfs failed", substring = true).assertDoesNotExist()
    }

    @Test
    fun anotherHostIsNotEstimated() {
        val h = show()
        typeUrl("https://GitLab.com/acme/vault.git")
        tag(ADD_SPACE_TAG).assertDoesNotExist()
        assertEquals(emptyList<String>(), estimates(h))
    }

    @Test
    fun belowTheReserveTheAddIsWarnedButNotBlocked() {
        val h = Harness().apply {
            client.estimates[newVault] = 30L shl 20
            client.freeBytes = 520L shl 20 // 500 MiB reserve + 30 MiB needed
        }
        show(h)
        typeUrl(newVault)
        tag(ADD_SPACE_TAG).assertTextEquals("About 30.0 MiB (at most), 520 MiB free on this device")
        tag(ADD_SPACE_WARNING_TAG).assertTextEquals(
            "Not enough free space: the add will be refused (pqvolt keeps 500 MiB free). Free up space first.",
        )
        rule.onNodeWithText("Add repo").assertIsEnabled()
    }

    @Test
    fun theLowSpaceErrorOfTheAddIsShownAsItIsWithoutRetry() {
        val err = "not enough free space on this device: 480 MiB free, about 20 MiB more is needed and 500 MiB must stay free; " +
            "free up space and try again"
        val h = Harness().apply { client.addRepoError = err }
        show(h)
        typeUrl(newVault)
        rule.onNodeWithText("Add repo").performClick()
        rule.waitForIdle()
        rule.onNodeWithText(err).assertExists()
        tag(ADD_SPACE_TAG).assertDoesNotExist()
        assertEquals(listOf("addRepo:$newVault"), h.client.calls.filter { it.startsWith("addRepo") })
    }

    @Test
    fun theRepoSizeIsShownOnOpenAndRefreshedAfterSync() {
        val h = show()
        rule.onNodeWithText("acme_vault").performClick()
        rule.waitForIdle()
        tag(REPO_SIZE_TAG).assertTextEquals(" · 3.0 MiB on this device")
        h.client.repoSizes["acme_vault"] = 5L shl 20
        rule.onNodeWithText("Sync").performClick()
        rule.waitForIdle()
        tag(REPO_SIZE_TAG).assertTextEquals(" · 5.0 MiB on this device")
    }

    @Test
    fun aFailedSizeReadShowsNothing() {
        val h = Harness().apply { client.repoSizeError = "walk failed" }
        show(h)
        rule.onNodeWithText("acme_vault").performClick()
        rule.waitForIdle()
        tag(REPO_SIZE_TAG).assertDoesNotExist()
        rule.onNodeWithText("walk failed", substring = true).assertDoesNotExist()
    }

    @Test
    fun humanSizes() {
        assertEquals("0 B", humanBytes(0))
        assertEquals("1023 B", humanBytes(1023))
        assertEquals("1.0 KiB", humanBytes(1024))
        assertEquals("1.5 MiB", humanBytes(3L shl 19))
        assertEquals("500 MiB", humanBytes(500L shl 20))
        assertEquals("2.0 GiB", humanBytes(2L shl 30))
    }
}
