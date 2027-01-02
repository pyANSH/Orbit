// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.math.PI
import kotlin.math.sin
import kotlin.random.Random

class LiveCallHearingTest {
    // ---- the phone's own voice ----

    /** The voice says [said] from 10 s on, for [ms]; the microphone heard [heard] in an utterance from [since] until [now]. */
    private class Case(
        val name: String, val said: String, val heard: String, val want: String, val since: Long = 10_200, val now: Long = 20_000, val ms: Long = 5_000, val stopped: Long? = null,
    )

    private val tests = "I will run the tests now and then deploy the website to staging"
    private val question = "The tests pass. Say yes to deploy the website or tell me what to change first"
    private val hindi = "मैं अब वेबसाइट को सर्वर पर डाल रहा हूँ और फिर जाँच करूँगा"

    private val cases = listOf(
        // all of it is the voice
        Case("the same words", tests, tests, ""),
        Case("case and punctuation", tests, "I will run the tests, now. And then Deploy the Website to staging!", ""),
        Case("only the start, a partial result", tests, "I will run", "", now = 11_500),
        Case("the middle", tests, "the tests now and then", ""),
        Case("misheard words", tests, "I will run the test now and den deployed the web site to staging", ""),
        Case("a missing word", tests, "I will run tests now and deploy the website to staging", ""),
        Case("accents", "El código está listo para la revisión", "el codigo esta listo para la revision", ""),
        Case("numbers as digits", "There are three failing tests and two warnings", "there are 3 failing tests and 2 warnings", ""),
        Case("contractions", "I'll start the build, it's quick", "ill start the build its quick", ""),
        Case("Devanagari", hindi, hindi, ""),
        Case("Devanagari, nasal and nukta written differently", "वह फ़ाइल वहाँ नहीं है", "वह फाइल वहां नहीं है", ""),
        Case("one word of it", tests, "tests", ""),
        Case("two words of it", tests, "the website", ""),
        // the user's words with an echo
        Case("words after the echo", tests, "I will run the tests now please stop that first", "please stop that first"),
        Case("words before the echo", "the website to staging and the database as well", "hold on a moment the website to staging and", "hold on a moment"),
        Case("words in the middle", tests, "I will run the tests no wait do it later now and then deploy the website", "no wait do it later"),
        Case("an order over the voice replaces a word", tests, "I will run the stop now and then deploy", "stop"),
        Case("keeps the user's spelling", tests, "I will run the tests now, Actually use Node 22.", "Actually use Node 22."),
        Case("Devanagari after the echo", hindi, "मैं अब वेबसाइट को सर्वर पर रुको पहले मुझे दिखाओ", "रुको पहले मुझे दिखाओ"),
        // the user only
        Case("other words", tests, "what about the login page", "what about the login page"),
        Case("stop", tests, "stop", "stop"),
        Case("yes, which the voice doesn't say", tests, "yes", "yes"),
        Case("yes long after the voice said it", question, "yes", "yes", since = 13_500, now = 14_200),
        Case("yes before the voice says it", "We can wait for the review or go on right away, just say yes", "yes", "yes", since = 10_300, now = 11_500),
        Case("yes, heard without the words around it", question, "yes", "yes", since = 10_050, now = 14_500),
        Case("no, in Hindi", hindi, "नहीं", "नहीं"),
        Case("common words in another order", tests, "then change the color of the button to green", "then change the color of the button to green"),
        // yes exactly when the voice says it can't be told apart
        Case("the voice's own yes", question, "say yes", "", since = 10_300, now = 11_800),
        // after the voice
        Case("an answer with the question's last word", "Shall I deploy it, yes or no?", "no", "no", since = 15_500, now = 16_000),
        Case("an answer with the question's words", "Shall I run the tests first or deploy?", "run the tests first", "run the tests first", since = 15_600, now = 17_000),
        Case("an echo that comes late", tests, "the website to staging", "", since = 15_200, now = 16_300),
        Case("the user right after the voice", tests, "go ahead and do that", "go ahead and do that", since = 15_200, now = 16_300),
        Case("much later the same words are the user's", tests, tests, tests, since = 19_000, now = 24_000),
        // a voice that was stopped
        Case("what it had not said yet is the user's", tests, "deploy the website to staging", "deploy the website to staging", since = 12_200, now = 14_500, stopped = 12_000),
        Case("nothing heard", tests, "  ", ""),
        Case("only punctuation", tests, "...", ""),
    )

    @Test fun keepsOnlyTheUsersWords() {
        val wrong = cases.mapNotNull { c ->
            val e = LiveEcho()
            e.speaking(c.said, 10_000, c.ms)
            c.stopped?.let(e::stopped)
            val got = e.user(c.heard, c.since, c.now)
            if (got == c.want) null else "${c.name}: “${c.heard}” → “$got”, not “${c.want}”"
        }
        assertEquals(wrong.joinToString("\n"), 0, wrong.size)
    }

    @Test fun anEchoOverTwoPieces() {
        val e = LiveEcho()
        e.speaking("The build is ready.", 0, 1500)
        e.speaking("You can look at it on staging.", 1500, 2000)
        assertEquals("", e.user("the build is ready you can look at it on staging", 100, 3800))
        assertEquals("show me the log", e.user("is ready you can look at it on show me the log", 800, 4500))
    }

    @Test fun nothingSaidNothingTaken() {
        val e = LiveEcho()
        assertEquals("run the tests", e.user("run the tests", 0, 1000))
        e.speaking("Run the tests", 0, 1000)
        assertTrue(e.audible(1500))
        assertFalse(e.audible(3000))
        e.clear()
        assertEquals("run the tests", e.user("run the tests", 0, 1000))
    }

    /** A partial result grows while the voice speaks: none of its states may look like the user. */
    @Test fun aGrowingEchoNeverInterrupts() {
        for (said in listOf(tests, question, hindi, "Yes, it works. No errors. Shall I stop the old server?")) {
            val e = LiveEcho()
            e.speaking(said, 0, 5000)
            val w = said.split(' ')
            for (n in 1..w.size) {
                val now = 5000L * w.take(n).sumOf { it.length + 1 } / (said.length + 1) + 200
                val left = e.user(w.take(n).joinToString(" "), 100, now)
                assertFalse("“${w.take(n).joinToString(" ")}” left “$left”", LiveTurns.bargesIn(left))
            }
        }
    }

    // ---- turns ----

    @Test fun oneStrayWordDoesNotInterrupt() {
        for (w in listOf("stop", "Yes.", "no no", "wait a second", "change the title", "रुको", "haan", "okay")) assertTrue(w, LiveTurns.bargesIn(w))
        for (w in listOf("", "um", "the", "website", "hmm uh", "of the")) assertFalse(w, LiveTurns.bargesIn(w))
    }

    @Test fun aPauseEndsTheUtterance() {
        var h = LiveTurns.Heard().partial("", 50)
        assertEquals("", h.text)
        h = h.partial("change", 100).partial("change the title", 900).partial("change the title", 1500)
        assertEquals(100L, h.sinceMs)
        assertEquals("the same words again aren't new ones", 900L, h.changedMs)
        assertFalse(h.over(900 + LiveTurns.PAUSE_MS - 1))
        assertTrue(h.over(900 + LiveTurns.PAUSE_MS))
        val more = h.partial("change the title and", 1000)
        assertFalse("there is more to come", more.over(1000 + LiveTurns.PAUSE_MS))
        assertTrue(more.over(1000 + LiveTurns.PAUSE_MORE_MS))
        assertFalse(LiveTurns.Heard().over(99_999))
    }

    @Test fun umIsNotALine() {
        assertFalse(LiveTurns.worthSending("Um, hmm."))
        assertFalse(LiveTurns.worthSending(" "))
        assertTrue(LiveTurns.worthSending("um yes"))
        assertTrue(LiveTurns.worthSending("हाँ"))
    }

    // ---- the recognizer ----

    @Test fun recognizerErrors() {
        assertEquals(LiveListen.Kind.Silence, LiveListen.kind(7))
        assertEquals(LiveListen.Kind.Silence, LiveListen.kind(6))
        assertEquals(LiveListen.Kind.Permission, LiveListen.kind(9))
        for (e in listOf(12, 13)) assertEquals(LiveListen.Kind.Never, LiveListen.kind(e))
        for (e in listOf(1, 2, 3, 4, 5, 8, 10, 11, 99)) assertEquals(LiveListen.Kind.Retry, LiveListen.kind(e))
        assertEquals(0L, LiveListen.waitMs(0))
        val waits = (1..LiveListen.MAX_FAILURES).map { LiveListen.waitMs(it)!! }
        assertEquals(waits.sorted(), waits)
        assertTrue(waits.first() > 0 && waits.last() <= 5000)
        assertNull(LiveListen.waitMs(LiveListen.MAX_FAILURES + 1))
    }

    // ---- lines on their way ----

    @Test fun linesGoOutInOrderAndOnce() {
        var o = LiveOutbox().add(Unsent("a", "one")).add(Unsent("b", "two")).add(Unsent("a", "one"))
        assertEquals(2, o.lines.size)
        assertEquals("a", o.next?.cid)
        o = o.failed("a", 0, "not in reach")
        assertEquals("the same line again, before the next one", "a", o.next?.cid)
        val first = o.waitMs
        assertTrue(first > 0)
        o = o.failed("a", 429, "busy").failed("a", 503, "busy")
        assertTrue(o.waitMs > first)
        repeat(20) { o = o.failed("a", 0, "") }
        assertEquals(5000L, o.waitMs)
        o = o.sent("a", 7)
        assertEquals(0L, o.waitMs)
        assertEquals("b", o.next?.cid)
        assertEquals("shown until the call shows it", 2, o.lines.size)
        o = o.settle(LiveCallView("c", last = 6))
        assertEquals(2, o.lines.size)
        o = o.settle(LiveCallView("c", last = 7))
        assertEquals(listOf("b"), o.lines.map { it.cid })
    }

    @Test fun aRefusedLineIsKeptForTheUser() {
        var o = LiveOutbox().add(Unsent("a", "one")).add(Unsent("b", "two")).failed("a", 400, "too long")
        assertEquals("too long", o.lines[0].problem)
        assertEquals("b", o.next?.cid)
        o = o.refuse("The call is over")
        assertNull(o.next)
        assertEquals(listOf("too long", "The call is over"), o.lines.map { it.problem })
        assertEquals(1, o.drop("a").lines.size)
        for (c in listOf(0, 408, 429, 500, 503)) assertTrue(LiveOutbox.again(c))
        for (c in listOf(400, 403, 404, 409)) assertFalse(LiveOutbox.again(c))
    }

    // ---- cutting the sound ----

    private val rnd = Random(1)
    private fun tone(ms: Int, amp: Double): ByteArray = ByteArray(AgentSpeech.RATE * ms / 1000 * 2).also { b ->
        for (i in 0 until b.size / 2) {
            val v = (amp * 32767 * sin(2 * PI * 220 * i / AgentSpeech.RATE) + rnd.nextDouble(-20.0, 20.0)).toInt()
            b[2 * i] = v.toByte(); b[2 * i + 1] = (v shr 8).toByte()
        }
    }
    private fun room(ms: Int) = tone(ms, 0.0015)
    private fun voice(ms: Int) = tone(ms, 0.2)

    @Test fun cutsUtterancesAtPauses() {
        val s = LiveSplitter()
        val sound = room(1000) + voice(800) + room(300) + voice(500) + room(1500) + voice(600) + room(1500)
        val got = sound.toList().chunked(3201).flatMap { s.feed(it.toByteArray()) } // any size of piece
        assertEquals("a short pause doesn't cut", 2, got.size)
        assertEquals(1000.0, got[0].startMs.toDouble(), 60.0)
        assertEquals(4100.0, got[1].startMs.toDouble(), 60.0)
        val ms = got[0].pcm.size / 32
        assertTrue("$ms ms: the words, a little before and the pause", ms in 1600..3000)
        assertFalse(s.speaking)
        assertNull(s.finish())
    }

    @Test fun ignoresTheRoomAndShortNoises() {
        val s = LiveSplitter()
        assertEquals(0, s.feed(room(5000)).size)
        assertEquals("a click", 0, s.feed(voice(60) + room(2000)).size)
        assertEquals("a loud fan is the room too", 0, LiveSplitter().feed(tone(8000, 0.02)).size)
    }

    @Test fun aMinuteIsTheLongest() {
        val s = LiveSplitter()
        val got = s.feed(room(300) + voice(70_000) + room(1500))
        assertEquals(2, got.size)
        assertTrue(got.all { it.pcm.size <= AgentSpeech.MAX_BYTES && it.pcm.size % 2 == 0 })
        assertTrue(got[0].pcm.size > AgentSpeech.MAX_BYTES - 2000)
    }

    @Test fun hangingUpKeepsTheLastWords() {
        val s = LiveSplitter()
        assertEquals(0, s.feed(room(500) + voice(700)).size)
        assertTrue(s.speaking)
        val last = s.finish()
        assertNotNull(last)
        assertTrue(last!!.pcm.size >= 700 * 32)
        assertArrayEquals(ByteArray(0), s.finish()?.pcm ?: ByteArray(0))
    }
}
