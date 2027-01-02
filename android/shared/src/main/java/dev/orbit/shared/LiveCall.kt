// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable

// Live calls (docs/PROTOCOL.md "Live calls"): one open call between an AI agent on a paired PC and the user, with lines
// both ways while the agent works. The PC holds the call ([LiveCallView]); this phone rings for it like any agent's
// call, then talks (the agent's lines read aloud, the user's words written down and sent) or writes. On Silent, Vibrate
// or Do Not Disturb it is text only. Here: what the PC sends, and the call as this phone goes through it ([LiveCalls]).
// What is heard: LiveCallHearing.kt.

/** On `agent_call`: the live call it rings for. [quiet]: invited without ringing (the PC's quiet hours). */
@Serializable data class LiveCallRef(val id: String = "", val topic: String = "", val quiet: Boolean = false)

/** One line of a live call. [seq] counts both sides together, from 1. [heard]: the agent has this line of the user's. */
@Serializable
data class LiveLine(
    val seq: Int = 0,
    val from: String = "",
    val text: String = "",
    val options: List<String> = emptyList(),
    val by: String = "",
    val spoken: Boolean = false,
    val interrupted: Boolean = false,
    val heard: Boolean = false,
    val at: String = "",
) {
    val agent: Boolean get() = from == AGENT

    companion object { const val AGENT = "agent"; const val USER = "user" }
}

/** What the agent does now. [state] working | needs | idle | done. */
@Serializable data class LiveDoing(val state: String = "", val tool: String = "", val text: String = "")

/** An open permission question of the same session: it needs a tap on its own page, words in the call never answer it. */
@Serializable data class LivePending(val id: String = "", val title: String = "")

/** A live call as its PC shows it. [first]..[last]: the line numbers in [lines] (0 = none). [rev] goes up with every change. */
@Serializable
data class LiveCallView(
    val id: String = "",
    val agent: String = "",
    val topic: String = "",
    val reason: String = "",
    val device: String = "",
    val project: String = "",
    val branch: String = "",
    val app: String = "",
    val state: String = "",
    val endReason: String = "",
    val quiet: Boolean = false,
    /** The PC is in its quiet hours now: no phone gets the voice. */
    val quietHours: Boolean = false,
    /** The device that holds the voice; "" = nobody. */
    val voiceBy: String = "",
    val voiceName: String = "",
    val started: String = "",
    val joined: String = "",
    val ended: String = "",
    val rev: Int = 0,
    val first: Int = 0,
    val last: Int = 0,
    val lines: List<LiveLine> = emptyList(),
    val doing: LiveDoing? = null,
    val pending: LivePending? = null,
    /** This PC can write down speech ([OrbitApi.liveSpeech]). */
    val speech: Boolean = false,
    /** The agent message (question) that carried the opening. */
    val msg: String = "",
) {
    val over: Boolean get() = state == ENDED
    val where: String get() = listOf(project, branch, app).filter { it.isNotBlank() }.joinToString(" · ")

    companion object {
        const val RINGING = "ringing"
        const val LIVE = "live"
        const val TEXT = "text"
        const val ENDED = "ended"
    }
}

@Serializable data class LiveCallOpen(val call: LiveCallView? = null)
@Serializable data class LiveModeRequest(val mode: String, val why: String? = null)
@Serializable data class LiveLineRequest(val cid: String, val text: String, val spoken: Boolean = false, val interrupted: Boolean = false)
@Serializable data class LiveLineSent(val ok: Boolean = false, val seq: Int = 0)

object LiveCalls {
    const val VOICE = "voice"
    const val TEXT = "text"
    /** The PC refuses a longer line. */
    const val MAX_LINE = 4000

    // ---- the view ----

    /** [cur] brought up to date with [new]: an older one changes nothing, lines are joined by their number. */
    fun merge(cur: LiveCallView?, new: LiveCallView): LiveCallView {
        if (cur == null || cur.id != new.id) return new.copy(lines = new.lines.sortedBy { it.seq }.distinctBy { it.seq })
        if (new.rev < cur.rev) return cur
        val lines = (cur.lines.associateBy { it.seq } + new.lines.associateBy { it.seq }).values.sortedBy { it.seq }
        return new.copy(lines = lines, first = lines.firstOrNull()?.seq ?: new.first)
    }

    /** Lines are missing in the middle or at the end of [v]: the whole call is asked for again. */
    fun gap(v: LiveCallView): Boolean =
        v.lines.zipWithNext().any { (a, b) -> b.seq != a.seq + 1 } || (v.last > 0 && v.lines.isNotEmpty() && v.lines.last().seq < v.last)

    /** The answers the newest agent line offers; none once the user said something after it. */
    fun options(v: LiveCallView?): List<String> = v?.takeIf { !it.over }?.lines?.lastOrNull()?.takeIf { it.agent }?.options.orEmpty().take(6)

    // ---- may this phone make a sound? ----

    /** Why this phone must stay quiet; [Loud] = it may ring and talk. [why]: what the PC is told. */
    enum class Silence(val why: String, val text: String) {
        Loud("", ""),
        Silent("silent", "Text only: the phone is on Silent."),
        Vibrate("silent", "Text only: the phone is on Vibrate."),
        Dnd("dnd", "Text only: Do Not Disturb is on."),
    }

    /** A live call rings and talks only on a phone that rings normally: it is never a priority call. */
    fun silence(ringer: RingerMode, dnd: Boolean): Silence = when {
        dnd -> Silence.Dnd
        ringer == RingerMode.Silent -> Silence.Silent
        ringer == RingerMode.Vibrate -> Silence.Vibrate
        else -> Silence.Loud
    }

    /**
     * Something else uses the phone's voice. [inCall]: the sound mode says a call rings or runs; [lost]: the sound was
     * taken for good; [lostShort]: for a moment, which the phone's own speech recognizer does too, so that alone counts
     * only when another app's call is heard ([otherVoice]).
     */
    fun phoneBusy(inCall: Boolean, lost: Boolean, lostShort: Boolean, otherVoice: Boolean): Boolean = inCall || lost || (lostShort && otherVoice)

    // ---- the call on this phone ----

    enum class Phase {
        /** It rings here. */
        Ringing,
        /** Open to be joined, without a sound (a quiet phone, quiet hours, a missed ring, opened from the inbox). */
        Invited,
        Voice,
        Text,
        /** Voice, held back while the phone is in another call. */
        Paused,
        Ended,
    }

    /** Why a voice call goes on as text (or never became one). */
    enum class NoVoice(val text: String) {
        Permission("Text only: Orbithread can’t use the microphone."),
        NoRecognizer("Text only: neither this phone nor the PC can write down speech."),
        Recognizer("Now text: this phone’s speech recognition stopped working."),
        Service("Now text: Android doesn’t let Orbithread use the microphone now."),
        InCall("Text only: the phone is in a call."),
        Offline("Now text: the PC isn’t in reach."),
        Refused("Text only: the PC didn’t take the voice."),
        QuietHours("Text only: it is quiet hours on the PC."),
    }

    const val QUIET_OVER = "The phone is no longer silent. You can talk again."
    const val PAUSED = "Paused while the phone is in a call."
    const val CANT_TALK = "The phone is silent. Turn the sound on to talk."

    /**
     * @property settled the PC confirmed that this phone holds the voice. Until then a view of somebody else's voice may
     * simply be older than this phone's join.
     * @property joined this phone takes part.
     */
    data class State(
        val phase: Phase = Phase.Invited, val silence: Silence = Silence.Loud, val settled: Boolean = false,
        val joined: Boolean = false, val notice: String? = null, val end: String = "",
        /** The PC is in its quiet hours: text only, whatever this phone's ringer says. */
        val quietHours: Boolean = false,
    ) {
        val canTalk: Boolean get() = phase != Phase.Ended && phase != Phase.Voice && phase != Phase.Paused && silence == Silence.Loud && !quietHours
    }

    sealed interface Event {
        /** An `agent_call` for it came; [quiet]: the PC doesn't want it to ring. */
        data class Ring(val silence: Silence, val quiet: Boolean = false) : Event
        /** It rang out here, or another device picked it up: it can still be joined. */
        data object RingOver : Event
        /** The user joins: [voice] = Answer, else "Text instead"; [cant]: they answered, but this phone can't hear them. */
        data class Join(val voice: Boolean, val cant: NoVoice? = null) : Event
        /** The PC's answer to a join or to taking the voice. */
        data class Joined(val view: LiveCallView, val self: String) : Event
        /** It couldn't be joined (the PC isn't in reach). */
        data class JoinFailed(val why: String) : Event
        data class View(val view: LiveCallView, val self: String) : Event
        data class Quiet(val silence: Silence) : Event
        data class PhoneCall(val on: Boolean) : Event
        data class CantTalk(val why: NoVoice) : Event
        data object TapVoice : Event
        data object TapText : Event
        data object HangUp : Event
        /** The PC doesn't know the call any more. */
        data object Gone : Event
    }

    sealed interface Effect {
        data object StopRing : Effect
        /** The quiet notification that opens the call. */
        data object Invite : Effect
        /** The microphone and the agent's voice start / stop / are held back / go on. */
        data object StartVoice : Effect
        data object StopVoice : Effect
        data object HoldVoice : Effect
        data object ResumeVoice : Effect
        data class Join(val mode: String) : Effect
        data class Tell(val mode: String, val why: String? = null) : Effect
        data object End : Effect
    }

    data class Step(val state: State, val effects: List<Effect> = emptyList())

    fun next(s: State, e: Event): Step {
        if (s.phase == Phase.Ended) return Step(s)
        // The PC's quiet hours, as its newest word says (a ring is only quiet in quiet hours).
        val quietHours = when (e) {
            is Event.Ring -> e.quiet
            is Event.View -> e.view.quietHours
            is Event.Joined -> e.view.quietHours
            else -> return step(s, e)
        }
        val notice = s.notice.takeUnless { !quietHours && it == NoVoice.QuietHours.text }
        return step(s.copy(quietHours = quietHours, notice = notice), e)
    }

    private fun step(s: State, e: Event): Step {
        fun same(n: State = s) = Step(n)
        val talking = s.phase == Phase.Voice || s.phase == Phase.Paused
        fun toText(notice: String?, vararg tell: Effect) =
            Step(s.copy(phase = Phase.Text, settled = false, joined = true, notice = notice), listOf(Effect.StopVoice) + tell)
        fun ended(why: String, vararg more: Effect) =
            Step(s.copy(phase = Phase.Ended, settled = false, notice = null, end = why), listOf(Effect.StopRing, Effect.StopVoice) + more)
        return when (e) {
            is Event.Ring -> when {
                s.joined -> same()
                e.silence != Silence.Loud -> Step(s.copy(phase = Phase.Invited, silence = e.silence),
                    listOf(Effect.StopRing, Effect.Invite, Effect.Tell(TEXT, e.silence.why)))
                e.quiet -> Step(s.copy(phase = Phase.Invited, silence = e.silence), listOf(Effect.Invite))
                else -> same(s.copy(phase = Phase.Ringing, silence = e.silence))
            }
            Event.RingOver -> if (s.phase == Phase.Ringing) Step(s.copy(phase = Phase.Invited), listOf(Effect.StopRing)) else same()
            is Event.Join -> when {
                s.joined -> same()
                e.voice && e.cant == null && s.silence == Silence.Loud && !s.quietHours -> Step(s.copy(phase = Phase.Voice, settled = false, joined = true, notice = null),
                    listOf(Effect.StopRing, Effect.StartVoice, Effect.Join(VOICE)))
                else -> Step(s.copy(phase = Phase.Text, joined = true,
                    notice = s.silence.text.ifEmpty { if (e.voice && s.quietHours) NoVoice.QuietHours.text else e.cant?.text }),
                    listOf(Effect.StopRing, Effect.Join(TEXT)))
            }
            is Event.Joined -> when {
                e.view.over -> ended(e.view.endReason)
                s.phase == Phase.Voice -> when {
                    e.view.voiceBy == e.self -> same(s.copy(settled = true))
                    else -> toText((if (e.view.quiet || e.view.quietHours) NoVoice.QuietHours else NoVoice.Refused).text)
                }
                else -> same()
            }
            is Event.JoinFailed -> Step(s.copy(phase = Phase.Invited, settled = false, joined = false, notice = e.why), listOf(Effect.StopVoice))
            is Event.View -> when {
                e.view.over -> ended(e.view.endReason)
                // While it is paused nobody, or another device, holds the voice.
                s.phase == Phase.Voice && s.settled && e.view.voiceBy != e.self -> toText(moved(e.view))
                s.phase == Phase.Paused && e.view.voiceBy.isNotEmpty() && e.view.voiceBy != e.self -> toText(moved(e.view))
                else -> same()
            }
            is Event.Quiet -> when {
                e.silence == s.silence -> same()
                e.silence == Silence.Loud -> same(s.copy(silence = e.silence, notice = if (s.phase == Phase.Text) QUIET_OVER else s.notice))
                talking -> toText(e.silence.text.replace("Text only", "Now text"), Effect.Tell(TEXT, e.silence.why)).let { it.copy(state = it.state.copy(silence = e.silence)) }
                s.phase == Phase.Ringing -> Step(s.copy(phase = Phase.Invited, silence = e.silence),
                    listOf(Effect.StopRing, Effect.Invite, Effect.Tell(TEXT, e.silence.why)))
                else -> same(s.copy(silence = e.silence, notice = if (s.phase == Phase.Text) e.silence.text else s.notice))
            }
            is Event.PhoneCall -> when {
                e.on && s.phase == Phase.Voice -> Step(s.copy(phase = Phase.Paused, settled = false, notice = PAUSED), listOf(Effect.HoldVoice, Effect.Tell(TEXT, "phone")))
                !e.on && s.phase == Phase.Paused && s.quietHours -> toText(NoVoice.QuietHours.text)
                !e.on && s.phase == Phase.Paused -> Step(s.copy(phase = Phase.Voice, settled = false, notice = null), listOf(Effect.ResumeVoice, Effect.Tell(VOICE)))
                else -> same()
            }
            is Event.CantTalk -> if (talking) toText(e.why.text, Effect.Tell(TEXT)) else same()
            Event.TapVoice -> when {
                s.phase != Phase.Text -> same()
                s.silence != Silence.Loud -> same(s.copy(notice = CANT_TALK))
                s.quietHours -> same(s.copy(notice = NoVoice.QuietHours.text))
                else -> Step(s.copy(phase = Phase.Voice, settled = false, notice = null), listOf(Effect.StartVoice, Effect.Tell(VOICE)))
            }
            Event.TapText -> if (talking) toText(null, Effect.Tell(TEXT, "user")) else same()
            Event.HangUp -> ended("user", Effect.End)
            Event.Gone -> ended("lost")
        }
    }

    private fun moved(v: LiveCallView): String =
        if (v.quietHours) NoVoice.QuietHours.text
        else if (v.voiceBy.isEmpty()) "Now text: the PC ended the voice." else "Now text: the voice is on ${v.voiceName.ifBlank { "another device" }}."

    // ---- words for the screen ----

    fun endText(reason: String, agent: String): String {
        val who = agent.ifBlank { "The agent" }
        return when (reason) {
            "user" -> "You ended the call"
            "agent" -> "$who ended the call"
            "missed" -> "Missed call"
            "expired" -> "The call ended: nobody said anything for a while"
            "gone" -> "The call ended: $who is no longer running"
            "lost" -> "This call is over"
            "off" -> "The call ended: live calls are off on the PC"
            else -> "The call ended"
        }
    }

    /**
     * The agent lines to read aloud when the voice starts with [v]: the newest ones the user hasn't replied to, at most
     * three. Returns the number of the last line that is *not* read.
     */
    fun readAfter(v: LiveCallView): Int {
        val open = v.lines.takeLastWhile { it.agent }.takeLast(3)
        return open.firstOrNull()?.let { it.seq - 1 } ?: v.last
    }

    /** What the agent does now, in one line; null = nothing to say. */
    fun doingText(d: LiveDoing?): String? = when (d?.state) {
        null, "" -> null
        "working" -> listOf(d.tool, d.text).filter { it.isNotBlank() }.joinToString(": ").ifBlank { "Working" }.take(200)
        "needs" -> "Waiting for you"
        "idle", "done" -> "Not working right now"
        else -> d.text.take(200).ifBlank { null }
    }

    fun wantsToTalk(agent: String): String = "${agent.ifBlank { "An agent" }} wants to talk"

    /** What to tell the user when a request about the call failed. */
    fun errorText(code: Int, message: String, pcName: String): String = when (code) {
        404 -> "This call is over"
        429 -> "The agent hasn’t taken your last lines yet. They are sent as soon as it does."
        else -> AgentMsgs.errorText(code, message, pcName)
    }
}
