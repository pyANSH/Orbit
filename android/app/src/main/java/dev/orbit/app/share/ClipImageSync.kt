// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.share

import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.ConnectivityManager
import android.net.Uri
import android.os.Build
import android.os.PersistableBundle
import androidx.core.app.NotificationCompat
import androidx.core.content.FileProvider
import dev.orbit.app.data.ActionOutcome
import dev.orbit.app.data.AgentEntry
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.msg.Inbox
import dev.orbit.app.msg.Messenger
import dev.orbit.app.notify.Notifier
import dev.orbit.shared.ApiResult
import dev.orbit.shared.ClipImageRef
import dev.orbit.shared.ClipImages
import dev.orbit.shared.ClipboardBody
import dev.orbit.shared.FileUpload
import dev.orbit.shared.Hashes
import dev.orbit.shared.Msg
import dev.orbit.shared.Msgs
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.security.MessageDigest
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * Images in clipboard sync, phone side (PROTOCOL 41). Receiving: a `clipboard` Msg with an `image` reference is
 * fetched from its PC (`GET /api/files/{fileId}` on `via`, a paired PC), checked (size, SHA-256, PNG), kept as the
 * only file in cache/clipimg and put on the clipboard as a content URI of Orbit's FileProvider (whoever pastes it
 * gets read access through the clipboard). Automatic ones only from paired PCs, with "Clipboard sync" on and not on
 * a metered network; sent on purpose → a quiet notification. Sending (Quick Settings tile, the Messages tab's
 * Clipboard button, the share sheet's "Copy to clipboards"): the image is made a PNG ≤ 8 MB (halved as needed),
 * uploaded to one PC and announced there.
 */
object ClipImageSync {
    private const val CONNECT_TIMEOUT = 5000
    private const val DIR = "clipimg"
    /** A received image stays this long in the cache (and on the clipboard): like the PCs' staged copy. */
    private const val KEEP_MS = 15 * 60_000L
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    /** App start: a received image left from before (the process ended within [KEEP_MS]) goes. */
    fun clearCache(ctx: Context) {
        val app = ctx.applicationContext
        scope.launch { File(app.cacheDir, DIR).listFiles()?.forEach { it.delete() } }
    }

    /** The clip holds an image and no text: what [send] takes. */
    fun imageUri(clip: ClipData?): Uri? {
        if (clip == null || clip.itemCount == 0) return null
        val item = clip.getItemAt(0)
        if (!item.text.isNullOrBlank()) return null // text wins, as on the PCs
        val uri = item.uri ?: return null
        val d = clip.description
        val image = (0 until (d?.mimeTypeCount ?: 0)).any { d!!.getMimeType(it).startsWith("image/") }
        return uri.takeIf { image && it.scheme == "content" }
    }

    /** A received image clip ([paired]: the paired PC that sent it, null when relayed / from a phone). */
    fun receive(ctx: Context, m: Msg, b: ClipboardBody, from: String, paired: AgentEntry?) {
        val ref = b.image ?: return
        if (!ClipImages.valid(ref)) return
        val app = ctx.applicationContext
        scope.launch {
            val s = OrbitRepository.get(app).settings.snapshot()
            val auto = b.auto == true
            if (auto && (!s.clipboardSync || paired == null || metered(app))) return@launch
            if (!s.isPaired(ref.via)) return@launch // only a paired PC holds what this phone may fetch
            val hash = b.hash
            if (hash != null && ClipSync.isLast(hash)) return@launch
            val r = OrbitRepository.get(app).callAgentById(ref.via, CONNECT_TIMEOUT) {
                downloadFile(ref.fileId) { input, meta ->
                    if (meta.size != null && meta.size != ref.size) throw IOException("Not the expected image")
                    readChecked(input, ref)
                }
            }
            when (r) {
                is ApiResult.Ok -> {
                    val clip = clipOf(app, r.value)
                    val ok = clip != null && withContext(Dispatchers.Main) { apply(app, clip, hash) }
                    if (ok && !auto) {
                        notifyReceived(app, m, from, r.value, ref)
                        Inbox.add(app, Inbox.Item(m.id, Inbox.CLIP, from, "Image", ClipImages.label(ref.width, ref.height), fromId = m.from))
                    }
                }
                is ApiResult.Err -> if (!auto) failed(app, m, from, r.message)
            }
        }
    }

    /** At most [ClipImageRef.size] bytes, which must hash to its SHA-256 and be a PNG. */
    private fun readChecked(input: InputStream, ref: ClipImageRef): ByteArray {
        val out = ByteArrayOutputStream(ref.size.toInt())
        val buf = ByteArray(64 * 1024)
        while (true) {
            val n = input.read(buf)
            if (n < 0) break
            if (out.size() + n > ref.size) throw IOException("Not the expected image")
            out.write(buf, 0, n)
        }
        val data = out.toByteArray()
        if (data.size.toLong() != ref.size || !ClipImages.isPng(data)) throw IOException("Not the expected image")
        if (ref.sha256.isNotEmpty() && !Hashes.hex(MessageDigest.getInstance("SHA-256").digest(data)).equals(ref.sha256, ignoreCase = true)) {
            throw IOException("Not the expected image")
        }
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(data, 0, data.size, bounds)
        if (!ClipImages.pixelsOk(bounds.outWidth, bounds.outHeight)) throw IOException("The image is too large")
        return data
    }

    /** Keeps [png] as the one file in cache/clipimg: a clip of its content URI. Blocking. */
    private fun clipOf(ctx: Context, png: ByteArray): ClipData? = runCatching {
        val dir = File(ctx.cacheDir, DIR).apply { mkdirs() }
        dir.listFiles()?.forEach { it.delete() }
        // A new name each time: an app holding the previous URI never gets the next image under it.
        val f = File(dir, "Clipboard-${System.currentTimeMillis()}.png")
        f.writeBytes(png)
        scope.launch { delay(KEEP_MS); f.delete() } // replaced sooner by the next one
        val uri = FileProvider.getUriForFile(ctx, "${ctx.packageName}.files", f)
        ClipData(ClipDescription("Orbithread", arrayOf(ClipImages.MIME)), ClipData.Item(uri)).apply {
            if (Build.VERSION.SDK_INT >= 34) description.extras = PersistableBundle().apply { putBoolean(ClipDescription.EXTRA_IS_REMOTE_DEVICE, true) }
        }
    }.getOrNull()

    /** Puts [clip] on the clipboard (main thread), remembering [hash] so it isn't fetched again. */
    private fun apply(ctx: Context, clip: ClipData, hash: String?): Boolean {
        val cm = ctx.getSystemService(ClipboardManager::class.java) ?: return false
        hash?.let { ClipSync.rememberHash(it) }
        ClipSync.markOwnWrite()
        return runCatching { cm.setPrimaryClip(clip) }.isSuccess
    }

    private fun metered(ctx: Context): Boolean =
        ctx.getSystemService(ConnectivityManager::class.java)?.isActiveNetworkMetered ?: true

    /** "Image from <device>": quiet, private on the lock screen (no picture there), gone after a minute. */
    private fun notifyReceived(ctx: Context, m: Msg, from: String, png: ByteArray, ref: ClipImageRef) {
        val text = "Copied to the clipboard · ${ClipImages.label(ref.width, ref.height).removePrefix("Image · ")}"
        val public = Notifier.builder(ctx, Notifier.CH_CLIPBOARD).setContentTitle("Image from $from").setContentText("Copied to the clipboard").build()
        val n = Notifier.builder(ctx, Notifier.CH_CLIPBOARD)
            .setContentTitle("Image from $from")
            .setContentText(text)
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setPublicVersion(public)
            .setAutoCancel(true)
            .setTimeoutAfter(60_000)
        preview(png)?.let { bmp -> n.setLargeIcon(bmp).setStyle(NotificationCompat.BigPictureStyle().bigPicture(bmp).bigLargeIcon(null as Bitmap?)) }
        Notifier.post(ctx, "clip", Notifier.ID_ITEM, n.build())
    }

    private fun failed(ctx: Context, m: Msg, from: String, why: String) {
        val n = Notifier.builder(ctx, Notifier.CH_CLIPBOARD)
            .setContentTitle("Couldn't copy the image from $from")
            .setContentText(why)
            .setAutoCancel(true)
            .build()
        Notifier.post(ctx, "clip:${m.id}", Notifier.ID_ITEM, n)
    }

    private fun preview(png: ByteArray): Bitmap? = runCatching {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(png, 0, png.size, bounds)
        var sample = 1
        while (maxOf(bounds.outWidth, bounds.outHeight) / (sample * 2) >= 512) sample *= 2
        BitmapFactory.decodeByteArray(png, 0, png.size, BitmapFactory.Options().apply { inSampleSize = sample })
    }.getOrNull()

    /** A PNG ready to send, its size and pixel key. */
    class Out(val png: ByteArray, val width: Int, val height: Int, val key: String)

    /**
     * Reads the image at [uri] (≤ [ClipImages.MAX_SOURCE] bytes) and makes it a PNG ≤ [ClipImages.MAX_BYTES]: a PNG
     * that fits goes as it is, anything else is decoded (sampled down to [ClipImages.MAX_PIXELS]) and re-encoded,
     * halved up to [ClipImages.HALVES] times. Blocking.
     */
    fun prepare(ctx: Context, uri: Uri): Out? = runCatching {
        val raw = ctx.contentResolver.openInputStream(uri)?.use { input ->
            val out = ByteArrayOutputStream()
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(buf)
                if (n < 0) break
                if (out.size() + n > ClipImages.MAX_SOURCE) throw IOException("The image is too large")
                out.write(buf, 0, n)
            }
            out.toByteArray()
        } ?: return@runCatching null
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(raw, 0, raw.size, bounds)
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return@runCatching null
        val sample = ClipImages.sampleFor(bounds.outWidth, bounds.outHeight)
        var bmp = BitmapFactory.decodeByteArray(raw, 0, raw.size, BitmapFactory.Options().apply {
            inSampleSize = sample
            inPreferredConfig = Bitmap.Config.ARGB_8888 // 8 bits a channel, even from a 16-bit PNG
        }) ?: return@runCatching null
        val asIs = sample == 1 && ClipImages.isPng(raw) && !ClipImages.png16(raw) && raw.size <= ClipImages.MAX_BYTES
        var png = if (asIs) raw else encode(bmp)
        var halves = 0
        while (png.size > ClipImages.MAX_BYTES && halves < ClipImages.HALVES && bmp.width >= 2 && bmp.height >= 2) {
            bmp = Bitmap.createScaledBitmap(bmp, bmp.width / 2, bmp.height / 2, true)
            png = encode(bmp)
            halves++
        }
        if (png.size > ClipImages.MAX_BYTES) return@runCatching null
        val b = bmp
        Out(png, b.width, b.height, ClipImages.pixelKey(b.width, b.height) { y, row -> b.getPixels(row, 0, b.width, 0, y, b.width, 1) })
    }.getOrNull()

    private fun encode(b: Bitmap): ByteArray = ByteArrayOutputStream().also { b.compress(Bitmap.CompressFormat.PNG, 100, it) }.toByteArray()

    /**
     * Sends the image at [uri] as a clipboard image to [to] (default every device): uploaded to one PC, then the Msg
     * posted to that same PC (it holds the file: `via`). Outcome text ready to toast.
     */
    suspend fun send(ctx: Context, uri: Uri, to: String = Msgs.ALL, okText: String = "Image sent"): ActionOutcome {
        val out = withContext(Dispatchers.IO) { prepare(ctx, uri) } ?: return ActionOutcome(false, "Can't read the image (or it is too large)")
        val (agent, r) = Messenger.viaHome(ctx, CONNECT_TIMEOUT * 2, prefer = to.takeIf { it != Msgs.ALL }) {
            uploadFile(ClipImages.NAME, out.png.size.toLong(), ByteArrayInputStream(out.png))
        }
        val up: FileUpload = when (r) {
            is ApiResult.Ok -> r.value
            is ApiResult.Err -> return ActionOutcome(false, r.message)
        }
        val sha = Hashes.hex(MessageDigest.getInstance("SHA-256").digest(out.png))
        val ref = ClipImageRef(up.fileId, agent!!.id, up.size, sha, out.width, out.height)
        val m = Messenger.create(ctx, Msgs.CLIPBOARD, to, ClipboardBody("", hash = out.key, image = ref))
        ClipSync.rememberHash(out.key)
        return when (val sent = OrbitRepository.get(ctx).callAgentById(agent.id, CONNECT_TIMEOUT) { msg(m) }) {
            is ApiResult.Ok -> ActionOutcome(true, okText)
            is ApiResult.Err -> ActionOutcome(false, sent.message)
        }
    }
}
