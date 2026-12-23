// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.medialink

import android.annotation.SuppressLint
import android.app.Notification
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioPlaybackCaptureConfiguration
import android.media.AudioRecord
import android.media.AudioTrack
import android.media.MediaRecorder
import android.media.projection.MediaProjection
import android.media.projection.MediaProjectionManager
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.Process
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.SettingsData
import dev.orbit.app.notify.Notifier
import dev.orbit.shared.ApiResult
import dev.orbit.shared.JitterBuffer
import dev.orbit.shared.MediaLinks
import dev.orbit.shared.OrbitApi
import dev.orbit.shared.Palette
import dev.orbit.shared.PhoneLinkRequest
import dev.orbit.shared.PhoneLinkStream
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.job
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.launch
import java.io.IOException
import java.io.OutputStream
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.coroutines.coroutineContext
import kotlin.concurrent.thread

/**
 * One running phone ↔ PC media link (PROTOCOL 29.5) as its own foreground service with a persistent notification and
 * **Stop**. Start: [PcMedia.start] (ACTION_START with the PC, an optional ticket, low, webcam). The link picks the
 * transport that answers now ([OrbitRepository.agentClient]), refuses what Bluetooth can't carry ([MediaLinks.refusal]), asks
 * the PC with `POST /api/phone/link`, then streams ([stream]) on that same client until the PC or the user ends it.
 * A refusal or failure here tells the PC with `DELETE /api/phone/link/{kind}`; so does the user's Stop.
 */
abstract class LinkService : Service() {
    abstract val kind: String
    /** ServiceInfo.FOREGROUND_SERVICE_TYPE_* and the API level it needs. */
    protected abstract val fgsType: Int
    protected abstract val fgsTypeSdk: Int
    protected abstract val notificationId: Int
    protected abstract fun title(pc: String): String
    protected abstract val icon: Int

    /** Streams on [api] for the PC's answer [st] until the link ends; [active] turns false on Stop. */
    protected abstract suspend fun stream(api: OrbitApi, st: PhoneLinkStream, low: Boolean): ApiResult<Unit>

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private var job: Job? = null
    @Volatile private var gen = 0
    @Volatile var pcId: String = ""
        private set
    @Volatile protected var pcName: String = ""
    @Volatile protected var low = false
    @Volatile protected var facing: String? = null
    /** Camera only: it is the PC's webcam (29.8), as far as this phone was told. */
    @Volatile protected var webcam = false
    @Volatile protected var api: OrbitApi? = null
        private set
    @Volatile private var stopped = false
    @Volatile private var status = "Connecting…"
    /** Echo guard (EchoGuard): the other end is muted now; null = not applicable / not known yet. */
    @Volatile protected var muteOn: Boolean? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        Notifier.createChannels(this)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_START -> begin(intent)
            // the widget's one-tap "Play on this phone": the same PC again = back to the PC
            ACTION_TOGGLE -> if (live[kind] === this && pcId == intent.getStringExtra(EXTRA_PC)) stopLink(tellPc = true) else begin(intent)
            ACTION_STOP -> if (live[kind] === this) stopLink(tellPc = true) else finish(gen)
            ACTION_MUTE -> muteOn?.let { setMute(!it, byUser = true) }
            else -> onCommand(intent)
        }
        return START_NOT_STICKY
    }

    /** Extra notification buttons (camera: switch, torch). */
    protected open fun onCommand(intent: Intent?) {}

    private fun begin(i: Intent) {
        val pc = i.getStringExtra(EXTRA_PC).orEmpty()
        val name = i.getStringExtra(EXTRA_PC_NAME).orEmpty().ifBlank { "your PC" }
        // One link per kind: a new start (another PC, or a fresh ticket) replaces the running one.
        val old = api.takeIf { live.containsKey(kind) && pcId.isNotEmpty() && pcId != pc }
        val oldKind = kind
        if (old != null) PcMedia.scope.launch { runCatching { old.phoneLinkStop(oldKind) } }
        job?.cancel()
        if (pcId.isNotEmpty() && pcId != pc) PcMedia.clear(kind, pcId)
        val myGen = ++gen
        pcId = pc; pcName = name
        low = i.getBooleanExtra(EXTRA_LOW, false)
        facing = i.getStringExtra(EXTRA_FACING)
        webcam = i.getBooleanExtra(EXTRA_WEBCAM, false)
        stopped = false
        api = null
        muteOn = null
        status = "Connecting to $name…"
        onIntent(i)
        if (!goForeground()) {
            PcMedia.refuse(this, pc, name, kind, "Android didn't allow it to start in the background", webcam)
            finish(myGen)
            return
        }
        if (pc.isEmpty()) { finish(myGen); return }
        live[kind] = this
        PcMedia.publish(PcMedia.Running(kind, pc, name, low, status, facing = facing, webcam = webcam))
        val ticket = i.getStringExtra(EXTRA_TICKET)
        job = scope.launch { run(myGen, ticket) }
    }

    /** The start intent's extras before the link runs (speakers: the screen-capture consent). */
    protected open fun onIntent(i: Intent) {}

    private suspend fun run(myGen: Int, ticket: String?) {
        val repo = OrbitRepository.get(this)
        try {
            val a = repo.settings.snapshot().agent(pcId) ?: return fail(myGen, "Not paired with this PC", tell = false)
            val client = repo.agentClient(a.id, PcMedia.TIMEOUT) ?: return fail(myGen, "Can't reach ${a.name}", tell = false)
            api = client
            MediaLinks.refusal(kind, low, repo.transport(a.id))?.let { return fail(myGen, it, tell = true) }
            if (!PcMedia.hasPermission(this, kind)) return fail(myGen, "Permission not allowed", tell = true)
            val mute = requestMute(repo.settings.snapshot())
            val (out, outName) = requestOut()
            val st = when (val r = client.phoneLinkStart(PhoneLinkRequest(kind, ticket, low.takeIf { it }, mute.takeIf { it }, out, outName,
                webcam = webcam.takeIf { it && ticket == null }))) {
                is ApiResult.Ok -> r.value
                is ApiResult.Err -> return fail(myGen, startError(r, a.name), tell = r.code == 0)
            }
            if (st.direct) { // the PC plays on these earbuds itself (PROTOCOL 29.7): nothing to stream until Stop
                setStatus(myGen, "On ${st.output ?: outName ?: "your earbuds"} straight from ${a.name}", on = true)
                awaitCancellation()
            }
            if (st.stream.isEmpty()) return fail(myGen, "Unexpected reply from ${a.name}", tell = true)
            if (st.webcam != null && myGen == gen) webcam = true
            setStatus(myGen, runningText(st), on = true)
            val r = stream(client, st, low)
            if (!stopped && myGen == gen && r is ApiResult.Err) {
                PcMedia.notifyFailure(this, pcId, kind, "${PcMedia.title(kind, webcam)} ended · ${a.name}", r.message)
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (!stopped && myGen == gen) fail(myGen, e.message ?: "Failed", tell = true)
        } finally {
            if (myGen == gen) finish(myGen)
        }
    }

    protected open fun runningText(st: PhoneLinkStream): String = "On"

    /** `POST /api/phone/link` "out"/"outName": this phone's Bluetooth media output (listen only, PROTOCOL 29.7). */
    protected open fun requestOut(): Pair<String?, String?> = null to null

    /** `POST /api/phone/link` "mute": ask the PC to mute its speakers for this link (listen only). */
    protected open fun requestMute(s: SettingsData): Boolean = false

    /**
     * Mutes / unmutes the other end of the link (notification button, the PC card); [byUser] false = the echo guard
     * gave the sound back on its own. No-op for links without one.
     */
    open fun setMute(on: Boolean, byUser: Boolean) {}

    /** The notification's mute button label ("Mute PC" / "Unmute phone"); null = no button. */
    protected open fun muteLabel(on: Boolean): String? = null

    private fun startError(r: ApiResult.Err, pc: String): String = when (r.code) {
        403 -> if (r.message == "Forbidden") "$pc said no" else r.message
        404 -> "Update Orbithread on $pc to use this"
        409 -> r.message.takeIf { it.isNotBlank() && !it.startsWith("HTTP") }
            ?: if (kind == MediaLinks.MIC) MediaLinks.noCableHint(pc) else "Not available on $pc"
        else -> r.message
    }

    private fun fail(myGen: Int, why: String, tell: Boolean) {
        if (myGen != gen) return
        PcMedia.notifyFailure(this, pcId, kind, "${PcMedia.title(kind, webcam)} · $pcName", why)
        if (tell) tellPc()
        finish(myGen)
    }

    private fun tellPc() {
        val a = api
        val pc = pcId
        val k = kind
        val app = applicationContext
        PcMedia.scope.launch {
            runCatching { if (a != null) a.phoneLinkStop(k) else OrbitRepository.get(app).callAgentById(pc, PcMedia.TIMEOUT) { phoneLinkStop(k) } }
        }
    }

    /** Stop (the notification, the PC card, unpair; [tellPc] false when the PC itself said stop). */
    fun stopLink(tellPc: Boolean) {
        stopped = true
        if (tellPc) tellPc()
        job?.cancel()
        onStopLink()
        finish(gen)
    }

    /** Releases what [stream] holds when it is blocked outside the socket (the camera). */
    protected open fun onStopLink() {}

    private fun finish(myGen: Int) {
        if (myGen != gen) return
        if (live[kind] === this) live.remove(kind)
        PcMedia.clear(kind, pcId)
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onDestroy() {
        if (live[kind] === this) live.remove(kind)
        PcMedia.clear(kind, pcId)
        scope.cancel()
        super.onDestroy()
    }

    protected fun setStatus(myGen: Int = gen, text: String, on: Boolean = true) {
        if (myGen != gen) return
        status = text
        PcMedia.publish(PcMedia.Running(kind, pcId, pcName, low, text, on, facing, torchOn, muteOn, webcam))
        Notifier.post(this, null, notificationId, notification())
    }

    open val torchOn: Boolean get() = false

    private fun goForeground(): Boolean {
        val type = if (Build.VERSION.SDK_INT >= fgsTypeSdk) fgsType else if (Build.VERSION.SDK_INT >= 29) ServiceInfo.FOREGROUND_SERVICE_TYPE_MANIFEST else 0
        return runCatching { ServiceCompat.startForeground(this, notificationId, notification(), type) }.isSuccess
    }

    protected fun servicePending(action: String): PendingIntent =
        PendingIntent.getService(this, "$kind|$action".hashCode(), Intent(this, javaClass).setAction(action),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)

    /** "Orbit is using your mic for Desk PC" · status · Stop (+ [extraActions]). */
    protected open fun notification(): Notification {
        val b = Notifier.builder(this, Notifier.CH_LINKS)
            .setSmallIcon(icon)
            .setContentTitle(title(pcName))
            .setContentText(status)
            .setOngoing(true)
            .setSilent(true)
            .setShowWhen(false)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .setContentIntent(Notifier.openApp(this, pcId.ifEmpty { null }))
            .addAction(R.drawable.ic_close, "Stop", servicePending(ACTION_STOP))
        muteAction()?.let { (label, pi) -> b.addAction(R.drawable.ic_mute, label, pi) }
        extraActions(b)
        return b.build()
    }

    protected open fun extraActions(b: NotificationCompat.Builder) {}

    /** The mute button (label, intent) while the mute state is known. */
    protected fun muteAction(): Pair<String, PendingIntent>? =
        muteOn?.let { m -> muteLabel(!m)?.let { it to servicePending(ACTION_MUTE) } }

    protected val statusText: String get() = status

    /** Uploads PCM from [rec] (already recording) as 20 ms chunks until Stop, a read error or the PC closing. */
    protected suspend fun pumpPcm(
        api: OrbitApi, st: PhoneLinkStream, format: MediaLinks.Format, rec: AudioRecord, onChunk: ((ByteArray, Int) -> Unit)? = null,
    ): ApiResult<Unit> {
        val job = coroutineContext.job
        return api.phoneLinkSend(kind, st.stream, format.contentType) { out: OutputStream ->
            val buf = ByteArray(format.bytes(20))
            while (job.isActive && !stopped) {
                val n = rec.read(buf, 0, buf.size)
                if (n < 0) throw IOException("Audio capture failed ($n)")
                if (n > 0) { out.write(buf, 0, n); out.flush(); onChunk?.invoke(buf, n) }
            }
        }
    }

    protected val isStopped: Boolean get() = stopped

    companion object {
        const val ACTION_START = "dev.orbit.link.START"
        const val ACTION_STOP = "dev.orbit.link.STOP"
        const val ACTION_TOGGLE = "dev.orbit.link.TOGGLE"
        const val ACTION_SWITCH = "dev.orbit.link.SWITCH"
        const val ACTION_TORCH = "dev.orbit.link.TORCH"
        const val ACTION_MUTE = "dev.orbit.link.MUTE"
        const val EXTRA_PC = "pc"
        const val EXTRA_PC_NAME = "pcName"
        const val EXTRA_TICKET = "ticket"
        const val EXTRA_LOW = "low"
        const val EXTRA_FACING = "facing"
        const val EXTRA_WEBCAM = "webcam"
        const val EXTRA_PROJ_CODE = "projCode"
        const val EXTRA_PROJ_DATA = "projData"

        /** kind → the service running it. */
        val live = ConcurrentHashMap<String, LinkService>()
    }
}

/** "Use as PC microphone": 16 kHz mono PCM16 into the PC's virtual cable (29.2). Type microphone. */
@SuppressLint("InlinedApi") // the type is used only from fgsTypeSdk on
class MicLinkService : LinkService() {
    override val kind = MediaLinks.MIC
    override val fgsType = ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE
    override val fgsTypeSdk = 30
    override val notificationId = Notifier.ID_LINK_MIC
    override val icon = R.drawable.ic_mic
    override fun title(pc: String) = "Orbithread is using your mic for $pc"
    override fun runningText(st: PhoneLinkStream) = st.mic?.takeIf { it.isNotBlank() }?.let { "Into “$it” · apps on the PC pick “CABLE Output”" } ?: "On"

    @SuppressLint("MissingPermission") // checked by LinkService.run
    override suspend fun stream(api: OrbitApi, st: PhoneLinkStream, low: Boolean): ApiResult<Unit> {
        val f = MediaLinks.MIC_FORMAT
        val min = AudioRecord.getMinBufferSize(f.rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT)
        val rec = AudioRecord(MediaRecorder.AudioSource.VOICE_COMMUNICATION, f.rate, AudioFormat.CHANNEL_IN_MONO,
            AudioFormat.ENCODING_PCM_16BIT, maxOf(min, f.bytes(200)))
        if (rec.state != AudioRecord.STATE_INITIALIZED) { rec.release(); return ApiResult.Err(-1, "The microphone is busy") }
        return try {
            rec.startRecording()
            pumpPcm(api, st, f, rec)
        } finally {
            runCatching { rec.stop() }
            rec.release()
        }
    }
}

/**
 * "Listen to <PC>": what the PC plays (PCM16, 48 kHz stereo or "Low data" 24 kHz mono) through a low-latency
 * AudioTrack behind a [JitterBuffer] (29.5). Type mediaPlayback, media-style notification.
 */
@SuppressLint("InlinedApi") // the type is used only from fgsTypeSdk on
class ListenLinkService : LinkService() {
    override val kind = MediaLinks.LISTEN
    override val fgsType = ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK
    override val fgsTypeSdk = 29
    override val notificationId = Notifier.ID_LINK_LISTEN
    override val icon = R.drawable.ic_headphones
    override fun title(pc: String) = "Playing $pc's audio"
    override fun runningText(st: PhoneLinkStream) = if (low) "Low data" else "On"
    private fun liveText() = listOfNotNull(if (low) "Low data" else "On", "$pcName muted".takeIf { muteOn == true }).joinToString(" · ")

    /** Silence on the stream right after the PC muted (its capture follows the mute: driver dependent). */
    private val watch = SilenceWatch()

    override fun requestMute(s: SettingsData) = pcId !in s.listenNoMute

    /** The Bluetooth output media plays on now: if the PC has the same earbuds, it plays there directly (29.7). */
    override fun requestOut(): Pair<String?, String?> {
        val am = getSystemService(android.media.AudioManager::class.java) ?: return null to null
        val bt = setOf(android.media.AudioDeviceInfo.TYPE_BLUETOOTH_A2DP, 26 /* TYPE_BLE_HEADSET */, 27 /* TYPE_BLE_SPEAKER */)
        val d = am.getDevices(android.media.AudioManager.GET_DEVICES_OUTPUTS).firstOrNull { it.type in bt } ?: return null to null
        val addr = if (android.os.Build.VERSION.SDK_INT >= 28) runCatching { d.address }.getOrNull()?.takeIf { it.length == 17 && it != "00:00:00:00:00:00" } else null
        return addr to d.productName?.toString()?.takeIf { it.isNotBlank() }
    }
    override fun muteLabel(on: Boolean) = if (on) "Mute PC" else "Unmute PC"

    override fun setMute(on: Boolean, byUser: Boolean) {
        val a = api ?: return
        if (muteOn == null) return
        if (byUser) watch.disarm() // the user's own choice: never second-guessed
        PcMedia.scope.launch {
            when (val r = a.phoneListenMute(on)) {
                is ApiResult.Ok -> { muteOn = r.value.muted; setStatus(text = liveText()) }
                is ApiResult.Err -> if (byUser) PcMedia.notifyFailure(this@ListenLinkService, pcId, kind, "Couldn't ${if (on) "mute" else "unmute"} $pcName", r.message)
            }
        }
    }

    /** The PC muted its speakers and Orbit hears only silence while it plays something: give its sound back. */
    private fun keepPcSound() {
        watch.disarm()
        val a = api ?: return
        val pc = pcId
        val app = applicationContext
        PcMedia.scope.launch {
            if (a.phoneListenMute(false) is ApiResult.Ok) {
                muteOn = false
                runCatching { OrbitRepository.get(app).settings.setListenMute(pc, false) }
                setStatus(text = "$pcName silences Orbithread too when muted — PC sound kept on")
            }
        }
    }

    private fun pcPlaying() = OrbitRepository.get(this).state.value.device(pcId)?.media?.playing == true

    override fun notification(): Notification {
        val stop = servicePending(ACTION_STOP)
        return Notification.Builder(this, Notifier.CH_LINKS)
            .setSmallIcon(icon)
            .setColor(Palette.Light.ACCENT)
            .setContentTitle(title(pcName))
            .setContentText(statusText)
            .setOngoing(true)
            .setShowWhen(false)
            .setCategory(Notification.CATEGORY_TRANSPORT)
            .setContentIntent(dev.orbit.app.notify.Notifier.openApp(this, pcId.ifEmpty { null }))
            .addAction(Notification.Action.Builder(android.graphics.drawable.Icon.createWithResource(this, R.drawable.ic_close), "Stop", stop).build())
            .also { b ->
                muteAction()?.let { (label, pi) ->
                    b.addAction(Notification.Action.Builder(android.graphics.drawable.Icon.createWithResource(this, R.drawable.ic_mute), label, pi).build())
                }
            }
            .setStyle(Notification.MediaStyle().setShowActionsInCompactView(*if (muteOn != null) intArrayOf(0, 1) else intArrayOf(0)))
            .also { if (Build.VERSION.SDK_INT >= 31) it.setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE) }
            .build()
    }

    override suspend fun stream(api: OrbitApi, st: PhoneLinkStream, low: Boolean): ApiResult<Unit> {
        val named = MediaLinks.Format(st.rate, st.channels).takeIf { st.rate in 8000..96000 && st.channels in 1..2 }
            ?: MediaLinks.format(MediaLinks.LISTEN, low)!!
        val job = coroutineContext.job
        return api.phoneLinkListen(st.stream) { input, header, muted ->
            val f = header ?: named
            muteOn = muted
            if (muted) watch.arm()
            setStatus(text = liveText())
            val jb = JitterBuffer(f)
            val track = buildTrack(f) ?: throw IOException("Can't play audio here")
            val playing = AtomicBoolean(true)
            val player = thread(name = "orbit-listen") {
                Process.setThreadPriority(Process.THREAD_PRIORITY_URGENT_AUDIO)
                val chunk = ByteArray(f.bytes(10))
                runCatching { track.play() }
                while (playing.get()) {
                    jb.read(chunk)
                    var o = 0
                    while (o < chunk.size && playing.get()) {
                        val w = track.write(chunk, o, chunk.size - o)
                        if (w < 0) { playing.set(false); break }
                        o += w
                    }
                }
            }
            try {
                val buf = ByteArray(8192)
                while (job.isActive && !isStopped && playing.get()) {
                    val n = input.read(buf)
                    if (n < 0) break
                    if (n > 0) {
                        jb.write(buf, 0, n)
                        if (watch.feed(buf, n) && pcPlaying()) keepPcSound()
                    }
                }
            } finally {
                playing.set(false)
                runCatching { track.pause(); track.flush() }
                player.join(500)
                track.release()
            }
        }
    }

    private fun buildTrack(f: MediaLinks.Format): AudioTrack? = runCatching {
        val mask = if (f.channels == 2) AudioFormat.CHANNEL_OUT_STEREO else AudioFormat.CHANNEL_OUT_MONO
        val min = AudioTrack.getMinBufferSize(f.rate, mask, AudioFormat.ENCODING_PCM_16BIT)
        AudioTrack.Builder()
            .setAudioAttributes(AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA).setContentType(AudioAttributes.CONTENT_TYPE_MUSIC).build())
            .setAudioFormat(AudioFormat.Builder().setEncoding(AudioFormat.ENCODING_PCM_16BIT).setSampleRate(f.rate).setChannelMask(mask).build())
            .setTransferMode(AudioTrack.MODE_STREAM)
            .setBufferSizeInBytes(maxOf(min, f.bytes(40)))
            .setPerformanceMode(AudioTrack.PERFORMANCE_MODE_LOW_LATENCY)
            .build()
            .takeIf { it.state == AudioTrack.STATE_INITIALIZED }
    }.getOrNull()
}

/**
 * "Play on <PC> speakers": what this phone plays (AudioPlaybackCapture, Android 10+, MediaProjection consent once per
 * session) as 48 kHz stereo PCM16 to the PC's default output (29.2). Type mediaProjection.
 */
@SuppressLint("InlinedApi") // the type is used only from fgsTypeSdk on
class SpeakersLinkService : LinkService() {
    override val kind = MediaLinks.SPEAKERS
    override val fgsType = ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION
    override val fgsTypeSdk = 29
    override val notificationId = Notifier.ID_LINK_SPEAKERS
    override val icon = R.drawable.ic_speaker
    override fun title(pc: String) = "Sending this phone's audio to $pc"

    @Volatile private var projCode = 0
    @Volatile private var projData: Intent? = null
    @Volatile private var projection: MediaProjection? = null
    /** Orbit muted this phone for the link (it wasn't muted before): restored when the link ends. */
    @Volatile private var mutedByUs = false
    private val watch = SilenceWatch()

    override fun muteLabel(on: Boolean) = if (on) "Mute phone" else "Unmute phone"
    private fun liveText() = if (muteOn == true) "On · this phone muted" else "On"

    override fun setMute(on: Boolean, byUser: Boolean) {
        if (muteOn == null) return
        if (byUser) watch.disarm()
        if (on) { if (EchoGuard.mutePhone(this)) mutedByUs = true }
        else { EchoGuard.unmutePhone(this); mutedByUs = false }
        muteOn = on
        setStatus(text = liveText())
    }

    private fun restorePhone() { if (mutedByUs) { mutedByUs = false; EchoGuard.unmutePhone(this) } }

    /** Muting this phone silenced the capture too (OEM dependent) while music plays: keep the phone's sound. */
    private fun keepPhoneSound() {
        watch.disarm()
        restorePhone()
        muteOn = false
        val app = applicationContext
        PcMedia.scope.launch { runCatching { OrbitRepository.get(app).settings.setSpeakersMutePhone(false) } }
        setStatus(text = "Muting this phone silenced the capture — phone sound kept on")
    }

    override fun onIntent(i: Intent) {
        projCode = i.getIntExtra(EXTRA_PROJ_CODE, 0)
        projData = if (Build.VERSION.SDK_INT >= 33) i.getParcelableExtra(EXTRA_PROJ_DATA, Intent::class.java)
        else @Suppress("DEPRECATION") i.getParcelableExtra(EXTRA_PROJ_DATA)
    }

    @SuppressLint("MissingPermission") // RECORD_AUDIO checked by LinkService.run
    override suspend fun stream(api: OrbitApi, st: PhoneLinkStream, low: Boolean): ApiResult<Unit> {
        if (Build.VERSION.SDK_INT < 29) return ApiResult.Err(-1, "Needs Android 10 or newer")
        val data = projData ?: return ApiResult.Err(-1, "Audio capture wasn't allowed on the phone")
        projData = null // a consent is good for one projection
        val mpm = getSystemService(MediaProjectionManager::class.java) ?: return ApiResult.Err(-1, "Not supported here")
        val proj = runCatching { mpm.getMediaProjection(projCode, data) }.getOrNull() ?: return ApiResult.Err(-1, "Audio capture permission expired: start again")
        projection = proj
        // The user ended the capture from the system (status bar chip, lock screen): the link stops.
        val onEnd = object : MediaProjection.Callback() {
            override fun onStop() { if (!isStopped) stopLink(tellPc = true) }
        }
        proj.registerCallback(onEnd, Handler(Looper.getMainLooper()))
        val f = MediaLinks.SPEAKERS_FORMAT
        return try {
            val cfg = AudioPlaybackCaptureConfiguration.Builder(proj)
                .addMatchingUsage(AudioAttributes.USAGE_MEDIA)
                .addMatchingUsage(AudioAttributes.USAGE_GAME)
                .addMatchingUsage(AudioAttributes.USAGE_UNKNOWN)
                .build()
            val min = AudioRecord.getMinBufferSize(f.rate, AudioFormat.CHANNEL_IN_STEREO, AudioFormat.ENCODING_PCM_16BIT)
            val rec = AudioRecord.Builder()
                .setAudioFormat(AudioFormat.Builder().setEncoding(AudioFormat.ENCODING_PCM_16BIT).setSampleRate(f.rate).setChannelMask(AudioFormat.CHANNEL_IN_STEREO).build())
                .setBufferSizeInBytes(maxOf(min, f.bytes(200)))
                .setAudioPlaybackCaptureConfig(cfg)
                .build()
            if (rec.state != AudioRecord.STATE_INITIALIZED) { rec.release(); return ApiResult.Err(-1, "Audio capture isn't available") }
            try {
                rec.startRecording()
                if (!OrbitRepository.get(this).settings.snapshot().speakersKeepPhone) {
                    mutedByUs = EchoGuard.mutePhone(this)
                    if (mutedByUs) watch.arm()
                }
                muteOn = getSystemService(android.media.AudioManager::class.java)?.isStreamMute(android.media.AudioManager.STREAM_MUSIC) ?: false
                setStatus(text = liveText())
                val am = getSystemService(android.media.AudioManager::class.java)
                pumpPcm(api, st, f, rec) { buf, n -> if (watch.feed(buf, n) && am?.isMusicActive == true) keepPhoneSound() }
            } finally {
                restorePhone()
                runCatching { rec.stop() }
                rec.release()
            }
        } finally {
            projection = null
            runCatching { proj.unregisterCallback(onEnd) }
            runCatching { proj.stop() }
        }
    }

    override fun onStopLink() { runCatching { projection?.stop() } }

    override fun onDestroy() { restorePhone(); super.onDestroy() }
}
