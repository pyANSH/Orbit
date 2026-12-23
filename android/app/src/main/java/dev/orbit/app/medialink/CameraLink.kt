// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.medialink

import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.hardware.camera2.CameraCaptureSession
import android.hardware.camera2.CameraCharacteristics
import android.hardware.camera2.CameraDevice
import android.hardware.camera2.CameraManager
import android.hardware.camera2.CaptureRequest
import android.media.MediaCodec
import android.media.MediaCodecInfo
import android.media.MediaFormat
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.HandlerThread
import android.os.PowerManager
import android.os.SystemClock
import android.util.Range
import android.view.OrientationEventListener
import android.view.Surface
import androidx.core.app.NotificationCompat
import dev.orbit.app.R
import dev.orbit.app.notify.Notifier
import dev.orbit.shared.AnnexB
import dev.orbit.shared.ApiResult
import dev.orbit.shared.CameraConfig
import dev.orbit.shared.CameraStream
import dev.orbit.shared.H264
import dev.orbit.shared.MediaLinks
import dev.orbit.shared.OrbitApi
import dev.orbit.shared.PhoneLinkStream
import dev.orbit.shared.Video
import dev.orbit.shared.VideoOutQueue
import kotlinx.coroutines.job
import java.io.IOException
import kotlin.coroutines.coroutineContext

/**
 * The phone camera → H.264 (PROTOCOL 29.2): Camera2 renders into a MediaCodec encoder's input surface; every
 * encoded access unit becomes a 20.6 record in [queue] — the config first and on every change (size, facing, torch,
 * rotation), each followed by a key frame; SPS + PPS in front of every key frame; a key frame at least every 2 s.
 * Everything camera / codec runs on one handler thread; callbacks of a replaced pipeline (switch) are ignored.
 * [onChange] gets each config sent. A failure sets [error] and closes [queue].
 */
@SuppressLint("MissingPermission") // CAMERA is checked by LinkService.run
class CameraLink(
    private val ctx: Context, private val queue: VideoOutQueue, facing: String?, torch: Boolean,
    private val onChange: (CameraConfig) -> Unit,
) {
    private val thread = HandlerThread("orbit-camera").also { it.start() }
    private val handler = Handler(thread.looper)
    private val cm = ctx.getSystemService(CameraManager::class.java)

    @Volatile var facing: String = facing ?: MediaLinks.BACK
        private set
    @Volatile var torch: Boolean = torch
        private set
    @Volatile var error: String? = null
        private set

    private var gen = 0
    private var device: CameraDevice? = null
    private var session: CameraCaptureSession? = null
    private var encoder: MediaCodec? = null
    private var surface: Surface? = null
    private var sps: ByteArray? = null
    private var pps: ByteArray? = null
    private var base: CameraConfig? = null
    private var sent: CameraConfig? = null
    private var sensor = 90
    private var front = false
    private var deviceRotation = 0
    private var torchAvailable = false
    private var fpsRange: Range<Int>? = null
    private var lastKeyAt = 0L
    private var closed = false

    private val orientation = object : OrientationEventListener(ctx) {
        override fun onOrientationChanged(degrees: Int) {
            handler.post {
                val d = CameraStream.snap(degrees, deviceRotation)
                if (d != deviceRotation) { deviceRotation = d; if (sent != null) sendConfig() }
            }
        }
    }

    fun start() {
        runCatching { if (orientation.canDetectOrientation()) orientation.enable() }
        handler.post { open() }
    }

    /** [to] null = the other camera. */
    fun switch(to: String?) = handler.post {
        if (closed) return@post
        facing = to ?: if (facing == MediaLinks.BACK) MediaLinks.FRONT else MediaLinks.BACK
        teardown()
        open()
    }

    fun setTorch(on: Boolean) = handler.post {
        if (closed) return@post
        torch = on && torchAvailable
        repeat()
        sendConfig()
    }

    fun close() {
        runCatching { orientation.disable() }
        handler.post {
            closed = true
            teardown()
            thread.quitSafely()
        }
    }

    private fun fail(why: String) {
        if (closed) return
        error = why
        queue.close()
    }

    private fun pick(want: String): String? {
        val ids = runCatching { cm?.cameraIdList?.toList() }.getOrNull().orEmpty()
        val lens = if (want == MediaLinks.FRONT) CameraCharacteristics.LENS_FACING_FRONT else CameraCharacteristics.LENS_FACING_BACK
        return ids.firstOrNull { runCatching { cm!!.getCameraCharacteristics(it).get(CameraCharacteristics.LENS_FACING) }.getOrNull() == lens }
            ?: ids.firstOrNull()
    }

    private fun open() {
        val myGen = ++gen
        val cm = cm ?: return fail("No camera")
        val id = pick(facing) ?: return fail("No camera")
        try {
            val ch = cm.getCameraCharacteristics(id)
            front = ch.get(CameraCharacteristics.LENS_FACING) == CameraCharacteristics.LENS_FACING_FRONT
            facing = if (front) MediaLinks.FRONT else MediaLinks.BACK
            sensor = ch.get(CameraCharacteristics.SENSOR_ORIENTATION) ?: 90
            torchAvailable = ch.get(CameraCharacteristics.FLASH_INFO_AVAILABLE) == true
            if (!torchAvailable) torch = false
            fpsRange = ch.get(CameraCharacteristics.CONTROL_AE_AVAILABLE_TARGET_FPS_RANGES)?.filter { it.upper == CameraStream.FPS }
                ?.let { r -> r.filter { it.lower >= 15 }.minByOrNull { it.lower } ?: r.maxByOrNull { it.lower } }
            val codec = MediaCodec.createEncoderByType(MIME)
            val caps = codec.codecInfo.getCapabilitiesForType(MIME).videoCapabilities
            val sizes = ch.get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP)?.getOutputSizes(MediaCodec::class.java)
                .orEmpty().map { it.width to it.height }.filter { (w, h) -> caps?.isSizeSupported(w, h) != false }
            val (w, h) = CameraStream.pickSize(sizes) ?: run { codec.release(); return fail("The camera has no usable size") }
            codec.setCallback(codecCallback(myGen), handler)
            if (!configure(codec, w, h)) { codec.release(); return fail("The video couldn't start") }
            surface = codec.createInputSurface()
            codec.start()
            encoder = codec
            base = CameraConfig(w = w, h = h, fps = CameraStream.FPS, kbps = CameraStream.KBPS, encoder = codec.name, hw = isHardware(codec.codecInfo))
            cm.openCamera(id, cameraCallback(myGen), handler)
        } catch (e: SecurityException) {
            fail("Camera permission not allowed")
        } catch (e: Exception) {
            fail(e.message ?: "Camera error")
        }
    }

    /** Baseline profile first (avc1.42…), then whatever the encoder takes. */
    private fun configure(codec: MediaCodec, w: Int, h: Int): Boolean {
        fun format(profile: Boolean) = MediaFormat.createVideoFormat(MIME, w, h).apply {
            setInteger(MediaFormat.KEY_COLOR_FORMAT, MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface)
            setInteger(MediaFormat.KEY_BIT_RATE, CameraStream.KBPS * 1000)
            setInteger(MediaFormat.KEY_FRAME_RATE, CameraStream.FPS)
            setInteger(MediaFormat.KEY_I_FRAME_INTERVAL, 1)
            if (profile) setInteger(MediaFormat.KEY_PROFILE, MediaCodecInfo.CodecProfileLevel.AVCProfileBaseline)
            if (Build.VERSION.SDK_INT >= 29) setInteger(MediaFormat.KEY_PREPEND_HEADER_TO_SYNC_FRAMES, 1)
        }
        for (profile in listOf(true, false)) {
            if (runCatching { codec.configure(format(profile), null, null, MediaCodec.CONFIGURE_FLAG_ENCODE) }.isSuccess) return true
            runCatching { codec.reset() }
            codec.setCallback(codecCallback(gen), handler)
        }
        return false
    }

    private fun cameraCallback(myGen: Int) = object : CameraDevice.StateCallback() {
        override fun onOpened(d: CameraDevice) {
            if (myGen != gen || closed) { d.close(); return }
            device = d
            val sf = surface ?: return fail("Camera error")
            try {
                @Suppress("DEPRECATION")
                d.createCaptureSession(listOf(sf), object : CameraCaptureSession.StateCallback() {
                    override fun onConfigured(s: CameraCaptureSession) {
                        if (myGen != gen || closed) { s.close(); return }
                        session = s
                        repeat()
                    }
                    override fun onConfigureFailed(s: CameraCaptureSession) { if (myGen == gen) fail("The camera couldn't start") }
                }, handler)
            } catch (e: Exception) {
                fail(e.message ?: "Camera error")
            }
        }
        override fun onDisconnected(d: CameraDevice) { d.close(); if (myGen == gen) fail("Another app took the camera") }
        override fun onError(d: CameraDevice, code: Int) { d.close(); if (myGen == gen) fail("Camera error $code") }
    }

    private fun repeat() {
        val d = device ?: return
        val s = session ?: return
        val sf = surface ?: return
        runCatching {
            val req = d.createCaptureRequest(CameraDevice.TEMPLATE_RECORD).apply {
                addTarget(sf)
                set(CaptureRequest.CONTROL_MODE, CaptureRequest.CONTROL_MODE_AUTO)
                fpsRange?.let { set(CaptureRequest.CONTROL_AE_TARGET_FPS_RANGE, it) }
                set(CaptureRequest.FLASH_MODE, if (torch) CaptureRequest.FLASH_MODE_TORCH else CaptureRequest.FLASH_MODE_OFF)
            }
            s.setRepeatingRequest(req.build(), null, handler)
        }.onFailure { fail(it.message ?: "Camera error") }
    }

    private fun codecCallback(myGen: Int) = object : MediaCodec.Callback() {
        override fun onInputBufferAvailable(c: MediaCodec, index: Int) = Unit

        override fun onOutputBufferAvailable(c: MediaCodec, index: Int, info: MediaCodec.BufferInfo) {
            if (myGen != gen || closed) { runCatching { c.releaseOutputBuffer(index, false) }; return }
            val bytes = try {
                val buf = c.getOutputBuffer(index) ?: return
                buf.position(info.offset)
                buf.limit(info.offset + info.size)
                ByteArray(info.size).also { buf.get(it) }
            } catch (_: Exception) {
                null
            } finally {
                runCatching { c.releaseOutputBuffer(index, false) }
            } ?: return
            if (info.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG != 0) {
                learnParameterSets(bytes)
                sendConfig()
                return
            }
            if (bytes.isEmpty()) return
            val key = info.flags and MediaCodec.BUFFER_FLAG_KEY_FRAME != 0
            if (key && (sps == null || pps == null)) learnParameterSets(bytes)
            if (sent == null) sendConfig()
            val au = if (key) AnnexB.withParameterSets(bytes, sps, pps) else bytes
            val rec = CameraStream.frame(key, info.presentationTimeUs / 1000, au)
            if (rec == null) requestKey()
            else queue.offerFrame(rec, key)
            val now = SystemClock.elapsedRealtime()
            if (key) lastKeyAt = now
            if (queue.takeNeedKey() || now - lastKeyAt > CameraStream.KEY_EVERY_MS - 200) requestKey()
        }

        override fun onOutputFormatChanged(c: MediaCodec, format: MediaFormat) {
            if (myGen != gen) return
            runCatching {
                format.getByteBuffer("csd-0")?.let { b -> sps = ByteArray(b.remaining()).also { b.get(it) } }
                format.getByteBuffer("csd-1")?.let { b -> pps = ByteArray(b.remaining()).also { b.get(it) } }
            }
        }

        override fun onError(c: MediaCodec, e: MediaCodec.CodecException) { if (myGen == gen) fail("Video error") }
    }

    private fun learnParameterSets(b: ByteArray) {
        val (s, p) = H264.parameterSets(b)
        if (s != null) sps = s
        if (p != null) pps = p
    }

    /** Type 1 config (as now) → the queue; the next frame is made a key frame. */
    private fun sendConfig() {
        val b = base ?: return
        val c = b.copy(
            codec = sps?.let { AnnexB.codecString(it) } ?: b.codec,
            facing = facing, torch = torch, torchAvailable = torchAvailable,
            rotation = CameraStream.rotation(sensor, deviceRotation, front),
        )
        sent = c
        queue.offerConfig(CameraStream.config(c))
        requestKey()
        onChange(c)
    }

    private fun requestKey() {
        runCatching { encoder?.setParameters(Bundle().apply { putInt(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME, 0) }) }
    }

    private fun teardown() {
        gen++
        runCatching { session?.close() }
        runCatching { device?.close() }
        runCatching { encoder?.stop() }
        runCatching { encoder?.release() }
        runCatching { surface?.release() }
        session = null; device = null; encoder = null; surface = null
        sps = null; pps = null; sent = null; base = null
    }

    companion object {
        private const val MIME = "video/avc"

        private fun isHardware(info: MediaCodecInfo): Boolean =
            if (Build.VERSION.SDK_INT >= 29) info.isHardwareAccelerated
            else !info.name.lowercase().let { it.startsWith("omx.google.") || it.startsWith("c2.android.") }
    }
}

/**
 * The phone camera in a PC's dashboard (29.2) or as its webcam (29.8): "Camera in use by <PC>" / "Camera in use as
 * <PC>'s webcam" with Switch, Torch and Stop. Type camera: started with Orbit in front, it goes on behind other apps
 * and with the screen off (the wake lock in [stream]).
 */
@SuppressLint("InlinedApi") // the type is used only from fgsTypeSdk on
class CameraLinkService : LinkService() {
    override val kind = MediaLinks.CAMERA
    override val fgsType = ServiceInfo.FOREGROUND_SERVICE_TYPE_CAMERA
    override val fgsTypeSdk = 30
    override val notificationId = Notifier.ID_LINK_CAMERA
    override val icon = R.drawable.ic_camera
    override fun title(pc: String) = if (webcam) "Camera in use as $pc's webcam" else "Camera in use by $pc"

    @Volatile private var cam: CameraLink? = null
    @Volatile private var torchWanted = false
    /** What call apps on the PC list the webcam as. */
    @Volatile private var webcamName = MediaLinks.WEBCAM_NAME
    override val torchOn: Boolean get() = cam?.torch ?: torchWanted

    override fun onIntent(i: Intent) { torchWanted = false }

    override fun onCommand(intent: Intent?) {
        when (intent?.action) {
            ACTION_SWITCH -> switchCamera(null)
            ACTION_TORCH -> setTorch(!torchOn)
        }
    }

    fun switchCamera(to: String?) { cam?.switch(to) }
    fun setTorch(on: Boolean) { torchWanted = on; cam?.setTorch(on) }

    override fun runningText(st: PhoneLinkStream): String {
        webcamName = st.webcam?.takeIf { it.isNotBlank() } ?: MediaLinks.WEBCAM_NAME
        return if (webcam) MediaLinks.webcamPick(webcamName) else "Showing in Orbithread on the PC"
    }

    private fun liveText(cfg: CameraConfig): String {
        val front = cfg.facing == MediaLinks.FRONT
        val torch = if (cfg.torch) " · flashlight on" else ""
        return if (webcam) MediaLinks.webcamPick(webcamName) + (if (front) " · front camera" else " · back camera") + torch
        else (if (front) "Front camera" else "Back camera") + torch
    }

    override fun extraActions(b: NotificationCompat.Builder) {
        if (webcam) b.setStyle(NotificationCompat.BigTextStyle().bigText(statusText)) // longer than one line
        b.addAction(R.drawable.ic_refresh, "Switch camera", servicePending(ACTION_SWITCH))
        b.addAction(R.drawable.ic_flashlight, if (torchOn) "Flashlight off" else "Flashlight", servicePending(ACTION_TORCH))
    }

    @SuppressLint("WakelockTimeout") // as long as the link runs, released below
    override suspend fun stream(api: OrbitApi, st: PhoneLinkStream, low: Boolean): ApiResult<Unit> {
        // The camera doesn't keep the CPU awake by itself: with the screen off the picture would freeze.
        val wake = getSystemService(PowerManager::class.java)?.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "orbit:camera-link")
        val q = VideoOutQueue()
        val c = CameraLink(this, q, facing, torchWanted) { cfg ->
            facing = cfg.facing
            setStatus(text = liveText(cfg))
        }
        cam = c
        val job = coroutineContext.job
        return try {
            wake?.acquire()
            c.start()
            val r = api.phoneLinkSend(MediaLinks.CAMERA, st.stream, Video.MIME) { out ->
                while (job.isActive && !isStopped) {
                    val rec = q.poll(CameraStream.KEEPALIVE_MS) ?: if (q.isClosed) break else CameraStream.KEEP_ALIVE
                    out.write(rec)
                    out.flush()
                }
                c.error?.let { throw IOException(it) }
            }
            c.error?.let { ApiResult.Err(-1, it) } ?: r
        } finally {
            cam = null
            q.close()
            c.close()
            if (wake?.isHeld == true) wake.release()
        }
    }

    override fun onStopLink() { cam?.close() }
}
