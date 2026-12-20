// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.notes

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.net.Uri
import android.os.Build
import android.util.LruCache
import androidx.core.graphics.scale
import androidx.core.net.toUri
import dev.orbit.shared.ApiResult
import dev.orbit.shared.VaultEntry
import dev.orbit.shared.VaultSync
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext
import java.io.File
import java.io.InputStream
import java.util.concurrent.ConcurrentHashMap
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

/**
 * Pictures written inside notes (docs/NOTES.md 1 and 4): a bitmap the size it is shown. The bytes come from the phone
 * when it has them — this cache, or the file's copy in the Download folder from an earlier "open" — else from a paired PC
 * through the vault's file route (`GET /api/vault/file`, this phone's sign-in, the PC that answers). Everything runs
 * off the main thread; a few decoded pictures stay in memory, fetched files (up to [DISK] bytes) in the app's cache.
 */
class NotesPictures private constructor(private val app: Context) {
    sealed interface Result {
        class Ok(val bitmap: Bitmap) : Result
        /** No copy on this phone and no PC in reach. */
        data object Away : Result
        /** The PC refused it, or it isn't a picture Android can show. */
        data object Failed : Result
    }

    private val dir = File(app.cacheDir, "vault-pictures")
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val gate = Semaphore(3)
    private val fetching = ConcurrentHashMap<String, Deferred<Boolean?>>()
    /** A picture's own size in pixels, once seen: the placeholder takes its shape. */
    private val sizes = ConcurrentHashMap<String, Pair<Int, Int>>()
    private val memory = object : LruCache<String, Bitmap>(MEMORY) {
        override fun sizeOf(key: String, value: Bitmap) = value.width * value.height * 4
    }

    /** The picture's own width and height in pixels, when known. */
    fun size(path: String): Pair<Int, Int>? = sizes[path]

    /** Width ÷ height of the picture at [path], when known. */
    fun ratio(path: String): Float? = sizes[path]?.let { (w, h) -> if (w > 0 && h > 0) w.toFloat() / h else null }

    /** The picture decoded for [width] × [maxSide] if it is in memory (shown at once, no placeholder flash). */
    fun cached(path: String, entry: VaultEntry?, width: Int, maxSide: Int): Bitmap? = memory.get(memoryKey(path, entry, width, maxSide))

    /**
     * The picture at [path] at most [width] pixels wide and [maxSide] on its longer side (never larger than it is).
     * [entry]: the vault's listing of it (its size and time tell a changed picture from the cached one).
     */
    suspend fun load(vault: NotesVault, path: String, entry: VaultEntry?, width: Int, maxSide: Int): Result = withContext(Dispatchers.IO) {
        val mk = memoryKey(path, entry, width, maxSide)
        memory.get(mk)?.let { return@withContext Result.Ok(it) }
        val key = diskKey(path, entry)
        val file = File(dir, key)
        if (file.isFile) {
            file.setLastModified(System.currentTimeMillis())
            decode(path, width, maxSide, file = file)?.let { memory.put(mk, it); return@withContext Result.Ok(it) }
        }
        // Opened before with "Open": its copy in the Download folder.
        if (entry != null) vault.recent(entry)?.let { r ->
            decode(path, width, maxSide, uri = r.uri.toUri())?.let { memory.put(mk, it); return@withContext Result.Ok(it) }
        }
        when (fetch(vault, path, key)) {
            null -> Result.Away
            false -> Result.Failed
            true -> decode(path, width, maxSide, file = file)?.let { memory.put(mk, it); Result.Ok(it) } ?: Result.Failed
        }
    }

    /** Fetches [path] from a PC into the cache. True: there; false: refused or too big; null: no PC in reach. */
    private suspend fun fetch(vault: NotesVault, path: String, key: String): Boolean? {
        // One download per picture however many ask; it is let go only once it is in the map (await starts it).
        val job = synchronized(fetching) {
            fetching[key] ?: scope.async(start = CoroutineStart.LAZY) { gate.withPermit { download(vault, path, key) } }.also { d ->
                fetching[key] = d
                d.invokeOnCompletion { fetching.remove(key, d) }
            }
        }
        return job.await()
    }

    private suspend fun download(vault: NotesVault, path: String, key: String): Boolean? {
        dir.mkdirs()
        val part = File(dir, "$key.part")
        val (r, _) = vault.online { vaultFile(path) { input, size -> if (size != null && size > MAX) false else copy(input, part) } }
        return when {
            r is ApiResult.Ok && r.value -> {
                val file = File(dir, key)
                if (!part.renameTo(file)) { part.delete(); return false }
                trim()
                true
            }
            r is ApiResult.Err && r.code == 0 -> { part.delete(); null }
            else -> { part.delete(); false }
        }
    }

    /** Copies at most [MAX] bytes; false when there were more. */
    private fun copy(input: InputStream, to: File): Boolean {
        var n = 0L
        to.outputStream().use { out ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val k = input.read(buf)
                if (k < 0) break
                n += k
                if (n > MAX) return false
                out.write(buf, 0, k)
            }
        }
        return true
    }

    /** Keeps the cache under [DISK]: the pictures looked at longest ago go first. */
    private fun trim() {
        val files = dir.listFiles()?.filter { it.isFile && !it.name.endsWith(".part") }?.sortedByDescending { it.lastModified() } ?: return
        var total = 0L
        for (f in files) {
            total += f.length()
            if (total > DISK) f.delete()
        }
    }

    /** Decodes at the size asked for (ImageDecoder also turns a photo the way its EXIF says); null: not a picture. */
    private fun decode(path: String, width: Int, maxSide: Int, file: File? = null, uri: Uri? = null): Bitmap? = runCatching {
        fun scale(w: Int, h: Int): Float = min(1f, min(width.toFloat() / w, maxSide.toFloat() / max(w, h)))
        if (Build.VERSION.SDK_INT >= 28) {
            val src = if (file != null) ImageDecoder.createSource(file) else ImageDecoder.createSource(app.contentResolver, uri!!)
            ImageDecoder.decodeBitmap(src) { d, info, _ ->
                val w = info.size.width
                val h = info.size.height
                sizes[path] = w to h
                val f = scale(w, h)
                if (f < 1f) d.setTargetSize(max(1, (w * f).roundToInt()), max(1, (h * f).roundToInt()))
            }
        } else {
            fun open(): InputStream? = if (file != null) file.inputStream() else app.contentResolver.openInputStream(uri!!)
            val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            open()?.use { BitmapFactory.decodeStream(it, null, bounds) }
            if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
            sizes[path] = bounds.outWidth to bounds.outHeight
            val f = scale(bounds.outWidth, bounds.outHeight)
            var sample = 1
            while (bounds.outWidth / (sample * 2) >= bounds.outWidth * f) sample *= 2
            val bmp = open()?.use { BitmapFactory.decodeStream(it, null, BitmapFactory.Options().apply { inSampleSize = sample }) } ?: return null
            val tw = max(1, (bounds.outWidth * f).roundToInt())
            if (bmp.width <= tw * 5 / 4) bmp
            else bmp.scale(tw, max(1, (bounds.outHeight * f).roundToInt())).also { if (it !== bmp) bmp.recycle() }
        }
    }.getOrNull()

    private fun diskKey(path: String, entry: VaultEntry?) = VaultSync.sha256("$path|${entry?.mtime ?: 0}|${entry?.size ?: 0}").take(40)

    private fun memoryKey(path: String, entry: VaultEntry?, width: Int, maxSide: Int) = "$path|${entry?.mtime ?: 0}|${entry?.size ?: 0}|$width|$maxSide"

    companion object {
        /** One picture: larger is refused (a meeting's screenshot is well under this). */
        private const val MAX = 40L shl 20
        private const val DISK = 64L shl 20
        private val MEMORY = min(Runtime.getRuntime().maxMemory() / 8, 32L shl 20).toInt()

        @SuppressLint("StaticFieldLeak") // holds the application's context, never an activity's
        @Volatile private var instance: NotesPictures? = null

        fun get(context: Context): NotesPictures = instance ?: synchronized(this) {
            instance ?: NotesPictures(context.applicationContext).also { instance = it }
        }
    }
}
