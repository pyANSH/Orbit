// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import dev.orbit.launcher.home.Glance
import dev.orbit.launcher.home.GlanceTap
import dev.orbit.launcher.home.OrbitLink
import dev.orbit.shared.Deck
import dev.orbit.shared.DeckAgent
import dev.orbit.shared.DeckDevices
import dev.orbit.shared.DeckMedia
import dev.orbit.shared.DeckSnapshot
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/** The one Orbit line under the clock. */
class GlanceTest {
    private val ok = DeckSnapshot(state = Deck.OK, devices = DeckDevices(2, 3, listOf("Desk PC")))
    private val song = DeckMedia("0123456789abcdef", device = "Desk PC", title = "Strobe", artist = "deadmau5", playing = true)
    private val ask = DeckAgent("fedcba9876543210", agent = "Claude", title = "Deploy to production?")
    private fun line(s: DeckSnapshot?, link: OrbitLink = OrbitLink.Ready) = Glance.line(link, s)

    @Test fun orbitCanBeOpenedWheneverItIsInstalled() {
        assertEquals(listOf(OrbitLink.Ready, OrbitLink.Old, OrbitLink.Stranger, OrbitLink.Newer), OrbitLink.entries.filter { it.installed })
    }

    @Test fun whatStandsInTheWayComesWithItsOneButton() {
        assertEquals(listOf("Orbithread isn't installed.", "Get Orbithread"), line(null, OrbitLink.Missing).let { listOf(it.text, it.button) })
        assertEquals(GlanceTap.GetOrbit, line(null, OrbitLink.Missing).tap)
        assertEquals("Open Orbithread", line(ok, OrbitLink.Old).button)
        assertEquals(GlanceTap.None, line(ok, OrbitLink.Stranger).tap)
        val unpaired = line(DeckSnapshot(state = Deck.UNPAIRED))
        assertEquals(listOf("Orbithread isn't set up.", "Open Orbithread"), listOf(unpaired.text, unpaired.button))
        assertEquals(GlanceTap.OpenOrbit, unpaired.tap)
        assertEquals("Orbithread is off.", line(DeckSnapshot(state = Deck.OFF, message = "Orbithread is off.")).text)
        assertEquals("Desk PC isn't in reach.", line(DeckSnapshot(state = Deck.UNREACHABLE, message = "Desk PC isn't in reach.")).text)
        assertEquals("", line(null, OrbitLink.Unknown).text) // not asked yet: say nothing rather than guess
    }

    @Test fun anAgentBeatsEverythingElse() {
        val s = ok.copy(agents = listOf(ask), agentsWaiting = 1, media = listOf(song))
        assertEquals("Claude asks: Deploy to production?", line(s).text)
        assertTrue(line(s).live)
        assertEquals(GlanceTap.OpenDeck, line(s).tap)
        assertEquals("3 agents need you.", line(s.copy(agentsWaiting = 3)).text)
        // the app lock keeps the question in Orbit, the line still says someone waits
        assertEquals("An agent needs you.", line(ok.copy(locked = true, agentsWaiting = 1)).text)
        assertEquals("An agent needs you.", line(ok.copy(agents = listOf(ask.copy(agent = "", title = "")), agentsWaiting = 1)).text)
        // even out of reach, a question known to be waiting is said first
        assertEquals("An agent needs you.", line(DeckSnapshot(state = Deck.UNREACHABLE, message = "x", agentsWaiting = 1)).text)
    }

    @Test fun thenWhatPlaysThenWhoIsOnline() {
        assertEquals("Strobe · deadmau5, on Desk PC", line(ok.copy(media = listOf(song))).text)
        assertEquals("Spotify, on Desk PC", line(ok.copy(media = listOf(song.copy(title = "", artist = "", app = "Spotify")))).text)
        // paused music isn't news
        val paused = line(ok.copy(media = listOf(song.copy(playing = false))))
        assertEquals("Desk PC is online.", paused.text)
        assertFalse(paused.live)
        assertEquals("Desk PC and Laptop are online.", line(ok.copy(devices = DeckDevices(3, 3, listOf("Desk PC", "Laptop")))).text)
        assertEquals("Desk PC, Laptop and 2 more are online.", line(ok.copy(devices = DeckDevices(5, 5, listOf("Desk PC", "Laptop", "Tablet", "TV")))).text)
        assertEquals("Nothing else is online.", line(ok.copy(devices = DeckDevices(1, 3))).text)
    }
}
