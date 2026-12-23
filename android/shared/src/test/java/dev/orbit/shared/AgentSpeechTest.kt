// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import dev.orbit.shared.AgentSpeech.Event
import dev.orbit.shared.AgentSpeech.Outcome
import dev.orbit.shared.AgentSpeech.Phase
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertSame
import kotlin.test.assertTrue

class AgentSpeechTest {
    private val yesNo = listOf("Yes", "No")
    private val three = listOf("Deploy to staging", "Deploy to prod", "Wait")

    @Test fun limitsMatchThePc() {
        assertEquals(1_920_000, AgentSpeech.MAX_BYTES) // agent_speech.go agentSpeechMax
        assertEquals("audio/L16;rate=16000;channels=1", AgentSpeech.CONTENT_TYPE)
        val m = decodeJsonOrNull<AgentMsg>("""{"id":"q","kind":"question","state":"open","speech":true}""")!!
        assertTrue(m.speech)
        assertEquals(false, decodeJsonOrNull<AgentMsg>("""{"id":"q"}""")!!.speech)
    }

    @Test fun whoWritesItDown() {
        assertEquals(AgentSpeech.Via.Pc, AgentSpeech.via(pcSpeech = true, pcRefused = false, onDevice = true))
        assertEquals(AgentSpeech.Via.Pc, AgentSpeech.via(pcSpeech = true, pcRefused = false, onDevice = false))
        // the PC has no speech model, or answered 503: this phone's on-device recognizer
        assertEquals(AgentSpeech.Via.Phone, AgentSpeech.via(pcSpeech = false, pcRefused = false, onDevice = true))
        assertEquals(AgentSpeech.Via.Phone, AgentSpeech.via(pcSpeech = true, pcRefused = true, onDevice = true))
        // neither: no Speak button
        assertNull(AgentSpeech.via(pcSpeech = false, pcRefused = false, onDevice = false))
        assertNull(AgentSpeech.via(pcSpeech = true, pcRefused = true, onDevice = false))
    }

    @Test fun matchesAnOptionWithoutCaseOrPunctuation() {
        assertEquals("Yes", AgentSpeech.matchOption("yes", yesNo))
        assertEquals("Yes", AgentSpeech.matchOption("Yes.", yesNo))
        assertEquals("No", AgentSpeech.matchOption("  NO!  ", yesNo))
        assertEquals("Deploy to prod", AgentSpeech.matchOption("Deploy to prod.", three))
        assertEquals("Deploy to prod", AgentSpeech.matchOption("deploy, to prod", three))
    }

    @Test fun fillerAroundAnOptionDoesntCount() {
        assertEquals("Yes", AgentSpeech.matchOption("Yes please.", yesNo))
        assertEquals("Yes", AgentSpeech.matchOption("Um, yes.", yesNo))
        assertEquals("Yes", AgentSpeech.matchOption("Yeah.", yesNo))
        assertEquals("No", AgentSpeech.matchOption("No, thanks.", yesNo))
        assertEquals("No", AgentSpeech.matchOption("Nope", yesNo))
        assertEquals("Wait", AgentSpeech.matchOption("Let's wait.", three))
        assertEquals("Deploy to staging", AgentSpeech.matchOption("Okay, deploy to staging please", three))
        assertEquals("Deploy to prod", AgentSpeech.matchOption("I’d like deploy to prod", three))
    }

    @Test fun picksByPlace() {
        assertEquals("Deploy to prod", AgentSpeech.matchOption("option two", three))
        assertEquals("Deploy to prod", AgentSpeech.matchOption("Option 2.", three))
        assertEquals("Deploy to prod", AgentSpeech.matchOption("The second one.", three))
        assertEquals("Deploy to prod", AgentSpeech.matchOption("number two please", three))
        assertEquals("Deploy to staging", AgentSpeech.matchOption("First.", three))
        assertEquals("Wait", AgentSpeech.matchOption("the third", three))
        assertEquals("Wait", AgentSpeech.matchOption("The last one.", three))
        assertNull(AgentSpeech.matchOption("option four", three)) // there is no fourth
        // an answer that is a number is that number, not a place
        assertEquals("5", AgentSpeech.matchOption("five", listOf("3", "5")))
        assertEquals("3", AgentSpeech.matchOption("Option one", listOf("3", "5")))
    }

    @Test fun unsureIsNoMatch() {
        assertNull(AgentSpeech.matchOption("maybe later", yesNo))
        assertNull(AgentSpeech.matchOption("yes and no", yesNo))
        assertNull(AgentSpeech.matchOption("no, the first one", three))
        assertNull(AgentSpeech.matchOption("deploy", three)) // two answers start with it
        assertNull(AgentSpeech.matchOption("I think we should deploy to prod tomorrow", three))
        assertNull(AgentSpeech.matchOption("this one", three))
        assertNull(AgentSpeech.matchOption("yes", listOf("Yes, deploy", "No"))) // "yes" alone isn't that answer
        assertNull(AgentSpeech.matchOption("um", yesNo))
        assertNull(AgentSpeech.matchOption("", yesNo))
        assertNull(AgentSpeech.matchOption("yes", emptyList()))
    }

    @Test fun whatTheWordsBecome() {
        assertEquals(Outcome.Pick("Yes", "Yes please."), AgentSpeech.outcome(" Yes please. ", yesNo, allowText = false))
        assertEquals(Outcome.Pick("Yes", "yes"), AgentSpeech.outcome("yes", yesNo, allowText = true))
        // options only, none matched: said so, never typed as free text
        assertEquals(Outcome.NoMatch("Maybe later."), AgentSpeech.outcome("Maybe later.", yesNo, allowText = false))
        assertEquals("“Maybe later.” isn’t one of the answers: Yes, No.", AgentSpeech.noMatchText("Maybe later.", yesNo))
        // free text allowed (or no options): the answer field
        assertEquals(Outcome.Text("Maybe later."), AgentSpeech.outcome("Maybe later.", yesNo, allowText = true))
        assertEquals(Outcome.Text("Call it Orbithread."), AgentSpeech.outcome("Call it Orbithread.", emptyList(), allowText = false))
        assertEquals(Outcome.Nothing, AgentSpeech.outcome("   ", yesNo, allowText = true))
    }

    @Test fun recordWriteReady() {
        var s = AgentSpeech.State()
        s = AgentSpeech.next(s, Event.Start(1_000))
        assertEquals(Phase.Recording, s.phase)
        assertSame(s, AgentSpeech.next(s, Event.Start(1_500))) // a second tap while it runs starts nothing new
        s = AgentSpeech.next(s, Event.Level(0.5f, 8_400))
        assertEquals(7_400L, s.elapsedMs)
        assertEquals("0:07", AgentSpeech.clock(s.elapsedMs))
        assertEquals(0.5f, s.level)
        assertEquals(1f, AgentSpeech.next(s, Event.Level(3f, 8_500)).level)
        s = AgentSpeech.next(s, Event.Stop(9_000))
        assertEquals(Phase.Writing, s.phase)
        assertEquals(8_000L, s.elapsedMs)
        assertSame(s, AgentSpeech.next(s, Event.Level(0.9f, 9_500))) // writing: the level no longer moves
        val ready = AgentSpeech.next(s, Event.Heard(Outcome.Text("Ship it")))
        assertEquals(Phase.Ready, ready.phase)
        assertEquals(Outcome.Text("Ship it"), ready.outcome)
        // speaking again starts over
        assertEquals(Phase.Recording, AgentSpeech.next(ready, Event.Start(20_000)).phase)
    }

    @Test fun stopsByItselfAtAMinute() {
        val s = AgentSpeech.next(AgentSpeech.State(), Event.Start(0))
        assertEquals(Phase.Recording, AgentSpeech.next(s, Event.Level(0.2f, 59_999)).phase)
        val stopped = AgentSpeech.next(s, Event.Level(0.2f, 60_000))
        assertEquals(Phase.Writing, stopped.phase)
        assertEquals(60_000L, stopped.elapsedMs)
        assertEquals("1:00", AgentSpeech.clock(stopped.elapsedMs))
    }

    @Test fun cancelNothingAndErrors() {
        val rec = AgentSpeech.next(AgentSpeech.State(), Event.Start(0))
        assertEquals(AgentSpeech.State(), AgentSpeech.next(rec, Event.Cancel))
        val writing = AgentSpeech.next(rec, Event.Stop(2_000))
        assertEquals(AgentSpeech.State(), AgentSpeech.next(writing, Event.Cancel))
        // what arrives after a cancel is dropped
        assertEquals(AgentSpeech.State(), AgentSpeech.next(AgentSpeech.State(), Event.Heard(Outcome.Text("late"))))
        val nothing = AgentSpeech.next(writing, Event.Heard(Outcome.Nothing))
        assertEquals(Phase.Failed, nothing.phase)
        assertEquals(AgentSpeech.NOTHING, nothing.problem)
        val failed = AgentSpeech.next(rec, Event.Failed("The microphone isn’t free"))
        assertEquals("The microphone isn’t free", failed.problem)
        assertSame(failed, AgentSpeech.next(failed, Event.Failed("again")))
        assertEquals(Phase.Recording, AgentSpeech.next(failed, Event.Start(5_000)).phase)
        // the PC's answers
        assertEquals("Desk isn’t in reach", AgentSpeech.errorText(0, "", "Desk"))
        assertEquals("This question is closed", AgentSpeech.errorText(404, "this question is answered", "Desk"))
        assertEquals("That was longer than a minute", AgentSpeech.errorText(413, "at most 60 seconds", "Desk"))
        assertEquals(AgentSpeech.NOTHING, AgentSpeech.errorText(422, "nothing heard", "Desk"))
        assertEquals("Desk can’t write it down right now", AgentSpeech.errorText(503, "speech off", "Desk"))
    }

    @Test fun levelOfTheSound() {
        assertEquals(0f, AgentSpeech.level(ByteArray(3200)))
        assertEquals(0f, AgentSpeech.level(ByteArray(0)))
        val full = ByteArray(3200) { if (it % 2 == 0) 0xff.toByte() else 0x7f } // 32767: full scale
        assertTrue(AgentSpeech.level(full) > 0.99f)
        val quiet = ByteArray(3200) { if (it % 2 == 0) 33 else 0 } // ≈ -60 dBFS
        assertTrue(AgentSpeech.level(quiet) < 0.02f)
        val mid = ByteArray(3200) { if (it % 2 == 0) 0x00 else 0x04 } // 1024: ≈ -30 dBFS
        assertTrue(AgentSpeech.level(mid) in 0.45f..0.55f, "${AgentSpeech.level(mid)}")
        assertEquals(AgentSpeech.level(full, 2), AgentSpeech.level(full)) // only the bytes read count
    }
}
