// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.control

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.SystemClock
import androidx.core.app.NotificationCompat
import dev.orbit.app.R
import dev.orbit.app.data.AgentEntry
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.notify.Notifier
import dev.orbit.app.ui.MainActivity
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Control
import dev.orbit.shared.ControlBody
import dev.orbit.shared.ControlLines
import dev.orbit.shared.ControlRules
import dev.orbit.shared.Msg
import dev.orbit.shared.OrbitApi
import dev.orbit.shared.OrbitOff
import dev.orbit.shared.bodyAs
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.BufferOverflow
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicInteger

/**
 * The control stream, phone side (CTRL-CONTRACT 4, 6): a paired PC's inbox message `control` makes the phone open
 * `GET /api/control/stream` to that PC over the same link it uses for everything else (the PC's pinned TLS on the home
 * network, or Tailscale), read its lines as they come and hand them to [ControlService]; answers go back one by one
 * with `POST /api/control/reply`. One stream at a time: a second PC's stream replaces the first, and a new one from the
 * same PC replaces the old. A stream with no line for 5 s is dead and dropped (any finger lifted). While a PC controls
 * the phone an ongoing notification names it, with Stop: Stop closes the stream and the screen capture and refuses that
 * PC's `open` and `screen` for a minute.
 *
 * The phone acts only on lines of a stream it opened itself, to a PC it is paired with.
 */
object ControlLink {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    private class Session(val pcId: String, val pcName: String, val gen: Int) {
        @Volatile var job: Job? = null
        @Volatile var api: OrbitApi? = null
        @Volatile var live = false
        /** elapsedRealtime of the last line from the PC (its start until the first one) */
        @Volatile var lastLineAt = SystemClock.elapsedRealtime()
        /** elapsedRealtime of the last `busy` this stream's PC heard (null: none) */
        @Volatile var lastBusyAt: Long? = null
        val replies = Channel<String>(64, BufferOverflow.DROP_OLDEST)
    }

    private val gens = AtomicInteger()
    @Volatile private var current: Session? = null
    private val refusedUntil = ConcurrentHashMap<String, Long>()
    private val lock = Any()

    /** The pointer's size the PC asked for on this stream (0 = the phone's own): it ends with the stream. */
    @Volatile var pointerSize = 0
        private set

    /** The PC that controls this phone through a stream now, or null. */
    val controllingPc: String? get() = current?.takeIf { it.live }?.pcId
    /** Its name as paired. */
    val controllingName: String? get() = current?.takeIf { it.live }?.pcName

    /** Msg `control` from paired PC [pc] (the caller checked `from` and `to`). */
    fun onMessage(ctx: Context, m: Msg, pc: AgentEntry) {
        if (OrbitOff.off) return
        val b = m.bodyAs<ControlBody>() ?: return
        val app = ctx.applicationContext
        val screen = Control.screenAsk(b.screen)
        if (b.open != true && screen == null) return
        if (refused(pc.id)) {
            busy(app, pc.id, "Stopped on the phone a moment ago. Try again in a minute.")
            return
        }
        if (screen != null) ControlCapture.request(app, pc, screen)
        when (ControlRules.onWake(ControlState.refresh(app))) {
            ControlRules.Wake.OPEN -> open(app, pc)
            // Turned on, and Android is (re)binding it: wait for it a moment instead of saying it's off.
            ControlRules.Wake.WAIT -> scope.launch {
                ControlLog.w("${pc.id} wants control; waiting for Android to start the service")
                val s = ControlState.awaitConnected(app, ControlRules.BIND_GRACE_MS)
                if (s == ControlRules.Service.ON) open(app, pc) else notNow(app, pc, b.open == true, screen == null, s)
            }
            else -> notNow(app, pc, b.open == true, screen == null, ControlState.status.value)
        }
    }

    /** The service can't take a PC's control now: the PC hears why; the person sees what helps (at most every 10 min). */
    private fun notNow(app: Context, pc: AgentEntry, open: Boolean, tellPc: Boolean, s: ControlRules.Service) {
        if (s == ControlRules.Service.ON) return open(app, pc)
        val notRunning = s == ControlRules.Service.NOT_RUNNING
        if (open) offNotice(app, notRunning)
        val why = ControlRules.busyWhy(s, OrbitOff.off) ?: ControlRules.SERVICE_OFF
        if (tellPc) busy(app, pc.id, why)
    }

    /** `busy` to [pcId] outside a stream's lines, logged with its reason. */
    private fun busy(app: Context, pcId: String, why: String) {
        ControlLog.w("busy to $pcId: $why")
        scope.launch { reply(app, pcId, ControlLines.busy(why)) }
    }

    /**
     * Opens the stream to [pc]. One that exists to the same PC is kept while it runs and heard a line lately; one
     * that heard nothing for the dead-stream time (stuck on a connection the PC already closed: a switch, a network
     * change) is replaced ([ControlRules.keepSession]).
     */
    private fun open(app: Context, pc: AgentEntry) {
        val s = synchronized(lock) {
            val cur = current
            if (cur != null) {
                val quiet = SystemClock.elapsedRealtime() - cur.lastLineAt
                if (ControlRules.keepSession(cur.pcId == pc.id, cur.job?.isActive == true, quiet)) return
                if (cur.pcId == pc.id && cur.job?.isActive == true) ControlLog.w("stream to ${pc.id} heard nothing for ${quiet / 1000} s: replaced")
            }
            Session(pc.id, pc.name, gens.incrementAndGet()).also { current = it; pointerSize = 0; cur?.job?.cancel() }
        }
        ControlLog.w("opening the control stream to ${pc.id}")
        s.job = scope.launch { run(app, s) }
    }

    private suspend fun run(app: Context, s: Session) {
        try {
            val api = OrbitRepository.get(app).agentClient(s.pcId, 5000)
            if (api == null) { ControlLog.w("can't reach ${s.pcId} for the control stream"); return }
            s.api = api
            // the replies, one at a time in order; ends once the stream ended and what was queued went out
            scope.launch { for (j in s.replies) api.controlReply(j) }
            val r = api.controlStream { line -> onLine(app, s, line) }
            ControlLog.w("control stream to ${s.pcId} ended" + if (r is ApiResult.Err) ": ${r.code} ${r.message}" else "")
        } finally {
            end(app, s)
        }
    }

    private fun end(app: Context, s: Session) {
        s.live = false
        s.replies.close()
        val wasCurrent = synchronized(lock) { (current === s).also { if (it) { current = null; pointerSize = 0 } } }
        // lift any finger and let go of keys: a newer stream starts from nothing too
        ControlService.instance?.releaseAll()
        if (wasCurrent) ControlNotice.update(app)
    }

    private fun onLine(app: Context, s: Session, raw: String) {
        if (current !== s) throw java.io.IOException("replaced")
        s.lastLineAt = SystemClock.elapsedRealtime()
        val say: (String) -> Unit = { s.replies.trySend(it) }
        val svc = ControlService.instance
        if (OrbitOff.off || svc == null) {
            val state = if (OrbitOff.off) ControlRules.Service.OFF else ControlState.refresh(app)
            val why = ControlRules.busyWhy(state, OrbitOff.off)
            val l = ControlLines.parse(raw)
            if (l is ControlLines.PointerSize) pointerSize = l.n // kept for when the service is there
            if (why == null) {
                // Android is (re)starting the service: the stream stays good; what it says to do is lost meanwhile
                if (l is ControlLines.Ping) say(ControlLines.pong(l.n))
                return
            }
            // the PC brings its mouse back and asks again later; it hears why every couple of seconds, not once per line
            val now = SystemClock.elapsedRealtime()
            if (ControlRules.busyDue(s.lastBusyAt?.let { now - it })) {
                s.lastBusyAt = now
                ControlLog.w("busy to ${s.pcId}: $why")
                say(ControlLines.busy(why))
            }
            return
        }
        if (!s.live) { s.live = true; ControlLog.w("control stream to ${s.pcId} is live"); ControlNotice.update(app) }
        val l = ControlLines.parse(raw)
        // a securely locked phone: nothing the PC sends acts on the screen (the service checks again as it acts)
        if (ControlRules.refusedWhenLocked(l) && svc.lockedSecurely()) { svc.refuseLocked(say); return }
        when (l) {
            is ControlLines.Pointer -> svc.pointer(l.x, l.y, l.buttons, say)
            ControlLines.Hide -> svc.hide()
            is ControlLines.PointerSize -> { pointerSize = l.n; svc.pointerSizeChanged() }
            is ControlLines.Wheel -> svc.wheel(l.dx, l.dy, say)
            is ControlLines.Key -> svc.key(l.code, l.up, say)
            is ControlLines.Text -> svc.text(l.text, say)
            is ControlLines.Touch -> svc.touch(l.action, l.x, l.y, say)
            is ControlLines.NamedKey -> svc.namedKey(l.name, say)
            is ControlLines.Clip -> if (!ControlService.setClip(app, l.text)) say(ControlLines.error("The phone's clipboard didn't take it"))
            ControlLines.ClipGet -> say(ControlLines.clip(svc.clipText()))
            is ControlLines.Ping -> say(ControlLines.pong(l.n))
            ControlLines.ScreenStop -> ControlCapture.stop(app, s.pcId)
            is ControlLines.Bad -> if (l.reply) say(ControlLines.error(l.message))
            is ControlLines.Hello, ControlLines.Blank, is ControlLines.Unknown -> Unit
        }
    }

    /** One reply to [pcId] outside a stream (a refusal before one opens, a capture's error). */
    internal suspend fun reply(app: Context, pcId: String, json: String) {
        val cur = current
        if (cur != null && cur.pcId == pcId && cur.replies.trySend(json).isSuccess) return
        runCatching { OrbitRepository.get(app).callAgentById(pcId, 5000) { controlReply(json) } }
    }

    /**
     * The current service instance went away. Turned off in Android's settings: the PC hears it and the stream ends.
     * Still turned on (Android is rebinding it): the stream stays; its lines wait for the new instance
     * ([ControlRules.Service.STARTING]), and if none comes the PC hears why ([onLine]).
     */
    fun serviceGone(ctx: Context) {
        val s = current ?: return
        if (ControlState.enabledInSettings(ctx)) {
            ControlLog.w("service went away while turned on: keeping the stream to ${s.pcId} for Android to start it again")
            return
        }
        val why = "Control from your PC was turned off on the phone"
        s.lastBusyAt = SystemClock.elapsedRealtime()
        ControlLog.w("busy to ${s.pcId}: $why")
        s.replies.trySend(ControlLines.busy(why))
        scope.launch { kotlinx.coroutines.delay(500); s.job?.cancel() } // the busy reply first
    }

    /** The person's Stop (the notification): the stream and the capture end, that PC is refused for a minute. */
    fun stopByPerson(ctx: Context) {
        val app = ctx.applicationContext
        val pcs = listOfNotNull(current?.pcId, ControlCapture.pcId)
        val until = SystemClock.elapsedRealtime() + Control.REFUSE_AFTER_STOP_MS
        pcs.forEach { refusedUntil[it] = until }
        val s = current
        if (s != null) {
            ControlLog.w("busy to ${s.pcId}: Stopped on the phone")
            s.replies.trySend(ControlLines.busy("Stopped on the phone"))
            scope.launch { kotlinx.coroutines.delay(500); s.job?.cancel() }
        }
        ControlCapture.stop(app, null)
        ControlService.instance?.releaseAll()
        ControlNotice.update(app)
    }

    /** Turn Orbit off: everything ends at once; the PC is told it's busy (the one request allowed while off). */
    fun stopAll(ctx: Context) {
        val app = ctx.applicationContext
        val s = current ?: return ControlCapture.stop(app, null)
        val api = s.api
        current = null
        s.job?.cancel()
        ControlService.instance?.releaseAll()
        ControlCapture.stop(app, null)
        if (api != null) scope.launch {
            ControlLog.w("busy to ${s.pcId}: ${ControlRules.ORBIT_OFF}")
            withContext(OrbitOff.Bypass) { runCatching { api.controlReply(ControlLines.busy(ControlRules.ORBIT_OFF)) } }
        }
        ControlNotice.update(app)
    }

    /** Unpair: that PC's stream and capture end. */
    fun stopFor(ctx: Context, pcId: String) {
        if (current?.pcId == pcId) current?.job?.cancel()
        if (ControlCapture.pcId == pcId) ControlCapture.stop(ctx.applicationContext, pcId)
    }

    private fun refused(pcId: String): Boolean {
        val until = refusedUntil[pcId] ?: return false
        if (SystemClock.elapsedRealtime() < until) return true
        refusedUntil.remove(pcId)
        return false
    }

    /**
     * "Your PC wants to control this phone", at most once every 10 minutes, saying what helps: "Turn on Control from
     * your PC" when it's off; when it is on but Android hasn't started it, turning it off and on again (never asking
     * for a switch the person already turned on).
     */
    private fun offNotice(app: Context, notRunning: Boolean) {
        val prefs = app.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val now = System.currentTimeMillis()
        val last = prefs.getLong(OFF_NOTICE_AT, 0L)
        if (now in last until last + Control.OFF_NOTICE_EVERY_MS) return
        prefs.edit().putLong(OFF_NOTICE_AT, now).apply()
        val n = Notifier.builder(app, Notifier.CH_CONFIRM)
            .setContentTitle("Your PC wants to control this phone")
            .setContentText(if (notRunning) "Control from your PC is on but not running. Turn it off and on again." else "Turn on Control from your PC")
            .setAutoCancel(true)
            .setTimeoutAfter(Control.OFF_NOTICE_EVERY_MS)
            .setContentIntent(openControl(app))
            .build()
        Notifier.post(app, "control-off", Notifier.ID_ITEM, n)
    }

    /** Orbit's "Control from your PC" (the Permissions page at its row). */
    fun openControl(ctx: Context): PendingIntent {
        val i = Intent(ctx, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            .putExtra(MainActivity.EXTRA_TAB, MainActivity.TAB_CONTROL)
        return PendingIntent.getActivity(ctx, "control".hashCode(), i, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    private const val PREFS = "orbit_control"
    private const val OFF_NOTICE_AT = "offNoticeAt"
}

/**
 * The ongoing "<PC> is controlling this phone" with Stop (CTRL-CONTRACT 6), while a stream is live. While the screen
 * is shared, the capture's own foreground notification says it instead (the same words and Stop).
 */
object ControlNotice {
    fun update(ctx: Context) {
        val app = ctx.applicationContext
        val name = ControlLink.controllingName
        if (name == null || ControlCapture.running) {
            Notifier.cancel(app, null, Notifier.ID_CONTROL)
            return
        }
        Notifier.post(app, null, Notifier.ID_CONTROL, build(app, name.ifBlank { "Your PC" }))
    }

    /** [screen]: the PC also sees this screen (the capture's notification). */
    fun build(ctx: Context, pcName: String, screen: Boolean = false) = Notifier.builder(ctx, Notifier.CH_CONTROL)
        .setContentTitle("$pcName is controlling this phone")
        .setContentText(if (screen) "It sees and uses this screen. Stop ends it." else "Its mouse and keyboard work on this phone. Stop ends it.")
        .setOngoing(true)
        .setOnlyAlertOnce(true)
        .setPriority(NotificationCompat.PRIORITY_LOW)
        .setCategory(NotificationCompat.CATEGORY_STATUS)
        .setContentIntent(ControlLink.openControl(ctx))
        .addAction(R.drawable.ic_close, "Stop", stopIntent(ctx))
        .build()

    fun stopIntent(ctx: Context): PendingIntent =
        PendingIntent.getBroadcast(ctx, 25, Intent(ctx, ControlStopReceiver::class.java).setAction(ACTION_STOP),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)

    const val ACTION_STOP = "dev.orbit.app.control.STOP"
}

/** The notification's Stop (not exported: only Orbit's own PendingIntent reaches it). */
class ControlStopReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        if (intent?.action == ControlNotice.ACTION_STOP) ControlLink.stopByPerson(context)
    }
}
