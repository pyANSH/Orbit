// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.sync

import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.media.AudioManager
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import androidx.core.content.ContextCompat
import dev.orbit.app.data.LiveEvents
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.find.AccessoryRinger
import dev.orbit.app.find.Ringer
import dev.orbit.app.media.PhoneMedia
import dev.orbit.app.msg.Messenger
import dev.orbit.app.notify.Notifier
import dev.orbit.app.phonelink.PhoneControls
import dev.orbit.app.phonelink.PhoneLink
import dev.orbit.shared.DndSyncBody
import dev.orbit.shared.EchoGuard
import dev.orbit.shared.MediaControl
import dev.orbit.shared.MediaSyncBody
import dev.orbit.shared.Msg
import dev.orbit.shared.Msgs
import dev.orbit.shared.PlaySnap
import dev.orbit.shared.PlayStarts
import dev.orbit.shared.SyncMsgs
import dev.orbit.shared.SyncSettingsBody
import dev.orbit.shared.bodyAs
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch

/**
 * Cross-device sync on the phone (docs/SYNC.md §1, §3, §4): media sync (a local, user-initiated play-start pauses the
 * other devices; their play-starts pause this phone), Do Not Disturb sync and the two flags themselves. Outgoing
 * messages go to `*` through the PCs (Messenger) and directly to each paired phone (phone link); the receiving side
 * dedupes by Msg id (MessageHandler). Changes Orbit makes itself (a remote `media_control`, an applied `dnd_sync`, a
 * paired phone's `dnd` action) are remembered for [SyncMsgs.ECHO_MS] and never re-broadcast. Never resumes anything.
 */
object DeviceSync {
    private const val MEDIA = "media"
    private const val DND = "dnd"
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val main = Handler(Looper.getMainLooper())
    private val echo = EchoGuard()
    @Volatile private var started = false
    /** Epoch ms of this phone's latest play-start (any cause); null = none seen (playing since before Orbit watched). */
    @Volatile private var lastLocalStart: Long? = null
    @Volatile private var lastDnd: Boolean? = null
    /** Epoch ms of the newest DND change seen here (local, or applied from dnd_sync / dnd_set): older dnd_sync is ignored. */
    @Volatile private var lastDndAt: Long? = null
    /** Cached flags (PhoneHost reads them synchronously for the phone-link status). */
    @Volatile var dndSyncOn = false
        private set

    private val dndReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            if (intent.action == NotificationManager.ACTION_INTERRUPTION_FILTER_CHANGED) onDndChanged(context.applicationContext)
        }
    }

    /** Once per process (OrbitApp): the DND listener and the flag cache. */
    fun start(context: Context) {
        val app = context.applicationContext
        synchronized(this) { if (started) return; started = true }
        lastDnd = PhoneControls.dnd(app)
        runCatching {
            ContextCompat.registerReceiver(app, dndReceiver, IntentFilter(NotificationManager.ACTION_INTERRUPTION_FILTER_CHANGED),
                ContextCompat.RECEIVER_NOT_EXPORTED) // a system broadcast: delivered to non-exported receivers
        }
        scope.launch { OrbitSettings.get(app).data.collect { dndSyncOn = it.syncDnd } }
    }

    // --- flags (sync_settings) ---

    /** The user flipped a sync switch here: stored as newest and broadcast so every device shows the same state. */
    suspend fun setFlags(context: Context, media: Boolean, dnd: Boolean) {
        val app = context.applicationContext
        val settings = OrbitSettings.get(app)
        val at = maxOf(System.currentTimeMillis(), settings.snapshot().syncAt + 1)
        if (!settings.setSyncFlags(media, dnd, at)) return
        if (dnd) lastDnd = PhoneControls.dnd(app)
        broadcast(app) { Messenger.create(app, SyncMsgs.SYNC_SETTINGS, Msgs.ALL, SyncSettingsBody(media, dnd, SyncMsgs.stamp(at))) }
    }

    // --- echo marks ---

    /** Orbit itself is about to change this phone's playback (remote media_control, a paired phone's control). */
    fun markRemoteMedia() = echo.mark(MEDIA, System.currentTimeMillis())

    /** Orbit itself is about to change Do Not Disturb / the ringer (applied dnd_sync, a paired phone's control). */
    fun markRemoteDnd() = echo.mark(DND, System.currentTimeMillis())

    // --- media sync, sending side ---

    /**
     * From [PhoneMedia] (main thread) on every change after the first: a play-start ([PlayStarts]) that Orbit didn't
     * cause and that still plays [SyncMsgs.PLAY_CONFIRM_MS] later is broadcast as `media_sync` while the flag is on.
     */
    fun onLocalMedia(context: Context, prev: PlaySnap?, cur: PlaySnap?) {
        if (dev.orbit.shared.OrbitOff.off || !dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.MEDIA) || !PlayStarts.isStart(prev, cur)) return
        val now = System.currentTimeMillis()
        lastLocalStart = now
        if (echo.active(MEDIA, now)) return
        val app = context.applicationContext
        val pkg = cur?.pkg
        main.postDelayed({
            val m = PhoneMedia.current()
            if (m?.playing != true || PhoneMedia.currentPackage() != pkg || lastLocalStart != now) return@postDelayed
            if (ownSound() || inCall(app)) return@postDelayed // Orbit's tones and calls are not media (SYNC §3)
            scope.launch {
                val s = OrbitSettings.get(app).snapshot()
                if (!s.syncMedia) return@launch
                val body = MediaSyncBody(s.phoneId.ifEmpty { OrbitSettings.get(app).phoneId() }, m.app.take(200).ifBlank { null },
                    m.title?.take(300), SyncMsgs.stamp(now))
                broadcast(app) { Messenger.create(app, SyncMsgs.MEDIA_SYNC, Msgs.ALL, body) }
            }
        }, SyncMsgs.PLAY_CONFIRM_MS)
    }

    private fun ownSound(): Boolean = Ringer.isRinging || AccessoryRinger.isRinging

    private fun inCall(ctx: Context): Boolean {
        if (LiveEvents.ownCall.value != null) return true
        val mode = runCatching { ctx.getSystemService(AudioManager::class.java)?.mode }.getOrNull()
        return mode == AudioManager.MODE_IN_CALL || mode == AudioManager.MODE_IN_COMMUNICATION || mode == AudioManager.MODE_RINGTONE
    }

    // --- Do Not Disturb, sending side ---

    private fun onDndChanged(app: Context) {
        if (dev.orbit.shared.OrbitOff.off || !dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.SYNC)) return // Turn Orbit off, Sync off: nothing is sent (on again: the next report says it)
        val on = PhoneControls.dnd(app) ?: return
        val prev = lastDnd
        lastDnd = on
        if (prev == on) return // e.g. priority → alarms only: still "on"
        PhoneControls.onChange?.invoke() // paired phones see it
        OrbitRepository.get(app).selfChanged() // PCs see it (Report.dnd)
        val now = System.currentTimeMillis()
        if (echo.active(DND, now)) return
        lastDndAt = now
        scope.launch {
            val s = OrbitSettings.get(app).snapshot()
            if (!s.syncDnd) return@launch
            val body = DndSyncBody(on, s.phoneId.ifEmpty { OrbitSettings.get(app).phoneId() }, SyncMsgs.stamp(now))
            broadcast(app) { Messenger.create(app, SyncMsgs.DND_SYNC, Msgs.ALL, body) }
        }
    }

    // --- receiving side (MessageHandler, after dedupe and the sender check) ---

    suspend fun onMessage(context: Context, m: Msg, selfId: String) {
        val app = context.applicationContext
        val settings = OrbitSettings.get(app)
        val now = System.currentTimeMillis()
        when (m.type) {
            SyncMsgs.SYNC_SETTINGS -> {
                val b = m.bodyAs<SyncSettingsBody>()?.takeIf { SyncMsgs.valid(it) } ?: return
                val at = SyncMsgs.atMs(b.at, now) ?: return
                if (settings.setSyncFlags(b.media, b.dnd, at) && b.dnd) lastDnd = PhoneControls.dnd(app)
            }
            SyncMsgs.MEDIA_SYNC -> {
                val b = m.bodyAs<MediaSyncBody>()?.takeIf { SyncMsgs.valid(it) } ?: return
                if (b.device == selfId || !settings.snapshot().syncMedia) return
                val at = SyncMsgs.atMs(b.at, now) ?: return
                val playing = PhoneMedia.current()?.playing == true
                if (!SyncMsgs.shouldPause(playing, lastLocalStart, at)) return
                markRemoteMedia()
                PhoneMedia.control(app, MediaControl.PAUSE)
            }
            SyncMsgs.DND_SYNC -> {
                val b = m.bodyAs<DndSyncBody>()?.takeIf { SyncMsgs.valid(it) } ?: return
                if (b.device == selfId || !settings.snapshot().syncDnd) return
                val at = SyncMsgs.atMs(b.at, now) ?: return
                if (!SyncMsgs.dndApplies(lastDndAt, at)) return
                lastDndAt = at
                applyDnd(app, b.on, null)
            }
        }
    }

    /**
     * `dnd_set` from a PC dashboard (SYNC §3 "Extra message"): the user switched this phone's DND there. It counts as
     * the user's own change here — not echo-suppressed — so with "Sync Do Not Disturb" on, the filter-changed listener
     * sends `dnd_sync` for it (the PC doesn't broadcast it).
     */
    fun onDndSet(context: Context, on: Boolean, from: String) = applyDnd(context.applicationContext, on, from, fromSync = false)

    /** [fromSync]: applied from a received `dnd_sync` → remembered for [SyncMsgs.ECHO_MS] and never re-broadcast. */
    private fun applyDnd(app: Context, on: Boolean, askedBy: String?, fromSync: Boolean = true) {
        if (!PhoneControls.dndAccess(app)) { needAccess(app, on, askedBy); return }
        if (PhoneControls.dnd(app) == on) return
        val nm = app.getSystemService(NotificationManager::class.java) ?: return
        if (fromSync) markRemoteDnd()
        runCatching {
            nm.setInterruptionFilter(if (on) NotificationManager.INTERRUPTION_FILTER_PRIORITY else NotificationManager.INTERRUPTION_FILTER_ALL)
        }.onFailure { needAccess(app, on, askedBy) }
    }

    /** Never fail silently (SYNC §4): say why this phone didn't follow, with the system screen one tap away. */
    private fun needAccess(app: Context, on: Boolean, askedBy: String?) {
        val pi = PendingIntent.getActivity(app, 0x646e64, Intent(Settings.ACTION_NOTIFICATION_POLICY_ACCESS_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val n = Notifier.builder(app, Notifier.CH_RECEIVED)
            .setContentTitle("Allow Do Not Disturb access to sync")
            .setContentText(if (askedBy != null) "$askedBy asked to turn Do Not Disturb ${if (on) "on" else "off"} here. Tap to allow Orbithread to switch it."
                else "Another device turned Do Not Disturb ${if (on) "on" else "off"}. Tap to let Orbithread follow it.")
            .setAutoCancel(true)
            .setOnlyAlertOnce(true)
            .setContentIntent(pi)
            .build()
        Notifier.post(app, "dnd_access", Notifier.ID_ITEM, n)
    }

    // --- transport ---

    /** To `*` through the PCs and straight to every paired phone, in parallel; both best effort (the receivers dedupe). */
    private fun broadcast(app: Context, build: suspend () -> Msg) {
        scope.launch {
            val m = runCatching { build() }.getOrNull() ?: return@launch
            coroutineScope {
                launch { runCatching { Messenger.sendViaPc(app, m) } }
                launch { runCatching { PhoneLink.get(app).broadcastMsg(m) } }
            }
        }
    }
}
