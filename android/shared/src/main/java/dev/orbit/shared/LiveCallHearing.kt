// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.text.Normalizer
import java.util.Locale
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min

// What a live call hears (docs/PROTOCOL.md "Live calls"): the microphone stays open while the agent's voice plays, so
// the phone may write down its own voice. [LiveEcho] takes that out and keeps what the user said, [LiveTurns] decides
// when the user has finished or talks over the voice, [LiveListen] how the recognizer is restarted, [LiveOutbox] keeps
// what wasn't sent yet, and [LiveSplitter] cuts the sound into utterances for a phone that can't write them down itself.

/**
 * Takes the phone's own voice out of what the microphone heard. It knows which words the voice said and about when
 * ([speaking], [stopped]); only words that could really be heard during the utterance count, so "yes" said while the
 * voice is elsewhere in "Say yes to go on" is the user's. All times are on one clock, in ms. Not thread-safe.
 */
class LiveEcho {
    private class Said(val word: String, val at: Long)
    private class Piece(val words: List<Said>, val start: Long, var end: Long)

    private val pieces = ArrayDeque<Piece>()

    /** The voice starts saying [text] now, for [durationMs]. */
    fun speaking(text: String, nowMs: Long, durationMs: Long) {
        val w = words(text)
        val all = w.sumOf { it.length + 1 }.coerceAtLeast(1)
        var before = 0
        // A word counts as said from the moment it starts.
        pieces += Piece(w.map { x -> Said(x, nowMs + durationMs * before / all).also { before += x.length + 1 } }, nowMs, nowMs + durationMs)
        while (pieces.size > 1 && nowMs - pieces.first().end > KEEP_MS) pieces.removeFirst()
    }

    /** The voice was stopped: what it had not said yet can't be heard. */
    fun stopped(nowMs: Long) { pieces.lastOrNull()?.let { if (it.end > nowMs) it.end = nowMs } }

    fun clear() = pieces.clear()

    /** The voice is heard at [nowMs], or was a moment ago. */
    fun audible(nowMs: Long): Boolean = pieces.any { nowMs >= it.start && nowMs < it.end + TAIL_MS }

    /**
     * The user's own words in [heard], an utterance (or what was heard of it so far) that began at [sinceMs]; "" when
     * all of it was the phone's voice.
     */
    fun user(heard: String, sinceMs: Long, nowMs: Long): String {
        val text = heard.trim()
        val tokens = text.split(SPACE).filter { it.isNotEmpty() }
        val said = pieces.filter { it.end + TAIL_MS > sinceMs && it.start <= nowMs }
        if (said.isEmpty() || tokens.isEmpty()) return text
        val could = said.flatMap { p -> p.words.filter { it.at <= min(nowMs, p.end) } } // what the voice has said by now
        val h = ArrayList<String>()
        val token = ArrayList<Int>() // the token each word came from
        tokens.forEachIndexed { i, t -> words(t).forEach { h += it; token += i } }
        if (h.isEmpty()) return ""

        val quietFor = sinceMs - said.maxOf { it.end }
        if (quietFor >= 0) {
            val spoken = could.takeLast(h.size + 2).map { it.word }
            // It began after the voice: only an echo that came late is dropped, as a whole. An answer that repeats the
            // question's last words ("…yes or no?" "No") begins later than an echo can.
            if (quietFor >= CLEAR_MS) return text
            return if (covered(h, spoken) >= 0.75 * h.size) "" else text
        }
        val window = could.filter { it.at >= sinceMs - LOOK_BACK_MS }
        if (window.isEmpty()) return text
        val spoken = window.map { it.word }
        if (h.size <= 2) {
            val at = find(h, spoken)
            if (at < 0) return text
            // A short answer the voice also said: an echo of it would have brought the words around it along.
            val during = window.count { it.at >= sinceMs }
            return if (h.any { it in LiveTurns.ANSWERS } && during > h.size + 3) text else ""
        }
        val echo = BooleanArray(h.size)
        mark(h, 0, h.size, spoken, 0, spoken.size, echo)
        // A lone small word left between or beside the echo is a misheard bit of it, not the user.
        val left = h.indices.filter { !echo[it] }
        if (echo.any { it } && left.size == 1 && h[left[0]] !in LiveTurns.ANSWERS && !LiveTurns.meaningful(h[left[0]])) return ""
        val keep = tokens.indices.filter { i -> token.indices.any { token[it] == i && !echo[it] } }
        return keep.joinToString(" ") { tokens[it] }.trim().trimStart(',', '.', '?', '!', ';', ':', '-', '।', ' ')
    }

    /** Marks the parts of [h] (from..to) that run along [s] (sFrom..sTo) as the voice's own; each spoken word counts once. */
    private fun mark(h: List<String>, from: Int, to: Int, s: List<String>, sFrom: Int, sTo: Int, echo: BooleanArray) {
        val n = to - from
        val m = sTo - sFrom
        if (n < 2 || m < 2) return
        val score = Array(n + 1) { FloatArray(m + 1) }
        val step = Array(n + 1) { ByteArray(m + 1) } // 0 stop, 1 both, 2 only heard, 3 only said
        var best = 0f; var bi = 0; var bj = 0
        for (i in 1..n) for (j in 1..m) {
            val both = score[i - 1][j - 1] + if (alike(h[from + i - 1], s[sFrom + j - 1])) 2f else -1f
            val onlyHeard = score[i - 1][j] - 1f
            val onlySaid = score[i][j - 1] - 0.7f
            val v = max(0f, max(both, max(onlyHeard, onlySaid)))
            score[i][j] = v
            step[i][j] = when { v == 0f -> 0; v == both -> 1; v == onlyHeard -> 2; else -> 3 }
            if (v > best) { best = v; bi = i; bj = j }
        }
        if (best <= 0f) return
        var i = bi; var j = bj
        val hit = ArrayList<Int>(); val wrong = ArrayList<Int>(); val extra = ArrayList<Int>()
        while (i > 0 && j > 0 && step[i][j] != 0.toByte()) when (step[i][j].toInt()) {
            1 -> { i--; j--; (if (alike(h[from + i], s[sFrom + j])) hit else wrong) += from + i }
            2 -> { i--; extra += from + i }
            else -> j--
        }
        val start = from + i
        val end = from + bi
        // Two words in a row are an echo only as the utterance's start; three or more anywhere.
        val enough = hit.size >= 3 || (hit.size == 2 && extra.isEmpty() && wrong.isEmpty() && (start == 0 || hit.any { h[it].length >= 5 }))
        if (enough && hit.size >= 0.5 * (end - start)) {
            hit.forEach { echo[it] = true }
            // Misheard words inside the echo go with it, unless they are a clear answer said over it.
            wrong.filter { h[it] !in LiveTurns.ANSWERS }.forEach { echo[it] = true }
            extra.sorted().let { ex ->
                ex.forEach { k -> if (h[k] !in LiveTurns.ANSWERS && (k - 1) !in ex && (k + 1) !in ex) echo[k] = true }
            }
            mark(h, from, start, s, sFrom, sFrom + j, echo)
            mark(h, end, to, s, sFrom + bj, sTo, echo)
        }
    }

    /** How many words of [h] are in [s], in the same order. */
    private fun covered(h: List<String>, s: List<String>): Int {
        val t = Array(h.size + 1) { IntArray(s.size + 1) }
        for (i in 1..h.size) for (j in 1..s.size) t[i][j] = if (alike(h[i - 1], s[j - 1])) t[i - 1][j - 1] + 1 else max(t[i - 1][j], t[i][j - 1])
        return t[h.size][s.size]
    }

    private fun find(h: List<String>, s: List<String>): Int =
        (0..s.size - h.size).firstOrNull { at -> h.indices.all { alike(h[it], s[at + it]) } } ?: -1

    companion object {
        /** The echo and the recognizer come this much after the voice. */
        const val TAIL_MS = 1200L
        /** An utterance that begins this long after the voice ended is the user's. */
        const val CLEAR_MS = 350L
        /** The recognizer notices that somebody speaks a little late. */
        private const val LOOK_BACK_MS = 1500L
        private const val KEEP_MS = 90_000L
        private val SPACE = Regex("""\s+""")
        private val MARKS = Regex("""\p{M}+""")
        private val NUMBERS = listOf("zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve")

        /**
         * [s] as words to compare: lower case, no punctuation, no accents, small numbers in digits. Devanagari keeps its
         * vowel signs; the nukta and the two ways to write a nasal count as the same.
         */
        fun words(s: String): List<String> {
            val flat = Normalizer.normalize(s.lowercase(Locale.ROOT).replace("'", "").replace("’", ""), Normalizer.Form.NFD)
            val out = StringBuilder()
            for (ch in flat) when {
                ch == '\u093C' || ch == '\u200D' || ch == '\u200C' -> {}
                ch == '\u0901' -> out.append('\u0902')
                ch in '\u0900'..'\u0963' -> out.append(ch)
                ch.isLetterOrDigit() -> out.append(ch)
                Character.getType(ch) == Character.NON_SPACING_MARK.toInt() -> {}
                else -> out.append(' ')
            }
            return out.split(' ').filter { it.isNotEmpty() }.map { w -> NUMBERS.indexOf(w).takeIf { it >= 0 }?.toString() ?: w }
        }

        /** The same word, or nearly: a recognizer hears "tests" for "test", "deployed" for "deploy". */
        fun alike(a: String, b: String): Boolean {
            if (a == b) return true
            val short = min(a.length, b.length)
            if (short < 4 || abs(a.length - b.length) > 3) return false
            if (short >= 5 && a.take(short) == b.take(short)) return true
            return distance(a, b) <= if (short >= 7) 2 else 1
        }

        private fun distance(a: String, b: String): Int {
            var prev = IntArray(b.length + 1) { it }
            for (i in 1..a.length) {
                val cur = IntArray(b.length + 1)
                cur[0] = i
                for (j in 1..b.length) cur[j] = minOf(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + if (a[i - 1] == b[j - 1]) 0 else 1)
                prev = cur
            }
            return prev[b.length]
        }
    }
}

/** When the user has finished, and when they talk over the voice. */
object LiveTurns {
    /** This long without a new word ends what the user says; longer after a word that wants more ("and", "um"). */
    const val PAUSE_MS = 1300L
    const val PAUSE_MORE_MS = 2600L
    /** The recognizer was told to finish and doesn't answer: what was heard so far counts. */
    const val FINISH_MS = 2500L

    /** Words that are an answer or an order by themselves. */
    val ANSWERS: Set<String> = setOf(
        "yes", "yeah", "yep", "yup", "no", "nope", "nah", "stop", "wait", "hold", "cancel", "ok", "okay", "sure", "right", "pause", "continue",
        "haan", "han", "nahi", "nahin", "ruko", "roko", "theek", "bas",
        "हां", "हा", "नही", "नहीं", "रुको", "रोको", "ठीक", "बस", "जी",
    )
    private val noise = setOf("um", "umm", "uh", "uhh", "uhm", "er", "erm", "hmm", "hm", "mm", "mhm", "ah", "eh")
    private val small = setOf("the", "a", "an", "of", "to", "in", "on", "at", "is", "it", "and", "or", "i", "you", "he", "we", "be", "for", "so", "as", "oh")
    private val more = noise + setOf("and", "or", "but", "so", "because", "then", "the", "a", "to", "of", "with", "if", "also", "like",
        "और", "या", "लेकिन", "तो", "aur", "lekin", "toh")

    internal fun meaningful(word: String): Boolean = word !in noise && word !in small && word.length > 1

    /** How long a pause after [heard] ends it. */
    fun pauseMs(heard: String): Long = if (LiveEcho.words(heard).lastOrNull() in more) PAUSE_MORE_MS else PAUSE_MS

    /** Nothing but "um": not worth sending. */
    fun worthSending(words: String): Boolean = LiveEcho.words(words).any { it !in noise }

    /**
     * The user talks over the voice: [words] is what is left of a partial result without the phone's own voice. One
     * stray word isn't enough, unless it is an answer or an order ("stop").
     */
    fun bargesIn(words: String): Boolean {
        val w = LiveEcho.words(words).filter { it !in noise }
        return w.any { it in ANSWERS } || (w.size >= 2 && w.any { meaningful(it) })
    }

    /** One utterance as the recognizer hears it: its words so far, and when they last changed. */
    data class Heard(val text: String = "", val sinceMs: Long = 0, val changedMs: Long = 0) {
        fun partial(t: String, nowMs: Long): Heard = when {
            t.isBlank() || t == text -> this
            text.isEmpty() -> copy(text = t, sinceMs = if (sinceMs > 0) sinceMs else nowMs, changedMs = nowMs)
            else -> copy(text = t, changedMs = nowMs)
        }
        /** The user has paused long enough. */
        fun over(nowMs: Long): Boolean = text.isNotEmpty() && nowMs - changedMs >= pauseMs(text)
    }
}

/** What to do when Android's speech recognizer stops with an error (the numbers are `SpeechRecognizer.ERROR_*`). */
object LiveListen {
    enum class Kind {
        /** Nobody spoke: listen again at once. */
        Silence,
        /** It is busy or broke: a new one, a little later each time. */
        Retry,
        /** It can't work on this phone: no use trying again. */
        Never,
        /** The microphone permission is gone. */
        Permission,
    }

    /** After this many failures in a row the recognizer is given up. */
    const val MAX_FAILURES = 8
    private val steps = longArrayOf(150, 400, 1000, 2000, 4000)

    fun kind(error: Int): Kind = when (error) {
        6, 7 -> Kind.Silence // SPEECH_TIMEOUT, NO_MATCH
        9 -> Kind.Permission // INSUFFICIENT_PERMISSIONS
        12, 13, 14 -> Kind.Never // LANGUAGE_NOT_SUPPORTED, LANGUAGE_UNAVAILABLE, CANNOT_CHECK_SUPPORT
        else -> Kind.Retry // network, audio, server, client, busy, too many requests, disconnected
    }

    /** How long to wait after [failures] failures in a row (0 = the last one worked); null = give up. */
    fun waitMs(failures: Int): Long? = when {
        failures <= 0 -> 0
        failures > MAX_FAILURES -> null
        else -> steps[min(failures, steps.size) - 1]
    }
}

/** A line of the user's on its way. [seq] once the PC has it; [problem]: it will not be sent. */
data class Unsent(val cid: String, val text: String, val spoken: Boolean = false, val interrupted: Boolean = false, val seq: Int = 0, val problem: String? = null)

/**
 * The user's lines the call doesn't show yet, in the order they were said. One is sent at a time, the same one (with the
 * same cid, so it never counts twice) until the PC took it or refused it for good.
 */
data class LiveOutbox(val lines: List<Unsent> = emptyList(), val tries: Int = 0) {
    fun add(line: Unsent): LiveOutbox = if (lines.any { it.cid == line.cid }) this else copy(lines = lines + line)

    /** The line to send now. */
    val next: Unsent? get() = lines.firstOrNull { it.seq == 0 && it.problem == null }

    fun sent(cid: String, seq: Int): LiveOutbox = LiveOutbox(lines.map { if (it.cid == cid) it.copy(seq = seq.coerceAtLeast(1)) else it })

    /** [cid] failed with [code]: kept for another try, or marked as refused with [why]. */
    fun failed(cid: String, code: Int, why: String): LiveOutbox =
        if (again(code)) copy(tries = tries + 1) else LiveOutbox(lines.map { if (it.cid == cid) it.copy(problem = why) else it })

    /** The call is over: nothing more goes out. */
    fun refuse(why: String): LiveOutbox = LiveOutbox(lines.map { if (it.seq == 0 && it.problem == null) it.copy(problem = why) else it })

    fun drop(cid: String): LiveOutbox = copy(lines = lines.filter { it.cid != cid })

    /** Lines the call shows by now are done here. */
    fun settle(v: LiveCallView): LiveOutbox = if (lines.none { it.seq in 1..v.last }) this else copy(lines = lines.filter { it.seq == 0 || it.seq > v.last })

    /** The wait before the next try. */
    val waitMs: Long get() = if (tries == 0) 0 else min(500L shl min(tries - 1, 4), 5000L)

    companion object {
        /** A failure that may pass: not in reach, too many lines waiting, a PC that is busy. */
        fun again(code: Int): Boolean = code == 0 || code == 408 || code == 429 || code >= 500
    }
}

/**
 * Cuts 16 kHz mono PCM16 into utterances by loudness: one begins when it is clearly louder than the room, with a little
 * of the sound before it, and ends after a pause or at a minute (what follows is the next one). Not thread-safe.
 */
class LiveSplitter(private val maxBytes: Int = AgentSpeech.MAX_BYTES) {
    /** One utterance. [startMs]..: when it began, in ms of sound since the first [feed]. */
    class Utterance(val pcm: ByteArray, val startMs: Long)

    private val frame = ByteArray(FRAME)
    private var filled = 0
    private var frames = 0L
    private var floor = -1f
    private val before = ArrayDeque<ByteArray>()
    private var out: java.io.ByteArrayOutputStream? = null
    private var startMs = 0L
    private var loud = 0
    private var loudTotal = 0
    private var quiet = 0

    /** Somebody speaks now. */
    val speaking: Boolean get() = out != null

    /** The next [len] bytes of sound; the utterances that ended in them. */
    fun feed(pcm: ByteArray, len: Int = pcm.size): List<Utterance> {
        val done = ArrayList<Utterance>(0)
        var at = 0
        while (at < len) {
            val n = min(FRAME - filled, len - at)
            System.arraycopy(pcm, at, frame, filled, n)
            filled += n
            at += n
            if (filled == FRAME) { filled = 0; next(frame.copyOf())?.let { done += it } }
        }
        return done
    }

    /** The sound ends: what was being said so far, if anything. */
    fun finish(): Utterance? = end()

    private fun next(f: ByteArray): Utterance? {
        frames++
        val level = AgentSpeech.level(f)
        if (floor < 0) floor = min(level, START_FLOOR)
        val isLoud = level >= max(floor + ABOVE, MIN_LEVEL)
        // The room's own level: down at once, up slowly, and hardly at all while somebody speaks.
        floor = if (level < floor) level else floor + (level - floor) * if (out != null || isLoud) 0.0005f else 0.02f
        val o = out
        if (o == null) {
            before.addLast(f)
            if (before.size > BEFORE) before.removeFirst()
            loud = if (isLoud) loud + 1 else 0
            if (loud < START) return null
            out = java.io.ByteArrayOutputStream(AgentSpeech.RATE * 2 * 5).also { b -> before.forEach { b.write(it) } }
            startMs = ((frames - loud) * FRAME_MS).coerceAtLeast(0)
            before.clear()
            loudTotal = loud
            quiet = 0
            return null
        }
        o.write(f)
        if (isLoud) { loudTotal++; quiet = 0 } else quiet++
        return if (quiet >= PAUSE || o.size() + FRAME > maxBytes) end() else null
    }

    private fun end(): Utterance? {
        val o = out ?: return null
        out = null
        loud = 0
        quiet = 0
        return if (loudTotal >= MIN_SPEECH) Utterance(o.toByteArray(), startMs) else null
    }

    private companion object {
        const val FRAME_MS = 30L
        const val FRAME = AgentSpeech.RATE * 2 * 30 / 1000
        /** Levels are [AgentSpeech.level]'s: 0..1 for -60..0 dBFS. 9 dB above the room, and never below -48 dBFS. */
        const val ABOVE = 0.15f
        const val MIN_LEVEL = 0.2f
        const val START_FLOOR = 0.3f
        const val START = 3
        const val BEFORE = 12
        const val PAUSE = 30
        const val MIN_SPEECH = 6
    }
}
