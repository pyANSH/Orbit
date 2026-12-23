// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.coroutines.runBlocking
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.net.ServerSocket
import kotlin.concurrent.thread
import kotlin.test.Test
import kotlin.test.assertContentEquals
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class MediaLinkTest {
    // --- bodies, formats, gating ---

    @Test fun mediaLinkBodyParsesAndValidates() {
        val m = Msg("1", Msgs.MEDIA_LINK, "agent-1", body = OrbitJson.parseToJsonElement(
            """{"kind":"camera","op":"switch","facing":"front","future":1}""").let { it as kotlinx.serialization.json.JsonObject })
        val b = assertNotNull(m.bodyAs<MediaLinkBody>())
        assertEquals("camera", b.kind)
        assertEquals("front", b.facing)
        assertTrue(MediaLinks.valid(b))
        assertTrue(MediaLinks.valid(MediaLinkBody("mic", "start", ticket = "t_abc")))
        assertFalse(MediaLinks.valid(MediaLinkBody("mic", "switch")), "switch is camera only")
        assertFalse(MediaLinks.valid(MediaLinkBody("listen", "torch", on = true)))
        assertFalse(MediaLinks.valid(MediaLinkBody("webcam", "start")))
        assertFalse(MediaLinks.valid(MediaLinkBody("mic", "pause")))
        assertFalse(MediaLinks.valid(MediaLinkBody("camera", "switch", facing = "side")))
        assertFalse(MediaLinks.valid(MediaLinkBody("mic", "start", ticket = "a b")))
    }

    @Test fun requestOmitsNulls() {
        assertEquals("""{"kind":"mic"}""", encodeJson(PhoneLinkRequest("mic")))
        assertEquals("""{"kind":"listen","ticket":"t1","low":true}""", encodeJson(PhoneLinkRequest("listen", "t1", true)))
        val s = assertNotNull(decodeJsonOrNull<PhoneLinkStream>("""{"stream":"s1","kind":"mic","rate":16000,"channels":1,"mic":"CABLE Input"}"""))
        assertEquals("CABLE Input", s.mic)
        val caps = assertNotNull(decodeJsonOrNull<PhoneLinkCaps>("""{"cable":"","loopback":true,"speakers":true,"perms":{"mic":"ask","listen":"allow","media":"deny"},"active":["listen"]}"""))
        assertEquals("ask", caps.perms["mic"])
        assertEquals(listOf("listen"), caps.active)
    }

    @Test fun webcamFieldsAndPermission() {
        assertEquals("""{"kind":"camera","webcam":true}""", encodeJson(PhoneLinkRequest("camera", webcam = true)), "no ticket: the phone's own start")
        assertEquals("""{"kind":"camera","ticket":"t1"}""", encodeJson(PhoneLinkRequest("camera", "t1")))
        assertEquals("mic", MediaLinks.permOf(MediaLinks.CAMERA), "the PC checks a phone-started camera against mic")

        val ready = assertNotNull(decodeJsonOrNull<PhoneLinkCaps>("""{"cable":"","webcam":{"supported":true,"ready":true,"name":"OBS Virtual Camera"}}""")).webcam
        assertTrue(ready.supported && ready.ready)
        assertEquals("OBS Virtual Camera", ready.name)
        assertNull(ready.hint)
        val missing = assertNotNull(decodeJsonOrNull<PhoneLinkCaps>("""{"webcam":{"supported":true,"ready":false,"name":"OBS Virtual Camera","hint":"Install OBS Studio"}}""")).webcam
        assertTrue(missing.supported)
        assertFalse(missing.ready)
        assertEquals("Install OBS Studio", missing.hint)
        assertFalse(assertNotNull(decodeJsonOrNull<PhoneLinkCaps>("""{"cable":"CABLE Input"}""")).webcam.supported, "an older PC doesn't say: not supported")

        assertEquals("OBS Virtual Camera", decodeJsonOrNull<PhoneLinkStream>("""{"stream":"s1","kind":"camera","rate":0,"channels":0,"webcam":"OBS Virtual Camera"}""")?.webcam)
        assertNull(decodeJsonOrNull<PhoneLinkStream>("""{"stream":"s1","kind":"camera","rate":0,"channels":0}""")?.webcam)
        val b = assertNotNull(decodeJsonOrNull<MediaLinkBody>("""{"kind":"camera","op":"start","ticket":"t1","webcam":true}"""))
        assertTrue(MediaLinks.valid(b))
        assertEquals(true, b.webcam)
        assertNull(decodeJsonOrNull<MediaLinkBody>("""{"kind":"camera","op":"start","ticket":"t1"}""")?.webcam)

        assertEquals("Pick “OBS Virtual Camera” as the camera in your call app", MediaLinks.webcamPick("OBS Virtual Camera"))
        assertEquals(MediaLinks.webcamPick(MediaLinks.WEBCAM_NAME), MediaLinks.webcamPick(""))
    }

    @Test fun formats() {
        assertEquals(MediaLinks.Format(16000, 1), MediaLinks.format("mic"))
        assertEquals(MediaLinks.Format(48000, 2), MediaLinks.format("speakers"))
        assertEquals(MediaLinks.Format(48000, 2), MediaLinks.format("listen"))
        assertEquals(MediaLinks.Format(24000, 1), MediaLinks.format("listen", low = true))
        assertNull(MediaLinks.format("camera"))
        assertEquals(640, MediaLinks.MIC_FORMAT.bytes(20))
        assertEquals(1920, MediaLinks.LISTEN_FORMAT.bytes(10))
        assertEquals(100, MediaLinks.LISTEN_FORMAT.ms(19200))
        assertEquals("audio/L16; rate=16000; channels=1", MediaLinks.MIC_FORMAT.contentType)
        assertEquals(MediaLinks.Format(24000, 1), MediaLinks.parseContentType("audio/L16; rate=24000; channels=1"))
        assertEquals(MediaLinks.Format(48000, 2), MediaLinks.parseContentType("Audio/l16;rate=48000;channels=2"))
        assertNull(MediaLinks.parseContentType("application/octet-stream"))
        assertNull(MediaLinks.parseContentType("audio/L16; channels=2"))
        assertNull(MediaLinks.parseContentType("audio/L16; rate=48000; channels=6"))
        assertNull(MediaLinks.parseContentType(null))
    }

    @Test fun bluetoothCarriesMicAndLowDataListeningOnly() {
        val bt = Transport.BLUETOOTH
        assertNull(MediaLinks.refusal("mic", false, bt))
        assertNull(MediaLinks.refusal("listen", true, bt))
        assertEquals(MediaLinks.NEEDS_DIRECT, MediaLinks.refusal("listen", false, bt))
        assertEquals(MediaLinks.NEEDS_DIRECT, MediaLinks.refusal("camera", false, bt))
        assertEquals(MediaLinks.NEEDS_DIRECT, MediaLinks.refusal("speakers", false, bt))
        for (t in listOf(Transport.TAILSCALE, Transport.LAN)) for (k in MediaLinks.KINDS) assertNull(MediaLinks.refusal(k, false, t))
    }

    @Test fun startPolicy() {
        assertEquals(MediaLinks.Start.NOW, MediaLinks.startPolicy("listen", alwaysAllowed = false, appInFront = false))
        assertEquals(MediaLinks.Start.PROJECTION, MediaLinks.startPolicy("speakers", alwaysAllowed = true, appInFront = true))
        assertEquals(MediaLinks.Start.CONFIRM, MediaLinks.startPolicy("mic", alwaysAllowed = false, appInFront = true))
        assertEquals(MediaLinks.Start.CONFIRM, MediaLinks.startPolicy("mic", alwaysAllowed = true, appInFront = false), "Android needs the foreground")
        assertEquals(MediaLinks.Start.NOW, MediaLinks.startPolicy("camera", alwaysAllowed = true, appInFront = true))
        assertEquals("pc:1|mic", MediaLinks.allowKey("pc:1", "mic"))
        assertEquals("pc:1" to "mic", MediaLinks.allowKeyParts("pc:1|mic"))
        assertNull(MediaLinks.allowKeyParts("nope"))
        assertEquals("/api/phone/link/mic?stream=a%2Fb%20c", MediaLinks.streamPath("mic", "a/b c"))
    }

    @Test fun allowFromLockScreenNeedsUnlock() {
        for (k in listOf("mic", "camera", "speakers")) {
            assertTrue(MediaLinks.unlockFirst(k, locked = true), k)
            assertFalse(MediaLinks.unlockFirst(k, locked = false), k)
        }
        assertFalse(MediaLinks.unlockFirst("listen", locked = true), "listening only plays sound")
    }

    // --- jitter buffer ---

    private class Clock(var t: Long = 0) : () -> Long { override fun invoke() = t }

    private fun pcm(f: MediaLinks.Format, ms: Int, value: Byte = 1) = ByteArray(f.bytes(ms)) { value }

    @Test fun jitterPrimesToTargetThenPlays() {
        val f = MediaLinks.LISTEN_FORMAT
        val jb = JitterBuffer(f, now = Clock())
        val out = ByteArray(f.bytes(10))
        jb.write(pcm(f, 90))
        assertEquals(0, jb.read(out), "still priming at 90 ms")
        assertTrue(out.all { it == 0.toByte() })
        jb.write(pcm(f, 10))
        assertEquals(out.size, jb.read(out))
        assertTrue(out.all { it == 1.toByte() })
        assertEquals(90, jb.bufferedMs)
    }

    @Test fun jitterUnderrunPlaysSilenceAndReprimes() {
        val f = MediaLinks.LISTEN_LOW_FORMAT
        val jb = JitterBuffer(f, now = Clock())
        jb.write(pcm(f, 100))
        val out = ByteArray(f.bytes(10))
        repeat(10) { assertEquals(out.size, jb.read(out)) }
        jb.write(pcm(f, 5))
        assertEquals(f.bytes(5), jb.read(out), "half real, half silence")
        assertTrue(out.copyOfRange(f.bytes(5), out.size).all { it == 0.toByte() })
        assertEquals(1, jb.underruns)
        assertTrue(jb.isPriming)
        jb.write(pcm(f, 50))
        assertEquals(0, jb.read(out), "re-primes to 100 ms")
    }

    @Test fun jitterDropsWhatIsMoreThan250msBehind() {
        val f = MediaLinks.LISTEN_FORMAT
        val jb = JitterBuffer(f, now = Clock())
        jb.write(pcm(f, 240))
        assertEquals(240, jb.bufferedMs)
        jb.write(pcm(f, 20, value = 7))
        assertEquals(100, jb.bufferedMs, "back to the target")
        assertEquals(f.bytes(160).toLong(), jb.droppedBytes)
        // The newest audio is what is left.
        val out = ByteArray(f.bytes(100))
        jb.read(out)
        assertTrue(out.copyOfRange(out.size - f.bytes(20), out.size).all { it == 7.toByte() })
    }

    @Test fun jitterCorrectsDriftAboveMax() {
        val f = MediaLinks.LISTEN_FORMAT
        val clock = Clock()
        val jb = JitterBuffer(f, now = clock)
        val out = ByteArray(f.bytes(10))
        jb.write(pcm(f, 100)); jb.read(out)
        jb.write(pcm(f, 40)) // 130 ms: above max
        assertEquals(130, jb.bufferedMs)
        clock.t = 1000
        jb.write(pcm(f, 0))
        assertEquals(130, jb.bufferedMs, "not yet")
        clock.t = 2100
        jb.write(ByteArray(f.frameBytes))
        assertEquals(100, jb.bufferedMs)
    }

    @Test fun jitterKeepsWholeFramesWithSplitWrites() {
        val f = MediaLinks.LISTEN_FORMAT // 4-byte frames
        val jb = JitterBuffer(f, now = Clock())
        val data = ByteArray(f.bytes(120)) { (it % 4).toByte() }
        var i = 0
        while (i < data.size) { val n = minOf(7, data.size - i); jb.write(data, i, n); i += n }
        val out = ByteArray(f.bytes(10))
        jb.read(out)
        for (k in out.indices) assertEquals((k % 4).toByte(), out[k])
    }

    @Test fun jitterSurvivesWrapAround() {
        val f = MediaLinks.LISTEN_LOW_FORMAT
        val jb = JitterBuffer(f, now = Clock())
        val out = ByteArray(f.bytes(10))
        var v: Byte = 0
        var expect: Byte = 0
        repeat(10) { jb.write(pcm(f, 10, v++)) }
        repeat(500) {
            jb.write(pcm(f, 10, v++))
            jb.read(out)
            assertTrue(out.all { it == expect }, "chunk $it")
            expect++
        }
        assertEquals(0, jb.underruns)
    }

    // --- camera records ---

    @Test fun cameraRecordsParseWithTheViewersParser() {
        val cfg = CameraConfig("avc1.42e01f", 1280, 720, encoder = "c2.android.avc.encoder", hw = false, facing = "front", rotation = 270, torchAvailable = false)
        val au = byteArrayOf(0, 0, 0, 1, 0x65, 1, 2, 3)
        val stream = CameraStream.config(cfg) + assertNotNull(CameraStream.frame(true, 0x1_0000_0005L, au)) + CameraStream.KEEP_ALIVE
        val recs = mutableListOf<VideoRecord>()
        VideoParser { recs += it }.feed(stream)
        assertEquals(3, recs.size)
        val c = assertIs<VideoRecord.Config>(recs[0]).config
        assertEquals(1280, c.w)
        assertEquals("c2.android.avc.encoder", c.encoder)
        val json = encodeJson(cfg)
        assertTrue("\"facing\":\"front\"" in json && "\"rotation\":270" in json && "\"torchAvailable\":false" in json && "\"torch\":false" in json)
        val fr = assertIs<VideoRecord.Frame>(recs[1])
        assertTrue(fr.key)
        assertEquals(5L, fr.captureMs, "u32 wraps")
        assertContentEquals(au, fr.bytes.copyOfRange(fr.offset, fr.bytes.size))
        assertIs<VideoRecord.KeepAlive>(recs[2])
        assertNull(CameraStream.frame(false, 0, ByteArray(CameraStream.MAX_RECORD)), "over 4 MB")
    }

    @Test fun parameterSetsBeforeEveryKeyFrame() {
        val sps = byteArrayOf(0, 0, 0, 1, 0x67, 0x42, 0xE0.toByte(), 0x1F, 0x55)
        val pps = byteArrayOf(0, 0, 0, 1, 0x68, 0x11)
        val idr = byteArrayOf(0, 0, 0, 1, 0x65, 9, 9)
        assertContentEquals(sps + pps + idr, AnnexB.withParameterSets(idr, sps, pps))
        assertContentEquals(sps + pps + idr, AnnexB.withParameterSets(sps + pps + idr, sps, pps), "not twice")
        assertContentEquals(idr, AnnexB.withParameterSets(idr, null, pps))
        assertEquals(listOf(7, 8, 5), AnnexB.types(sps + pps + idr))
        assertEquals("avc1.42e01f", AnnexB.codecString(sps))
        assertEquals("avc1.42e01f", AnnexB.codecString(sps.copyOfRange(4, sps.size)))
        assertNull(AnnexB.codecString(pps))
    }

    @Test fun rotationAndSnap() {
        assertEquals(90, CameraStream.rotation(90, 0, front = false))
        assertEquals(180, CameraStream.rotation(90, 90, front = false))
        assertEquals(270, CameraStream.rotation(270, 0, front = true))
        assertEquals(180, CameraStream.rotation(270, 90, front = true))
        assertEquals(0, CameraStream.rotation(90, 270, front = false))
        assertEquals(0, CameraStream.snap(30, 0))
        assertEquals(0, CameraStream.snap(55, 0), "hysteresis")
        assertEquals(90, CameraStream.snap(70, 0))
        assertEquals(270, CameraStream.snap(290, 0))
        assertEquals(90, CameraStream.snap(-1, 90), "flat keeps the last")
        assertEquals(0, CameraStream.snap(350, 270))
    }

    @Test fun pickSize() {
        val sizes = listOf(3840 to 2160, 1920 to 1080, 1440 to 1080, 1280 to 720, 1280 to 960, 640 to 480, 1279 to 720)
        assertEquals(1280 to 720, CameraStream.pickSize(sizes))
        assertEquals(1920 to 1080, CameraStream.pickSize(sizes, 1920, 1080))
        assertEquals(640 to 480, CameraStream.pickSize(listOf(640 to 480, 4000 to 3000)))
        assertNull(CameraStream.pickSize(listOf(4000 to 3000)))
    }

    @Test fun outQueueSkipsToTheNextKeyFrame() {
        val q = VideoOutQueue(maxBytes = 100)
        val cfg = byteArrayOf(1)
        assertFalse(q.offerFrame(ByteArray(10), key = false), "nothing before the first key frame")
        q.offerConfig(cfg)
        assertTrue(q.takeNeedKey())
        assertFalse(q.offerFrame(ByteArray(10), key = false), "a config waits for its key frame")
        assertTrue(q.offerFrame(ByteArray(40), key = true))
        assertTrue(q.offerFrame(ByteArray(40), key = false))
        assertFalse(q.offerFrame(ByteArray(40), key = false), "over the cap: queued frames go")
        assertTrue(q.takeNeedKey())
        assertContentEquals(cfg, q.poll(0), "configs stay")
        assertNull(q.poll(0))
        assertFalse(q.offerFrame(ByteArray(10), key = false))
        assertTrue(q.offerFrame(ByteArray(10), key = true))
        assertEquals(10, q.poll(0)?.size)
        assertNull(q.poll(20), "timeout → keep-alive")
        q.close()
        assertFalse(q.offerFrame(ByteArray(1), true))
    }

    // --- screenshots ---

    @Test fun screenshotDedupe() {
        val d = ScreenshotDedupe()
        val now = 1_000_000L
        val row = ScreenshotDedupe.Row(42, 1000, now - 2000, "Pictures/Screenshots/", "image/png")
        assertFalse(d.accept(row.copy(pending = true), now), "pending: not yet")
        assertFalse(d.accept(row.copy(size = 0), now))
        assertTrue(d.accept(row, now))
        assertFalse(d.accept(row, now + 10), "once")
        assertTrue(d.accept(row.copy(size = 1200), now + 10), "rewritten with another size")
        assertFalse(d.accept(row.copy(id = 43, addedMs = now - 61_000), now), "older than 60 s at first sight")
        assertFalse(d.accept(row.copy(id = 44, path = "DCIM/Camera/"), now))
        assertFalse(d.accept(row.copy(id = 45, mime = "image/gif"), now))
        assertTrue(d.accept(row.copy(id = 46, path = "/storage/emulated/0/DCIM/Screenshots/Screenshot_1.jpg", mime = "image/jpeg"), now))
        assertFalse(ScreenshotDedupe.isScreenshot("/storage/emulated/0/Pictures/Screenshots.png"))
        assertTrue(ScreenshotDedupe.isScreenshot("Pictures/screenshots/"))
    }

    // --- HTTP: the streamed upload ---

    @Test fun micUploadIsChunkedPcm() = runBlocking {
        val server = ServerSocket(0, 5, java.net.InetAddress.getLoopbackAddress())
        var head = ""
        val body = ByteArrayOutputStream()
        val t = thread(isDaemon = true) {
            server.accept().use { s ->
                val input = s.getInputStream()
                head = readHead(input)
                readChunked(input, body)
                val ok = """{"ok":true}"""
                s.getOutputStream().write("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: ${ok.length}\r\nConnection: close\r\n\r\n$ok".encodeToByteArray())
            }
        }
        val api = OrbitApi("127.0.0.1", server.localPort, "tok", 2000, { it.isLoopbackAddress })
        val chunk = ByteArray(MediaLinks.MIC_FORMAT.bytes(20)) { it.toByte() }
        val r = api.phoneLinkSend("mic", "s 1", MediaLinks.MIC_FORMAT.contentType) { out -> repeat(5) { out.write(chunk); out.flush() } }
        t.join(2000)
        server.close()
        assertIs<ApiResult.Ok<Unit>>(r)
        assertTrue(head.startsWith("POST /api/phone/link/mic?stream=s%201 "), head)
        assertTrue(head.contains("audio/L16; rate=16000; channels=1"), head)
        assertTrue(head.lowercase().contains("transfer-encoding: chunked"), head)
        assertEquals(5 * chunk.size, body.size())
    }

    private fun readHead(input: InputStream): String {
        val sb = StringBuilder()
        while (!sb.endsWith("\r\n\r\n")) { val b = input.read(); if (b < 0) break; sb.append(b.toChar()) }
        return sb.toString()
    }

    private fun readChunked(input: InputStream, out: ByteArrayOutputStream) {
        while (true) {
            val line = StringBuilder()
            while (!line.endsWith("\r\n")) line.append(input.read().toChar())
            val n = line.trim().toString().toInt(16)
            if (n == 0) { input.read(); input.read(); return }
            val buf = ByteArray(n)
            var got = 0
            while (got < n) got += input.read(buf, got, n - got)
            out.write(buf)
            input.read(); input.read()
        }
    }
}
