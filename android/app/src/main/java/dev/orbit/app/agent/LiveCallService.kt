// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import android.os.PowerManager
import androidx.core.app.ServiceCompat
import dev.orbit.app.notify.Notifier
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.distinctUntilChangedBy
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.launch

/**
 * Keeps an answered live call's voice going with the screen off or another app in front: a microphone foreground service
 * with the call's notification (Hang up, Mute). [LiveCallCenter] starts it from the visible call screen only, and stops
 * it as soon as the call is text or over. The call itself lives there; a phone that refuses the service gets text.
 */
class LiveCallService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private var wake: PowerManager.WakeLock? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val ui = LiveCallCenter.ui.value
        if (ui == null || !ui.talking || dev.orbit.shared.OrbitOff.off) { stopSelf(); return START_NOT_STICKY }
        if (wake != null) return START_NOT_STICKY
        // SecurityException without the microphone, ForegroundServiceStartNotAllowedException when Android thinks
        // Orbithread isn't on screen: either way the call goes on as text.
        val type = if (Build.VERSION.SDK_INT >= 30) ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE else 0
        val ok = runCatching { ServiceCompat.startForeground(this, Notifier.ID_LIVE_VOICE, LiveCallCenter.voiceNotification(this, ui), type) }.isSuccess
        if (!ok) { LiveCallCenter.serviceGone(); stopSelf(); return START_NOT_STICKY }
        // The PC ends every call after four hours at the latest.
        wake = getSystemService(PowerManager::class.java)?.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "orbit:live-call")
            ?.apply { setReferenceCounted(false); acquire(4 * 3600_000L) }
        scope.launch {
            LiveCallCenter.ui.filterNotNull().distinctUntilChangedBy { listOf(it.state.phase, it.muted, it.ending, it.agent) }.collect {
                if (it.talking) Notifier.post(this@LiveCallService, null, Notifier.ID_LIVE_VOICE, LiveCallCenter.voiceNotification(this@LiveCallService, it))
            }
        }
        return START_NOT_STICKY
    }

    override fun onDestroy() {
        scope.cancel()
        wake?.let { if (it.isHeld) it.release() }
        wake = null
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        super.onDestroy()
    }

    companion object {
        /** False = Android doesn't allow it now. A plain start: the call screen is visible, and it turns foreground by itself. */
        fun start(context: Context): Boolean = runCatching { context.startService(Intent(context, LiveCallService::class.java)) != null }.getOrDefault(false)
        fun stop(context: Context) { runCatching { context.stopService(Intent(context, LiveCallService::class.java)) } }
    }
}
