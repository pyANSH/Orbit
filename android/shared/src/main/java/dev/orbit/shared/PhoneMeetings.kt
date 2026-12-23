// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.addJsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import java.io.Closeable
import java.io.File
import java.io.RandomAccessFile
import kotlin.math.abs

// Phone meetings (docs/PROTOCOL.md 66, "Phone meetings"): the phone records a meeting or a test session (sound, and
// photos or a video), then sends it to a paired PC or Mac it chose, which reads and writes the notes. The phone never
// transcribes. What is pure lives here, so it is tested on the JVM: the WAV file, the recording's clock, which photos
// to keep, which video frames to take, the send queue's states and the request the PC gets.

object PhoneMeetings {
    const val KIND_MEETING = "meeting"
    const val KIND_TEST = "test"
    const val CAMERA_OFF = "off"
    const val CAMERA_PHOTOS = "photos"
    const val CAMERA_VIDEO = "video"
    /** "Photos every N s" choices; the default. */
    val PHOTO_EVERY_S = listOf(5, 10, 30, 60)
    const val DEFAULT_EVERY_S = 10
    /** Sound: 16 kHz mono 16-bit PCM, as the PC's own recordings. */
    const val RATE = 16_000
    /** Photos: the long side at most, JPEG quality. */
    const val PHOTO_MAX_SIDE = 1600
    const val PHOTO_QUALITY = 80
    /** Video: one frame every 10 s, and [BURST] frames from [BURST_BEFORE_MS] before each mark to [BURST_AFTER_MS] after. */
    const val VIDEO_FRAME_EVERY_MS = 10_000L
    const val BURST = 15
    const val BURST_BEFORE_MS = 5_000L
    const val BURST_AFTER_MS = 2_000L
    /** A recording never sent is kept this long, then thrown away. */
    const val KEEP_UNSENT_MS = 7L * 24 * 3600 * 1000
    /** The PC's status is asked this long after it took the recording, then no more. */
    const val POLL_FOR_MS = 2L * 24 * 3600 * 1000

    const val SUBMIT_PATH = "/api/meeting/phone"
    const val ROUTINES_PATH = "/api/meeting/phone/routines"
    fun statusPath(id: String): String = "/api/meeting/phone/" + java.net.URLEncoder.encode(id, "UTF-8").replace("+", "%20")

    /** "Update Orbithread on Desk PC to process recordings": a PC answering 404 is older than phone meetings. */
    fun updateText(pc: String): String = "Update Orbithread on $pc to process recordings"

    /** What the PC takes at most (PROTOCOL 66.7): photos, marks, a mark's note in letters. */
    const val PHOTOS_MOST = 2000
    const val MARKS_MOST = 200
    const val NOTE_MOST = 500

    /**
     * What to tell the person when [pc] refused a request with 403 [message]: Meetings turned off there (`module off`),
     * or this phone not allowed to send files (permission `files`). Null: another refusal (its own message says it).
     */
    fun refusedText(code: Int, message: String, pc: String): String? = when {
        code != 403 -> null
        message.contains("module off", ignoreCase = true) -> "Turn on Meetings on $pc, then Retry"
        message.contains("isn't allowed", ignoreCase = true) ->
            "$pc doesn't let this phone send files. Allow Files for this phone on $pc, then Retry"
        else -> null
    }

    /** A 403 because Orbithread is paused or off on the PC (PROTOCOL 48): it passes, so the queue just waits. */
    fun pausedRefusal(code: Int, message: String): Boolean =
        code == 403 && (message.contains(" is paused on ", ignoreCase = true) || message.contains(" is off on ", ignoreCase = true))

    /** A 404 to the request naming the files: the PC no longer has an upload (kept a day there), so all are sent again. */
    fun uploadsGone(code: Int, message: String): Boolean = code == 404 && message.contains("upload it first", ignoreCase = true)

    /** A routine's `when` as the picker says it. */
    fun whenLabel(w: String): String = when (w) {
        "test" -> "For test sessions"
        "meetings" -> "For meetings"
        "imported" -> "For added recordings"
        "all" -> "For every meeting and test session"
        else -> ""
    }

    /**
     * The video frames to take after a recording of [durationMs] with marks at [marks]: one every [every] ms from 0, and
     * for each mark [burst] frames evenly spread from [before] ms before it to [after] ms after it. Clamped to the
     * recording, without repeats, in order.
     */
    fun frameTimes(
        durationMs: Long, marks: List<Long>, every: Long = VIDEO_FRAME_EVERY_MS,
        burst: Int = BURST, before: Long = BURST_BEFORE_MS, after: Long = BURST_AFTER_MS,
    ): List<Long> {
        if (durationMs < 0) return emptyList()
        val out = sortedSetOf<Long>()
        if (every > 0) { var t = 0L; while (t <= durationMs) { out += t; t += every } }
        for (m in marks) {
            val from = m - before
            val span = before + after
            for (i in 0 until burst) {
                val t = if (burst == 1) m else from + span * i / (burst - 1)
                out += t.coerceIn(0, durationMs)
            }
        }
        return out.toList()
    }

    /** Ready to send: what the queue keeps about one recording. */
    @Serializable
    data class Photo(val name: String, val at: Long)

    @Serializable
    data class Mark(val at: Long, val note: String = "")

    /** `GET /api/meeting/phone/routines`. */
    @Serializable
    data class Routine(val id: String, val name: String = "", @SerialName("when") val whenText: String = "")

    @Serializable
    data class Routines(val routines: List<Routine> = emptyList())

    /** `POST /api/meeting/phone` → 202. */
    @Serializable
    data class Submitted(val id: String)

    /** `GET /api/meeting/phone/{id}`: reading | writing | done | failed; [notes] false when done with no note written. */
    @Serializable
    data class Status(
        val state: String = "", val error: String? = null, val title: String = "", val notes: Boolean = false,
        val routine: String? = null, val routineName: String? = null,
    )

    /**
     * The `POST /api/meeting/phone` body for [job], its files sent as [fileIds] (local name → the PC's fileId). Null
     * while a file is still missing.
     */
    fun submitBody(job: Job, fileIds: Map<String, String>): String? {
        val audio = fileIds[job.audio] ?: return null
        val video = job.video?.let { fileIds[it] ?: return null }
        val photos = job.photos.map { p -> (fileIds[p.name] ?: return null) to p.at }
        return buildJsonObject {
            put("client", job.client)
            put("title", job.title)
            put("kind", job.kind)
            put("routine", job.routine)
            put("started", job.started)
            put("duration", job.duration)
            put("audio", audio)
            if (video != null) put("video", video) else put("video", JsonNull)
            putJsonArray("photos") { photos.forEach { (id, at) -> addJsonObject { put("fileId", id); put("at", at) } } }
            putJsonArray("marks") { job.marks.forEach { m -> addJsonObject { put("at", m.at); put("note", m.note) } } }
            put("camera", job.camera)
            put("device", job.device)
        }.toString()
    }

    /** Where one recording is on its way to the PC. */
    enum class State {
        /** Files to send (first try, or after Retry). */
        QUEUED,
        /** The PC didn't answer: tried again later on its own. */
        WAITING,
        /** The PC took it ([Job.meetingId]); its status is asked until done. The phone's copy is gone. */
        SENT,
        /** Notes are ready on the PC. */
        DONE,
        /** The PC said no, or couldn't read it: Retry or Delete. */
        FAILED,
        /** The PC is older than phone meetings (404): update it, then Retry. */
        UPDATE,
    }

    /**
     * One recording in the send queue. [files]: local name → fileId, the ones the PC has; [uploads]: local name →
     * an unfinished resumable upload (PROTOCOL 43.1) to go on with.
     */
    @Serializable
    data class Job(
        val client: String,
        val title: String = "",
        val kind: String = KIND_MEETING,
        val routine: String = "",
        val routineName: String = "",
        val camera: String = CAMERA_OFF,
        val pc: String,
        val pcName: String = "",
        val device: String = "",
        val started: Long,
        val duration: Long = 0,
        val audio: String = "audio.wav",
        val video: String? = null,
        val photos: List<Photo> = emptyList(),
        val marks: List<Mark> = emptyList(),
        val state: State = State.QUEUED,
        val files: Map<String, String> = emptyMap(),
        val uploads: Map<String, String> = emptyMap(),
        val meetingId: String? = null,
        val pcState: String? = null,
        val error: String? = null,
        val tries: Int = 0,
        val nextTry: Long = 0,
        val created: Long = started,
        val sentAt: Long = 0,
        /** Still being recorded (a recording the app lost half way is finished from its files, [recovered]). */
        val recording: Boolean = false,
        /** Done on the PC: a note was written (false: too little speech). Null until done. */
        val notes: Boolean? = null,
        /** The PC's own alert about how it ended reached the phone (PROTOCOL 66.7): the queue doesn't notify again. */
        val told: Boolean = false,
    ) {
        /** Every file to send: the sound first, then the video, then the photos. */
        val names: List<String> get() = listOf(audio) + listOfNotNull(video) + photos.map { it.name }
        val unsent: List<String> get() = names.filter { it !in files }
        /** Still on the phone (not taken by the PC yet). */
        val local: Boolean get() = meetingId == null
        /** The queue works on it now or later on its own. */
        val active: Boolean get() = state == State.QUEUED || state == State.WAITING || state == State.SENT
        val canRetry: Boolean get() = local && (state == State.FAILED || state == State.UPDATE || state == State.WAITING)
        val label: String get() = title.ifBlank { if (kind == KIND_TEST) "Test session" else "Meeting" }
    }

    /** The queue's steps: pure, so the states are tested. */
    object Queue {
        /** Waits between tries after the PC didn't answer: 30 s, 1, 2, 4 … up to 30 min. */
        fun backoffMs(tries: Int): Long = (30_000L shl (tries - 1).coerceIn(0, 6)).coerceAtMost(30 * 60_000L)

        fun fileSent(j: Job, name: String, fileId: String): Job = j.copy(files = j.files + (name to fileId), uploads = j.uploads - name, tries = 0)

        fun uploadOpened(j: Job, name: String, uploadId: String): Job = j.copy(uploads = j.uploads + (name to uploadId))

        /** The upload of [name] is gone on the PC (404) or arrived damaged (422): start it again. */
        fun uploadLost(j: Job, name: String): Job = j.copy(uploads = j.uploads - name)

        fun submitted(j: Job, id: String, now: Long): Job =
            j.copy(state = State.SENT, meetingId = id, pcState = "reading", error = null, tries = 0, nextTry = 0, sentAt = now, uploads = emptyMap())

        /**
         * A request failed with HTTP [code] (0 = no answer). No answer, a busy or paused PC: wait and try again; the
         * PC lost the uploads (kept a day there): send them again; 404 before the PC took it: the PC is too old (no
         * uploads or no phone meetings); 403: Meetings off there or this phone not allowed files; anything else: the
         * PC's message, for Retry. Once the PC took it ([Job.local] false) only the status is asked: it stays sent.
         */
        fun failed(j: Job, code: Int, message: String, now: Long): Job {
            val pc = j.pcName.ifBlank { "the PC" }
            val n = j.tries + 1
            return when {
                !j.local -> j.copy(state = State.SENT, tries = n, nextTry = now + backoffMs(n),
                    error = if (code == 0) null else refusedText(code, message, pc) ?: message)
                code == 0 || code == 408 || code == 409 || code == 429 || code >= 500 && code != 507 || pausedRefusal(code, message) ->
                    j.copy(state = State.WAITING, tries = n, nextTry = now + backoffMs(n), error = if (code == 0) null else message)
                // the routine chosen was deleted on the PC meanwhile: sent without one rather than never
                code == 400 && j.routine.isNotEmpty() && message.contains("no such routine", ignoreCase = true) ->
                    j.copy(state = State.QUEUED, routine = "", routineName = "", tries = n, nextTry = 0, error = null)
                uploadsGone(code, message) ->
                    j.copy(state = State.WAITING, files = emptyMap(), uploads = emptyMap(), tries = n, nextTry = now + backoffMs(n), error = null)
                code == 404 -> j.copy(state = State.UPDATE, error = updateText(pc), tries = 0, nextTry = 0)
                else -> j.copy(state = State.FAILED, error = refusedText(code, message, pc) ?: message.ifBlank { "The PC said no ($code)" },
                    tries = 0, nextTry = 0)
            }
        }

        /**
         * [j] made to fit what the PC takes (PROTOCOL 66.7), so it isn't refused for good: marks within the sound
         * ([Job.duration]; the microphone may stop before the clock) and at most [MARKS_MOST], notes cut to
         * [NOTE_MOST] letters, photos past the sound's end dropped and at most [PHOTOS_MOST] (spread evenly).
         */
        fun fit(j: Job): Job {
            val d = j.duration.coerceAtLeast(0)
            val marks = j.marks.take(MARKS_MOST).map { m ->
                val note = m.note.trim().let { if (it.codePointCount(0, it.length) > NOTE_MOST) it.substring(0, it.offsetByCodePoints(0, NOTE_MOST)) else it }
                m.copy(at = m.at.coerceIn(0, d), note = note)
            }
            var photos = j.photos.filter { it.at in 0..d + 1000 }.sortedBy { it.at }
            if (photos.size > PHOTOS_MOST) photos = List(PHOTOS_MOST) { photos[(it.toLong() * (photos.size - 1) / (PHOTOS_MOST - 1)).toInt()] }
            return if (marks == j.marks && photos == j.photos) j else j.copy(marks = marks, photos = photos)
        }

        /** The PC's answer to `GET /api/meeting/phone/{id}`. */
        fun status(j: Job, s: Status): Job = when (s.state) {
            "done" -> j.copy(state = State.DONE, pcState = "done", error = null, title = s.title.ifBlank { j.title }, notes = s.notes)
            "failed" -> j.copy(state = State.FAILED, pcState = "failed", error = s.error?.ifBlank { null } ?: "The PC couldn't read it")
            else -> j.copy(state = State.SENT, pcState = s.state.ifBlank { j.pcState }, error = null, tries = 0, nextTry = 0, title = s.title.ifBlank { j.title })
        }

        /**
         * A recording the app lost while recording (killed, phone restarted): what its sound file holds ([wavBytes]
         * on disk) is sent; a video cut off has no index, so it is left out.
         */
        fun recovered(j: Job, wavBytes: Long): Job = j.copy(
            recording = false, video = null, camera = if (j.camera == CAMERA_VIDEO) CAMERA_OFF else j.camera,
            duration = WavWriter.durationMs((wavBytes - WavWriter.HEADER).coerceAtLeast(0)),
            marks = j.marks, state = State.QUEUED,
        )

        fun retry(j: Job): Job = if (!j.canRetry) j else j.copy(state = State.QUEUED, error = null, tries = 0, nextTry = 0)

        /** Not sent within [KEEP_UNSENT_MS]: thrown away. Finished ones go after the same time. */
        fun expired(j: Job, now: Long): Boolean = now - j.created > KEEP_UNSENT_MS && (j.local || j.state == State.DONE || j.state == State.FAILED)

        /** Still worth asking the PC how it is going. */
        fun polling(j: Job, now: Long): Boolean = j.state == State.SENT && now - j.sentAt < POLL_FOR_MS

        /** Due for work now: queued, or waiting and its time came, or sent and still read on the PC. */
        fun due(j: Job, now: Long): Boolean = !j.recording && when (j.state) {
            State.QUEUED -> true
            State.WAITING -> now >= j.nextTry
            State.SENT -> polling(j, now) && now >= j.nextTry
            else -> false
        }

        /** "Sending 40%", "Sent — reading on Desk PC", "Waiting for Desk PC to come online"… [percent] while sending. */
        fun statusText(j: Job, percent: Int? = null): String {
            val pc = j.pcName.ifBlank { "your PC" }
            return when (j.state) {
                State.QUEUED -> if (percent != null) "Sending $percent%" else "Waiting to send to $pc"
                State.WAITING -> if (j.error != null) "Trying again soon · ${j.error}" else "Waiting for $pc to come online"
                State.SENT -> when {
                    j.error != null -> "Sent to $pc · ${j.error}"
                    j.pcState == "writing" -> "Sent — writing notes on $pc"
                    else -> "Sent — reading on $pc"
                }
                State.DONE -> if (j.notes == false) "Read on $pc — too little speech for notes" else "Notes ready on $pc"
                State.FAILED -> j.error ?: "Couldn't send it"
                State.UPDATE -> j.error ?: updateText(pc)
            }
        }
    }
}

/**
 * The recording's clock: milliseconds of recording, paused time left out (the sound skips it too), so photo and mark
 * offsets match the sound. Times come from the caller (SystemClock.elapsedRealtime on the phone).
 */
class RecClock {
    private var startedAt = -1L
    private var pausedAt = -1L
    private var pausedFor = 0L

    val running: Boolean get() = startedAt >= 0
    val paused: Boolean get() = pausedAt >= 0

    fun start(now: Long) { startedAt = now; pausedAt = -1; pausedFor = 0 }

    fun pause(now: Long) { if (running && !paused) pausedAt = now }

    fun resume(now: Long) {
        if (!paused) return
        pausedFor += (now - pausedAt).coerceAtLeast(0)
        pausedAt = -1
    }

    /** Recording time at [now]; frozen while paused. */
    fun elapsed(now: Long): Long {
        if (!running) return 0
        val end = if (paused) pausedAt else now
        return (end - startedAt - pausedFor).coerceAtLeast(0)
    }
}

/**
 * A WAV file (PCM) written as it records: a 44-byte header, then the samples. The sizes in the header are written
 * again every [patchEvery] bytes and at [close], so a recording cut short by a crash still plays up to the last patch
 * (as the PC's own recorder does).
 */
class WavWriter(file: File, private val rate: Int = PhoneMeetings.RATE, private val channels: Int = 1, private val bits: Int = 16, private val patchEvery: Long = 32_000L * 5) : Closeable {
    private val raf = RandomAccessFile(file, "rw")
    var dataBytes = 0L
        private set
    private var sinceSync = 0L

    init {
        raf.setLength(0)
        raf.write(header(0, rate, channels, bits))
    }

    fun write(buf: ByteArray, off: Int = 0, len: Int = buf.size) {
        raf.write(buf, off, len)
        dataBytes += len
        sinceSync += len
        if (sinceSync >= patchEvery) { patch(); sinceSync = 0 }
    }

    /** Writes the current sizes into the header. */
    fun patch() {
        val pos = raf.filePointer
        val h = header(dataBytes, rate, channels, bits)
        raf.seek(4); raf.write(h, 4, 4)
        raf.seek(40); raf.write(h, 40, 4)
        raf.seek(pos)
    }

    val durationMs: Long get() = durationMs(dataBytes, rate, channels, bits)

    override fun close() {
        patch()
        raf.close()
    }

    companion object {
        const val HEADER = 44

        /** The canonical 44-byte header for [dataBytes] bytes of PCM (sizes capped at the format's 4 GB). */
        fun header(dataBytes: Long, rate: Int = PhoneMeetings.RATE, channels: Int = 1, bits: Int = 16): ByteArray {
            val data = dataBytes.coerceIn(0, 0xFFFFFFFFL - 36)
            val b = ByteArray(HEADER)
            fun str(at: Int, s: String) = s.forEachIndexed { i, ch -> b[at + i] = ch.code.toByte() }
            fun u32(at: Int, v: Long) { for (i in 0..3) b[at + i] = (v shr (8 * i) and 0xFF).toByte() }
            fun u16(at: Int, v: Int) { b[at] = (v and 0xFF).toByte(); b[at + 1] = (v shr 8 and 0xFF).toByte() }
            val block = channels * bits / 8
            str(0, "RIFF"); u32(4, 36 + data); str(8, "WAVE")
            str(12, "fmt "); u32(16, 16); u16(20, 1); u16(22, channels); u32(24, rate.toLong())
            u32(28, rate.toLong() * block); u16(32, block); u16(34, bits)
            str(36, "data"); u32(40, data)
            return b
        }

        fun durationMs(dataBytes: Long, rate: Int = PhoneMeetings.RATE, channels: Int = 1, bits: Int = 16): Long =
            dataBytes * 1000 / (rate.toLong() * channels * bits / 8)

        /**
         * A WAV cut off while recording (16-bit mono, as [WavWriter] writes it): its header rewritten for the whole
         * samples on disk (a half sample at the end is cut off). The bytes of sound, 0 when there is none.
         */
        fun repair(file: File, rate: Int = PhoneMeetings.RATE): Long {
            if (!file.exists() || file.length() <= HEADER) return 0
            RandomAccessFile(file, "rw").use { raf ->
                val data = (raf.length() - HEADER) and 1L.inv()
                raf.setLength(HEADER + data)
                raf.seek(0)
                raf.write(header(data, rate))
                return data
            }
        }
    }
}

/**
 * Which camera photos are worth keeping: a photo looking like the last one kept (a slide still on screen, a still
 * room) is skipped. A photo's signature is its brightness on a 16×16 grid, the overall level taken out so a change of
 * exposure alone doesn't count.
 */
object PhotoDedup {
    const val SIDE = 16
    /** Mean difference (0–255) below which two photos are the same. */
    const val SAME_BELOW = 6

    /** The signature of a [SIDE]×[SIDE] picture in ARGB ([argb] row by row). */
    fun signature(argb: IntArray): IntArray {
        require(argb.size == SIDE * SIDE) { "Expected ${SIDE * SIDE} pixels" }
        val luma = IntArray(argb.size) { i ->
            val p = argb[i]
            ((p shr 16 and 0xFF) * 299 + (p shr 8 and 0xFF) * 587 + (p and 0xFF) * 114) / 1000
        }
        val mean = luma.sum() / luma.size
        return IntArray(luma.size) { luma[it] - mean }
    }

    /** Mean absolute difference of two signatures. */
    fun difference(a: IntArray, b: IntArray): Int {
        if (a.size != b.size || a.isEmpty()) return Int.MAX_VALUE
        var sum = 0L
        for (i in a.indices) sum += abs(a[i] - b[i])
        return (sum / a.size).toInt()
    }

    /** Keep [current] unless it is the same as the last kept photo ([last], null = none yet). */
    fun keep(last: IntArray?, current: IntArray, threshold: Int = SAME_BELOW): Boolean =
        last == null || difference(last, current) >= threshold
}
