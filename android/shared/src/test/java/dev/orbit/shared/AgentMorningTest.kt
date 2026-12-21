// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.time.Instant
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull

class AgentMorningTest {
    private val now = Instant.parse("2026-11-15T07:10:00Z")

    @Test fun decodesThePcsCard() {
        val b = decodeJsonOrNull<AgentMorningBody>(
            """{"pc":"pc-desk","pcName":"Desk","title":"Overnight: 1 waits for you, 1 finished","total":2,"until":"2026-11-15T22:00:00Z","lines":[
               {"kind":"waiting","id":"m1","agent":"Codex","title":"Deploy\n now?","at":"2026-11-15T02:00:00Z"},
               {"kind":"finished","session":"x:1","agent":"Claude Code","title":"","open":{"kind":"t3code"}}]}""",
        )!!
        assertEquals(listOf("Waits for you: Deploy now?", "Finished: Claude Code"), b.lines.map(AgentMorning::line))
        assertEquals(listOf("m1", ""), b.lines.map { it.id })
        assertNull(AgentMorning.more(b))
        assertEquals((14 * 60 + 50) * 60_000L, AgentMorning.stays(b, now))
    }

    @Test fun aCardThatCameTooLateOrSaysNothingDoesNotShow() {
        val b = AgentMorningBody("pc", "Desk", "Overnight: 1 finished", listOf(AgentMorningLine("finished", "m1")), 1, "2026-11-15T07:10:00Z")
        assertNull(AgentMorning.stays(b, now))
        assertNull(AgentMorning.stays(b.copy(until = null, lines = emptyList()), now))
        assertEquals(24 * 3_600_000L, AgentMorning.stays(b.copy(until = null), now))
        assertEquals(24 * 3_600_000L, AgentMorning.stays(b.copy(until = "2026-11-20T07:00:00Z"), now))
    }

    @Test fun saysHowManyAreLeftOut() {
        val lines = List(8) { AgentMorningLine("failed", "m$it", title = "t$it") }
        assertEquals("and 5 more", AgentMorning.more(AgentMorningBody(lines = lines, total = 11)))
        assertEquals("and 2 more", AgentMorning.more(AgentMorningBody(lines = lines)))
    }
}
