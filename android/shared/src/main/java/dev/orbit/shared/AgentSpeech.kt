// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import java.util.Locale
import kotlin.math.log10
import kotlin.math.sqrt

// Speaking an answer (docs/PROTOCOL.md 40): on an agent's call or an open question, Speak records what the user says
// and the PC that asked writes it down (`POST /api/agent/messages/{id}/speech`, 16 kHz mono PCM16, at most a minute)
// with its own speech model. When that PC can't ([AgentMsg.speech] false, or it answers 503), this phone's on-device
// recognizer does it instead; never a recognizer in the cloud. The text lands in the answer field, or picks one of the
// question's answers, for the user to check and send: nothing is ever sent by itself. The pure parts live here.

/** `200 {text}` of the speech route. */
/** What the PC made of a spoken answer: the words, and the answer it took them for ("" when none; a newer PC only). */
@Serializable data class AgentSpeechText(val text: String = "", val option: String = "")

object AgentSpeech {
    const val RATE = 16_000
    const val MAX_SECONDS = 60
    /** 60 s of 16 kHz mono 16-bit: the PC refuses more (413). */
    const val MAX_BYTES = RATE * 2 * MAX_SECONDS
    const val CONTENT_TYPE = "audio/L16;rate=16000;channels=1"

    const val NOTHING = "Didn’t catch that. Try again."

    /** Who writes down what is said. */
    enum class Via { Pc, Phone }

    /**
     * The PC that asked when it can ([pcSpeech], and it didn't refuse with 503 since); else this phone's on-device
     * recognizer ([onDevice]); null = neither, and there is no Speak button.
     */
    fun via(pcSpeech: Boolean, pcRefused: Boolean, onDevice: Boolean): Via? = when {
        pcSpeech && !pcRefused -> Via.Pc
        onDevice -> Via.Phone
        else -> null
    }

    // ---- what was heard, for the question ----

    sealed interface Outcome {
        /** Goes in the answer field, editable. */
        data class Text(val text: String) : Outcome
        /** One of the answers, highlighted until the user taps it (or another). */
        data class Pick(val option: String, val heard: String) : Outcome
        /** The question takes only its answers and none matched: the user is told which ones it takes. */
        data class NoMatch(val heard: String) : Outcome
        data object Nothing : Outcome
        /** After an answer was heard: [yes] = a clear "yes, send" ([AgentCallVoice.saysSend]); else [heard] sends nothing. */
        data class Confirm(val yes: Boolean, val heard: String) : Outcome
    }

    /**
     * What [heard] means for a question with [options] (and free text when [allowText]): one of the options when it
     * clearly is one ([matchOption]); else the words for the answer field, unless only the options are allowed.
     */
    fun outcome(heard: String, options: List<String>, allowText: Boolean, named: String = ""): Outcome {
        val t = heard.trim()
        if (t.isEmpty()) return Outcome.Nothing
        // the PC matched it to an answer (it also knows first words and Hindi words): take that, if it is one of ours
        options.firstOrNull { it == named && named.isNotEmpty() }?.let { return Outcome.Pick(it, t) }
        matchOption(t, options)?.let { return Outcome.Pick(it, t) }
        return if (allowText || options.isEmpty()) Outcome.Text(t) else Outcome.NoMatch(t)
    }

    /**
     * What [heard] means while an answer waits to be sent ([awaiting]), or while only a "yes, send" is listened for
     * ([confirming]: any other words change nothing and send nothing).
     */
    fun heard(heard: String, options: List<String>, allowText: Boolean, named: String, awaiting: Boolean, confirming: Boolean): Outcome = when {
        heard.isBlank() -> Outcome.Nothing
        (awaiting || confirming) && AgentCallVoice.saysSend(heard) -> Outcome.Confirm(true, heard.trim())
        confirming -> Outcome.Confirm(false, heard.trim())
        else -> outcome(heard, options, allowText, named)
    }

    /** What the user is told when the spoken words aren't one of the answers. */
    fun noMatchText(heard: String, options: List<String>): String =
        "“${heard.take(80)}” isn’t one of the answers: ${options.joinToString(", ")}."

    // Words that don't change which answer was meant ("yes please", "option two", "the second one").
    private val fillers = setOf(
        "um", "umm", "uh", "uhh", "uhm", "er", "erm", "hmm", "hm", "ah", "oh", "ok", "okay", "so", "well", "please", "the", "a",
        "an", "option", "choice", "number", "answer", "i", "choose", "pick", "select", "go", "with", "lets", "let", "us",
        "take", "say", "its", "it", "is", "thanks", "thank", "you", "just", "id", "like", "want", "would",
    )
    private val ordinals = mapOf("first" to 0, "second" to 1, "third" to 2, "fourth" to 3, "fifth" to 4, "sixth" to 5, "1st" to 0,
        "2nd" to 1, "3rd" to 2, "4th" to 3, "5th" to 4, "6th" to 5)
    private val numbers = mapOf("one" to 0, "two" to 1, "three" to 2, "four" to 3, "five" to 4, "six" to 5)
    private val yes = setOf("yes", "yeah", "yep", "yup", "sure")
    private val no = setOf("no", "nope", "nah")

    /**
     * The option [heard] names, or null when it isn't clearly one. Case, punctuation and filler around it don't count
     * ("Yes, please." → "Yes"); "option two", "number 2", "the second one" pick by position, "the last one" the last.
     * Anything else (two answers named, an answer inside a longer sentence) is no match: the user picks by hand.
     */
    fun matchOption(heard: String, options: List<String>): String? {
        if (options.isEmpty()) return null
        val norm = options.map { words(it).joinToString(" ") }
        fun exact(s: String): String? = norm.indexOf(s).takeIf { it >= 0 }?.let { options[it] }
        val all = words(heard)
        if (all.isEmpty()) return null
        exact(all.joinToString(" "))?.let { return it }
        var core = all.filter { it !in fillers }
        // "the second one": the "one" after a position is a filler too
        if (core.size == 2 && (core[0] in ordinals || core[0] == "last") && core[1] == "one") core = core.take(1)
        if (core.isEmpty()) return null
        exact(core.joinToString(" "))?.let { return it }
        if (core.size != 1) return null
        val w = core[0]
        if (w in yes) exact("yes")?.let { return it }
        if (w in no) exact("no")?.let { return it }
        // a number said as a word or a digit: an answer that is that number, else the answer in that place
        val n = numbers[w] ?: w.toIntOrNull()?.minus(1)
        if (n != null) exact((n + 1).toString())?.let { return it }
        if (w == "last") return options.last()
        val i = ordinals[w] ?: n ?: return null
        return options.getOrNull(i)
    }

    /** Lower-case words: letters and digits only (apostrophes dropped: "let's" → "lets"). */
    internal fun words(s: String): List<String> =
        s.lowercase(Locale.ROOT).replace("'", "").replace("’", "")
            .map { if (it.isLetterOrDigit()) it else ' ' }.joinToString("").split(' ').filter { it.isNotEmpty() }

    /** [s] as plain lower-case words, for comparing a whole phrase (Hindi vowel signs are marks, not letters: kept). */
    internal fun phrase(s: String): String =
        s.lowercase(Locale.ROOT).map { if (it.isLetterOrDigit() || it in '\u0900'..'\u0963') it else ' ' }.joinToString("").split(' ').filter { it.isNotEmpty() }.joinToString(" ")

    // ---- recording ----

    /** Listening for "yes, send" after an answer: this long when nothing is said, and until this pause once it is. */
    const val CONFIRM_MS = 6000L
    const val CONFIRM_PAUSE_MS = 1200L
    /** The level (0..1; -45 dBFS) that counts as speaking then. Low on purpose: noise only makes it write down a few seconds more. */
    const val CONFIRM_LEVEL = 0.25f

    enum class Phase { Idle, Recording, Writing, Ready, Failed }

    /**
     * The Speak control: [Phase.Recording] since [startedMs] ([elapsedMs] so far, [level] 0..1 of the sound now), then
     * [Phase.Writing] (the PC or the phone writes it down), then [Phase.Ready] with [outcome], or [Phase.Failed] with
     * [problem] to show.
     */
    data class State(
        val phase: Phase = Phase.Idle, val startedMs: Long = 0, val elapsedMs: Long = 0, val level: Float = 0f,
        val outcome: Outcome? = null, val problem: String? = null,
        /** Only a "yes, send" is listened for; [loudMs]: when something was last heard. */
        val confirming: Boolean = false, val loudMs: Long = 0,
    ) {
        val busy: Boolean get() = phase == Phase.Recording || phase == Phase.Writing
    }

    sealed interface Event {
        data class Start(val nowMs: Long, val confirming: Boolean = false) : Event
        /** The sound's level now; also the clock while recording. At [MAX_SECONDS] the recording stops by itself. */
        data class Level(val level: Float, val nowMs: Long) : Event
        /** Tap again: what was said goes to be written down. */
        data class Stop(val nowMs: Long) : Event
        /** Cancel: discarded, nothing is sent (or what was sent is ignored). */
        data object Cancel : Event
        data class Heard(val outcome: Outcome) : Event
        data class Failed(val why: String) : Event
    }

    fun next(s: State, e: Event): State = when (e) {
        is Event.Start -> if (s.busy) s else State(Phase.Recording, startedMs = e.nowMs, confirming = e.confirming)
        is Event.Level -> if (s.phase != Phase.Recording) s else {
            val el = (e.nowMs - s.startedMs).coerceAtLeast(0)
            val loud = if (s.confirming && e.level >= CONFIRM_LEVEL) e.nowMs else s.loudMs
            if (s.confirming && el >= CONFIRM_MS && loud == 0L) State() // nothing said: nothing to write down
            else if (s.confirming && (el >= CONFIRM_MS || loud > 0 && e.nowMs - loud >= CONFIRM_PAUSE_MS)) s.copy(phase = Phase.Writing, elapsedMs = el, level = 0f)
            else if (el >= MAX_SECONDS * 1000L) s.copy(phase = Phase.Writing, elapsedMs = MAX_SECONDS * 1000L, level = 0f)
            else s.copy(elapsedMs = el, level = e.level.coerceIn(0f, 1f), loudMs = loud)
        }
        is Event.Stop -> if (s.phase != Phase.Recording) s
            else s.copy(phase = Phase.Writing, elapsedMs = (e.nowMs - s.startedMs).coerceIn(0, MAX_SECONDS * 1000L), level = 0f)
        Event.Cancel -> State()
        is Event.Heard -> if (s.phase != Phase.Writing) s else when (val o = e.outcome) {
            Outcome.Nothing -> if (s.confirming) State() else State(Phase.Failed, problem = NOTHING)
            else -> State(Phase.Ready, outcome = o)
        }
        is Event.Failed -> if (!s.busy) s else State(Phase.Failed, problem = e.why)
    }

    /** "0:07": the time spoken so far. */
    fun clock(ms: Long): String = (ms / 1000).let { "%d:%02d".format(it / 60, it % 60) }

    /** The loudness of [len] bytes of 16-bit little-endian PCM, 0..1 (-60 dBFS and below = 0) for a level bar. */
    fun level(pcm: ByteArray, len: Int = pcm.size): Float {
        val n = len / 2
        if (n == 0) return 0f
        var sum = 0.0
        for (i in 0 until n) {
            val v = (pcm[2 * i].toInt() and 0xff) or (pcm[2 * i + 1].toInt() shl 8)
            sum += v.toDouble() * v
        }
        val rms = sqrt(sum / n) / 32768.0
        if (rms <= 0.0) return 0f
        return ((20 * log10(rms) + 60) / 60).toFloat().coerceIn(0f, 1f)
    }

    /** What to tell the user when [pcName] couldn't write it down (`code` 0: not in reach). */
    fun errorText(code: Int, message: String, pcName: String): String = when (code) {
        0 -> "$pcName isn’t in reach"
        403 -> AgentMsgs.errorText(code, message, pcName)
        404, 409 -> "This question is closed"
        413 -> "That was longer than a minute"
        422 -> NOTHING
        503 -> "$pcName can’t write it down right now"
        else -> message.ifBlank { "Couldn’t write it down" }
    }
}
