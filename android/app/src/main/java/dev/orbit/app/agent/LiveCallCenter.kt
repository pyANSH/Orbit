// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.app.PendingIntent
import android.app.NotificationManager
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.media.AudioManager
import android.os.SystemClock
import androidx.core.app.NotificationCompat
import androidx.core.app.Person
import androidx.core.content.ContextCompat
import dev.orbit.app.BuildConfig
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.notify.ActionReceiver
import dev.orbit.app.notify.Notifier
import dev.orbit.shared.AgentCallBody
import dev.orbit.shared.AgentCallEndBody
import dev.orbit.shared.AgentItem
import dev.orbit.shared.AgentSpeechText
import dev.orbit.shared.ApiResult
import dev.orbit.shared.LiveCallView
import dev.orbit.shared.LiveCalls
import dev.orbit.shared.LiveCalls.Effect
import dev.orbit.shared.LiveCalls.Event
import dev.orbit.shared.LiveCalls.NoVoice
import dev.orbit.shared.LiveCalls.Phase
import dev.orbit.shared.LiveCalls.Silence
import dev.orbit.shared.LiveLineRequest
import dev.orbit.shared.LiveLineSent
import dev.orbit.shared.LiveOutbox
import dev.orbit.shared.Times
import dev.orbit.shared.Unsent
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import java.util.UUID

/** How a live call reaches its PC; the debug demo has its own. */
interface LiveLink {
    suspend fun view(id: String, rev: Int, waitSec: Int): ApiResult<LiveCallView>
    suspend fun join(id: String, mode: String): ApiResult<LiveCallView>
    suspend fun mode(id: String, mode: String, why: String?): ApiResult<LiveCallView>
    suspend fun line(id: String, line: LiveLineRequest): ApiResult<LiveLineSent>
    suspend fun end(id: String): ApiResult<LiveCallView>
    suspend fun speech(id: String, pcm: ByteArray): ApiResult<AgentSpeechText>
}

private class PcLink(private val app: Context, private val pc: String) : LiveLink {
    private val repo get() = OrbitRepository.get(app)
    override suspend fun view(id: String, rev: Int, waitSec: Int) = repo.callAgentById(pc, TIMEOUT) { liveCall(id, rev, waitSec) }
    override suspend fun join(id: String, mode: String) = repo.callAgentById(pc, TIMEOUT) { liveJoin(id, mode) }
    override suspend fun mode(id: String, mode: String, why: String?) = repo.callAgentById(pc, TIMEOUT) { liveMode(id, mode, why) }
    override suspend fun line(id: String, line: LiveLineRequest) = repo.callAgentById(pc, TIMEOUT) { liveLine(id, line) }
    override suspend fun end(id: String) = repo.callAgentById(pc, TIMEOUT) { liveEnd(id) }
    override suspend fun speech(id: String, pcm: ByteArray) = repo.callAgentById(pc, TIMEOUT) { liveSpeech(id, pcm) }
    private companion object { const val TIMEOUT = 8000 }
}

/**
 * Live calls on the phone (docs/PROTOCOL.md "Live calls"): the one call this phone rings for, shows or takes part in.
 * It follows [LiveCalls] (when it rings, talks, writes, pauses, ends), keeps the call up to date with the PC by long
 * polls while it is joined or on screen, sends the user's lines in order ([LiveOutbox]) and runs the voice ([LiveTalk])
 * inside [LiveCallService]. The ringing itself is [AgentCallCenter]'s, like any agent's call. Nothing is stored: the
 * transcript is here in memory until the call's screen closes. Everything runs on the main thread.
 */
object LiveCallCenter {
    data class Ui(
        val pc: String, val pcName: String, val id: String, val msg: String, val agent: String, val topic: String,
        val state: LiveCalls.State = LiveCalls.State(),
        /** Null until the PC answered. */
        val view: LiveCallView? = null,
        /** The user's words as they are heard. */
        val hearing: String = "",
        val speaking: Boolean = false, val listening: Boolean = false, val muted: Boolean = false, val speaker: Boolean = false,
        /** Lines the call doesn't show yet. */
        val unsent: List<Unsent> = emptyList(),
        val problem: String? = null,
        val online: Boolean = true,
        /** Hanging up: the last words still go out. */
        val ending: Boolean = false,
        val joinedAt: Long = 0,
    ) {
        val key: String get() = "$pc/$id"
        val who: String get() = agent.ifBlank { "An agent" }
        val over: Boolean get() = state.phase == Phase.Ended
        val talking: Boolean get() = state.phase == Phase.Voice || state.phase == Phase.Paused
    }

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val _ui = MutableStateFlow<Ui?>(null)
    /** The call; null = none (its screen closes). */
    val ui: StateFlow<Ui?> = _ui
    private var session: Session? = null

    /** Debug DemoMode only (src/debug): the scripted PC. */
    @Volatile internal var demo: LiveLink? = null

    /** A call is on here: another agent's ordinary call is only a quiet notification meanwhile. */
    val busy: Boolean get() = _ui.value?.let { it.state.joined && !it.over } == true

    private fun link(app: Context, pc: String): LiveLink = demo?.takeIf { BuildConfig.DEBUG } ?: PcLink(app, pc)

    // ---- from a PC ----

    /** `agent_call` with a live call in it. */
    fun onCall(context: Context, call: AgentCallBody) = main {
        val app = context.applicationContext
        val live = call.live ?: return@main
        val silence = silence(app)
        val cur = session
        when {
            cur != null && cur.id == live.id && cur.pc == call.pc ->
                if (!cur.state.joined && !cur.over && call.ring > cur.ring) { cur.ring = call.ring; cur.ringFor(call, silence) }
            // One call at a time on this phone: another PC's is a quiet invitation.
            busy -> { invite(app, call); scope.launch { link(app, call.pc).mode(live.id, LiveCalls.TEXT, null) } }
            else -> begin(Session(app, call.pc, call.pcName, live.id, call.id, call.agent, live.topic.ifBlank { call.title }, call.speech)).also { it.ring = call.ring }
                .ringFor(call, silence)
        }
    }

    /** `agent_call_end`: the ring is over (answered, declined or out of time somewhere). It never ends a call that is on. */
    fun onRingEnd(context: Context, pc: String, end: AgentCallEndBody) = main {
        Notifier.cancel(context.applicationContext, TAG_INVITE + "$pc/${end.id}", Notifier.ID_ITEM)
        session?.takeIf { it.pc == pc && it.msg == end.id && !it.state.joined }?.let { it.step(Event.RingOver); it.leaveIfIdle() }
    }

    /** It rang out on this phone ([AgentCallCenter] leaves the "missed call"). */
    fun onRangOut(pc: String, msg: String) = main {
        session?.takeIf { it.pc == pc && it.msg == msg }?.let { it.step(Event.RingOver); it.leaveIfIdle() }
    }

    /** Another call took the place of this one's ring. */
    fun onPushedAside(pc: String, msg: String) = main { session?.takeIf { it.pc == pc && it.msg == msg }?.aside() }

    // ---- the user ----

    /** Shows call [id] of PC [pc] (from the inbox, a notification). False = another call is on, which stays. */
    fun open(context: Context, pc: String, pcName: String, id: String, msg: String, agent: String, topic: String): Boolean {
        val cur = session
        if (cur != null && cur.id == id && cur.pc == pc) return true
        if (busy) return false
        val s = begin(Session(context.applicationContext, pc, pcName, id, msg, agent, topic, false))
        s.step(Event.Quiet(silence(s.app)))
        return true
    }

    /** Opens the screen of the live call behind inbox message [item]. False = another call is on. */
    fun show(context: Context, item: AgentItem): Boolean {
        val m = item.msg
        if (!open(context, item.pcId, item.pcName, m.live, m.id, m.agent, m.title)) return false
        context.startActivity(intent(context, item.pcId, item.pcName, m.live, m.id, m.agent, m.title))
        return true
    }

    fun answer(voice: Boolean) = main { session?.answer(voice) }
    fun toVoice() = main { session?.toVoice() }
    fun toText() = main { session?.step(Event.TapText) }
    fun say(text: String) = main { session?.say(text, spoken = false, interrupted = false) }
    fun drop(cid: String) = main { session?.let { it.out(it.outbox.drop(cid)) } }
    fun mute(on: Boolean) = main { session?.let { it.talk.mute(on); _ui.update { u -> u?.copy(muted = on) } } }
    fun speaker(on: Boolean) = main { session?.let { it.talk.setSpeaker(on); _ui.update { u -> u?.copy(speaker = on) } } }

    /** Ends the call, or declines it while it isn't joined. */
    fun hangUp() = main { session?.hangUp() }

    /** "Hang up", "End" or "Decline" on a notification, maybe of a process that went away meanwhile. */
    suspend fun hangUp(context: Context, pc: String, id: String) = withContext(Dispatchers.Main.immediate) {
        val app = context.applicationContext
        val s = session
        if (s != null && s.pc == pc && s.id == id) hangUp()
        else {
            if (s == null) Notifier.cancel(app, TAG_TEXT, Notifier.ID_LIVE)
            val r = link(app, pc).end(id)
            // The invitation stays when the PC couldn't be told.
            if (r is ApiResult.Ok) Notifier.cancel(app, TAG_INVITE + "$pc/${r.value.msg}", Notifier.ID_ITEM)
        }
    }

    /** The screen of the call shows / is gone. */
    fun screen(on: Boolean) = main {
        session?.let {
            it.visible = on
            it.noted = null
            if (on) { it.poll(); Notifier.cancel(it.app, TAG_TEXT, Notifier.ID_LIVE) } else { it.textNotification(); it.leaveIfIdle() }
        }
    }

    /** The screen was closed for good: a call that is over is forgotten. */
    fun closed() = main { session?.takeIf { it.over }?.forget() }

    /** Everything ends here: Orbithread or AI agents turned off, or ([pc]) that PC unpaired. The PC is told when it still can be. */
    fun stop(pc: String? = null) = main {
        val s = session?.takeIf { pc == null || it.pc == pc } ?: return@main
        val tell = s.state.joined && !s.over
        s.step(Event.Gone)
        s.forget()
        if (tell) scope.launch { withTimeoutOrNull(3000) { link(s.app, s.pc).end(s.id) } }
    }

    /** Android refused the microphone service, or ended it. */
    fun serviceGone() = main { session?.step(Event.CantTalk(NoVoice.Service)) }

    private fun main(block: () -> Unit) { scope.launch { block() } }

    private fun begin(s: Session): Session {
        session?.forget()
        session = s
        _ui.value = Ui(s.pc, s.pcName, s.id, s.msg, s.agent, s.topic)
        s.begin()
        return s
    }

    private fun silence(app: Context): Silence = LiveCalls.silence(AgentCallCenter.ringerMode(app), AgentCallCenter.dnd(app))

    /** One call, from its ring (or from being opened) until it is forgotten. */
    private class Session(
        val app: Context, val pc: String, val pcName: String, val id: String, val msg: String, val agent: String, val topic: String,
        private val speechSaid: Boolean,
    ) : LiveTalk.Host {
        private val job = SupervisorJob()
        private val scope = CoroutineScope(job + Dispatchers.Main.immediate)
        private val link = link(app, pc)
        val talk = LiveTalk(app, this)
        var state = LiveCalls.State()
            private set
        private var view: LiveCallView? = null
        var outbox = LiveOutbox()
            private set
        var ring = 0
        var visible = false
        private var call: AgentCallBody? = null
        private var self = ""
        /** The last agent line handed to the voice; null = the voice starts with what isn't answered yet. */
        private var readTo: Int? = null
        private var polling: Job? = null
        private var sending: Job? = null
        private var hanging = false
        private var full = false
        private var fullAt = -1
        private var reached = now()
        private val tells = Channel<Effect>(Channel.UNLIMITED)
        private var waiting = 0
        val over: Boolean get() = state.phase == Phase.Ended

        private fun now() = SystemClock.elapsedRealtime()
        private fun show(change: (Ui) -> Ui) { if (session === this) _ui.update { u -> u?.let(change) } }

        private val quiet = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) {
                if (!dev.orbit.shared.OrbitOff.off) step(Event.Quiet(silence(app)))
            }
        }

        fun begin() {
            ContextCompat.registerReceiver(app, quiet, IntentFilter(AudioManager.RINGER_MODE_CHANGED_ACTION).apply {
                addAction(NotificationManager.ACTION_INTERRUPTION_FILTER_CHANGED)
            }, ContextCompat.RECEIVER_EXPORTED) // both come from the system
            scope.launch { for (e in tells) { waiting--; tell(e) } }
            scope.launch {
                OrbitSettings.get(app).data.map { it.readAgentCalls }.distinctUntilChanged().collect { talk.reads = it }
            }
        }

        fun ringFor(call: AgentCallBody, silence: Silence) {
            this.call = call
            step(Event.Ring(silence, call.live?.quiet == true))
            if (state.phase != Phase.Ringing) return
            if (AgentCallCenter.ringLive(app, call)) poll() else aside()
        }

        /** Another agent's call rings here now: this one waits as a quiet notification. */
        fun aside() {
            if (state.phase != Phase.Ringing) return
            step(Event.RingOver)
            call?.let { invite(app, it) }
        }

        /** Not joined and not on screen: nothing more to follow (the notifications still open it). */
        fun leaveIfIdle() { if (!visible && (over || (!state.joined && state.phase != Phase.Ringing))) forget() }

        fun forget() {
            if (session === this) { session = null; _ui.value = null }
            runCatching { app.unregisterReceiver(quiet) }
            talk.close()
            LiveCallService.stop(app)
            Notifier.cancel(app, TAG_TEXT, Notifier.ID_LIVE)
            job.cancel()
        }

        // ---- the state and what it asks for ----

        private val events = ArrayDeque<Event>()
        private var stepping = false

        /** One event after the other: what an effect causes waits until all effects of the step before it are out. */
        fun step(e: Event) {
            events += e
            if (stepping) return
            stepping = true
            try { while (events.isNotEmpty()) one(events.removeFirst()) } finally { stepping = false }
        }

        private fun one(e: Event) {
            val was = state
            val (new, effects) = LiveCalls.next(state, e)
            state = new
            if (new != was) show { it.copy(state = new, problem = if (new.phase != was.phase) null else it.problem,
                joinedAt = if (new.joined && it.joinedAt == 0L) System.currentTimeMillis() else it.joinedAt) }
            effects.forEach(::act)
            if (over && was.phase != Phase.Ended) ended()
            else if (new.phase == Phase.Text && was.phase != Phase.Text) textNotification()
        }

        private fun act(e: Effect) {
            when (e) {
                Effect.StopRing -> {
                    AgentCallCenter.liveRingOver(app, pc, msg, missed = state.end == "missed")
                    Notifier.cancel(app, TAG_INVITE + "$pc/$msg", Notifier.ID_ITEM)
                }
                Effect.Invite -> call?.let { invite(app, it) }
                Effect.StartVoice -> {
                    readTo = if (readTo == null) null else view?.last
                    if (!LiveCallService.start(app)) step(Event.CantTalk(NoVoice.Service))
                    else { talk.start(speech()); feed() }
                }
                Effect.ResumeVoice -> { talk.resume(); feed() }
                Effect.HoldVoice -> talk.hold()
                Effect.StopVoice -> {
                    talk.stop()
                    LiveCallService.stop(app)
                    show { it.copy(hearing = "", speaking = false, listening = false) }
                }
                is Effect.Join, is Effect.Tell -> { waiting++; tells.trySend(e) }
                Effect.End -> LiveCallCenter.scope.launch { // it outlives this call's own jobs
                    for (i in 1..5) {
                        val r = link.end(id)
                        if (r is ApiResult.Ok || !LiveOutbox.again((r as ApiResult.Err).code)) break
                        delay(2000L * i)
                    }
                }
            }
        }

        private fun speech() = view?.speech ?: speechSaid

        private fun ended() {
            polling?.cancel()
            sending?.cancel()
            out(outbox.refuse("Not sent: the call is over"))
            Notifier.cancel(app, TAG_TEXT, Notifier.ID_LIVE)
            leaveIfIdle()
        }

        /** Joins, and says how this phone takes part, one after the other; only the newest word counts. */
        private suspend fun tell(e: Effect) {
            var tries = 0
            while (!over) {
                if (waiting > 0 && e is Effect.Tell) return // something newer is to be said
                val r = when (e) {
                    is Effect.Join -> link.join(id, e.mode)
                    is Effect.Tell -> link.mode(id, e.mode, e.why)
                    else -> return
                }
                when (r) {
                    is ApiResult.Ok -> {
                        online(true)
                        take(r.value)
                        // The user tapped on meanwhile: the answer to the newest word counts.
                        if (waiting == 0 || r.value.over) step(Event.Joined(r.value, self()))
                        poll()
                        return
                    }
                    is ApiResult.Err -> when {
                        r.code == 404 -> { step(Event.Gone); return }
                        r.code == 409 -> { refused(e, r.message); return }
                        LiveOutbox.again(r.code) && ++tries < if (e is Effect.Join) 3 else 30 -> delay(minOf(700L * tries, 5000L))
                        e is Effect.Join -> { step(Event.JoinFailed(LiveCalls.errorText(r.code, r.message, pcName))); return }
                        (e as Effect.Tell).mode == LiveCalls.VOICE -> { step(Event.CantTalk(if (r.code == 0) NoVoice.Offline else NoVoice.Refused)); return }
                        else -> return
                    }
                }
            }
        }

        /** 409: it has ended, and the view says how; else the PC doesn't let this phone do that now. */
        private suspend fun refused(e: Effect, message: String) {
            val v = (link.view(id, 0, 0) as? ApiResult.Ok)?.value
            if (v != null) { take(v); step(Event.View(view ?: v, self())) }
            if (over || (waiting > 0 && e is Effect.Tell)) return
            if (e is Effect.Join) step(Event.JoinFailed(LiveCalls.errorText(409, message, pcName)))
            else if ((e as Effect.Tell).mode == LiveCalls.VOICE) step(Event.CantTalk(NoVoice.Refused))
        }

        private suspend fun self(): String {
            if (self.isEmpty()) self = OrbitSettings.get(app).phoneId()
            return self
        }

        // ---- following the call ----

        fun poll() {
            if (polling?.isActive == true || over) return
            polling = scope.launch {
                var failures = 0
                reached = now()
                while (!over && (visible || state.joined || state.phase == Phase.Ringing)) {
                    val v = view
                    val asked = now()
                    val whole = v == null || full
                    when (val r = link.view(id, if (whole) 0 else v!!.rev, if (whole) 0 else WAIT_S)) {
                        is ApiResult.Ok -> {
                            failures = 0
                            full = false
                            online(true)
                            take(r.value)
                            step(Event.View(view ?: r.value, self()))
                            step(Event.Quiet(silence(app)))
                            // never a tight loop, whatever the PC answers
                            if (view?.rev == v?.rev && now() - asked < 1000) delay(1000)
                        }
                        is ApiResult.Err -> {
                            if (r.code == 404) { step(Event.Gone); break }
                            failures++
                            if (r.code == 0) online(false) else show { it.copy(problem = LiveCalls.errorText(r.code, r.message, pcName)) }
                            if (state.phase == Phase.Voice && now() - reached > OFFLINE_MS) step(Event.CantTalk(NoVoice.Offline))
                            delay(minOf(1000L * failures, 5000L))
                        }
                    }
                }
            }
        }

        private fun online(on: Boolean) {
            if (on) reached = now()
            show { if (it.online == on) it else it.copy(online = on) }
        }

        private fun take(new: LiveCallView) {
            val v = LiveCalls.merge(view, new)
            if (v === view) return
            view = v
            if (LiveCalls.gap(v) && fullAt != v.rev) { full = true; fullAt = v.rev }
            outbox = outbox.settle(v)
            show { it.copy(view = v, agent = v.agent.ifBlank { it.agent }, topic = v.topic.ifBlank { it.topic }, unsent = outbox.lines) }
            feed()
            textNotification()
        }

        /** New agent lines go to the voice, each once. */
        private fun feed() {
            val v = view ?: return
            if (hanging) return
            if (state.phase != Phase.Voice && state.phase != Phase.Paused) { if (state.joined) readTo = v.last; return }
            val from = readTo ?: LiveCalls.readAfter(v)
            v.lines.filter { it.agent && it.seq > from }.forEach { talk.say(it.text, it.options) }
            readTo = v.lines.lastOrNull()?.seq ?: from
        }

        // ---- the user's side ----

        fun answer(voice: Boolean) = step(Event.Join(voice, if (voice) LiveTalk.cant(app, speech()) else null))

        fun toVoice() {
            val cant = LiveTalk.cant(app, speech())
            if (cant != null && state.silence == Silence.Loud) show { it.copy(problem = cant.text) } else step(Event.TapVoice)
        }

        fun say(text: String, spoken: Boolean, interrupted: Boolean) {
            if (over || text.isBlank()) return
            if (!state.joined) step(Event.Join(false))
            text.trim().chunked(LiveCalls.MAX_LINE).forEach { out(outbox.add(Unsent(UUID.randomUUID().toString(), it, spoken, interrupted))) }
            send()
        }

        fun out(o: LiveOutbox) { outbox = o; show { it.copy(unsent = o.lines) } }

        private fun send() {
            if (sending?.isActive == true) return
            sending = scope.launch {
                while (true) {
                    val l = outbox.next ?: break
                    delay(outbox.waitMs)
                    when (val r = link.line(id, LiveLineRequest(l.cid, l.text, l.spoken, l.interrupted))) {
                        is ApiResult.Ok -> {
                            out(outbox.sent(l.cid, r.value.seq).let { o -> view?.let(o::settle) ?: o })
                            show { it.copy(problem = null) }
                            poll()
                        }
                        is ApiResult.Err -> {
                            val why = LiveCalls.errorText(r.code, r.message, pcName)
                            out(outbox.failed(l.cid, r.code, why))
                            if (r.code != 0) show { it.copy(problem = why) }
                            if (r.code == 404 || r.code == 409) { full = true; polling?.cancel(); polling = null; poll() }
                        }
                    }
                }
            }
        }

        fun hangUp() {
            if (hanging || over) return
            hanging = true
            if (!state.joined) { step(Event.HangUp); return }
            show { it.copy(ending = true) }
            scope.launch {
                // "Do that, bye" and the red button: what was just said still goes out, but not for long.
                withTimeoutOrNull(LAST_WORDS_MS) {
                    talk.finish()
                    while (outbox.next != null) delay(50)
                }
                step(Event.HangUp)
            }
        }

        // ---- from the voice ----

        override fun onWords(text: String, interrupted: Boolean) = say(text, spoken = true, interrupted = interrupted)
        override fun onHearing(text: String) = show { it.copy(hearing = text) }
        override fun onSpeaking(on: Boolean) = show { it.copy(speaking = on) }
        override fun onListening(on: Boolean) = show { it.copy(listening = on) }
        override fun onProblem(text: String?) = show { it.copy(problem = text) }
        override fun onCantTalk(why: NoVoice) = step(Event.CantTalk(why))
        override fun onPhoneCall(on: Boolean) = step(Event.PhoneCall(on))
        override suspend fun writeDown(pcm: ByteArray) = link.speech(id, pcm)

        // ---- a text chat in the background ----

        var noted: String? = null

        /** The quiet notification of a text call whose screen isn't open: the agent's newest line. */
        fun textNotification() {
            if (visible || state.phase != Phase.Text || !state.joined) return
            val u = _ui.value ?: return
            val open = screenIntent(app, u.pc, u.pcName, u.id, u.msg, u.agent, u.topic)
            val last = view?.lines?.lastOrNull { it.agent }?.text ?: topic
            if (last == noted) return
            noted = last
            Notifier.post(app, TAG_TEXT, Notifier.ID_LIVE, Notifier.builder(app, Notifier.CH_LIVE)
                .setContentTitle("Chat with ${u.who}").setContentText(last.take(300))
                .setStyle(NotificationCompat.BigTextStyle().bigText(last.take(1000)))
                .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
                .setPublicVersion(Notifier.builder(app, Notifier.CH_LIVE).setContentTitle("Chat with ${u.who}").build())
                .setSilent(true).setOnlyAlertOnce(true).setOngoing(true)
                .setTimeoutAfter(35 * 60_000L) // the PC ends a quiet call after half an hour
                .setContentIntent(open)
                .addAction(R.drawable.ic_send, "Reply", open)
                .addAction(NotificationCompat.Action.Builder(R.drawable.ic_close, "End", endIntent(app, u.pc, u.id)).setAuthenticationRequired(true).build())
                .build())
        }
    }

    // ---- notifications and intents ----

    private const val TAG_INVITE = "live-invite:"
    private const val TAG_TEXT = "live-text"
    private const val WAIT_S = 25
    /** A voice call whose PC is out of reach this long goes on as text, without the microphone. */
    private const val OFFLINE_MS = 90_000L
    private const val LAST_WORDS_MS = 8000L

    /** "<agent> wants to talk": quiet, opens the call as a text chat (or to answer it, once the phone isn't silent). */
    private fun invite(app: Context, call: AgentCallBody) {
        val live = call.live ?: return
        val open = screenIntent(app, call.pc, call.pcName, live.id, call.id, call.agent, live.topic.ifBlank { call.title })
        val title = LiveCalls.wantsToTalk(call.agent)
        val b = Notifier.builder(app, Notifier.CH_LIVE)
            .setContentTitle(title)
            .setContentText(live.topic.ifBlank { call.title })
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setPublicVersion(Notifier.builder(app, Notifier.CH_LIVE).setContentTitle(title).build())
            .setSilent(true).setOnlyAlertOnce(true).setAutoCancel(true)
            .setContentIntent(open)
            .addAction(R.drawable.ic_send, "Open chat", open)
            .addAction(NotificationCompat.Action.Builder(R.drawable.ic_close, "Decline", endIntent(app, call.pc, live.id)).setAuthenticationRequired(true).build())
            .setTimeoutAfter(INVITE_MS)
        Notifier.post(app, TAG_INVITE + "${call.pc}/${call.id}", Notifier.ID_ITEM, b.build())
    }

    /** How long the PC keeps an invitation open. */
    private const val INVITE_MS = 30 * 60_000L

    /** The running voice call's notification (Android's own call style where it has one), for [LiveCallService]. */
    internal fun voiceNotification(app: Context, u: Ui): android.app.Notification {
        val person = Person.Builder().setName(u.who).setImportant(true).build()
        val text = when {
            u.ending -> "Ending the call…"
            u.state.phase == Phase.Paused -> "Paused while the phone is in a call"
            u.muted -> "Muted"
            else -> "On a call with you"
        }
        return Notifier.builder(app, Notifier.CH_LIVE)
            .setContentTitle(u.who).setContentText(text)
            .setCategory(NotificationCompat.CATEGORY_CALL)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC) // who and how long, never what is said
            .setSilent(true).setOnlyAlertOnce(true).setOngoing(true)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .setUsesChronometer(true).setShowWhen(true).setWhen(if (u.joinedAt > 0) u.joinedAt else System.currentTimeMillis())
            .setContentIntent(screenIntent(app, u.pc, u.pcName, u.id, u.msg, u.agent, u.topic))
            .setStyle(NotificationCompat.CallStyle.forOngoingCall(person, endIntent(app, u.pc, u.id)))
            .addAction(R.drawable.ic_mic, if (u.muted) "Unmute" else "Mute", Notifier.broadcast(app, ActionReceiver.LIVE_CALL_MUTE))
            .build()
    }

    private fun endIntent(app: Context, pc: String, id: String): PendingIntent =
        Notifier.broadcast(app, ActionReceiver.LIVE_CALL_END, mapOf(ActionReceiver.EXTRA_FROM to pc, ActionReceiver.EXTRA_ID to id))

    /** [answered]: "Answer" on the ringing notification, which answers as soon as the screen shows. */
    fun intent(context: Context, pc: String, pcName: String, id: String, msg: String, agent: String, topic: String, answered: Boolean = false): Intent =
        Intent(context, LiveCallActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_NO_USER_ACTION)
            .putExtra(EXTRA_PC, pc).putExtra(EXTRA_PC_NAME, pcName).putExtra(EXTRA_ID, id).putExtra(EXTRA_MSG, msg)
            .putExtra(EXTRA_AGENT, agent).putExtra(EXTRA_TOPIC, topic).putExtra(EXTRA_ANSWERED, answered)

    fun screenIntent(app: Context, pc: String, pcName: String, id: String, msg: String, agent: String, topic: String, answered: Boolean = false): PendingIntent =
        PendingIntent.getActivity(app, "live:$pc/$id:$answered".hashCode(), intent(app, pc, pcName, id, msg, agent, topic, answered),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)

    fun screenIntent(app: Context, call: AgentCallBody, answered: Boolean = false): PendingIntent {
        val live = call.live!!
        return screenIntent(app, call.pc, call.pcName, live.id, call.id, call.agent, live.topic.ifBlank { call.title }, answered)
    }

    const val EXTRA_PC = "pc"
    const val EXTRA_PC_NAME = "pcName"
    const val EXTRA_ID = "live"
    const val EXTRA_MSG = "msg"
    const val EXTRA_AGENT = "agent"
    const val EXTRA_TOPIC = "topic"
    const val EXTRA_ANSWERED = "answered"
}
