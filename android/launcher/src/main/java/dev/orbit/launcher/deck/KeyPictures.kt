// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import java.io.File
import java.io.IOException
import java.io.InputStream

/** What came of picking a picture: the name it is kept under, or a sentence why not. */
sealed interface PictureResult {
    data class Saved(val name: String) : PictureResult
    data class Refused(val why: String) : PictureResult
}

/**
 * The pictures on the deck's keys, as copies in this app's own storage ([dir]): the original may be moved or deleted.
 * A file is named after its key and the time it came ("<key>-<time>.img"), so a new picture never overwrites one that is
 * being drawn. Nothing is dropped because a key is missing from the deck: a PC that is off takes its commands with it
 * and brings them back.
 */
class KeyPictures(private val dir: File, private val now: () -> Long = System::currentTimeMillis) {
    /**
     * Copies [input] for [key]. [readable] looks at the finished copy: a file that can't be drawn is not kept. The old
     * picture stays until [forgetOthers], so a refused file changes nothing.
     */
    fun save(key: String, input: InputStream, readable: (File) -> Boolean): PictureResult {
        val name = "$key-${now().toString(36)}.img"
        if (!NAME.matches(name)) return PictureResult.Refused(BROKEN)
        val temp = File(dir, "$name.tmp")
        try {
            if (!dir.isDirectory && !dir.mkdirs()) return PictureResult.Refused(NO_ROOM)
            var size = 0L
            temp.outputStream().use { out ->
                val buffer = ByteArray(64 * 1024)
                while (true) {
                    val n = input.read(buffer)
                    if (n < 0) break
                    size += n
                    if (size > MAX_BYTES) return PictureResult.Refused(TOO_BIG)
                    out.write(buffer, 0, n)
                }
            }
            if (!picture(temp.inputStream().use { s -> ByteArray(16).also { b -> var at = 0; while (at < 16) { val n = s.read(b, at, 16 - at); if (n < 0) break; at += n } } })) return PictureResult.Refused(BROKEN)
            if (!readable(temp)) return PictureResult.Refused(BROKEN)
            if (!temp.renameTo(File(dir, name))) return PictureResult.Refused(NO_ROOM)
            return PictureResult.Saved(name)
        } catch (_: IOException) {
            return PictureResult.Refused(NO_ROOM)
        } finally {
            temp.delete()
        }
    }

    fun file(name: String): File? = if (isName(name)) File(dir, name).takeIf { it.isFile } else null

    /** Deletes the pictures of [key] except [keep]: it was replaced, or taken off. */
    fun forgetOthers(key: String, keep: String? = null) {
        dir.listFiles().orEmpty().filter { it.name.startsWith("$key-") && it.name != keep }.forEach { it.delete() }
    }

    /** Deletes files no key uses ([used] names): left over from a copy that was cut off. Young ones may still be on their way. */
    fun sweep(used: Set<String>) {
        dir.listFiles().orEmpty().filter { it.name !in used && now() - it.lastModified() > YOUNG_MS }.forEach { it.delete() }
    }

    companion object {
        const val MAX_BYTES = 10L * 1024 * 1024
        private const val YOUNG_MS = 10 * 60_000L
        const val TOO_BIG = "That picture is over 10 MB. Pick a smaller one."
        const val BROKEN = "That file can't be shown as a picture. Pick another."
        const val NO_ROOM = "The picture couldn't be copied. Check the free space on this phone."
        private val NAME = Regex("[0-9a-f]{16}-[0-9a-z]{1,13}\\.img")

        /** Whether [name] is one this store gave out (and so never a path). */
        fun isName(name: String): Boolean = NAME.matches(name)

        /** By its first bytes: GIF, WebP, PNG, JPEG, HEIF/AVIF or BMP. What a file calls itself doesn't count. */
        fun picture(head: ByteArray): Boolean {
            fun at(i: Int, s: String) = head.size >= i + s.length && s.indices.all { head[i + it] == s[it].code.toByte() }
            return at(0, "GIF87a") || at(0, "GIF89a") || (at(0, "RIFF") && at(8, "WEBP")) || at(1, "PNG") || at(4, "ftyp") || at(0, "BM") ||
                (head.size > 2 && head[0] == 0xFF.toByte() && head[1] == 0xD8.toByte() && head[2] == 0xFF.toByte())
        }
    }
}
