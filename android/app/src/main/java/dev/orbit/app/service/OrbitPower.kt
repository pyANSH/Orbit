// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.service

import android.content.ComponentName
import android.content.Context
import android.service.notification.NotificationListenerService
import android.service.quicksettings.TileService
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.edit
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.notify.OrbitNotificationListener
import dev.orbit.app.share.ClipboardTileService
import dev.orbit.app.quick.PcShotTileService
import dev.orbit.app.sync.SyncWorker
import dev.orbit.shared.OrbitOff
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.withContext

/**
 * "Turn Orbit off" (docs/FEATURES.md, PROTOCOL 11.1): one switch on this phone, kept in its own preferences file so it
 * is read before anything starts ([init] from OrbitApp) and survives a restart and a reboot. No timer: it stays off
 * until the person turns it on.
 *
 * Off: the paired PCs are told once (a short report with `off`, at most [OrbitOff.GOODBYE_MS]), then the background
 * service stops (the link to the PCs, the paired phones' server, the call watcher), so do the PC mic / camera links,
 * the event streams, the periodic sync, the notification listener and every collector that follows its setting;
 * Orbit's notifications are cleared, nothing new is posted, nothing rings or vibrates, every request is refused at
 * [OrbitOff] and every message received is dropped. Widgets, tiles and shortcuts say "Orbit is off". The feature
 * switches are untouched; on brings everything back and catches up like after being offline.
 */
object OrbitPower {
    private const val PREFS = "orbit_power"
    private const val OFF = "off"

    private val _off = MutableStateFlow(false)
    /** True while Orbit is off on this phone. */
    val off: StateFlow<Boolean> = _off.asStateFlow()
    @Volatile private var loaded = false

    /** Reads the stored switch into [OrbitOff]: OrbitApp calls it first, before anything that could send starts. */
    fun init(context: Context) {
        if (loaded) return
        synchronized(this) {
            if (loaded) return
            _off.value = switch(context).load()
            loaded = true
        }
    }

    @Volatile private var stored: OrbitOff.Switch? = null

    /** One switch for the process: turning off twice at once tells the PCs once. */
    private fun switch(context: Context): OrbitOff.Switch = stored ?: synchronized(this) {
        stored ?: run {
            val app = context.applicationContext
            OrbitOff.Switch(object : OrbitOff.Switch.Store {
                override fun read() = prefs(app).getBoolean(OFF, false)
                override fun write(off: Boolean) = prefs(app).edit(commit = true) { putBoolean(OFF, off) }
            }).also { stored = it }
        }
    }

    fun isOff(context: Context): Boolean {
        init(context)
        return _off.value
    }

    /** Turns Orbit off on this phone (no-op when it already is). Returns once everything stopped. */
    suspend fun turnOff(context: Context) {
        val app = context.applicationContext
        init(app)
        // Stored first, then the gate closes: nothing else goes out from here on.
        if (!switch(app).set(true)) return
        _off.value = true
        withContext(Dispatchers.Main) { stopAll(app) }
        // Best effort, short: the PCs show this phone as off at once instead of after a timeout.
        runCatching { OrbitRepository.get(app).sayOff() }
        NotificationManagerCompat.from(app).cancelAll() // Orbit's own notifications only; the services are gone
        surfaces(app)
    }

    /** Turns Orbit on again: everything starts as it was (the feature switches were never touched) and catches up. */
    suspend fun turnOn(context: Context) {
        val app = context.applicationContext
        init(app)
        if (!switch(app).set(false)) return
        _off.value = false
        SyncWorker.schedule(app)
        OrbitService.ensureRunningNow(app)
        val repo = OrbitRepository.get(app)
        repo.resumeLive()
        runCatching {
            NotificationListenerService.requestRebind(ComponentName(app, OrbitNotificationListener::class.java))
        }
        surfaces(app)
        runCatching { repo.refresh(manual = true) } // catch up, like after being offline
    }

    /** Main thread. Stops what runs in the background; each part also checks [OrbitOff] where it starts. */
    private fun stopAll(app: Context) {
        OrbitService.stop(app)
        SyncWorker.cancel(app)
        OrbitRepository.get(app).pauseLive()
        dev.orbit.app.medialink.LinkService.live.values.toList().forEach { runCatching { it.stopLink(tellPc = false) } }
        // a meeting the phone records stops and is kept (sent once Orbithread is on again)
        if (dev.orbit.app.meeting.MeetingRecordService.live.value != null) {
            dev.orbit.app.meeting.MeetingRecordService.command(app, dev.orbit.app.meeting.MeetingRecordService.ACTION_STOP)
        }
        runCatching { dev.orbit.app.control.ControlLink.stopAll(app) } // CTRL-CONTRACT 6: the PC's mouse and screen end here
        runCatching { dev.orbit.app.find.Ringer.stop(app) }
        runCatching { dev.orbit.app.find.AccessoryRinger.stopTone(app) }
        runCatching { dev.orbit.app.find.LeftBehindAlert.silence(app) }
        runCatching { dev.orbit.app.agent.AgentCallCenter.silence(app) }
        runCatching { dev.orbit.app.agent.LiveCallCenter.stop() } // a live call ends here: no microphone, no voice
        OrbitNotificationListener.unbind()
    }

    /** Widgets and tiles redraw ("Orbit is off" / back to normal). */
    private suspend fun surfaces(app: Context) {
        runCatching { dev.orbit.app.widget.Widgets.updateAll(app) }
        listOf(ClipboardTileService::class.java, PcShotTileService::class.java, OrbitPowerTileService::class.java).forEach {
            runCatching { TileService.requestListeningState(app, ComponentName(app, it)) }
        }
    }

    private fun prefs(context: Context) = context.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
}
