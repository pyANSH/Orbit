// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import dev.orbit.shared.LiveCalls.Effect
import dev.orbit.shared.LiveCalls.Event
import dev.orbit.shared.LiveCalls.NoVoice
import dev.orbit.shared.LiveCalls.Phase
import dev.orbit.shared.LiveCalls.Silence
import dev.orbit.shared.LiveCalls.State
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class LiveCallTest {
    private val me = "phone-1"

    private fun line(seq: Int, from: String = LiveLine.AGENT, text: String = "l$seq", options: List<String> = emptyList()) = LiveLine(seq, from, text, options)
    private fun view(rev: Int, vararg lines: LiveLine, state: String = LiveCallView.LIVE, voiceBy: String = "", last: Int = lines.lastOrNull()?.seq ?: 0) =
        LiveCallView("c1", "Claude", "Deploy", state = state, voiceBy = voiceBy, rev = rev, first = lines.firstOrNull()?.seq ?: 0, last = last, lines = lines.toList())

    /** Runs the events one after another: the state they lead to, and everything they asked for. */
    private fun run(vararg events: Event, from: State = State()): Pair<State, List<Effect>> {
        var s = from
        val all = mutableListOf<Effect>()
        for (e in events) LiveCalls.next(s, e).let { s = it.state; all += it.effects }
        return s to all
    }

    private val ring = Event.Ring(Silence.Loud)
    private val answered = arrayOf(ring, Event.Join(true), Event.Joined(view(2, voiceBy = me), me))

    // ---- what the PC sends ----

    @Test fun readsTheViewAndSurvivesMissingFields() {
        val v = decodeJsonOrNull<LiveCallView>(
            """{"id":"c1","agent":"Claude","topic":"T","state":"live","quiet":false,"voiceBy":"p","rev":4,"first":1,"last":2,
              |"lines":[{"seq":1,"from":"agent","text":"Hi","options":["Yes","No"],"at":"2027-01-02T10:00:00Z"},{"seq":2,"from":"user","text":"Yes","spoken":true,"heard":true,"by":"Pixel"}],
              |"doing":{"state":"working","tool":"Bash","text":"go test"},"pending":{"id":"m9","title":"Run rm?"},"speech":true,"msg":"m1","new":1}""".trimMargin())!!
        assertTrue(v.lines[0].agent)
        assertTrue(v.lines[1].heard && v.lines[1].spoken)
        assertEquals("m9", v.pending?.id)
        assertEquals("Bash: go test", LiveCalls.doingText(v.doing))
        val bare = decodeJsonOrNull<LiveCallView>("""{"id":"c1","lines":null,"doing":null}""")!!
        assertEquals(emptyList<LiveLine>(), bare.lines)
        assertNull(bare.doing)
        assertNull(decodeJsonOrNull<LiveCallOpen>("""{"call":null}""")!!.call)
    }

    @Test fun theOpeningIsMarkedAsALiveCall() {
        val body = decodeJsonOrNull<AgentCallBody>("""{"id":"m1","title":"Hi","priority":true,"alarm":true,"live":{"id":"c1","topic":"T","quiet":true}}""")!!
        assertEquals(LiveCallRef("c1", "T", true), body.live)
        assertFalse("a live call is never a priority call", body.breaksThrough)
        assertEquals("c1", body.question().live)
        assertNull(decodeJsonOrNull<AgentCallBody>("""{"id":"m1"}""")!!.live)
        assertEquals("", decodeJsonOrNull<AgentMsg>("""{"id":"m1"}""")!!.live)
        assertEquals("c1", decodeJsonOrNull<AgentMsg>("""{"id":"m1","live":"c1"}""")!!.live)
        assertTrue("liveCalls\":true" in encodeJson(Report("p", "P", liveCalls = true)))
        assertFalse("liveCalls" in encodeJson(Report("p", "P")))
    }

    @Test fun mergesByNumberAndIgnoresOlderViews() {
        val a = LiveCalls.merge(null, view(3, line(1), line(2)))
        val b = LiveCalls.merge(a, view(5, line(2, text = "changed"), line(3)))
        assertEquals(listOf(1, 2, 3), b.lines.map { it.seq })
        assertEquals("changed", b.lines[1].text)
        assertEquals(1, b.first)
        assertEquals(b, LiveCalls.merge(b, view(4, line(1, text = "old"))))
        assertEquals("another call replaces it", "c2", LiveCalls.merge(b, view(1).copy(id = "c2")).id)
    }

    @Test fun noticesMissingLines() {
        val a = LiveCalls.merge(null, view(1, line(1), line(2)))
        assertFalse(LiveCalls.gap(a))
        assertFalse(LiveCalls.gap(view(1)))
        assertFalse("the PC dropped the oldest", LiveCalls.gap(view(1, line(7), line(8))))
        assertTrue(LiveCalls.gap(LiveCalls.merge(a, view(9, line(5), line(6)))))
        assertTrue(LiveCalls.gap(view(1, line(1), last = 4)))
    }

    @Test fun onlyTheNewestAgentLineOffersAnswers() {
        val q = line(1, options = listOf("Yes", "No"))
        assertEquals(listOf("Yes", "No"), LiveCalls.options(view(1, q)))
        assertEquals(emptyList<String>(), LiveCalls.options(view(2, q, line(2, LiveLine.USER))))
        assertEquals(emptyList<String>(), LiveCalls.options(view(2, q, line(2))))
        assertEquals(emptyList<String>(), LiveCalls.options(view(2, q, state = LiveCallView.ENDED)))
        assertEquals(emptyList<String>(), LiveCalls.options(null))
    }

    // ---- quiet phones ----

    @Test fun onlyANormalRingerRingsAndTalks() {
        assertEquals(Silence.Loud, LiveCalls.silence(RingerMode.Normal, false))
        assertEquals(Silence.Silent, LiveCalls.silence(RingerMode.Silent, false))
        assertEquals(Silence.Vibrate, LiveCalls.silence(RingerMode.Vibrate, false))
        for (r in RingerMode.entries) assertEquals(Silence.Dnd, LiveCalls.silence(r, true))
        for (s in listOf(Silence.Silent, Silence.Vibrate, Silence.Dnd)) {
            val (st, fx) = run(Event.Ring(s))
            assertEquals(Phase.Invited, st.phase)
            assertEquals(listOf(Effect.StopRing, Effect.Invite, Effect.Tell("text", if (s == Silence.Dnd) "dnd" else "silent")), fx)
        }
    }

    @Test fun aQuietInviteDoesNotRing() {
        val (s, fx) = run(Event.Ring(Silence.Loud, quiet = true))
        assertEquals(Phase.Invited, s.phase)
        assertEquals(listOf<Effect>(Effect.Invite), fx)
    }

    @Test fun answeringOnASilentPhoneIsText() {
        val (s, fx) = run(Event.Ring(Silence.Dnd), Event.Join(true))
        assertEquals(Phase.Text, s.phase)
        assertEquals(Silence.Dnd.text, s.notice)
        assertTrue(Effect.Join("text") in fx)
        assertFalse(Effect.StartVoice in fx)
    }

    @Test fun silenceWhileItRingsStopsTheRing() {
        val (s, fx) = run(ring, Event.Quiet(Silence.Silent))
        assertEquals(Phase.Invited, s.phase)
        assertEquals(listOf(Effect.StopRing, Effect.Invite, Effect.Tell("text", "silent")), fx)
    }

    @Test fun silenceDuringTheCallIsTextAtOnceAndVoiceNeedsATap() {
        val (s, fx) = run(*answered, Event.Quiet(Silence.Dnd))
        assertEquals(Phase.Text, s.phase)
        assertEquals("Now text: Do Not Disturb is on.", s.notice)
        assertEquals(listOf(Effect.StopVoice, Effect.Tell("text", "dnd")), fx.takeLast(2))
        // a tap while it is still quiet does nothing but say why
        val (still, none) = run(Event.TapVoice, from = s)
        assertEquals(Phase.Text, still.phase)
        assertEquals(LiveCalls.CANT_TALK, still.notice)
        assertEquals(emptyList<Effect>(), none)
        // loud again: still text until tapped
        val (loud, quietly) = run(Event.Quiet(Silence.Loud), from = s)
        assertEquals(Phase.Text, loud.phase)
        assertTrue(loud.canTalk)
        assertEquals(LiveCalls.QUIET_OVER, loud.notice)
        assertEquals(emptyList<Effect>(), quietly)
        val (voice, again) = run(Event.TapVoice, from = loud)
        assertEquals(Phase.Voice, voice.phase)
        assertEquals(listOf(Effect.StartVoice, Effect.Tell("voice")), again)
    }

    // ---- answering ----

    @Test fun answeringStartsTheVoice() {
        val (s, fx) = run(*answered)
        assertEquals(State(Phase.Voice, settled = true, joined = true), s)
        assertEquals(listOf(Effect.StopRing, Effect.StartVoice, Effect.Join("voice")), fx)
    }

    @Test fun textInsteadNeverTouchesTheMicrophone() {
        val (s, fx) = run(ring, Event.Join(false), Event.Joined(view(2), me))
        assertEquals(Phase.Text, s.phase)
        assertNull(s.notice)
        assertEquals(listOf(Effect.StopRing, Effect.Join("text")), fx)
    }

    @Test fun answeringWithoutAMicrophoneIsText() {
        val (s, fx) = run(ring, Event.Join(true, NoVoice.Permission))
        assertEquals(Phase.Text, s.phase)
        assertEquals(NoVoice.Permission.text, s.notice)
        assertEquals(listOf(Effect.StopRing, Effect.Join("text")), fx)
    }

    @Test fun readsWhatTheUserHasNotAnswered() {
        assertEquals(0, LiveCalls.readAfter(view(1, line(1))))
        assertEquals(2, LiveCalls.readAfter(view(1, line(1), line(2, LiveLine.USER), line(3), line(4))))
        assertEquals("not a whole story", 2, LiveCalls.readAfter(view(1, line(1), line(2), line(3), line(4), line(5))))
        assertEquals(2, LiveCalls.readAfter(view(1, line(1), line(2, LiveLine.USER))))
        assertEquals(0, LiveCalls.readAfter(view(1)))
    }

    @Test fun anUnreachablePcCanBeAnsweredAgain() {
        val (s, _) = run(ring, Event.Join(true), Event.JoinFailed("Desk PC isn't in reach"))
        assertEquals(Phase.Invited, s.phase)
        assertFalse(s.joined)
        assertEquals(Phase.Voice, run(Event.Join(true), from = s).first.phase)
    }

    @Test fun anOlderViewDoesNotTakeTheVoiceAway() {
        val (s, _) = run(ring, Event.Join(true), Event.View(view(1, voiceBy = ""), me), Event.View(view(1, voiceBy = "tablet"), me))
        assertEquals(Phase.Voice, s.phase)
    }

    @Test fun thePcMayRefuseTheVoice() {
        assertEquals(NoVoice.QuietHours.text, run(ring, Event.Join(true), Event.Joined(view(2).copy(quiet = true), me)).first.notice)
        assertEquals(NoVoice.Refused.text, run(ring, Event.Join(true), Event.Joined(view(2), me)).first.notice)
    }

    @Test fun quietHoursOnThePcAreTextOnly() {
        val quiet = view(1).copy(quiet = true, quietHours = true)
        // Invited by the push, or found out from the call: Talk is not offered, and answering writes.
        for (first in listOf<Event>(Event.Ring(Silence.Loud, quiet = true), Event.View(quiet, me))) {
            val (invited, _) = run(first)
            assertTrue(invited.quietHours)
            assertFalse(invited.canTalk)
            val (s, effects) = run(Event.Join(true), from = invited)
            assertEquals(Phase.Text, s.phase)
            assertEquals(NoVoice.QuietHours.text, s.notice)
            assertEquals(listOf(Effect.StopRing, Effect.Join(LiveCalls.TEXT)), effects)
            val (tapped, none) = run(Event.TapVoice, from = s)
            assertEquals(Phase.Text, tapped.phase)
            assertEquals(NoVoice.QuietHours.text, tapped.notice)
            assertTrue(none.isEmpty())
            // They end: the notice goes and the voice is back by a tap.
            val (later, _) = run(Event.View(view(2).copy(quiet = true), me), from = tapped)
            assertTrue(later.canTalk)
            assertNull(later.notice)
            assertEquals(Phase.Voice, run(Event.TapVoice, from = later).first.phase)
        }
        // Quiet only because another phone is silent: this one may talk.
        assertTrue(run(Event.View(view(1).copy(quiet = true), me)).first.canTalk)
        // The PC's answer says so when the phone didn't know yet.
        val (s, _) = run(ring, Event.Join(true), Event.Joined(view(2).copy(quietHours = true), me))
        assertEquals(Phase.Text, s.phase)
        assertEquals(NoVoice.QuietHours.text, s.notice)
        assertFalse(s.canTalk)
    }

    @Test fun quietHoursBeginDuringTheCall() {
        val (s, fx) = run(*answered, Event.View(view(3).copy(quiet = true, quietHours = true), me))
        assertEquals(Phase.Text, s.phase)
        assertEquals(NoVoice.QuietHours.text, s.notice)
        assertEquals(Effect.StopVoice, fx.last())
        // or during a phone call in the middle of it: the voice doesn't come back after that
        val (t, back) = run(*answered, Event.PhoneCall(true), Event.View(view(3).copy(quiet = true, quietHours = true), me), Event.PhoneCall(false))
        assertEquals(Phase.Text, t.phase)
        assertEquals(NoVoice.QuietHours.text, t.notice)
        assertEquals(Effect.StopVoice, back.last())
        assertFalse(Effect.ResumeVoice in back)
    }

    @Test fun anotherDeviceTakesTheVoice() {
        val (s, fx) = run(*answered, Event.View(view(3, voiceBy = "tablet").copy(voiceName = "Tablet"), me))
        assertEquals(Phase.Text, s.phase)
        assertEquals("Now text: the voice is on Tablet.", s.notice)
        assertEquals("the other device has it: nothing to tell", Effect.StopVoice, fx.last())
    }

    // ---- interruptions ----

    @Test fun aPhoneCallPausesAndTheVoiceComesBack() {
        val (p, fx) = run(*answered, Event.PhoneCall(true), Event.View(view(3), me))
        assertEquals(Phase.Paused, p.phase)
        assertEquals(listOf(Effect.HoldVoice, Effect.Tell("text", "phone")), fx.takeLast(2))
        val (v, back) = run(Event.PhoneCall(false), from = p)
        assertEquals(Phase.Voice, v.phase)
        assertNull(v.notice)
        assertEquals(listOf(Effect.ResumeVoice, Effect.Tell("voice")), back)
        // it may turn silent, or the voice may move, while it is paused
        assertEquals(Phase.Text, run(Event.Quiet(Silence.Silent), from = p).first.phase)
        assertEquals(Phase.Text, run(Event.View(view(4, voiceBy = "tablet"), me), from = p).first.phase)
        assertEquals(Phase.Text, run(ring, Event.Join(false), Event.PhoneCall(true)).first.phase)
    }

    @Test fun whatCountsAsAPhoneCall() {
        assertTrue(LiveCalls.phoneBusy(inCall = true, lost = false, lostShort = false, otherVoice = false))
        assertTrue(LiveCalls.phoneBusy(inCall = false, lost = true, lostShort = false, otherVoice = false))
        assertTrue(LiveCalls.phoneBusy(inCall = false, lost = false, lostShort = true, otherVoice = true))
        assertFalse("the recognizer takes the sound for a moment", LiveCalls.phoneBusy(inCall = false, lost = false, lostShort = true, otherVoice = false))
    }

    @Test fun noMicrophoneIsTextWithTheReason() {
        for (why in NoVoice.entries) {
            val (s, fx) = run(*answered, Event.CantTalk(why))
            assertEquals(Phase.Text, s.phase)
            assertEquals(why.text, s.notice)
            assertEquals(listOf(Effect.StopVoice, Effect.Tell("text")), fx.takeLast(2))
        }
    }

    // ---- the end ----

    @Test fun onlyTheViewEndsACallThatIsOn() {
        assertEquals(Phase.Voice, run(*answered, Event.RingOver).first.phase)
        assertEquals("picked up elsewhere: it can still be joined", Phase.Invited, run(ring, Event.RingOver).first.phase)
        val (s, fx) = run(*answered, Event.View(view(9, state = LiveCallView.ENDED).copy(endReason = "agent"), me))
        assertEquals(Phase.Ended, s.phase)
        assertEquals("Claude ended the call", LiveCalls.endText(s.end, "Claude"))
        assertTrue(Effect.StopVoice in fx)
        assertFalse("it is over already", Effect.End in fx)
    }

    @Test fun hangingUpTellsThePcOnce() {
        val (s, fx) = run(*answered, Event.HangUp, Event.HangUp)
        assertEquals("user", s.end)
        assertEquals(1, fx.count { it == Effect.End })
        assertEquals(listOf(Effect.StopRing, Effect.StopVoice, Effect.End), run(ring, Event.HangUp).second)
        for (e in listOf(Event.TapVoice, Event.Join(true), Event.PhoneCall(true), Event.Quiet(Silence.Dnd), ring)) assertEquals(Phase.Ended, run(e, from = s).first.phase)
        assertEquals("lost", run(*answered, Event.Gone).first.end)
    }

    @Test fun ringingAgainDoesNotDisturbACallThatIsOn() {
        assertEquals(Phase.Voice, run(*answered, Event.Ring(Silence.Dnd)).first.phase)
    }

    // ---- what is said for a line ----

    @Test fun saysALineAndItsAnswers() {
        assertEquals(listOf("Shall I deploy?", "You can say: Yes, Not now."), AgentCallVoice.line("Shall I **deploy**?", listOf("Yes", "Not now")))
        assertEquals(listOf("Deploy now, yes or no?"), AgentCallVoice.line("Deploy now, yes or no?", listOf("Yes", "No")))
        assertEquals(listOf("The code is on the screen."), AgentCallVoice.line("```\nrm -rf x\n```"))
        assertEquals(emptyList<String>(), AgentCallVoice.line("  "))
    }

    @Test fun everyEndHasWords() {
        for (r in listOf("user", "agent", "missed", "expired", "gone", "lost", "off", "", "new")) assertTrue(LiveCalls.endText(r, "").isNotBlank())
        assertNotNull(LiveCalls.doingText(LiveDoing("working")))
        assertNull(LiveCalls.doingText(null))
        assertEquals("An agent wants to talk", LiveCalls.wantsToTalk(""))
    }
}
