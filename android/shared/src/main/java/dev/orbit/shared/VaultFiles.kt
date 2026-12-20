// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.CodingErrorAction

/**
 * Files of Orbit Notes opened inside Orbit (docs/NOTES.md 4): what kind a file is decides how the phone shows it.
 * Pictures full screen, sound in a player over the note, video full screen, a PDF as pages, text as text; anything
 * else offers "Download". The PC's Notes use the same table
 * (agent/web/ui/src/lib/fileview.ts).
 */
object VaultFiles {
    enum class Kind { NOTE, PICTURE, SOUND, VIDEO, PDF, TEXT, OTHER }

    private val SOUND = setOf("wav", "mp3", "m4a", "aac", "ogg", "opus", "flac")
    private val VIDEO = setOf("mp4", "webm", "mkv", "mov")
    private val TEXT = setOf(
        "txt", "log", "csv", "tsv", "json", "jsonl", "yaml", "yml", "xml", "toml", "ini", "conf", "cfg", "srt", "vtt",
        "js", "mjs", "cjs", "ts", "tsx", "jsx", "py", "go", "rs", "java", "kt", "kts", "swift", "c", "h", "cc", "cpp",
        "hpp", "cs", "rb", "php", "sh", "bash", "zsh", "ps1", "bat", "cmd", "sql", "css", "scss", "html", "htm", "svg",
        "svelte", "vue", "lua", "dart", "gradle", "properties", "diff", "patch", "tex",
    )

    fun kind(path: String): Kind {
        val name = path.substringAfterLast('/')
        val ext = if (name.lastIndexOf('.') > 0) name.substringAfterLast('.').lowercase() else ""
        return when {
            ext == "md" -> Kind.NOTE
            Vault.isImage(name) -> Kind.PICTURE
            ext in SOUND -> Kind.SOUND
            ext in VIDEO -> Kind.VIDEO
            ext == "pdf" -> Kind.PDF
            ext in TEXT -> Kind.TEXT
            else -> Kind.OTHER
        }
    }

    /** Largest text file shown as text. */
    const val TEXT_MAX = 2L shl 20
    /** Largest PDF copied to the phone's cache to show its pages. */
    const val PDF_MAX = 100L shl 20
    /** Largest sound or video copied to the cache when the PC can't stream it (the vault's own limit is 512 MB). */
    const val COPY_MAX = 200L shl 20
    /** What the cache of opened files may hold; the files looked at longest ago go first. */
    const val CACHE_MAX = 256L shl 20

    /** A file of [kind] and [size] bytes that is too big to show here (the person can still save it or hand it on). */
    fun tooBig(kind: Kind, size: Long, streams: Boolean = false): Boolean = when (kind) {
        Kind.TEXT -> size > TEXT_MAX
        Kind.PDF -> size > PDF_MAX
        Kind.SOUND, Kind.VIDEO -> !streams && size > COPY_MAX
        else -> false
    }

    /** The Range header for bytes [from]..[to] (both included). */
    fun range(from: Long, to: Long): String = "bytes=$from-$to"

    /** "bytes 0-0/1234" → [0, 0, 1234]; null when it isn't one (or the size isn't said). */
    fun contentRange(h: String?): LongArray? {
        val m = Regex("""^\s*bytes\s+(\d+)-(\d+)/(\d+)\s*$""").find(h ?: return null) ?: return null
        val (a, b, n) = m.destructured
        val r = longArrayOf(a.toLongOrNull() ?: return null, b.toLongOrNull() ?: return null, n.toLongOrNull() ?: return null)
        return if (r[0] <= r[1] && r[1] < r[2]) r else null
    }

    /** How sound or video is played: straight from the PC, a range at a time, or from a copy in the cache. */
    enum class Way { STREAM, COPY }

    /**
     * The answer to a first `Range: bytes=0-0` asked of the PC: 206 with a proper Content-Range → [Way.STREAM] and the
     * file's size; anything else (200: the whole file, an older or proxied answer) → [Way.COPY].
     */
    fun way(code: Int, contentRange: String?): Pair<Way, Long?> {
        val r = contentRange(contentRange)
        return if (code == 206 && r != null && r[0] == 0L) Way.STREAM to r[2] else Way.COPY to null
    }

    val SPEEDS = listOf(1f, 1.5f, 2f)

    /** The speed after [rate]: 1× → 1.5× → 2× → 1×. */
    fun nextSpeed(rate: Float): Float = SPEEDS[(SPEEDS.indexOfFirst { kotlin.math.abs(it - rate) < 0.01f } + 1) % SPEEDS.size]

    fun speedLabel(rate: Float): String = if (rate % 1f == 0f) "${rate.toInt()}×" else "$rate×"

    /** [at] moved by [by] ms, kept inside 0..[duration] (back 10 s, forward 10 s). */
    fun skip(at: Long, by: Long, duration: Long): Long = (at + by).coerceIn(0L, duration.coerceAtLeast(0L))

    /** A text file's bytes as text: UTF-8 (a BOM dropped), else Latin-1, so any file shows something. */
    fun text(bytes: ByteArray): String = try {
        Charsets.UTF_8.newDecoder().onMalformedInput(CodingErrorAction.REPORT).onUnmappableCharacter(CodingErrorAction.REPORT)
            .decode(ByteBuffer.wrap(bytes)).toString().removePrefix("\uFEFF")
    } catch (_: CharacterCodingException) {
        String(bytes, Charsets.ISO_8859_1)
    }

    /** [text] in pieces of at most [lines] lines, so a long file scrolls as a list. */
    fun pieces(text: String, lines: Int = 80): List<String> =
        text.removeSuffix("\n").split('\n').chunked(lines).map { it.joinToString("\n") }
}

/**
 * Reads a file of [size] bytes in blocks of [block] through [fetch] (`from`, `to` → those bytes; it throws when the
 * PC can't be reached), keeping the last [keep] blocks: a player seeking back and forth asks again only for what it
 * hasn't got. Not thread-safe on its own; the player reads from one thread.
 */
class RangeReader(val size: Long, private val block: Int = 256 * 1024, private val keep: Int = 8, private val fetch: (Long, Long) -> ByteArray) {
    private val blocks = object : LinkedHashMap<Long, ByteArray>(keep, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<Long, ByteArray>?) = size > keep
    }

    /** Copies up to [len] bytes at [pos] into [buf]; -1 at the end of the file. */
    fun readAt(pos: Long, buf: ByteArray, off: Int, len: Int): Int {
        if (pos >= size) return -1
        if (len <= 0) return 0
        val n = blockOf(pos)
        val data = blocks[n] ?: fetch(n * block, minOf(size, (n + 1) * block) - 1).also {
            if (it.size.toLong() != minOf(size, (n + 1) * block) - n * block) throw java.io.IOException("short answer")
            blocks[n] = it
        }
        val at = (pos - n * block).toInt()
        val k = minOf(len, data.size - at)
        System.arraycopy(data, at, buf, off, k)
        return k
    }

    private fun blockOf(pos: Long) = pos / block
}
