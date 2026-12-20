// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.msg

import android.content.ContentValues
import android.content.Context
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import android.webkit.MimeTypeMap
import androidx.core.content.FileProvider
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.notify.ActionReceiver
import dev.orbit.app.notify.Notifier
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Format
import dev.orbit.shared.Msg
import dev.orbit.shared.Msgs
import dev.orbit.shared.FolderGate
import dev.orbit.shared.OrbitJson
import dev.orbit.shared.PendingFile
import dev.orbit.shared.ShareBody
import dev.orbit.shared.Transfers
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import java.io.FileOutputStream
import java.util.concurrent.ConcurrentHashMap
import kotlin.coroutines.coroutineContext
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream

/**
 * Received `share` files (PROTOCOL 10, 43): `GET /api/files/{fileId}` from agent `via` (resumed with Range after a
 * drop), saved to the Download folder (MediaStore on Android 10+, the app's own Download/Orbit folder + FileProvider
 * before), a folder send's files into their folder there, then a notification that opens it.
 */
object FileSaver {
    private const val CONNECT_TIMEOUT = 5000
    /** Never opened directly from the notification (shown as an attachment in Downloads instead). */
    private val NO_OPEN = setOf("html", "htm", "xhtml", "shtml", "svg", "xml", "apk", "apks", "xapk", "aab", "apkm", "js", "mht", "mhtml")

    /** A `share` file: saved at once up to [Msgs.ASK_FILE]; bigger ones wait for "Save" on a notification. */
    suspend fun receive(context: Context, m: Msg, b: ShareBody, from: String) {
        val via = b.via
        val fileId = b.fileId
        val label = Msgs.safeFileName(b.name) ?: "file"
        val tag = "file:${fileId ?: m.id}"
        if (via == null || fileId == null || fileId.length > 128) return failed(context, tag, label, from, "The file is missing")
        val size = b.size
        if (size == null || size < 0) return failed(context, tag, label, from, "Unknown size")
        if (size > Msgs.MAX_FILE) return failed(context, tag, label, from, "Larger than ${Format.bytes(Msgs.MAX_FILE)}")
        if (!OrbitRepository.get(context).settings.snapshot().isPaired(via)) return failed(context, tag, label, from, "Sent through a PC that isn't paired")
        // PROTOCOL 43.3: a big folder send waits for one Save for the whole folder; it must fit as a whole.
        var approved = false
        if (!b.folder.isNullOrEmpty() && b.batch != null && Transfers.folderParts(b.folder, b.rel) == null) {
            return failed(context, tag, label, from, "Its path in the folder isn't allowed") // as the PC: refused, not saved elsewhere
        }
        val batch = b.batch?.takeIf { Transfers.folderParts(b.folder, b.rel) != null }
        if (batch != null) {
            when (val step = FolderConsent.offer(context, PendingFile(b, from))) {
                is FolderGate.Step.Ask -> { if (step.first) askFolder(context, b, batch, from); return }
                is FolderGate.Step.Go -> approved = step.approved
            }
            if (!approved && !Transfers.fits(b.total ?: size, freeBytes(context))) {
                return failed(context, "folder:$batch", Transfers.safeDir(b.folder.orEmpty()) ?: "folder", from, "Not enough free space for the folder")
            }
        }
        if (size > Msgs.ASK_FILE && !approved) {
            val n = Notifier.builder(context, Notifier.CH_RECEIVED)
                .setContentTitle("$from wants to send $label")
                .setContentText("${Format.bytes(size)} · tap Save to download")
                .setAutoCancel(true)
                .addAction(R.drawable.ic_file, "Save", saveIntent(context, b, fileId, via, label, size, from, tag))
                .build()
            Notifier.post(context, tag, Notifier.ID_ITEM, n)
            return
        }
        download(context, via, fileId, label, size, from, tag, b)
    }

    private fun freeBytes(context: Context): Long = File(context.filesDir, "incoming").apply { mkdirs() }.usableSpace

    /** One question for a big folder send: "<from> wants to send the folder Photos · 120 files · 1.2 GB" with Save. */
    private fun askFolder(context: Context, b: ShareBody, batch: String, from: String) {
        val name = Transfers.safeDir(b.folder.orEmpty()) ?: "folder"
        val text = listOfNotNull(b.count?.let { "$it files" }, b.total?.let { Format.bytes(it) }, "tap Save to download").joinToString(" · ")
        val n = Notifier.builder(context, Notifier.CH_RECEIVED)
            .setContentTitle("$from wants to send the folder $name")
            .setContentText(text)
            .setAutoCancel(true)
            .addAction(R.drawable.ic_file, "Save", Notifier.broadcast(context, ActionReceiver.SAVE_FOLDER, mapOf(
                ActionReceiver.EXTRA_ID to batch, ActionReceiver.EXTRA_FROM to from, ActionReceiver.EXTRA_NAME to name)))
            .build()
        Notifier.post(context, "folder:$batch", Notifier.ID_ITEM, n)
    }

    /** Save on a folder's question: everything that waited downloads now (one at a time), if the folder fits. */
    suspend fun saveFolder(context: Context, batch: String, from: String, name: String) {
        val pending = FolderConsent.approve(context, batch)
        val total = pending.firstOrNull()?.share?.total ?: pending.sumOf { it.share.size ?: 0L }
        if (!Transfers.fits(total, freeBytes(context))) return failed(context, "folder:$batch", name, from, "Not enough free space for the folder")
        Notifier.cancel(context, "folder:$batch", Notifier.ID_ITEM)
        for (p in pending) {
            val b = p.share
            val via = b.via ?: continue
            val fileId = b.fileId ?: continue
            val size = b.size?.takeIf { it in 0..Msgs.MAX_FILE } ?: continue
            download(context, via, fileId, Msgs.safeFileName(b.name) ?: "file", size, p.from, "file:$fileId", b)
        }
    }

    /** The "Save" (and "Retry") button: downloads the share, going on from what arrived before. */
    private fun saveIntent(context: Context, b: ShareBody?, fileId: String, via: String, label: String, size: Long, from: String, tag: String) =
        Notifier.broadcast(context, ActionReceiver.SAVE_FILE, buildMap {
            put(ActionReceiver.EXTRA_ID, fileId); put(ActionReceiver.EXTRA_TO, via); put(ActionReceiver.EXTRA_NAME, label)
            put(ActionReceiver.EXTRA_SIZE, size.toString()); put(ActionReceiver.EXTRA_FROM, from); put(ActionReceiver.EXTRA_TAG, tag)
            b?.let { put(ActionReceiver.EXTRA_SHARE, OrbitJson.encodeToString(ShareBody.serializer(), it)) }
        })

    /** Downloads running now, by tag: the progress notification's Cancel stops them. */
    private val running = ConcurrentHashMap<String, Job>()

    /** Cancel on the progress notification: stops the download and throws away what arrived. */
    fun cancel(tag: String) { running[tag]?.cancel() }

    /** Files saved per folder send (one notification for the folder, counting up). */
    private val folderCounts = ConcurrentHashMap<String, Int>()

    /**
     * Downloads at most [size] bytes (the announced size, ≤ [Msgs.MAX_FILE]) of [fileId] from paired agent [via]
     * (PROTOCOL 43.2): into a private partial file first, resumed with a Range request after a drop (and by Save /
     * Retry later, for 24 h), checked against its SHA-256 when the sender knows it, then saved to the Download folder —
     * into its folder there for a folder send.
     */
    suspend fun download(context: Context, via: String, fileId: String, label: String, size: Long, from: String, tag: String, share: ShareBody? = null) {
        Notifier.cancel(context, tag, Notifier.ID_ITEM)
        val cap = size.coerceIn(0, Msgs.MAX_FILE)
        val dir = File(context.filesDir, "incoming").apply { mkdirs() }
        pruneParts(dir)
        val part = File(dir, Transfers.partName(via, fileId))
        if (part.length() > cap) part.delete()
        val sub = Transfers.folderParts(share?.folder, share?.rel)
        val name = sanitizedName(if (sub != null) share?.rel?.substringAfterLast('/') ?: label else label)
        if (dir.usableSpace < (cap - part.length()) + cap + (256L shl 20)) return failed(context, tag, label, from, "Not enough free space on this phone")
        val repo = OrbitRepository.get(context)
        var sha = share?.sha256?.lowercase()?.takeIf { Transfers.validSha(it) }
        var tries = 0
        var damaged = 0
        coroutineContext[Job]?.let { running[tag] = it }
        try {
            while (true) {
                val have = part.length()
                progress(context, name, from, have, cap, tag)
                if (!part.exists() || have < cap) {
                    val r = repo.callAgentById(via, CONNECT_TIMEOUT) {
                        downloadFileFrom(fileId, have) { input, meta ->
                            if (meta.start != have && meta.start != 0L) throw IOException("Unexpected range")
                            if (sha == null) sha = meta.sha256
                            FileOutputStream(part, meta.start > 0).use { out ->
                                copy(CappedInput(input, cap - meta.start), out) { n -> progress(context, name, from, meta.start + n, cap, tag) }
                            }
                        }
                    }
                    if (r is ApiResult.Err) {
                        when {
                            r.code in setOf(401, 403, 404, 410) -> { part.delete(); return failed(context, tag, label, from, r.message) }
                            ++tries >= Transfers.MAX_TRIES -> return failed(context, tag, label, from, r.message, saveIntent(context, share, fileId, via, label, size, from, tag))
                        }
                        delay(Transfers.backoffMs(tries))
                        continue
                    }
                    if (part.length() < cap) {
                        if (++tries >= Transfers.MAX_TRIES) return failed(context, tag, label, from, "The connection dropped", saveIntent(context, share, fileId, via, label, size, from, tag))
                        delay(Transfers.backoffMs(tries))
                        continue
                    }
                }
                val want = sha ?: (repo.callAgentById(via, CONNECT_TIMEOUT) { fileSha(fileId) } as? ApiResult.Ok)?.value
                if (want != null && withContext(Dispatchers.IO) { Transfers.sha256Of(part.inputStream()) } != want) {
                    part.delete()
                    if (++damaged >= 2) return failed(context, tag, label, from, "It arrived damaged twice")
                    continue
                }
                val mime = mimeOf(name) // from our own sanitized extension, never the sender's Content-Type
                val saved = withContext(Dispatchers.IO) { part.inputStream().use { save(context, name, mime, it, sub.orEmpty()) { } } }
                part.delete()
                Notifier.cancel(context, null, Notifier.ID_TRANSFER)
                if (sub != null && share?.batch != null) folderDone(context, share, sub.first(), from) else done(context, tag, saved, mime, from)
                return
            }
        } catch (e: CancellationException) {
            part.delete()
            throw e
        } catch (e: IOException) {
            failed(context, tag, label, from, e.message ?: "Save failed")
        } finally {
            running.remove(tag)
            Notifier.cancel(context, null, Notifier.ID_TRANSFER)
        }
    }

    /** Throws away partial downloads nobody resumed for 24 h. */
    private fun pruneParts(dir: File) {
        val cutoff = System.currentTimeMillis() - Transfers.KEEP_PART_MS
        dir.listFiles()?.forEach { if (it.name.endsWith(".part") && it.lastModified() < cutoff) it.delete() }
    }

    /** One notification per folder send: "Photos · 12 of 40 files", opening Downloads. */
    private fun folderDone(context: Context, b: ShareBody, folder: String, from: String) {
        val key = "folder:${b.batch}"
        val n = folderCounts.merge(key, 1, Int::plus) ?: 1
        val of = b.count?.takeIf { it > 0 }
        val text = listOfNotNull(from.takeIf { it.isNotBlank() }?.let { "From $it" }, if (of != null) "$n of $of files" else "$n files", "Download/$folder")
            .joinToString(" · ")
        val notif = Notifier.builder(context, Notifier.CH_RECEIVED)
            .setContentTitle(folder)
            .setContentText(text)
            .setOnlyAlertOnce(true)
            .setAutoCancel(true)
            .setContentIntent(Notifier.openDownloads(context))
            .build()
        Notifier.post(context, key, Notifier.ID_ITEM, notif)
        Inbox.add(context, Inbox.Item(key, Inbox.FILE, from, folder, text))
    }

    /**
     * Orbit Notes (docs/NOTES.md): saves vault file [path] of paired PC [via] to the Download folder, with the usual
     * "received" notification (it opens the file). Returns null when it worked, else why not.
     */
    suspend fun downloadVault(
        context: Context, via: String, pcName: String, path: String, onSaved: ((uri: Uri, mime: String, canOpen: Boolean) -> Unit)? = null,
    ): String? {
        val label = path.substringAfterLast('/')
        val tag = "vault:$via:$path"
        Notifier.cancel(context, tag, Notifier.ID_ITEM)
        progress(context, label, pcName, 0, null)
        val r = OrbitRepository.get(context).callAgentById(via, CONNECT_TIMEOUT) {
            vaultFile(path) { input, size ->
                val name = sanitizedName(label)
                val mime = mimeOf(name)
                save(context, name, mime, CappedInput(input, VAULT_MAX)) { n -> progress(context, name, pcName, n, size) } to mime
            }
        }
        Notifier.cancel(context, null, Notifier.ID_TRANSFER)
        return when (r) {
            is ApiResult.Ok -> {
                done(context, tag, r.value.first, r.value.second, pcName)
                // The user's own vault (their PCs): an app package opens in the system installer, which asks first.
                val saved = r.value.first
                val apk = dev.orbit.shared.Vault.isApk(saved.name)
                onSaved?.invoke(saved.uri, if (apk) dev.orbit.shared.Vault.APK_MIME else r.value.second, apk || canOpen(saved.name, r.value.second))
                null
            }
            is ApiResult.Err -> dev.orbit.shared.Vault.errorText(r.code, r.message, pcName)
        }
    }

    /** The vault's own limit for one file (vault.MaxFile). */
    private const val VAULT_MAX = 512L shl 20

    /** Safe name with a plain lowercase extension (letters/digits only); no extension → none. */
    internal fun sanitizedName(name: String): String {
        val n = Msgs.safeFileName(name)?.filterNot { Character.getType(it) == Character.FORMAT.toInt() } ?: "file"
        val base = n.substringBeforeLast('.', n).ifBlank { "file" }
        val ext = n.substringAfterLast('.', "").lowercase().filter { it in 'a'..'z' || it in '0'..'9' }.take(10)
        return if (ext.isEmpty()) base else "$base.$ext"
    }

    /** Fails the read past [max] bytes so a sender can't fill the disk beyond what it announced. */
    private class CappedInput(private val input: InputStream, private val max: Long) : InputStream() {
        private var count = 0L
        override fun read(): Int = input.read().also { if (it >= 0 && ++count > max) throw IOException("Larger than expected") }
        override fun read(b: ByteArray, off: Int, len: Int): Int {
            val n = input.read(b, off, len)
            if (n > 0) { count += n; if (count > max) throw IOException("Larger than expected") }
            return n
        }
        override fun close() = input.close()
    }

    data class Saved(val uri: Uri, val name: String, val size: Long)

    private fun save(context: Context, name: String, mime: String, input: InputStream, sub: List<String> = emptyList(), onProgress: (Long) -> Unit): Saved {
        val resolver = context.contentResolver
        if (Build.VERSION.SDK_INT >= 29) {
            val values = ContentValues().apply {
                put(MediaStore.Downloads.DISPLAY_NAME, name)
                put(MediaStore.Downloads.MIME_TYPE, mime)
                put(MediaStore.Downloads.RELATIVE_PATH, (listOf(Environment.DIRECTORY_DOWNLOADS) + sub).joinToString("/"))
                put(MediaStore.Downloads.IS_PENDING, 1)
            }
            val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: throw IOException("Can't create the file")
            try {
                val n = resolver.openOutputStream(uri)?.use { copy(input, it, onProgress) } ?: throw IOException("Can't write the file")
                resolver.update(uri, ContentValues().apply { put(MediaStore.Downloads.IS_PENDING, 0) }, null, null)
                return Saved(uri, name, n)
            } catch (e: Exception) {
                runCatching { resolver.delete(uri, null, null) }
                throw e as? IOException ?: IOException(e.message ?: "Save failed")
            }
        }
        val dir = sub.fold(File(context.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: context.filesDir, "Orbit")) { d, p -> File(d, p) }.apply { mkdirs() }
        val file = unique(dir, name)
        try {
            val n = file.outputStream().use { copy(input, it, onProgress) }
            return Saved(FileProvider.getUriForFile(context, "${context.packageName}.files", file), file.name, n)
        } catch (e: IOException) {
            file.delete()
            throw e
        }
    }

    private fun unique(dir: File, name: String): File {
        var f = File(dir, name)
        val base = name.substringBeforeLast('.')
        val ext = name.substringAfterLast('.', "").let { if (it.isEmpty()) "" else ".$it" }
        var i = 1
        while (f.exists()) f = File(dir, "$base (${i++})$ext")
        return f
    }

    private fun copy(input: InputStream, out: OutputStream, onProgress: (Long) -> Unit): Long {
        val buf = ByteArray(64 * 1024)
        var total = 0L
        var last = 0L
        while (true) {
            val n = input.read(buf)
            if (n < 0) break
            out.write(buf, 0, n)
            total += n
            val now = System.currentTimeMillis()
            if (now - last > 1000) { last = now; onProgress(total) }
        }
        return total
    }

    fun mimeOf(name: String): String =
        MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substringAfterLast('.', "").lowercase()) ?: "application/octet-stream"

    private fun progress(context: Context, name: String, from: String, done: Long, size: Long?, tag: String? = null) {
        val b = Notifier.builder(context, Notifier.CH_TRANSFER)
            .setContentTitle("Receiving $name")
            .setContentText(listOfNotNull(from.takeIf { it.isNotBlank() }, Format.bytes(done) + (size?.let { " of ${Format.bytes(it)}" } ?: ""))
                .joinToString(" · "))
            .setOngoing(true)
            .setOnlyAlertOnce(true)
        if (tag != null) b.addAction(R.drawable.ic_file, "Cancel", Notifier.broadcast(context, ActionReceiver.CANCEL_TRANSFER, mapOf(ActionReceiver.EXTRA_TAG to tag)))
        if (size != null && size > 0) b.setProgress(1000, (done * 1000 / size).toInt().coerceIn(0, 1000), false) else b.setProgress(0, 0, true)
        Notifier.post(context, null, Notifier.ID_TRANSFER, b.build())
    }

    /** Web pages and app packages are never opened from Orbit's notifications or inbox (vault APKs: [downloadVault]). */
    internal fun canOpen(name: String, mime: String): Boolean =
        name.substringAfterLast('.', "").lowercase() !in NO_OPEN && mime != "application/vnd.android.package-archive" && !mime.contains("html")

    private fun done(context: Context, tag: String, s: Saved, mime: String, from: String) {
        val open = canOpen(s.name, mime)
        val n = Notifier.builder(context, Notifier.CH_RECEIVED)
            .setContentTitle(s.name)
            .setContentText(listOfNotNull(from.takeIf { it.isNotBlank() }?.let { "From $it" }, Format.bytes(s.size), "Download folder").joinToString(" · "))
            .setAutoCancel(true)
            // Web pages and app packages are never opened from here: the user finds them in the Download folder.
            .setContentIntent(if (open) Notifier.view(context, s.uri, mime) else Notifier.openDownloads(context))
            .build()
        Notifier.post(context, tag, Notifier.ID_ITEM, n)
        Inbox.add(context, Inbox.Item(tag, Inbox.FILE, from, s.name, Format.bytes(s.size), uri = s.uri.toString().takeIf { open },
            mime = mime.takeIf { open }))
    }

    private fun failed(context: Context, tag: String, name: String, from: String, why: String, retry: android.app.PendingIntent? = null) {
        val b = Notifier.builder(context, Notifier.CH_RECEIVED)
            .setContentTitle("Couldn't receive $name")
            .setContentText(listOfNotNull(from.takeIf { it.isNotBlank() }?.let { "From $it" }, why).joinToString(" · "))
            .setSmallIcon(R.drawable.ic_file)
            .setAutoCancel(true)
        // Retry goes on from the bytes that arrived (they are kept for 24 h).
        if (retry != null) b.addAction(R.drawable.ic_file, "Retry", retry)
        val n = b.build()
        Notifier.post(context, tag, Notifier.ID_ITEM, n)
    }
}
