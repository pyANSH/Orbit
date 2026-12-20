// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.notes

import android.annotation.SuppressLint
import android.content.Context
import android.net.Uri
import dev.orbit.shared.ApiResult
import dev.orbit.shared.RangeReader
import dev.orbit.shared.VaultEntry
import dev.orbit.shared.VaultFiles
import dev.orbit.shared.VaultSync
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import java.io.File
import java.io.IOException
import java.io.InputStream
import kotlin.coroutines.coroutineContext

/**
 * Files of the vault opened inside Orbit (docs/NOTES.md 4). Where the bytes come from, in this order: the copy the
 * person saved to the phone themselves (Download), then this app's own cache
 * (`cacheDir/vault-files`, at most [VaultFiles.CACHE_MAX], the files looked at longest ago go first), then a paired PC
 * through `GET /api/vault/file` with this phone's sign-in in the header. Sound and video play straight from the PC a
 * range at a time when it answers Range requests, else from a copy in the cache. Nothing goes to Downloads here.
 */
class NotesFiles private constructor(private val app: Context) {
    sealed interface Source {
        /** The person's own saved copy (the Download folder). */
        class Saved(val uri: Uri) : Source
        /** A copy in this app's cache. */
        class Cached(val file: File) : Source
        /** From the PC, read a range at a time. */
        class Stream(val reader: RangeReader, val pc: String) : Source
    }

    sealed interface Got {
        class Ok(val source: Source) : Got
        /** No copy on this phone and no PC in reach. */
        data object Away : Got
        class Failed(val why: String) : Got
        class TooBig(val size: Long) : Got
    }

    val cache = FileCache(File(app.cacheDir, "vault-files"), VaultFiles.CACHE_MAX)

    /** The saved copy, else the cached one; null when the phone has neither. */
    suspend fun local(vault: NotesVault, e: VaultEntry): Source? = withContext(Dispatchers.IO) {
        vault.recent(e)?.let { r ->
            val uri = Uri.parse(r.uri)
            if (runCatching { app.contentResolver.openFileDescriptor(uri, "r")?.use { true } }.getOrNull() == true) return@withContext Source.Saved(uri)
            vault.forget(e) // deleted from Downloads meanwhile
        }
        cache.get(key(e))?.let { Source.Cached(it) }
    }

    /**
     * Sound or video: the phone's copy, else a stream from the PC when it answers ranges (a first one-byte range says
     * so), else a copy in the cache ([onProgress]: bytes so far).
     */
    suspend fun media(vault: NotesVault, e: VaultEntry, onProgress: (Long) -> Unit = {}): Got {
        local(vault, e)?.let { return Got.Ok(it) }
        val (probe, pc) = vault.online { vaultFileRange(e.path, 0, 0) { _, code, range -> VaultFiles.way(code, range) } }
        return when (probe) {
            is ApiResult.Err -> if (probe.code == 0) Got.Away else Got.Failed(vault.errorText(probe, pc))
            is ApiResult.Ok -> {
                val (way, size) = probe.value
                if (way == VaultFiles.Way.STREAM && size != null) Got.Ok(Source.Stream(stream(vault, e.path, size), pc))
                else copy(vault, e, VaultFiles.COPY_MAX, onProgress)
            }
        }
    }

    /** A copy in the cache (PDF, text, or something to hand to another app), unless the phone has one already. */
    suspend fun copy(vault: NotesVault, e: VaultEntry, max: Long, onProgress: (Long) -> Unit = {}): Got {
        local(vault, e)?.let { return Got.Ok(it) }
        if (e.size > max) return Got.TooBig(e.size)
        val job = coroutineContext[Job]
        val k = key(e)
        var tooBig = false
        val (r, pc) = vault.online { vaultFile(e.path) { input, size ->
            if (size != null && size > max) { tooBig = true; null }
            else cache.put(k) { part -> copyCapped(input, part, max, job, onProgress) }
        } }
        return when {
            tooBig -> Got.TooBig(e.size)
            r is ApiResult.Ok -> r.value?.let { Got.Ok(Source.Cached(it)) } ?: Got.Failed("Couldn't get ${e.name}")
            r is ApiResult.Err && r.code == 0 -> Got.Away
            else -> Got.Failed(vault.errorText(r as ApiResult.Err, pc))
        }
    }

    /** Reads ranges of [path] from the PC that answers, on the player's own thread. */
    private fun stream(vault: NotesVault, path: String, size: Long) = RangeReader(size) { from, to ->
        val want = (to - from + 1).toInt()
        val (r, _) = runBlocking(Dispatchers.IO) {
            vault.online { vaultFileRange(path, from, to) { input, code, range ->
                val cr = VaultFiles.contentRange(range)
                if (code != 206 || cr == null || cr[0] != from) throw IOException("unexpected range")
                input.readNBytesCompat(want)
            } }
        }
        when (r) {
            is ApiResult.Ok -> r.value
            is ApiResult.Err -> throw IOException(if (r.code == 0) AWAY else r.message)
        }
    }

    private fun key(e: VaultEntry): String {
        val ext = e.name.substringAfterLast('.', "").lowercase().filter { it in 'a'..'z' || it in '0'..'9' }.take(8)
        return VaultSync.sha256("${e.path}|${e.mtime}|${e.size}").take(40) + if (ext.isEmpty()) "" else ".$ext"
    }

    companion object {
        /** The message a stream's read fails with when no PC answers (the player says "the PC isn't reachable"). */
        const val AWAY = "No PC in reach"

        @SuppressLint("StaticFieldLeak") // holds the application's context, never an activity's
        @Volatile private var instance: NotesFiles? = null

        fun get(context: Context): NotesFiles = instance ?: synchronized(this) {
            instance ?: NotesFiles(context.applicationContext).also { instance = it }
        }

        /** Copies at most [max] bytes; false when there were more, or the one waiting for it is gone. */
        internal fun copyCapped(input: InputStream, to: File, max: Long, job: Job?, onProgress: (Long) -> Unit): Boolean {
            var n = 0L
            var told = 0L
            to.outputStream().use { out ->
                val buf = ByteArray(64 * 1024)
                while (true) {
                    if (job?.isActive == false) return false
                    val k = input.read(buf)
                    if (k < 0) break
                    n += k
                    if (n > max) return false
                    out.write(buf, 0, k)
                    if (n - told >= 256 * 1024) { told = n; onProgress(n) }
                }
            }
            onProgress(n)
            return true
        }

        private fun InputStream.readNBytesCompat(n: Int): ByteArray {
            val out = ByteArray(n)
            var at = 0
            while (at < n) {
                val k = read(out, at, n - at)
                if (k < 0) break
                at += k
            }
            return if (at == n) out else out.copyOf(at)
        }
    }
}

/**
 * A folder of files kept under [max] bytes: a file looked at counts as new again, and when the folder grows past
 * [max] the files looked at longest ago are deleted (never the one just added). A file is written as `key.part` and
 * only then named `key`, so a half-written file is never read.
 */
class FileCache(val dir: File, private val max: Long, private val now: () -> Long = System::currentTimeMillis) {
    /** The cached file for [key], marked as just looked at; null when it isn't here. */
    fun get(key: String): File? = File(dir, key).takeIf { it.isFile }?.also { it.setLastModified(now()) }

    /** Writes [key] through [write] (false: throw it away); the file, or null when it couldn't be kept. */
    fun put(key: String, write: (File) -> Boolean): File? {
        dir.mkdirs()
        val part = File(dir, "$key.part")
        val ok = runCatching { write(part) }.getOrDefault(false)
        val file = File(dir, key)
        if (!ok || !(file.delete() || !file.exists()) || !part.renameTo(file)) { part.delete(); return null }
        file.setLastModified(now())
        trim(file)
        return file
    }

    /** Keeps the folder under [max]; [keep] stays whatever its size. Half-written files older than an hour go too. */
    fun trim(keep: File? = null) {
        val all = dir.listFiles()?.filter { it.isFile } ?: return
        all.filter { it.name.endsWith(".part") && now() - it.lastModified() > 3_600_000L }.forEach { it.delete() }
        var total = keep?.length() ?: 0L
        for (f in all.filter { !it.name.endsWith(".part") && it != keep }.sortedByDescending { it.lastModified() }) {
            total += f.length()
            if (total > max) f.delete()
        }
    }

    fun size(): Long = dir.listFiles()?.filter { it.isFile }?.sumOf { it.length() } ?: 0L
}
