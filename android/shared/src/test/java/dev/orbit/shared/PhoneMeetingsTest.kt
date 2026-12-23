// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import dev.orbit.shared.PhoneMeetings.Job
import dev.orbit.shared.PhoneMeetings.Queue
import dev.orbit.shared.PhoneMeetings.State
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import java.io.File
import java.nio.ByteBuffer
import java.nio.ByteOrder
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

class PhoneMeetingsTest {
    private fun le32(b: ByteArray, at: Int) = ByteBuffer.wrap(b, at, 4).order(ByteOrder.LITTLE_ENDIAN).int.toLong() and 0xFFFFFFFFL
    private fun le16(b: ByteArray, at: Int) = ByteBuffer.wrap(b, at, 2).order(ByteOrder.LITTLE_ENDIAN).short.toInt()

    // --- WAV ---

    @Test fun wavHeaderIsCanonical16kMono() {
        val h = WavWriter.header(32_000)
        assertEquals(44, h.size)
        assertEquals("RIFF", String(h, 0, 4))
        assertEquals(36L + 32_000, le32(h, 4))
        assertEquals("WAVE", String(h, 8, 4))
        assertEquals("fmt ", String(h, 12, 4))
        assertEquals(16L, le32(h, 16))
        assertEquals(1, le16(h, 20)) // PCM
        assertEquals(1, le16(h, 22)) // mono
        assertEquals(16_000L, le32(h, 24))
        assertEquals(32_000L, le32(h, 28)) // bytes per second
        assertEquals(2, le16(h, 32))
        assertEquals(16, le16(h, 34))
        assertEquals("data", String(h, 36, 4))
        assertEquals(32_000L, le32(h, 40))
    }

    @Test fun wavHeaderCapsAt4GB() {
        val h = WavWriter.header(10L * 1024 * 1024 * 1024)
        assertEquals(0xFFFFFFFFL, le32(h, 4))
        assertEquals(0xFFFFFFFFL - 36, le32(h, 40))
    }

    @Test fun wavWriterPatchesWhileRecordingAndOnClose() {
        val f = File.createTempFile("rec", ".wav")
        try {
            val w = WavWriter(f, patchEvery = 1000)
            assertEquals(0L, le32(f.readBytes(), 40)) // placeholder before any sound
            w.write(ByteArray(600))
            assertEquals(0L, le32(f.readBytes(), 40)) // not patched yet
            w.write(ByteArray(600)) // 1200 ≥ 1000: patched, as a crash would leave it
            val mid = f.readBytes()
            assertEquals(1200L, le32(mid, 40))
            assertEquals(36L + 1200, le32(mid, 4))
            assertEquals(44L + 1200, f.length())
            w.write(ByteArray(100))
            w.close()
            val end = f.readBytes()
            assertEquals(1300L, le32(end, 40))
            assertEquals(44 + 1300, end.size)
        } finally { f.delete() }
    }

    @Test fun wavDuration() {
        assertEquals(1000L, WavWriter.durationMs(32_000))
        assertEquals(62_500L, WavWriter.durationMs(2_000_000))
    }

    // --- clock ---

    @Test fun clockLeavesPausesOut() {
        val c = RecClock()
        assertEquals(0L, c.elapsed(500))
        c.start(1000)
        assertEquals(4000L, c.elapsed(5000))
        c.pause(5000)
        assertTrue(c.paused)
        assertEquals(4000L, c.elapsed(9000)) // frozen
        c.pause(9500) // twice: no effect
        c.resume(11_000)
        assertEquals(4000L, c.elapsed(11_000))
        assertEquals(6000L, c.elapsed(13_000))
        c.resume(14_000) // not paused: no effect
        c.pause(15_000); c.resume(16_000)
        assertEquals(10_000L, c.elapsed(18_000))
    }

    @Test fun clockNeverNegative() {
        val c = RecClock()
        c.start(1000)
        assertEquals(0L, c.elapsed(500))
    }

    // --- photos ---

    private fun grid(f: (Int, Int) -> Int) = IntArray(PhotoDedup.SIDE * PhotoDedup.SIDE) { i ->
        val v = f(i % PhotoDedup.SIDE, i / PhotoDedup.SIDE).coerceIn(0, 255)
        (0xFF shl 24) or (v shl 16) or (v shl 8) or v
    }

    @Test fun firstPhotoIsKept() = assertTrue(PhotoDedup.keep(null, PhotoDedup.signature(grid { x, _ -> x * 10 })))

    @Test fun samePictureIsSkippedEvenBrighter() {
        val a = PhotoDedup.signature(grid { x, y -> x * 8 + y * 4 })
        val brighter = PhotoDedup.signature(grid { x, y -> x * 8 + y * 4 + 30 }) // exposure change only
        val noisy = PhotoDedup.signature(grid { x, y -> x * 8 + y * 4 + if ((x + y) % 2 == 0) 2 else -2 })
        assertFalse(PhotoDedup.keep(a, brighter))
        assertFalse(PhotoDedup.keep(a, noisy))
    }

    @Test fun newSlideIsKept() {
        val a = PhotoDedup.signature(grid { x, _ -> if (x < 8) 40 else 200 })
        val b = PhotoDedup.signature(grid { _, y -> if (y < 8) 40 else 200 })
        assertTrue(PhotoDedup.keep(a, b))
    }

    // --- video frames ---

    @Test fun framesEveryTenSecondsWithoutMarks() =
        assertEquals(listOf(0L, 10_000L, 20_000L, 30_000L), PhoneMeetings.frameTimes(35_000, emptyList()))

    @Test fun fifteenFramesAroundEachMark() {
        val t = PhoneMeetings.frameTimes(60_000, listOf(30_000), every = 0)
        assertEquals(15, t.size)
        assertEquals(25_000L, t.first())
        assertEquals(32_000L, t.last())
        assertEquals(500L, t[1] - t[0]) // 7 s over 14 steps
    }

    @Test fun burstsClampedAndDeduplicated() {
        // a mark at 1 s: 5 s before is cut at 0; a mark near the end: cut at the duration; both merged with every-10-s
        val t = PhoneMeetings.frameTimes(20_000, listOf(1_000, 19_500))
        assertTrue(t.all { it in 0..20_000 })
        assertEquals(t.sorted(), t)
        assertEquals(t.toSet().size, t.size)
        assertEquals(0L, t.first())
        assertEquals(20_000L, t.last())
        assertTrue(10_000L in t)
        // the first burst: frames before 0 collapse onto 0
        val first = PhoneMeetings.frameTimes(20_000, listOf(1_000), every = 0)
        assertEquals(0L, first.first())
        assertEquals(3_000L, first.last())
        assertTrue(first.size < 15)
    }

    @Test fun sameMarkTwiceGivesOneBurst() =
        assertEquals(PhoneMeetings.frameTimes(60_000, listOf(30_000)), PhoneMeetings.frameTimes(60_000, listOf(30_000, 30_000)))

    @Test fun noFramesForNegativeDuration() = assertEquals(emptyList(), PhoneMeetings.frameTimes(-1, listOf(0)))

    // --- queue ---

    private fun job() = Job(
        client = "c1", title = "Standup", pc = "pc1", pcName = "Desk PC", started = 1_000, duration = 60_000,
        video = "video.mp4", photos = listOf(PhoneMeetings.Photo("photo-1.jpg", 5000)), created = 1_000,
    )

    @Test fun filesThenSubmitThenDone() {
        var j = job()
        assertEquals(listOf("audio.wav", "video.mp4", "photo-1.jpg"), j.unsent)
        j = Queue.uploadOpened(j, "audio.wav", "u1")
        assertEquals("u1", j.uploads["audio.wav"])
        j = Queue.fileSent(j, "audio.wav", "f1")
        assertNull(j.uploads["audio.wav"])
        assertEquals(listOf("video.mp4", "photo-1.jpg"), j.unsent)
        j = Queue.fileSent(Queue.fileSent(j, "video.mp4", "f2"), "photo-1.jpg", "f3")
        assertTrue(j.unsent.isEmpty())
        assertEquals("Waiting to send to Desk PC", Queue.statusText(j))
        assertEquals("Sending 40%", Queue.statusText(j, 40))
        j = Queue.submitted(j, "m1", 2_000)
        assertEquals(State.SENT, j.state)
        assertFalse(j.local)
        assertEquals("Sent — reading on Desk PC", Queue.statusText(j))
        j = Queue.status(j, PhoneMeetings.Status("writing", title = "Standup"))
        assertEquals("Sent — writing notes on Desk PC", Queue.statusText(j))
        j = Queue.status(j, PhoneMeetings.Status("done", title = "Daily standup"))
        assertEquals(State.DONE, j.state)
        assertEquals("Daily standup", j.title)
        assertFalse(j.active)
    }

    @Test fun offlinePcWaitsWithGrowingBackoff() {
        var j = Queue.failed(job(), 0, "unreachable", 10_000)
        assertEquals(State.WAITING, j.state)
        assertEquals("Waiting for Desk PC to come online", Queue.statusText(j))
        assertEquals(10_000 + 30_000L, j.nextTry)
        assertFalse(Queue.due(j, 20_000))
        assertTrue(Queue.due(j, 40_000))
        j = Queue.failed(j, 0, "unreachable", 40_000)
        assertEquals(40_000 + 60_000L, j.nextTry)
        repeat(10) { j = Queue.failed(j, 503, "busy", 0) }
        assertEquals(30 * 60_000L, j.nextTry) // capped
        assertTrue(j.canRetry)
    }

    @Test fun olderPcAsksForUpdate() {
        val j = Queue.failed(job(), 404, "Not found", 0)
        assertEquals(State.UPDATE, j.state)
        assertEquals("Update Orbithread on Desk PC to process recordings", Queue.statusText(j))
        assertFalse(Queue.due(j, Long.MAX_VALUE))
        val r = Queue.retry(j)
        assertEquals(State.QUEUED, r.state)
        assertNull(r.error)
    }

    @Test fun refusalNeedsRetry() {
        val j = Queue.failed(job(), 403, "Desk PC said no", 0)
        assertEquals(State.FAILED, j.state)
        assertEquals("Desk PC said no", Queue.statusText(j))
        assertTrue(j.canRetry)
    }

    @Test fun lostUploadStartsAgain() {
        val j = Queue.uploadLost(Queue.uploadOpened(job(), "video.mp4", "u9"), "video.mp4")
        assertNull(j.uploads["video.mp4"])
    }

    @Test fun pcFailingAfterTakingItCantBeRetriedFromThePhone() {
        val j = Queue.status(Queue.submitted(job(), "m1", 0), PhoneMeetings.Status("failed", error = "No speech"))
        assertEquals(State.FAILED, j.state)
        assertEquals("No speech", j.error)
        assertFalse(j.canRetry) // the phone's copy is gone; the PC has it
        assertEquals(j, Queue.retry(j))
    }

    @Test fun pollingSentOnesUntilTheyAreOld() {
        val j = Queue.submitted(job(), "m1", 1_000)
        assertTrue(Queue.due(j, 2_000))
        assertFalse(Queue.due(j, 1_000 + PhoneMeetings.POLL_FOR_MS))
        // a PC that doesn't answer a status call keeps it SENT
        assertEquals(State.SENT, Queue.failed(j, 0, "", 5_000).state)
    }

    @Test fun recordingIsNeverDue() = assertFalse(Queue.due(job().copy(recording = true), 0))

    @Test fun unsentKeptSevenDays() {
        val j = job()
        assertFalse(Queue.expired(j, 1_000 + PhoneMeetings.KEEP_UNSENT_MS))
        assertTrue(Queue.expired(j, 2_000 + PhoneMeetings.KEEP_UNSENT_MS))
        assertFalse(Queue.expired(Queue.submitted(j, "m1", 0), Long.MAX_VALUE)) // still being written: kept
    }

    @Test fun recoveredRecordingDropsTheCutVideo() {
        val j = Queue.recovered(job().copy(recording = true, camera = PhoneMeetings.CAMERA_VIDEO), 44 + 64_000)
        assertFalse(j.recording)
        assertNull(j.video)
        assertEquals(PhoneMeetings.CAMERA_OFF, j.camera)
        assertEquals(2000L, j.duration)
        assertEquals(State.QUEUED, j.state)
    }

    @Test fun jobSurvivesJson() {
        val j = Queue.uploadOpened(job().copy(marks = listOf(PhoneMeetings.Mark(3000, "crash"))), "audio.wav", "u1")
        assertEquals(j, OrbitJson.decodeFromString(Job.serializer(), OrbitJson.encodeToString(Job.serializer(), j)))
    }

    // --- request ---

    @Test fun submitBodyHasEveryField() {
        val j = job().copy(kind = PhoneMeetings.KIND_TEST, routine = "r1", camera = PhoneMeetings.CAMERA_VIDEO, device = "Pixel",
            marks = listOf(PhoneMeetings.Mark(3000, "button broke"), PhoneMeetings.Mark(9000)))
        val body = PhoneMeetings.submitBody(j, mapOf("audio.wav" to "f1", "video.mp4" to "f2", "photo-1.jpg" to "f3"))!!
        val o = OrbitJson.parseToJsonElement(body).jsonObject
        assertEquals("c1", o["client"]!!.jsonPrimitive.content)
        assertEquals("Standup", o["title"]!!.jsonPrimitive.content)
        assertEquals("test", o["kind"]!!.jsonPrimitive.content)
        assertEquals("r1", o["routine"]!!.jsonPrimitive.content)
        assertEquals(1000L, o["started"]!!.jsonPrimitive.long)
        assertEquals(60_000L, o["duration"]!!.jsonPrimitive.long)
        assertEquals("f1", o["audio"]!!.jsonPrimitive.content)
        assertEquals("f2", o["video"]!!.jsonPrimitive.content)
        val photos = o["photos"]!!.jsonArray
        assertEquals("f3", photos[0].jsonObject["fileId"]!!.jsonPrimitive.content)
        assertEquals(5000L, photos[0].jsonObject["at"]!!.jsonPrimitive.long)
        val marks = o["marks"]!!.jsonArray
        assertEquals(2, marks.size)
        assertEquals(3000L, marks[0].jsonObject["at"]!!.jsonPrimitive.long)
        assertEquals("button broke", marks[0].jsonObject["note"]!!.jsonPrimitive.content)
        assertEquals("", marks[1].jsonObject["note"]!!.jsonPrimitive.content)
        assertEquals("video", o["camera"]!!.jsonPrimitive.content)
        assertEquals("Pixel", o["device"]!!.jsonPrimitive.content)
    }

    @Test fun submitBodyNoVideoIsNullAndNoRoutineIsEmpty() {
        val j = job().copy(video = null, photos = emptyList())
        val o = OrbitJson.parseToJsonElement(PhoneMeetings.submitBody(j, mapOf("audio.wav" to "f1"))!!).jsonObject
        assertEquals(JsonNull, o["video"])
        assertEquals("", o["routine"]!!.jsonPrimitive.content)
        assertEquals(0, o["photos"]!!.jsonArray.size)
        assertEquals(0, o["marks"]!!.jsonArray.size)
    }

    @Test fun submitBodyWaitsForEveryFile() =
        assertNull(PhoneMeetings.submitBody(job(), mapOf("audio.wav" to "f1", "video.mp4" to "f2")))

    @Test fun answersParse() {
        val r = OrbitJson.decodeFromString(PhoneMeetings.Routines.serializer(), """{"routines":[{"id":"r1","name":"Standup","when":"Weekdays 9:30","extra":1}]}""")
        assertEquals(PhoneMeetings.Routine("r1", "Standup", "Weekdays 9:30"), r.routines.single())
        val s = OrbitJson.decodeFromString(PhoneMeetings.Status.serializer(), """{"state":"failed","error":"No speech","title":"T"}""")
        assertEquals("failed", s.state)
        assertEquals("No speech", s.error)
        assertEquals("m-1", OrbitJson.decodeFromString(PhoneMeetings.Submitted.serializer(), """{"id":"m-1"}""").id)
        assertEquals("/api/meeting/phone/a%20b", PhoneMeetings.statusPath("a b"))
    }

    // --- the PC's answers ---

    @Test fun meetingsOffSaysTurnItOn() {
        val j = Queue.failed(job(), 403, "module off", 0)
        assertEquals(State.FAILED, j.state)
        assertEquals("Turn on Meetings on Desk PC, then Retry", Queue.statusText(j))
        assertTrue(j.canRetry)
    }

    @Test fun filesNotAllowedSaysAllowIt() {
        val j = Queue.failed(job(), 403, "Pixel isn't allowed to send files on this PC", 0)
        assertEquals(State.FAILED, j.state)
        assertEquals("Desk PC doesn't let this phone send files. Allow Files for this phone on Desk PC, then Retry", j.error)
    }

    @Test fun pausedPcIsWaitedFor() {
        val j = Queue.failed(job(), 403, "Orbit is paused on Desk PC until 3:00 PM.", 0)
        assertEquals(State.WAITING, j.state)
        assertTrue(j.nextTry > 0)
    }

    @Test fun uploadsGoneOnThePcAreSentAgain() {
        val sent = Queue.fileSent(Queue.fileSent(job(), "audio.wav", "f1"), "video.mp4", "f2")
        val j = Queue.failed(sent, 404, "There's no file f1 from this device here: upload it first", 0)
        assertEquals(State.WAITING, j.state)
        assertEquals(j.names, j.unsent)
    }

    @Test fun deletedRoutineIsLeftOut() {
        val j = Queue.failed(job().copy(routine = "r1", routineName = "Fix"), 400, "There's no such routine", 0)
        assertEquals(State.QUEUED, j.state)
        assertEquals("", j.routine)
        assertTrue(Queue.due(j, 0))
    }

    @Test fun refusedWhileReadingStaysSent() {
        val j = Queue.failed(Queue.submitted(job(), "m1", 0), 403, "module off", 1_000)
        assertEquals(State.SENT, j.state)
        assertEquals("Sent to Desk PC · Turn on Meetings on Desk PC, then Retry", Queue.statusText(j))
        assertEquals(State.SENT, Queue.status(j, PhoneMeetings.Status("reading")).state)
        assertNull(Queue.status(j, PhoneMeetings.Status("reading")).error)
    }

    @Test fun doneWithoutNotes() {
        val j = Queue.status(Queue.submitted(job(), "m1", 0), PhoneMeetings.Status("done", notes = false))
        assertEquals("Read on Desk PC — too little speech for notes", Queue.statusText(j))
        val k = Queue.status(Queue.submitted(job(), "m1", 0), PhoneMeetings.Status("done", notes = true))
        assertEquals("Notes ready on Desk PC", Queue.statusText(k))
    }

    @Test fun statusHasNotesAndRoutineName() {
        val s = OrbitJson.decodeFromString(PhoneMeetings.Status.serializer(),
            """{"state":"done","title":"T","notes":true,"routine":"fix","routineName":"Fix what testing found"}""")
        assertTrue(s.notes)
        assertEquals("Fix what testing found", s.routineName)
    }

    @Test fun routineWhenLabels() {
        assertEquals("For test sessions", PhoneMeetings.whenLabel("test"))
        assertEquals("", PhoneMeetings.whenLabel("weird"))
    }

    // --- fit: never refused for good ---

    @Test fun fitKeepsMarksAndPhotosInTheSound() {
        val j = job().copy(duration = 10_000,
            marks = listOf(PhoneMeetings.Mark(12_000, "x".repeat(600)), PhoneMeetings.Mark(-5)),
            photos = listOf(PhoneMeetings.Photo("b.jpg", 10_900), PhoneMeetings.Photo("a.jpg", 2_000), PhoneMeetings.Photo("c.jpg", 11_500)))
        val f = Queue.fit(j)
        assertEquals(listOf(10_000L, 0L), f.marks.map { it.at })
        assertEquals(PhoneMeetings.NOTE_MOST, f.marks[0].note.length)
        assertEquals(listOf("a.jpg", "b.jpg"), f.photos.map { it.name })
        assertEquals(f, Queue.fit(f))
    }

    @Test fun fitThinsPhotos() {
        val j = job().copy(duration = 10_000_000, photos = List(3000) { PhoneMeetings.Photo("p$it.jpg", it * 1000L) })
        val f = Queue.fit(j)
        assertEquals(PhoneMeetings.PHOTOS_MOST, f.photos.size)
        assertEquals("p0.jpg", f.photos.first().name)
        assertEquals("p2999.jpg", f.photos.last().name)
        assertEquals(f.photos.size, f.photos.map { it.name }.toSet().size)
    }

    @Test fun repairFixesACutOffWav() {
        val f = File.createTempFile("cut", ".wav")
        try {
            val w = WavWriter(f, patchEvery = Long.MAX_VALUE)
            w.write(ByteArray(1001))
            // no close: as after a crash, the header still says 0
            val data = WavWriter.repair(f)
            assertEquals(1000L, data)
            val b = f.readBytes()
            assertEquals(44 + 1000, b.size)
            assertEquals(1000L, le32(b, 40))
            assertEquals(36L + 1000, le32(b, 4))
        } finally { f.delete() }
    }
}
