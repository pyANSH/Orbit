// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.job
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.serializer
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.ConnectException
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.NoRouteToHostException
import java.net.SocketTimeoutException
import java.net.URL
import java.net.URLEncoder
import java.net.PortUnreachableException
import java.net.URLConnection
import java.net.UnknownHostException
import java.security.GeneralSecurityException
import java.security.cert.CertificateException
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLException
import javax.net.ssl.SSLHandshakeException
import javax.net.ssl.SSLPeerUnverifiedException
import javax.net.ssl.SSLSocketFactory

/** Outcome of one HTTP call. [Err.code] is the HTTP status, or 0 for network errors (unreachable, timeout…). */
sealed interface ApiResult<out T> {
    data class Ok<T>(val value: T, val latencyMs: Int) : ApiResult<T>
    /** [unreachable]: the connection itself failed (nothing was sent), so another transport may be tried. */
    data class Err(val code: Int, val message: String, val unreachable: Boolean = false) : ApiResult<Nothing> {
        val isNetwork: Boolean get() = code == 0
        val isAuth: Boolean get() = code == 401
    }

    fun getOrNull(): T? = (this as? Ok)?.value
}

/**
 * How [OrbitApi] reaches an agent besides the address check (PROTOCOL 20). [pin]: HTTPS (TLS 1.3) accepting only
 * the certificate with this pin ([Pin]), host name not checked. [connectTimeoutMs]: per-step connect timeout (null =
 * the client's timeout). [keepAlive]: finished connections go back to the pool (Bluetooth: one RFCOMM link serves
 * many requests). [open]: opens the URL on a specific network (the Tailscale VPN network, or the Wi-Fi network
 * around a VPN); [lookup] resolves host names on that same network. [headers] go on every request (the Bluetooth
 * proxy's secret, PROTOCOL 20.2).
 */
class Link(
    val pin: String? = null,
    val connectTimeoutMs: Int? = null,
    val keepAlive: Boolean = false,
    val open: ((URL) -> URLConnection)? = null,
    val lookup: ((String) -> Array<InetAddress>)? = null,
    val headers: Map<String, String> = emptyMap(),
)

/**
 * Client for one paired agent (PROTOCOL 4, 19, 20). [host] may be IPv4, IPv6 (bracketed automatically) or a
 * MagicDNS name; before every request it is resolved and **every** address must pass [allow] (default: inside the
 * tailnet, [Tailnet.isTailnet]; home network: [Lan.isPrivate]; Bluetooth proxy: loopback); the request then goes to
 * that literal address. [token] = this device's token for the agent. Response bodies are read with a hard cap
 * ([MAX_BODY], inbox [MAX_INBOX]).
 */
class OrbitApi(
    val host: String,
    val port: Int = DEFAULT_PORT,
    private val token: String? = null,
    private val timeoutMs: Int = 3000,
    private val allow: (InetAddress) -> Boolean = Tailnet::isTailnet,
    private val link: Link = Link(),
) {
    val baseUrl: String = baseUrl(host, port, link.pin != null)

    /**
     * `POST /api/pair` (PROTOCOL 19.2, no auth): redeems the one-time [code] shown on the PC for this device's token.
     */
    suspend fun pair(req: PairRequest): ApiResult<PairResponse> = call("POST", "/api/pair", encodeJson(req), auth = false)

    /**
     * `GET /api/ping` (no auth needed). [authed]: send the device token anyway — the warm Bluetooth link's keep-alive,
     * so the PC counts the link as a paired device's (PROTOCOL 20.2; unauthenticated links are closed after 15 s).
     */
    suspend fun ping(authed: Boolean = false): ApiResult<Ping> = when (val r = call<Ping>("GET", "/api/ping", null, auth = authed)) {
        is ApiResult.Ok -> if (r.value.app == "orbit") r else ApiResult.Err(0, "That address isn't running Orbithread")
        is ApiResult.Err -> r
    }

    suspend fun status(): ApiResult<Status> = call("GET", "/api/status")

    suspend fun devices(all: Boolean = false, refresh: Boolean = false): ApiResult<DevicesResponse> {
        val q = listOfNotNull("all=1".takeIf { all }, "refresh=1".takeIf { refresh }).joinToString("&")
        return call("GET", "/api/devices" + if (q.isEmpty()) "" else "?$q")
    }

    /** [actionId] (v3, V3-API 2): echoed in the `action` events of [events]; older agents ignore it. */
    suspend fun action(action: String, delaySec: Int = 0, value: Int? = null, actionId: String? = null, until: String? = null): ApiResult<ActionResult> =
        call("POST", "/api/action", encodeJson(ActionRequest(action, delaySec, value, actionId, until = until)), idempotent = actionId != null)

    suspend fun deviceAction(
        id: String, action: String, delaySec: Int = 0, value: Int? = null, actionId: String? = null, until: String? = null,
    ): ApiResult<ActionResult> =
        call("POST", "/api/devices/${pathEscape(id)}/action", encodeJson(ActionRequest(action, delaySec, value, actionId, until = until)), idempotent = actionId != null)

    // --- v3.1 phone ↔ phone link (docs/PHONE-LINK.md) ---

    /** `POST /api/pair` on another phone (no auth; the pinned TLS key proves who answers). */
    suspend fun phonePair(req: PhonePairRequest): ApiResult<PhonePairResponse> = call("POST", "/api/pair", encodeJson(req), auth = false)

    /** `POST /api/devices/{id}/action` with the full v3.1 request (mode / on / positionMs). */
    suspend fun deviceAction(id: String, req: ActionRequest): ApiResult<ActionResult> =
        call("POST", "/api/devices/${pathEscape(id)}/action", encodeJson(req), idempotent = req.actionId != null)

    // --- v3 live events and calls (docs/V3-API.md) ---

    /**
     * `GET /api/events` (Server-Sent Events): [onEvent] gets every event until the agent closes the stream, the read
     * times out (no keep-alive for [EVENTS_READ_TIMEOUT_MS]) or the caller is cancelled (closes the socket). Ends with
     * Ok at a clean EOF; 404 = an agent without the event stream.
     */
    suspend fun events(onEvent: (SseEvent) -> Unit): ApiResult<Unit> =
        exchange("GET", "/api/events", readTimeoutMs = EVENTS_READ_TIMEOUT_MS, replayable = false,
            headers = mapOf("Accept" to "text/event-stream", "Cache-Control" to "no-cache"), write = null) { conn ->
            conn.inputStream.use { SseParser.read(it, onEvent = onEvent) }
        }

    /** `GET /api/deck` (PROTOCOL 60): agent limits and work for the deck; 404 = a PC that has none. */
    suspend fun deck(): ApiResult<PcDeck> = call("GET", "/api/deck")

    /**
     * `GET /api/deck/bands` (PROTOCOL 60): [onFrame] gets each frame of sound levels that is one ([DeckBands]). Ends like
     * [events]: the PC closes it, it stays silent past its keep-alive, or the caller is cancelled.
     */
    suspend fun deckBands(onFrame: (String) -> Unit): ApiResult<Unit> =
        exchange("GET", "/api/deck/bands", readTimeoutMs = BANDS_READ_TIMEOUT_MS, replayable = false,
            headers = mapOf("Accept" to "text/event-stream", "Cache-Control" to "no-cache"), write = null) { conn ->
            conn.inputStream.use { SseParser.read(it, maxLine = 1024) { e -> if (DeckBands.valid(e.data)) onFrame(e.data) } }
        }

    /** `GET /api/calls` (PROTOCOL 14 / V3-API 4). */
    suspend fun calls(): ApiResult<List<CallInfo>> =
        request("GET", "/api/calls", null, auth = true) { CallInfo.parseList(OrbitJson.parseToJsonElement(it)) }

    /**
     * `POST /api/calls/{phoneId}/{action}`: answer, decline, hangup (no body), dial ([number]). Calls are always
     * answered on the phone.
     */
    suspend fun callAction(phoneId: String, action: String, number: String? = null): ApiResult<Unit> =
        request("POST", "/api/calls/${pathEscape(phoneId)}/${pathEscape(action)}",
            number?.let { encodeJson(CallRequest(it)) }, auth = true) { }

    // --- v1.4 scenes (PROTOCOL 16) ---

    /** `GET /api/scenes`: merged from every online agent. Older agents answer 404. */
    suspend fun scenes(): ApiResult<ScenesResponse> = call("GET", "/api/scenes")

    /** `POST /api/scenes/{id}/run`: steps run in order on the agent (wake included). */
    suspend fun runScene(id: String): ApiResult<SceneRunResult> = call("POST", "/api/scenes/${pathEscape(id)}/run", "{}")

    suspend fun wol(mac: String, broadcast: String? = null): ApiResult<Unit> =
        request("POST", "/api/wol", encodeJson(WolRequest(mac, broadcast)), auth = true) { }

    suspend fun report(report: Report): ApiResult<Unit> =
        request("POST", "/api/report", encodeJson(report), auth = true, idempotent = true) { }

    // --- v1.1 (PROTOCOL 10) ---

    /** `POST /api/msg`. The agent replies ok even for duplicates. */
    suspend fun msg(m: Msg): ApiResult<Unit> = request("POST", "/api/msg", encodeJson(m), auth = true, idempotent = true) { }

    /**
     * Long poll `GET /api/inbox`: returns at once when messages are waiting, else after up to [waitSec] s with an
     * empty list. The read timeout is [waitSec] + 15 s. Cancelling the caller closes the socket. [presence] (the
     * phone's Wi-Fi signal, access point and screen state) lets the PC tell whether the user is at their desk.
     */
    suspend fun inbox(waitSec: Int = Msgs.INBOX_WAIT_SEC, presence: InboxPresence? = null): ApiResult<InboxResponse> =
        exchange("GET", "/api/inbox?wait=$waitSec" + (presence?.query() ?: ""), readTimeoutMs = (waitSec + 15) * 1000, replayable = false, write = null) { conn ->
            OrbitJson.decodeFromString(serializer<InboxResponse>(), readCapped(conn.inputStream, MAX_INBOX))
        }

    /**
     * `POST /api/files`: streams [size] bytes (-1 = unknown → chunked) from [source] (closed afterwards).
     * [onProgress] gets the bytes sent so far.
     */
    suspend fun uploadFile(
        name: String, size: Long, source: InputStream, to: String? = null, onProgress: ((Long) -> Unit)? = null,
    ): ApiResult<FileUpload> = source.use { input ->
        // X-Orbit-To (PROTOCOL 43.2): only that device may fetch the file from the PC
        val headers = mapOf("X-Orbit-Name" to queryEscape(name)) + (to?.let { mapOf("X-Orbit-To" to it) } ?: emptyMap())
        exchange("POST", "/api/files", readTimeoutMs = 120_000, headers = headers, replayable = false, write = { conn ->
            conn.setRequestProperty("Content-Type", "application/octet-stream")
            if (size >= 0) conn.setFixedLengthStreamingMode(size) else conn.setChunkedStreamingMode(64 * 1024)
            conn.outputStream.use { out -> copy(input, out, onProgress) }
        }) { conn -> OrbitJson.decodeFromString(serializer<FileUpload>(), readCapped(conn.inputStream, MAX_BODY)) }
    }

    /**
     * `GET /api/files/{fileId}`: [sink] gets the body stream and the file's name/size from the headers. The sink
     * must cap what it reads itself.
     */
    suspend fun <T> downloadFile(fileId: String, sink: (InputStream, DownloadMeta) -> T): ApiResult<T> =
        exchange("GET", "/api/files/${pathEscape(fileId)}", readTimeoutMs = 30_000, replayable = false, write = null) { conn ->
            val meta = DownloadMeta(
                name = Msgs.fileNameFromDisposition(conn.getHeaderField("Content-Disposition")),
                size = conn.contentLengthLong.takeIf { it >= 0 },
                contentType = conn.contentType?.substringBefore(';')?.trim()?.takeIf { it.isNotEmpty() },
            )
            conn.inputStream.use { sink(it, meta) }
        }

    data class DownloadMeta(val name: String?, val size: Long?, val contentType: String?)

    // --- PROTOCOL 43: resumable uploads and downloads ---

    /** `POST /api/uploads`: opens a resumable upload of [size] bytes. 404/405 = an agent older than 4.9. */
    suspend fun createUpload(name: String, size: Long, to: String? = null): ApiResult<UploadSession> =
        request("POST", "/api/uploads", encodeJson(UploadCreate(name, size, to)), auth = true) {
            OrbitJson.decodeFromString(serializer<UploadSession>(), it)
        }

    /** `GET /api/uploads/{id}`: how many bytes the agent has (after a drop). */
    suspend fun uploadStatus(id: String): ApiResult<UploadSession> =
        request("GET", "/api/uploads/${pathEscape(id)}", null, auth = true) { OrbitJson.decodeFromString(serializer<UploadSession>(), it) }

    /**
     * `PUT /api/uploads/{id}?offset=`: streams [length] bytes of [input] (already at [offset]). [onProgress] gets the
     * bytes of this request sent so far.
     */
    suspend fun putUpload(id: String, offset: Long, length: Long, input: InputStream, onProgress: ((Long) -> Unit)? = null): ApiResult<UploadSession> =
        exchange("PUT", "/api/uploads/${pathEscape(id)}?offset=$offset", readTimeoutMs = 120_000, replayable = false, write = { conn ->
            conn.setRequestProperty("Content-Type", "application/octet-stream")
            conn.setFixedLengthStreamingMode(length)
            conn.outputStream.use { out -> copy(LimitedInput(input, length), out, onProgress) }
        }) { conn -> OrbitJson.decodeFromString(serializer<UploadSession>(), readCapped(conn.inputStream, MAX_BODY)) }

    /** `POST /api/uploads/{id}/done`: the agent checks [sha256] and keeps the file (422 = arrived damaged). */
    suspend fun finishUpload(id: String, sha256: String?): ApiResult<FileUpload> =
        exchange("POST", "/api/uploads/${pathEscape(id)}/done", readTimeoutMs = 300_000, idempotent = true,
            write = jsonBody(encodeJson(UploadDone(sha256)))) { conn -> OrbitJson.decodeFromString(serializer<FileUpload>(), readCapped(conn.inputStream, MAX_BODY)) }

    /** `DELETE /api/uploads/{id}`: throws an unfinished upload away. */
    suspend fun cancelUpload(id: String): ApiResult<Unit> = request("DELETE", "/api/uploads/${pathEscape(id)}", null, auth = true) { }

    /**
     * `GET /api/files/{fileId}` from byte [from] on (a Range request when > 0). [sink] gets the body and what the
     * answer says: where it starts ([RangeMeta.start]: 0 when the agent sent the whole file again), the file's size
     * and its SHA-256 when the agent knows it.
     */
    suspend fun <T> downloadFileFrom(fileId: String, from: Long, sink: (InputStream, RangeMeta) -> T): ApiResult<T> =
        exchange("GET", "/api/files/${pathEscape(fileId)}", readTimeoutMs = 30_000, replayable = false,
            headers = Transfers.rangeHeader(from)?.let { mapOf("Range" to it) } ?: emptyMap(), write = null) { conn ->
            val start = Transfers.startOf(conn.responseCode, conn.getHeaderField("Content-Range")) ?: throw IOException("Unexpected range")
            val sha = conn.getHeaderField("X-Orbit-SHA256")?.lowercase()?.takeIf { Transfers.validSha(it) }
            conn.inputStream.use { sink(it, RangeMeta(start, conn.contentLengthLong.takeIf { it >= 0 }, sha)) }
        }

    /** `GET /api/files/{fileId}/sha256` (null = an older agent, or it can't say). */
    suspend fun fileSha(fileId: String): ApiResult<String?> =
        exchange("GET", "/api/files/${pathEscape(fileId)}/sha256", readTimeoutMs = 600_000, write = null) { conn ->
            OrbitJson.decodeFromString(serializer<ShaBody>(), readCapped(conn.inputStream, MAX_BODY)).sha256?.lowercase()?.takeIf { Transfers.validSha(it) }
        }

    data class RangeMeta(val start: Long, val length: Long?, val sha256: String?)

    /** Reads at most [max] bytes of [input] (never closes it early). */
    private class LimitedInput(private val input: InputStream, private var max: Long) : InputStream() {
        override fun read(): Int = if (max <= 0) -1 else input.read().also { if (it >= 0) max-- }
        override fun read(b: ByteArray, off: Int, len: Int): Int {
            if (max <= 0) return -1
            val n = input.read(b, off, minOf(len.toLong(), max).toInt())
            if (n > 0) max -= n
            return n
        }
    }

    // --- v2.5 media (PROTOCOL 22) ---

    /** `POST /api/media`: play_pause | play | pause | next | previous | seek ([positionMs]) | stop on this PC. */
    suspend fun media(action: String, positionMs: Long? = null): ApiResult<ActionResult> =
        call("POST", "/api/media", encodeJson(MediaRequest(action, positionMs)))

    /** `POST /api/devices/{id}/media`: the agent relays to another agent, or queues `media_control` for a phone. */
    suspend fun deviceMedia(id: String, action: String, positionMs: Long? = null, value: Int? = null): ApiResult<ActionResult> =
        call("POST", "/api/devices/${pathEscape(id)}/media", encodeJson(MediaRequest(action, positionMs, value)))

    /** `GET /api/audio/outputs`: this PC's active render endpoints. */
    suspend fun audioOutputs(): ApiResult<AudioOutputs> = call("GET", "/api/audio/outputs")

    /** `PUT /api/audio/output`: makes [id] (an enumerated endpoint) the default output. */
    suspend fun setAudioOutput(id: String): ApiResult<ActionResult> =
        call("PUT", "/api/audio/output", encodeJson(AudioOutputRequest(id)))

    // --- v1.3 screen control (PROTOCOL 15) ---

    suspend fun screenInfo(): ApiResult<ScreenInfo> = call("GET", "/api/screen/info")

    /**
     * `POST /api/screen/session` (PROTOCOL 19.6): the PC may ask its user first, so the read timeout covers the
     * 30 s consent prompt. 403 = denied (or timed out on the PC).
     */
    suspend fun screenSession(monitor: Int, control: Boolean): ApiResult<ScreenSession> =
        exchange("POST", "/api/screen/session", readTimeoutMs = 45_000, write = jsonBody(encodeJson(ScreenSessionRequest(monitor, control)))) { conn ->
            OrbitJson.decodeFromString(serializer<ScreenSession>(), readCapped(conn.inputStream, MAX_BODY))
        }

    /**
     * `POST /api/screen/admin/session?session=` (PROTOCOL 48.4): admin mode on or off for this control session. Turning
     * it on takes the PC's admin password: without [proof] the PC answers 401 with a challenge, returned here as Ok with
     * [ScreenAdminState.challenge] set ([AdminProof.prove] answers it; call again with the proof). 403 = wrong password
     * (the message says how many tries are left), 429 = too many wrong tries, 409 = admin mode isn't set up, is off or
     * has no password on the PC: it is set there, in Orbit's settings.
     */
    suspend fun screenAdmin(session: String, on: Boolean, proof: ByteArray? = null): ApiResult<ScreenAdminState> {
        var challenge: ScreenAdminState? = null
        var triesLeft: Int? = null
        val body = encodeJson(ScreenAdminRequest(on, proof?.let { java.util.Base64.getEncoder().encodeToString(it) }))
        // The body is buffered, not streamed: a streamed request's 401 makes HttpURLConnection throw instead of answering.
        val write: (HttpURLConnection) -> Unit = { conn ->
            conn.setRequestProperty("Content-Type", "application/json; charset=utf-8")
            conn.outputStream.use { it.write(body.encodeToByteArray()) }
        }
        val r = exchange("POST", "/api/screen/admin/session?session=${queryEscape(session)}", idempotent = false, write = write,
            onError = { code, text ->
                when (code) {
                    401 -> challenge = decodeJsonOrNull<ScreenAdminState>(text)?.takeIf { it.challenge != null }
                    403 -> triesLeft = decodeJsonOrNull<ScreenAdminState>(text)?.triesLeft
                }
            }) { conn -> OrbitJson.decodeFromString(serializer<ScreenAdminState>(), readCapped(conn.inputStream, MAX_BODY)) }
        if (r is ApiResult.Err) {
            challenge?.let { if (r.code == 401) return ApiResult.Ok(it.copy(admin = false), 0) }
            triesLeft?.let { n -> if (r.code == 403) return r.copy(message = r.message + if (n == 1) ". 1 try left" else ". $n tries left") }
        }
        return r
    }

    /**
     * [keepAlive]: the connection goes back to the pool afterwards — the viewer posts input and frame acks many times a
     * second, and a new TCP connection per batch would add a round trip to every ack (PROTOCOL 20.6 rate control).
     */
    suspend fun screenInput(input: ScreenInput, session: String, keepAlive: Boolean = false): ApiResult<Unit> =
        request("POST", "/api/screen/input?session=${queryEscape(session)}", encodeJson(input), auth = true, keepAlive = keepAlive) { }

    /** `GET /api/screen/windows?session=` (PROTOCOL 20.6): the PC's shareable windows, checked ([Video.windows]). */
    suspend fun screenWindows(session: String): ApiResult<List<ScreenWindow>> =
        request("GET", "/api/screen/windows?session=${queryEscape(session)}", null, auth = true) {
            Video.windows(OrbitJson.decodeFromString(serializer<ScreenWindows>(), it))
        }

    /**
     * `GET` [path] (from [Video.streamPath]): [onRecord] gets every record of the H.264 stream, on this (IO) thread,
     * until the stream ends or the caller is cancelled (which closes the socket). The agent sends a keep-alive every
     * 2 s, so 10 s of silence ends it. A reply that isn't a video stream (an older agent ignoring `fmt`) → Err 409,
     * like an agent without an encoder; 404 = the window is gone.
     */
    suspend fun screenVideo(path: String, from: String, onRecord: (VideoRecord) -> Unit): ApiResult<Unit> {
        val r = exchange("GET", path, readTimeoutMs = 10_000, replayable = false,
            headers = mapOf("X-Orbit-From" to Screen.headerSafe(from), "Accept" to Video.MIME), write = null) { conn ->
            conn.inputStream.use { input ->
                val buf = ByteArray(64 * 1024)
                var n = input.read(buf)
                val isVideo = conn.contentType?.contains("x-orbit-video", true) == true ||
                    (n >= 2 && buf[0] == 'O'.code.toByte() && buf[1] == 'V'.code.toByte())
                if (!isVideo) return@use false
                val parser = VideoParser(onRecord = onRecord)
                while (n >= 0) {
                    if (n > 0) parser.feed(buf, 0, n)
                    n = input.read(buf)
                }
                true
            }
        }
        return when {
            r is ApiResult.Ok && !r.value -> ApiResult.Err(409, "Not a video stream")
            r is ApiResult.Ok -> ApiResult.Ok(Unit, r.latencyMs)
            else -> r as ApiResult.Err
        }
    }

    /**
     * `GET /api/screen/stream`: [onFrame] gets every JPEG part until the stream ends or the caller is cancelled
     * (which closes the socket). [from] = this viewer's name (`X-Orbit-From`). The agent skips unchanged frames, so
     * the read timeout is long.
     */
    suspend fun screenStream(monitor: Int, quality: ScreenQuality, from: String, session: String, onFrame: (ByteArray) -> Unit): ApiResult<Unit> =
        exchange("GET", Screen.streamPath(monitor, quality, session), readTimeoutMs = 120_000, replayable = false,
            headers = mapOf("X-Orbit-From" to Screen.headerSafe(from), "Accept" to "multipart/x-mixed-replace"), write = null) { conn ->
            val boundary = Screen.boundary(conn.contentType) ?: "frame"
            conn.inputStream.use { input ->
                val reader = MjpegReader(input, boundary)
                while (true) onFrame(reader.next() ?: break)
            }
        }

    // --- v3.12 phone ↔ PC media (PROTOCOL 29) ---

    /** `GET /api/phone/link`: what this PC can do (cable, loopback, speakers) and this phone's permissions there. */
    suspend fun phoneLink(): ApiResult<PhoneLinkCaps> = call("GET", "/api/phone/link")

    /**
     * `POST /api/phone/link`: an `ask` permission prompts on the PC first (30 s), so the read timeout covers it.
     * 403 denied / bad ticket, 409 no cable / loopback / speakers (the agent's hint in the message).
     */
    suspend fun phoneLinkStart(req: PhoneLinkRequest): ApiResult<PhoneLinkStream> =
        exchange("POST", "/api/phone/link", readTimeoutMs = 45_000, write = jsonBody(encodeJson(req))) { conn ->
            OrbitJson.decodeFromString(serializer<PhoneLinkStream>(), readCapped(conn.inputStream, MAX_BODY))
        }

    /** `DELETE /api/phone/link/{kind}`: the phone's own Stop (or refusal), ends that link on the PC at once. */
    suspend fun phoneLinkStop(kind: String): ApiResult<Unit> =
        request("DELETE", "/api/phone/link/${pathEscape(kind)}", null, auth = true, idempotent = true) { }

    /**
     * `POST /api/phone/link/{kind}?stream=` (mic, speakers, camera): a chunked body of [contentType] that [pump]
     * writes until it returns (it should flush as it goes). The PC ends the link early by closing the connection, which
     * fails [pump]'s next write (→ Err, network); cancelling the caller closes the socket.
     */
    suspend fun phoneLinkSend(kind: String, stream: String, contentType: String, pump: (OutputStream) -> Unit): ApiResult<Unit> =
        exchange("POST", MediaLinks.streamPath(kind, stream), readTimeoutMs = 15_000, replayable = false, write = { conn ->
            conn.setRequestProperty("Content-Type", contentType)
            conn.setChunkedStreamingMode(STREAM_CHUNK)
            conn.outputStream.use { pump(it) }
        }) { conn -> readCapped(conn.inputStream, MAX_BODY); Unit }

    /**
     * `GET /api/phone/link/listen?stream=`: [sink] gets the PCM body and its format from `Content-Type` (null when
     * absent / unreadable: use the one `POST /api/phone/link` named) and whether the PC muted its speakers for it
     * (`X-Orbit-Muted: 1`), on this (IO) thread, until the stream ends or the caller is cancelled. The PC sends
     * silence when nothing plays, so 10 s without bytes ends it.
     */
    suspend fun phoneLinkListen(stream: String, sink: (InputStream, MediaLinks.Format?, Boolean) -> Unit): ApiResult<Unit> =
        exchange("GET", MediaLinks.streamPath(MediaLinks.LISTEN, stream), readTimeoutMs = 10_000, replayable = false,
            headers = mapOf("Accept" to "audio/L16"), write = null) { conn ->
            val muted = conn.getHeaderField("X-Orbit-Muted") == "1"
            conn.inputStream.use { sink(it, MediaLinks.parseContentType(conn.contentType), muted) }
        }

    /** `POST /api/phone/link/listen/mute {"on"}`: mute the PC's speakers while listening, or give their sound back. */
    suspend fun phoneListenMute(on: Boolean): ApiResult<ListenMuteResult> =
        call("POST", "/api/phone/link/listen/mute", "{\"on\":$on}", idempotent = true)

    // --- control through the Orbit app, without adb (CTRL-CONTRACT 4, 5; PROTOCOL 52) ---

    /**
     * `GET /api/control/stream`: NDJSON lines from the PC, each handed to [onLine] on this (IO) thread as it arrives,
     * until the PC ends the stream, no line comes for [Control.DEAD_MS] (the read times out: the stream is dead) or the
     * caller is cancelled (closes the socket).
     */
    suspend fun controlStream(onLine: (String) -> Unit): ApiResult<Unit> =
        exchange("GET", "/api/control/stream", readTimeoutMs = Control.DEAD_MS, replayable = false,
            headers = mapOf("Accept" to "application/x-ndjson", "Cache-Control" to "no-cache"), write = null) { conn ->
            conn.inputStream.use { ControlLines.readLines(it, onLine) }
        }

    /** `POST /api/control/reply`: one small JSON object ([ControlLines.pong], `clip`, `error`, `busy`). Not retried. */
    suspend fun controlReply(json: String): ApiResult<Unit> =
        exchange("POST", "/api/control/reply", readTimeoutMs = 4000, replayable = false, idempotent = false, write = jsonBody(json)) { conn ->
            readCapped(conn.inputStream, MAX_BODY); Unit
        }

    /**
     * `POST /api/control/screen?session=`: the framed screen capture as one long chunked body that [pump] writes (and
     * flushes) until it returns. The PC ends it early by closing the connection (the next write fails); cancelling the
     * caller closes the socket.
     */
    suspend fun controlScreen(session: String, pump: (OutputStream) -> Unit): ApiResult<Unit> =
        exchange("POST", "/api/control/screen?session=${queryEscape(session)}", readTimeoutMs = 15_000, replayable = false, write = { conn ->
            conn.setRequestProperty("Content-Type", "application/octet-stream")
            conn.setChunkedStreamingMode(64 * 1024)
            conn.outputStream.use { pump(it) }
        }) { conn -> readCapped(conn.inputStream, MAX_BODY); Unit }

    // --- your phone's photos on a PC (PROTOCOL 45) ---

    /** `POST /api/phone/photos/{req}`: a page, a delete result or a refusal for the PC's `photos_req`. Not retried. */
    suspend fun photosReply(req: String, reply: PhotosReply): ApiResult<Unit> =
        exchange("POST", "/api/phone/photos/${pathEscape(req)}", readTimeoutMs = 60_000, replayable = false, idempotent = false,
            write = jsonBody(encodeJson(reply))) { }

    /**
     * `POST /api/phone/photos/{req}/file`: one photo's bytes ([size] -1 = unknown: chunked). The PC answers when its
     * dashboard has taken them all: 413 too big to show, 410 nobody waits any more. Not retried.
     */
    suspend fun photosFile(req: String, name: String, mime: String, size: Long, source: InputStream): ApiResult<Unit> = source.use { input ->
        exchange("POST", "/api/phone/photos/${pathEscape(req)}/file", readTimeoutMs = 120_000, replayable = false,
            headers = mapOf("X-Orbit-Name" to queryEscape(name)), write = { conn ->
                conn.setRequestProperty("Content-Type", mime)
                if (size >= 0) conn.setFixedLengthStreamingMode(size) else conn.setChunkedStreamingMode(64 * 1024)
                conn.outputStream.use { out -> copy(input, out, null) }
            }) { }
    }

    /**
     * `POST /api/phone/screenshot` (perm `files`): [bytes] of a PNG / JPEG / WebP named [name] (`X-Orbit-Name`,
     * percent-encoded). 409 = "Screenshots from phones" is off on that PC (send it as a normal file instead).
     */
    suspend fun phoneScreenshot(name: String, bytes: ByteArray, mime: String): ApiResult<ScreenshotResult> =
        exchange("POST", "/api/phone/screenshot", readTimeoutMs = 120_000, headers = mapOf("X-Orbit-Name" to queryEscape(name)), write = { conn ->
            conn.setRequestProperty("Content-Type", mime)
            conn.setFixedLengthStreamingMode(bytes.size)
            conn.outputStream.use { it.write(bytes) }
        }) { conn -> OrbitJson.decodeFromString(serializer<ScreenshotResult>(), readCapped(conn.inputStream, MAX_BODY)) }

    /**
     * `POST /api/screen/shot` (PROTOCOL 31.2, perm `screen`): an `ask` prompts on the PC first, so the read timeout
     * covers it. [sink] gets the image body and its `Content-Type` (it must cap what it reads, ≤ 40 MB). 403 not
     * allowed, 409 the PC is locked, 429 more than 6 a minute.
     */
    suspend fun <T> screenShot(req: ScreenShotRequest, sink: (InputStream, String?, Long?) -> T): ApiResult<T> =
        exchange("POST", "/api/screen/shot", readTimeoutMs = 45_000, replayable = false,
            headers = mapOf("Accept" to "image/png, image/jpeg"), write = jsonBody(encodeJson(req))) { conn ->
            conn.inputStream.use { sink(it, conn.contentType, conn.contentLengthLong.takeIf { n -> n >= 0 }) }
        }

    // --- Orbit Notes (docs/NOTES.md 3): the PC's vault, needs "files" allowed for this phone ---

    suspend fun vaultTree(): ApiResult<VaultTree> = vaultGet("/api/vault/tree")

    suspend fun vaultNote(path: String): ApiResult<VaultNote> = vaultGet("/api/vault/note?path=${queryEscape(path)}")

    /** `PUT /api/vault/note`: [ifHash] "" overwrites, [Vault.IF_NEW] must not exist, else the hash read (409 if changed). */
    suspend fun vaultWrite(path: String, content: String, ifHash: String): ApiResult<VaultNote> =
        exchange("PUT", "/api/vault/note?path=${queryEscape(path)}", readTimeoutMs = 30_000, idempotent = ifHash.isNotEmpty(),
            write = jsonBody(encodeJson(VaultWriteRequest(content, ifHash)))) { conn -> decodeVault<VaultNote>(conn) }

    suspend fun vaultAppend(path: String, text: String): ApiResult<VaultNote> =
        exchange("POST", "/api/vault/append?path=${queryEscape(path)}", readTimeoutMs = 30_000, idempotent = false,
            write = jsonBody(encodeJson(VaultAppendRequest(text)))) { conn -> decodeVault<VaultNote>(conn) }

    suspend fun vaultSearch(query: String, limit: Int = 30): ApiResult<VaultHits> =
        vaultGet("/api/vault/search?limit=$limit&q=${queryEscape(query)}")

    suspend fun vaultRecent(limit: Int = 20): ApiResult<VaultHits> = vaultGet("/api/vault/recent?limit=$limit")

    suspend fun vaultDbs(): ApiResult<VaultDbs> = vaultGet("/api/vault/dbs")

    suspend fun vaultQuery(path: String, text: String? = null): ApiResult<VaultQueryResult> =
        exchange("POST", "/api/vault/query", readTimeoutMs = 20_000, idempotent = true,
            write = jsonBody(encodeJson(VaultQueryRequest(path, text = text?.takeIf { it.isNotBlank() })))) { conn -> decodeVault<VaultQueryResult>(conn) }

    /** `GET /api/vault/bases` (docs/NOTES.md 9): every `.base` file of the vault with its views. */
    suspend fun vaultBases(): ApiResult<VaultBaseList> = vaultGet("/api/vault/bases")

    /** `POST /api/vault/base/query`: the rows of the base at [path] for its view [view] (index; null = the first). */
    suspend fun vaultBaseQuery(path: String, view: Int? = null, text: String? = null): ApiResult<VaultBaseResult> =
        exchange("POST", "/api/vault/base/query", readTimeoutMs = 20_000, idempotent = true,
            write = jsonBody(encodeJson(VaultBaseQueryRequest(path, view, text?.takeIf { it.isNotBlank() })))) { conn -> decodeVault<VaultBaseResult>(conn) }

    /** `POST /api/vault/crm/setup` (docs/NOTES.md 11): adds the CRM's folders and bases; a file that is there stays as it is. */
    suspend fun vaultCrmSetup(): ApiResult<VaultCrmSetup> =
        exchange("POST", "/api/vault/crm/setup", readTimeoutMs = 20_000, idempotent = true, write = jsonBody("")) { conn -> decodeVault<VaultCrmSetup>(conn) }

    /** `GET /api/vault/file`: [sink] gets the body and its size (it must cap what it reads itself). */
    suspend fun <T> vaultFile(path: String, sink: (InputStream, Long?) -> T): ApiResult<T> =
        exchange("GET", "/api/vault/file?download=1&path=${queryEscape(path)}", readTimeoutMs = 60_000, replayable = false, write = null) { conn ->
            conn.inputStream.use { sink(it, conn.contentLengthLong.takeIf { n -> n >= 0 }) }
        }

    /**
     * `GET /api/vault/file` with `Range: bytes=[from]-[to]` (docs/NOTES.md 4: sound and video stream from the PC).
     * [sink] gets the body, the status (206 for the range, 200 when the whole file came instead) and Content-Range.
     * The sign-in stays in the header, as for every call; the path is never logged with its query.
     */
    suspend fun <T> vaultFileRange(path: String, from: Long, to: Long, sink: (InputStream, Int, String?) -> T): ApiResult<T> =
        exchange("GET", "/api/vault/file?download=1&path=${queryEscape(path)}", readTimeoutMs = 20_000, replayable = true,
            headers = mapOf("Range" to VaultFiles.range(from, to)), write = null) { conn ->
            conn.inputStream.use { sink(it, conn.responseCode, conn.getHeaderField("Content-Range")) }
        }

    /** `POST /api/vault/upload?folder=`: streams [size] bytes (-1 = unknown) from [source] (closed afterwards). */
    suspend fun vaultUpload(
        name: String, size: Long, source: InputStream, folder: String = Vault.FILES, onProgress: ((Long) -> Unit)? = null,
    ): ApiResult<VaultEntry> = source.use { input ->
        exchange("POST", "/api/vault/upload?folder=${queryEscape(folder)}", readTimeoutMs = 120_000,
            headers = mapOf("X-Orbit-Name" to queryEscape(name)), replayable = false, write = { conn ->
                conn.setRequestProperty("Content-Type", "application/octet-stream")
                if (size >= 0) conn.setFixedLengthStreamingMode(size) else conn.setChunkedStreamingMode(64 * 1024)
                conn.outputStream.use { out -> copy(input, out, onProgress) }
            }) { conn -> decodeVault<VaultEntry>(conn) }
    }

    /**
     * `POST /api/vault/import?folder=`: a .zip ([size] bytes, -1 = unknown) unpacked under [folder] ("" = the PC's
     * `Imported/<time>`), never over an existing file. Not replayed: a second try would import everything twice.
     */
    suspend fun vaultImport(size: Long, source: InputStream, folder: String = "", onProgress: ((Long) -> Unit)? = null): ApiResult<VaultImportResult> =
        source.use { input ->
            exchange("POST", "/api/vault/import?folder=${queryEscape(folder)}", readTimeoutMs = 300_000, replayable = false, idempotent = false, write = { conn ->
                conn.setRequestProperty("Content-Type", "application/zip")
                if (size >= 0) conn.setFixedLengthStreamingMode(size) else conn.setChunkedStreamingMode(64 * 1024)
                conn.outputStream.use { out -> copy(input, out, onProgress) }
            }) { conn -> decodeVault<VaultImportResult>(conn) }
        }

    /** `DELETE /api/vault/entry`: to the vault's `.trash` on the PC. */
    suspend fun vaultDelete(path: String): ApiResult<Unit> =
        exchange("DELETE", "/api/vault/entry?path=${queryEscape(path)}", readTimeoutMs = 20_000, idempotent = false, write = null) { conn -> readCapped(conn.inputStream, MAX_BODY); Unit }

    /** `POST /api/vault/move`: renames or moves a note, file or folder (409 when the name is taken). */
    suspend fun vaultMove(from: String, to: String): ApiResult<Unit> =
        exchange("POST", "/api/vault/move", readTimeoutMs = 20_000, idempotent = false,
            write = jsonBody(encodeJson(VaultMoveRequest(from, to)))) { conn -> readCapped(conn.inputStream, MAX_BODY); Unit }

    // --- Agent messages (docs/NOTES.md 6): needs "notify" allowed for this phone ---

    suspend fun agentMessages(): ApiResult<AgentMsgList> = vaultGet("/api/agent/messages")

    // Agent sessions (PROTOCOL 42, 62): reading needs "notify", writing "agent_prompt" (off until the user allows it).

    /** The sessions on that PC (404: a PC from before them). */
    suspend fun agentSessions(): ApiResult<AgentSessionList> = vaultGet("/api/agent/sessions")

    /** One session's page (404: gone, or a PC from before it). */
    suspend fun agentSession(id: String): ApiResult<SessionView> = vaultGet("/api/agent/sessions/${queryEscape(id)}")

    /**
     * Writes [text] to a session. [resume]: the user knows it has ended and is continued in the background. 403 = not
     * allowed for this phone, 409 = it can't be written to now. The PC may ask at its screen first. Never replayed: the
     * first try may have counted.
     */
    suspend fun agentPrompt(session: String, text: String, resume: Boolean): ApiResult<SessionPrompt> =
        exchange("POST", "/api/agent/prompts", readTimeoutMs = 75_000, idempotent = false,
            write = jsonBody(encodeJson(SessionPromptRequest(session, text, resume)))) { conn -> decodeVault<SessionPrompt>(conn) }

    /** Takes back a message nobody took yet, or stops its run in the background. */
    suspend fun agentPromptStop(id: String): ApiResult<Unit> =
        exchange("DELETE", "/api/agent/prompts/${queryEscape(id)}", readTimeoutMs = 15_000, idempotent = true, write = null) { conn -> readCapped(conn.inputStream, MAX_BODY); Unit }

    /** Answers an open question (409: closed meanwhile, or not one of its options). Not replayed: the first try may have counted. */
    suspend fun agentAnswer(id: String, answer: String): ApiResult<AgentMsg> =
        exchange("POST", "/api/agent/messages/${queryEscape(id)}/answer", readTimeoutMs = 15_000, idempotent = false,
            write = jsonBody(encodeJson(AgentAnswerRequest(answer)))) { conn -> decodeVault<AgentMsg>(conn) }

    /** Answers an open form (PROTOCOL 67), one answer per question, all together. Not replayed, like [agentAnswer]. */
    suspend fun agentAnswers(id: String, answers: List<String>): ApiResult<AgentMsg> =
        exchange("POST", "/api/agent/messages/${queryEscape(id)}/answer", readTimeoutMs = 15_000, idempotent = false,
            write = jsonBody(encodeJson(AgentFormAnswerRequest(answers)))) { conn -> decodeVault<AgentMsg>(conn) }

    /**
     * Has the PC write down a spoken answer to open question [id]: [pcm] is 16 kHz mono 16-bit PCM, at most
     * [AgentSpeech.MAX_BYTES]. → the text and the answer it named, if any (never sent as the answer). 503 = no speech model on that PC; 422 nothing
     * heard; 413 too long; 404 closed or gone. Nothing changes on the PC, so a retry is harmless.
     */
    suspend fun agentSpeech(id: String, pcm: ByteArray): ApiResult<AgentSpeechText> = speech("/api/agent/messages/${queryEscape(id)}/speech", pcm)

    private suspend fun speech(path: String, pcm: ByteArray): ApiResult<AgentSpeechText> =
        exchange("POST", path, readTimeoutMs = 95_000, idempotent = true, write = { conn ->
            conn.setRequestProperty("Content-Type", AgentSpeech.CONTENT_TYPE)
            conn.setFixedLengthStreamingMode(pcm.size)
            conn.outputStream.use { it.write(pcm) }
        }) { conn -> OrbitJson.decodeFromString(AgentSpeechText.serializer(), readCapped(conn.inputStream, MAX_BODY)) }

    // --- Live calls ([LiveCallView]): needs "notify" allowed for this phone ---

    /** The open live call on that PC, or one that ended a moment ago (404: a PC from before them). */
    suspend fun liveCalls(): ApiResult<LiveCallOpen> = vaultGet("/api/agent/live")

    /** Call [id] as soon as it is newer than [rev], else unchanged after [waitSec] (0..25). 404 = that PC doesn't know it (any more). */
    suspend fun liveCall(id: String, rev: Int, waitSec: Int): ApiResult<LiveCallView> =
        exchange("GET", "/api/agent/live/${queryEscape(id)}?rev=$rev&wait=${waitSec.coerceIn(0, 25)}", readTimeoutMs = (waitSec + 15) * 1000, replayable = false,
            write = null) { conn -> decodeVault<LiveCallView>(conn) }

    /** Joins call [id]; [mode] "voice" takes the voice over from another device. 409 = it has ended. */
    suspend fun liveJoin(id: String, mode: String): ApiResult<LiveCallView> = livePost(id, "join", encodeJson(LiveModeRequest(mode)))

    /** Says how this phone takes part: [mode] "voice" | "text", [why] "silent" | "dnd" | "phone" | "user". */
    suspend fun liveMode(id: String, mode: String, why: String? = null): ApiResult<LiveCallView> = livePost(id, "mode", encodeJson(LiveModeRequest(mode, why)))

    /** Ends call [id] (while it rings: declines it). Ending it twice is harmless. */
    suspend fun liveEnd(id: String): ApiResult<LiveCallView> = livePost(id, "end", "{}")

    private suspend fun livePost(id: String, what: String, body: String): ApiResult<LiveCallView> =
        exchange("POST", "/api/agent/live/${queryEscape(id)}/$what", readTimeoutMs = 15_000, idempotent = true, write = jsonBody(body)) { conn -> decodeVault<LiveCallView>(conn) }

    /** Says a line in call [id]. Sent again with the same [LiveLineRequest.cid] it adds nothing, so a retry is harmless. */
    suspend fun liveLine(id: String, line: LiveLineRequest): ApiResult<LiveLineSent> =
        exchange("POST", "/api/agent/live/${queryEscape(id)}/lines", readTimeoutMs = 15_000, idempotent = true,
            write = jsonBody(encodeJson(line))) { conn -> decodeVault<LiveLineSent>(conn) }

    /** Has the PC write down something said in call [id], like [agentSpeech]; it adds no line by itself. */
    suspend fun liveSpeech(id: String, pcm: ByteArray): ApiResult<AgentSpeechText> = speech("/api/agent/live/${queryEscape(id)}/speech", pcm)

    /** Dismisses a message (an open question ends unanswered; an urgent one stops ringing everywhere). */
    suspend fun agentDismiss(id: String): ApiResult<AgentMsg> =
        exchange("POST", "/api/agent/messages/${queryEscape(id)}/dismiss", readTimeoutMs = 15_000, idempotent = true,
            write = jsonBody("{}")) { conn -> decodeVault<AgentMsg>(conn) }

    /** Deletes every message but the open questions (404 / 405: a PC from before this, see [agentDelete]). */
    suspend fun agentDeleteAll(): ApiResult<Unit> =
        exchange("DELETE", "/api/agent/messages", readTimeoutMs = 15_000, idempotent = true, write = null) { conn -> readCapped(conn.inputStream, MAX_BODY); Unit }

    /** Deletes one message. */
    suspend fun agentDelete(id: String): ApiResult<Unit> =
        exchange("DELETE", "/api/agent/messages/${queryEscape(id)}", readTimeoutMs = 15_000, idempotent = true, write = null) { conn -> readCapped(conn.inputStream, MAX_BODY); Unit }

    /**
     * Opens the agent's app on the PC (PROTOCOL 42.6) for message [id]: 404 gone, 409 no app to open, 500 the PC
     * couldn't. Opening twice only focuses the chat again, so a retry is harmless.
     */
    suspend fun agentOpen(id: String): ApiResult<AgentOpenResult> =
        exchange("POST", "/api/agent/messages/${queryEscape(id)}/open", readTimeoutMs = 15_000, idempotent = true,
            write = jsonBody("{}")) { conn -> decodeVault<AgentOpenResult>(conn) }

    /** Marks messages read ([ids] empty = all of them). */
    suspend fun agentRead(ids: List<String>): ApiResult<Unit> =
        exchange("POST", "/api/agent/messages/read", readTimeoutMs = 15_000, idempotent = true,
            write = jsonBody(encodeJson(AgentReadRequest(ids)))) { conn -> readCapped(conn.inputStream, MAX_BODY); Unit }

    /** Tells the PC its Morning card was seen here (PROTOCOL 63): messages [ids] opened from it, or (empty) all of it. */
    suspend fun agentMorningSeen(ids: List<String>): ApiResult<Unit> =
        request("POST", "/api/agent/morning/seen", encodeJson(AgentMorningSeen(ids)), auth = true, idempotent = true) { }

    /** Answers a PC's presence probe (docs/PRESENCE.md): Wi-Fi samples, access point, Bluetooth reach. */
    suspend fun presenceReport(r: PresenceReport): ApiResult<Unit> =
        request("POST", "/api/presence/report", encodeJson(r), auth = true, idempotent = true) { }

    // --- Home (PROTOCOL 54): the routes paired devices with the "home" permission may use ---

    /** GET /api/home/state. 403 "module off" while Home is off on the PC; 409 while it isn't running. */
    suspend fun homeState(): ApiResult<HomeView> =
        exchange("GET", SmartHome.STATE, readTimeoutMs = 15_000, write = null) { conn -> decodeVault<HomeView>(conn) }

    /** Switches a device; the PC answers with its new state (502 + message when the device can't be reached). */
    suspend fun homeControl(id: String, cmd: HomeCommand): ApiResult<HomeDeviceState> =
        exchange("POST", SmartHome.controlPath(id), readTimeoutMs = 15_000, idempotent = true, write = jsonBody(encodeJson(cmd))) { conn ->
            OrbitJson.decodeFromString(HomeDeviceState.serializer(), readCapped(conn.inputStream, MAX_BODY))
        }

    suspend fun homeScene(id: String): ApiResult<HomeSceneResult> =
        exchange("POST", SmartHome.scenePath(id), readTimeoutMs = 30_000, idempotent = false, write = jsonBody("{}")) { conn ->
            OrbitJson.decodeFromString(HomeSceneResult.serializer(), readCapped(conn.inputStream, MAX_BODY))
        }

    // --- Saved commands (PROTOCOL 57): a phone names a command by its id; no text, argument or folder is ever sent ---

    /** GET /api/run/commands: the commands that PC lets phones run. 403 while Commands is off there or this phone isn't allowed. */
    suspend fun runCommands(): ApiResult<PhoneCommandList> =
        exchange("GET", RunCommands.LIST, readTimeoutMs = 10_000, write = null) { conn -> decodeVault<PhoneCommandList>(conn) }

    /**
     * POST /api/run/commands/{id} with no body: starts it and answers with the run at once. A PC that asks first
     * answers only after its person chose, so this waits up to [RunCommands.START_TIMEOUT_MS]. Never sent twice.
     */
    suspend fun runCommand(id: String): ApiResult<CommandRun> {
        if (!RunCommands.validId(id)) return ApiResult.Err(400, "Not a command id")
        return exchange("POST", RunCommands.runPath(id), readTimeoutMs = RunCommands.START_TIMEOUT_MS, replayable = false, idempotent = false, write = jsonBody("{}")) { conn ->
            OrbitJson.decodeFromString(CommandRun.serializer(), readCapped(conn.inputStream, MAX_BODY))
        }
    }

    /** GET /api/run/runs/{run}: a run this phone started, with what it printed so far. */
    suspend fun commandRun(runId: String): ApiResult<CommandRun> =
        exchange("GET", RunCommands.statePath(runId), readTimeoutMs = 10_000, write = null) { conn ->
            OrbitJson.decodeFromString(CommandRun.serializer(), readCapped(conn.inputStream, MAX_BODY))
        }

    /** POST /api/run/runs/{run}/stop: ends the run and everything it started. */
    suspend fun stopCommandRun(runId: String): ApiResult<Unit> =
        request("POST", RunCommands.stopPath(runId), "{}", auth = true, idempotent = true) { }

    suspend fun homeArm(id: String, on: Boolean): ApiResult<Unit> =
        request("POST", SmartHome.armPath(id), """{"on":$on}""", auth = true, idempotent = true) { }

    /** A PTZ move or stop; not retried (a late move after its stop would leave the camera turning). */
    suspend fun homePtz(id: String, move: HomePtz): ApiResult<Unit> =
        request("POST", SmartHome.ptzPath(id), encodeJson(move), auth = true, idempotent = false) { }

    suspend fun homeClips(camera: String? = null): ApiResult<HomeClips> =
        exchange("GET", SmartHome.clipsPath(camera), readTimeoutMs = 15_000, write = null) { conn -> decodeVault<HomeClips>(conn) }

    /** DELETE a clip at [path] ([SmartHome.clipPath]). */
    suspend fun homeClipDelete(path: String): ApiResult<Unit> =
        request("DELETE", path, null, auth = true, idempotent = true) { }

    /**
     * GET a clip at [path] with `Range: bytes=[from]-[to]`, as [vaultFileRange] does for a note's video: [sink] gets
     * the body, the status (206 for the range) and Content-Range.
     */
    suspend fun <T> homeClipRange(path: String, from: Long, to: Long, sink: (InputStream, Int, String?) -> T): ApiResult<T> =
        exchange("GET", path, readTimeoutMs = 20_000, replayable = true,
            headers = mapOf("Range" to VaultFiles.range(from, to)), write = null) { conn ->
            conn.inputStream.use { sink(it, conn.responseCode, conn.getHeaderField("Content-Range")) }
        }

    /** GET /api/rules (PROTOCOL 26) as raw JSON, so fields this phone doesn't know survive a save ([Routines]). */
    suspend fun rulesJson(): ApiResult<String> =
        exchange("GET", "/api/rules", readTimeoutMs = 15_000, write = null) { conn -> readCapped(conn.inputStream, MAX_VAULT) }

    /**
     * GET /api/rules/log (PROTOCOL 26.1): this PC's last routine runs, newest first, and how many routines are on
     * ([RoutineRuns]). The PC never asks its user about this read: a phone set to "ask" gets 403.
     */
    suspend fun rulesLog(): ApiResult<RuleRunsResponse> =
        exchange("GET", "/api/rules/log", readTimeoutMs = 15_000, write = null) { conn -> RoutineRuns.parseLog(readCapped(conn.inputStream, MAX_BODY)) }

    /** PUT /api/rules with the whole list ([Routines.encode]); the PC answers with the list as saved. */
    suspend fun putRulesJson(body: String): ApiResult<String> =
        exchange("PUT", "/api/rules", readTimeoutMs = 15_000, idempotent = true, write = jsonBody(body)) { conn ->
            readCapped(conn.inputStream, MAX_VAULT)
        }

    // --- Phone meetings (PhoneMeetings): the phone records, the PC it chose reads and writes the notes ---

    /** GET /api/meeting/phone/routines: the meeting routines that are on, for the Record picker. 404 = an older PC. */
    suspend fun phoneMeetingRoutines(): ApiResult<PhoneMeetings.Routines> = call("GET", PhoneMeetings.ROUTINES_PATH)

    /**
     * POST /api/meeting/phone with [body] ([PhoneMeetings.submitBody]) → 202 with the meeting's id. Safe to send again:
     * the PC answers the same id for the same `client`.
     */
    suspend fun phoneMeetingSubmit(body: String): ApiResult<PhoneMeetings.Submitted> =
        exchange("POST", PhoneMeetings.SUBMIT_PATH, readTimeoutMs = 90_000, idempotent = true, write = jsonBody(body)) { conn ->
            OrbitJson.decodeFromString(PhoneMeetings.Submitted.serializer(), readCapped(conn.inputStream, MAX_BODY))
        }

    /** GET /api/meeting/phone/{id}: reading, writing, done or failed. */
    suspend fun phoneMeetingStatus(id: String): ApiResult<PhoneMeetings.Status> = call("GET", PhoneMeetings.statusPath(id))

    private suspend inline fun <reified T> vaultGet(path: String): ApiResult<T> =
        exchange("GET", path, readTimeoutMs = 20_000, write = null) { conn -> decodeVault<T>(conn) }

    private inline fun <reified T> decodeVault(conn: HttpURLConnection): T =
        OrbitJson.decodeFromString(serializer<T>(), readCapped(conn.inputStream, MAX_VAULT))

    private suspend inline fun <reified T> call(
        method: String, path: String, body: String? = null, auth: Boolean = true, idempotent: Boolean = method == "GET",
    ) = request(method, path, body, auth, idempotent) { OrbitJson.decodeFromString(serializer<T>(), it) }

    /** [idempotent]: running it twice is harmless, so it is retried once after a dropped connection. */
    private suspend fun <T> request(
        method: String, path: String, body: String?, auth: Boolean, idempotent: Boolean = method == "GET", keepAlive: Boolean = false,
        parse: (String) -> T,
    ): ApiResult<T> = exchange(method, path, auth = auth, idempotent = idempotent, keepAlive = keepAlive, write = body?.let { jsonBody(it) }) { conn ->
        parse(readCapped(conn.inputStream, MAX_BODY))
    }

    private fun jsonBody(b: String): (HttpURLConnection) -> Unit = { conn ->
        val bytes = b.encodeToByteArray()
        conn.setRequestProperty("Content-Type", "application/json; charset=utf-8")
        conn.setFixedLengthStreamingMode(bytes.size)
        conn.outputStream.use { it.write(bytes) }
    }

    /**
     * One HTTP exchange. [write] sends the request body (sets doOutput itself); [read] runs only for 2xx. Error
     * bodies become [ApiResult.Err] with the agent's message. Cancelling the coroutine disconnects the socket so
     * a blocked read (long poll, download) ends promptly.
     */
    private suspend fun <T> exchange(
        method: String, path: String, auth: Boolean = true, readTimeoutMs: Int = timeoutMs,
        headers: Map<String, String> = emptyMap(), replayable: Boolean = true, idempotent: Boolean = method == "GET",
        keepAlive: Boolean = false, write: ((HttpURLConnection) -> Unit)?, onError: ((Int, String) -> Unit)? = null,
        read: (HttpURLConnection) -> T,
    ): ApiResult<T> = withContext(Dispatchers.IO) {
        var tries = 0
        var result: ApiResult<T>
        while (true) {
            val (r, failure) = attempt(method, path, auth, readTimeoutMs, headers, keepAlive, write, read, onError)
            // A cancelled caller (superseded tap, screen gone) gets a CancellationException, never an Err to show.
            ensureActive()
            result = r
            val wait = Retry.decide(tries, failure, replayable, idempotent) ?: break
            tries++
            if (wait > 0) delay(wait)
        }
        result
    }

    /** One try of [exchange]: its result, and why it failed when a retry could help. [onError] sees an error's body. */
    private suspend fun <T> attempt(
        method: String, path: String, auth: Boolean, readTimeoutMs: Int, headers: Map<String, String>, keepAlive: Boolean,
        write: ((HttpURLConnection) -> Unit)?, read: (HttpURLConnection) -> T, onError: ((Int, String) -> Unit)? = null,
    ): Pair<ApiResult<T>, Retry.Failure?> = coroutineScope {
        // Turn Orbit off: the one gate every request to a paired device passes (nothing is sent while off).
        if (!OrbitOff.allows(coroutineContext)) return@coroutineScope ApiResult.Err(0, OrbitOff.MESSAGE) to null
        val started = System.nanoTime()
        // Re-checked on every request: a MagicDNS name must still resolve only to allowed (tailnet…) addresses.
        val addr = Tailnet.resolve(host, allow, link.lookup ?: InetAddress::getAllByName)?.first()
            ?: return@coroutineScope ApiResult.Err(0, if (link.pin != null) "Not a home-network address" else "Not a Tailscale address", true) to null
        val pin = link.pin
        val conn = try {
            val tls = pin?.let { pinnedFactory(it) }
            val url = URL(baseUrl(addr.hostAddress ?: return@coroutineScope ApiResult.Err(0, "Bad address", true) to null, port, pin != null) + path)
            ((link.open?.invoke(url) ?: url.openConnection()) as HttpURLConnection).also { c ->
                if (tls != null) {
                    val https = c as? HttpsURLConnection ?: throw IOException("No HTTPS")
                    https.sslSocketFactory = tls
                    https.hostnameVerifier = Pin.ANY_HOST
                }
            }
        } catch (e: IOException) {
            onNetworkError?.invoke("$host:$port $method ${path.substringBefore('?')} (open)", e)
            return@coroutineScope ApiResult.Err(0, networkMessage(e), true) to null
        } catch (e: GeneralSecurityException) {
            return@coroutineScope ApiResult.Err(0, e.message ?: "TLS unavailable", true) to null
        }
        val cancelHook = coroutineContext.job.invokeOnCompletion { if (it != null) runCatching { conn.disconnect() } }
        var reusable = false
        try {
            conn.apply {
                requestMethod = method
                connectTimeout = link.connectTimeoutMs ?: timeoutMs
                readTimeout = readTimeoutMs
                useCaches = false
                instanceFollowRedirects = false
                setRequestProperty("Accept", "application/json")
                if (auth && !token.isNullOrBlank()) setRequestProperty("Authorization", "Bearer $token")
                // Not kept alive: the PC closes the connection after its answer. disconnect() alone leaves a fully
                // read connection idle in the pool, and a pool per Network keeps one per request open, so a phone
                // ran into the home network's 6 connections per address (PROTOCOL 20.1) and couldn't reach the PC.
                if (!(link.keepAlive || keepAlive)) setRequestProperty("Connection", "close")
                link.headers.forEach { (k, v) -> setRequestProperty(k, v) }
                headers.forEach { (k, v) -> setRequestProperty(k, v) }
            }
            // Connect on its own first: a failure here (refused, timeout, a socket the OS won't bind to the network —
            // EPERM while a VPN forbids bypassing it) sent nothing, so it is "unreachable" and another transport is tried.
            // Requests with a body set their streaming mode first (write); for them isConnectFailure sorts it out.
            if (write == null) try {
                conn.connect()
            } catch (e: IOException) {
                onNetworkError?.invoke("$host:$port $method ${path.substringBefore('?')} (connect)", e)
                return@coroutineScope ApiResult.Err(0, connectMessage(e), true) to null
            }
            if (write != null) {
                conn.doOutput = true
                write(conn)
            }
            val code = conn.responseCode
            val latency = ((System.nanoTime() - started) / 1_000_000).toInt()
            if (code !in 200..299) {
                val text = conn.errorStream?.let { runCatching { readCapped(it, MAX_ERROR) }.getOrNull() }.orEmpty()
                onError?.invoke(code, text)
                val msg = if (code == 401 && auth && token.isNullOrBlank()) "Not paired with this PC" else errorMessage(code, text)
                reusable = true
                val busy = if (code == 503) Retry.Failure.Busy(Retry.afterMs(conn.getHeaderField("Retry-After"))) else null
                return@coroutineScope ApiResult.Err(code, msg) to busy
            }
            try {
                (ApiResult.Ok(read(conn), latency) to null).also { reusable = true }
            } catch (_: IllegalArgumentException) { // SerializationException
                ApiResult.Err(code, "Unexpected reply from Orbithread") to null
            }
        } catch (e: IOException) {
            onNetworkError?.invoke("$host:$port $method ${path.substringBefore('?')}", e)
            ApiResult.Err(0, networkMessage(e), isConnectFailure(e)) to (Retry.Failure.Dropped.takeIf { dropped(e) })
        } catch (_: SecurityException) {
            ApiResult.Err(0, "No network permission", true) to null
        } finally {
            cancelHook.dispose()
            // Keep-alive: a fully read connection stays pooled; anything else is closed.
            if (!((link.keepAlive || keepAlive) && reusable)) conn.disconnect()
        }
    }

    private fun copy(input: InputStream, out: OutputStream, onProgress: ((Long) -> Unit)?) {
        val buf = ByteArray(64 * 1024)
        var total = 0L
        var lastReport = 0L
        while (true) {
            val n = input.read(buf)
            if (n < 0) break
            out.write(buf, 0, n)
            total += n
            if (onProgress != null && total - lastReport >= 256 * 1024) { lastReport = total; onProgress(total) }
        }
        onProgress?.invoke(total)
    }

    companion object {
        /** Sees every network failure with its raw exception (the app logs it; messages shown stay human). */
        @Volatile
        var onNetworkError: ((where: String, e: IOException) -> Unit)? = null

        /** Cap for ordinary JSON replies. */
        const val MAX_BODY = 2 shl 20
        /** Cap for one inbox reply (clipboard / sms_sync bodies can be large). */
        const val MAX_INBOX = 20 shl 20
        /** Cap for one vault reply (a 4 MB note JSON-escaped, a big tree). */
        const val MAX_VAULT = 16 shl 20
        /** The agent sends a keep-alive comment every 20 s (V3-API 1). */
        const val EVENTS_READ_TIMEOUT_MS = 50_000
        /** The band stream says it is alive at least every 10 s. */
        const val BANDS_READ_TIMEOUT_MS = 25_000
        private const val MAX_ERROR = 64 shl 10
        /** Chunk size of streamed media bodies (PROTOCOL 29): small, so 20 ms of mic audio leaves at once. */
        private const val STREAM_CHUNK = 4096

        /** Reads at most [max] bytes as UTF-8; more → IOException (never buffers an unbounded body). */
        fun readCapped(input: InputStream, max: Int): String = input.use { s ->
            val out = java.io.ByteArrayOutputStream()
            val buf = ByteArray(16 * 1024)
            while (true) {
                val n = s.read(buf)
                if (n < 0) break
                if (out.size() + n > max) throw IOException(TOO_LARGE)
                out.write(buf, 0, n)
            }
            out.toByteArray().decodeToString()
        }

        fun baseUrl(host: String, port: Int, tls: Boolean = false): String {
            val h = host.trim().removeSuffix(".")
            val bracketed = if (':' in h && !h.startsWith("[")) "[${h.replace("%", "%25")}]" else h
            return (if (tls) "https" else "http") + "://$bracketed:$port"
        }

        private val factories = java.util.concurrent.ConcurrentHashMap<String, SSLSocketFactory>()

        /** One factory per pin, so TLS sessions are resumed. */
        private fun pinnedFactory(pin: String): SSLSocketFactory = factories.getOrPut(pin) {
            try { Pin.socketFactory(pin) } catch (e: SSLException) { throw IOException(e.message, e) }
        }

        /**
         * True when [e] means the connection was never established (refused, no route, connect timeout, TLS
         * handshake / pin mismatch): the request was not delivered, so another transport may be tried.
         */
        internal fun isConnectFailure(e: IOException): Boolean = when {
            bindRefused(e) -> true
            else -> isConnectFailureType(e)
        }

        private fun isConnectFailureType(e: IOException): Boolean = when (e) {
            is ConnectException, is NoRouteToHostException, is UnknownHostException, is PortUnreachableException -> true
            is SSLHandshakeException, is SSLPeerUnverifiedException -> true
            is SocketTimeoutException -> e.message?.contains("connect", ignoreCase = true) == true
            else -> false
        }

        /** Percent-encodes a path segment, keeping unreserved chars and ':' (device ids look like "acc:bt:…"). */
        internal fun pathEscape(s: String): String = buildString {
            for (b in s.encodeToByteArray()) {
                val c = b.toInt() and 0xFF
                if (c.toChar().isLetterOrDigit() && c < 128 || c.toChar() in "-._~:") append(c.toChar())
                else append('%').append("%02X".format(c))
            }
        }

        /** Percent-encodes a query value / header value (UTF-8, spaces as %20). */
        fun queryEscape(s: String): String = URLEncoder.encode(s, "UTF-8").replace("+", "%20")

        internal fun errorMessage(code: Int, body: String): String = when (code) {
            401 -> "Not paired (pair this PC again)"
            403 -> decodeJsonOrNull<ErrorBody>(body)?.error?.takeIf { it.isNotBlank() } ?: "Forbidden"
            else -> decodeJsonOrNull<ErrorBody>(body)?.error?.takeIf { it.isNotBlank() } ?: "HTTP $code"
        }

        /**
         * Human text for a network failure — never the platform's raw text (Android shows errno codes like "103" /
         * "ECONNRESET" there).
         */
        internal fun networkMessage(e: IOException): String = when {
            e is SSLHandshakeException || e is SSLPeerUnverifiedException ->
                if (generateSequence<Throwable>(e) { it.cause }.any { it is CertificateException }) "The PC's key changed (pair it again)"
                else "Secure connection failed"
            e is SocketTimeoutException -> TIMED_OUT
            e is UnknownHostException -> "Address not found"
            e is NoRouteToHostException -> "Unreachable"
            e is ConnectException -> if (e.message?.contains("refused", true) == true) "Orbithread isn't running" else "Unreachable"
            e.message == TOO_LARGE -> "Response too large"
            dropped(e) -> DROPPED
            else -> "Network error"
        }

        /** [networkMessage] for a failure before anything was sent (never "dropped": no connection existed). */
        internal fun connectMessage(e: IOException): String = when {
            bindRefused(e) -> "This network is blocked for Orbithread (a VPN that can't be bypassed)"
            dropped(e) -> "Unreachable"
            else -> networkMessage(e)
        }

        /** The OS refused to bind the socket to the chosen network (EPERM / ENONET from Network.bindSocket). */
        internal fun bindRefused(e: IOException): Boolean =
            generateSequence<Throwable>(e) { it.cause }.any { t -> t.message.orEmpty().let { "Binding socket to network" in it || "EPERM" in it || "ENONET" in it } }

        /** What [networkMessage] says for a connect or read timeout. */
        const val TIMED_OUT = "Timed out"

        /** What [networkMessage] says for a dropped connection (callers may name the device instead). */
        const val DROPPED = "The connection dropped"
        private const val TOO_LARGE = "Response too large"

        /**
         * An established connection that broke mid-exchange (reset, abort, broken pipe, early EOF, a TLS record error) —
         * not a timeout (the request may still be running) and not a connect failure (nothing was sent).
         */
        internal fun dropped(e: IOException): Boolean {
            if (isConnectFailure(e) || e is java.io.InterruptedIOException) return false
            if (e is java.net.SocketException || e is java.io.EOFException || e is SSLException) return true
            val m = e.message.orEmpty().lowercase()
            return listOf("reset", "abort", "broken pipe", "end of stream", "unexpected end", "closed").any { it in m }
        }
    }

    /** Retry once, only when it can't do harm (V3-API 2: agents and phones replay a repeated actionId). */
    object Retry {
        sealed interface Failure {
            /** The connection broke mid-exchange: the request may or may not have run. */
            data object Dropped : Failure
            /** `503` (back-pressure): read but not run; come back after [afterMs]. */
            data class Busy(val afterMs: Long) : Failure
        }

        /**
         * Delay before the retry, or null for none. Only one retry ([tries] 0). [replayable]: the body can be sent again
         * (not a consumed upload / stream). [idempotent]: running twice is harmless (GET, an actionId, a Msg id).
         */
        fun decide(tries: Int, failure: Failure?, replayable: Boolean, idempotent: Boolean): Long? = when {
            tries > 0 || failure == null || !replayable -> null
            failure is Failure.Busy -> failure.afterMs
            idempotent -> 0L
            else -> null
        }

        /** `Retry-After` seconds → ms, kept within 0.2..2 s (a tap shouldn't wait longer). */
        fun afterMs(header: String?): Long = ((header?.trim()?.toLongOrNull() ?: 1L) * 1000).coerceIn(200, 2000)
    }
}

/** `POST /api/pair` body (PROTOCOL 19.2). */
@Serializable
data class PairRequest(val code: String, val id: String, val name: String, val kind: String, val os: String)

@Serializable
data class PairResponse(val token: String, val agentId: String, val agentName: String = "")

/** Body of `POST /api/calls/{phoneId}/dial` (V3-API 4). */
@Serializable
data class CallRequest(val number: String)

/** `POST /api/screen/session` (PROTOCOL 19.6). */
@Serializable
data class ScreenSessionRequest(val monitor: Int, val control: Boolean)

@Serializable
data class ScreenSession(
    val session: String,
    /** The session sees and controls the PC as administrator (PROTOCOL 48.4); older PCs leave it out. */
    val admin: Boolean = false,
)

@Serializable
data class ScreenAdminRequest(val on: Boolean, val proof: String? = null)

/**
 * The answer of `POST /api/screen/admin/session` (PROTOCOL 48.4). [challenge] (with [error] "Admin password needed"):
 * the PC wants the admin password's proof. [triesLeft]: from a 403 (wrong password).
 */
@Serializable
data class ScreenAdminState(
    val admin: Boolean = false, val challenge: AdminChallenge? = null, val error: String? = null, val triesLeft: Int? = null,
)

/** A PC's admin password challenge (base64 fields), answered with [AdminProof.prove]. */
@Serializable
data class AdminChallenge(val salt: String = "", val iter: Int = 0, val nonce: String = "") {
    fun saltBytes(): ByteArray = java.util.Base64.getDecoder().decode(salt)
    fun nonceBytes(): ByteArray = java.util.Base64.getDecoder().decode(nonce)
}

/** What the inbox poll tells the home PC about where the phone is (docs/PRESENCE.md). */
data class InboxPresence(val wifiDbm: Int?, val ap: String?, val screenOn: Boolean) {
    fun query(): String = buildString {
        wifiDbm?.let { append("&wifi=").append(it) }
        ap?.let { append("&ap=").append(OrbitApi.queryEscape(it)) }
        append("&screen=").append(if (screenOn) 1 else 0)
    }
}

/** `presence_probe` from a paired PC: measure [samples] Wi-Fi readings, one a second, and answer with [id]. */
@kotlinx.serialization.Serializable
data class PresenceProbeBody(val id: String = "", val pc: String = "", val pcName: String = "", val samples: Int = 3) {
    companion object { const val TYPE = "presence_probe" }
}

/**
 * `POST /api/presence/report`: the answer to a probe. [dbm] empty = off Wi-Fi; [bt] null = not checked; [btWhy] why
 * [bt] is null or false (logged on the PC).
 */
@kotlinx.serialization.Serializable
data class PresenceReport(
    val id: String, val dbm: List<Int>, val ap: String? = null, val bt: Boolean? = null, val btWhy: String? = null,
    val screen: Boolean = false,
)

/**
 * The Bluetooth half of a presence probe: why the phone could or couldn't check that it reaches the PC. Pure, so the
 * reasons are tested; PresenceProbe gathers the facts.
 */
object PresenceBt {
    /** Null to go ahead and connect; otherwise the reason it can't be checked (`bt` = null). */
    fun precheck(addr: String?, permission: Boolean, radio: Boolean?, bonded: List<String>?): String? {
        val mac = addr?.let(Bt::normalizeMac) ?: return "no Bluetooth address for this PC yet"
        return when {
            !permission -> "Nearby devices permission not granted"
            radio == null -> "no Bluetooth adapter"
            !radio -> "Bluetooth is off on the phone"
            bonded == null -> "couldn't list paired devices"
            bonded.none { Bt.normalizeMac(it) == mac } ->
                "not paired with $mac (paired: ${bonded.mapNotNull(Bt::normalizeMac).joinToString().ifEmpty { "none" }})"
            else -> null
        }
    }

    /** Result of the connect attempts, each "secure"/"insecure" to its error (null = connected). */
    fun verdict(attempts: List<Pair<String, String?>>): Pair<Boolean, String?> {
        if (attempts.any { it.second == null }) return true to null
        return false to attempts.joinToString("; ") { (kind, err) -> "$kind: $err" }.ifEmpty { "no attempt" }
    }
}
