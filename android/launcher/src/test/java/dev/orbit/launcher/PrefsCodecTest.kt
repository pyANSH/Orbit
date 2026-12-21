// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import dev.orbit.launcher.settings.ClockStyle
import dev.orbit.launcher.settings.DeckSection
import dev.orbit.launcher.settings.LauncherPrefs
import dev.orbit.launcher.settings.PrefsCodec
import dev.orbit.launcher.settings.SectionSetting
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

class PrefsCodecTest {
    @Test fun defaults() {
        val p = LauncherPrefs()
        assertFalse(p.deckMode)
        assertEquals(listOf(DeckSection.Agents, DeckSection.Shortcuts, DeckSection.Playing, DeckSection.Home), p.shownSections)
        assertEquals(ClockStyle.System, p.clock)
        assertTrue(p.favourites.isEmpty())
        assertEquals(PrefsCodec.DEFAULT_SECTIONS, PrefsCodec.sections(null))
        assertEquals(PrefsCodec.DEFAULT_SECTIONS, PrefsCodec.sections(""))
    }

    @Test fun theSidewaysDeckIsOnFromTheStart() {
        val p = LauncherPrefs()
        assertTrue(p.sidewaysDeck)
        assertEquals(false, p.deckOneHz) // slower only for who asks for it
        assertTrue(p.deckAwake)
        assertTrue(p.keyPictures.isEmpty())
    }

    @Test fun keyPictures() {
        val a = "0123456789abcdef"
        val b = "fedcba9876543210"
        val file = "$b-lz3k9q.img"
        val map = mapOf(a to "warp", b to file)
        assertEquals(map, PrefsCodec.keyPictures(PrefsCodec.keyPictures(map)))
        assertTrue(PrefsCodec.keyPictures(null as String?).isEmpty())
        // junk, unknown loops and anything that could be a path are dropped, the rest stays
        assertEquals(mapOf(a to "rain"), PrefsCodec.keyPictures("\nnonsense\n$a rain\n$b ../../prefs\n$b lava\nshort warp\n$a  fire\n"))
        // a new choice is the latest, and taking one off leaves the others
        assertEquals(listOf(b, a), PrefsCodec.withPicture(map, a, "fire").keys.toList())
        assertEquals(mapOf(b to file), PrefsCodec.withPicture(map, a, null))
        // the longest set goes first once there are too many
        val many = (0 until PrefsCodec.MAX_PICTURES + 2).associate { "%016x".format(it) to "code" }
        val kept = PrefsCodec.keyPictures(PrefsCodec.keyPictures(many))
        assertEquals(PrefsCodec.MAX_PICTURES, kept.size)
        assertEquals("%016x".format(2), kept.keys.first())
    }

    @Test fun sectionsKeepOrderAndHiddenOnes() {
        val s = PrefsCodec.sections("playing,-agents,home,shortcuts")
        assertEquals(listOf(DeckSection.Playing, DeckSection.Agents, DeckSection.Home, DeckSection.Shortcuts), s.map { it.section })
        assertEquals(listOf(true, false, true, true), s.map { it.on })
        assertEquals("playing,-agents,home,shortcuts", PrefsCodec.sections(s))
        assertEquals(s, PrefsCodec.sections(PrefsCodec.sections(s)))
    }

    @Test fun oldOrBrokenSectionValuesStillGiveEverySectionOnce() {
        // an unknown word is dropped, a repeat counts once, a section that didn't exist yet comes after, shown
        val s = PrefsCodec.sections(" home , weather,-home,,-playing,--agents")
        assertEquals(listOf(DeckSection.Home, DeckSection.Playing, DeckSection.Agents, DeckSection.Shortcuts), s.map { it.section })
        assertEquals(listOf(true, false, true, true), s.map { it.on })
        assertEquals(DeckSection.entries.toSet(), PrefsCodec.sections("\u0000garbage").map { it.section }.toSet())
    }

    @Test fun favourites() {
        assertEquals(emptyList(), PrefsCodec.favourites(null))
        assertEquals(listOf("a/b#0", "c/d#0"), PrefsCodec.favourites("a/b#0\n\n  c/d#0 \na/b#0\n"))
        assertEquals(6, PrefsCodec.MAX_FAVOURITES) // the home row has six places
        val many = (1..9).map { "app$it" }
        assertEquals(many.take(PrefsCodec.MAX_FAVOURITES), PrefsCodec.favourites(many.joinToString("\n")))
        assertEquals(listOf("a", "b"), PrefsCodec.favourites(PrefsCodec.favourites(listOf("a", "b"))))
        // pin, unpin, and a full row says no
        assertEquals(listOf("a", "b"), PrefsCodec.toggleFavourite(listOf("a"), "b"))
        assertEquals(listOf("b"), PrefsCodec.toggleFavourite(listOf("a", "b"), "a"))
        assertNull(PrefsCodec.toggleFavourite(many.take(PrefsCodec.MAX_FAVOURITES), "new"))
        // an uninstalled favourite isn't drawn, the others keep their order
        assertEquals(listOf("c", "a"), PrefsCodec.present(listOf("c", "gone", "a"), setOf("a", "b", "c")))
    }

    @Test fun moving() {
        val l = listOf("a", "b", "c")
        assertEquals(listOf("b", "a", "c"), PrefsCodec.move(l, 1, -1))
        assertEquals(listOf("a", "c", "b"), PrefsCodec.move(l, 1, 1))
        assertEquals(l, PrefsCodec.move(l, 0, -1))
        assertEquals(l, PrefsCodec.move(l, 2, 1))
        assertEquals(l, PrefsCodec.move(l, 7, 1))
        val s = PrefsCodec.move(PrefsCodec.DEFAULT_SECTIONS, 2, -1)
        assertEquals(listOf(DeckSection.Agents, DeckSection.Playing, DeckSection.Shortcuts, DeckSection.Home), s.map(SectionSetting::section))
    }

    @Test fun clock() {
        assertEquals(ClockStyle.H24, PrefsCodec.clock("24"))
        assertEquals(ClockStyle.H12, PrefsCodec.clock("12"))
        assertEquals(ClockStyle.System, PrefsCodec.clock("13"))
        assertEquals(ClockStyle.System, PrefsCodec.clock(null))
        assertTrue(ClockStyle.System.is24(system = true))
        assertFalse(ClockStyle.System.is24(system = false))
        assertFalse(ClockStyle.H12.is24(system = true))
        assertTrue(ClockStyle.H24.is24(system = false))
    }

    @Test fun hiddenFromSuggestions() {
        assertEquals(listOf("a", "b c"), PrefsCodec.hidden(PrefsCodec.hidden(listOf("a", "b c", "a"))))
        assertEquals(listOf("a", "b"), PrefsCodec.hidden(" a \n\nb\na\n"))
        assertEquals(emptyList(), PrefsCodec.hidden(null))
        val many = (1..PrefsCodec.MAX_HIDDEN + 20).map { "k$it" }
        val kept = PrefsCodec.hidden(PrefsCodec.hidden(many))
        assertEquals(PrefsCodec.MAX_HIDDEN, kept.size)
        assertEquals("k${PrefsCodec.MAX_HIDDEN + 20}", kept.last()) // the latest are the ones kept
    }
}
