// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import dev.orbit.launcher.home.Agents
import dev.orbit.launcher.home.AgentsTap
import dev.orbit.launcher.home.Glance
import dev.orbit.launcher.home.GlanceNumbers
import dev.orbit.launcher.home.OrbitLink
import dev.orbit.shared.Deck
import dev.orbit.shared.DeckAgent
import dev.orbit.shared.DeckDevices
import dev.orbit.shared.DeckGlance
import dev.orbit.shared.DeckMedia
import dev.orbit.shared.DeckNeed
import dev.orbit.shared.DeckReport
import dev.orbit.shared.DeckSnapshot
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull

/** Home's agents line, "Needs you", its Orbit line and the glance page's numbers. */
class AgentsLineTest {
    private val ok = DeckSnapshot(state = Deck.OK, devices = DeckDevices(2, 3, listOf("Desk PC")))
    private val ask = DeckAgent("fedcba9876543210", agent = "Claude", title = "Deploy?")
    private val report = DeckReport("0123456789abcdef", agent = "Codex", title = "Tests pass")

    @Test fun quietWhenNothingHappens() {
        assertNull(Agents.line(OrbitLink.Ready, ok))
        assertNull(Agents.line(OrbitLink.Missing, ok.copy(working = listOf("Desk PC"))))
        assertNull(Agents.line(OrbitLink.Ready, null))
        assertNull(Agents.line(OrbitLink.Ready, DeckSnapshot(state = Deck.OFF, working = listOf("Desk PC"))))
    }

    @Test fun whereAgentsWork() {
        assertEquals("Agents at work on Desk PC", Agents.line(OrbitLink.Ready, ok.copy(working = listOf("Desk PC")))?.working)
        assertEquals("Agents at work on Desk PC and Laptop", Agents.line(OrbitLink.Ready, ok.copy(working = listOf("Desk PC", "Laptop")))?.working)
        assertEquals("Agents at work on 3 PCs", Agents.line(OrbitLink.Ready, ok.copy(working = listOf("a", "b", "c")))?.working)
        assertNull(Agents.line(OrbitLink.Ready, ok.copy(working = listOf("Desk PC")))?.highlight)
    }

    @Test fun aQuestionBeatsAReport() {
        val l = Agents.line(OrbitLink.Ready, ok.copy(agents = listOf(ask), agentsWaiting = 1, reports = listOf(report), reportsUnread = 1))!!
        assertEquals("Claude asks: Deploy?", l.highlight)
        assertEquals(AgentsTap.Open(ask.id), l.tap)
        assertEquals(AgentsTap.Deck, Agents.line(OrbitLink.Ready, ok.copy(agents = listOf(ask), agentsWaiting = 2))!!.tap)
        assertEquals("2 questions waiting", Agents.line(OrbitLink.Ready, ok.copy(agents = listOf(ask), agentsWaiting = 2))!!.highlight)
        // locked: counted, not shown, opens in Orbit
        val locked = Agents.line(OrbitLink.Ready, ok.copy(locked = true, agentsWaiting = 1))!!
        assertEquals("A question is waiting", locked.highlight)
        assertEquals(AgentsTap.Orbit, locked.tap)
    }

    @Test fun aNewReport() {
        val l = Agents.line(OrbitLink.Ready, ok.copy(reports = listOf(report), reportsUnread = 1, working = listOf("Desk PC")))!!
        assertEquals("New report: Tests pass", l.highlight)
        assertEquals(AgentsTap.Open(report.id), l.tap)
        assertEquals("New report: Tests pass. Agents at work on Desk PC", l.description)
        assertEquals("3 new reports", Agents.line(OrbitLink.Ready, ok.copy(reports = listOf(report), reportsUnread = 3))!!.highlight)
    }

    @Test fun needsYouHoldsQuestionsOrbitsNeedsAndNotifiedApps() {
        assertNull(Agents.needs(OrbitLink.Ready, ok, emptyList()))
        val n = Agents.needs(OrbitLink.Ready, ok.copy(agents = listOf(ask, ask.copy(id = "1111111111111111"), ask.copy(id = "2222222222222222")), agentsWaiting = 4,
            needs = listOf(DeckNeed("battery", "Buds is at 9%"))), listOf("a", "b", "c", "d", "e", "f"))!!
        assertEquals(2, n.questions.size)
        assertEquals(2, n.more)
        assertEquals(listOf("Buds is at 9%"), n.needs)
        assertEquals(Agents.MAX_NOTIFIED, n.apps.size)
        // without Orbit, only the notifications
        val apps = Agents.needs(OrbitLink.Missing, null, listOf("a"))!!
        assertEquals(listOf("a"), apps.apps)
        assertEquals(0, apps.more)
    }

    @Test fun homesOrbitLineSaysOnlyWhatStandsInTheWayOrPlays() {
        assertEquals("", Glance.home(OrbitLink.Ready, ok).text) // no more "N are online" on home
        assertEquals("", Glance.home(OrbitLink.Ready, ok.copy(agentsWaiting = 2)).text) // the agents line says it
        assertEquals("Strobe, on Desk PC", Glance.home(OrbitLink.Ready, ok.copy(media = listOf(DeckMedia("0123456789abcdef", device = "Desk PC", title = "Strobe", playing = true)))).text)
        assertEquals("Orbithread isn't installed.", Glance.home(OrbitLink.Missing, null).text)
        assertEquals("Orbithread is off.", Glance.home(OrbitLink.Ready, DeckSnapshot(state = Deck.OFF, message = "Orbithread is off.")).text)
        assertEquals("Desk PC isn't in reach.", Glance.home(OrbitLink.Ready, DeckSnapshot(state = Deck.UNREACHABLE, message = "Desk PC isn't in reach.", agentsWaiting = 1)).text)
    }

    @Test fun glanceNumbersComeFromOrbitOrFromTheSnapshot() {
        val g = DeckGlance(online = 3, total = 4, lowestName = "Buds", lowestLevel = 12, needs = 2, unread = 5)
        val tiles = GlanceNumbers.tiles(GlanceNumbers.of(ok.copy(glance = g)))
        assertEquals(listOf("3/4", "12%", "2", "5"), tiles.map { it.value })
        assertEquals(listOf(false, true, true, false), tiles.map { it.warn })
        assertEquals("Buds", tiles[1].caption)
        // an older Orbit: what the snapshot tells
        val old = GlanceNumbers.of(ok.copy(agentsWaiting = 1, needs = listOf(DeckNeed("left", "x")), reportsUnread = 2))
        assertEquals(DeckGlance(online = 2, total = 3, needs = 2, unread = 2), old)
        assertEquals("–", GlanceNumbers.tiles(old)[1].value)
    }
}
