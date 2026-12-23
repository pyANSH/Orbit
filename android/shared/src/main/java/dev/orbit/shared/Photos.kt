// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable

// Your phone's photos on your PCs (PROTOCOL 45). A paired PC's dashboard asks with Msg `photos_req`; the phone
// answers that PC directly: `POST /api/phone/photos/{req}` (a page, a delete result or a refusal) or
// `POST /api/phone/photos/{req}/file` (one photo's bytes). Everything here is pure: the MediaStore reads live in the
// app ([PhotoSource]), so paging and the row → item mapping are tested with fakes.

/** `photos_req` body (45.1). */
@Serializable
data class PhotosReqBody(
    val req: String,
    val op: String,
    val before: String? = null,
    val limit: Int? = null,
    val filter: String? = null,
    val id: String? = null,
    val view: Boolean? = null,
    val ids: List<String>? = null,
)

/** One photo or video of a page (45.2). [thumb] = base64 JPEG. [taken] = RFC 3339 UTC. */
@Serializable
data class PhotoItem(
    val id: String,
    val name: String,
    val mime: String? = null,
    val w: Int? = null,
    val h: Int? = null,
    val size: Long? = null,
    val taken: String,
    val video: Boolean? = null,
    val durMs: Long? = null,
    val album: String? = null,
    val thumb: String? = null,
)

/** The phone's answer posted to `POST /api/phone/photos/{req}`. */
@Serializable
data class PhotosReply(
    val items: List<PhotoItem>? = null,
    val next: String? = null,
    val deleted: List<String>? = null,
    val error: String? = null,
    val status: Int? = null,
)

/** One MediaStore row (Files collection, images and videos), as read by the app. */
data class PhotoRow(
    val id: Long,
    val video: Boolean,
    val name: String?,
    val mime: String?,
    val width: Int = 0,
    val height: Int = 0,
    val size: Long = 0,
    /** `datetaken` (ms), null when the file has none. */
    val takenMs: Long? = null,
    /** `date_added` (s). */
    val addedSec: Long = 0,
    val durationMs: Long? = null,
    /** RELATIVE_PATH (Android 10+) or the file path (`_data`, older). */
    val path: String? = null,
    val orientation: Int = 0,
)

/**
 * What one page asks MediaStore: [filter], newest first from below the cursor ([beforeKey], [beforeId]), at most
 * [limit] rows. [selection] / [args] / [sort] are the same as SQL for the Files collection; a fake source applies the
 * structured fields instead.
 */
data class PhotoQuery(
    val filter: String,
    val beforeKey: Long?,
    val beforeId: Long?,
    val limit: Int,
    val selection: String,
    val args: List<String>,
    val sort: String,
)

/** Reads MediaStore (the app) or a list (tests): rows in [PhotoQuery.sort] order, at most [PhotoQuery.limit]. */
fun interface PhotoSource {
    fun query(q: PhotoQuery): List<PhotoRow>
}

object Photos {
    const val LIST = "list"
    const val GET = "get"
    const val DELETE = "delete"
    val OPS = setOf(LIST, GET, DELETE)

    const val ALL = "all"
    const val CAMERA = "camera"
    const val SCREENSHOTS = "screenshots"
    const val VIDEOS = "videos"
    val FILTERS = setOf(ALL, CAMERA, SCREENSHOTS, VIDEOS)

    const val DEFAULT_LIMIT = 60
    const val MAX_LIMIT = 100
    const val MAX_DELETE = 100
    /**
     * Thumbnails: longer side about this, JPEG at [THUMB_QUALITY]; at most [MAX_THUMB_BYTES] each; their base64
     * together at most [MAX_THUMBS_BYTES] a page (the PC takes a page of ≤ 8 MiB).
     */
    const val THUMB_PX = 320
    const val THUMB_QUALITY = 70
    const val MAX_THUMB_BYTES = 200 * 1024
    const val MAX_THUMBS_BYTES = 6 shl 20
    /** A view copy (HEIC → JPEG): longer side at most this. */
    const val VIEW_PX = 2048

    /** MediaStore.Files.FileColumns.MEDIA_TYPE_IMAGE / _VIDEO. */
    const val MEDIA_IMAGE = 1
    const val MEDIA_VIDEO = 3

    private val ID = Regex("^[iv][0-9]{1,19}$")
    private val REQ = Regex("^[0-9a-f]{16}$")
    private val CURSOR = Regex("^([0-9]{1,19})_([0-9]{1,19})$")

    fun validId(id: String?): Boolean = id != null && ID.matches(id)

    /** MediaStore id and kind of a photo id ("i42" → 42, image). */
    fun parseId(id: String): Pair<Long, Boolean>? =
        if (!validId(id)) null else id.substring(1).toLongOrNull()?.let { it to (id[0] == 'v') }

    fun idOf(row: PhotoRow): String = (if (row.video) "v" else "i") + row.id

    /** A well-formed request this phone acts on. */
    fun valid(b: PhotosReqBody): Boolean {
        if (!REQ.matches(b.req) || b.op !in OPS) return false
        return when (b.op) {
            LIST -> (b.filter == null || b.filter in FILTERS) && (b.limit == null || b.limit in 1..MAX_LIMIT) &&
                (b.before.isNullOrEmpty() || parseCursor(b.before) != null)
            GET -> validId(b.id)
            else -> !b.ids.isNullOrEmpty() && b.ids.size <= MAX_DELETE && b.ids.all { validId(it) }
        }
    }

    /** "<sort key ms>_<MediaStore id>" → the pair; null for anything else. */
    fun parseCursor(c: String?): Pair<Long, Long>? {
        val m = CURSOR.matchEntire(c ?: return null) ?: return null
        val k = m.groupValues[1].toLongOrNull() ?: return null
        val id = m.groupValues[2].toLongOrNull() ?: return null
        return k to id
    }

    fun cursorOf(row: PhotoRow, plainKey: Boolean = false): String = "${sortKey(row, plainKey)}_${row.id}"

    /**
     * The time a page sorts by: when it was taken, else when it was added — exactly [keyExpr], so a cursor matches the
     * SQL. [plainKey]: when it was added only.
     */
    fun sortKey(row: PhotoRow, plainKey: Boolean = false): Long = if (plainKey) row.addedSec * 1000 else row.takenMs ?: (row.addedSec * 1000)

    /** The SQL sort key. [plainKey]: `date_added` only, for a MediaStore that refuses the expression. */
    fun keyExpr(plainKey: Boolean): String = if (plainKey) "(date_added * 1000)" else "COALESCE(datetaken, date_added * 1000)"

    /**
     * The query for one page. [legacyPaths]: before Android 10 the folder is in `_data` (a full path), else in
     * `relative_path`. Asks for limit + 1 rows: the extra one tells whether there is a next page.
     */
    fun query(filter: String?, before: String?, limit: Int?, legacyPaths: Boolean, plainKey: Boolean): PhotoQuery {
        val f = filter?.takeIf { it in FILTERS } ?: ALL
        val n = (limit ?: DEFAULT_LIMIT).coerceIn(1, MAX_LIMIT)
        val cur = parseCursor(before)
        val key = keyExpr(plainKey)
        val pathCol = if (legacyPaths) "_data" else "relative_path"
        val sel = ArrayList<String>()
        val args = ArrayList<String>()
        when (f) {
            VIDEOS -> sel += "media_type = $MEDIA_VIDEO"
            SCREENSHOTS -> { sel += "media_type = $MEDIA_IMAGE"; sel += "$pathCol LIKE ?"; args += "%Screenshots%" }
            CAMERA -> { sel += "media_type IN ($MEDIA_IMAGE, $MEDIA_VIDEO)"; sel += "$pathCol LIKE ?"; args += if (legacyPaths) "%/DCIM/Camera/%" else "DCIM/Camera%" }
            else -> sel += "media_type IN ($MEDIA_IMAGE, $MEDIA_VIDEO)"
        }
        if (cur != null) {
            sel += "($key < ? OR ($key = ? AND _id < ?))"
            args += cur.first.toString(); args += cur.first.toString(); args += cur.second.toString()
        }
        return PhotoQuery(f, cur?.first, cur?.second, n + 1, sel.joinToString(" AND "), args, "$key DESC, _id DESC")
    }

    /** One page: the rows (at most the limit) and the next cursor ("" = this was the last page). */
    data class Page(val rows: List<PhotoRow>, val next: String)

    fun page(source: PhotoSource, b: PhotosReqBody, legacyPaths: Boolean, plainKey: Boolean): Page {
        val q = query(b.filter, b.before, b.limit, legacyPaths, plainKey)
        val rows = source.query(q).take(q.limit)
        val n = q.limit - 1
        return if (rows.size > n) Page(rows.take(n), cursorOf(rows[n - 1], plainKey)) else Page(rows, "")
    }

    /** The album a path belongs to: Camera, Screenshots, or the folder's name. */
    fun album(path: String?): String? {
        val p = path?.replace('\\', '/')?.trimEnd('/') ?: return null
        if (p.contains("/Screenshots", ignoreCase = true) || p.startsWith("Screenshots", ignoreCase = true)) return "Screenshots"
        if (p.contains("DCIM/Camera", ignoreCase = true)) return "Camera"
        // relative_path is the folder ("Pictures/WhatsApp/"); _data the file ("/storage/…/Pictures/x.jpg").
        val dir = if (p.substringAfterLast('/').contains('.')) p.substringBeforeLast('/', "") else p
        return dir.substringAfterLast('/').takeIf { it.isNotBlank() }?.take(64)
    }

    /** A row as an item (without its thumbnail). Width and height are as shown (a portrait photo stored turned). */
    fun item(row: PhotoRow): PhotoItem {
        val turned = row.orientation == 90 || row.orientation == 270
        val w = (if (turned) row.height else row.width).takeIf { it > 0 }
        val h = (if (turned) row.width else row.height).takeIf { it > 0 }
        val name = row.name?.trim()?.takeIf { it.isNotEmpty() } ?: "${if (row.video) "Video" else "Photo"} ${row.id}"
        return PhotoItem(
            id = idOf(row), name = name, mime = row.mime?.lowercase()?.takeIf { it.startsWith("image/") || it.startsWith("video/") },
            w = w, h = h, size = row.size.takeIf { it > 0 }, taken = Times.formatMillis(sortKey(row)),
            video = row.video.takeIf { it }, durMs = row.durationMs?.takeIf { row.video && it > 0 }, album = album(row.path),
        )
    }

    /**
     * A view copy is JPEG when the original isn't something a browser shows (HEIC, HEIF, DNG, …). Videos go as they are.
     */
    fun viewAsJpeg(mime: String?): Boolean {
        val m = mime?.lowercase() ?: return true
        if (m.startsWith("video/")) return false
        return m !in setOf("image/jpeg", "image/png", "image/webp", "image/gif")
    }

    /** Why this phone doesn't answer [pc] (null = it may). Checked in this order. */
    data class Refusal(val status: Int, val error: String)

    fun refusal(
        shareWith: Set<String>, pcId: String, pcName: String, phoneName: String,
        localOrigin: Boolean, relayed: Boolean, hasPermission: Boolean,
    ): Refusal? = when {
        relayed || !localOrigin -> Refusal(403, "Only someone at $pcName can browse $phoneName's photos")
        pcId !in shareWith -> Refusal(403, "$phoneName doesn't share its photos with $pcName. Turn it on in Orbithread on the phone: Settings → Features → Files and photos.")
        !hasPermission -> Refusal(409, "Orbithread on $phoneName needs photo access. Open Orbithread on the phone and allow it.")
        else -> null
    }

    /** Settings: the PCs photos are shared with, toggled, keeping only ids still paired. */
    fun toggle(current: Set<String>, pcId: String, on: Boolean): Set<String> = if (on) current + pcId else current - pcId

    /** Length of [n] bytes as base64 (padded). */
    fun base64Len(n: Int): Int = (n + 2) / 3 * 4

    /** Whether a thumbnail of [bytes] still fits a page that has [used] base64 bytes of thumbnails already. */
    fun thumbFits(used: Int, bytes: Int): Boolean = used + base64Len(bytes) <= MAX_THUMBS_BYTES

    fun summary(names: List<String>): String = when (names.size) {
        0 -> "Off"
        1 -> names[0]
        2 -> "${names[0]} and ${names[1]}"
        else -> "${names[0]}, ${names[1]} and ${names.size - 2} more"
    }
}
