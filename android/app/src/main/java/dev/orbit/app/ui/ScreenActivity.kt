// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.app.PendingIntent
import android.app.PictureInPictureParams
import android.app.RemoteAction
import android.content.BroadcastReceiver
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.IntentFilter
import android.content.res.Configuration
import android.graphics.BitmapFactory
import android.graphics.drawable.Icon
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.Rational
import android.view.WindowManager
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.FilterQuality
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.withTransform
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.PointerInputScope
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.ContextCompat
import androidx.core.content.edit
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.lifecycleScope
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.shared.AdminChallenge
import dev.orbit.shared.AdminProof
import dev.orbit.shared.ApiResult
import dev.orbit.shared.InputEvent
import dev.orbit.shared.OrbitApi
import dev.orbit.shared.Screen
import dev.orbit.shared.ScreenInfo
import dev.orbit.shared.ScreenInput
import dev.orbit.shared.ScreenQuality
import dev.orbit.shared.ScreenSender
import dev.orbit.shared.Transport
import dev.orbit.shared.Video
import dev.orbit.shared.VideoConfig
import dev.orbit.shared.VideoInfo
import dev.orbit.shared.VideoPreset
import dev.orbit.shared.VideoRecord
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull

/**
 * Screen control of a PC (PROTOCOL 15, 19.6), built for one hand on a phone:
 * - Trackpad (default): the whole picture is a laptop trackpad. Drag moves the pointer (drawn as a ring, the view
 *   follows it when zoomed), tap clicks where the pointer is, hold then drag selects, hold and lift right-clicks,
 *   two fingers scroll / tap for right click, pinch zooms. Precise enough for code and small UI.
 * - Touch: tap exactly where you touch (big buttons, quick taps).
 * - Video off: a plain touchpad, nothing streamed but a low-quality keep-alive (battery, data).
 * The bottom bar holds Keyboard, pointer mode, Paste (phone clipboard → PC) and Fit; the keyboard panel adds sticky
 * Ctrl/Alt/Shift/Win, special keys and editor shortcuts. Each monitor needs a screen session (the PC may ask its
 * user first); stream and input carry `?session=`. FLAG_SECURE keeps the PC's screen out of screenshots/recents.
 *
 * The picture (PROTOCOL 20.6): H.264 decoded by MediaCodec into a SurfaceView when the PC lists `video: ["h264"]`
 * (not over Bluetooth), with the PC's pointer drawn from cursor records, frames acked on arrival, quality, window
 * and monitor switched without reconnecting (`rate`, `target`, `fit`). The MJPEG stream stays as the fallback: for
 * PCs without it, a 409 (no encoder there) or a decoder that keeps failing here. Only the PC's screen is shown on
 * the phone; the phone's own screen is never shared.
 */
class ScreenActivity : FragmentActivity() {
    /** The PC and mode shown; a new one (opened from Orbit while this runs) restarts the viewer for it. */
    private var target by mutableStateOf<Pair<String, Boolean>?>(null)
    /** In picture-in-picture: only the picture is drawn (no bars, no input). */
    private var pip by mutableStateOf(false)
    /** A session is up: "Open Orbit" shrinks the screen into a small window instead of ending it. */
    private var pipReady = false
    /** The picture is live: Home shrinks it too. */
    private var pipAuto = false
    private var pipAspect: Rational? = null

    /** Ends the viewer once it has been out of sight (no window, no small window) for [BACKGROUND_MS]. */
    private val ender = Handler(Looper.getMainLooper())
    private val endUnseen = Runnable { if (!lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) finish() }

    /** The small window's End button. */
    private val endReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) { finish() }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        open(intent)
        if (isFinishing) return
        ContextCompat.registerReceiver(this, endReceiver, IntentFilter(ACTION_END), ContextCompat.RECEIVER_NOT_EXPORTED)
        WindowCompat.getInsetsController(window, window.decorView).apply {
            hide(WindowInsetsCompat.Type.systemBars())
            systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
        }
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON or WindowManager.LayoutParams.FLAG_SECURE)
        setContent {
            OrbitTheme(dark = true) {
                LockGate {
                    target?.let { (id, touchpad) ->
                        key(id, touchpad) { ScreenRoot(id, touchpad, pip, ::finish, ::openOrbit, ::setPipReady) }
                    }
                }
            }
        }
    }

    // singleTask in its own task (manifest): Orbit and the screen are two entries in Recents, and Orbit's launcher
    // icon / notifications open Orbit, not this. Opening a screen again lands here.
    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        open(intent)
    }

    private var opening: Job? = null

    /**
     * Shows the PC of [i] when it may open (v3 gate, V3-API 5): the screen viewer is labs-only; Remote (touchpad +
     * keyboard) needs the device's `remote` cap. The Labs switch is remembered per PC, but a PC never seen with it
     * (or just switched on) answers only with its live config, a moment after Orbit comes to the front: a cold start
     * (Quick tile, widget, notification) waits up to [WAIT_MS] for it before saying no. Refused with nothing shown yet:
     * the viewer closes.
     */
    private fun open(i: Intent) {
        val id = i.getStringExtra(EXTRA_DEVICE) ?: return refuse(null)
        val touchpad = i.getBooleanExtra(EXTRA_TOUCHPAD, false)
        val repo = OrbitRepository.get(this)
        // Features: Screen sharing (its own switch) and Remote control (the module) turned off open nothing.
        if (dev.orbit.shared.OrbitOff.off) return refuse(dev.orbit.shared.OrbitOff.MESSAGE)
        if (!touchpad && !dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.SCREEN)) return refuse("Screen sharing is turned off in Features")
        if (touchpad && ModuleIds.REMOTE !in repo.modules.value) return refuse("Remote control is turned off in Features")
        fun allowed(): Boolean {
            val device = repo.state.value.device(id)
            return if (touchpad) device == null || DeviceUi.hasCap(device, Caps.REMOTE) || repo.labsScreen.value else repo.labsScreen.value
        }
        opening?.cancel()
        if (allowed()) { setIntent(i); target = id to touchpad; return }
        opening = lifecycleScope.launch {
            val ok = withTimeoutOrNull(WAIT_MS) { combine(repo.state, repo.labsScreen) { _, _ -> allowed() }.first { it } } == true
            if (ok) { setIntent(i); target = id to touchpad }
            else refuse(if (touchpad) "Remote is off for this PC" else "Screen view is a Labs feature: turn it on in Orbithread on your PC")
        }
    }

    private fun refuse(why: String?) {
        why?.let { android.widget.Toast.makeText(this, it, android.widget.Toast.LENGTH_LONG).show() }
        if (target == null) finish()
    }

    /**
     * "Open Orbit" without ending the session: the screen shrinks into picture-in-picture when it can (the stream
     * keeps going; tap it to come back), then Orbit comes to the front. With video off the small window is a
     * placeholder over the keep-alive stream, so Remote survives the trip too; the small window has an End button.
     * Without picture-in-picture (turned off for Orbit) the screen goes behind Orbit and ends after [BACKGROUND_MS]
     * unless it is brought back from Recents before then.
     */
    private fun openOrbit() {
        val main = Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        if (pipReady && enterPip()) {
            // Orbit comes up once the small window has settled: started in the middle of the switch, some phones left
            // the screen stuck as a window over everything that no tap closed.
            ender.postDelayed({ if (!isFinishing) startActivity(main) }, 350)
            return
        }
        // No small window: the screen goes behind Orbit and ends there after BACKGROUND_MS (onStop).
        moveTaskToBack(true)
        startActivity(main)
    }

    // Out of sight (Home, another app, the phone locked, the small window swiped away): the session ends after a
    // short grace, so it never keeps streaming in the background. Coming back in time keeps it.
    override fun onStart() {
        super.onStart()
        ender.removeCallbacks(endUnseen)
    }

    override fun onStop() {
        super.onStop()
        if (!isChangingConfigurations && !isFinishing) ender.postDelayed(endUnseen, BACKGROUND_MS)
    }

    override fun onDestroy() {
        ender.removeCallbacksAndMessages(null)
        runCatching { unregisterReceiver(endReceiver) }
        super.onDestroy()
    }

    private fun hasPip() = packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)

    private fun pipParams(): PictureInPictureParams {
        val b = PictureInPictureParams.Builder()
        pipAspect?.let { b.setAspectRatio(it) }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) b.setAutoEnterEnabled(pipAuto)
        // Always a way out of the small window, whatever the phone's own controls offer.
        val end = PendingIntent.getBroadcast(this, 0, Intent(ACTION_END).setPackage(packageName),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        b.setActions(listOf(RemoteAction(Icon.createWithResource(this, R.drawable.ic_close), "End", "End screen sharing", end)))
        return b.build()
    }

    private fun enterPip(): Boolean {
        if (!hasPip()) return false
        if (isInPictureInPictureMode) return true
        // Fails when the user turned picture-in-picture off for Orbit.
        return runCatching { enterPictureInPictureMode(pipParams()) }.getOrDefault(false)
    }

    /** From the viewer: whether a session is up ([ready]), the picture is live ([auto]), and its size (the small window's shape). */
    private fun setPipReady(ready: Boolean, auto: Boolean, w: Int, h: Int) {
        val ratio = if (w > 0 && h > 0) w.toFloat() / h else 0f
        // The system refuses shapes outside 1:2.39 … 2.39:1.
        val aspect = if (ratio in 0.42f..2.39f) Rational(w, h) else null
        if (ready == pipReady && auto == pipAuto && aspect == pipAspect) return
        pipReady = ready
        pipAuto = auto
        pipAspect = aspect
        if (hasPip()) runCatching { setPictureInPictureParams(pipParams()) }
    }

    // Home / the home gesture while the picture is live: keep watching in a small window (Android 12+ does this itself
    // through setAutoEnterEnabled).
    override fun onUserLeaveHint() {
        super.onUserLeaveHint()
        if (pipAuto && Build.VERSION.SDK_INT < Build.VERSION_CODES.S) enterPip()
    }

    override fun onPictureInPictureModeChanged(isInPictureInPictureMode: Boolean, newConfig: Configuration) {
        super.onPictureInPictureModeChanged(isInPictureInPictureMode, newConfig)
        pip = isInPictureInPictureMode
        // The small window was swiped away (stopped, not expanded): end the session like Back does.
        if (!isInPictureInPictureMode && !lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) finish()
    }

    companion object {
        private const val EXTRA_DEVICE = "deviceId"
        private const val EXTRA_TOUCHPAD = "touchpad"
        /** Longest a cold start waits for the PC's live config (its Labs switch) before refusing. */
        private const val WAIT_MS = 4_000L
        /** How long the viewer may stay out of sight before the session ends. */
        private const val BACKGROUND_MS = 20_000L
        private const val ACTION_END = "dev.orbit.app.SCREEN_END"

        fun intent(context: Context, deviceId: String, touchpad: Boolean): Intent =
            Intent(context, ScreenActivity::class.java).putExtra(EXTRA_DEVICE, deviceId).putExtra(EXTRA_TOUCHPAD, touchpad)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
}

/**
 * Input and frame acks to `POST /api/screen/input?session=` ([ScreenSender]): one request at a time on a kept-alive
 * connection, what arrives meanwhile merged into the next ([Screen.coalesce]; only the newest ack, always last).
 * A 401/403 means the session ended: [onExpired] runs (on Main).
 */
private class InputSender(private val client: Client, private val session: String, scope: CoroutineScope, onExpired: () -> Unit) {
    @Volatile var monitor = 0
    private val sender = ScreenSender(control = true) { batch ->
        val api = client.api
        val r = api.screenInput(ScreenInput(monitor, batch), session, keepAlive = true)
        if (r is ApiResult.Err && (r.code == 401 || r.code == 403)) withContext(Dispatchers.Main) { onExpired() }
        if (r is ApiResult.Err && r.code == 0) client.renew(api)
    }
    private val job = scope.launch(Dispatchers.IO) { sender.run() }

    fun send(vararg events: InputEvent) = sender.send(*events)

    fun close() {
        sender.close()
        job.cancel()
    }
}

/**
 * The viewer's client to the PC, re-acquired after a network error (PROTOCOL 20.2/20.4): the transport it was made
 * on may be gone (Bluetooth proxy closed, its loopback port freed; Tailscale reconnected on a new network), so no
 * request keeps going there. The screen session belongs to the PC and stays valid on the new transport.
 */
private class Client(private val repo: OrbitRepository, private val deviceId: String, initial: OrbitApi) {
    @Volatile var api: OrbitApi = initial
        private set
    private val mutex = Mutex()

    /** After [failed] could not reach the PC: a client on whichever transport answers now (unchanged when none does). */
    suspend fun renew(failed: OrbitApi) = mutex.withLock {
        if (api === failed) repo.agentClient(deviceId, CONNECT_MS)?.takeIf { !overBluetooth(repo, deviceId) }?.let { api = it }
    }
}

private const val CONNECT_MS = 4000

private sealed interface Conn {
    data object Connecting : Conn
    data class Ready(val client: Client, val info: ScreenInfo) : Conn
    data class Failed(val message: String) : Conn
}

/** Screen session for the current monitor (PROTOCOL 19.6). */
private sealed interface Session {
    data object Waiting : Session
    data class Active(val id: String) : Session
    data class Denied(val message: String) : Session
}


private const val PREF_QUALITY = "screen_quality"
private const val PREF_TOUCH = "screen_touch_mode"
private const val PREF_HELP = "screen_help_seen"
private const val PREF_VIDEO_QUALITY = "screen_video_quality"
private const val PREF_STATS = "screen_stats"

/** Sticky modifiers: tap = next key only, tap again = locked, third tap = off. */
private class Mods {
    val state = mutableStateMapOf<String, Int>() // key name → 1 once, 2 locked
    fun active(): List<String> = Screen.MODIFIERS.map { it.second }.filter { (state[it] ?: 0) > 0 }
    fun tap(k: String) { val n = ((state[k] ?: 0) + 1) % 3; if (n == 0) state.remove(k) else state[k] = n }
    /** Drops the one-shot modifiers after a key, character or click used them. */
    fun consume() { state.filterValues { it == 1 }.keys.toList().forEach { state.remove(it) } }

    /** [evs] wrapped in keydown/keyup of the active modifiers (Ctrl+click, Shift+click), consuming them. */
    fun wrap(vararg evs: InputEvent): Array<InputEvent> {
        val m = active()
        if (m.isEmpty()) return arrayOf(*evs)
        consume()
        return (m.map { Screen.keyDown(it) } + evs + m.reversed().map { Screen.keyUp(it) }).toTypedArray()
    }
}

@Composable
private fun ScreenRoot(
    deviceId: String, startVideoOff: Boolean, pip: Boolean, onBack: () -> Unit, onOpenOrbit: () -> Unit,
    onPipReady: (ready: Boolean, auto: Boolean, w: Int, h: Int) -> Unit,
) {
    val context = LocalContext.current
    val repo = remember { OrbitRepository.get(context) }
    val state by repo.state.collectAsStateWithLifecycle()
    val name = state.device(deviceId)?.name ?: "PC"
    val prefs = remember { context.getSharedPreferences("orbit_ui", Context.MODE_PRIVATE) }
    var videoOff by rememberSaveable { mutableStateOf(startVideoOff) }
    var touchMode by rememberSaveable { mutableStateOf(prefs.getBoolean(PREF_TOUCH, false)) }
    var qualityId by rememberSaveable { mutableStateOf(prefs.getString(PREF_QUALITY, null)) }
    var presetId by rememberSaveable { mutableStateOf(prefs.getString(PREF_VIDEO_QUALITY, null)) }
    var stats by rememberSaveable { mutableStateOf(prefs.getBoolean(PREF_STATS, false)) }
    var monitor by rememberSaveable { mutableIntStateOf(-1) }
    var keyboard by rememberSaveable { mutableStateOf(false) }
    var help by rememberSaveable { mutableStateOf(!prefs.getBoolean(PREF_HELP, false)) }
    var fitGen by remember { mutableIntStateOf(0) }
    var note by remember { mutableStateOf<String?>(null) }
    val blockedTold = remember { longArrayOf(0L) }
    val heldTold = remember { longArrayOf(0L) }
    /** When the PC last said it is locked / on a secure desktop (type-4 `locked`); 0 = not waiting. */
    var lockedAt by remember { mutableLongStateOf(0L) }
    val mods = remember { Mods() }
    var retry by remember { mutableIntStateOf(0) }
    var conn by remember { mutableStateOf<Conn>(Conn.Connecting) }
    var frame by remember { mutableStateOf<ImageBitmap?>(null) }
    var streamError by remember { mutableStateOf<String?>(null) }
    var session by remember { mutableStateOf<Session>(Session.Waiting) }
    /** Bumped to ask for a new session (expired / Retry). */
    var sessionGen by remember { mutableIntStateOf(0) }
    /** One automatic renewal after a 401/403 from stream or input; reset once a frame arrives. */
    var renewed by remember { mutableStateOf(false) }
    /** H.264 is out for this viewer: the PC has no encoder (409) or this phone can't decode it. MJPEG instead. */
    var noVideo by remember { mutableStateOf(false) }
    /** Admin mode (PROTOCOL 48.4): the session sees and controls the PC as administrator (basic stream, no video). */
    var admin by remember { mutableStateOf(false) }
    /** Why admin mode can't be turned on here (shown in a dialog); "" = the general explanation. */
    var adminHelp by remember { mutableStateOf<String?>(null) }
    /** The PC asks for its admin password (a challenge to answer); null = no dialog. */
    var adminAsk by remember { mutableStateOf<AdminAsk?>(null) }
    var picker by remember { mutableStateOf(false) }
    var pickerNote by remember { mutableStateOf<String?>(null) }
    /** "Fit to phone": a shared window is resized to suit this screen (and again after rotating). */
    var fitOn by remember { mutableStateOf(false) }
    val video = remember { VideoState() }
    // The window (≈ the phone's screen here: full screen, system bars hidden), read when used: it follows rotation.
    val windowInfo = LocalWindowInfo.current
    val density = LocalDensity.current.density
    val phoneLong: () -> Int = { max(windowInfo.containerSize.width, windowInfo.containerSize.height) }
    val scope = rememberCoroutineScope()

    LaunchedEffect(retry) {
        conn = Conn.Connecting
        val c = connect(repo, deviceId, name)
        if (c is Conn.Ready && monitor < 0) monitor = (c.info.monitors.firstOrNull { it.primary } ?: c.info.monitors.firstOrNull())?.index ?: 0
        conn = c
    }
    val ready = conn as? Conn.Ready
    // A session per monitor; the PC may ask its user first (up to ~30 s).
    LaunchedEffect(ready, monitor, sessionGen) {
        session = Session.Waiting
        val r = ready ?: return@LaunchedEffect
        val api = r.client.api
        val s = api.screenSession(monitor.coerceAtLeast(0), control = true)
        if (s is ApiResult.Err && s.code == 0) r.client.renew(api) // Retry then goes over a fresh transport
        session = when (s) {
            is ApiResult.Ok -> if (s.value.session.isNotBlank()) { admin = s.value.admin; Session.Active(s.value.session) } else Session.Denied("Unexpected reply from $name")
            is ApiResult.Err -> Session.Denied(when (s.code) {
                403 -> "$name declined screen sharing"
                401 -> "Not paired with $name. Pair it again in Settings."
                404 -> "Update Orbithread on $name to view its screen"
                else -> s.message
            })
        }
    }
    val active = session as? Session.Active
    val onExpired: () -> Unit = {
        if (session is Session.Active) {
            if (!renewed) { renewed = true; sessionGen++ } else session = Session.Denied("$name ended screen sharing")
        }
    }
    val sender = remember(ready, active) { if (ready != null && active != null) InputSender(ready.client, active.id, scope, onExpired) else null }
    DisposableEffect(sender) { onDispose { sender?.close() } }
    val senderRef = remember { AtomicReference<InputSender?>() }
    senderRef.set(sender)
    val quality = Screen.quality(qualityId)
    val preset = Video.preset(presetId)
    val latestPreset by rememberUpdatedState(preset)

    // H.264 (PROTOCOL 20.6) when the PC offers it, except after it failed here; the MJPEG stream otherwise. Video off
    // keeps the MJPEG keep-alive below. Never over Bluetooth: see [connect].
    val useVideo = ready?.info?.h264 == true && !noVideo && !videoOff && !admin
    val shownMonitor = if (useVideo && video.monitor >= 0) video.monitor else monitor.coerceAtLeast(0)
    sender?.monitor = shownMonitor
    val decoder = remember(useVideo) {
        if (!useVideo) null else VideoDecoder(object : VideoDecoder.Events {
            override fun onRendered() {
                video.rendered.incrementAndGet()
                if (!video.live) onMain { video.live = true; streamError = null; renewed = false }
            }
            override fun requestIdr() { senderRef.get()?.send(Screen.idr()) }
            override fun onFatal() = onMain {
                noVideo = true
                note = "This phone can't play the video: using the basic stream"
            }
        })
    }
    DisposableEffect(decoder) { onDispose { decoder?.release() } }

    // These lambdas read state when called (the stream's path is built again on every reconnect).
    val videoMonitor: () -> Int = { if (video.monitor >= 0) video.monitor else monitor.coerceAtLeast(0) }
    /**
     * The scale [p] asks for now, against the picture's source (from the last config, else the monitor): the
     * preset's (Auto: from this phone's size), never more than this phone's decoder takes.
     */
    val scaleFor: (VideoPreset) -> Float = { p ->
        val c = video.config
        val src = when {
            c != null -> video.source(c)
            video.window.isEmpty() -> ready?.info?.monitors?.firstOrNull { it.index == videoMonitor() }?.let { IntSize(it.width, it.height) }
            else -> null
        }
        if (src == null) p.scaleFor(phoneLong(), 0)
        else min(p.scaleFor(phoneLong(), max(src.width, src.height)), VideoDecoder.maxScale(src.width, src.height))
    }
    // "Fit to phone" size from the window (not the viewer box, so opening the keyboard doesn't resize the PC's
    // window); ~112 dp go to the top and bottom bars.
    val fitPx: () -> Pair<Int, Int> = {
        val sz = windowInfo.containerSize
        Video.fitSize(sz.width, sz.height - (112 * density).roundToInt(), density)
    }

    val onConfig: (VideoConfig) -> Unit = { c ->
        video.config = c
        lockedAt = 0L // the desktop is back: a config (and key frame) follow the wait
        c.target?.let { t ->
            if (t.window != video.window) video.app = ""
            video.window = t.window
            video.monitor = t.monitor
            video.title = t.title.take(300)
        }
        // Once the source's size is known: Auto asks for just the pixels this phone can show, any preset no more than
        // its decoder takes (no reconnect).
        val want = scaleFor(latestPreset)
        if (abs(want - video.scale) >= 0.05f) {
            video.scale = want
            senderRef.get()?.send(Screen.rate(latestPreset, want))
        }
    }
    val onInfo: (VideoInfo) -> Unit = { i ->
        if (i.fps != null || i.kbps != null || i.lat != null) video.info = i
        i.title?.takeIf { it.isNotEmpty() }?.let { video.title = it.take(300) }
        if (i.blocked == true && System.currentTimeMillis() - blockedTold[0] > 20_000) {
            blockedTold[0] = System.currentTimeMillis()
            note = "$name ignores taps and keys: it's locked, or an admin window is in front. Someone there has to close or answer it."
        }
        if (i.held == true && System.currentTimeMillis() - heldTold[0] > 20_000) {
            heldTold[0] = System.currentTimeMillis()
            note = "A game or another program on $name is holding the pointer, so Orbithread can't control it. Close it there to go on."
        }
        if (i.locked == true) lockedAt = SystemClock.elapsedRealtime()
        if (i.closed == true && video.window.isNotEmpty()) {
            val what = video.app.ifEmpty { video.title.ifEmpty { "The window" } }
            video.window = ""
            video.title = ""
            video.app = ""
            note = "$what was closed on $name"
            pickerNote = "$what was closed on $name."
            picker = true
        }
    }

    // Stream only while started (leaving / backgrounding stops it, which ends the session). With video off it keeps
    // the session's stream alive at low quality without drawing. collectAsState (not …WithLifecycle): it must keep
    // observing to see STOPPED.
    val lifecycle by LocalLifecycleOwner.current.lifecycle.currentStateFlow.collectAsState()
    val streaming = ready != null && active != null && lifecycle.isAtLeast(Lifecycle.State.STARTED)
    val streamQuality = if (videoOff) Screen.QUALITIES.first() else quality
    LaunchedEffect(streaming, ready, active, if (decoder != null) null else streamQuality, videoOff, decoder, admin) {
        frame = null
        streamError = null
        val r = ready ?: return@LaunchedEffect
        val sid = active?.id ?: return@LaunchedEffect
        if (!streaming) return@LaunchedEffect
        val from = repo.settings.snapshot().phoneName
        val dec = decoder
        val s = sender
        if (dec == null || s == null) {
            stream(r.client, monitor.coerceAtLeast(0), streamQuality, from, sid, draw = !videoOff,
                onFrame = { frame = it; streamError = null; renewed = false; lockedAt = 0L }, onError = { streamError = it }, onExpired = onExpired)
            return@LaunchedEffect
        }
        video.reset()
        videoStream(
            r.client, from,
            path = {
                val p = latestPreset
                video.scale = scaleFor(p)
                val fit = if (fitOn && video.window.isNotEmpty()) fitPx() else null
                Video.streamPath(sid, p, video.scale, monitor = videoMonitor(), window = video.window.ifEmpty { null },
                    fitW = fit?.first, fitH = fit?.second)
            },
            onRecord = { rec ->
                when (rec) {
                    // Ack on arrival, before decoding: the PC paces itself by what reached this phone.
                    is VideoRecord.Frame -> { s.send(Screen.ack(rec.captureMs)); video.bytes.addAndGet(rec.size + 12L); dec.frame(rec) }
                    is VideoRecord.Config -> { dec.config(rec.config); onMain { onConfig(rec.config) } }
                    is VideoRecord.Cursor -> onMain { video.cursor = rec.cursor.merge(video.cursor) }
                    is VideoRecord.Info -> onMain { onInfo(rec.info) }
                    VideoRecord.KeepAlive -> Unit
                }
            },
            onError = { streamError = it },
            onExpired = onExpired,
            onNoVideo = { noVideo = true; note = "$name can't send video: using the basic stream" },
            onWindowGone = {
                if (video.window.isEmpty()) false else {
                    note = "${video.app.ifEmpty { "That window" }} isn't open on $name any more"
                    video.window = ""
                    video.title = ""
                    true
                }
            },
        )
    }
    LaunchedEffect(note) { if (note != null) { delay(2500); note = null } }
    // Locked: repeated about every 2 s while the PC waits; gone quiet (a reconnect, an older PC) means not waiting.
    LaunchedEffect(lockedAt, streaming) { if (!streaming) lockedAt = 0L else if (lockedAt > 0L) { delay(6000); lockedAt = 0L } }
    // Fit to phone: on, on a new window and after rotating (debounced).
    var lastFit by remember { mutableStateOf("") }
    LaunchedEffect(fitOn, video.window, windowInfo.containerSize, sender, decoder) {
        if (!fitOn) lastFit = ""
        val s = sender ?: return@LaunchedEffect
        if (!fitOn || decoder == null || video.window.isEmpty()) return@LaunchedEffect
        delay(300)
        val (w, h) = fitPx()
        val k = "${video.window}:${w}x$h"
        if (k != lastFit) { lastFit = k; s.send(Screen.fit(w, h)) }
    }
    // Stats line: rendered fps and received kbps over each second.
    LaunchedEffect(stats, decoder) {
        if (!stats || decoder == null) return@LaunchedEffect
        var f0 = video.rendered.get()
        var b0 = video.bytes.get()
        var t0 = SystemClock.elapsedRealtime()
        while (true) {
            delay(1000)
            val t = SystemClock.elapsedRealtime()
            val f = video.rendered.get()
            val b = video.bytes.get()
            val dt = (t - t0).coerceAtLeast(1)
            video.fps = ((f - f0) * 1000L / dt).toInt()
            video.kbps = ((b - b0) * 8 / dt).toInt()
            f0 = f; b0 = b; t0 = t
        }
    }

    val paste: () -> Unit = paste@{
        val s = sender ?: return@paste
        val cm = context.getSystemService(ClipboardManager::class.java)
        val text = cm?.primaryClip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(context)?.toString().orEmpty()
        note = when {
            text.isEmpty() -> "The phone's clipboard is empty"
            text.encodeToByteArray().size > 1 shl 20 -> "That clipboard is over 1 MB"
            else -> { s.send(Screen.paste(text)); "Pasted on $name" }
        }
    }
    val pickMonitor: (Int) -> Unit = { i ->
        picker = false
        pickerNote = null
        if (decoder != null) {
            if (i != video.monitor || video.window.isNotEmpty()) {
                video.window = ""
                video.title = ""
                video.app = ""
                video.monitor = i
                sender?.send(Screen.target(i)) // no reconnect; a config + key frame follow
            }
        } else monitor = i
    }
    val windowShared = decoder != null && video.window.isNotEmpty()
    val canWindows = decoder != null && ready?.info?.windows == true && sender != null
    // Picture-in-picture while the picture is live (Home / "Open Orbit" keep it in a small window), shaped like it.
    // Video off: "Open Orbit" shrinks it too (a placeholder, the keep-alive stream carries on), so the remote session
    // survives a trip to Orbit; Home doesn't (no picture worth a window).
    val live = sender != null && !videoOff && (if (decoder != null) video.live else frame != null)
    val keep = live || sender != null && videoOff
    val picW = if (!live) 0 else if (decoder != null) video.config?.w ?: 0 else frame?.width ?: 0
    val picH = if (!live) 0 else if (decoder != null) video.config?.h ?: 0 else frame?.height ?: 0
    LaunchedEffect(keep, live, picW, picH) { onPipReady(keep, live, picW, picH) }

    // In picture-in-picture only the picture is drawn (the small window takes no touches; tapping it brings the
    // full viewer back). The viewer stays where it is in the tree, so the stream and decoder carry on untouched.
    Box(Modifier.fillMaxSize().background(Color.Black)) {
        Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding()) {
            if (!pip) TopBar(
                title = if (windowShared) video.title.ifEmpty { video.app.ifEmpty { "Window" } } else name,
                subtitle = (if (videoOff) "Trackpad · video off" else "${if (touchMode) "Touch" else "Trackpad"} · ${if (decoder != null) preset.label else quality.label}") +
                    (if (windowShared) " · $name" else ""),
                info = ready?.info, shownMonitor = shownMonitor, videoOff = videoOff, video = decoder != null, quality = quality,
                preset = preset, stats = stats, canWindows = canWindows, admin = admin,
                onAdmin = adminToggle@{
                    val r = ready ?: return@adminToggle
                    val sid = active?.id ?: return@adminToggle
                    if (!admin && !r.info.admin) { adminHelp = ""; return@adminToggle }
                    val on = !admin
                    scope.launch {
                        when (val res = r.client.api.screenAdmin(sid, on)) {
                            is ApiResult.Ok -> when (val ch = res.value.challenge) {
                                null -> {
                                    admin = res.value.admin
                                    note = if (admin) "Admin mode: you can see and answer admin prompts on $name" else "Admin mode off"
                                }
                                else -> adminAsk = AdminAsk(r.client.api, sid, ch)
                            }
                            is ApiResult.Err -> if (res.code == 409) adminHelp = res.message else note = res.message
                        }
                    }
                },
                onBack = onBack, onOpenOrbit = onOpenOrbit, onVideoOff = { videoOff = !videoOff },
                onMonitor = pickMonitor,
                onQuality = { q -> qualityId = q.id; prefs.edit { putString(PREF_QUALITY, q.id) } },
                onPreset = { p ->
                    presetId = p.id
                    prefs.edit { putString(PREF_VIDEO_QUALITY, p.id) }
                    video.scale = scaleFor(p)
                    sender?.send(Screen.rate(p, video.scale)) // no reconnect
                },
                onStats = { stats = !stats; prefs.edit { putBoolean(PREF_STATS, stats) } },
                onWindows = { pickerNote = null; picker = true },
                onHelp = { help = true },
            )
            Box(Modifier.weight(1f).fillMaxWidth()) {
                when {
                    ready == null -> Status(conn, onRetry = { retry++ })
                    sender == null -> when (val s = session) {
                        is Session.Denied -> Status(Conn.Failed(s.message), onRetry = { renewed = false; sessionGen++ })
                        else -> Center("Waiting for approval on $name…", busy = true)
                    }
                    videoOff -> if (pip) Center("Remote · $name", busy = false) else Touchpad(sender, mods)
                    else -> {
                        Viewer(frame, sender, trackpad = !touchMode, mods = mods, fitGen = fitGen, video = video, decoder = decoder)
                        val waiting = if (decoder != null) !video.live else frame == null
                        if (waiting) Center(streamError ?: "Waiting for the screen…", busy = streamError == null)
                        if (stats && decoder != null && video.live && !pip) {
                            Text(
                                statsLine(video),
                                Modifier.align(Alignment.TopStart).padding(8.dp).clip(MaterialTheme.shapes.small).background(Color(0xB3000000))
                                    .padding(horizontal = 8.dp, vertical = 4.dp),
                                style = MaterialTheme.typography.labelSmall, color = Color(0xFFE4E4E7), maxLines = 2,
                            )
                        }
                    }
                }
                if (!pip && lockedAt > 0L) Pill("$name is locked or showing an admin prompt · waiting for it",
                    Modifier.align(Alignment.TopCenter).padding(top = 12.dp))
                if (!pip) note?.let { Pill(it, Modifier.align(Alignment.BottomCenter).padding(bottom = 12.dp)) }
                if (help && sender != null && !pip) GestureHelp(videoOff) { help = false; prefs.edit { putBoolean(PREF_HELP, true) } }
            }
            if (sender != null && !pip) {
                if (keyboard) KeyboardPanel(sender, mods)
                BottomBar(
                    keyboard = keyboard, touchMode = touchMode, videoOff = videoOff,
                    onKeyboard = { keyboard = !keyboard },
                    onMode = { touchMode = !touchMode; prefs.edit { putBoolean(PREF_TOUCH, touchMode) }; note = if (touchMode) "Touch: tap where you want to click" else "Trackpad: drag to move the pointer, tap to click" },
                    onPaste = paste,
                    onFit = { fitGen++ },
                )
            }
        }
        val r = ready
        adminHelp?.let { why ->
            if (!pip) ConfirmDialog(
                title = "Admin mode",
                text = why.ifBlank {
                    "Turn on Admin mode once in Orbithread on $name (Settings → Screen sharing). Windows asks for permission there one time, " +
                        "and you choose an admin password. After that you can switch it on here with that password."
                },
                confirm = "OK", onConfirm = { adminHelp = null }, onDismiss = { adminHelp = null }, danger = false, dismiss = "Close",
            )
        }
        adminAsk?.let { ask ->
            if (!pip) AdminPasswordDialog(pc = name, ask = ask, onDone = { ok, msg ->
                adminAsk = null
                if (ok) {
                    admin = true
                    note = "Admin mode: you can see and answer admin prompts on $name"
                } else if (msg != null) note = msg
            }, onAsk = { adminAsk = it })
        }
        if (picker && canWindows && active != null && !pip) {
            WindowPicker(
                pc = name, note = pickerNote, monitors = r.info.monitors, shownMonitor = shownMonitor, window = video.window, fit = fitOn,
                load = { r.client.api.screenWindows(active.id) },
                onWindow = { w ->
                    picker = false
                    pickerNote = null
                    if (w.id != video.window) {
                        video.window = w.id
                        video.app = w.app
                        video.title = w.title
                        sender?.send(Screen.target(shownMonitor, w.id)) // no reconnect; a config + key frame follow
                    }
                },
                onMonitor = pickMonitor,
                onFit = { on ->
                    fitOn = on
                    note = if (on) "Fitting the window to this phone (it goes back when you leave)" else "The window keeps its size until you leave"
                },
                onDismiss = { picker = false; pickerNote = null },
            )
        }
    }
}

/**
 * Remote-control scope: screen view and control (video, touchpad, mouse, keyboard) run only over Tailscale or the
 * home network, never over the Bluetooth link (the PC refuses those routes there too, server.go). Links tries
 * Tailscale, then the home network, then Bluetooth: Bluetooth answering means neither of the others did.
 */
private fun overBluetooth(repo: OrbitRepository, deviceId: String) = repo.transport(deviceId) == Transport.BLUETOOTH

private const val NO_BLUETOOTH = "Screen and trackpad need your home network: Orbithread doesn't control a PC over Bluetooth"

private suspend fun connect(repo: OrbitRepository, deviceId: String, name: String): Conn {
    val api = repo.agentClient(deviceId, CONNECT_MS) ?: return Conn.Failed("Not paired with this PC")
    if (overBluetooth(repo, deviceId)) return Conn.Failed(NO_BLUETOOTH)
    return when (val r = api.screenInfo()) {
        is ApiResult.Ok -> if (r.value.enabled) Conn.Ready(Client(repo, deviceId, api), r.value)
        else Conn.Failed("Screen control is off on $name. Turn it on in Orbithread's settings on that PC.")
        is ApiResult.Err -> Conn.Failed(if (r.code == 404) "Update Orbithread on $name to control it" else r.message)
    }
}

/**
 * Reads the MJPEG stream of [session] (reconnecting with backoff) on IO; frames are decoded on a background thread
 * through a conflated channel so only the latest one is ever decoded and drawn ([draw] false: read and dropped).
 * 401/403 = the session is gone: [onExpired] and stop. A network error re-acquires [client] before the next try.
 */
private suspend fun stream(
    client: Client, monitor: Int, quality: ScreenQuality, from: String, session: String, draw: Boolean,
    onFrame: (ImageBitmap) -> Unit, onError: (String) -> Unit, onExpired: () -> Unit,
) = coroutineScope {
    val frames = Channel<ByteArray>(Channel.CONFLATED)
    launch(Dispatchers.Default) {
        for (bytes in frames) {
            val bmp = BitmapFactory.decodeByteArray(bytes, 0, bytes.size) ?: continue
            val img = bmp.asImageBitmap()
            withContext(Dispatchers.Main) { onFrame(img) }
        }
    }
    var backoff = 1_000L
    while (isActive) {
        val api = client.api
        val r = api.screenStream(monitor, quality, from, session) { if (draw) frames.trySend(it) }
        if (r is ApiResult.Err && (r.code == 401 || r.code == 403)) {
            withContext(Dispatchers.Main) { onExpired() }
            break
        }
        if (r is ApiResult.Err) withContext(Dispatchers.Main) { onError(r.message) } else backoff = 1_000L
        if (r is ApiResult.Err && r.code == 0) client.renew(api)
        delay(backoff)
        backoff = min(backoff * 2, 10_000L)
    }
    frames.close()
}

/**
 * Reads the H.264 stream (PROTOCOL 20.6) until cancelled, reconnecting with backoff; [path] is built (on Main) for
 * each try, so a reconnect keeps the shared window, quality and fit. [onRecord] runs on the reader (IO) thread.
 * 409 (no encoder there, or not a video stream) → [onNoVideo]; 404 → the window is gone ([onWindowGone] true: try
 * again on its monitor at once) or the session is; 401/403/410 → [onExpired].
 */
private suspend fun videoStream(
    client: Client, from: String, path: () -> String, onRecord: (VideoRecord) -> Unit,
    onError: (String) -> Unit, onExpired: () -> Unit, onNoVideo: () -> Unit, onWindowGone: () -> Boolean,
) = coroutineScope {
    var backoff = 1_000L
    while (isActive) {
        val api = client.api
        val p = withContext(Dispatchers.Main) { path() }
        val r = api.screenVideo(p, from, onRecord)
        if (r is ApiResult.Err) {
            when (r.code) {
                409 -> { withContext(Dispatchers.Main) { onNoVideo() }; break }
                404 -> if (withContext(Dispatchers.Main) { onWindowGone() }) continue else { withContext(Dispatchers.Main) { onExpired() }; break }
                401, 403, 410 -> { withContext(Dispatchers.Main) { onExpired() }; break }
                else -> {
                    withContext(Dispatchers.Main) { onError(r.message) }
                    if (r.code == 0) client.renew(api)
                }
            }
        } else backoff = 1_000L
        delay(backoff)
        backoff = min(backoff * 2, 10_000L)
    }
}


@Composable
private fun TopBar(
    title: String, subtitle: String, info: ScreenInfo?, shownMonitor: Int, videoOff: Boolean, video: Boolean, quality: ScreenQuality,
    preset: VideoPreset, stats: Boolean, canWindows: Boolean, admin: Boolean, onAdmin: () -> Unit,
    onBack: () -> Unit, onOpenOrbit: () -> Unit, onVideoOff: () -> Unit, onMonitor: (Int) -> Unit, onQuality: (ScreenQuality) -> Unit,
    onPreset: (VideoPreset) -> Unit, onStats: () -> Unit, onWindows: () -> Unit, onHelp: () -> Unit,
) {
    val c = Orbit.colors
    var menu by remember { mutableStateOf(false) }
    Row(Modifier.fillMaxWidth().background(c.bg).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        IconBtn(R.drawable.ic_chevron_left, "Back", onBack)
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (canWindows) IconBtn(R.drawable.ic_laptop, "Windows and screens", onWindows)
        // Back to Orbit without ending the session (picture-in-picture when it can).
        IconBtn(R.drawable.ic_orbit, "Open Orbithread", onOpenOrbit)
        Box {
            IconBtn(R.drawable.ic_more, "View options", { menu = true })
            OrbitMenu(menu, { menu = false }) {
                if (video) Video.PRESETS.forEach { p ->
                    val what = when (p.id) { "auto" -> " — adapts to the network"; "saver" -> " — 15 fps, 1 Mbit/s"; else -> " — 30 fps, every pixel" }
                    MenuItem("${p.label}$what", if (p.id == preset.id && !videoOff) R.drawable.ic_check else R.drawable.ic_show) { menu = false; onPreset(p) }
                } else Screen.QUALITIES.forEach { q ->
                    val what = when (q.id) { "low" -> " — slow networks"; "high" -> " — crisp text"; else -> "" }
                    MenuItem("${q.label}$what", if (q.id == quality.id && !videoOff) R.drawable.ic_check else R.drawable.ic_show) { menu = false; onQuality(q) }
                }
                MenuItem(if (videoOff) "Show the screen" else "Video off (trackpad only)", if (videoOff) R.drawable.ic_show else R.drawable.ic_hide) { menu = false; onVideoOff() }
                if (canWindows) MenuItem("Share a window…", R.drawable.ic_laptop) { menu = false; onWindows() }
                val monitors = info?.monitors.orEmpty()
                if (monitors.size > 1) monitors.forEach { m ->
                    val label = "Monitor ${m.index + 1}" + (if (m.primary) " (main)" else "") + " · ${m.width}×${m.height}"
                    MenuItem(label, if (m.index == shownMonitor) R.drawable.ic_check else R.drawable.ic_pc) { menu = false; onMonitor(m.index) }
                }
                if (video) MenuItem("Stats", if (stats) R.drawable.ic_check else R.drawable.ic_other) { menu = false; onStats() }
                if (info != null) MenuItem("Admin mode — admin apps and prompts", if (admin) R.drawable.ic_check else R.drawable.tour_shield) { menu = false; onAdmin() }
                MenuItem("Open Orbithread (the screen keeps going)", R.drawable.ic_orbit) { menu = false; onOpenOrbit() }
                MenuItem("Gestures", R.drawable.ic_other) { menu = false; onHelp() }
            }
        }
    }
}

@Composable
private fun BottomBar(
    keyboard: Boolean, touchMode: Boolean, videoOff: Boolean,
    onKeyboard: () -> Unit, onMode: () -> Unit, onPaste: () -> Unit, onFit: () -> Unit,
) {
    val c = Orbit.colors
    Row(Modifier.fillMaxWidth().background(c.bg).padding(horizontal = 4.dp), horizontalArrangement = Arrangement.SpaceEvenly) {
        BarItem(R.drawable.ic_keyboard, "Keyboard", keyboard, onKeyboard)
        if (!videoOff) BarItem(if (touchMode) R.drawable.ic_pc else R.drawable.ic_mouse, if (touchMode) "Touch" else "Trackpad", false, onMode)
        BarItem(R.drawable.ic_clipboard, "Paste", false, onPaste)
        if (!videoOff) BarItem(R.drawable.ic_search, "Fit", false, onFit)
    }
}

@Composable
private fun BarItem(icon: Int, label: String, on: Boolean, onClick: () -> Unit) {
    val c = Orbit.colors
    Column(
        Modifier.height(56.dp).widthIn(min = 72.dp).clip(MaterialTheme.shapes.small).clickable(onClickLabel = label, onClick = onClick)
            .padding(horizontal = 8.dp),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center,
    ) {
        Glyph(icon, if (on) c.text else c.muted, 20.dp)
        Spacer(Modifier.height(3.dp))
        Text(label, style = MaterialTheme.typography.labelSmall, color = if (on) c.text else c.muted, maxLines = 1)
    }
}

@Composable
private fun Status(conn: Conn, onRetry: () -> Unit) = when (conn) {
    is Conn.Failed -> Column(Modifier.fillMaxSize().padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center) {
        Text(conn.message, style = MaterialTheme.typography.bodyMedium, color = Orbit.colors.muted, textAlign = TextAlign.Center)
        Spacer(Modifier.height(12.dp))
        GhostButton("Retry", onRetry, icon = R.drawable.ic_refresh)
    }
    else -> Center("Connecting…", busy = true)
}

@Composable
private fun Center(text: String, busy: Boolean) {
    Column(Modifier.fillMaxSize().padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center) {
        if (busy) {
            CircularProgressIndicator(Modifier.size(20.dp), color = Orbit.colors.muted, strokeWidth = 1.5.dp)
            Spacer(Modifier.height(12.dp))
        }
        Text(text, style = MaterialTheme.typography.bodyMedium, color = Orbit.colors.muted, textAlign = TextAlign.Center)
    }
}

@Composable
private fun Pill(text: String, modifier: Modifier = Modifier) {
    Text(
        text, modifier.clip(MaterialTheme.shapes.small).background(Color(0xE618181B)).border(1.dp, Color(0x33FFFFFF), MaterialTheme.shapes.small)
            .padding(horizontal = 12.dp, vertical = 8.dp),
        style = MaterialTheme.typography.bodySmall, color = Color(0xFFE4E4E7),
    )
}

/** The gesture cheat sheet: shown once, and from the menu. Tap anywhere to close. */
@Composable
private fun GestureHelp(videoOff: Boolean, onClose: () -> Unit) {
    val rows = if (videoOff) listOf(
        "Drag" to "move the pointer", "Tap" to "click", "Two-finger tap" to "right click",
        "Two-finger drag" to "scroll", "Hold, then drag" to "select / drag",
    ) else listOf(
        "Drag" to "move the pointer (the ring)", "Tap" to "click at the pointer", "Tap twice" to "double click",
        "Hold, then drag" to "select text / drag", "Hold and lift" to "right click", "Two-finger tap" to "right click",
        "Two-finger drag" to "scroll", "Pinch" to "zoom (the view follows the pointer)",
        "Touch mode" to "tap exactly where you touch", "Keyboard" to "sticky Ctrl/Alt/Shift/Win + shortcuts",
        "Paste" to "sends the phone's clipboard",
        "Orbithread button / Home" to "back to Orbithread; the screen keeps going in a small window",
    )
    Box(
        Modifier.fillMaxSize().background(Color(0xCC000000)).clickable(onClickLabel = "Close", onClick = onClose).padding(20.dp),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            Modifier.widthIn(max = 420.dp).clip(MaterialTheme.shapes.medium).background(Orbit.colors.panel)
                .border(1.dp, Orbit.colors.line, MaterialTheme.shapes.medium).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text("Gestures", style = MaterialTheme.typography.titleSmall, color = Orbit.colors.text)
            rows.forEach { (g, what) ->
                Row {
                    Text(g, Modifier.width(132.dp), style = MaterialTheme.typography.bodySmall, color = Orbit.colors.text)
                    Text(what, style = MaterialTheme.typography.bodySmall, color = Orbit.colors.muted)
                }
            }
            Text("Tap to close", style = MaterialTheme.typography.labelSmall, color = Orbit.colors.faint)
        }
    }
}

// --- gestures ---

/** What the shared detector reports; positions are in the touch surface's pixels. */
private interface Gestures {
    fun tap(p: Offset)
    /** The finger stays down; [drag]/[dragEnd] follow. */
    fun longPress(p: Offset)
    fun dragStart(p: Offset)
    fun drag(p: Offset, delta: Offset)
    fun dragEnd()
    fun twoFingerTap()
    fun pinch(centroid: Offset, pan: Offset, zoom: Float)
    fun scroll(dy: Float)
}

/** tap · long press · one-finger drag · two fingers: pinch (span changes) or scroll (moves together) or tap. */
private suspend fun PointerInputScope.detect(g: Gestures) = awaitEachGesture {
    val down = awaitFirstDown(requireUnconsumed = false)
    val slop = viewConfiguration.touchSlop
    var last = down.position
    // 1 = tap, 2 = drag, 3 = two fingers; null = long press
    val kind = withTimeoutOrNull(viewConfiguration.longPressTimeoutMillis) {
        var k = 0
        while (k == 0) {
            val e = awaitPointerEvent()
            val c = e.changes.firstOrNull { it.id == down.id }
            k = when {
                e.changes.count { it.pressed } >= 2 -> 3
                c == null || !c.pressed -> 1
                (c.position - down.position).getDistance() > slop -> 2.also { last = c.position }
                else -> 0
            }
        }
        k
    }
    when (kind) {
        1 -> g.tap(down.position)
        3 -> multi(g, down.uptimeMillis, slop)
        else -> {
            if (kind == null) g.longPress(down.position) else {
                g.dragStart(down.position)
                g.drag(last, last - down.position)
            }
            while (true) {
                val e = awaitPointerEvent()
                val c = e.changes.firstOrNull { it.id == down.id } ?: break
                if (!c.pressed) break
                if (c.position != last) { g.drag(c.position, c.position - last); last = c.position }
                c.consume()
            }
            g.dragEnd()
        }
    }
}

private suspend fun androidx.compose.ui.input.pointer.AwaitPointerEventScope.multi(g: Gestures, startMs: Long, slop: Float) {
    var mode = 0 // 0 undecided, 1 pinch, 2 scroll
    var count = 0
    var lastCentroid = Offset.Zero
    var lastSpan = 0f
    var startCentroid = Offset.Zero
    var startSpan = 0f
    var endMs = startMs
    while (true) {
        val e = awaitPointerEvent()
        e.changes.forEach { it.consume() }
        endMs = e.changes.maxOf { it.uptimeMillis }
        val pts = e.changes.filter { it.pressed }
        if (pts.isEmpty()) break
        if (pts.size < 2) { count = pts.size; continue }
        val centroid = pts.fold(Offset.Zero) { a, p -> a + p.position } / pts.size.toFloat()
        val span = pts.map { (it.position - centroid).getDistance() }.average().toFloat()
        if (pts.size != count) { // fingers added/removed: restart the reference
            count = pts.size
            if (mode == 0) { startCentroid = centroid; startSpan = span }
        } else {
            if (mode == 0) mode = when {
                abs(span - startSpan) > slop -> 1
                (centroid - startCentroid).getDistance() > slop -> 2
                else -> 0
            }
            when (mode) {
                1 -> g.pinch(centroid, centroid - lastCentroid, if (lastSpan > 0f) span / lastSpan else 1f)
                2 -> g.scroll(centroid.y - lastCentroid.y)
            }
        }
        lastCentroid = centroid
        lastSpan = span
    }
    if (mode == 0 && endMs - startMs < 400) g.twoFingerTap()
}

/** Wheel notches from finger pixels (fingers down = wheel up, like natural scrolling). */
private class ScrollAcc(private val notchPx: Float) {
    private var acc = 0f
    fun add(dy: Float): Int {
        acc += dy
        val n = (acc / notchPx).toInt()
        acc -= n * notchPx
        return n
    }
}

/**
 * The picture with pinch zoom / pan: the MJPEG [frame], or the H.264 stream rendered by [decoder] into a SurfaceView
 * laid out and scaled the same way, with the PC's pointer drawn over it ([video] cursor records; the video has none).
 * Trackpad: a local pointer ([cursor], 0..1 of the picture) moved by drags and sent as absolute moves, so it is drawn
 * at once (with video: in the PC pointer's shape, re-synced to the PC's pointer while the finger rests) and a zoomed
 * view can follow it. Touch: input lands where the finger is. [fitGen] bumps reset the zoom.
 */
@Composable
private fun Viewer(
    frame: ImageBitmap?, sender: InputSender, trackpad: Boolean, mods: Mods, fitGen: Int,
    video: VideoState? = null, decoder: VideoDecoder? = null,
) {
    var size by remember { mutableStateOf(IntSize.Zero) }
    var zoom by remember { mutableFloatStateOf(1f) }
    var pan by remember { mutableStateOf(Offset.Zero) }
    var cursor by remember(sender) { mutableStateOf(Offset(0.5f, 0.5f)) }
    /** Uptime of the last local pointer move (the PC's pointer re-syncs the local one only while idle). */
    val lastLocal = remember { longArrayOf(0L) }
    val density = LocalDensity.current
    val notch = with(density) { 32.dp.toPx() }
    val margin = with(density) { 56.dp.toPx() }
    val holdSlop = with(density) { 10.dp.toPx() }
    val haptic = LocalHapticFeedback.current
    val img = frame
    val config = video?.config
    val content: IntSize? = if (decoder != null) config?.let { IntSize(it.w, it.h) } else img?.let { IntSize(it.width, it.height) }
    LaunchedEffect(fitGen) { zoom = 1f; pan = Offset.Zero }
    val remote = video?.cursor
    LaunchedEffect(remote) {
        if (remote != null && SystemClock.uptimeMillis() - lastLocal[0] > 600) cursor = Offset(remote.x.toFloat(), remote.y.toFloat())
    }
    val pointerImage = rememberPointerImage(remote?.png?.takeIf { remote.shape == "image" })

    // Where the picture sits (contain-fit), before zoom/pan.
    fun fit(): Pair<Offset, IntSize>? {
        val f = content ?: return null
        if (size.width == 0 || size.height == 0 || f.width == 0 || f.height == 0) return null
        val s = min(size.width / f.width.toFloat(), size.height / f.height.toFloat())
        val w = (f.width * s).roundToInt()
        val h = (f.height * s).roundToInt()
        return Offset((size.width - w) / 2f, (size.height - h) / 2f) to IntSize(w, h)
    }

    val center = Offset(size.width / 2f, size.height / 2f)
    // Screen point → 0..1 of the picture (inverse of translate(pan) + scale(zoom) around the center).
    val toRemote: (Offset) -> Offset? = { p ->
        fit()?.let { (topLeft, s) ->
            val q = center + (p - pan - center) / zoom
            Offset(((q.x - topLeft.x) / s.width).coerceIn(0f, 1f), ((q.y - topLeft.y) / s.height).coerceIn(0f, 1f))
        }
    }

    fun clampPan(p: Offset): Offset {
        val mx = (zoom - 1f) * size.width / 2f
        val my = (zoom - 1f) * size.height / 2f
        return Offset(p.x.coerceIn(-mx, mx), p.y.coerceIn(-my, my))
    }

    val onPinch: (Offset, Offset, Float) -> Unit = { centroid, delta, factor ->
        val z = (zoom * factor).coerceIn(1f, 6f)
        // Keep the point under the fingers fixed, then follow them.
        val p = centroid - center - (centroid - pan - center) * (z / zoom) + delta
        zoom = z
        pan = clampPan(p)
    }
    // Moves the trackpad pointer by finger pixels: slow drags are precise, fast ones travel; finer when zoomed in.
    val nudge: (Offset) -> Unit = nudge@{ d ->
        val (topLeft, s) = fit() ?: return@nudge
        lastLocal[0] = SystemClock.uptimeMillis()
        val gain = 1.3f + (d.getDistance() / 28f).coerceAtMost(2.4f)
        cursor = Offset(
            (cursor.x + d.x * gain / (s.width * zoom)).coerceIn(0f, 1f),
            (cursor.y + d.y * gain / (s.height * zoom)).coerceIn(0f, 1f),
        )
        if (zoom > 1f) { // keep the pointer in view
            val q = topLeft + Offset(cursor.x * s.width, cursor.y * s.height)
            val at = center + (q - center) * zoom + pan
            var p = pan
            if (at.x < margin) p += Offset(margin - at.x, 0f) else if (at.x > size.width - margin) p -= Offset(at.x - (size.width - margin), 0f)
            if (at.y < margin) p += Offset(0f, margin - at.y) else if (at.y > size.height - margin) p -= Offset(0f, at.y - (size.height - margin))
            pan = clampPan(p)
        }
        sender.send(Screen.move(cursor.x, cursor.y))
    }
    // The remembered gesture object always calls the latest lambdas (the picture's size changes with the stream).
    val latestToRemote by rememberUpdatedState(toRemote)
    val latestPinch by rememberUpdatedState(onPinch)
    val latestNudge by rememberUpdatedState(nudge)

    val gestures = remember(sender, trackpad) {
        object : Gestures {
            var dragging = false
            var holding = false
            var held = 0f
            val scroll = ScrollAcc(notch)
            fun at(p: Offset): InputEvent? = if (trackpad) Screen.move(cursor.x, cursor.y)
            else latestToRemote(p)?.let { cursor = it; lastLocal[0] = SystemClock.uptimeMillis(); Screen.move(it.x, it.y) }
            override fun tap(p: Offset) { at(p)?.let { sender.send(it, *mods.wrap(Screen.click())) } }
            override fun longPress(p: Offset) {
                haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                if (trackpad) { holding = true; held = 0f } else at(p)?.let { sender.send(it, *mods.wrap(Screen.click(Screen.RIGHT))) }
            }
            override fun dragStart(p: Offset) { if (!trackpad) at(p)?.let { dragging = true; sender.send(it, Screen.down()) } }
            override fun drag(p: Offset, delta: Offset) {
                if (!trackpad) { if (dragging) at(p)?.let { sender.send(it) }; return }
                if (holding && !dragging) {
                    held += delta.getDistance()
                    if (held < holdSlop) return
                    dragging = true // hold, then drag: press at the pointer and move with it
                    sender.send(Screen.move(cursor.x, cursor.y), Screen.down())
                }
                latestNudge(delta)
            }
            override fun dragEnd() {
                when {
                    dragging -> sender.send(Screen.up())
                    holding -> sender.send(Screen.move(cursor.x, cursor.y), *mods.wrap(Screen.click(Screen.RIGHT))) // hold and lift
                }
                dragging = false
                holding = false
            }
            override fun twoFingerTap() { sender.send(Screen.move(cursor.x, cursor.y), *mods.wrap(Screen.click(Screen.RIGHT))) }
            override fun pinch(centroid: Offset, pan: Offset, zoom: Float) = latestPinch(centroid, pan, zoom)
            override fun scroll(dy: Float) { scroll.add(dy).takeIf { it != 0 }?.let { sender.send(Screen.scroll(it)) } }
        }
    }

    Box(Modifier.fillMaxSize().onSizeChanged { size = it }) {
        // The video surface under a sibling that takes every touch (so the AndroidView never sees them). It exists
        // before the first config (filling the box), so the stream's first key frame finds a surface to decode into.
        if (decoder != null) {
            val (topLeft, s) = fit() ?: (Offset.Zero to size)
            key(decoder) { VideoSurface(decoder, topLeft, s, size, zoom, pan) }
        }
        Box(Modifier.fillMaxSize().pointerInput(gestures) { detect(gestures) }) {
            Canvas(Modifier.fillMaxSize()) {
                val (topLeft, s) = fit() ?: return@Canvas
                fun screenAt(p: Offset): Offset {
                    val q = topLeft + Offset(p.x * s.width, p.y * s.height)
                    return center + (q - center) * zoom + pan
                }
                if (decoder != null) {
                    // The PC's pointer: trackpad at the local pointer (no lag; hidden when the PC hides it and the
                    // finger rests), touch where the PC says.
                    val idle = SystemClock.uptimeMillis() - lastLocal[0] > 1500
                    val p = when {
                        trackpad -> cursor.takeUnless { remote?.on == false && idle }
                        else -> remote?.takeIf { it.on }?.let { Offset(it.x.toFloat(), it.y.toFloat()) }
                    }
                    if (p != null) drawPointer(remote?.shape ?: "default", screenAt(p), pointerImage, remote?.hx ?: 0.0, remote?.hy ?: 0.0)
                    return@Canvas
                }
                val f = img ?: return@Canvas
                withTransform({ translate(pan.x, pan.y); scale(zoom, zoom, center) }) {
                    drawImage(f, dstOffset = IntOffset(topLeft.x.roundToInt(), topLeft.y.roundToInt()), dstSize = s,
                        filterQuality = if (zoom > 1.5f) FilterQuality.Medium else FilterQuality.Low)
                }
                if (trackpad) {
                    val at = screenAt(cursor)
                    val r = 9.dp.toPx()
                    drawCircle(Color(0x99000000), r + 1.5.dp.toPx(), at, style = Stroke(4.dp.toPx()))
                    drawCircle(Color.White, r, at, style = Stroke(2.dp.toPx()))
                    drawCircle(Color.White, 1.5.dp.toPx(), at)
                }
            }
        }
    }
}

/** Video off: a plain touchpad with relative moves. */
@Composable
private fun Touchpad(sender: InputSender, mods: Mods) {
    val c = Orbit.colors
    val notch = with(LocalDensity.current) { 32.dp.toPx() }
    val haptic = LocalHapticFeedback.current
    val gestures = remember(sender) {
        object : Gestures {
            var holding = false
            var rx = 0f
            var ry = 0f
            val scroll = ScrollAcc(notch)
            override fun tap(p: Offset) = sender.send(*mods.wrap(Screen.click()))
            override fun longPress(p: Offset) { // long press + move = drag
                haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                holding = true
                sender.send(Screen.down())
            }
            override fun dragStart(p: Offset) { rx = 0f; ry = 0f }
            override fun drag(p: Offset, delta: Offset) {
                // Light acceleration: faster swipes travel further.
                val gain = 1.2f + (delta.getDistance() / 25f).coerceAtMost(2f)
                rx += delta.x * gain
                ry += delta.y * gain
                val dx = rx.toInt()
                val dy = ry.toInt()
                if (dx != 0 || dy != 0) { rx -= dx; ry -= dy; sender.send(Screen.rel(dx, dy)) }
            }
            override fun dragEnd() { if (holding) { holding = false; sender.send(Screen.up()) } }
            override fun twoFingerTap() = sender.send(*mods.wrap(Screen.click(Screen.RIGHT)))
            override fun pinch(centroid: Offset, pan: Offset, zoom: Float) = Unit
            override fun scroll(dy: Float) { scroll.add(dy).takeIf { it != 0 }?.let { sender.send(Screen.scroll(it)) } }
        }
    }
    Box(
        Modifier.fillMaxSize().padding(16.dp).clip(MaterialTheme.shapes.medium).background(c.panel)
            .border(1.dp, c.line, MaterialTheme.shapes.medium).pointerInput(gestures) { detect(gestures) },
        contentAlignment = Alignment.Center,
    ) {
        Text(
            "Drag to move · Tap to click · Two-finger tap: right click\nTwo-finger drag: scroll · Hold, then move: drag",
            style = MaterialTheme.typography.bodySmall, color = c.faint, textAlign = TextAlign.Center,
        )
    }
}

// --- keyboard ---

private const val SENTINEL = "  "

/**
 * Hidden text field that turns IME input (typing, voice typing, swipe) into `text` events — or key combos while a
 * sticky modifier is on — and deletions into backspace keys; above it the modifier + special-key row and a row of
 * everyday and editor shortcuts.
 */
@Composable
private fun KeyboardPanel(sender: InputSender, mods: Mods) {
    val c = Orbit.colors
    val focus = remember { FocusRequester() }
    val ime = LocalSoftwareKeyboardController.current
    var value by remember { mutableStateOf(TextFieldValue(SENTINEL, TextRange(SENTINEL.length))) }
    LaunchedEffect(Unit) {
        runCatching { focus.requestFocus() }
        ime?.show()
    }
    val key: (String) -> Unit = { k -> sender.send(Screen.key(Screen.combo(mods.active(), k))); mods.consume() }
    Column(Modifier.fillMaxWidth().background(c.bg).padding(vertical = 4.dp)) {
        Row(
            Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 8.dp, vertical = 2.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Screen.MODIFIERS.forEach { (label, k) ->
                val st = mods.state[k] ?: 0
                Chip(if (st == 2) "$label 🔒" else label, on = st > 0, onClick = { mods.tap(k) })
            }
            Screen.KEYS.forEach { (label, k) -> Chip(label, onClick = { key(k) }) }
            Box(
                Modifier.height(40.dp).clip(MaterialTheme.shapes.small).clickable { runCatching { focus.requestFocus() }; ime?.show() }
                    .padding(horizontal = 10.dp),
                contentAlignment = Alignment.Center,
            ) { Glyph(R.drawable.ic_keyboard, c.muted, 18.dp, description = "Show keyboard") }
        }
        Row(
            Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 8.dp, vertical = 2.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Screen.SHORTCUTS.forEach { (label, k) -> Chip(label, subtle = true, onClick = { key(k) }) }
        }
        BasicTextField(
            value = value,
            onValueChange = { v ->
                if (v.composition != null) { value = v; return@BasicTextField }
                val t = v.text
                when {
                    t.startsWith(SENTINEL) -> typed(sender, mods, t.substring(SENTINEL.length))
                    t.length < SENTINEL.length -> repeat(SENTINEL.length - t.length) { key("backspace") }
                }
                value = TextFieldValue(SENTINEL, TextRange(SENTINEL.length))
            },
            keyboardOptions = KeyboardOptions(autoCorrectEnabled = false),
            modifier = Modifier.size(1.dp).alpha(0f).focusRequester(focus),
        )
    }
}

@Composable
private fun Chip(label: String, on: Boolean = false, subtle: Boolean = false, onClick: () -> Unit) {
    val c = Orbit.colors
    Box(
        Modifier.height(40.dp).widthIn(min = 44.dp).clip(MaterialTheme.shapes.small)
            .background(if (on) c.text else if (subtle) c.bg else c.panel)
            .border(1.dp, if (on) c.text else c.line, MaterialTheme.shapes.small).clickable(onClick = onClick)
            .padding(horizontal = 12.dp),
        contentAlignment = Alignment.Center,
    ) { Text(label, style = MaterialTheme.typography.labelMedium, color = if (on) c.bg else c.text, fontSize = 13.sp, maxLines = 1) }
}

/** Committed text → `text` events, newlines → Enter; with sticky modifiers on, each character becomes a combo. */
private fun typed(sender: InputSender, mods: Mods, s: String) {
    if (s.isEmpty()) return
    val m = mods.active()
    if (m.isNotEmpty()) {
        s.forEach { ch ->
            val k = Screen.comboKey(ch)
            sender.send(if (k != null) Screen.key(Screen.combo(m, k, upper = ch.isUpperCase())) else Screen.text(ch.toString()))
        }
        mods.consume()
        return
    }
    val parts = s.split('\n')
    parts.forEachIndexed { i, part ->
        if (part.isNotEmpty()) sender.send(Screen.text(part))
        if (i < parts.lastIndex) sender.send(Screen.key("enter"))
    }
}

/** An admin password challenge from the PC (PROTOCOL 48.4), and what the last try said. */
private data class AdminAsk(val api: OrbitApi, val session: String, val challenge: AdminChallenge, val error: String? = null)

/**
 * Asks for [pc]'s admin password and turns admin mode on with its proof. The password stays in this dialog's memory
 * only: it is never stored or sent (PBKDF2 runs here, off the main thread, about a second). A wrong password asks
 * again with a new challenge ([onAsk]); [onDone] (true = admin mode on; else the message to show, if any) closes it.
 */
@Composable
private fun AdminPasswordDialog(pc: String, ask: AdminAsk, onDone: (Boolean, String?) -> Unit, onAsk: (AdminAsk) -> Unit) {
    val c = Orbit.colors
    var pw by remember(ask) { mutableStateOf("") }
    var busy by remember(ask) { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val submit: () -> Unit = submit@{
        if (busy || pw.isEmpty()) return@submit
        busy = true
        val typed = pw
        scope.launch {
            // A challenge this phone can't answer (bad fields, too many or too few iterations): said in the dialog.
            val proof = if (!AdminProof.answerable(ask.challenge)) null
            else withContext(Dispatchers.Default) { runCatching { AdminProof.prove(typed, ask.challenge) }.getOrNull() }
            if (proof == null) {
                onAsk(ask.copy(error = "This PC's admin password can't be checked from this phone"))
                return@launch
            }
            when (val res = ask.api.screenAdmin(ask.session, true, proof)) {
                is ApiResult.Ok -> when (val ch = res.value.challenge) {
                    null -> onDone(res.value.admin, null)
                    else -> onAsk(ask.copy(challenge = ch, error = res.value.error)) // the challenge expired: a new one
                }
                is ApiResult.Err -> if (res.code == 403) {
                    // wrong: a new challenge for the next try
                    when (val again = ask.api.screenAdmin(ask.session, true)) {
                        is ApiResult.Ok -> again.value.challenge?.let { onAsk(ask.copy(challenge = it, error = res.message)) }
                            ?: onDone(again.value.admin, null)
                        is ApiResult.Err -> onDone(false, again.message)
                    }
                } else onDone(false, res.message)
            }
        }
    }
    androidx.compose.material3.AlertDialog(
        onDismissRequest = { if (!busy) onDone(false, null) },
        confirmButton = { TextBtn("Turn on", submit, c.text, enabled = !busy && pw.isNotEmpty()) },
        dismissButton = { TextBtn("Cancel", { onDone(false, null) }, c.muted, enabled = !busy) },
        title = {
            NoObscuredTouches()
            Text("Admin password for $pc", style = MaterialTheme.typography.titleLarge)
        },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Field(
                    pw, { pw = it }, "Admin password",
                    keyboard = KeyboardOptions(keyboardType = androidx.compose.ui.text.input.KeyboardType.Password, autoCorrectEnabled = false),
                    visual = androidx.compose.ui.text.input.PasswordVisualTransformation(), error = ask.error != null && !busy,
                    onDone = submit,
                )
                when {
                    busy -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        CircularProgressIndicator(Modifier.size(16.dp), color = c.muted, strokeWidth = 2.dp)
                        Text("Checking the password…", style = MaterialTheme.typography.bodyMedium)
                    }
                    ask.error != null -> Text(ask.error, color = c.bad, style = MaterialTheme.typography.bodyMedium)
                    else -> Text("The password set for Admin mode in Orbithread on $pc.", style = MaterialTheme.typography.bodyMedium)
                }
            }
        },
        containerColor = c.surface, titleContentColor = c.text, textContentColor = c.muted,
        shape = IslandShape, tonalElevation = 0.dp,
    )
}
