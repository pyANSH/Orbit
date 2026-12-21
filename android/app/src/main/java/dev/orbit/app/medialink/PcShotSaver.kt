// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.medialink

import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.app.PendingIntent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.PersistableBundle
import android.provider.OpenableColumns
import android.provider.MediaStore
import androidx.core.app.NotificationCompat
import androidx.core.content.FileProvider
import dev.orbit.app.R
import dev.orbit.app.data.ActionOutcome
import dev.orbit.app.data.AgentEntry
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.msg.Inbox
import dev.orbit.app.msg.Messenger
import dev.orbit.app.notify.ActionReceiver
import dev.orbit.app.notify.Notifier
import dev.orbit.app.phonelink.PhoneConsent
import dev.orbit.app.phonelink.PhoneStore
import dev.orbit.app.share.ClipSync
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Decision
import dev.orbit.shared.PhonePerm
import dev.orbit.shared.PhoneTrust
import dev.orbit.shared.Format
import dev.orbit.shared.Msg
import dev.orbit.shared.Msgs
import dev.orbit.shared.PcShotBody
import dev.orbit.shared.PcShotReply
import dev.orbit.shared.PcShots
import dev.orbit.shared.ScreenShotRequest
import dev.orbit.shared.ShareBody
import dev.orbit.shared.Hashes
import dev.orbit.shared.bodyAs
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.security.MessageDigest
import java.time.LocalDateTime
import java.time.format.DateTimeFormatter
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch

/**
 * PC screenshots on the phone (PROTOCOL 31): a paired PC's `pc_shot` announces a screenshot whose bytes follow as a
 * `share` file — that file goes to this phone's clipboard only (never the gallery or Downloads), checked against the
 * announced SHA-256 and image signature; and grabs (`POST /api/screen/shot`) from a PC's card or the "Screenshot PC"
 * tile, which the user asked for: saved to Pictures/Orbit. Notifications never show the picture on the lock screen (private, redacted public version).
 */
object PcShotSaver {
    private const val CONNECT_TIMEOUT = 5000
    private const val GRAB_TIMEOUT = 8000
    private val pending = PcShots.Pending()
    private val stamp = DateTimeFormatter.ofPattern("yyyy-MM-dd HHmmss")

    /** Msg `pc_shot` from paired PC [pc]: remembered for its file; refused (409 back to the PC) when the setting is off. */
    suspend fun onAnnounce(ctx: Context, m: Msg, pc: AgentEntry) {
        val b = m.bodyAs<PcShotBody>()?.takeIf { PcShots.valid(it) } ?: return
        val s = OrbitRepository.get(ctx).settings.snapshot()
        val on = s.receivePcShots
        pending.add(pc.id, b, System.currentTimeMillis(), refused = !on)
        if (!on) runCatching {
            Messenger.sendViaPc(ctx, Messenger.create(ctx, Msgs.PC_SHOT, pc.id,
                PcShotReply(b.sha256, b.name.take(255), 409, PcShots.offText(s.phoneName))))
        }
    }

    /**
     * Msg `phone_shot` from linked phone [m].from (PROTOCOL 31.4): handled like a PC's `pc_shot`. [direct] = posted over
     * the phone link, where [dev.orbit.shared.PhoneApi] already applied this phone's trust for it (and asked, for "ask");
     * relayed by a PC → the trust is applied here (an "ask" phone gets the Allow / Deny prompt, which needs an unlock).
     * Refused ones (off, denied) are remembered so their file is dropped, never saved as a normal file. The prompt runs
     * in the background (the inbox loop never waits on it), one per phone at a time; its file waits for the answer.
     */
    suspend fun onPhoneAnnounce(ctx: Context, m: Msg, direct: Boolean) {
        val phone = PhoneStore.get(ctx).value.phone(m.from) ?: return
        val b = m.bodyAs<PcShotBody>()?.takeIf { PcShots.valid(it) } ?: return
        val key = PcShots.phoneKey(phone.id)
        val now = System.currentTimeMillis()
        val on = OrbitRepository.get(ctx).settings.snapshot().receivePcShots
        when (PcShots.phoneShotDecision(on, direct) { PhoneTrust.decide(phone.trust, PhonePerm.SHARE, true) }) {
            Decision.DENY -> pending.add(key, b, now, refused = true)
            Decision.ALLOW -> pending.add(key, b, now)
            Decision.ASK -> {
                val ask = Ask(b.sha256, CompletableDeferred())
                if (asks.putIfAbsent(key, ask) != null) { pending.add(key, b, now, refused = true); return } // one prompt at a time
                pending.add(key, b, now)
                val app = ctx.applicationContext
                scope.launch {
                    val ok = try { PhoneConsent.ask(app, phone.name, "send you a screenshot") } catch (e: Exception) { false }
                    if (!ok) pending.add(key, b, System.currentTimeMillis(), refused = true) // its file, if it comes later, is dropped
                    asks.remove(key, ask)
                    ask.answer.complete(ok)
                }
            }
        }
    }

    /** A relayed `phone_shot`'s "ask" prompt still showing (PROTOCOL 31.4), per phone key. */
    private class Ask(val sha256: String, val answer: CompletableDeferred<Boolean>)
    private val asks = java.util.concurrent.ConcurrentHashMap<String, Ask>()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    /**
     * True when `share` Msg [m] from linked phone [phoneId] is the file of a screenshot it announced (and was allowed):
     * the announcement is used up here and kept for [m] alone (one announcement = one file; a second matching file
     * gets the normal trust path).
     */
    fun expectsFromPhone(phoneId: String, m: Msg): Boolean {
        val b = m.bodyAs<ShareBody>()?.takeIf { it.kind == Msgs.SHARE_FILE } ?: return false
        val key = PcShots.phoneKey(phoneId)
        val shot = pending.takeExpected(key, b.name, b.size, System.currentTimeMillis()) ?: return false
        synchronized(approved) {
            approved[key + "\n" + m.id] = shot
            while (approved.size > 32) approved.remove(approved.keys.first())
        }
        return true
    }

    /** Announcements [expectsFromPhone] matched to one `share` Msg (phone key + Msg id), waiting for [claim]. */
    private val approved = LinkedHashMap<String, PcShots.Pending.Shot>()

    /**
     * A `share` file from [m]: true when it is an announced screenshot of paired PC [pc] or of a linked phone (put on
     * the clipboard here, or dropped because the user refused it); false → a normal file (FileSaver, the Download folder).
     */
    suspend fun claim(ctx: Context, m: Msg, b: ShareBody, pc: AgentEntry?): Boolean {
        if (pc != null && m.from != pc.id) return false
        val phone = if (pc == null) PhoneStore.get(ctx).value.phone(m.from) ?: return false else null
        val key = pc?.id ?: PcShots.phoneKey(phone!!.id)
        val fromId = pc?.id ?: phone!!.id
        val fromName = pc?.name ?: phone!!.name
        // Looked up before the take: a prompt that ends in between has already marked its announcement refused.
        val asking = if (phone != null) asks[key] else null
        val shot = (if (phone != null) synchronized(approved) { approved.remove(key + "\n" + m.id) } else null)
            ?: pending.take(key, b.name, b.size, System.currentTimeMillis()) ?: return false
        if (shot.refused) return true
        // Its "ask" prompt is still showing: fetched in the background once allowed (the inbox loop doesn't wait).
        val ask = asking?.takeIf { it.sha256.equals(shot.body.sha256, ignoreCase = true) }
        if (ask != null) {
            val app = ctx.applicationContext
            scope.launch { if (ask.answer.await()) runCatching { fetch(app, shot, b, fromName, fromId) } }
            return true
        }
        fetch(ctx, shot, b, fromName, fromId)
        return true
    }

    private suspend fun fetch(ctx: Context, shot: PcShots.Pending.Shot, b: ShareBody, fromName: String, fromId: String) {
        val via = b.via
        val fileId = b.fileId
        val tag = "pcshot:${shot.body.sha256.take(16)}"
        val s = OrbitRepository.get(ctx).settings.snapshot()
        if (via == null || fileId == null || fileId.length > 128 || !s.isPaired(via)) {
            failed(ctx, tag, "Screenshot from $fromName", "The file is missing"); return
        }
        val name = PcShots.fileName(shot.body.name, shot.body.mime) ?: return
        val r = OrbitRepository.get(ctx).callAgentById(via, CONNECT_TIMEOUT) {
            downloadFile(fileId) { input, meta ->
                if (meta.size != null && meta.size != shot.body.size) throw IOException("Not the expected screenshot")
                save(ctx, name, shot.body.mime, input, shot.body.size, shot.body.sha256, toClip = true)
            }
        }
        when (r) {
            is ApiResult.Ok -> if (setClip(ctx, r.value.uri, r.value.mime)) received(ctx, tag, r.value, fromName)
                else failed(ctx, tag, "Screenshot from $fromName", "Android didn't let Orbithread copy it")
            is ApiResult.Err -> failed(ctx, tag, "Screenshot from $fromName", r.message)
        }
    }

    /** `POST /api/screen/shot` on paired PC [pcId] (PROTOCOL 31.2): saved to Pictures/Orbit; outcome ready to toast. */
    suspend fun grab(ctx: Context, pcId: String): ActionOutcome {
        val repo = OrbitRepository.get(ctx)
        val pc = repo.settings.snapshot().agent(pcId) ?: return ActionOutcome(false, "Not paired with this phone")
        runCatching { repo.settings.setLastShotPc(pc.id) }
        // A screen capture is screen view: Tailscale or the home network only, never Bluetooth (the PC refuses it there).
        val r = repo.callAgentById(pc.id, GRAB_TIMEOUT, noBluetooth = true) {
            screenShot(ScreenShotRequest()) { input, type, length ->
                if (length != null && length > PcShots.MAX_GRAB) throw IOException("The screenshot is too large")
                val mime = PcShots.mime(type) ?: "image/png"
                val name = PcShots.grabName(pc.name, LocalDateTime.now().format(stamp), mime)
                save(ctx, name, mime, input, PcShots.MAX_GRAB, null)
            }
        }
        return when (r) {
            is ApiResult.Ok -> {
                done(ctx, "pcgrab:${r.value.uri}", r.value, pc.name, pc.id)
                ActionOutcome(true, "Screenshot of ${pc.name} saved")
            }
            is ApiResult.Err -> ActionOutcome(false, PcShots.grabError(r.code, pc.name, r.message))
        }
    }

    data class Saved(val uri: Uri, val name: String, val mime: String, val size: Long)

    /**
     * Streams at most [cap] bytes of an image to Pictures/Orbit. The type comes from the bytes' signature (the name's
     * extension is made to match it); [sha256] given → the content must hash to it, else the file is deleted. [toClip]:
     * to the clipboard's one file in this app's cache instead ([setClip] then puts it on the clipboard).
     */
    private fun save(
        ctx: Context, name: String, announcedMime: String, input: InputStream, cap: Long, sha256: String?, toClip: Boolean = false,
    ): Saved {
        val head = ByteArray(16)
        var n = 0
        while (n < head.size) { val k = input.read(head, n, head.size - n); if (k < 0) break; n += k }
        val mime = PcShots.sniff(head, n) ?: throw IOException("Not an image")
        val fileName = PcShots.fileName(name, mime) ?: throw IOException("Not an image")
        val digest = MessageDigest.getInstance("SHA-256")
        val resolver = ctx.contentResolver
        fun copy(out: java.io.OutputStream): Long {
            out.write(head, 0, n); digest.update(head, 0, n)
            var total = n.toLong()
            val buf = ByteArray(64 * 1024)
            while (true) {
                val k = input.read(buf)
                if (k < 0) break
                total += k
                if (total > cap) throw IOException("Larger than expected")
                out.write(buf, 0, k); digest.update(buf, 0, k)
            }
            if (sha256 != null && !Hashes.hex(digest.digest()).equals(sha256, ignoreCase = true)) throw IOException("The screenshot didn't arrive intact")
            return total
        }
        if (toClip) {
            val tmp = File.createTempFile("shot", ".tmp", ctx.cacheDir)
            try {
                val size = tmp.outputStream().use { copy(it) }
                return Saved(clipFile(ctx, tmp, fileName), fileName, mime, size)
            } finally {
                tmp.delete()
            }
        }
        if (Build.VERSION.SDK_INT >= 29) {
            val values = ContentValues().apply {
                put(MediaStore.Images.Media.DISPLAY_NAME, fileName)
                put(MediaStore.Images.Media.MIME_TYPE, mime)
                put(MediaStore.Images.Media.RELATIVE_PATH, Environment.DIRECTORY_PICTURES + "/" + PcShots.ALBUM)
                put(MediaStore.Images.Media.IS_PENDING, 1)
            }
            val uri = resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values) ?: throw IOException("Can't create the file")
            try {
                val size = resolver.openOutputStream(uri)?.use { copy(it) } ?: throw IOException("Can't write the file")
                resolver.update(uri, ContentValues().apply { put(MediaStore.Images.Media.IS_PENDING, 0) }, null, null)
                val shown = resolver.query(uri, arrayOf(MediaStore.Images.Media.DISPLAY_NAME), null, null, null)?.use { c ->
                    if (c.moveToFirst()) c.getString(0) else null
                } ?: fileName
                return Saved(uri, shown, mime, size)
            } catch (e: Exception) {
                runCatching { resolver.delete(uri, null, null) }
                throw e as? IOException ?: IOException(e.message ?: "Save failed")
            }
        }
        // Before Android 10: the app's own Pictures/Orbit folder, shared through the FileProvider.
        val dir = File(ctx.getExternalFilesDir(Environment.DIRECTORY_PICTURES) ?: ctx.filesDir, PcShots.ALBUM).apply { mkdirs() }
        var f = File(dir, fileName)
        val base = fileName.substringBeforeLast('.')
        val ext = fileName.substringAfterLast('.')
        var i = 1
        while (f.exists()) f = File(dir, "$base (${i++}).$ext")
        try {
            val size = f.outputStream().use { copy(it) }
            return Saved(FileProvider.getUriForFile(ctx, "${ctx.packageName}.files", f), f.name, mime, size)
        } catch (e: IOException) {
            f.delete()
            throw e
        }
    }

    /** "Screenshot from <device>" (PROTOCOL 31.4): it is on the clipboard. Silent, private on the lock screen. */
    private fun received(ctx: Context, tag: String, s: Saved, from: String) {
        val b = Notifier.builder(ctx, Notifier.CH_RECEIVED)
            .setContentTitle("Screenshot from $from")
            .setContentText("Copied · paste it anywhere")
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setPublicVersion(Notifier.builder(ctx, Notifier.CH_RECEIVED).setContentTitle("Screenshot copied").setContentText("Unlock to see it").build())
            .setAutoCancel(true)
            .setSilent(true)
            .setContentIntent(Notifier.view(ctx, s.uri, s.mime))
            .addAction(R.drawable.ic_send, "Share", share(ctx, s))
        preview(ctx, s.uri)?.let { bmp -> b.setLargeIcon(bmp).setStyle(NotificationCompat.BigPictureStyle().bigPicture(bmp).bigLargeIcon(null as Bitmap?)) }
        // One notification for the clipboard's one picture: the next screenshot takes its place.
        Notifier.post(ctx, CLIP_TAG, Notifier.ID_ITEM, b.build())
        if (tag != CLIP_TAG) Notifier.cancel(ctx, tag, Notifier.ID_ITEM)
    }

    /**
     * "Screenshot of <PC>" (a grab): **Copy** first, then Open, Share. Private on the lock screen (a redacted public
     * version, no picture).
     */
    private fun done(ctx: Context, tag: String, s: Saved, pcName: String, pcId: String) {
        val title = "Screenshot of $pcName"
        val public = Notifier.builder(ctx, Notifier.CH_RECEIVED).setContentTitle("Screenshot saved")
            .setContentText("Unlock to see it").build()
        val b = Notifier.builder(ctx, Notifier.CH_RECEIVED)
            .setContentTitle(title)
            .setContentText("${s.name} · ${Format.bytes(s.size)} · Pictures/Orbit")
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setPublicVersion(public)
            .setAutoCancel(true)
            .setContentIntent(Notifier.view(ctx, s.uri, s.mime))
            .addAction(R.drawable.ic_clipboard, "Copy", Notifier.broadcast(ctx, ActionReceiver.COPY_IMAGE, mapOf(
                ActionReceiver.EXTRA_ID to s.uri.toString(), ActionReceiver.EXTRA_TAG to tag)))
            .addAction(R.drawable.ic_file, "Open", Notifier.view(ctx, s.uri, s.mime))
            .addAction(R.drawable.ic_send, "Share", share(ctx, s))
        preview(ctx, s.uri)?.let { bmp -> b.setLargeIcon(bmp).setStyle(NotificationCompat.BigPictureStyle().bigPicture(bmp).bigLargeIcon(null as Bitmap?)) }
        Notifier.post(ctx, tag, Notifier.ID_ITEM, b.build())
        Inbox.add(ctx, Inbox.Item(tag, Inbox.FILE, pcName, s.name, Format.bytes(s.size), uri = s.uri.toString(), mime = s.mime, fromId = pcId))
    }

    private fun share(ctx: Context, s: Saved): PendingIntent {
        val send = Intent(Intent.ACTION_SEND).setType(s.mime).putExtra(Intent.EXTRA_STREAM, s.uri)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        send.clipData = ClipData.newRawUri(s.name, s.uri)
        val chooser = Intent.createChooser(send, "Share screenshot").addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
        return PendingIntent.getActivity(ctx, "share|${s.uri}".hashCode(), chooser, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    /** A small (≤ ~1024 px) preview for the notification; null when it can't be read. */
    private fun preview(ctx: Context, uri: Uri): Bitmap? = runCatching {
        val r = ctx.contentResolver
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        r.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return@runCatching null
        var sample = 1
        while (maxOf(bounds.outWidth, bounds.outHeight) / (sample * 2) >= 1024) sample *= 2
        r.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, BitmapFactory.Options().apply { inSampleSize = sample }) }
    }.getOrNull()

    /**
     * Notification "Copy" (PROTOCOL 31.4): the saved image on the clipboard as a content URI of our own FileProvider
     * (a copy in cache/clip, only the latest kept; whoever pastes it gets read access through the clipboard), with
     * the image's type (image/png, image/jpeg, image/webp) and marked sensitive (13+: no clipboard preview).
     * Blocking (file copy): call off the main thread.
     */
    fun copy(ctx: Context, uri: Uri, tag: String?): Boolean {
        val r = ctx.contentResolver
        val (shared, type) = runCatching {
            val name0 = r.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c -> if (c.moveToFirst()) c.getString(0) else null }
            val tmp = File.createTempFile("copy", ".tmp", ctx.cacheDir)
            try {
            val head = ByteArray(16)
            var n = 0
            r.openInputStream(uri)?.use { input ->
                tmp.outputStream().use { out ->
                    var total = 0L
                    val buf = ByteArray(64 * 1024)
                    while (true) {
                        val k = input.read(buf)
                        if (k < 0) break
                        if (n < head.size) { val c = minOf(k, head.size - n); System.arraycopy(buf, 0, head, n, c); n += c }
                        total += k
                        if (total > PcShots.MAX_GRAB) throw IOException("Too large")
                        out.write(buf, 0, k)
                    }
                }
            } ?: throw IOException("Can't read the screenshot")
            val mime = PcShots.sniff(head, n) ?: throw IOException("Not an image")
            clipFile(ctx, tmp, PcShots.fileName(name0, mime) ?: "Screenshot.${PcShots.extension(mime)}") to mime
            } finally {
                tmp.delete()
            }
        }.getOrNull() ?: return false
        val ok = setClip(ctx, shared, type)
        if (ok && tag != null) Notifier.cancel(ctx, tag, Notifier.ID_ITEM)
        return ok
    }

    /** [tmp] becomes the clipboard's one file (cache/clip, the one before it goes), as a content URI of our FileProvider. */
    @Synchronized private fun clipFile(ctx: Context, tmp: File, name: String): Uri {
        val dir = File(ctx.cacheDir, CLIP_DIR).apply { mkdirs() }
        dir.listFiles()?.forEach { it.delete() }
        val f = File(dir, name)
        if (!tmp.renameTo(f)) throw IOException("Can't copy the screenshot")
        return FileProvider.getUriForFile(ctx, "${ctx.packageName}.files", f)
    }

    /** Image [uri] of our FileProvider on the clipboard, marked sensitive and as Orbit's own write (never sent back). */
    private fun setClip(ctx: Context, uri: Uri, mime: String): Boolean {
        val cm = ctx.getSystemService(ClipboardManager::class.java) ?: return false
        val clip = ClipData(ClipDescription("Screenshot", arrayOf(mime)), ClipData.Item(uri)).apply {
            if (Build.VERSION.SDK_INT >= 33) description.extras = PersistableBundle().apply { putBoolean(ClipDescription.EXTRA_IS_SENSITIVE, true) }
        }
        ClipSync.markOwnWrite()
        return runCatching { cm.setPrimaryClip(clip) }.isSuccess
    }

    private const val CLIP_DIR = "clip"
    private const val CLIP_TAG = "pcshot:clip"

    private fun failed(ctx: Context, tag: String, title: String, why: String) {
        val n = Notifier.builder(ctx, Notifier.CH_RECEIVED)
            .setContentTitle("Couldn't receive the ${title.replaceFirstChar { it.lowercase() }}")
            .setContentText(why)
            .setSmallIcon(R.drawable.ic_file)
            .setAutoCancel(true)
            .build()
        Notifier.post(ctx, tag, Notifier.ID_ITEM, n)
    }
}
