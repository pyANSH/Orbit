// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import dev.orbit.launcher.deck.AskCard
import dev.orbit.launcher.deck.DeckTurn
import dev.orbit.launcher.deck.Equalizer
import dev.orbit.launcher.deck.LimitTone
import dev.orbit.launcher.deck.LimitWords
import dev.orbit.launcher.deck.PixelGrid
import dev.orbit.launcher.deck.PixelLoops
import dev.orbit.shared.DeckAgent
import kotlin.test.Test
import kotlin.test.assertContentEquals
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class SidewaysDeckTest {
    @Test fun aPhoneOnItsSideIsTheDeck() {
        val phone = DeckTurn.phone(411)
        val tablet = DeckTurn.phone(600)
        assertTrue(phone)
        assertFalse(tablet)
        assertTrue(DeckTurn.shows(phone, landscape = true, setting = true, deckMode = false))
        assertFalse(DeckTurn.shows(phone, landscape = false, setting = true, deckMode = false))
        assertFalse(DeckTurn.shows(phone, landscape = true, setting = false, deckMode = false))
        // a phone used as a deck shows the new one on its side even with the setting off; a tablet never does
        assertTrue(DeckTurn.shows(phone, landscape = true, setting = false, deckMode = true))
        assertFalse(DeckTurn.shows(tablet, landscape = true, setting = true, deckMode = true))
        assertTrue(DeckTurn.followsSensor(phone, setting = true))
        assertFalse(DeckTurn.followsSensor(phone, setting = false))
        assertFalse(DeckTurn.followsSensor(tablet, setting = true))
    }

    @Test fun barsAndTheScreen() {
        assertTrue(DeckTurn.hidesBars(deckMode = false, shown = true, covered = false))
        assertFalse(DeckTurn.hidesBars(deckMode = false, shown = true, covered = true))
        assertTrue(DeckTurn.hidesBars(deckMode = true, shown = false, covered = true)) // as it always was
        assertTrue(DeckTurn.staysOn(deckMode = false, shown = true, charging = true, setting = true))
        assertFalse(DeckTurn.staysOn(deckMode = false, shown = true, charging = false, setting = true))
        assertFalse(DeckTurn.staysOn(deckMode = true, shown = true, charging = true, setting = false))
        assertFalse(DeckTurn.staysOn(deckMode = false, shown = false, charging = true, setting = true))
    }

    @Test fun aQuietDeckRests() {
        assertTrue(DeckTurn.rests(deckMode = true, onDeckPage = true, shown = false, staysOn = false, covered = false))
        assertFalse(DeckTurn.rests(deckMode = true, onDeckPage = false, shown = false, staysOn = true, covered = false))
        assertTrue(DeckTurn.rests(deckMode = false, onDeckPage = false, shown = true, staysOn = true, covered = false))
        assertFalse(DeckTurn.rests(deckMode = false, onDeckPage = false, shown = true, staysOn = false, covered = false))
        assertFalse(DeckTurn.rests(deckMode = false, onDeckPage = true, shown = false, staysOn = false, covered = false))
        assertFalse(DeckTurn.rests(deckMode = true, onDeckPage = true, shown = true, staysOn = true, covered = true))
    }

    @Test fun whenALimitStartsOver() {
        val now = 1_790_000_000L
        assertEquals("Resets in 2 h 10 min", LimitWords.resets(now + 130 * 60, now))
        assertEquals("Resets in 2 h 10 min", LimitWords.resets(now + 130 * 60 - 20, now)) // rounded up
        assertEquals("Resets in 3 h", LimitWords.resets(now + 3 * 3600, now))
        assertEquals("Resets in 1 min", LimitWords.resets(now + 5, now))
        assertEquals("Resets in 59 min", LimitWords.resets(now + 59 * 60, now))
        assertEquals("Resets in 1 day", LimitWords.resets(now + 86_400, now))
        assertEquals("Resets in 1 day 4 h", LimitWords.resets(now + 28 * 3600, now))
        assertEquals("Resets in 5 days", LimitWords.resets(now + 5 * 86_400 + 7200, now))
        assertEquals("", LimitWords.resets(0, now))
        assertEquals("", LimitWords.resets(now, now))
    }

    @Test fun theBarSaysHowFull() {
        assertEquals(listOf(LimitTone.Fine, LimitTone.Near, LimitTone.Near, LimitTone.Full, LimitTone.Full), listOf(74, 75, 89, 90, 100).map(LimitWords::tone))
        assertEquals(listOf(0, 1, 2, 12, 16, 19, 20), listOf(0, 1, 10, 62, 81, 99, 100).map(LimitWords::lit))
    }

    @Test fun aQuestionFitsTheCardOrOpensInOrbit() {
        val a = DeckAgent("id", agent = "Claude", title = "push to main?", options = listOf("Yes", "No"))
        assertEquals("Claude asks: push to main?", AskCard.text(a, 1))
        assertEquals(listOf("Yes", "No"), AskCard.buttons(a))
        assertEquals(3, AskCard.buttons(a.copy(options = listOf("1", "2", "3"))).size)
        assertTrue(AskCard.buttons(a.copy(options = listOf("1", "2", "3", "4"))).isEmpty())
        assertTrue(AskCard.buttons(a.copy(options = emptyList(), allowText = true)).isEmpty())
        // locked: Orbit says only how many wait
        assertTrue(AskCard.buttons(null).isEmpty())
        assertEquals("An agent has a question.", AskCard.text(null, 1))
        assertEquals("3 agents have a question.", AskCard.text(null, 3))
    }

    @Test fun theLoopsStayOnTheirGridAndMove() {
        for (loop in PixelLoops.Loop.entries) {
            assertEquals(loop, PixelLoops.Loop.of(loop.id))
            val g = PixelGrid(26, 24)
            val first = PixelLoops.draw(loop, g, 1).let { g.px.copyOf() }
            for (t in 2..2_000) PixelLoops.draw(loop, g, t)
            assertFalse(first.contentEquals(g.px), loop.id)
            assertTrue(g.px.all { it ushr 24 == 0xFF }, "${loop.id}: a hole in the picture")
            PixelLoops.draw(loop, g, 1)
            assertContentEquals(first, g.px, "${loop.id}: the same frame twice")
        }
        val sun = PixelGrid(44, 28)
        for (t in 0..500) PixelLoops.sun(sun, t)
        assertTrue(sun.px.all { it ushr 24 == 0xFF })
        val two = PixelGrid(PixelLoops.INVADERS_W, PixelLoops.INVADERS_H)
        PixelLoops.invaders(two, 0)
        val lit = two.px.count { it != 0 }
        PixelLoops.invaders(two, 4)
        assertEquals(lit, two.px.count { it != 0 }) // hopping cuts nothing off
    }

    @Test fun theEqualizer() {
        for (t in 0..400) for (i in 0 until 16) assertTrue(Equalizer.decorative(i, t) in 0f..1f)
        assertEquals(1, Equalizer.blocks(0f))
        assertEquals(Equalizer.SEGMENTS, Equalizer.blocks(1f))
        val levels = FloatArray(16) { 1f }
        repeat(12) { Equalizer.ease(levels) { 0f } }
        assertTrue(levels.all { Equalizer.blocks(it) == 1 })
    }
}
