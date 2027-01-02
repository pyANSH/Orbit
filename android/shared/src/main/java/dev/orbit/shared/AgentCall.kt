// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import java.time.Duration
import java.time.Instant

// Agent calls (docs/NOTES.md 6, "calls"): a question nobody answered, escalated by its agent into a call. The PC
// sends `agent_call` to every paired phone and `agent_call_end` once it is answered, dismissed or expired anywhere.
// A call respects the phone (Silent, Vibrate, Do Not Disturb); a priority call, and any call while the PC's alarm mode
// (bypass) is on, rings through them. The same question may ring again ([AgentCallBody.ring] counts up). A ring lasts
// [AgentCalls.RING_SECONDS]; then the call is missed and goes quiet for good on that phone (the question stays open on
// the PC until it expires, and the "missed call" notification opens it).

/** `agent_call`. [pc] / [pcName]: the PC that owns the question (the answer goes there). [expires] RFC3339. */
@Serializable
data class AgentCallBody(
    val id: String,
    val pc: String = "",
    val pcName: String = "",
    val agent: String = "",
    val title: String = "",
    /** Markdown. */
    val body: String = "",
    /** Why the agent calls instead of waiting. */
    val reason: String = "",
    val options: List<String> = emptyList(),
    val allowText: Boolean = false,
    val priority: Boolean = false,
    val expires: String? = null,
    /** The PC's alarm mode (bypass): rings through Silent / DND like a priority call. */
    val alarm: Boolean = false,
    /** Which ring of this question it is: a higher one rings again even if the call is still showing. */
    val ring: Int = 1,
    /** The PC writes down a spoken answer (`POST /api/agent/messages/{id}/speech`, [AgentSpeech]). */
    val speech: Boolean = false,
    /** Calls from other agents waiting behind this one: each rings once this call ends (the PC's batching). */
    val waiting: Int = 0,
    /** The context card: the agent's folder (its name only), git branch, app ("T3 Code"), one-line summary, the command. */
    val project: String = "",
    val branch: String = "",
    val app: String = "",
    val summary: String = "",
    val command: String = "",
    /** What the agent does if nobody answers before [expires]. */
    val fallback: String = "",
    /** Where the agent's chat is (PROTOCOL 42.6), when the PC sends it with the call; else the inbox's copy is used. */
    val open: AgentOpen? = null,
    /** An answer lets something run (a command, a file edit): it needs a tap, a spoken "yes, send" never sends it ([AgentCallVoice.tapOnly]). */
    val approve: Boolean = false,
    /** A live call ([LiveCallView]): this rings for one; the call itself is read from the PC. Null = an ordinary question's call. */
    val live: LiveCallRef? = null,
) {
    /** "api · feat/billing · T3 Code", "" when there's no context. */
    val where: String get() = listOf(project, branch, app).filter { it.isNotBlank() }.joinToString(" · ")
    /** Rings through Silent / Do Not Disturb. Never a live call, whatever the body says. */
    val breaksThrough: Boolean get() = live == null && (priority || alarm)
    val expiresAt: Instant? get() = Times.parse(expires)
    /** The call as the question it is, for the inbox's answer / dismiss. */
    fun question(): AgentMsg = AgentMsg(id, AgentMsg.QUESTION, agent, title, body, options = options, allowText = allowText || options.isEmpty(),
        state = AgentMsg.OPEN, expires = expires, speech = speech, open = open, live = live?.id.orEmpty())
}

/** `agent_call_end`: [state] answered | dismissed | expired. */
@Serializable data class AgentCallEndBody(val id: String, val state: String = "")

enum class RingerMode { Normal, Vibrate, Silent }
enum class CallChannel { Call, Priority }
enum class CallSound { None, Ringtone, Alarm }

/**
 * How a call makes itself known. [quiet]: only a silent notification (no full screen, nothing rings).
 * [ownSound]: Orbit plays the sound itself (alarm stream); otherwise the notification channel rings, and the system
 * applies Silent / Vibrate / Do Not Disturb to it.
 */
data class CallAlert(val channel: CallChannel, val sound: CallSound, val vibrate: Boolean, val fullScreen: Boolean, val quiet: Boolean) {
    val ownSound: Boolean get() = sound == CallSound.Alarm
}

/** What actually shows for a call that wants the full screen. */
enum class CallSurface { FullScreen, HeadsUp, Quiet }

object AgentCalls {
    const val CALL = "agent_call"
    const val CALL_END = "agent_call_end"
    /**
     * A phone rings this long at most; then the call is "missed": every sound and vibration stops, the call screen
     * closes and a quiet notification stays, which opens the question (it can still be answered until it expires).
     */
    const val RING_SECONDS = 30L

    const val ANSWERED = "answered"
    const val DISMISSED = "dismissed"
    const val EXPIRED = "expired"
    /** It rang out on this phone (not a state the PC knows). */
    const val MISSED = "missed"

    /**
     * A call respects the phone: it rings with the ringtone only in normal mode, only vibrates in Vibrate, and in
     * Silent or Do Not Disturb it is a quiet notification. A priority call breaks through all of them: alarm sound
     * (it plays on Silent), vibration, full screen.
     */
    fun alert(priority: Boolean, ringer: RingerMode, dnd: Boolean): CallAlert = when {
        priority -> CallAlert(CallChannel.Priority, CallSound.Alarm, vibrate = true, fullScreen = true, quiet = false)
        dnd || ringer == RingerMode.Silent -> CallAlert(CallChannel.Call, CallSound.None, vibrate = false, fullScreen = false, quiet = true)
        ringer == RingerMode.Vibrate -> CallAlert(CallChannel.Call, CallSound.None, vibrate = true, fullScreen = true, quiet = false)
        else -> CallAlert(CallChannel.Call, CallSound.Ringtone, vibrate = true, fullScreen = true, quiet = false)
    }

    /** Android 14+ may not allow full-screen intents: then the call is a heads-up notification with Answer. */
    fun surface(alert: CallAlert, fullScreenAllowed: Boolean): CallSurface = when {
        alert.quiet -> CallSurface.Quiet
        alert.fullScreen && fullScreenAllowed -> CallSurface.FullScreen
        else -> CallSurface.HeadsUp
    }

    /**
     * The call this phone shows now. [end] set = it is over (the screen closes, nothing rings); [missed]: it rang out
     * unanswered ([end] [MISSED], or [EXPIRED] when the question ran out first).
     */
    data class Active(val call: AgentCallBody, val since: Instant, val ringing: Boolean = true, val missed: Boolean = false, val end: String? = null) {
        val over: Boolean get() = end != null
    }

    sealed interface Event {
        data class Incoming(val call: AgentCallBody) : Event
        /** `agent_call_end`, or the answer / dismissal made on this phone. */
        data class Ended(val id: String, val state: String) : Event
        /** The user silenced the ring (a volume key, Mute, starting to answer): the call stays. */
        data object Silence : Event
        /**
         * Android took the ringing notification away: its timeout ([RING_SECONDS], kept by the system even while Orbit's
         * process is frozen or gone) or the user swiped it. The call of [pc] / [id] rang out.
         */
        data class RangOut(val pc: String, val id: String) : Event
        /** Time passed. */
        data object Tick : Event
    }

    fun expired(call: AgentCallBody, now: Instant): Boolean = call.expiresAt?.let { !it.isAfter(now) } ?: false

    /**
     * The call after [e]. A call that already expired never starts; the same call (same ring) delivered twice doesn't
     * ring again, not even after it ended here; a priority call isn't pushed aside by an ordinary one (that one waits
     * in the inbox). A call that still rings after [RING_SECONDS] is missed and over: nothing of it rings any more
     * (only a higher ring, alarm mode, starts it again). Picked up (silenced), it stays until its expiry or until any
     * device answered or dismissed it.
     */
    fun next(cur: Active?, e: Event, now: Instant): Active? = when (e) {
        is Event.Incoming -> when {
            expired(e.call, now) -> cur
            cur != null && cur.call.id == e.call.id && cur.call.pc == e.call.pc -> if (e.call.ring > cur.call.ring) Active(e.call, now) else cur
            cur == null || cur.over -> Active(e.call, now)
            cur.call.priority && !e.call.priority -> cur
            else -> Active(e.call, now)
        }
        is Event.Ended -> if (cur != null && !cur.over && cur.call.id == e.id) cur.copy(ringing = false, end = e.state.ifBlank { DISMISSED }) else cur
        Event.Silence -> if (cur != null && !cur.over) cur.copy(ringing = false) else cur
        is Event.RangOut -> if (cur != null && !cur.over && cur.ringing && cur.call.id == e.id && cur.call.pc == e.pc) rangOut(cur) else cur
        Event.Tick -> when {
            cur == null || cur.over -> cur
            expired(cur.call, now) -> cur.copy(ringing = false, missed = true, end = EXPIRED)
            cur.ringing && Duration.between(cur.since, now).seconds >= RING_SECONDS -> rangOut(cur)
            else -> cur
        }
    }

    private fun rangOut(a: Active) = a.copy(ringing = false, missed = true, end = MISSED)

    /** How long the ringing notification may stay from [now] (Android's own timeout): what is left of the ring. */
    fun ringLeftMs(a: Active, now: Instant): Long =
        (RING_SECONDS * 1000 - Duration.between(a.since, now).toMillis()).coerceIn(1000, RING_SECONDS * 1000)

    /** Whether a "missed call" notification stays behind: nobody answered or dismissed it anywhere. */
    fun leavesMissed(a: Active): Boolean = a.missed && a.end != ANSWERED && a.end != DISMISSED

    fun label(call: AgentCallBody): String = when {
        call.priority -> "Priority call"
        call.alarm -> "Alarm call"
        else -> "Incoming call"
    }
    fun missedTitle(call: AgentCallBody): String = when {
        call.priority -> "Missed priority call"
        call.alarm -> "Missed alarm call"
        else -> "Missed call"
    }
    fun caller(call: AgentCallBody): String = "${call.agent.ifBlank { "An agent" }} on ${call.pcName.ifBlank { "your PC" }}"

    /**
     * The call as the screen shows it while the phone is securely locked: who asks, from which PC, the one-line
     * question and the answers to pick; the reason and the details wait for the unlock.
     */
    fun onLockScreen(call: AgentCallBody): AgentCallBody =
        call.copy(reason = "", body = "", branch = "", summary = "", command = "", fallback = "")

    /** The notification's lock-screen version (when Android hides sensitive content there): who asks, nothing else. */
    fun lockScreenText(call: AgentCallBody): String = "${call.agent.ifBlank { "An agent" }} is asking you something"

    /** An answer or a dismiss waits for the unlock only on a securely locked phone (a PIN, pattern or password). */
    fun needsUnlock(keyguardLocked: Boolean, deviceSecure: Boolean): Boolean = keyguardLocked && deviceSecure
}
