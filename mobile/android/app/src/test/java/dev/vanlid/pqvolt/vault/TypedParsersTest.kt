package dev.vanlid.pqvolt.vault

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** The JSON the Go core returns for typed secrets, parsed (pkg/mobile typed.go, otp.go, iconpack.go, branch.go). */
class TypedParsersTest {
    @Test
    fun secretTypesNeverCarryValues() {
        val l = SecretEntry.parseList(
            """[{"key":"A","type":"plain"},{"key":"B","type":"otp","label":"Acme: me"},
               |{"key":"F","type":"file","name":"id_rsa","size":1536},{"key":"P","type":"iconpack","label":"Packy","size":900},
               |{"key":"U","type":"unknown"},{"key":"X","type":"","error":"does not verify"}]""".trimMargin(),
        )
        assertEquals(listOf(true, false, false, false, false, false), l.map { it.isPlain })
        assertTrue(l[1].isOtp)
        assertTrue(l[2].isFile && l[2].name == "id_rsa" && l[2].size == 1536)
        assertTrue(l[3].isIconPack)
        assertTrue(l[4].isUnknown)
        assertEquals("does not verify", l[5].error)
    }

    @Test
    fun otpEntryTitleAndGrouping() {
        fun e(issuer: String, account: String, code: String, steam: Boolean = false) =
            OtpEntry(issuer, account, "N", "SHA1", code.length, 30, steam, "", false, code, 12)
        assertEquals("Acme: me@x.org", e("Acme", "me@x.org", "123456").title)
        assertEquals("Acme", e("Acme", "", "123456").title)
        assertEquals("me", e("", "me", "123456").title)
        assertEquals("N", e("", "", "123456").title)
        assertEquals("123 456", e("a", "b", "123456").spaced)
        assertEquals("1234 5678", e("a", "b", "12345678").spaced)
        assertEquals("7K3QZ", e("a", "b", "7K3QZ", steam = true).spaced)
    }

    @Test
    fun uriPreviewListsWhatIsNotStored() {
        val p = OtpUriPreview.parse(
            """{"name":"Acme: me","issuer":"Acme","account":"me","algorithm":"SHA1","digits":6,"period":30,"steam":false,
               |"icon":"pk/a.png","has_image":true,"ignored":["image URL (never fetched)"]}""".trimMargin(),
        )
        assertEquals("Acme", p.issuer)
        assertEquals(listOf("image URL (never fetched)"), p.ignored)
        assertTrue(p.hasImage)
    }

    @Test
    fun importPreviewAndResult() {
        val pre = OtpImportPreview.parse(
            """{"entries":[{"key":"OTP_A","name":"A"},{"name":"B","error":"unsupported"}],"warnings":["w"]}""",
        )
        assertEquals(1, pre.ok.size)
        assertEquals(listOf("w"), pre.warnings)
        val r = OtpImportResult.parse(
            """{"added":[{"key":"OTP_A","name":"A"}],"existing":["OTP_C"],"refused":[{"name":"B","error":"x"}],"warnings":[]}""",
        )
        assertEquals("Imported 1 OTP entry locally, not pushed yet; kept 1 that already exist (OTP_C); refused 1", r.summary)
    }

    @Test
    fun exportNamesWhatWasLeftOutAndAsksTheQuestion() {
        val x = OtpExport.parse(
            """{"count":3,"environments":["prod","dev"],"qr_codes":2,"left_out":[{"label":"web/prod/STEAM","reason":"Steam"}],
               |"skipped_environments":["qa"],"not_otp":["web/dev/PLAIN"],"uris":["otpauth-migration://offline?data=1","otpauth-migration://offline?data=2"]}""".trimMargin(),
        )
        assertEquals("Export 3 OTP seeds from 2 environments as 2 QR codes? Copies in other apps cannot be revoked.", x.question)
        assertEquals("web/prod/STEAM", x.leftOut.single().label)
        assertEquals(2, x.uris.size)
        assertEquals(listOf("qa"), x.skippedEnvironments)
        // A preview has no links.
        assertTrue(OtpExport.parse("""{"count":1,"environments":["p"],"qr_codes":1}""").uris.isEmpty())
    }

    @Test
    fun iconPacksAndFiles() {
        val p = IconPackInfo.parseList("""[{"source":"vault","key":"ICONS","uuid":"u1","name":"Packy","version":2,"icons":1,"size":10},{"source":"device","uuid":"u2","name":"Dev","icons":12}]""")
        assertEquals("Icon pack: Packy, 1 icon", p[0].line)
        assertEquals("Icon pack: Dev, 12 icons", p[1].line)
        assertTrue(p[0].isVault)
        assertFalse(p[1].isVault)
        assertEquals("u1/a.png", PackIcon.parseList("""[{"filename":"a.png","issuers":["x"]}]""").single().ref("u1"))
        assertEquals("File: id_rsa, 1.5 KB", FileInfo.parse("""{"name":"id_rsa","size":1536}""").line)
        assertEquals("File: (no name), 12 B", FileInfo.parse("""{"name":"","size":12}""").line)
        assertEquals("2.0 MB", humanSize(2 * 1024 * 1024))
    }

    @Test
    fun branches() {
        val b = BranchList.parse("""{"default":"main","branches":["main","dev"],"empty":false,"current":"dev","kind":"project"}""")
        assertEquals("dev", b.current)
        assertEquals(2, b.branches.size)
        assertTrue(BranchList.parse("""{"default":"main","branches":[],"empty":true}""").empty)
    }
}
