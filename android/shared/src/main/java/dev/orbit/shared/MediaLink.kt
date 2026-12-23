// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable

// Phone ↔ PC media (PROTOCOL 29): the phone mic on a PC, a PC's audio on the phone, the phone's audio on a PC's
// speakers, the phone camera in a PC's dashboard or as its webcam, new screenshots to a PC. The phone is always the HTTP client. This
// file is the pure part — bodies, formats, transport gating, the listening jitter buffer, camera records and their
// send queue, the screenshot dedupe — covered by MediaLinkTest; the app side lives in dev.orbit.app.medialink.

/** Msg `media_link` body (29.4), PC → phone. Unknown or missing fields stay null. */
@Serializable
data class MediaLinkBody(
    val kind: String = "",
    val op: String = "",
    val ticket: String? = null,
    val low: Boolean? = null,
    val facing: String? = null,
    val on: Boolean? = null,
    /** Camera start: the PC uses it as its webcam (29.8). Only wording here: the PC may also decide so later, unsaid. */
    val webcam: Boolean? = null,
)

/** `GET /api/phone/link` (29.2): what this PC can do and this phone's permissions there. */
@Serializable
data class PhoneLinkCaps(
    val cable: String = "",
    val loopback: Boolean = false,
    val speakers: Boolean = false,
    val perms: Map<String, String> = emptyMap(),
    val active: List<String> = emptyList(),
    val webcam: WebcamCaps = WebcamCaps(),
)

/**
 * [PhoneLinkCaps.webcam] (29.8): whether apps on this PC can use the phone's camera as their webcam. [supported] false
 * (Windows only, or an older agent that doesn't say) = nothing to offer; not [ready] = [hint] says what to install.
 */
@Serializable
data class WebcamCaps(
    val supported: Boolean = false,
    val ready: Boolean = false,
    val name: String = MediaLinks.WEBCAM_NAME,
    val hint: String? = null,
)

/** `POST /api/phone/link` body. [low]: "Low data" listening (24 kHz mono). */
@Serializable
data class PhoneLinkRequest(
    val kind: String,
    val ticket: String? = null,
    val low: Boolean? = null,
    /** `listen`: mute the PC's speakers while this phone listens (no echo; restored when the link ends). */
    val mute: Boolean? = null,
    /** `listen`: the phone's current Bluetooth media output (address, name) — earbuds the PC has too play there directly (PROTOCOL 29.7). */
    val out: String? = null,
    val outName: String? = null,
    /** `camera` without a ticket: be the PC's webcam (29.8), the only camera a phone starts itself. */
    val webcam: Boolean? = null,
)

/** `POST /api/phone/link/listen/mute` reply: whether the listening phone now holds the PC's speakers muted. */
@Serializable
data class ListenMuteResult(val ok: Boolean = false, val muted: Boolean = false)

/** `POST /api/phone/link` reply: a single-use [stream] id (30 s) and the PCM format (0/0 for the camera). */
@Serializable
data class PhoneLinkStream(
    val stream: String = "", val kind: String = "", val rate: Int = 0, val channels: Int = 0, val mic: String? = null,
    /** `listen`: the PC plays on the phone's earbuds itself ([output]); no stream (PROTOCOL 29.7). */
    val direct: Boolean = false, val output: String? = null,
    /** `camera`: it is the PC's webcam, under this name in call apps there (29.8). */
    val webcam: String? = null,
)

/** `POST /api/phone/screenshot` reply. */
@Serializable
data class ScreenshotResult(val ok: Boolean = false, val saved: String = "", val clipboard: Boolean = false)

object MediaLinks {
    const val MIC = "mic"
    const val LISTEN = "listen"
    const val SPEAKERS = "speakers"
    const val CAMERA = "camera"
    val KINDS = listOf(MIC, LISTEN, SPEAKERS, CAMERA)

    const val START = "start"
    const val STOP = "stop"
    const val SWITCH = "switch"
    const val TORCH = "torch"
    private val OPS = setOf(START, STOP, SWITCH, TORCH)

    const val FRONT = "front"
    const val BACK = "back"

    /** The PC's virtual camera when it doesn't name it (29.8). */
    const val WEBCAM_NAME = "OBS Virtual Camera"

    /** The phone's refusal over Bluetooth (29, 20.2: ≈ 1–2 Mbit/s). */
    const val NEEDS_DIRECT = "Needs Tailscale or the home network"

    /** PC permission (19.5) a kind is checked against: [SPEAKERS] uses `media`, a [CAMERA] this phone starts (the webcam) `mic`. */
    fun permOf(kind: String): String? = when (kind) {
        MIC -> "mic"
        LISTEN -> "listen"
        SPEAKERS -> "media"
        CAMERA -> "mic"
        else -> null
    }

    /** PCM16LE interleaved at [rate] Hz × [channels]. */
    data class Format(val rate: Int, val channels: Int) {
        val frameBytes: Int get() = channels * 2
        /** Bytes of [ms] milliseconds, whole frames. */
        fun bytes(ms: Int): Int = (rate.toLong() * ms / 1000).toInt() * frameBytes
        fun ms(bytes: Int): Int = if (rate <= 0) 0 else (bytes.toLong() / frameBytes * 1000 / rate).toInt()
        val contentType: String get() = "audio/L16; rate=$rate; channels=$channels"
    }

    val MIC_FORMAT = Format(16000, 1)
    val SPEAKERS_FORMAT = Format(48000, 2)
    val LISTEN_FORMAT = Format(48000, 2)
    val LISTEN_LOW_FORMAT = Format(24000, 1)

    /** 29.2 formats; null for the camera (video). */
    fun format(kind: String, low: Boolean = false): Format? = when (kind) {
        MIC -> MIC_FORMAT
        SPEAKERS -> SPEAKERS_FORMAT
        LISTEN -> if (low) LISTEN_LOW_FORMAT else LISTEN_FORMAT
        else -> null
    }

    /** `audio/L16; rate=48000; channels=2` → its format; null when it isn't 16-bit PCM with a sane rate / channels. */
    fun parseContentType(s: String?): Format? {
        if (s == null) return null
        val parts = s.split(';').map { it.trim() }
        if (!parts.first().equals("audio/L16", ignoreCase = true)) return null
        fun param(name: String) = parts.drop(1).firstOrNull { it.startsWith("$name=", true) }?.substringAfter('=')?.trim()?.toIntOrNull()
        val rate = param("rate") ?: return null
        val channels = param("channels") ?: 1
        if (rate !in 8000..96000 || channels !in 1..2) return null
        return Format(rate, channels)
    }

    /**
     * The phone's own transport gate (29, 20.2): over Bluetooth only the mic and "Low data" listening run; the camera,
     * the speakers handoff and full-quality listening are refused with [NEEDS_DIRECT]. Null = allowed.
     */
    fun refusal(kind: String, low: Boolean, transport: Transport?): String? {
        if (transport != Transport.BLUETOOTH) return null
        return when (kind) {
            MIC -> null
            LISTEN -> if (low) null else NEEDS_DIRECT
            else -> NEEDS_DIRECT
        }
    }

    /** A `media_link` body the phone acts on: known kind and op; `switch` / `torch` only for the camera. */
    fun valid(b: MediaLinkBody): Boolean {
        if (b.kind !in KINDS || b.op !in OPS) return false
        if ((b.op == SWITCH || b.op == TORCH) && b.kind != CAMERA) return false
        if (b.facing != null && b.facing != FRONT && b.facing != BACK) return false
        if (b.ticket != null && (b.ticket.length > 200 || b.ticket.any { it.isWhitespace() || it.isISOControl() })) return false
        return true
    }

    /** What a PC-started link does on the phone (29.5). */
    enum class Start {
        /** Starts at once (listen: it only plays sound; mic / camera when "Always allow" and Orbit is in front). */
        NOW,
        /** Full-screen confirm "<PC> wants to use your microphone / camera" with Allow / Deny / Always allow. */
        CONFIRM,
        /** The system's screen-capture consent (MediaProjection) via a confirm screen. */
        PROJECTION,
    }

    /**
     * [alwaysAllowed]: the user chose "Always allow <PC>" for this kind. Android starts the mic / camera only from the
     * foreground, so the confirm still shows whenever Orbit isn't in front ([appInFront]).
     */
    fun startPolicy(kind: String, alwaysAllowed: Boolean, appInFront: Boolean): Start = when (kind) {
        LISTEN -> Start.NOW
        SPEAKERS -> Start.PROJECTION
        else -> if (alwaysAllowed && appInFront) Start.NOW else Start.CONFIRM
    }

    /**
     * Allow on a PC's confirm while the phone is [locked]: unlock first (like sending an SMS, 19.6), so nobody at a
     * locked phone hands its mic, camera or audio — or an "Always allow" — to a PC.
     */
    fun unlockFirst(kind: String, locked: Boolean): Boolean = locked && (kind == MIC || kind == CAMERA || kind == SPEAKERS)

    /** Key of an "Always allow <PC>" choice (per PC and kind). */
    fun allowKey(pcId: String, kind: String): String = "$pcId|$kind"

    fun allowKeyParts(key: String): Pair<String, String>? {
        val i = key.lastIndexOf('|')
        if (i <= 0 || i == key.lastIndex) return null
        return key.substring(0, i) to key.substring(i + 1)
    }

    /** The 409 hint for a PC without the virtual cable (29.2). */
    fun noCableHint(pc: String): String =
        "Install VB-CABLE on $pc (free, vb-audio.com/Cable), then pick “CABLE Output” as the microphone in your call app"

    /** The hint for a PC without a virtual camera (29.8) when it gives none itself. */
    fun noWebcamHint(pc: String): String =
        "Install OBS Studio on $pc (free, obsproject.com), then pick “$WEBCAM_NAME” as the camera in your call app"

    /** What to do on the PC while the phone is its webcam [name]. */
    fun webcamPick(name: String): String = "Pick “${name.ifBlank { WEBCAM_NAME }}” as the camera in your call app"

    /** `POST|GET /api/phone/link/{kind}?stream=…`. */
    fun streamPath(kind: String, stream: String): String = "/api/phone/link/$kind?stream=" + OrbitApi.queryEscape(stream)

    fun label(kind: String): String = when (kind) {
        MIC -> "microphone"
        LISTEN -> "listening"
        SPEAKERS -> "speakers"
        CAMERA -> "camera"
        else -> kind
    }
}

/**
 * Listening jitter buffer (29.5): PCM bytes from the network in, fixed-size reads for the AudioTrack out. Playback
 * starts once [targetMs] (100 ms) is buffered; an underrun plays silence and primes again. Whatever is more than
 * [dropMs] (250 ms) behind is dropped at once (back to the target); a buffer that stays above [maxMs] (120 ms, clock
 * drift) or below [minMs] (80 ms) for [driftMs] is moved back to the target too (old audio dropped / silence played).
 * Reads and drops are whole frames. Thread-safe: one writer (the network) and one reader (the audio thread).
 */
class JitterBuffer(
    val format: MediaLinks.Format,
    val targetMs: Int = 100,
    val minMs: Int = 80,
    val maxMs: Int = 120,
    val dropMs: Int = 250,
    val driftMs: Long = 2000,
    private val now: () -> Long = { System.nanoTime() / 1_000_000 },
) {
    private val frame = format.frameBytes
    private val ring = ByteArray(format.bytes(dropMs + 250) + frame)
    private var head = 0
    private var size = 0
    private var priming = true
    private var highSince = -1L
    private var lowSince = -1L

    var underruns = 0
        private set
    var droppedBytes = 0L
        private set

    @get:Synchronized val buffered: Int get() = size
    @get:Synchronized val bufferedMs: Int get() = format.ms(size)
    @get:Synchronized val isPriming: Boolean get() = priming

    @Synchronized
    fun write(b: ByteArray, off: Int = 0, len: Int = b.size - off) {
        var i = off
        var left = len
        while (left > 0) {
            if (size == ring.size) drop(frame) // full: the oldest frame goes
            val tail = (head + size) % ring.size
            val n = minOf(left, ring.size - size, ring.size - tail)
            System.arraycopy(b, i, ring, tail, n)
            size += n
            i += n
            left -= n
        }
        val target = format.bytes(targetMs)
        if (size > format.bytes(dropMs)) {
            drop(size - target)
            highSince = -1
            return
        }
        if (!priming && size > format.bytes(maxMs)) {
            val t = now()
            if (highSince < 0) highSince = t
            else if (t - highSince >= driftMs) { drop(size - target); highSince = -1 }
        } else highSince = -1
    }

    /**
     * Fills [out] (from [off], [len] bytes, whole frames) with audio, silence where there is none; returns the bytes of
     * real audio in it.
     */
    @Synchronized
    fun read(out: ByteArray, off: Int = 0, len: Int = out.size - off): Int {
        val target = format.bytes(targetMs)
        if (priming) {
            if (size >= target) priming = false
            else { out.fill(0, off, off + len); return 0 }
        }
        val take = minOf(len, size) / frame * frame
        var i = 0
        while (i < take) {
            val n = minOf(take - i, ring.size - head)
            System.arraycopy(ring, head, out, off + i, n)
            head = (head + n) % ring.size
            size -= n
            i += n
        }
        if (take < len) {
            out.fill(0, off + take, off + len)
            underruns++
            priming = true
            lowSince = -1
            return take
        }
        if (size < format.bytes(minMs)) {
            val t = now()
            if (lowSince < 0) lowSince = t
            else if (t - lowSince >= driftMs) { priming = true; lowSince = -1 }
        } else lowSince = -1
        return take
    }

    @Synchronized
    fun clear() { head = 0; size = 0; priming = true; highSince = -1; lowSince = -1 }

    /** Drops the oldest [n] bytes rounded down to whole frames (at least one frame when [n] > 0). */
    private fun drop(n: Int) {
        if (n <= 0) return
        val d = minOf(size, maxOf(frame, n / frame * frame))
        head = (head + d) % ring.size
        size -= d
        droppedBytes += d
    }
}

/** The phone camera's `application/x-orbit-video` stream to a PC (29.2, 20.6 framing). */
@Serializable
data class CameraConfig(
    val codec: String = "avc1.42e01f",
    val w: Int = 0,
    val h: Int = 0,
    val fps: Int = 30,
    val kbps: Int = 2500,
    val encoder: String = "",
    val hw: Boolean = false,
    val facing: String = MediaLinks.BACK,
    val torch: Boolean = false,
    val rotation: Int = 0,
    val torchAvailable: Boolean = false,
)

object CameraStream {
    const val MAX_W = 1920
    const val MAX_H = 1080
    const val MAX_FPS = 30
    const val MAX_KBPS = 8000
    const val FPS = 30
    const val KBPS = 2500
    /** The PC drops a stream whose record is bigger. */
    const val MAX_RECORD = 4 shl 20
    /** A key frame at least this often; a keep-alive after this long without frames. */
    const val KEY_EVERY_MS = 2000L
    const val KEEPALIVE_MS = 2000L

    fun config(c: CameraConfig): ByteArray = VideoParser.record(1, encodeJson(c).encodeToByteArray())

    /** Type 2: u32 captureMs (wraps) · one Annex B access unit; null when the record would exceed [MAX_RECORD]. */
    fun frame(key: Boolean, captureMs: Long, au: ByteArray, off: Int = 0, len: Int = au.size - off): ByteArray? {
        if (len + 4 > MAX_RECORD) return null
        val out = ByteArray(8 + 4 + len)
        val n = len + 4
        out[0] = 'O'.code.toByte(); out[1] = 'V'.code.toByte(); out[2] = 2; out[3] = if (key) 1 else 0
        out[4] = (n ushr 24).toByte(); out[5] = (n ushr 16).toByte(); out[6] = (n ushr 8).toByte(); out[7] = n.toByte()
        val ms = captureMs and 0xFFFF_FFFFL
        out[8] = (ms ushr 24).toByte(); out[9] = (ms ushr 16).toByte(); out[10] = (ms ushr 8).toByte(); out[11] = ms.toByte()
        System.arraycopy(au, off, out, 12, len)
        return out
    }

    val KEEP_ALIVE: ByteArray = VideoParser.record(0, ByteArray(0))

    /**
     * Clockwise degrees the viewer turns the sensor's picture to show it upright: [sensor] = the camera's
     * SENSOR_ORIENTATION, [device] = how far the phone is turned clockwise from its natural orientation (0/90/180/270,
     * [snap]). The picture is never mirrored, so the front camera counts the other way.
     */
    fun rotation(sensor: Int, device: Int, front: Boolean): Int {
        val r = if (front) sensor - device else sensor + device
        return ((r % 360) + 360) % 360 / 90 * 90
    }

    /**
     * OrientationEventListener degrees → 0/90/180/270, keeping [prev] until the phone is clearly (> 60°) past the
     * next step; negative ([android.view.OrientationEventListener.ORIENTATION_UNKNOWN], flat) keeps [prev].
     */
    fun snap(degrees: Int, prev: Int): Int {
        if (degrees < 0) return prev
        val d = degrees % 360
        val diff = Math.abs(((d - prev) % 360 + 540) % 360 - 180)
        if (diff <= 60) return prev
        return ((d + 45) / 90 * 90) % 360
    }

    /**
     * Encode size among the camera's [sizes] (landscape w × h): the largest within [MAX_W] × [MAX_H] and at most
     * [wantW] × [wantH], preferring 16:9; even sides only. Null when nothing fits.
     */
    fun pickSize(sizes: List<Pair<Int, Int>>, wantW: Int = 1280, wantH: Int = 720): Pair<Int, Int>? {
        val ok = sizes.filter { (w, h) -> w in 2..minOf(MAX_W, wantW) && h in 2..minOf(MAX_H, wantH) && w % 2 == 0 && h % 2 == 0 }
        if (ok.isEmpty()) return null
        val wide = ok.filter { (w, h) -> Math.abs(w * 9 - h * 16) <= w / 20 }
        return (wide.ifEmpty { ok }).maxByOrNull { (w, h) -> w.toLong() * h }
    }
}

/** Annex B helpers for the camera encoder's output. */
object AnnexB {
    /** NAL unit types in [au] (each unit's first payload byte & 0x1F). */
    fun types(au: ByteArray, off: Int = 0, end: Int = au.size): List<Int> =
        H264.nals(au, off, end).filter { !it.isEmpty() }.map { au[it.first].toInt() and 0x1F }

    /** [au] with [sps] + [pps] (Annex B, start codes included) in front unless it already carries an SPS. */
    fun withParameterSets(au: ByteArray, sps: ByteArray?, pps: ByteArray?): ByteArray {
        if (sps == null || pps == null || 7 in types(au)) return au
        return sps + pps + au
    }

    /** WebCodecs codec string from an SPS (with or without start code): `avc1.PPCCLL`; null when it isn't an SPS. */
    fun codecString(sps: ByteArray): String? {
        val r = H264.nals(sps).firstOrNull { !it.isEmpty() } ?: if (sps.isNotEmpty()) 0 until sps.size else return null
        if (r.last - r.first < 3 || (sps[r.first].toInt() and 0x1F) != 7) return null
        return "avc1." + (1..3).joinToString("") { "%02x".format(sps[r.first + it].toInt() and 0xFF) }
    }
}

/**
 * Records waiting for the camera upload. Frames are never queued without bound: once more than [maxBytes] wait, every
 * queued frame is dropped and so are further delta frames until a key frame comes ([needKey] asks the encoder for one).
 * A config record also waits for its key frame (deltas after it are dropped). Configs are never dropped. One producer
 * (the encoder), one consumer (the upload).
 */
class VideoOutQueue(private val maxBytes: Int = 1 shl 20) {
    private class Item(val bytes: ByteArray, val frame: Boolean)

    private val lock = Object()
    private val items = ArrayDeque<Item>()
    private var queued = 0
    private var waitKey = true
    private var closed = false

    /** The encoder should make a key frame now (read and cleared by [takeNeedKey]). */
    @Volatile var needKey = false
        private set
    @Volatile var dropped = 0
        private set

    fun takeNeedKey(): Boolean = needKey.also { if (it) needKey = false }

    fun offerConfig(record: ByteArray) = synchronized(lock) {
        items.addLast(Item(record, false))
        waitKey = true
        needKey = true
        lock.notifyAll()
    }

    /** False when the frame was dropped. */
    fun offerFrame(record: ByteArray, key: Boolean): Boolean = synchronized(lock) {
        if (closed) return false
        if (!key && waitKey) { dropped++; needKey = true; return false }
        if (queued + record.size > maxBytes) {
            val kept = items.filter { !it.frame }
            dropped += items.size - kept.size
            items.clear(); items.addAll(kept)
            queued = 0
            if (!key) { waitKey = true; needKey = true; dropped++; return false }
        }
        if (key) waitKey = false
        items.addLast(Item(record, true))
        queued += record.size
        lock.notifyAll()
        true
    }

    /** The next record, waiting up to [timeoutMs]; null on timeout (send a keep-alive) or when closed. */
    fun poll(timeoutMs: Long): ByteArray? = synchronized(lock) {
        val deadline = System.nanoTime() + timeoutMs * 1_000_000
        while (items.isEmpty() && !closed) {
            val left = (deadline - System.nanoTime()) / 1_000_000
            if (left <= 0) return null
            lock.wait(left)
        }
        val it = items.removeFirstOrNull() ?: return null
        if (it.frame) queued -= it.bytes.size
        it.bytes
    }

    val isClosed: Boolean get() = synchronized(lock) { closed }

    fun close() = synchronized(lock) { closed = true; lock.notifyAll() }
}

/**
 * "Send new screenshots to <PC>" (29.5): which MediaStore rows to send. A row counts once its file is complete
 * (not pending, size > 0) in a `Screenshots` folder and is a PNG / JPEG / WebP; each MediaStore id + size is sent
 * once, and a screenshot older than [maxAgeMs] when first seen is skipped (an old file that was moved or restored).
 */
class ScreenshotDedupe(private val maxAgeMs: Long = 60_000, private val max: Int = 200) {
    data class Row(
        val id: Long,
        val size: Long,
        /** DATE_ADDED in epoch ms. */
        val addedMs: Long,
        /** RELATIVE_PATH ("Pictures/Screenshots/") or, before Android 10, DATA (the file path). */
        val path: String,
        val mime: String?,
        val pending: Boolean = false,
    )

    private val seen = LinkedHashSet<String>()

    @Synchronized
    fun accept(r: Row, nowMs: Long): Boolean {
        if (r.pending || r.size <= 0 || !isScreenshot(r.path) || !isImage(r.mime)) return false
        val key = "${r.id}:${r.size}"
        if (key in seen) return false
        remember(key)
        return nowMs - r.addedMs <= maxAgeMs
    }

    private fun remember(key: String) {
        seen += key
        while (seen.size > max) seen.remove(seen.first())
    }

    companion object {
        const val MAX_BYTES = 25L shl 20

        /** A `Screenshots` (any case) folder anywhere in the path ("DCIM/Screenshots/", "Pictures/Screenshots/"). */
        fun isScreenshot(path: String): Boolean =
            path.replace('\\', '/').split('/').dropLastWhile { it.isEmpty() }.let { parts ->
                // DATA ends with the file name: only folders count.
                val folders = if (path.endsWith("/")) parts else parts.dropLast(1)
                folders.any { it.equals("Screenshots", ignoreCase = true) }
            }

        fun isImage(mime: String?): Boolean = mime?.lowercase() in setOf("image/png", "image/jpeg", "image/webp")
    }
}
