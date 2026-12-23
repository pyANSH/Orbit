// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.meeting

import android.Manifest
import android.annotation.SuppressLint
import android.app.Notification
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Matrix
import android.media.AudioFormat
import android.media.AudioRecord
import android.media.MediaMetadataRetriever
import android.media.MediaRecorder
import android.os.Build
import android.os.IBinder
import android.os.PowerManager
import android.os.Process
import android.os.SystemClock
import android.util.Size
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageCapture
import androidx.camera.core.ImageCaptureException
import androidx.camera.core.ImageProxy
import androidx.camera.core.resolutionselector.ResolutionSelector
import androidx.camera.core.resolutionselector.ResolutionStrategy
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.video.FallbackStrategy
import androidx.camera.video.FileOutputOptions
import androidx.camera.video.Quality
import androidx.camera.video.QualitySelector
import androidx.camera.video.Recorder
import androidx.camera.video.Recording
import androidx.camera.video.VideoCapture
import androidx.camera.video.VideoRecordEvent
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.LifecycleRegistry
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.notify.Notifier
import dev.orbit.shared.PhoneMeetings
import dev.orbit.shared.PhotoDedup
import dev.orbit.shared.RecClock
import dev.orbit.shared.WavWriter
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import java.io.File
import java.util.UUID
import java.util.concurrent.Executors
import kotlin.concurrent.thread

/**
 * Records a meeting or a test session on the phone (PhoneMeetings) until Stop, also with the screen off or Orbit in
 * the background: a foreground service of type microphone (and camera when the camera is on), with a notification
 * that shows the time and has Pause / Resume, Stop and, for a test session, Issue (a mark).
 *
 * Sound: AudioRecord, 16 kHz mono 16-bit, into a WAV whose header is written again every few seconds, so a recording
 * cut off by a crash still plays ([MeetingQueue.load] finishes it). Paused time is left out of the sound and of the
 * recording's clock ([RecClock]), so photos and marks have offsets on the sound's time. Camera: a photo every N s
 * (CameraX ImageCapture, near-identical ones skipped, [PhotoDedup]), or a 720p video (CameraX VideoCapture, no sound)
 * from which the phone takes pictures after Stop: one every 10 s and 15 around each mark ([PhoneMeetings.frameTimes]).
 * After Stop the recording joins the send queue ([MeetingSendWorker]).
 *
 * Camera and microphone in the background (Android 11+): the service must become a foreground service of type
 * camera / microphone while Orbithread is in the foreground ("while in use"); Record on the Meetings screen does
 * that, and from then on the camera and microphone keep working with the screen off or another app open, until Stop.
 * The service is never started from the background (no boot or notification start), so it never runs without them.
 * Pause / Resume / Issue from the notification reach the running service only. If the app's process dies while
 * recording, the sound up to then is kept ([MeetingQueue.load] repairs the WAV's header and queues it, without the
 * video, which has no index); if only the service is ended, [onDestroy] does the same at once.
 */
class MeetingRecordService : Service(), LifecycleOwner {
    private val registry = LifecycleRegistry(this)
    override val lifecycle: Lifecycle get() = registry

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val io = Executors.newSingleThreadExecutor()
    private val clock = RecClock()
    private var rec: PhoneMeetings.Job? = null
    private var dir: File? = null
    @Volatile private var stopping = false
    private var audio: Thread? = null
    @Volatile private var wavBytes = 0L
    @Volatile private var audioError: String? = null
    private var provider: ProcessCameraProvider? = null
    private var capture: ImageCapture? = null
    private var video: Recording? = null
    private var videoFinal: CompletableDeferred<Unit>? = null
    /** The recording's time when the video started (the camera starts a little after the sound). */
    @Volatile private var videoOffset = 0L
    private var photoLoop: Job? = null
    private var lastSig: IntArray? = null
    private var wake: PowerManager.WakeLock? = null
    private var finishing = false

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        registry.currentState = Lifecycle.State.CREATED
        Notifier.createChannels(this)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_START -> begin(intent)
            ACTION_PAUSE -> setPaused(true)
            ACTION_RESUME -> setPaused(false)
            ACTION_MARK -> mark(intent.getStringExtra(EXTRA_NOTE).orEmpty())
            ACTION_NOTE -> note(intent.getLongExtra(EXTRA_AT, -1), intent.getStringExtra(EXTRA_NOTE).orEmpty())
            ACTION_STOP -> finish()
            else -> if (rec == null) stopSelf()
        }
        return START_NOT_STICKY
    }

    private fun now() = SystemClock.elapsedRealtime()
    private fun elapsed(): Long = synchronized(clock) { clock.elapsed(now()) }

    private fun granted(p: String) = ContextCompat.checkSelfPermission(this, p) == PackageManager.PERMISSION_GRANTED

    private fun begin(i: Intent) {
        if (rec != null) return
        val camera = i.getStringExtra(EXTRA_CAMERA) ?: PhoneMeetings.CAMERA_OFF
        val client = UUID.randomUUID().toString()
        val j = PhoneMeetings.Job(
            client = client,
            title = i.getStringExtra(EXTRA_TITLE).orEmpty().trim(),
            kind = i.getStringExtra(EXTRA_KIND) ?: PhoneMeetings.KIND_MEETING,
            routine = i.getStringExtra(EXTRA_ROUTINE).orEmpty(),
            routineName = i.getStringExtra(EXTRA_ROUTINE_NAME).orEmpty(),
            camera = camera,
            pc = i.getStringExtra(EXTRA_PC).orEmpty(),
            pcName = i.getStringExtra(EXTRA_PC_NAME).orEmpty(),
            started = System.currentTimeMillis(),
            video = if (camera == PhoneMeetings.CAMERA_VIDEO) VIDEO else null,
            recording = true,
        )
        rec = j
        val useCamera = camera != PhoneMeetings.CAMERA_OFF && granted(Manifest.permission.CAMERA)
        // Turn Orbit off: nothing records (the foreground start is still answered, then ended at once)
        val off = dev.orbit.shared.OrbitOff.off
        if (off || !granted(Manifest.permission.RECORD_AUDIO) || j.pc.isEmpty() || !goForeground(useCamera)) {
            rec = null
            _live.value = null
            _problem.value = when {
                off -> "Orbithread is off"
                j.pc.isEmpty() -> "Choose a PC to process the recording"
                else -> "Orbithread can't use the microphone now"
            }
            if (off) runCatching { goForeground(false) }
            ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
            stopSelf()
            return
        }
        val d = MeetingQueue.get(this).dir(client).apply { mkdirs() }
        dir = d
        wake = getSystemService(PowerManager::class.java)?.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "orbit:meeting")
            ?.apply { setReferenceCounted(false); acquire(12 * 3600_000L) }
        synchronized(clock) { clock.start(now()) }
        startAudio(File(d, j.audio))
        publish()
        val app = applicationContext
        scope.launch {
            val name = runCatching { OrbitRepository.get(app).settings.snapshot().phoneName }.getOrDefault("")
            synchronized(this@MeetingRecordService) { rec = rec?.copy(device = name) }
            save()
        }
        registry.currentState = Lifecycle.State.RESUMED
        if (useCamera) startCamera(camera, i.getIntExtra(EXTRA_EVERY, PhoneMeetings.DEFAULT_EVERY_S))
    }

    @SuppressLint("InlinedApi")
    private fun goForeground(camera: Boolean): Boolean {
        val type = if (Build.VERSION.SDK_INT >= 30) {
            ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE or (if (camera) ServiceInfo.FOREGROUND_SERVICE_TYPE_CAMERA else 0)
        } else 0
        return runCatching { ServiceCompat.startForeground(this, Notifier.ID_MEETING_REC, notification(), type) }.isSuccess
    }

    @SuppressLint("MissingPermission") // checked in begin
    private fun startAudio(file: File) {
        audio = thread(name = "orbit-meeting-audio") {
            Process.setThreadPriority(Process.THREAD_PRIORITY_URGENT_AUDIO)
            val rate = PhoneMeetings.RATE
            val min = AudioRecord.getMinBufferSize(rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT)
            fun open(source: Int): AudioRecord? = runCatching {
                AudioRecord(source, rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT, maxOf(min, rate * 2))
            }.getOrNull()?.takeIf { it.state == AudioRecord.STATE_INITIALIZED || run { it.release(); false } }
            // Voice recognition: the mic tuned for speech to text, without the call processing; else the plain mic.
            val r = open(MediaRecorder.AudioSource.VOICE_RECOGNITION) ?: open(MediaRecorder.AudioSource.MIC)
            if (r == null) { audioError = "The microphone is busy"; return@thread }
            val w = WavWriter(file)
            try {
                r.startRecording()
                val buf = ByteArray(rate * 2 / 10) // 100 ms
                while (!stopping) {
                    val n = r.read(buf, 0, buf.size)
                    if (n < 0) { audioError = "The microphone stopped ($n)"; break }
                    val paused = synchronized(clock) { clock.paused }
                    if (n > 0 && !paused) { w.write(buf, 0, n); wavBytes = w.dataBytes }
                }
            } finally {
                runCatching { r.stop() }
                r.release()
                runCatching { w.close() }
            }
        }
    }

    // --- camera ---

    private fun startCamera(camera: String, everyS: Int) {
        val future = ProcessCameraProvider.getInstance(this)
        future.addListener({
            if (finishing) return@addListener
            val p = runCatching { future.get() }.getOrNull() ?: return@addListener
            provider = p
            runCatching {
                p.unbindAll()
                if (camera == PhoneMeetings.CAMERA_VIDEO) startVideo(p) else startPhotos(p, everyS)
            }.onFailure { _problem.value = "The camera didn't start: ${it.message ?: "unknown error"}" }
        }, ContextCompat.getMainExecutor(this))
    }

    private fun startPhotos(p: ProcessCameraProvider, everyS: Int) {
        val side = PhoneMeetings.PHOTO_MAX_SIDE
        val ic = ImageCapture.Builder()
            .setCaptureMode(ImageCapture.CAPTURE_MODE_MINIMIZE_LATENCY)
            .setResolutionSelector(ResolutionSelector.Builder().setResolutionStrategy(
                ResolutionStrategy(Size(side, side * 3 / 4), ResolutionStrategy.FALLBACK_RULE_CLOSEST_LOWER_THEN_HIGHER)).build())
            .build()
        p.bindToLifecycle(this, CameraSelector.DEFAULT_BACK_CAMERA, ic)
        capture = ic
        val every = everyS.coerceIn(1, 3600) * 1000L
        photoLoop = scope.launch {
            delay(1500) // the camera settles (exposure, focus) before the first photo
            while (isActive && !stopping) {
                val paused = synchronized(clock) { clock.paused }
                if (!paused) takePhoto(ic)
                delay(every)
            }
        }
    }

    private fun takePhoto(ic: ImageCapture) {
        val at = elapsed()
        ic.takePicture(io, object : ImageCapture.OnImageCapturedCallback() {
            override fun onCaptureSuccess(image: ImageProxy) {
                val bytes = runCatching {
                    val b = image.planes[0].buffer
                    ByteArray(b.remaining()).also { b.get(it) }
                }.getOrNull()
                val rotation = image.imageInfo.rotationDegrees
                image.close()
                if (bytes != null) runCatching { keepPhoto(decode(bytes, rotation) ?: return, at, "photo") }
            }
            override fun onError(exception: ImageCaptureException) {}
        })
    }

    /** Keeps [bmp] as a photo at [at] unless it looks like the last one kept. Runs on [io]. */
    private fun keepPhoto(bmp: Bitmap, at: Long, prefix: String, dedup: Boolean = true) {
        val d = dir ?: return
        if (dedup) {
            val small = Bitmap.createScaledBitmap(bmp, PhotoDedup.SIDE, PhotoDedup.SIDE, true)
            val px = IntArray(PhotoDedup.SIDE * PhotoDedup.SIDE)
            small.getPixels(px, 0, PhotoDedup.SIDE, 0, 0, PhotoDedup.SIDE, PhotoDedup.SIDE)
            if (small !== bmp) small.recycle()
            val sig = PhotoDedup.signature(px)
            if (!PhotoDedup.keep(lastSig, sig)) { bmp.recycle(); return }
            lastSig = sig
        }
        val name = "%s-%08d.jpg".format(prefix, at)
        File(d, name).outputStream().use { bmp.compress(Bitmap.CompressFormat.JPEG, PhoneMeetings.PHOTO_QUALITY, it) }
        bmp.recycle()
        synchronized(this) {
            rec = rec?.let { r -> if (r.photos.any { it.name == name }) r else r.copy(photos = r.photos + PhoneMeetings.Photo(name, at)) }
        }
        publish()
        scope.launch { save() }
    }

    @SuppressLint("MissingPermission") // the video has no sound: only CAMERA, checked in begin
    private fun startVideo(p: ProcessCameraProvider) {
        val d = dir ?: return
        val recorder = Recorder.Builder()
            .setQualitySelector(QualitySelector.from(Quality.HD, FallbackStrategy.lowerQualityOrHigherThan(Quality.HD)))
            .build()
        val vc = VideoCapture.withOutput(recorder)
        p.bindToLifecycle(this, CameraSelector.DEFAULT_BACK_CAMERA, vc)
        val done = CompletableDeferred<Unit>()
        videoFinal = done
        video = vc.output.prepareRecording(this, FileOutputOptions.Builder(File(d, VIDEO)).build())
            .start(ContextCompat.getMainExecutor(this)) { e ->
                when (e) {
                    is VideoRecordEvent.Start -> videoOffset = elapsed()
                    is VideoRecordEvent.Finalize -> {
                        if (e.hasError() && e.error != VideoRecordEvent.Finalize.ERROR_NONE) _problem.value = "The video stopped: error ${e.error}"
                        done.complete(Unit)
                    }
                }
            }
        if (synchronized(clock) { clock.paused }) video?.pause()
    }

    /** After Stop: pictures from the video, one every 10 s and 15 around each mark, as photos (no dedup). */
    private fun videoFrames(duration: Long, marks: List<Long>) {
        val d = dir ?: return
        val f = File(d, VIDEO)
        if (!f.exists() || f.length() == 0L) return
        val mmr = MediaMetadataRetriever()
        try {
            mmr.setDataSource(f.path)
            val len = mmr.extractMetadata(MediaMetadataRetriever.METADATA_KEY_DURATION)?.toLongOrNull() ?: return
            val seen = HashSet<Long>()
            for (t in PhoneMeetings.frameTimes(duration, marks)) {
                val vt = (t - videoOffset).coerceIn(0, len)
                if (!seen.add(vt)) continue
                val bmp = runCatching { mmr.getFrameAtTime(vt * 1000, MediaMetadataRetriever.OPTION_CLOSEST) }.getOrNull() ?: continue
                keepPhoto(scaled(bmp), t, "frame", dedup = false)
            }
        } catch (_: Exception) {
        } finally {
            runCatching { mmr.release() }
        }
    }

    // --- controls ---

    private fun setPaused(on: Boolean) {
        if (rec == null || finishing) return
        synchronized(clock) { if (on) clock.pause(now()) else clock.resume(now()) }
        runCatching { if (on) video?.pause() else video?.resume() }
        publish()
    }

    private fun mark(note: String) {
        if (rec == null || finishing) return
        val at = elapsed()
        synchronized(this) { rec = rec?.let { it.copy(marks = it.marks + PhoneMeetings.Mark(at, note.trim())) } }
        publish()
        scope.launch { save() }
    }

    private fun note(at: Long, note: String) {
        synchronized(this) { rec = rec?.let { r -> r.copy(marks = r.marks.map { if (it.at == at) it.copy(note = note.trim()) else it }) } }
        publish()
        scope.launch { save() }
    }

    private suspend fun save() {
        val r = synchronized(this) { rec } ?: return
        val q = MeetingQueue.get(applicationContext)
        q.load()
        q.put(r)
    }

    /** Stop: the sound file is closed, the video's pictures taken, and the recording queued for its PC. */
    private fun finish() {
        if (rec == null) { stopSelf(); return }
        if (finishing) return
        finishing = true
        publish()
        Notifier.post(this, null, Notifier.ID_MEETING_REC, notification())
        scope.launch {
            stopping = true
            photoLoop?.cancel()
            val vf = videoFinal
            withContext(Dispatchers.Main) {
                runCatching { video?.stop() }
            }
            if (vf != null) withTimeoutOrNull(10_000) { vf.await() }
            withContext(Dispatchers.Main) { runCatching { provider?.unbindAll() }; registry.currentState = Lifecycle.State.CREATED }
            withContext(Dispatchers.IO) { audio?.join(5000) }
            val duration = WavWriter.durationMs(wavBytes)
            val marks = synchronized(this@MeetingRecordService) { rec?.marks.orEmpty().map { it.at } }
            if (rec?.camera == PhoneMeetings.CAMERA_VIDEO) withContext(Dispatchers.IO) { videoFrames(duration, marks) }
            // photos still being written land before the recording is queued
            withContext(Dispatchers.IO) { io.submit {}.get() }
            synchronized(this@MeetingRecordService) {
                rec = rec?.let { r ->
                    val noVideo = r.video != null && File(dir, r.video!!).let { !it.exists() || it.length() == 0L }
                    r.copy(recording = false, duration = duration, state = PhoneMeetings.State.QUEUED,
                        video = if (noVideo) null else r.video, photos = r.photos.sortedBy { it.at })
                }
            }
            if (duration > 0) {
                save()
                MeetingSendWorker.kick(applicationContext)
            } else {
                rec?.let { MeetingQueue.get(applicationContext).delete(it.client) }
                _problem.value = audioError ?: "Nothing was recorded"
            }
            withContext(Dispatchers.Main) { done() }
        }
    }

    private fun done() {
        rec = null
        _live.value = null
        runCatching { wake?.release() }
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onDestroy() {
        stopping = true
        registry.currentState = Lifecycle.State.DESTROYED
        runCatching { wake?.release() }
        scope.cancel()
        io.shutdown()
        if (!finishing) {
            _live.value = null
            // ended without Stop (Android stopped the service): what was recorded is kept and sent, as after a crash
            val r = synchronized(this) { rec }
            val d = dir
            if (r != null && d != null) {
                val app = applicationContext
                val sound = audio
                rec = null
                thread(name = "orbit-meeting-keep") {
                    sound?.join(3000) // the WAV is closed (its header written) when the thread ends
                    kotlinx.coroutines.runBlocking { MeetingQueue.get(app).recover(r) }
                }
            }
        }
        super.onDestroy()
    }

    // --- state and notification ---

    private fun publish() {
        val r = rec ?: return
        val (paused, el) = synchronized(clock) { clock.paused to clock.elapsed(now()) }
        _live.value = Live(
            client = r.client, label = r.label, kind = r.kind, camera = r.camera, pcName = r.pcName,
            base = now() - el, frozen = if (paused) el else null, marks = r.marks, photos = r.photos.size, finishing = finishing,
        )
        if (!finishing) Notifier.post(this, null, Notifier.ID_MEETING_REC, notification())
    }

    private fun pending(action: String): PendingIntent =
        PendingIntent.getService(this, action.hashCode(), Intent(this, javaClass).setAction(action),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)

    private fun notification(): Notification {
        val r = rec
        val (paused, el) = synchronized(clock) { clock.paused to clock.elapsed(now()) }
        val pc = r?.pcName?.ifBlank { null } ?: "your PC"
        val b = Notifier.builder(this, Notifier.CH_RECORDING)
            .setSmallIcon(R.drawable.ic_mic)
            .setContentTitle(if (r?.kind == PhoneMeetings.KIND_TEST) "Recording a test session" else "Recording a meeting")
            .setOngoing(true)
            .setSilent(true)
            .setOnlyAlertOnce(true)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .setContentIntent(Notifier.openMeetings(this))
        when {
            finishing -> b.setContentText("Saving the recording…").setShowWhen(false).setProgress(0, 0, true)
            paused -> b.setContentText("Paused · ${clockText(el)}").setShowWhen(false)
            else -> b.setContentText("Goes to $pc when you stop").setUsesChronometer(true).setShowWhen(true)
                .setWhen(System.currentTimeMillis() - el)
        }
        if (!finishing && r != null) {
            if (paused) b.addAction(R.drawable.ic_play, "Resume", pending(ACTION_RESUME))
            else b.addAction(R.drawable.ic_pause, "Pause", pending(ACTION_PAUSE))
            b.addAction(R.drawable.ic_close, "Stop", pending(ACTION_STOP))
            if (r.kind == PhoneMeetings.KIND_TEST) b.addAction(R.drawable.ic_alert, "Issue", pending(ACTION_MARK))
        }
        return b.build()
    }

    /** What the Meetings screen shows of the recording. Elapsed: [frozen] while paused, else now − [base]. */
    data class Live(
        val client: String, val label: String, val kind: String, val camera: String, val pcName: String,
        val base: Long, val frozen: Long?, val marks: List<PhoneMeetings.Mark>, val photos: Int, val finishing: Boolean,
    ) {
        val paused: Boolean get() = frozen != null
        fun elapsed(nowElapsedRealtime: Long): Long = frozen ?: (nowElapsedRealtime - base).coerceAtLeast(0)
    }

    /** What Record needs to start. */
    data class Options(
        val title: String, val kind: String, val camera: String, val everyS: Int,
        val pc: String, val pcName: String, val routine: String, val routineName: String,
    )

    companion object {
        private const val VIDEO = "video.mp4"
        const val ACTION_START = "dev.orbit.meeting.START"
        const val ACTION_PAUSE = "dev.orbit.meeting.PAUSE"
        const val ACTION_RESUME = "dev.orbit.meeting.RESUME"
        const val ACTION_STOP = "dev.orbit.meeting.STOP"
        const val ACTION_MARK = "dev.orbit.meeting.MARK"
        const val ACTION_NOTE = "dev.orbit.meeting.NOTE"
        private const val EXTRA_TITLE = "title"
        private const val EXTRA_KIND = "kind"
        private const val EXTRA_CAMERA = "camera"
        private const val EXTRA_EVERY = "every"
        private const val EXTRA_PC = "pc"
        private const val EXTRA_PC_NAME = "pcName"
        private const val EXTRA_ROUTINE = "routine"
        private const val EXTRA_ROUTINE_NAME = "routineName"
        private const val EXTRA_NOTE = "note"
        private const val EXTRA_AT = "at"

        private val _live = MutableStateFlow<Live?>(null)
        /** The recording running now, or null. */
        val live: StateFlow<Live?> = _live.asStateFlow()
        private val _problem = MutableStateFlow<String?>(null)
        /** Something the screen should say once (the mic was busy, nothing was recorded); [clearProblem] after. */
        val problem: StateFlow<String?> = _problem.asStateFlow()
        fun clearProblem() { _problem.value = null }

        fun recordingClient(): String? = _live.value?.client

        fun start(context: Context, o: Options) {
            // checked before the start too: a foreground start that can't reach startForeground would crash the app
            when {
                dev.orbit.shared.OrbitOff.off -> { _problem.value = "Orbithread is off"; return }
                o.pc.isEmpty() -> { _problem.value = "Choose a PC to process the recording"; return }
                ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED -> {
                    _problem.value = "Orbithread needs the microphone to record"; return
                }
            }
            val i = Intent(context, MeetingRecordService::class.java).setAction(ACTION_START)
                .putExtra(EXTRA_TITLE, o.title).putExtra(EXTRA_KIND, o.kind).putExtra(EXTRA_CAMERA, o.camera)
                .putExtra(EXTRA_EVERY, o.everyS).putExtra(EXTRA_PC, o.pc).putExtra(EXTRA_PC_NAME, o.pcName)
                .putExtra(EXTRA_ROUTINE, o.routine).putExtra(EXTRA_ROUTINE_NAME, o.routineName)
            runCatching { ContextCompat.startForegroundService(context, i) }
                .onFailure { _problem.value = "Android didn't let the recording start: ${it.message ?: "unknown error"}" }
        }

        fun command(context: Context, action: String, note: String? = null, at: Long? = null) {
            val i = Intent(context, MeetingRecordService::class.java).setAction(action)
            note?.let { i.putExtra(EXTRA_NOTE, it) }
            at?.let { i.putExtra(EXTRA_AT, it) }
            runCatching { context.startService(i) }
        }

        /** 12:04, or 1:02:09. */
        fun clockText(ms: Long): String {
            val s = ms / 1000
            return if (s >= 3600) "%d:%02d:%02d".format(s / 3600, s / 60 % 60, s % 60) else "%d:%02d".format(s / 60, s % 60)
        }

        /** A JPEG decoded at most [PhoneMeetings.PHOTO_MAX_SIDE] on its long side and turned upright. */
        internal fun decode(bytes: ByteArray, rotation: Int): Bitmap? {
            val o = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            BitmapFactory.decodeByteArray(bytes, 0, bytes.size, o)
            var sample = 1
            while (maxOf(o.outWidth, o.outHeight) / (sample * 2) >= PhoneMeetings.PHOTO_MAX_SIDE) sample *= 2
            val bmp = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, BitmapFactory.Options().apply { inSampleSize = sample }) ?: return null
            val s = scaled(bmp)
            if (rotation == 0) return s
            val m = Matrix().apply { postRotate(rotation.toFloat()) }
            return Bitmap.createBitmap(s, 0, 0, s.width, s.height, m, true).also { if (it !== s) s.recycle() }
        }

        /** [bmp] with its long side at most [PhoneMeetings.PHOTO_MAX_SIDE]. */
        internal fun scaled(bmp: Bitmap): Bitmap {
            val long = maxOf(bmp.width, bmp.height)
            if (long <= PhoneMeetings.PHOTO_MAX_SIDE) return bmp
            val k = PhoneMeetings.PHOTO_MAX_SIDE.toFloat() / long
            return Bitmap.createScaledBitmap(bmp, (bmp.width * k).toInt().coerceAtLeast(1), (bmp.height * k).toInt().coerceAtLeast(1), true)
                .also { if (it !== bmp) bmp.recycle() }
        }
    }
}
