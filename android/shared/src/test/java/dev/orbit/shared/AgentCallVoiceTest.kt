// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import dev.orbit.shared.AgentCallVoice.Choice
import dev.orbit.shared.AgentCallVoice.Route
import dev.orbit.shared.AgentCallVoice.Voice
import dev.orbit.shared.AgentSpeech.Event
import dev.orbit.shared.AgentSpeech.Outcome
import dev.orbit.shared.AgentSpeech.Phase
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AgentCallVoiceTest {
    private val call = AgentCallBody("q1", agent = "Claude", title = "Deploy to **staging**?".replace("*", ""),
        body = "The tests pass. See https://example.com/x for `main`.\n\n```\nrm -rf build\n```\n\n- one\n- two", options = listOf("Yes", "No"),
        reason = "It blocks", command = "make deploy", summary = "s", branch = "b", fallback = "f")

    @Test fun readsTheQuestionAndItsAnswers() {
        val s = AgentCallVoice.script(call).joinToString(" ")
        assertEquals("Claude asks: Deploy to staging? The tests pass. See a link for main. The code is on the screen. one. two. " +
            "The command is on the screen. The answers are: Yes. No.", s)
    }

    @Test fun aLockedPhoneSaysOnlyWhatItShows() {
        val s = AgentCallVoice.script(AgentCalls.onLockScreen(call), more = true).joinToString(" ")
        assertEquals("Claude asks: Deploy to staging? Unlock the phone for the details. The answers are: Yes. No.", s)
    }

    @Test fun aLongQuestionIsCutAndInPieces() {
        val s = AgentCallVoice.script(call.copy(body = "This is one sentence of the details. ".repeat(80)))
        assertTrue(s.all { it.length <= AgentCallVoice.MAX_PIECE })
        assertTrue("The rest is on the screen." in s)
        assertTrue(s.sumOf { it.length } < 1000)
        assertTrue(AgentCallVoice.pieces("x".repeat(1000)).all { it.length <= AgentCallVoice.MAX_PIECE })
        assertEquals("x".repeat(1000), AgentCallVoice.pieces("x".repeat(1000)).joinToString(""))
    }

    @Test fun onlyAnOfflineVoiceReads() {
        val gb = Voice("gb", "en", "GB", 300)
        val us = Voice("us", "en", "US", 400)
        val online = Voice("us-net", "en", "US", 500, network = true)
        val missing = Voice("us-hd", "en", "US", 500, installed = false)
        val hi = Voice("hi", "hin", "IND", 300)
        fun pick(v: List<Voice>, text: String = "Deploy?", l: String = "en", c: String = "GB") = AgentCallVoice.choose(v, text, l, c)
        assertEquals(Choice.Use(gb), pick(listOf(online, us, gb)))
        assertEquals(Choice.Use(us), pick(listOf(online, missing, us, gb), c = "IN"))
        assertEquals(Choice.OnlineOnly, pick(listOf(online, missing)))
        assertEquals(Choice.None, pick(listOf(missing)))
        assertEquals(Choice.None, pick(emptyList()))
        // the phone's own language first, English when it has no voice; Hindi text only by a Hindi voice
        assertEquals(Choice.Use(us), pick(listOf(us, hi), l = "sv", c = "SE"))
        assertEquals(Choice.Use(hi), pick(listOf(us, hi), text = "क्या मैं deploy करूँ?"))
        assertEquals(Choice.None, pick(listOf(us), text = "क्या मैं करूँ?"))
    }

    @Test fun theSpeakerOnlyWhenAsked() {
        assertEquals(Route.Headset, AgentCallVoice.route(speaker = false, headset = true, earpiece = true))
        assertEquals(Route.Earpiece, AgentCallVoice.route(speaker = false, headset = false, earpiece = true))
        assertEquals(Route.Speaker, AgentCallVoice.route(speaker = true, headset = true, earpiece = true))
        assertNull(AgentCallVoice.route(speaker = false, headset = false, earpiece = false))
    }

    @Test fun aClearYesSend() {
        for (s in listOf("Yes, send.", "yes send it", "Yes. Send it!", "Yeah, send it", "हाँ, भेजो।", "Haan bhejo")) assertTrue(s, AgentCallVoice.saysSend(s))
        for (s in listOf("", "yes", "send", "no don't send", "yes send it to staging", "yes, but don't send it", "I said yes send", "okay")) assertFalse(s, AgentCallVoice.saysSend(s))
    }

    @Test fun approvingNeedsATap() {
        val q = AgentCallBody("q", title = "Which?", options = listOf("Yes", "No"))
        assertFalse(AgentCallVoice.tapOnly(q))
        assertTrue(AgentCallVoice.tapOnly(q.copy(approve = true)))
        assertTrue(AgentCallVoice.tapOnly(q.copy(command = "ls")))
        assertTrue(AgentCallVoice.tapOnly(q.copy(options = listOf("Allow", "Deny"))))
        assertTrue(AgentCallVoice.tapOnly(q.copy(options = listOf("Always allow", "No"))))
    }

    @Test fun yesSendCountsOnlyOnceAnAnswerWaits() {
        val o = listOf("Yes", "No")
        // no answer waiting: the words are an answer like any other
        assertEquals(Outcome.Text("yes, send"), AgentSpeech.heard("yes, send", o, true, "", awaiting = false, confirming = false))
        assertEquals(Outcome.Confirm(true, "yes, send"), AgentSpeech.heard("yes, send", o, true, "Yes", awaiting = true, confirming = false))
        assertEquals(Outcome.Pick("No", "no"), AgentSpeech.heard("no", o, true, "", awaiting = true, confirming = false))
        assertEquals(Outcome.Confirm(false, "no"), AgentSpeech.heard("no", o, true, "", awaiting = true, confirming = true))
        assertEquals(Outcome.Nothing, AgentSpeech.heard(" ", o, true, "", awaiting = true, confirming = true))
    }

    @Test fun listeningForYesSendEndsByItself() {
        val s = AgentSpeech.next(AgentSpeech.State(), Event.Start(1000, confirming = true))
        // silence: back to idle, nothing written down
        assertEquals(Phase.Recording, AgentSpeech.next(s, Event.Level(0.1f, 6900)).phase)
        assertEquals(Phase.Idle, AgentSpeech.next(s, Event.Level(0.1f, 7000)).phase)
        // said, then a pause
        val loud = AgentSpeech.next(s, Event.Level(0.8f, 2000))
        assertEquals(Phase.Recording, AgentSpeech.next(loud, Event.Level(0.1f, 3100)).phase)
        assertEquals(Phase.Writing, AgentSpeech.next(loud, Event.Level(0.1f, 3200)).phase)
        // an ordinary answer has no such limits
        val plain = AgentSpeech.next(AgentSpeech.State(), Event.Start(1000))
        assertEquals(Phase.Recording, AgentSpeech.next(plain, Event.Level(0.1f, 30_000)).phase)
    }
}
