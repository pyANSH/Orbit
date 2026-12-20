// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.json.JsonObject
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class PhotosTest {
    /**
     * MediaStore as a list: applies the query's structured fields (filter by folder and type, newest first by the
     * sort key then id, below the cursor, limit) the way the SQL does.
     */
    private class FakeStore(val rows: List<PhotoRow>, val legacy: Boolean = false) : PhotoSource {
        val asked = ArrayList<PhotoQuery>()
        override fun query(q: PhotoQuery): List<PhotoRow> {
            asked += q
            return rows.filter { r ->
                val p = r.path.orEmpty()
                when (q.filter) {
                    Photos.VIDEOS -> r.video
                    Photos.SCREENSHOTS -> !r.video && p.contains("Screenshots")
                    Photos.CAMERA -> if (legacy) p.contains("/DCIM/Camera/") else p.startsWith("DCIM/Camera")
                    else -> true
                }
            }.filter { r ->
                val k = Photos.sortKey(r)
                q.beforeKey == null || k < q.beforeKey || (k == q.beforeKey && r.id < q.beforeId!!)
            }.sortedWith(compareByDescending<PhotoRow> { Photos.sortKey(it) }.thenByDescending { it.id }).take(q.limit)
        }
    }

    private fun req(op: String = Photos.LIST, before: String? = null, limit: Int? = null, filter: String? = null) =
        PhotosReqBody("0123456789abcdef", op, before = before, limit = limit, filter = filter)

    private val day = 86_400_000L
    private val t0 = 1_764_000_000_000L

    private val store = FakeStore(
        listOf(
            PhotoRow(1, false, "PXL_1.jpg", "image/jpeg", 4000, 3000, 5_000_000, takenMs = t0, path = "DCIM/Camera/"),
            PhotoRow(2, false, "Screenshot_2.png", "image/png", 1080, 2400, 300_000, takenMs = t0 + day, path = "Pictures/Screenshots/"),
            PhotoRow(3, true, "VID_3.mp4", "video/mp4", 1920, 1080, 50_000_000, takenMs = t0 + 2 * day, durationMs = 12_345, path = "DCIM/Camera/", orientation = 90),
            // no datetaken: sorts by when it was added
            PhotoRow(4, false, "IMG-WA.jpg", "image/jpeg", 800, 600, 90_000, takenMs = null, addedSec = (t0 + 3 * day) / 1000, path = "Pictures/WhatsApp/"),
            // the same time as #1: the id breaks the tie
            PhotoRow(5, false, "PXL_5.jpg", "image/jpeg", 4000, 3000, 5_000_000, takenMs = t0, path = "DCIM/Camera/"),
        ),
    )

    @Test fun bodyParsesAndValidates() {
        val m = Msg("1", Msgs.PHOTOS_REQ, "pc-1", body = OrbitJson.parseToJsonElement(
            """{"req":"0123456789abcdef","op":"list","limit":40,"filter":"camera","before":"1764000000000_5","future":1}""") as JsonObject)
        val b = assertNotNull(m.bodyAs<PhotosReqBody>())
        assertTrue(Photos.valid(b))
        assertFalse(Photos.valid(b.copy(req = "nothex!!nothex!!")))
        assertFalse(Photos.valid(b.copy(op = "wipe")))
        assertFalse(Photos.valid(b.copy(limit = 0)))
        assertFalse(Photos.valid(b.copy(limit = 101)))
        assertFalse(Photos.valid(b.copy(filter = "documents")))
        assertFalse(Photos.valid(b.copy(before = "1764' OR 1=1 --")))
        assertTrue(Photos.valid(b.copy(before = "")))
        assertTrue(Photos.valid(PhotosReqBody(b.req, Photos.GET, id = "v42")))
        assertFalse(Photos.valid(PhotosReqBody(b.req, Photos.GET, id = "42")))
        assertFalse(Photos.valid(PhotosReqBody(b.req, Photos.GET)))
        assertTrue(Photos.valid(PhotosReqBody(b.req, Photos.DELETE, ids = listOf("i1", "v2"))))
        assertFalse(Photos.valid(PhotosReqBody(b.req, Photos.DELETE, ids = emptyList())))
        assertFalse(Photos.valid(PhotosReqBody(b.req, Photos.DELETE, ids = List(101) { "i$it" })))
        assertFalse(Photos.valid(PhotosReqBody(b.req, Photos.DELETE, ids = listOf("i1", "../x"))))
    }

    @Test fun pagesNewestFirstWithACursor() {
        val p1 = Photos.page(store, req(limit = 2), legacyPaths = false, plainKey = false)
        assertEquals(listOf(4L, 3L), p1.rows.map { it.id })
        assertEquals("${t0 + 2 * day}_3", p1.next)
        val p2 = Photos.page(store, req(limit = 2, before = p1.next), legacyPaths = false, plainKey = false)
        assertEquals(listOf(2L, 5L), p2.rows.map { it.id }) // 5 before 1: same time, higher id first
        val p3 = Photos.page(store, req(limit = 2, before = p2.next), legacyPaths = false, plainKey = false)
        assertEquals(listOf(1L), p3.rows.map { it.id })
        assertEquals("", p3.next)
        // A page exactly as long as what is left has no next page either.
        val all = Photos.page(store, req(limit = 5), legacyPaths = false, plainKey = false)
        assertEquals(5, all.rows.size)
        assertEquals("", all.next)
        assertEquals(6, store.asked.last().limit) // one extra row tells whether there is more
    }

    /** The date-added fallback: the cursor carries date_added too, so pages neither skip nor repeat. */
    @Test fun plainKeyPagesByDateAdded() {
        // Taken order and added order disagree: taken says 1 > 2 > 3, added says 3 > 2 > 1.
        val rows = listOf(
            PhotoRow(1, false, "a.jpg", "image/jpeg", takenMs = t0 + 9 * day, addedSec = (t0 + day) / 1000),
            PhotoRow(2, false, "b.jpg", "image/jpeg", takenMs = t0 + 8 * day, addedSec = (t0 + 2 * day) / 1000),
            PhotoRow(3, false, "c.jpg", "image/jpeg", takenMs = t0 + 7 * day, addedSec = (t0 + 3 * day) / 1000),
        )
        // The fake sorts and filters by date_added, as the plain-key SQL does.
        val src = PhotoSource { q ->
            rows.filter { r -> q.beforeKey == null || r.addedSec * 1000 < q.beforeKey || (r.addedSec * 1000 == q.beforeKey && r.id < q.beforeId!!) }
                .sortedWith(compareByDescending<PhotoRow> { it.addedSec }.thenByDescending { it.id }).take(q.limit)
        }
        val seen = ArrayList<Long>()
        var before: String? = null
        for (i in 0 until 4) {
            val pg = Photos.page(src, req(limit = 1, before = before), legacyPaths = false, plainKey = true)
            seen += pg.rows.map { it.id }
            if (pg.next.isEmpty()) break
            assertEquals("${pg.rows.last().addedSec * 1000}_${pg.rows.last().id}", pg.next)
            before = pg.next
        }
        assertEquals(listOf(3L, 2L, 1L), seen)
        assertEquals(t0 + 3 * day, Photos.sortKey(rows[2], plainKey = true))
        assertEquals(t0 + 7 * day, Photos.sortKey(rows[2]))
    }

    @Test fun thumbnailBudgetCountsBase64() {
        assertEquals(4, Photos.base64Len(1))
        assertEquals(4, Photos.base64Len(3))
        assertEquals(8, Photos.base64Len(4))
        // 6 MiB of base64 holds 4.5 MiB of JPEG: a thumbnail that would cross the line is left out, never overshoots.
        val raw = Photos.MAX_THUMB_BYTES
        var used = 0
        var n = 0
        while (Photos.thumbFits(used, raw)) { used += Photos.base64Len(raw); n++ }
        assertTrue(used <= Photos.MAX_THUMBS_BYTES)
        assertTrue(used + Photos.base64Len(raw) > Photos.MAX_THUMBS_BYTES)
        assertTrue(Photos.MAX_THUMBS_BYTES + 100 * 1024 < 8 shl 20) // room for the items' JSON under the PC's 8 MiB cap
        assertEquals(n, Photos.MAX_THUMBS_BYTES / Photos.base64Len(raw))
    }

    @Test fun filters() {
        fun ids(f: String) = Photos.page(store, req(filter = f), false, false).rows.map { it.id }
        assertEquals(listOf(3L, 5L, 1L), ids(Photos.CAMERA))
        assertEquals(listOf(2L), ids(Photos.SCREENSHOTS))
        assertEquals(listOf(3L), ids(Photos.VIDEOS))
        assertEquals(5, ids(Photos.ALL).size)
    }

    @Test fun sqlMatchesTheStructuredQuery() {
        val q = Photos.query(Photos.CAMERA, "1764000000000_5", 10, legacyPaths = false, plainKey = false)
        assertEquals("media_type IN (1, 3) AND relative_path LIKE ? AND " +
            "(COALESCE(datetaken, date_added * 1000) < ? OR (COALESCE(datetaken, date_added * 1000) = ? AND _id < ?))", q.selection)
        assertEquals(listOf("DCIM/Camera%", "1764000000000", "1764000000000", "5"), q.args)
        assertEquals("COALESCE(datetaken, date_added * 1000) DESC, _id DESC", q.sort)
        assertEquals(11, q.limit)
        val legacy = Photos.query(Photos.SCREENSHOTS, null, null, legacyPaths = true, plainKey = true)
        assertEquals("media_type = 1 AND _data LIKE ?", legacy.selection)
        assertEquals(listOf("%Screenshots%"), legacy.args)
        assertEquals("(date_added * 1000) DESC, _id DESC", legacy.sort)
        assertEquals(Photos.DEFAULT_LIMIT + 1, legacy.limit)
        // Garbage never reaches the SQL: an invalid cursor is ignored, an unknown filter is "all", limits are clamped.
        val odd = Photos.query("drop table", "x') --", 5000, false, false)
        assertEquals("media_type IN (1, 3)", odd.selection)
        assertTrue(odd.args.isEmpty())
        assertEquals(Photos.MAX_LIMIT + 1, odd.limit)
    }

    @Test fun legacyPathsFilterTheCameraByFullPath() {
        val old = FakeStore(listOf(
            PhotoRow(1, false, "a.jpg", "image/jpeg", path = "/storage/emulated/0/DCIM/Camera/a.jpg", takenMs = t0),
            PhotoRow(2, false, "b.jpg", "image/jpeg", path = "/storage/emulated/0/Download/b.jpg", takenMs = t0),
        ), legacy = true)
        assertEquals(listOf(1L), Photos.page(old, req(filter = Photos.CAMERA), legacyPaths = true, plainKey = false).rows.map { it.id })
        assertEquals("%/DCIM/Camera/%", old.asked.last().args.first())
    }

    @Test fun rowsMapToItems() {
        val v = Photos.item(store.rows[2])
        assertEquals("v3", v.id)
        assertEquals(true, v.video)
        assertEquals(12_345L, v.durMs)
        assertEquals(1080, v.w) // stored turned 90°: shown portrait
        assertEquals(1920, v.h)
        assertEquals("Camera", v.album)
        assertEquals(Times.formatMillis(t0 + 2 * day), v.taken)

        val wa = Photos.item(store.rows[3])
        assertEquals("i4", wa.id)
        assertNull(wa.video)
        assertNull(wa.durMs)
        assertEquals("WhatsApp", wa.album)
        assertEquals(Times.formatMillis(t0 + 3 * day), wa.taken) // date_added when nothing says when it was taken

        val bare = Photos.item(PhotoRow(9, false, "  ", "application/x-evil", durationMs = 5, path = null))
        assertEquals("Photo 9", bare.name)
        assertNull(bare.mime)
        assertNull(bare.w)
        assertNull(bare.size)
        assertNull(bare.durMs) // photos have no duration
        assertNull(bare.album)

        assertEquals("Screenshots", Photos.album("Pictures/Screenshots/"))
        assertEquals("Screenshots", Photos.album("DCIM/Screenshots"))
        assertEquals("Pictures", Photos.album("/storage/emulated/0/Pictures/x.jpg"))
        assertEquals("Camera", Photos.album("/storage/emulated/0/DCIM/Camera/x.jpg"))
    }

    @Test fun idsAndCursors() {
        assertEquals(42L to true, Photos.parseId("v42"))
        assertEquals(7L to false, Photos.parseId("i7"))
        assertNull(Photos.parseId("x7"))
        assertNull(Photos.parseId("i"))
        assertNull(Photos.parseCursor("1_"))
        assertNull(Photos.parseCursor("-1_2"))
        assertEquals(1764000000000L to 5L, Photos.parseCursor("1764000000000_5"))
        assertNull(Photos.parseCursor("99999999999999999999_1")) // too long for a Long
    }

    @Test fun whoMayAsk() {
        val pcs = setOf("pc-1")
        assertNull(Photos.refusal(pcs, "pc-1", "Desk", "Pixel", localOrigin = true, relayed = false, hasPermission = true))
        assertEquals(403, Photos.refusal(pcs, "pc-2", "Laptop", "Pixel", true, false, true)?.status)
        assertTrue(Photos.refusal(emptySet(), "pc-1", "Desk", "Pixel", true, false, true)!!.error.contains("Features → Files and photos"))
        // An agent's automation on the PC (origin remote) or a message another PC relayed never browses photos.
        assertEquals(403, Photos.refusal(pcs, "pc-1", "Desk", "Pixel", localOrigin = false, relayed = false, hasPermission = true)?.status)
        assertEquals(403, Photos.refusal(pcs, "pc-1", "Desk", "Pixel", localOrigin = true, relayed = true, hasPermission = true)?.status)
        assertEquals(409, Photos.refusal(pcs, "pc-1", "Desk", "Pixel", true, false, hasPermission = false)?.status)
    }

    @Test fun viewCopies() {
        assertFalse(Photos.viewAsJpeg("image/jpeg"))
        assertFalse(Photos.viewAsJpeg("image/webp"))
        assertFalse(Photos.viewAsJpeg("video/mp4"))
        assertTrue(Photos.viewAsJpeg("image/heic"))
        assertTrue(Photos.viewAsJpeg("image/x-adobe-dng"))
        assertTrue(Photos.viewAsJpeg(null))
    }

    @Test fun replyRoundTrips() {
        val r = PhotosReply(items = listOf(Photos.item(store.rows[0]).copy(thumb = "AAAA")), next = "1_2")
        val back = OrbitJson.decodeFromString(PhotosReply.serializer(), OrbitJson.encodeToString(PhotosReply.serializer(), r))
        assertEquals(r, back)
        assertEquals("Off", Photos.summary(emptyList()))
        assertEquals("Desk and Laptop", Photos.summary(listOf("Desk", "Laptop")))
        assertEquals(setOf("a", "b"), Photos.toggle(setOf("a"), "b", true))
        assertEquals(emptySet(), Photos.toggle(setOf("a"), "a", false))
    }
}
