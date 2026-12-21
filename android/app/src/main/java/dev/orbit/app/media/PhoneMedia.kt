// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.media

import android.app.PendingIntent
import android.content.ActivityNotFoundException
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.media.AudioAttributes
import android.media.AudioDeviceCallback
import android.media.AudioDeviceInfo
import android.media.AudioManager
import android.media.MediaMetadata
import android.media.session.MediaController
import android.media.session.MediaSessionManager
import android.media.session.PlaybackState
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.provider.Settings
import android.view.KeyEvent
import androidx.core.content.edit
import dev.orbit.app.data.ActionOutcome
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.notify.Notifier
import dev.orbit.app.notify.OrbitNotificationListener
import dev.orbit.shared.Device
import dev.orbit.shared.Media
import dev.orbit.shared.MediaControl
import dev.orbit.shared.PlaySnap
import dev.orbit.app.sync.DeviceSync
import java.io.ByteArrayOutputStream

/**
 * This phone's now playing (PROTOCOL 22): the active MediaSession, seen through the notification listener (so only
 * while notification access is on). A change of state, track, controls, art or output asks the repository to report
 * again ([OrbitRepository.mediaChanged], ≥ 2 s apart); nothing here polls. Also applies `media_control`.
 */
object PhoneMedia {
    private val main = Handler(Looper.getMainLooper())
    private var app: Context? = null
    private var msm: MediaSessionManager? = null
    private var sessions: List<MediaController> = emptyList()
    @Volatile private var controller: MediaController? = null
    @Volatile private var current: Media? = null
    private var artKey: String? = null
    private var art: String? = null
    /** Playback as last seen, for play-start detection (SYNC §3); null until the first update after [start]. */
    private var snap: PlaySnap? = null
    private var primed = false

    /** What this phone plays now (with art); null when nothing does or the listener is off. */
    fun current(): Media? = current

    /** Package of the session [current] describes (for the output switcher). */
    fun currentPackage(): String? = controller?.packageName

    private val sessionsListener = MediaSessionManager.OnActiveSessionsChangedListener { list -> onSessions(list) }

    private val callback = object : MediaController.Callback() {
        override fun onPlaybackStateChanged(state: PlaybackState?) = update()
        override fun onMetadataChanged(metadata: MediaMetadata?) = update()
        override fun onSessionDestroyed() = update()
    }

    private val devices = object : AudioDeviceCallback() {
        override fun onAudioDevicesAdded(added: Array<out AudioDeviceInfo>?) = update()
        override fun onAudioDevicesRemoved(removed: Array<out AudioDeviceInfo>?) = update()
    }

    /** From [OrbitNotificationListener.onListenerConnected] (main thread). */
    fun start(context: Context) {
        val a = context.applicationContext
        app = a
        primed = false // what already plays when the listener connects is not a play-start
        val m = a.getSystemService(MediaSessionManager::class.java) ?: return
        val cn = ComponentName(a, OrbitNotificationListener::class.java)
        runCatching {
            msm?.removeOnActiveSessionsChangedListener(sessionsListener)
            m.addOnActiveSessionsChangedListener(sessionsListener, cn, main)
            msm = m
            a.getSystemService(AudioManager::class.java)?.registerAudioDeviceCallback(devices, main)
            onSessions(m.getActiveSessions(cn))
        }
    }

    /** Listener disconnected / destroyed: forget the sessions and report "nothing playing". */
    fun stop() {
        runCatching { msm?.removeOnActiveSessionsChangedListener(sessionsListener) }
        msm = null
        runCatching { app?.getSystemService(AudioManager::class.java)?.unregisterAudioDeviceCallback(devices) }
        sessions.forEach { runCatching { it.unregisterCallback(callback) } }
        sessions = emptyList()
        update()
        primed = false
    }

    private fun onSessions(list: List<MediaController>?) {
        val own = app?.packageName
        sessions.forEach { runCatching { it.unregisterCallback(callback) } }
        sessions = list.orEmpty().filter { it.packageName != own }.take(MAX_SESSIONS)
        sessions.forEach { runCatching { it.registerCallback(callback, main) } }
        update()
    }

    /** The session that plays, else the top one with something loaded. */
    private fun pick(list: List<MediaController>): MediaController? =
        list.firstOrNull { stateOf(it.playbackState) == MediaControl.PLAYING }
            ?: list.firstOrNull { it.metadata != null && stateOf(it.playbackState) != MediaControl.STOPPED }
            ?: list.firstOrNull { it.metadata != null }

    private fun update() {
        val ctx = app ?: return
        val c = pick(sessions)
        controller = c
        val m = c?.let { runCatching { build(ctx, it) }.getOrNull() }
        val prev = current
        current = m
        if (MediaControl.changed(prev, m, System.currentTimeMillis())) OrbitRepository.get(ctx).mediaChanged()
        val now = PlaySnap(c?.packageName, m?.playing == true)
        val before = snap
        snap = now
        if (primed) DeviceSync.onLocalMedia(ctx, before, now) else primed = true
    }

    private fun stateOf(ps: PlaybackState?): String = when (ps?.state) {
        PlaybackState.STATE_PLAYING, PlaybackState.STATE_BUFFERING, PlaybackState.STATE_CONNECTING,
        PlaybackState.STATE_FAST_FORWARDING, PlaybackState.STATE_REWINDING, PlaybackState.STATE_SKIPPING_TO_NEXT,
        PlaybackState.STATE_SKIPPING_TO_PREVIOUS, PlaybackState.STATE_SKIPPING_TO_QUEUE_ITEM -> MediaControl.PLAYING
        PlaybackState.STATE_PAUSED -> MediaControl.PAUSED
        else -> MediaControl.STOPPED
    }

    private fun build(ctx: Context, c: MediaController): Media? {
        val ps = c.playbackState
        val md = c.metadata
        val state = stateOf(ps)
        if (md == null && state == MediaControl.STOPPED) return null
        fun text(vararg keys: String) = keys.firstNotNullOfOrNull { k -> md?.getString(k)?.trim()?.takeIf { it.isNotEmpty() } }?.take(300)
        val title = text(MediaMetadata.METADATA_KEY_TITLE, MediaMetadata.METADATA_KEY_DISPLAY_TITLE)
        val artist = text(MediaMetadata.METADATA_KEY_ARTIST, MediaMetadata.METADATA_KEY_ALBUM_ARTIST, MediaMetadata.METADATA_KEY_DISPLAY_SUBTITLE)
        val album = text(MediaMetadata.METADATA_KEY_ALBUM)
        val duration = md?.getLong(MediaMetadata.METADATA_KEY_DURATION)?.takeIf { it > 0 }
        val playing = state == MediaControl.PLAYING
        val raw = if (ps == null || ps.state == PlaybackState.STATE_NONE || ps.position < 0) null else {
            val since = SystemClock.elapsedRealtime() - ps.lastPositionUpdateTime
            val p = if (playing && ps.lastPositionUpdateTime > 0 && since > 0) ps.position + (since * ps.playbackSpeed).toLong() else ps.position
            if (duration != null) p.coerceIn(0, duration) else p
        }
        val (pos, at) = MediaControl.sampledAt(raw, System.currentTimeMillis(), playing)
        val actions = ps?.actions ?: 0L
        return Media(
            app = label(ctx, c.packageName), title = title, artist = artist, album = album, state = state,
            positionMs = pos, durationMs = duration, at = at.takeIf { pos != null },
            canPrev = actions and PlaybackState.ACTION_SKIP_TO_PREVIOUS != 0L,
            canNext = actions and PlaybackState.ACTION_SKIP_TO_NEXT != 0L,
            canSeek = actions and PlaybackState.ACTION_SEEK_TO != 0L && duration != null,
            art = artOf(c.packageName, title, artist, album, md), output = outputName(ctx),
        )
    }

    /** Art is encoded again only when the track (or its bitmap) changes. */
    private fun artOf(pkg: String, title: String?, artist: String?, album: String?, md: MediaMetadata?): String? {
        val bmp = md?.let {
            it.getBitmap(MediaMetadata.METADATA_KEY_ART) ?: it.getBitmap(MediaMetadata.METADATA_KEY_ALBUM_ART)
                ?: it.getBitmap(MediaMetadata.METADATA_KEY_DISPLAY_ICON)
        }
        val key = "$pkg|$title|$artist|$album|${bmp?.let { "${System.identityHashCode(it)}:${it.width}x${it.height}" }}"
        if (key == artKey) return art
        artKey = key
        art = bmp?.let { runCatching { encode(it) }.getOrNull() }
        return art
    }

    private fun encode(src: Bitmap): String? {
        val soft = if (Build.VERSION.SDK_INT >= 26 && src.config == Bitmap.Config.HARDWARE) src.copy(Bitmap.Config.ARGB_8888, false) else src
        val (w, h) = MediaControl.artSize(soft.width, soft.height)
        if (w <= 0) return null
        val scaled = if (w == soft.width && h == soft.height) soft else Bitmap.createScaledBitmap(soft, w, h, true)
        return try {
            MediaControl.artUri { q -> ByteArrayOutputStream().also { scaled.compress(Bitmap.CompressFormat.JPEG, q, it) }.toByteArray() }
        } finally {
            if (scaled !== src && scaled !== soft) scaled.recycle()
            if (soft !== src) soft.recycle()
        }
    }

    private val labels = HashMap<String, String>()

    private fun label(ctx: Context, pkg: String): String = synchronized(labels) {
        labels.getOrPut(pkg) {
            val pm = ctx.packageManager
            runCatching { pm.getApplicationLabel(pm.getApplicationInfo(pkg, 0)).toString() }.getOrDefault(pkg)
        }
    }

    /** Where media plays now: the routed device (Android 13+), else the likeliest output (Bluetooth, wired, speaker). */
    fun outputName(ctx: Context): String? {
        val am = ctx.getSystemService(AudioManager::class.java) ?: return null
        val routed = if (Build.VERSION.SDK_INT >= 33) runCatching {
            am.getAudioDevicesForAttributes(
                AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA).setContentType(AudioAttributes.CONTENT_TYPE_MUSIC).build(),
            ).firstOrNull()
        }.getOrNull() else null
        val d = routed ?: runCatching { am.getDevices(AudioManager.GET_DEVICES_OUTPUTS) }.getOrNull()
            ?.filter { rank(it.type) < 99 }?.minByOrNull { rank(it.type) }
        return d?.let { nameOf(it) }
    }

    private fun rank(type: Int): Int = when (type) {
        AudioDeviceInfo.TYPE_BLUETOOTH_A2DP, AudioDeviceInfo.TYPE_HEARING_AID, TYPE_BLE_HEADSET, TYPE_BLE_SPEAKER -> 0
        AudioDeviceInfo.TYPE_USB_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES -> 1
        AudioDeviceInfo.TYPE_USB_DEVICE, AudioDeviceInfo.TYPE_USB_ACCESSORY, AudioDeviceInfo.TYPE_DOCK -> 2
        AudioDeviceInfo.TYPE_HDMI, AudioDeviceInfo.TYPE_LINE_ANALOG, AudioDeviceInfo.TYPE_LINE_DIGITAL -> 3
        AudioDeviceInfo.TYPE_BUILTIN_SPEAKER -> 9
        else -> 99
    }

    private fun nameOf(d: AudioDeviceInfo): String {
        val product = d.productName?.toString()?.trim()?.takeIf { it.isNotEmpty() && it != Build.MODEL }
        return when (d.type) {
            AudioDeviceInfo.TYPE_BUILTIN_SPEAKER, AudioDeviceInfo.TYPE_BUILTIN_EARPIECE -> "Phone speaker"
            AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES -> "Wired headphones"
            AudioDeviceInfo.TYPE_BLUETOOTH_A2DP, AudioDeviceInfo.TYPE_HEARING_AID, TYPE_BLE_HEADSET, TYPE_BLE_SPEAKER -> product ?: "Bluetooth"
            AudioDeviceInfo.TYPE_USB_HEADSET, AudioDeviceInfo.TYPE_USB_DEVICE, AudioDeviceInfo.TYPE_USB_ACCESSORY -> product ?: "USB audio"
            AudioDeviceInfo.TYPE_HDMI -> "HDMI"
            else -> product ?: "Speaker"
        }
    }

    // --- controls ---

    /**
     * PROTOCOL 22.2 on this phone: transport on the active session (media keys when notification access is off;
     * seek needs the session), `volume` sets STREAM_MUSIC, `output_picker` opens nothing itself (see [notifyOutputPicker]).
     */
    fun control(ctx: Context, action: String, positionMs: Long? = null, value: Int? = null): ActionOutcome {
        if (action == MediaControl.VOLUME) {
            val v = value ?: return ActionOutcome(false, "No volume given")
            val am = ctx.getSystemService(AudioManager::class.java) ?: return ActionOutcome(false, "No audio")
            val max = am.getStreamMaxVolume(AudioManager.STREAM_MUSIC)
            return runCatching { am.setStreamVolume(AudioManager.STREAM_MUSIC, (v.coerceIn(0, 100) * max + 50) / 100, 0) }
                .fold({ ActionOutcome(true, "Volume ${v.coerceIn(0, 100)}%") }, { ActionOutcome(false, "Can't change the volume") })
        }
        if (action !in MediaControl.TRANSPORT) return ActionOutcome(false, "Unknown media action")
        val c = controller
        if (c == null) {
            val key = KEYS[action] ?: return ActionOutcome(false, "Turn on notification access in Orbithread to seek")
            val am = ctx.getSystemService(AudioManager::class.java) ?: return ActionOutcome(false, "No audio")
            am.dispatchMediaKeyEvent(KeyEvent(KeyEvent.ACTION_DOWN, key))
            am.dispatchMediaKeyEvent(KeyEvent(KeyEvent.ACTION_UP, key))
            return ActionOutcome(true, "Sent")
        }
        val t = c.transportControls
        runCatching {
            when (action) {
                MediaControl.PLAY_PAUSE -> if (stateOf(c.playbackState) == MediaControl.PLAYING) t.pause() else t.play()
                MediaControl.PLAY -> t.play()
                MediaControl.PAUSE -> t.pause()
                MediaControl.NEXT -> t.skipToNext()
                MediaControl.PREVIOUS -> t.skipToPrevious()
                MediaControl.STOP -> t.stop()
                MediaControl.SEEK -> t.seekTo((positionMs ?: return ActionOutcome(false, "No position given")).coerceAtLeast(0))
            }
        }.onFailure { return ActionOutcome(false, "${label(ctx, c.packageName)} refused it") }
        return ActionOutcome(true, "Sent")
    }

    /**
     * The system media output switcher for [pkg] (PROTOCOL 22.3): `android.settings.panel.action.MEDIA_OUTPUT`,
     * else Bluetooth settings.
     */
    fun outputIntent(ctx: Context, pkg: String? = currentPackage()): Intent {
        val panel = Intent(ACTION_MEDIA_OUTPUT).putExtra(EXTRA_PACKAGE_NAME, pkg ?: ctx.packageName).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        return if (panel.resolveActivity(ctx.packageManager) != null) panel
        else Intent(Settings.ACTION_BLUETOOTH_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }

    /** "Output" on this phone's own player (the app is in front). */
    fun openOutputSwitcher(ctx: Context) {
        try {
            ctx.startActivity(outputIntent(ctx))
        } catch (_: ActivityNotFoundException) {
            runCatching { ctx.startActivity(Intent(Settings.ACTION_BLUETOOTH_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
        }
    }

    /** `output_picker` from a PC: Android forbids background activity starts, so a notification opens the switcher. */
    fun notifyOutputPicker(ctx: Context, from: String) {
        val pi = PendingIntent.getActivity(ctx, OUTPUT_REQUEST, outputIntent(ctx), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val what = current?.line
        val n = Notifier.builder(ctx, Notifier.CH_RECEIVED)
            .setContentTitle("Choose where audio plays")
            .setContentText(listOfNotNull(what, "asked by $from").joinToString(" · "))
            .setAutoCancel(true)
            .setTimeoutAfter(120_000)
            .setContentIntent(pi)
            .build()
        Notifier.post(ctx, "media_output", Notifier.ID_ITEM, n)
    }

    // --- "Media on PC" tile: the last PC that played ---

    private const val PREFS = "orbit_media"
    private const val LAST_PC = "lastPc"

    /** Remembers the PC that plays now (called after each refresh). */
    fun notePlaying(ctx: Context, devices: List<Device>) {
        val id = devices.firstOrNull { it.agent && it.media?.playing == true }?.id ?: return
        val prefs = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        if (prefs.getString(LAST_PC, null) != id) prefs.edit { putString(LAST_PC, id) }
    }

    /** The PC playing now, else the last one that played, else any PC with a session. */
    fun lastPc(ctx: Context, devices: List<Device>): Device? {
        val pcs = devices.filter { it.agent }
        pcs.firstOrNull { it.media?.playing == true }?.let { return it }
        val last = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(LAST_PC, null)
        return pcs.firstOrNull { it.id == last } ?: pcs.firstOrNull { it.media != null }
    }

    private const val MAX_SESSIONS = 8
    private const val OUTPUT_REQUEST = 0x6d6f
    private const val ACTION_MEDIA_OUTPUT = "android.settings.panel.action.MEDIA_OUTPUT"
    private const val EXTRA_PACKAGE_NAME = "com.android.settings.panel.extra.PACKAGE_NAME"
    // AudioDeviceInfo.TYPE_BLE_HEADSET / TYPE_BLE_SPEAKER (API 31); plain ints so older SDKs compare safely.
    private const val TYPE_BLE_HEADSET = 26
    private const val TYPE_BLE_SPEAKER = 27
    private val KEYS = mapOf(
        MediaControl.PLAY_PAUSE to KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, MediaControl.PLAY to KeyEvent.KEYCODE_MEDIA_PLAY,
        MediaControl.PAUSE to KeyEvent.KEYCODE_MEDIA_PAUSE, MediaControl.NEXT to KeyEvent.KEYCODE_MEDIA_NEXT,
        MediaControl.PREVIOUS to KeyEvent.KEYCODE_MEDIA_PREVIOUS, MediaControl.STOP to KeyEvent.KEYCODE_MEDIA_STOP,
    )
}
