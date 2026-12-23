// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import dev.orbit.shared.PointerLines.Bad
import dev.orbit.shared.PointerLines.Move
import dev.orbit.shared.PointerLines.parse
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertTrue

class PointerLinesTest {
    @Test fun lines() {
        assertEquals(Move(0.25f, 0.75f), parse("m 0.25 0.75"))
        assertEquals(Move(1f, 0f), parse("m 1.2 -0.3\r")) // past the edge: clamped
        assertEquals(PointerLines.Hide, parse("h"))
        assertEquals(PointerLines.Hide, parse(" h \r"))
        assertEquals(PointerLines.Size(5), parse("s 5"))
        assertEquals(PointerLines.Size(0), parse("s 0\r"))
        for (bad in listOf("s", "s 16", "s -1", "s 1.5", "s 2 3")) assertIs<Bad>(parse(bad), bad)
        assertEquals(PointerLines.Blank, parse(""))
        for (bad in listOf("m", "m 0.5", "m 0.5 0.5 0.5", "m x 0.5", "m NaN 0.5", "m 0.5 9", "h now", "M 0.5 0.5", "hide", "move 0.5 0.5")) {
            assertIs<Bad>(parse(bad), bad)
        }
    }

    @Test fun constants() {
        assertEquals("dev.orbit.pointer", PointerLines.SOCKET)
        assertEquals("orbit-pointer 1", PointerLines.GREETING)
        assertEquals("ok", PointerLines.OK)
        assertEquals("error no overlay", PointerLines.error("no\noverlay"))
    }

    @Test fun peers() {
        assertTrue(PointerLines.allowedPeer(0))
        assertTrue(PointerLines.allowedPeer(2000))
        assertFalse(PointerLines.allowedPeer(1000)) // system: not adb
        assertFalse(PointerLines.allowedPeer(10123)) // an app
    }

    @Test fun sizes() {
        assertEquals(1f, PointerLines.scaleOf(0))
        assertEquals(1f, PointerLines.scaleOf(1))
        assertEquals(3f, PointerLines.scaleOf(5))
        assertEquals(8f, PointerLines.scaleOf(99))
    }

    @Test fun placement() {
        // the tip's pixel is never inside the window
        assertEquals(Pair(1, 1), PointerLines.windowAt(0, 0))
        assertEquals(Pair(541, 1201), PointerLines.windowAt(540, 1200))
        // the same pixels the injector aims at
        assertEquals(MirrorCommands.scale(0.5f, 1080).toInt(), PointerLines.pixel(0.5f, 1080))
        assertEquals(1079, PointerLines.pixel(1f, 1080))
        assertEquals(0, PointerLines.pixel(0f, 2400))
    }
}
