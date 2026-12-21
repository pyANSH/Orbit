// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.control

import android.annotation.SuppressLint
import android.app.Activity
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.graphics.Point
import android.hardware.display.DisplayManager
import android.hardware.display.VirtualDisplay
import android.media.projection.MediaProjection
import android.media.projection.MediaProjectionConfig
import android.media.projection.MediaProjectionManager
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.util.Log
import android.view.Display
import androidx.activity.ComponentActivity
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import dev.orbit.app.data.AgentEntry
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.mirror.Capture
import dev.orbit.app.notify.Notifier
import dev.orbit.shared.ApiResult
import dev.orbit.shared.ControlLines
import dev.orbit.shared.ControlScreenAsk
import dev.orbit.shared.OrbitOff
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch

/**
 * Phone screen through the Orbit app (CTRL-CONTRACT 5): a paired PC's `control` message with `screen` asks Android to
 * capture this screen (its own "Start recording or casting?" prompt on the phone, every time on Android 14+), then
 * [ControlCaptureService] encodes it exactly as Orbit's adb capture does ([Capture.framed]) and uploads it as one long
 * `POST /api/control/screen?session=`. It ends when the upload ends (either side), on `screenstop`, on Stop, or when the
 * person stops the casting on the phone. Cancel or a failure: an `error` reply the PC shows in its viewer.
 *
 * Starting the prompt from the background: Android lets an app whose Accessibility service is bound start an activity
 * (the background-activity-start exemption for system-bound services, Android 10+). Without the service, the phone
 * shows a notification to tap instead.
 */
object ControlCapture {
    private const val TAG = "OrbitControl"
    internal val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    /** The PC whose capture runs (or waits for the prompt), or null. */
    @Volatile var pcId: String? = null
        internal set
    @Volatile internal var session: String? = null
    @Volatile internal var service: ControlCaptureService? = null
    val running: Boolean get() = service != null

    internal const val EXTRA_PC = "pc"
    internal const val EXTRA_PC_NAME = "pcName"
    internal const val EXTRA_SESSION = "session"
    internal const val EXTRA_MAX = "max"
    internal const val EXTRA_KBPS = "kbps"
    internal const val EXTRA_CODE = "code"
    internal const val EXTRA_DATA = "data"

    const val DENIED = "The phone didn't allow it: tap Start on the phone"

    /** `control` with `screen` from paired PC [pc]: the prompt on the phone, then the capture. */
    fun request(app: Context, pc: AgentEntry, ask: ControlScreenAsk) {
        if (OrbitOff.off) return
        if (pcId == pc.id && session == ask.session) return // asked again while it runs or waits
        if (service != null) stop(app, null) // one capture at a time: the newer ask wins
        pcId = pc.id
        session = ask.session
        val i = Intent(app, ControlCaptureActivity::class.java)
            .putExtra(EXTRA_PC, pc.id).putExtra(EXTRA_PC_NAME, pc.name).putExtra(EXTRA_SESSION, ask.session)
            .putExtra(EXTRA_MAX, ask.max).putExtra(EXTRA_KBPS, ask.kbps)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_NO_ANIMATION)
        val started = ControlService.instance != null && runCatching { app.startActivity(i) }.isSuccess
        if (!started) { // no bound service, no start from the background: the person taps the notification
            val pi = PendingIntent.getActivity(app, "screen:${pc.id}".hashCode(), i, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            val n = Notifier.builder(app, Notifier.CH_CONFIRM)
                .setContentTitle("${pc.name} wants to see this screen")
                .setContentText("Tap, then Start, to share it")
                .setPriority(NotificationCompat.PRIORITY_HIGH)
                .setAutoCancel(true)
                .setTimeoutAfter(2 * 60_000L)
                .setContentIntent(pi)
                .build()
            Notifier.post(app, "control-screen", Notifier.ID_ITEM, n)
        }
    }

    /** `screenstop`, Stop, Orbit off, unpair: ends the capture of [forPc] (null: whichever runs). */
    fun stop(app: Context, forPc: String?) {
        if (forPc != null && pcId != forPc) return
        val s = service
        pcId = null
        session = null
        s?.end()
        ControlNotice.update(app)
    }

    /** Cancel on the prompt, or the capture failed: the PC's viewer shows [why]. */
    internal fun fail(app: Context, pc: String, why: String) {
        Log.i(TAG, "screen capture for $pc: $why")
        if (pcId == pc && service == null) { pcId = null; session = null }
        scope.launch { ControlLink.reply(app, pc, ControlLines.error(why)) }
    }
}

/** Shows Android's own screen-capture prompt and hands its answer to [ControlCaptureService]. No screen of its own. */
class ControlCaptureActivity : ComponentActivity() {
    private var pc = ""
    private var decided = false

    private val ask = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { r ->
        decided = true
        val data = r.data
        if (r.resultCode != Activity.RESULT_OK || data == null || OrbitOff.off) {
            ControlCapture.fail(applicationContext, pc, ControlCapture.DENIED)
        } else {
            val i = Intent(this, ControlCaptureService::class.java).putExtras(intent).putExtra(ControlCapture.EXTRA_CODE, r.resultCode).putExtra(ControlCapture.EXTRA_DATA, data)
            // started from the activity in front: allowed, and Android 14+ wants the service running before the projection
            if (runCatching { ContextCompat.startForegroundService(this, i) }.isFailure) ControlCapture.fail(applicationContext, pc, "The phone couldn't start the capture")
        }
        finish()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        pc = intent.getStringExtra(ControlCapture.EXTRA_PC).orEmpty()
        if (savedInstanceState != null) { decided = true; return } // the prompt's answer comes to the recreated activity
        Notifier.cancel(this, "control-screen", Notifier.ID_ITEM)
        val mpm = getSystemService(MediaProjectionManager::class.java)
        if (mpm == null || pc.isEmpty() || OrbitOff.off) { decided = true; ControlCapture.fail(applicationContext, pc, "Not supported on this phone"); finish(); return }
        // Android 14+: the whole screen (the prompt offers no single app)
        val prompt = if (Build.VERSION.SDK_INT >= 34) mpm.createScreenCaptureIntent(MediaProjectionConfig.createConfigForDefaultDisplay())
            else mpm.createScreenCaptureIntent()
        if (runCatching { ask.launch(prompt) }.isFailure) { decided = true; ControlCapture.fail(applicationContext, pc, "Not supported on this phone"); finish() }
    }

    override fun onDestroy() {
        if (!decided && isFinishing) ControlCapture.fail(applicationContext, pc, ControlCapture.DENIED)
        super.onDestroy()
    }
}

/**
 * The capture itself, a mediaProjection foreground service whose notification is the contract's "<PC> is controlling
 * this phone" with Stop. One virtual display for the whole session (Android 14+ allows one per consent): each new
 * encoder (a turn of the screen, a smaller size) gets it resized and pointed at its surface.
 */
class ControlCaptureService : Service() {
    @Volatile private var stopped = false
    @Volatile private var projection: MediaProjection? = null
    private var pc = ""
    private var pcName = ""
    private var thread: Thread? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent == null) { stopSelf(); return START_NOT_STICKY }
        if (ControlCapture.service != null && ControlCapture.service !== this) ControlCapture.service?.end()
        pc = intent.getStringExtra(ControlCapture.EXTRA_PC).orEmpty()
        pcName = intent.getStringExtra(ControlCapture.EXTRA_PC_NAME).orEmpty().ifBlank { "Your PC" }
        val session = intent.getStringExtra(ControlCapture.EXTRA_SESSION).orEmpty()
        val max = intent.getIntExtra(ControlCapture.EXTRA_MAX, 1920)
        val kbps = intent.getIntExtra(ControlCapture.EXTRA_KBPS, 8000)
        val code = intent.getIntExtra(ControlCapture.EXTRA_CODE, 0)
        val data: Intent? = if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(ControlCapture.EXTRA_DATA, Intent::class.java)
            else @Suppress("DEPRECATION") intent.getParcelableExtra(ControlCapture.EXTRA_DATA)
        val type = if (Build.VERSION.SDK_INT >= 29) ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION else 0
        if (runCatching { ServiceCompat.startForeground(this, Notifier.ID_CONTROL_SCREEN, ControlNotice.build(this, pcName, screen = true), type) }.isFailure) {
            ControlCapture.fail(applicationContext, pc, "The phone couldn't start the capture")
            stopSelf()
            return START_NOT_STICKY
        }
        ControlCapture.service = this
        ControlCapture.pcId = pc
        ControlCapture.session = session
        ControlNotice.update(this)
        val proj = data?.let { d -> runCatching { getSystemService(MediaProjectionManager::class.java)?.getMediaProjection(code, d) }.getOrNull() }
        if (proj == null) {
            ControlCapture.fail(applicationContext, pc, "The phone's screen capture didn't start: try again")
            end()
            return START_NOT_STICKY
        }
        projection = proj
        // the person stopped the casting on the phone (status bar chip, lock screen)
        proj.registerCallback(object : MediaProjection.Callback() {
            override fun onStop() { stopped = true }
        }, Handler(Looper.getMainLooper()))
        thread = Thread({ run(proj, session, max, kbps) }, "orbit-control-capture").apply { isDaemon = true; start() }
        return START_NOT_STICKY
    }

    @SuppressLint("WrongConstant")
    private fun run(proj: MediaProjection, session: String, max: Int, kbps: Int) {
        val app = applicationContext
        val main = Handler(Looper.getMainLooper())
        val display = getSystemService(DisplayManager::class.java)?.getDisplay(Display.DEFAULT_DISPLAY)
        val real = Point()
        val size = { @Suppress("DEPRECATION") display?.getRealSize(real); real.x to real.y }
        var vd: VirtualDisplay? = null
        val dpi = resources.displayMetrics.densityDpi
        val attach = { w: Int, h: Int, surface: android.view.Surface ->
            val (rw, rh) = size()
            val d = (dpi.toLong() * maxOf(w, h) / maxOf(1, maxOf(rw, rh))).toInt().coerceAtLeast(72)
            val cur = vd
            if (cur == null) {
                vd = proj.createVirtualDisplay("orbit-control", w, h, d, DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR, surface, null, main)
                    ?: throw IllegalStateException("no virtual display")
            } else {
                cur.resize(w, h, d)
                cur.surface = surface
            }
            ({ vd?.surface = null })
        }
        var why: String? = null
        try {
            val api = kotlinx.coroutines.runBlocking { OrbitRepository.get(app).agentClient(pc, 5000) }
            if (api == null) why = "The phone can't reach $pcName"
            else {
                val r = kotlinx.coroutines.runBlocking {
                    api.controlScreen(session) { out -> Capture.framed(out, kbps, max, size, attach) { stopped || OrbitOff.off } }
                }
                if (r is ApiResult.Err && !stopped) why = when (r.code) {
                    0 -> null // the PC ended the upload (the viewer closed), or the link dropped
                    404 -> "Update Orbithread on $pcName to see this phone through the app"
                    else -> r.message
                }
            }
        } catch (t: Throwable) {
            if (!stopped) why = "The phone's screen capture stopped: ${t.javaClass.simpleName}"
        } finally {
            runCatching { vd?.release() }
            if (why != null) ControlCapture.fail(app, pc, why)
            main.post { end() }
        }
    }

    /** Ends the capture and this service (any thread). */
    fun end() {
        stopped = true
        Handler(Looper.getMainLooper()).post {
            runCatching { projection?.stop() }
            projection = null
            if (ControlCapture.service === this) {
                ControlCapture.service = null
                ControlCapture.pcId = null
                ControlCapture.session = null
            }
            ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
            stopSelf()
            ControlNotice.update(this)
        }
    }

    override fun onDestroy() {
        stopped = true
        runCatching { projection?.stop() }
        if (ControlCapture.service === this) ControlCapture.service = null
        super.onDestroy()
    }
}
