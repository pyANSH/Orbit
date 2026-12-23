// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import dev.orbit.launcher.deck.DeckLayout
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertTrue

class DeckLayoutTest {
    @Test fun columnsComeFromTheWindow() {
        // phones upright: one column, three tiles across (two on a narrow one)
        assertEquals(DeckLayout(1, 3, 20), DeckLayout.of(360, 780))
        assertEquals(DeckLayout(1, 3, 20), DeckLayout.of(412, 915))
        assertEquals(2, DeckLayout.of(300, 640).tiles)
        // the same phones on their side: two columns, not a stretched one
        assertEquals(2, DeckLayout.of(780, 360).panes)
        assertEquals(2, DeckLayout.of(915, 412).panes)
        assertEquals(1, DeckLayout.of(560, 320).panes) // too narrow for two real columns
        // tablets: two columns upright, three on a wide one
        assertEquals(1, DeckLayout.of(600, 960).panes)
        assertEquals(2, DeckLayout.of(840, 1200).panes)
        assertEquals(3, DeckLayout.of(1280, 800).panes)
        assertEquals(32, DeckLayout.of(1280, 800).paddingDp)
        // a split-screen sliver still works
        assertEquals(DeckLayout(1, 2, 20), DeckLayout.of(200, 300))
    }

    @Test fun aTileIsNeverTooSmallToHit() {
        for (w in 240..1600 step 20) for (h in listOf(320, 600, 900)) {
            val l = DeckLayout.of(w, h)
            val pane = (w - 2 * l.paddingDp - (l.panes - 1) * l.paddingDp) / l.panes
            val tile = pane / l.tiles
            assertTrue(tile >= 48, "$w×$h: a $tile dp tile")
            if (l.tiles > 2) assertTrue(tile >= DeckLayout.MIN_TILE_DP, "$w×$h: a $tile dp tile")
            if (l.panes > 1) assertTrue(pane >= 240, "$w×$h: a $pane dp column")
        }
    }

    @Test fun sectionsAreDealtInOrder() {
        val s = listOf("agents", "shortcuts", "playing", "home")
        assertEquals(listOf(s), DeckLayout.split(s, 1))
        assertEquals(listOf(listOf("agents", "shortcuts"), listOf("playing", "home")), DeckLayout.split(s, 2))
        assertEquals(listOf(listOf("agents", "shortcuts"), listOf("playing"), listOf("home")), DeckLayout.split(s, 3))
        assertEquals(listOf(listOf("a"), listOf("b")), DeckLayout.split(listOf("a", "b"), 3)) // no empty column
        assertEquals(emptyList(), DeckLayout.split(emptyList<String>(), 2))
        assertEquals(s, DeckLayout.split(s, 3).flatten())
    }
}
