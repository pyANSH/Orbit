// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** PROTOCOL 62: a coding agent's session on the phone. */
class AgentSessionsTest {
    @Test fun view() {
        val v = decodeJsonOrNull<SessionView>(
            """{"session":{"id":"orbit-mcp:a","agent":"Claude Code","state":"working","updated":"2026-12-01T10:00:00Z","since":"x","steps":[{"at":"","kind":"tool","tool":"Bash","text":"ls"}]},
               "ended":false,"content":true,"new":1,"items":[{"id":"1","kind":"diff","title":"a.kt","text":"@@ -1 +1 @@\n-a\n+b","added":1,"removed":1},{"id":"2","kind":"output","title":"env","hidden":"secret"}],
               "prompts":[{"id":"p","text":"hi","by":"Pixel","state":"sent","how":"live"}],"talk":{"can":true,"how":"live"}}""",
        )!!
        assertTrue(v.talk.can)
        assertEquals("Bash", v.session.steps.single().tool)
        assertEquals("Not shown: this looks like it holds a secret.", AgentSessions.hiddenText(v.items[1]))
        // an answer without "talk" never lets the phone write
        assertFalse(decodeJsonOrNull<SessionView>("""{"session":{"id":"x"},"items":null,"prompts":null}""")!!.talk.can)
    }

    @Test fun merged() {
        fun s(id: String, state: String, at: String) = AgentSession(id, "Claude Code", state = state, updated = at)
        val list = AgentSessions.merge(mapOf(
            "pc1" to ("Desk" to AgentSessionList(listOf(s("a", "working", "2026-12-01T10:00:00Z"), s("b", "needs", "2026-12-01T09:00:00Z")), listOf(s("c", "done", "2026-12-01T11:00:00Z")))),
            "pc2" to ("Laptop" to AgentSessionList(listOf(s("a", "working", "2026-12-01T10:30:00Z")))),
        ))
        assertEquals(listOf("pc1/b", "pc2/a", "pc1/a", "pc1/c"), list.map { it.key })
        assertEquals("Ended", AgentSessions.stateLabel(list.last().session).first)
    }

    @Test fun whereAMessageIs() {
        fun p(state: String, how: String = "live", running: Boolean = false) = SessionPrompt("p", state = state, how = how, running = running)
        assertEquals("Waiting", AgentSessions.promptLabel(p("waiting")).first)
        assertEquals("Handed over, not confirmed yet", AgentSessions.promptLabel(p("sent")).first)
        assertEquals("Delivered", AgentSessions.promptLabel(p("delivered")).first)
        assertEquals(AgentSessions.Tone.Bad, AgentSessions.promptLabel(p("failed")).second)
        assertEquals("Take back", AgentSessions.stopLabel(p("waiting")))
        assertEquals("Stop", AgentSessions.stopLabel(p("delivered", "resume", true)))
        assertNull(AgentSessions.stopLabel(p("delivered")))
    }

    @Test fun filesByLastChange() {
        fun d(id: String, f: String, add: Int) = SessionItem(id, kind = "diff", title = f, added = add)
        val items = listOf(d("1", "a", 1), d("2", "b", 2), SessionItem("3", kind = "output"), d("4", "a", 3), SessionItem("5", kind = "reply"))
        assertEquals(listOf("a" to 4, "b" to 2), AgentSessions.files(items).map { it.file to it.added })
        assertEquals(listOf("5", "3"), AgentSessions.talk(items).map { it.id })
    }

    @Test fun lengthIsInCharacters() {
        assertEquals("Write a message first", AgentSessions.problem("  \n"))
        assertNull(AgentSessions.problem("😀".repeat(AgentSessions.MAX_PROMPT)))
        assertEquals("1 characters too long", AgentSessions.problem("a".repeat(AgentSessions.MAX_PROMPT + 1)))
    }

    @Test fun refusals() {
        assertTrue("Paired devices" in AgentSessions.errorText(403, "this phone isn't allowed to write to AI agents on Desk", "Desk"))
        assertTrue("Update Orbithread" in AgentSessions.errorText(404, "not found", "Desk"))
        assertEquals("That session isn't there any more", AgentSessions.errorText(404, "that session isn't there any more", "Desk"))
    }
}
