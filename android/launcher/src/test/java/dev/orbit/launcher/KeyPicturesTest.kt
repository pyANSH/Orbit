// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import dev.orbit.launcher.deck.KeyPictures
import dev.orbit.launcher.deck.PictureResult
import java.io.File
import java.io.IOException
import java.io.InputStream
import kotlin.io.path.createTempDirectory
import kotlin.test.AfterTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class KeyPicturesTest {
    private val dir = createTempDirectory("keys").toFile()
    private var clock = 1_790_000_000_000L
    private val store = KeyPictures(dir) { clock }
    private val a = "0123456789abcdef"
    private val b = "fedcba9876543210"
    private val gif = "GIF89a".toByteArray() + ByteArray(200)

    @AfterTest fun tidy() { dir.deleteRecursively() }

    private fun save(key: String, bytes: ByteArray = gif, ok: Boolean = true) = store.save(key, bytes.inputStream()) { ok }
    private fun name(r: PictureResult) = assertIs<PictureResult.Saved>(r).name
    private fun files() = dir.listFiles().orEmpty().map(File::getName).sorted()

    @Test fun aPictureIsCopiedAndReplaced() {
        val first = name(save(a))
        assertTrue(KeyPictures.isName(first))
        assertEquals(gif.size.toLong(), store.file(first)?.length())
        val other = name(save(b))
        clock += 5
        val second = name(save(a))
        assertNotNull(store.file(first)) // the old one stays until the new one is chosen
        store.forgetOthers(a, keep = second)
        assertNull(store.file(first))
        assertEquals(listOf(second, other).sorted(), files())
        store.forgetOthers(a)
        assertEquals(listOf(other), files())
    }

    @Test fun whatIsNoPictureIsRefusedAndLeavesNothing() {
        assertEquals(PictureResult.Refused(KeyPictures.BROKEN), save(a, "<html>not a picture</html>".toByteArray()))
        assertEquals(PictureResult.Refused(KeyPictures.BROKEN), save(a, ByteArray(0)))
        assertEquals(PictureResult.Refused(KeyPictures.BROKEN), save(a, ok = false)) // the right first bytes, but it can't be drawn
        assertEquals(PictureResult.Refused(KeyPictures.BROKEN), save("../../etc"))
        val torn = object : InputStream() {
            var n = 0
            override fun read(): Int = if (n++ < 100) 'G'.code else throw IOException("gone")
        }
        assertIs<PictureResult.Refused>(store.save(a, torn) { true })
        assertTrue(files().isEmpty())
    }

    @Test fun tenMegabytesAndNoMore() {
        val full = gif + ByteArray((KeyPictures.MAX_BYTES - gif.size).toInt())
        assertIs<PictureResult.Saved>(save(a, full))
        clock += 1
        assertEquals(PictureResult.Refused(KeyPictures.TOO_BIG), save(a, full + 0))
        assertEquals(1, files().size)
    }

    @Test fun knownByItsFirstBytes() {
        fun bytes(vararg v: Int) = ByteArray(16) { i -> v.getOrElse(i) { 0 }.toByte() }
        assertTrue(KeyPictures.picture("RIFF....WEBPVP8X".toByteArray()))
        assertTrue(KeyPictures.picture(bytes(0xFF, 0xD8, 0xFF, 0xE0)))
        assertTrue(KeyPictures.picture(bytes(0x89, 'P'.code, 'N'.code, 'G'.code)))
        assertFalse(KeyPictures.picture("RIFF....WAVEfmt ".toByteArray()))
        assertFalse(KeyPictures.picture(ByteArray(2)))
    }

    @Test fun onlyNamesOfItsOwnAreOpened() {
        File(dir, "secret").writeText("x")
        for (n in listOf("secret", "../secret", "", "$a-1.img.tmp", "warp")) assertNull(store.file(n), n)
    }

    @Test fun sweepingKeepsWhatIsUsedAndWhatIsNew() {
        val used = name(save(a))
        val left = name(save(b))
        dir.listFiles()!!.forEach { it.setLastModified(clock) }
        store.sweep(setOf(used))
        assertEquals(2, files().size)
        clock += 11 * 60_000L
        store.sweep(setOf(used))
        assertEquals(listOf(used), files())
        assertNull(store.file(left))
    }
}
