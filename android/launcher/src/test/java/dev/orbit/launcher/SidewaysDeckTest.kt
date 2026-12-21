// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import dev.orbit.launcher.deck.AskCard
import dev.orbit.launcher.deck.DeckDrift
import dev.orbit.launcher.deck.DeckRest
import dev.orbit.launcher.deck.DeckTurn
import dev.orbit.launcher.deck.Equalizer
import dev.orbit.launcher.deck.LimitTone
import dev.orbit.launcher.deck.LimitWords
import dev.orbit.launcher.deck.PixelGrid
import dev.orbit.launcher.deck.PixelLoops
import dev.orbit.shared.DeckAgent
import kotlin.math.abs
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

    @Test fun theLayoutStepsAsideEveryMinute() {
        val day = (0L until 1440L).map(DeckDrift::at)
        for ((a, b) in day.zipWithNext()) {
            assertTrue(a.first != b.first && a.second != b.second) // neither the upright nor the level lines stay
            assertTrue(abs(a.first - b.first) == DeckDrift.STEP_DP && abs(a.second - b.second) == DeckDrift.STEP_DP) // and never a jump
        }
        assertEquals(DeckDrift.X_STEPS * DeckDrift.STEP_DP, day.maxOf { it.first })
        assertEquals(-DeckDrift.X_STEPS * DeckDrift.STEP_DP, day.minOf { it.first })
        assertEquals(DeckDrift.Y_STEPS * DeckDrift.STEP_DP, day.maxOf { it.second })
        assertEquals(-DeckDrift.Y_STEPS * DeckDrift.STEP_DP, day.minOf { it.second })
    }

    @Test fun aRestingDeckMovesOnWholeSeconds() {
        assertEquals(1_000L, DeckRest.toSecond(1_790_000_000_000L)) // on the second: the next one, never at once
        assertEquals(1L, DeckRest.toSecond(1_790_000_000_999L))
        assertEquals(750L, DeckRest.toSecond(1_790_000_000_250L))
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
        // the same fall at any frame rate
        val slow = FloatArray(1) { 1f }.also { l -> repeat(10) { Equalizer.ease(l, 16f) { 0f } } }
        val fast = FloatArray(1) { 1f }.also { l -> repeat(20) { Equalizer.ease(l, 8f) { 0f } } }
        assertEquals(slow[0], fast[0], 0.001f)
        // a cap never lies under its band, and comes down
        val caps = floatArrayOf(1f); val speed = FloatArray(1); val band = floatArrayOf(0.3f)
        repeat(300) { Equalizer.caps(caps, speed, band, 16f); assertTrue(caps[0] >= band[0]) }
        assertEquals(0.3f, caps[0])
    }
}
