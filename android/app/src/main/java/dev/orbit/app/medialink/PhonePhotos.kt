// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.medialink

import android.Manifest
import android.content.ContentResolver
import android.content.ContentUris
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.MediaStore
import android.util.Size
import dev.orbit.app.data.AgentEntry
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.sync.granted
import dev.orbit.app.tel.TelConsent
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Msg
import dev.orbit.shared.PhotoQuery
import dev.orbit.shared.PhotoRow
import dev.orbit.shared.PhotoSource
import dev.orbit.shared.Photos
import dev.orbit.shared.PhotosReply
import dev.orbit.shared.PhotosReqBody
import dev.orbit.shared.bodyAs
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.util.Base64

/**
 * Your phone's photos on your PCs (PROTOCOL 45, phone side). A paired PC's dashboard sends `photos_req`; this phone
 * answers that PC directly (`POST /api/phone/photos/{req}` or `…/file`) only when the PC is one of those photos are shared with,
 * the request came from someone at that PC (origin local, not relayed) and photo access is granted. Pages are read
 * from MediaStore's Files collection (images and videos, newest first, [Photos.page]) with a small JPEG thumbnail
 * each; one photo goes as the original, or for viewing as a JPEG when a browser can't show it (HEIC, DNG…). Deleting
 * always goes through Android's own confirmation on the phone ([PhotoDeleteActivity], Android 11+: moved to trash).
 */
object PhonePhotos {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    /** At most this many requests read MediaStore at once (a PC scrolling fast asks for several pages). */
    private val busy = Semaphore(3)
    /** View copies are decoded one at a time: each bitmap is up to [Photos.VIEW_PX]² × 4 bytes. */
    private val viewing = Semaphore(1)
    /** This MediaStore refused the date-taken sort expression once: sort by date added from now on. */
    @Volatile private var plainKey = false

    private const val REPLY_TIMEOUT = 20_000

    /** READ_MEDIA_IMAGES + READ_MEDIA_VIDEO on 13+, READ_EXTERNAL_STORAGE below. Videos are optional. */
    val permissions: Array<String>
        get() = if (Build.VERSION.SDK_INT >= 33) arrayOf(Manifest.permission.READ_MEDIA_IMAGES, Manifest.permission.READ_MEDIA_VIDEO)
        else arrayOf(Manifest.permission.READ_EXTERNAL_STORAGE)

    fun hasPermission(ctx: Context): Boolean = granted(ctx, permissions[0])

    fun hasVideos(ctx: Context): Boolean = permissions.all { granted(ctx, it) }

    /** Msg `photos_req` (45.1) from paired PC [pc], addressed to this phone (the caller checked both). */
    fun onMessage(ctx: Context, m: Msg, pc: AgentEntry) {
        val b = m.bodyAs<PhotosReqBody>()?.takeIf { Photos.valid(it) } ?: return
        val app = ctx.applicationContext
        scope.launch { busy.withPermit { handle(app, m, b, pc) } }
    }

    private suspend fun handle(ctx: Context, m: Msg, b: PhotosReqBody, pc: AgentEntry) {
        val s = OrbitSettings.get(ctx).snapshot()
        val phone = s.phoneName.ifBlank { Build.MODEL ?: "the phone" }
        Photos.refusal(s.photoPcs, pc.id, pc.name, phone, m.isLocalOrigin, m.isRelayed, hasPermission(ctx))?.let {
            reply(ctx, pc.id, b.req, PhotosReply(error = it.error, status = it.status))
            return
        }
        try {
            when (b.op) {
                Photos.LIST -> list(ctx, pc, b)
                Photos.GET -> get(ctx, pc, b, phone)
                Photos.DELETE -> delete(ctx, m, pc, b)
            }
        } catch (e: SecurityException) {
            reply(ctx, pc.id, b.req, PhotosReply(error = "Orbithread on $phone needs photo access. Open Orbithread on the phone and allow it.", status = 409))
        } catch (e: Exception) {
            reply(ctx, pc.id, b.req, PhotosReply(error = "Couldn't read the photos on $phone", status = 503))
        }
    }

    internal suspend fun reply(ctx: Context, pcId: String, req: String, r: PhotosReply): ApiResult<Unit> =
        OrbitRepository.get(ctx).callAgentById(pcId, REPLY_TIMEOUT) { photosReply(req, r) }

    // ---- list ----

    private suspend fun list(ctx: Context, pc: AgentEntry, b: PhotosReqBody) {
        val legacy = Build.VERSION.SDK_INT < 29
        val src = MediaStoreSource(ctx.contentResolver)
        val page = if (plainKey) Photos.page(src, b, legacy, true) else try {
            Photos.page(src, b, legacy, false)
        } catch (e: IllegalArgumentException) {
            plainKey = true
            Photos.page(src, b, legacy, true)
        } catch (e: android.database.sqlite.SQLiteException) {
            plainKey = true
            Photos.page(src, b, legacy, true)
        }
        var used = 0 // base64 bytes of the thumbnails so far: what the PC's 8 MiB page cap sees
        val enc = Base64.getEncoder()
        val items = page.rows.map { row ->
            val th = if (Photos.thumbFits(used, 1)) runCatching { thumbnail(ctx.contentResolver, row) }.getOrNull()
                ?.takeIf { Photos.thumbFits(used, it.size) } else null
            val b64 = th?.let { enc.encodeToString(it) }
            if (b64 != null) used += b64.length
            Photos.item(row).copy(thumb = b64)
        }
        reply(ctx, pc.id, b.req, PhotosReply(items = items, next = page.next))
    }

    private fun contentUri(id: Long, video: Boolean): Uri =
        ContentUris.withAppendedId(if (video) MediaStore.Video.Media.EXTERNAL_CONTENT_URI else MediaStore.Images.Media.EXTERNAL_CONTENT_URI, id)

    /** A JPEG thumbnail, longer side about [Photos.THUMB_PX], ≤ [Photos.MAX_THUMB_BYTES]; null = none. */
    private fun thumbnail(cr: ContentResolver, row: PhotoRow): ByteArray? {
        val bmp: Bitmap = if (Build.VERSION.SDK_INT >= 29) {
            cr.loadThumbnail(contentUri(row.id, row.video), Size(Photos.THUMB_PX, Photos.THUMB_PX), null)
        } else {
            @Suppress("DEPRECATION")
            if (row.video) MediaStore.Video.Thumbnails.getThumbnail(cr, row.id, MediaStore.Video.Thumbnails.MINI_KIND, null)
            else MediaStore.Images.Thumbnails.getThumbnail(cr, row.id, MediaStore.Images.Thumbnails.MINI_KIND, null)
        } ?: return null
        val scaled = scaleDown(bmp, Photos.THUMB_PX * 5 / 4)
        try {
            for (q in intArrayOf(Photos.THUMB_QUALITY, 50)) {
                val out = ByteArrayOutputStream()
                if (!scaled.compress(Bitmap.CompressFormat.JPEG, q, out)) return null
                if (out.size() <= Photos.MAX_THUMB_BYTES) return out.toByteArray()
            }
            return null
        } finally {
            if (scaled !== bmp) scaled.recycle()
            bmp.recycle()
        }
    }

    private fun scaleDown(bmp: Bitmap, maxSide: Int): Bitmap {
        val side = maxOf(bmp.width, bmp.height)
        if (side <= maxSide || side <= 0) return bmp
        val f = maxSide.toFloat() / side
        return Bitmap.createScaledBitmap(bmp, maxOf(1, (bmp.width * f).toInt()), maxOf(1, (bmp.height * f).toInt()), true)
    }

    // ---- get ----

    private class Meta(val name: String?, val mime: String?)

    private fun meta(cr: ContentResolver, uri: Uri): Meta? =
        cr.query(uri, arrayOf(MediaStore.MediaColumns.DISPLAY_NAME, MediaStore.MediaColumns.MIME_TYPE), null, null, null)?.use { c ->
            if (!c.moveToFirst()) null else Meta(c.getString(0), c.getString(1))
        }

    private suspend fun get(ctx: Context, pc: AgentEntry, b: PhotosReqBody, phone: String) {
        val (id, video) = Photos.parseId(b.id!!) ?: return
        val cr = ctx.contentResolver
        val uri = contentUri(id, video)
        val gone = PhotosReply(error = "That photo is no longer on $phone", status = 404)
        val meta = meta(cr, uri) ?: run { reply(ctx, pc.id, b.req, gone); return }
        val repo = OrbitRepository.get(ctx)
        val name = meta.name?.takeIf { it.isNotBlank() } ?: (b.id + if (video) ".mp4" else ".jpg")
        if (b.view == true && !video && Photos.viewAsJpeg(meta.mime)) {
            val jpeg = viewing.withPermit { viewJpeg(cr, uri) } // one decoded bitmap at a time (≤ 2048 px, ~16 MB)
                ?: run { reply(ctx, pc.id, b.req, PhotosReply(error = "That photo can't be shown on a PC; save it instead", status = 415)); return }
            val jpgName = name.substringBeforeLast('.', name) + ".jpg"
            repo.callAgentById(pc.id, REPLY_TIMEOUT) { photosFile(b.req, jpgName, "image/jpeg", jpeg.size.toLong(), ByteArrayInputStream(jpeg)) }
            return
        }
        val afd = runCatching { cr.openAssetFileDescriptor(uri, "r") }.getOrNull() ?: run { reply(ctx, pc.id, b.req, gone); return }
        afd.use {
            val len = it.length.takeIf { n -> n >= 0 } ?: -1L
            val mime = meta.mime?.lowercase()?.takeIf { m -> m.startsWith("image/") || m.startsWith("video/") } ?: "application/octet-stream"
            repo.callAgentById(pc.id, REPLY_TIMEOUT) { photosFile(b.req, name, mime, len, it.createInputStream()) }
        }
    }

    /** The photo as a JPEG a browser shows, longer side ≤ [Photos.VIEW_PX]; null when Android can't decode it. */
    private fun viewJpeg(cr: ContentResolver, uri: Uri): ByteArray? = runCatching {
        val bmp = if (Build.VERSION.SDK_INT >= 28) {
            ImageDecoder.decodeBitmap(ImageDecoder.createSource(cr, uri)) { d, info, _ ->
                d.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
                val side = maxOf(info.size.width, info.size.height)
                if (side > Photos.VIEW_PX) {
                    val f = Photos.VIEW_PX.toFloat() / side
                    d.setTargetSize(maxOf(1, (info.size.width * f).toInt()), maxOf(1, (info.size.height * f).toInt()))
                }
            }
        } else {
            val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            cr.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
            var sample = 1
            while (maxOf(bounds.outWidth, bounds.outHeight) / sample > Photos.VIEW_PX) sample *= 2
            cr.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, BitmapFactory.Options().apply { inSampleSize = sample }) }
        } ?: return null
        try {
            ByteArrayOutputStream().also { bmp.compress(Bitmap.CompressFormat.JPEG, 90, it) }.toByteArray()
        } finally {
            bmp.recycle()
        }
    }.getOrNull()

    // ---- delete ----

    private suspend fun delete(ctx: Context, m: Msg, pc: AgentEntry, b: PhotosReqBody) {
        if (Build.VERSION.SDK_INT < 30) {
            reply(ctx, pc.id, b.req, PhotosReply(error = "Deleting from a PC needs Android 11 or newer on the phone", status = 501))
            return
        }
        val ids = b.ids.orEmpty()
        val text = if (ids.size == 1) "${pc.name} wants to delete a photo" else "${pc.name} wants to delete ${ids.size} photos and videos"
        val i = Intent(ctx, PhotoDeleteActivity::class.java)
            .putExtra(PhotoDeleteActivity.EXTRA_PC, pc.id)
            .putExtra(PhotoDeleteActivity.EXTRA_REQ, b.req)
            .putStringArrayListExtra(PhotoDeleteActivity.EXTRA_IDS, ArrayList(ids))
        TelConsent.ask(ctx, i, m.id, text, noHistory = false)
    }

    /** Which of [ids] are still there (not deleted, not in the trash). */
    internal fun present(cr: ContentResolver, ids: List<String>): Set<String> = ids.filterTo(HashSet()) { id ->
        val (n, video) = Photos.parseId(id) ?: return@filterTo false
        runCatching { cr.query(contentUri(n, video), arrayOf(MediaStore.MediaColumns._ID), null, null, null)?.use { it.moveToFirst() } }.getOrNull() == true
    }

    internal fun uris(ids: List<String>): List<Uri> = ids.mapNotNull { id -> Photos.parseId(id)?.let { (n, v) -> contentUri(n, v) } }

    internal fun launch(block: suspend () -> Unit) {
        scope.launch { runCatching { block() } }
    }

    /** MediaStore's Files collection (images and videos this app may read), as [PhotoRow]s. */
    private class MediaStoreSource(private val cr: ContentResolver) : PhotoSource {
        override fun query(q: PhotoQuery): List<PhotoRow> {
            val legacy = Build.VERSION.SDK_INT < 29
            val proj = arrayOf("_id", "media_type", "_display_name", "mime_type", "width", "height", "_size", "datetaken", "date_added",
                "duration", if (legacy) "_data" else "relative_path", "orientation")
            val args = Bundle().apply {
                putString(ContentResolver.QUERY_ARG_SQL_SELECTION, q.selection)
                putStringArray(ContentResolver.QUERY_ARG_SQL_SELECTION_ARGS, q.args.toTypedArray())
                putString(ContentResolver.QUERY_ARG_SQL_SORT_ORDER, q.sort)
                putInt(ContentResolver.QUERY_ARG_LIMIT, q.limit) // Android 11+; older ones read only q.limit rows below
            }
            val out = ArrayList<PhotoRow>()
            cr.query(MediaStore.Files.getContentUri("external"), proj, args, null)?.use { c ->
                while (out.size < q.limit && c.moveToNext()) {
                    fun long(i: Int) = if (c.isNull(i)) null else c.getLong(i)
                    out += PhotoRow(
                        id = c.getLong(0), video = c.getInt(1) == Photos.MEDIA_VIDEO, name = c.getString(2), mime = c.getString(3),
                        width = c.getInt(4), height = c.getInt(5), size = c.getLong(6), takenMs = long(7), addedSec = c.getLong(8),
                        durationMs = long(9), path = c.getString(10), orientation = c.getInt(11),
                    )
                }
            }
            return out
        }
    }
}
