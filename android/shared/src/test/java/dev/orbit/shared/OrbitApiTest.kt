// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import java.net.ServerSocket
import kotlin.concurrent.thread
import kotlin.test.AfterTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertTrue

/** Minimal in-process HTTP/1.1 server on loopback (the JDK httpserver is not on the Android test classpath). */
class OrbitApiTest {
    private data class Req(val method: String, val path: String, val headers: Map<String, String>, val body: String)

    private val server = ServerSocket(0, 50, java.net.InetAddress.getLoopbackAddress())
    private val requests = mutableListOf<Req>()
    private var handler: (Req) -> Pair<Int, String> = { 404 to """{"error":"not found"}""" }
    /** Extra raw response header lines ("Name: value\r\n"). */
    private var extraHeaders = ""
    /** The next this-many requests are read in full, then the connection is closed without an answer. */
    @Volatile private var drops = 0

    private val serving = thread(isDaemon = true) {
        while (!server.isClosed) {
            val s = runCatching { server.accept() }.getOrNull() ?: break
            s.use { sock ->
                val input = sock.getInputStream().bufferedReader()
                val (method, path) = input.readLine().split(' ')
                val headers = generateSequence { input.readLine()?.takeIf { it.isNotEmpty() } }
                    .associate { it.substringBefore(':').lowercase() to it.substringAfter(':').trim() }
                val len = headers["content-length"]?.toInt() ?: 0
                val body = CharArray(len).also { var n = 0; while (n < len) n += input.read(it, n, len - n) }.concatToString()
                val req = Req(method, path, headers, body)
                synchronized(requests) { requests += req }
                if (drops > 0) { drops--; return@use }
                val (code, resp) = handler(req)
                val bytes = resp.encodeToByteArray()
                sock.getOutputStream().apply {
                    write("HTTP/1.1 $code X\r\nContent-Type: application/json\r\nContent-Length: ${bytes.size}\r\n${extraHeaders}Connection: close\r\n\r\n".encodeToByteArray())
                    write(bytes); flush()
                }
            }
        }
    }

    @AfterTest fun close() = server.close()

    private val loopback: (java.net.InetAddress) -> Boolean = { it.isLoopbackAddress }
    private fun api(token: String? = "tok_123") = OrbitApi("127.0.0.1", server.localPort, token, 2000, loopback)

    // PROTOCOL 43: a resumable upload names its offset; a download from a byte on asks with Range and reads where
    // the answer starts.
    @Test fun resumableUploadAndRangeDownload() = runBlocking {
        handler = { r ->
            when {
                r.method == "POST" && r.path == "/api/uploads" -> 200 to """{"uploadId":"0123456789abcdef","offset":0,"size":10}"""
                r.method == "PUT" -> 200 to """{"uploadId":"0123456789abcdef","offset":10,"size":10}"""
                r.path.endsWith("/done") -> 200 to """{"fileId":"aaaaaaaaaaaaaaaa","name":"a.bin","size":10,"sha256":"${"b".repeat(64)}"}"""
                else -> 206 to "56789"
            }
        }
        val up = api().createUpload("a.bin", 10)
        assertIs<ApiResult.Ok<UploadSession>>(up)
        val put = api().putUpload("0123456789abcdef", 4, 6, "456789xxxx".byteInputStream())
        assertIs<ApiResult.Ok<UploadSession>>(put)
        assertEquals(10L, put.value.offset)
        val done = api().finishUpload("0123456789abcdef", "c".repeat(64))
        assertIs<ApiResult.Ok<FileUpload>>(done)
        assertEquals("b".repeat(64), done.value.sha256)
        extraHeaders = "Content-Range: bytes 5-9/10\r\nX-Orbit-SHA256: ${"d".repeat(64)}\r\n"
        val got = api().downloadFileFrom("aaaaaaaaaaaaaaaa", 5) { input, meta -> Triple(meta.start, meta.sha256, input.readBytes().decodeToString()) }
        assertIs<ApiResult.Ok<Triple<Long, String?, String>>>(got)
        assertEquals(Triple(5L, "d".repeat(64), "56789"), got.value)
        val reqs = synchronized(requests) { requests.toList() }
        assertEquals("""{"name":"a.bin","size":10}""", reqs[0].body)
        assertEquals("/api/uploads/0123456789abcdef?offset=4", reqs[1].path)
        assertEquals("456789", reqs[1].body) // exactly the length asked for, never more
        assertEquals("""{"sha256":"${"c".repeat(64)}"}""", reqs[2].body)
        assertEquals("bytes=5-", reqs[3].headers["range"])
    }

    @Test fun setsUpTheCrm() = runBlocking {
        handler = { 200 to """{"created":["CRM/People/_database.json"],"kept":["CRM/People/People.base"]}""" }
        val r = assertIs<ApiResult.Ok<VaultCrmSetup>>(api().vaultCrmSetup())
        assertEquals(VaultCrmSetup(listOf("CRM/People/_database.json"), listOf("CRM/People/People.base")), r.value)
        assertEquals("POST /api/vault/crm/setup", requests.single().let { "${it.method} ${it.path}" })
        // An older Orbithread doesn't know it.
        handler = { 404 to """{"error":"not found"}""" }
        assertEquals(404, assertIs<ApiResult.Err>(api().vaultCrmSetup()).code)
    }

    // PROTOCOL 42: clearing the agent inbox, and one message at a time on a PC without that route.
    @Test fun deletesAgentMessages() = runBlocking {
        handler = { r -> if (r.path == "/api/agent/messages") 405 to "" else 200 to """{"ok":true}""" }
        val all = api().agentDeleteAll()
        assertIs<ApiResult.Err>(all)
        assertTrue(AgentMsgs.noDeleteAll(all.code))
        assertIs<ApiResult.Ok<Unit>>(api().agentDelete("a/1"))
        assertEquals(listOf("DELETE" to "/api/agent/messages", "DELETE" to "/api/agent/messages/a%2F1"), requests.map { it.method to it.path })
    }

    // Live calls: the routes, the long poll's question, and a line that is safe to send twice.
    @Test fun liveCallRoutes() = runBlocking {
        handler = { r ->
            when {
                r.path.endsWith("/lines") -> 200 to """{"ok":true,"seq":3}"""
                r.path.endsWith("/speech") -> 422 to """{"error":"nothing heard"}"""
                r.path == "/api/agent/live" -> 200 to """{"call":{"id":"c/1","rev":2}}"""
                else -> 200 to """{"id":"c/1","state":"live","rev":5,"voiceBy":"p"}"""
            }
        }
        assertEquals("c/1", (api().liveCalls() as ApiResult.Ok).value.call?.id)
        assertEquals(5, (api().liveCall("c/1", 4, 99) as ApiResult.Ok).value.rev)
        assertEquals("p", (api().liveJoin("c/1", "voice") as ApiResult.Ok).value.voiceBy)
        assertIs<ApiResult.Ok<LiveCallView>>(api().liveMode("c/1", "text", "dnd"))
        assertIs<ApiResult.Ok<LiveCallView>>(api().liveEnd("c/1"))
        drops = 1 // the answer is lost: the same line goes again
        assertEquals(3, (api().liveLine("c/1", LiveLineRequest("x1", "hi", spoken = true)) as ApiResult.Ok).value.seq)
        assertEquals(422, (api().liveSpeech("c/1", ByteArray(4)) as ApiResult.Err).code)
        assertEquals(listOf("GET /api/agent/live", "GET /api/agent/live/c%2F1?rev=4&wait=25", "POST /api/agent/live/c%2F1/join", "POST /api/agent/live/c%2F1/mode",
            "POST /api/agent/live/c%2F1/end", "POST /api/agent/live/c%2F1/lines", "POST /api/agent/live/c%2F1/lines", "POST /api/agent/live/c%2F1/speech"),
            requests.map { "${it.method} ${it.path}" })
        assertEquals("""{"mode":"voice"}""", requests[2].body)
        assertEquals("""{"mode":"text","why":"dnd"}""", requests[3].body)
        assertEquals("""{"cid":"x1","text":"hi","spoken":true,"interrupted":false}""", requests[5].body)
        assertEquals(requests[5].body, requests[6].body)
    }

    @Test fun pingIsUnauthenticated() = runBlocking {
        handler = { 200 to """{"app":"orbit","proto":1,"id":"a1","name":"Desk PC","kind":"pc","os":"windows","version":"1.0.0"}""" }
        val r = api().ping()
        assertIs<ApiResult.Ok<Ping>>(r)
        assertEquals("Desk PC", r.value.name)
        assertTrue(r.latencyMs >= 0)
        assertEquals(null, requests.single().headers["authorization"])
    }

    // PROTOCOL 20.1: over the home network / Bluetooth a tokenless ping answers only app, proto and id; it still
    // counts as an Orbit (agents from 4.9 on).
    @Test fun minimalPingIsOrbit() = runBlocking {
        handler = { 200 to """{"app":"orbit","proto":3,"id":"a1"}""" }
        val r = api(token = null).ping()
        assertIs<ApiResult.Ok<Ping>>(r)
        assertEquals("a1", r.value.id)
        assertEquals("", r.value.name)
    }

    // PROTOCOL 20.2: the warm Bluetooth link's keep-alive authenticates, so the PC keeps the link.
    @Test fun authedPingSendsToken() = runBlocking {
        handler = { 200 to """{"app":"orbit","proto":1,"id":"a1","name":"Desk PC","kind":"pc","os":"windows","version":"1.0.0"}""" }
        assertIs<ApiResult.Ok<Ping>>(api().ping(authed = true))
        assertEquals("Bearer tok_123", requests.single().headers["authorization"])
    }

    // A request that isn't kept alive asks the PC to close the connection, so none stay open (home network limit).
    @Test fun requestsAskToCloseUnlessKeptAlive() = runBlocking {
        handler = { 200 to "{}" }
        api().screenInput(ScreenInput(), "s1")
        api().screenInput(ScreenInput(), "s1", keepAlive = true)
        val asked = requests.map { it.headers["connection"]?.lowercase() }
        assertEquals("close", asked[0])
        assertTrue(asked[1] != "close")
    }

    @Test fun devicesWithQueryAndBearer() = runBlocking {
        handler = { 200 to """{"self":"a1","devices":[{"id":"a1","name":"Desk PC","kind":"pc","source":"self","agent":true,"online":true,"actions":null,"hidden":false,"updatedAt":"2026-11-01T10:00:00Z"}],"time":"2026-11-01T10:00:00Z"}""" }
        val r = api().devices(all = true, refresh = true)
        assertIs<ApiResult.Ok<DevicesResponse>>(r)
        assertEquals("a1", r.value.devices.single().id)
        val req = requests.single()
        assertEquals("/api/devices?all=1&refresh=1", req.path)
        assertEquals("Bearer tok_123", req.headers["authorization"])
    }

    @Test fun actionPostsJson() = runBlocking {
        handler = { 200 to """{"ok":true,"action":"sleep","message":"Going to sleep"}""" }
        val r = api().deviceAction("acc:bt:AA BB", "sleep", 30)
        assertEquals("Going to sleep", r.getOrNull()?.message)
        val req = requests.single()
        assertEquals("POST", req.method)
        assertEquals("/api/devices/acc:bt:AA%20BB/action", req.path)
        assertEquals(ActionRequest("sleep", 30), OrbitJson.decodeFromString<ActionRequest>(req.body))
    }

    @Test fun reportAndWolIgnoreBody() = runBlocking {
        handler = { 200 to """{"ok":true}""" }
        assertIs<ApiResult.Ok<Unit>>(api().report(Report(id = "android-1", name = "Pixel")))
        handler = { 200 to "" }
        assertIs<ApiResult.Ok<Unit>>(api().wol("AA:BB:CC:DD:EE:FF", "192.168.1.255"))
        assertEquals(WolRequest("AA:BB:CC:DD:EE:FF", "192.168.1.255"), OrbitJson.decodeFromString<WolRequest>(requests.last().body))
    }

    @Test fun errors() = runBlocking {
        handler = { 401 to """{"error":"unauthorized"}""" }
        val unauth = api().status()
        assertIs<ApiResult.Err>(unauth); assertEquals(401, unauth.code); assertTrue(unauth.isAuth)
        handler = { 501 to """{"error":"not supported on this machine"}""" }
        assertEquals(ApiResult.Err(501, "not supported on this machine"), api().action("hibernate"))
        handler = { 200 to "garbage" }
        assertIs<ApiResult.Err>(api().status())
        val port = server.localPort
        server.close()
        serving.join(5000) // a thread still in accept() can take one more connection after close()
        assertFalse(serving.isAlive)
        val down = OrbitApi("127.0.0.1", port, null, 1000, loopback).ping()
        assertIs<ApiResult.Err>(down); assertEquals(0, down.code)
    }

    @Test fun aDroppedConnectionRetriesOnlyWhatIsSafeToRepeat() = runBlocking {
        handler = { 200 to """{"ok":true,"action":"dnd","message":"On"}""" }
        drops = 1
        val r = api().deviceAction("p1", ActionRequest("dnd", on = true, actionId = "x1"))
        assertIs<ApiResult.Ok<ActionResult>>(r)
        assertEquals(2, requests.size)
        assertEquals(requests[0].body, requests[1].body) // same actionId: the server runs it once
        drops = 1
        val once = api().deviceAction("p1", ActionRequest("media_next"))
        assertIs<ApiResult.Err>(once)
        assertEquals(OrbitApi.DROPPED, once.message) // human text, never "ECONNRESET" / "103"
        assertEquals(3, requests.size) // no actionId: never sent twice
    }

    @Test fun busyIsRetriedAfterRetryAfter() = runBlocking {
        var n = 0
        handler = { if (n++ == 0) 503 to """{"error":"Busy, try again"}""" else 200 to """{"ok":true,"action":"ring"}""" }
        extraHeaders = "Retry-After: 0\r\n"
        assertIs<ApiResult.Ok<ActionResult>>(api().deviceAction("p1", ActionRequest("ring")))
        assertEquals(2, requests.size) // 503 means "not run": safe to send again even without an actionId
    }

    @Test fun retryRules() {
        val dropped = OrbitApi.Retry.Failure.Dropped
        assertEquals(0L, OrbitApi.Retry.decide(0, dropped, replayable = true, idempotent = true))
        assertEquals(null, OrbitApi.Retry.decide(0, dropped, replayable = true, idempotent = false))
        assertEquals(null, OrbitApi.Retry.decide(1, dropped, replayable = true, idempotent = true))
        assertEquals(null, OrbitApi.Retry.decide(0, dropped, replayable = false, idempotent = true))
        assertEquals(null, OrbitApi.Retry.decide(0, null, replayable = true, idempotent = true))
        assertEquals(1000L, OrbitApi.Retry.decide(0, OrbitApi.Retry.Failure.Busy(1000), replayable = true, idempotent = false))
        assertEquals(200L, OrbitApi.Retry.afterMs("0"))
        assertEquals(2000L, OrbitApi.Retry.afterMs("30"))
        assertEquals(1000L, OrbitApi.Retry.afterMs(null))
        assertTrue(OrbitApi.dropped(java.net.SocketException("Software caused connection abort")))
        assertTrue(OrbitApi.dropped(java.net.SocketException("Connection reset")))
        assertTrue(OrbitApi.dropped(java.io.IOException("unexpected end of stream on http://x")))
        assertTrue(!OrbitApi.dropped(java.net.SocketTimeoutException("timeout")))
        assertTrue(!OrbitApi.dropped(java.net.ConnectException("Connection refused")))
        assertEquals("Network error", OrbitApi.networkMessage(java.io.IOException("weird")))
        assertEquals(OrbitApi.DROPPED, OrbitApi.networkMessage(java.net.SocketException("recvfrom failed: ECONNRESET (Connection reset by peer)")))
    }

    @Test fun aCancelledCallerGetsNoError() = runBlocking {
        handler = { Thread.sleep(500); 200 to """{"ok":true}""" }
        val job = async { api().deviceAction("p1", ActionRequest("dnd", on = true, actionId = "c1")) }
        kotlinx.coroutines.delay(100)
        job.cancel()
        kotlin.test.assertFailsWith<kotlinx.coroutines.CancellationException> { job.await() }
        Unit
    }

    @Test fun baseUrl() {
        assertEquals("http://100.64.100.16:47800", OrbitApi.baseUrl("100.64.100.16", 47800))
        assertEquals("http://[fd7a:115c:a1e0::1]:47800", OrbitApi.baseUrl("fd7a:115c:a1e0::1", 47800))
        assertEquals("http://[fe80::1%25wlan0]:1", OrbitApi.baseUrl("fe80::1%wlan0", 1))
        assertEquals("http://desk.tail0000aa.ts.net:47800", OrbitApi.baseUrl("desk.tail0000aa.ts.net.", 47800))
    }

    @Test fun msgPostsEnvelope() = runBlocking {
        handler = { 200 to """{"ok":true}""" }
        val m = Msgs.create(Msgs.CLIPBOARD, "android-1", "Pixel", Msgs.ALL, ClipboardBody("hi"))
        assertIs<ApiResult.Ok<Unit>>(api().msg(m))
        val req = requests.single()
        assertEquals("POST" to "/api/msg", req.method to req.path)
        val back = OrbitJson.decodeFromString<Msg>(req.body)
        assertEquals(m.id, back.id)
        assertEquals("hi", back.bodyAs<ClipboardBody>()?.text)
    }

    @Test fun inboxLongPollQuery() = runBlocking {
        handler = { 200 to """{"msgs":[{"id":"1a2b3c4d5e6f7081","type":"ring","from":"a1","fromName":"Desk PC","to":"android-1","time":"2026-11-01T10:00:00Z","body":{},"origin":"local"}]}""" }
        val r = api().inbox(25)
        assertIs<ApiResult.Ok<InboxResponse>>(r)
        assertEquals("ring", r.value.msgs.single().type)
        assertTrue(r.value.msgs.single().isLocalOrigin)
        assertEquals("/api/inbox?wait=25", requests.single().path)
    }

    @Test fun inboxCarriesPresence() = runBlocking {
        handler = { 200 to """{"msgs":[]}""" }
        api().inbox(25, InboxPresence(wifiDbm = -52, ap = "aa:bb:cc:dd:ee:ff", screenOn = true))
        assertEquals("/api/inbox?wait=25&wifi=-52&ap=aa:bb:cc:dd:ee:ff&screen=1", java.net.URLDecoder.decode(requests.single().path, "UTF-8"))
        api().inbox(25, InboxPresence(wifiDbm = null, ap = null, screenOn = false))
        assertEquals("/api/inbox?wait=25&screen=0", requests.last().path)
    }

    @Test fun refusesHostsOutsideTheTailnet() = runBlocking {
        handler = { 200 to """{"app":"orbit","proto":1,"id":"a1","name":"Desk PC"}""" }
        val r = OrbitApi("127.0.0.1", server.localPort, "t", 1000).ping() // default guard: tailnet only
        assertIs<ApiResult.Err>(r)
        assertEquals(0, r.code)
        assertTrue(requests.isEmpty())
    }

    @Test fun oversizedReplyIsRejected() = runBlocking {
        handler = { 200 to "{\"self\":\"a1\",\"devices\":[],\"pad\":\"" + "x".repeat(OrbitApi.MAX_BODY) + "\"}" }
        assertIs<ApiResult.Err>(api().devices())
        Unit
    }

    @Test fun pairPostsCodeWithoutAuth() = runBlocking {
        handler = { 200 to """{"token":"T0K","agentId":"a1","agentName":"Desk PC"}""" }
        val r = api().pair(PairRequest("ABCDEFGH", "android-1", "Pixel", "phone", "android"))
        assertIs<ApiResult.Ok<PairResponse>>(r)
        assertEquals("T0K", r.value.token)
        val req = requests.single()
        assertEquals("POST" to "/api/pair", req.method to req.path)
        assertEquals(null, req.headers["authorization"])
        assertEquals("ABCDEFGH", OrbitJson.decodeFromString<PairRequest>(req.body).code)
    }

    @Test fun screenSessionThenStreamPath() = runBlocking {
        handler = { 200 to """{"session":"s 1"}""" }
        val r = api().screenSession(0, control = true)
        assertEquals("s 1", r.getOrNull()?.session)
        assertEquals(ScreenSessionRequest(0, true), OrbitJson.decodeFromString<ScreenSessionRequest>(requests.single().body))
        assertTrue(Screen.streamPath(1, Screen.QUALITIES.first(), "s 1").endsWith("&session=s%201"))
    }

    // PROTOCOL 48.4: 401 with a challenge comes back as Ok with it; the proof goes as base64; 403's tries left are told.
    @Test fun screenAdminPassword() = runBlocking {
        handler = { 401 to """{"error":"Admin password needed","challenge":{"salt":"AAECAwQFBgcICQoLDA0ODw==","iter":1000,"nonce":"AAE="}}""" }
        val ch = api().screenAdmin("s1", on = true).getOrNull()
        assertEquals(AdminChallenge("AAECAwQFBgcICQoLDA0ODw==", 1000, "AAE="), ch?.challenge)
        assertEquals(false, ch?.admin)
        assertEquals(ScreenAdminRequest(true), OrbitJson.decodeFromString<ScreenAdminRequest>(requests.last().body))
        handler = { 403 to """{"error":"Wrong admin password","triesLeft":4}""" }
        assertEquals(ApiResult.Err(403, "Wrong admin password. 4 tries left"), api().screenAdmin("s1", on = true, proof = byteArrayOf(1, 2)))
        assertEquals("AQI=", OrbitJson.decodeFromString<ScreenAdminRequest>(requests.last().body).proof)
        handler = { 429 to """{"error":"Too many wrong tries. Try again in 5 minutes"}""" }
        assertEquals(ApiResult.Err(429, "Too many wrong tries. Try again in 5 minutes"), api().screenAdmin("s1", on = true))
        handler = { 401 to """{"error":"unauthorized"}""" } // not paired: still an error
        assertEquals(401, (api().screenAdmin("s1", on = true) as ApiResult.Err).code)
        handler = { 200 to """{"admin":true}""" }
        assertEquals(true, api().screenAdmin("s1", on = true, proof = byteArrayOf(1)).getOrNull()?.admin)
    }

    @Test fun uploadStreamsBodyWithName() = runBlocking {
        handler = { 200 to """{"fileId":"00112233aabbccdd","name":"a b.txt","size":5}""" }
        var progress = 0L
        val r = api().uploadFile("a b.txt", 5, "hello".byteInputStream()) { progress = it }
        assertIs<ApiResult.Ok<FileUpload>>(r)
        assertEquals("00112233aabbccdd", r.value.fileId)
        val req = requests.single()
        assertEquals("hello", req.body)
        assertEquals("a%20b.txt", req.headers["x-orbit-name"])
        assertEquals(5L, progress)
    }

    @Test fun downloadReadsNameFromDisposition() = runBlocking {
        handler = { 200 to "BYTES" }
        extraHeaders = "Content-Disposition: attachment; filename*=UTF-8''r%C3%A9sum%C3%A9.pdf\r\n"
        val r = api().downloadFile("00112233aabbccdd") { input, meta -> meta to input.readBytes().decodeToString() }
        assertIs<ApiResult.Ok<Pair<OrbitApi.DownloadMeta, String>>>(r)
        assertEquals("résumé.pdf", r.value.first.name)
        assertEquals(5L, r.value.first.size)
        assertEquals("BYTES", r.value.second)
    }

    @Test fun closedProxyLinkSendsNothing() = runBlocking {
        handler = { 200 to """{"self":"a1","devices":[],"time":"2026-11-01T10:00:00Z"}""" }
        var closed = false
        val link = Bt.proxyLink("s3cret") { closed }
        val viaProxy = OrbitApi("127.0.0.1", server.localPort, "tok_123", 2000, loopback, link)
        assertIs<ApiResult.Ok<*>>(viaProxy.devices())
        assertEquals("s3cret", requests.single().headers[Bt.PROXY_HEADER.lowercase()])
        closed = true
        val r = viaProxy.devices()
        assertIs<ApiResult.Err>(r)
        assertTrue(r.unreachable)
        assertEquals(1, requests.size) // nothing (and no bearer token) went to the port after close
    }
}

class OrbitApiConnectFailureTest {
    private val eperm = java.net.SocketException("Binding socket to network 133 failed: EPERM (Operation not permitted)")

    @org.junit.Test
    fun bindRefusedIsAConnectFailureNotADrop() {
        kotlin.test.assertTrue(OrbitApi.isConnectFailure(eperm))
        kotlin.test.assertFalse(OrbitApi.dropped(eperm))
        kotlin.test.assertTrue(OrbitApi.bindRefused(java.io.IOException("x", java.io.IOException("ENONET (Machine is not on the network)"))))
        kotlin.test.assertEquals("This network is blocked for Orbithread (a VPN that can't be bypassed)", OrbitApi.connectMessage(eperm))
    }

    @org.junit.Test
    fun realDropsStayDrops() {
        val reset = java.net.SocketException("Connection reset")
        kotlin.test.assertFalse(OrbitApi.isConnectFailure(reset))
        kotlin.test.assertTrue(OrbitApi.dropped(reset))
        kotlin.test.assertEquals("Unreachable", OrbitApi.connectMessage(reset)) // before anything was sent
    }

    @org.junit.Test
    fun onlyAnswersAreRemembered() {
        kotlin.test.assertTrue(WarmLink.answered(ApiResult.Ok(Unit, 1)))
        kotlin.test.assertTrue(WarmLink.answered(ApiResult.Err(403, "Forbidden")))
        kotlin.test.assertFalse(WarmLink.answered(ApiResult.Err(0, OrbitApi.DROPPED)))
        kotlin.test.assertFalse(WarmLink.answered(ApiResult.Err(0, "Unreachable", true)))
    }
}
