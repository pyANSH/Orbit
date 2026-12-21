// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.json.JsonObject
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class PcShotsTest {
    private val sha = "a".repeat(64)

    @Test fun bodyParsesAndValidates() {
        val m = Msg("1", Msgs.PC_SHOT, "agent-1", body = OrbitJson.parseToJsonElement(
            """{"name":"Screenshot 2026-11-05 013210.png","size":1234,"sha256":"$sha","mime":"image/png","future":1}""") as JsonObject)
        val b = assertNotNull(m.bodyAs<PcShotBody>())
        assertEquals(1234, b.size)
        assertTrue(PcShots.valid(b))
        assertFalse(PcShots.valid(b.copy(mime = "application/x-msdownload")))
        assertFalse(PcShots.valid(b.copy(size = PcShots.MAX_AUTO + 1)))
        assertFalse(PcShots.valid(b.copy(size = 0)))
        assertFalse(PcShots.valid(b.copy(sha256 = "xyz")))
        assertFalse(PcShots.valid(b.copy(name = "")))
    }

    @Test fun fileNameStripsPathsControlsAndBidi() {
        assertEquals("Screenshot 2026-11-05 013210.png", PcShots.fileName("Screenshot 2026-11-05 013210.png", "image/png"))
        assertEquals("evil.png", PcShots.fileName("..\\..\\Windows/System32/evil.png", "image/png"))
        assertEquals("cat.png", PcShots.fileName("/sdcard/../cat.png", "image/png"))
        // U+202E (right-to-left override) would make "gnp.exe" read as "exe.png".
        assertEquals("photoexe.png", PcShots.fileName("photo\u202Eexe.png", "image/png"))
        assertEquals("ab.png", PcShots.fileName("a\u0000\u0007\u200Bb.png", "image/png"))
        assertEquals("ab.png", PcShots.fileName("a\u2028\tb.png", "image/png"))
        assertEquals("x.png", PcShots.fileName("x<>:\"|?*.png", "image/png"))
        assertEquals("hidden.png", PcShots.fileName("...hidden.png", "image/png"))
        assertEquals("Screenshot.png", PcShots.fileName("   ", "image/png"))
        assertEquals("Screenshot.png", PcShots.fileName(null, "image/png"))
        assertEquals("Screenshot.png", PcShots.fileName("\u202E\u202E", "image/png"))
        assertEquals("png.jpg", PcShots.fileName(".png", "image/jpeg", fallback = "Shot"), "leading dots go, the rest is the name")
        assertEquals("Shot.jpg", PcShots.fileName("...", "image/jpeg", fallback = "Shot"))
        assertEquals(PcShots.fileName("a".repeat(500) + ".png", "image/png")!!.length, 120 + 4)
    }

    @Test fun extensionAlwaysMatchesMime() {
        assertEquals("shot.jpg", PcShots.fileName("shot.png", "image/jpeg"))
        assertEquals("shot.jpeg", PcShots.fileName("shot.JPEG", "image/jpeg"), "a matching extension is kept (lowercased)")
        assertEquals("payload.png", PcShots.fileName("payload.exe", "image/png"))
        assertEquals("doc.pdf.png", PcShots.fileName("doc.pdf.exe", "image/png"))
        assertEquals("v1.2 notes.webp", PcShots.fileName("v1.2 notes", "image/webp"))
        assertEquals("noext.png", PcShots.fileName("noext", "image/png; charset=binary"))
        assertEquals("a.jpg", PcShots.fileName("a", "image/jpg"))
        assertNull(PcShots.fileName("a.svg", "image/svg+xml"))
        assertNull(PcShots.fileName("a.png", null))
        assertNull(PcShots.fileName("a.html", "text/html"))
    }

    @Test fun sniffsBySignature() {
        val png = byteArrayOf(0x89.toByte(), 'P'.code.toByte(), 'N'.code.toByte(), 'G'.code.toByte(), 0x0D, 0x0A, 0x1A, 0x0A)
        assertEquals("image/png", PcShots.sniff(png))
        assertEquals("image/jpeg", PcShots.sniff(byteArrayOf(0xFF.toByte(), 0xD8.toByte(), 0xFF.toByte(), 0xE0.toByte())))
        assertEquals("image/webp", PcShots.sniff("RIFF\u0000\u0000\u0000\u0000WEBPVP8 ".toByteArray(Charsets.ISO_8859_1)))
        assertNull(PcShots.sniff("<html>".toByteArray()))
        assertNull(PcShots.sniff("MZ\u0090\u0000".toByteArray(Charsets.ISO_8859_1)))
        assertNull(PcShots.sniff(png, 3), "only the bytes read count")
        assertNull(PcShots.sniff(ByteArray(0)))
    }

    @Test fun grabErrors() {
        assertEquals("Not allowed on Desk", PcShots.grabError(403, "Desk", "Forbidden"))
        assertEquals("Desk is locked", PcShots.grabError(409, "Desk", "locked"))
        assertEquals("Slow down", PcShots.grabError(429, "Desk"))
        assertEquals("Update Orbithread on Desk to take screenshots", PcShots.grabError(404, "Desk", "HTTP 404"))
        assertEquals("Desk: Timed out", PcShots.grabError(0, "Desk", "Timed out"))
        assertEquals("Can't reach Desk", PcShots.grabError(0, "Desk", ""))
        assertEquals("Couldn't take a screenshot of Desk", PcShots.grabError(500, "Desk", "HTTP 500"))
        assertEquals("Couldn't take a screenshot of Desk: no display", PcShots.grabError(500, "Desk", "no display"))
        assertEquals("Off on Pixel", PcShots.offText("Pixel"))
    }

    @Test fun grabNameIsSafe() {
        assertEquals("Screenshot Desk PC 2026-11-05 013210.png", PcShots.grabName("Desk PC", "2026-11-05 013210", "image/png"))
        assertEquals("Screenshot ..evil 2026-11-05 013210.jpg", PcShots.grabName("../\u202Eevil", "2026-11-05 013210", "image/jpeg"))
    }

    @Test fun picksLastUsedPc() {
        val a = PcShots.Pc("a", "A", online = false)
        val b = PcShots.Pc("b", "B", online = true)
        val c = PcShots.Pc("c", "C", online = true)
        assertEquals(a, PcShots.pick("a", listOf(a, b, c)), "last used wins even offline")
        assertEquals(b, PcShots.pick("gone", listOf(a, b, c)), "unpaired \u2192 first online")
        assertEquals(b, PcShots.pick(null, listOf(a, b, c)))
        assertEquals(a, PcShots.pick(null, listOf(a)), "none online \u2192 first paired")
        assertNull(PcShots.pick("a", emptyList()))
    }

    @Test fun pendingMatchesTheAnnouncedFile() {
        val p = PcShots.Pending()
        val body = PcShotBody("Screenshot 1.png", 100, sha, "image/png")
        p.add("pc1", body, 0)
        assertNull(p.take("pc2", "Screenshot 1.png", 100, 1), "another PC's file is not it")
        assertNull(p.take("pc1", "Screenshot 1.png", 101, 1), "size must match")
        assertNull(p.take("pc1", "Other.png", 100, 1))
        assertNull(p.take("pc1", "Screenshot 1.png", null, 1))
        val hit = assertNotNull(p.take("pc1", "Screenshot 1.png", 100, 1))
        assertEquals(sha, hit.body.sha256)
        assertNull(p.take("pc1", "Screenshot 1.png", 100, 2), "matched once")
        // Names compared after the share path's own cleaning too.
        p.add("pc1", PcShotBody("dir/Snip.png", 5, sha, "image/png"), 0)
        assertNotNull(p.take("pc1", "Snip.png", 5, 1))
    }

    @Test fun pendingExpiresRefusesAndCaps() {
        val p = PcShots.Pending(ttlMs = 1000, max = 2)
        p.add("pc1", PcShotBody("a.png", 1, sha, "image/png"), 0, refused = true)
        assertTrue(assertNotNull(p.take("pc1", "a.png", 1, 500)).refused)
        p.add("pc1", PcShotBody("a.png", 1, sha, "image/png"), 0)
        assertNull(p.take("pc1", "a.png", 1, 1001), "expired")
        p.add("pc1", PcShotBody("a.png", 1, "1".repeat(64), "image/png"), 0)
        p.add("pc1", PcShotBody("b.png", 1, "2".repeat(64), "image/png"), 0)
        p.add("pc1", PcShotBody("c.png", 1, "3".repeat(64), "image/png"), 0)
        assertEquals(2, p.size())
        assertNull(p.take("pc1", "a.png", 1, 1), "oldest dropped")
        // Same content announced again replaces the earlier entry.
        p.add("pc1", PcShotBody("c2.png", 1, "3".repeat(64), "image/png"), 0)
        assertNull(p.take("pc1", "c.png", 1, 1))
        assertNotNull(p.take("pc1", "c2.png", 1, 1))
    }

    @Test fun replyAndRequestEncode() {
        val r = OrbitJson.parseToJsonElement(encodeJson(PcShotReply(sha, "a.png", 409, "Off on Pixel"))) as JsonObject
        assertEquals("409", r["status"].toString())
        val q = OrbitJson.parseToJsonElement(encodeJson(ScreenShotRequest())) as JsonObject
        assertEquals("\"primary\"", q["display"].toString())
        assertEquals("\"png\"", q["format"].toString())
    }

    // PROTOCOL 31.4: a relayed phone_shot gets this phone's own trust; off / refused ones are remembered as refused so
    // their share file is dropped (not saved to Downloads as a normal file).
    @Test fun phoneShotDecisionAndRefusedFileDropped() {
        assertEquals(Decision.DENY, PcShots.phoneShotDecision(false, true) { Decision.ALLOW })
        assertEquals(Decision.DENY, PcShots.phoneShotDecision(false, false) { Decision.ALLOW })
        assertEquals(Decision.ALLOW, PcShots.phoneShotDecision(true, true) { Decision.DENY })
        assertEquals(Decision.DENY, PcShots.phoneShotDecision(true, false) { PhoneTrust.decide(PhoneTrust.CONTROL, PhonePerm.SHARE, true) })
        assertEquals(Decision.ASK, PcShots.phoneShotDecision(true, false) { Decision.ASK })
        val p = PcShots.Pending()
        val key = PcShots.phoneKey("pixel")
        val b = PcShotBody("Screenshot.png", 10, sha, "image/png")
        p.add(key, b, 0, refused = true)
        assertNull(p.takeExpected(key, "Screenshot.png", 10, 1))
        assertTrue(assertNotNull(p.take(key, "Screenshot.png", 10, 1)).refused)
    }
}
