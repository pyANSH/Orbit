// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.msg

import android.content.Context
import dev.orbit.app.data.ActionOutcome
import dev.orbit.app.data.AgentEntry
import dev.orbit.app.data.OrbitRepository
import dev.orbit.shared.Actions
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Bt
import dev.orbit.shared.FileUpload
import dev.orbit.shared.Format
import dev.orbit.shared.Msg
import dev.orbit.shared.Msgs
import dev.orbit.shared.OrbitApi
import dev.orbit.shared.ShareBody
import dev.orbit.shared.Transfers
import dev.orbit.shared.Transport
import dev.orbit.shared.UploadSession
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import java.io.InputStream
import java.security.DigestInputStream

/**
 * Sending side of PROTOCOL 10/11. Everything goes through the **home agent**: the first known agent that answers
 * (sticky; on any error the next one is tried). Agents fan messages out to the other agents and phone inboxes.
 */
object Messenger {
    private const val TIMEOUT = 4000
    private const val UPLOAD_CONNECT_TIMEOUT = 5000

    /** Id of the agent that answered last (the service long-polls its inbox). */
    @Volatile var homeId: String? = null
        private set

    /** This phone's id and display name (the Msg `from` / `fromName`). */
    suspend fun identity(context: Context): Pair<String, String> {
        val settings = OrbitRepository.get(context).settings
        return settings.phoneId() to settings.snapshot().phoneName
    }

    suspend inline fun <reified T> create(context: Context, type: String, to: String, body: T): Msg {
        val (id, name) = identity(context)
        return Msgs.create(type, id, name, to, body)
    }

    /** Known agents: home first, then the ones online in the last refresh, then the rest. */
    suspend fun agentsInOrder(context: Context, prefer: String? = null): List<AgentEntry> {
        val repo = OrbitRepository.get(context)
        val st = repo.state.value
        return repo.settings.snapshot().agents.sortedWith(
            compareBy({ it.id != prefer }, { it.id != homeId }, { st.device(it.id)?.online != true }),
        )
    }

    /** Runs [call] on the home agent, falling through the others until one answers 2xx. */
    suspend fun <T> viaHome(
        context: Context, timeoutMs: Int = TIMEOUT, prefer: String? = null, call: suspend OrbitApi.() -> ApiResult<T>,
    ): Pair<AgentEntry?, ApiResult<T>> {
        val repo = OrbitRepository.get(context)
        var last: ApiResult<T> = ApiResult.Err(0, "No PC paired yet")
        for (a in agentsInOrder(context, prefer)) {
            val r = repo.callAgentById(a.id, timeoutMs, call = call)
            if (r is ApiResult.Ok) {
                if (a.id != prefer || homeId == null) homeId = a.id
                return a to r
            }
            last = r
        }
        return null to last
    }

    /** Called by the service after a failed long poll so the next poll starts at the next agent. */
    fun rotateHome(failedId: String) {
        if (homeId == failedId) homeId = null
    }

    /**
     * Delivers [m]: straight to a paired phone over the phone link when it answers (PHONE-LINK 1), else through the home
     * agent (directly to its target when that is a known agent).
     */
    suspend fun send(context: Context, m: Msg): ApiResult<Unit> {
        // The phone's answer stands (a refusal is its user's choice); only "unreachable" / "not paired there" go via a PC.
        dev.orbit.app.phonelink.PhoneLink.get(context).sendMsg(m)?.let { if (it !is ApiResult.Err || it.code != 401) return it }
        return sendViaPc(context, m)
    }

    /**
     * Straight to the PC [Msg.to] names and nowhere else (no other PC passes it on): the answer to a request another PC
     * delivered in that PC's name (PROTOCOL 19.6, [dev.orbit.shared.PcGrants.answerStraightOnly]).
     */
    suspend fun sendStraight(context: Context, m: Msg): ApiResult<Unit> =
        OrbitRepository.get(context).callAgentById(m.to, TIMEOUT) { msg(m) }

    /** Through the PCs only (the phone link's relay fallback). */
    suspend fun sendViaPc(context: Context, m: Msg): ApiResult<Unit> = viaHome(context, prefer = m.to) { msg(m) }.second

    /** Builds and sends a Msg; outcome text ready to toast. */
    suspend inline fun <reified T> send(context: Context, type: String, to: String, body: T, okText: String): ActionOutcome =
        when (val r = send(context, create(context, type, to, body))) {
            is ApiResult.Ok -> ActionOutcome(true, okText)
            is ApiResult.Err -> ActionOutcome(false, r.message)
        }

    /**
     * PROTOCOL 20.2: the upload for [to] would go over Bluetooth (~100–200 kB/s) and [bytes] is over
     * [Bt.SLOW_FILE_BYTES] — ask before sending.
     */
    suspend fun slowOverBluetooth(context: Context, to: String, bytes: Long): Boolean {
        if (bytes <= Bt.SLOW_FILE_BYTES) return false
        val first = agentsInOrder(context, prefer = to).firstOrNull() ?: return false
        return OrbitRepository.get(context).transport(first.id) == Transport.BLUETOOTH
    }

    /** "Sending 12.0 MB over Bluetooth takes about 2 min." */
    fun slowText(bytes: Long): String =
        "Sending ${Format.bytes(bytes)} over Bluetooth takes about ${maxOf(1, bytes / (150L * 1024) / 60)} min. The home network is much faster."

    /** A file to send: [open] is called once per upload attempt; [size] -1 = unknown. */
    class OutFile(val name: String, val size: Long, val open: () -> InputStream?)

    /**
     * Uploads every file to one agent (the target itself when it is an agent, else home) and sends one `share`
     * Msg per file with `fileId` + `via`. [onProgress] gets (bytes sent, total bytes). Files of a known size go in a
     * resumable upload (PROTOCOL 43.1): a dropped connection or a switch between Tailscale and the home network goes
     * on from the bytes the PC has, and the PC checks the SHA-256 at the end. An agent older than 4.9 gets the old
     * single request.
     */
    suspend fun shareFiles(
        context: Context, to: String, toName: String, files: List<OutFile>, onProgress: (Long, Long) -> Unit = { _, _ -> },
    ): ActionOutcome {
        val total = files.sumOf { it.size.coerceAtLeast(0) }
        var done = 0L
        for (f in files) {
            val (agent, up) = upload(context, to, f) { sent -> onProgress(done + sent, total) }
            val r = up
            val file: FileUpload = when (r) {
                is ApiResult.Ok -> r.value
                is ApiResult.Err -> return ActionOutcome(false, r.message)
            }
            done += f.size.coerceAtLeast(0)
            val body = ShareBody(kind = Msgs.SHARE_FILE, name = file.name.ifBlank { f.name }, size = file.size, fileId = file.fileId,
                via = agent!!.id, sha256 = file.sha256?.takeIf { Transfers.validSha(it) })
            val sent = send(context, create(context, Msgs.SHARE, to, body))
            if (sent is ApiResult.Err) return ActionOutcome(false, sent.message)
        }
        val what = if (files.size == 1) files[0].name else "${files.size} files"
        return ActionOutcome(true, "Sent $what to $toName")
    }

    /**
     * One file straight into PC [agentId] (not through home: phone meetings, where the PC that reads it must hold it),
     * resumable (PROTOCOL 43.1) as [shareFiles] sends. [resumeId]: an upload opened before (the app stopped half way),
     * gone on with from the PC's offset; [onOpened] gets a new upload's id so the caller can keep it. 404 = a PC
     * without resumable uploads.
     */
    suspend fun uploadTo(
        context: Context, agentId: String, f: OutFile, resumeId: String?, onOpened: suspend (String) -> Unit, onSent: (Long) -> Unit,
    ): ApiResult<FileUpload> {
        val repo = OrbitRepository.get(context)
        if (resumeId != null) {
            when (val st = repo.callAgentById(agentId, UPLOAD_CONNECT_TIMEOUT) { uploadStatus(resumeId) }) {
                is ApiResult.Ok -> return resumable(context, agentId, st.value, f, onSent)
                is ApiResult.Err -> if (st.code != 404) return st
            }
        }
        val up = when (val r = repo.callAgentById(agentId, UPLOAD_CONNECT_TIMEOUT) { createUpload(f.name, f.size, agentId) }) {
            is ApiResult.Ok -> r.value
            is ApiResult.Err -> return r
        }
        onOpened(up.uploadId)
        return resumable(context, agentId, up, f, onSent)
    }

    /** One file to an agent: resumable when it can be, else the old way. */
    private suspend fun upload(context: Context, to: String, f: OutFile, onSent: (Long) -> Unit): Pair<AgentEntry?, ApiResult<FileUpload>> {
        if (f.size >= 0) {
            val (agent, r) = viaHome(context, UPLOAD_CONNECT_TIMEOUT, prefer = to) { createUpload(f.name, f.size, to) }
            when {
                r is ApiResult.Ok && agent != null -> return agent to resumable(context, agent.id, r.value, f, onSent)
                r is ApiResult.Err && r.code != 404 && r.code != 405 -> return agent to r
            }
        }
        return viaHome(context, UPLOAD_CONNECT_TIMEOUT, prefer = to) {
            val input = f.open() ?: return@viaHome ApiResult.Err(-1, "Can't read ${f.name}")
            uploadFile(f.name, f.size, input, to) { sent -> onSent(sent) }
        }
    }

    /**
     * Sends [f] into upload [up] on agent [agentId], going on from the agent's offset after a drop (a new route each
     * try: the phone may have moved between Tailscale and the home network), then finishes it with the SHA-256.
     */
    private suspend fun resumable(context: Context, agentId: String, up: UploadSession, f: OutFile, onSent: (Long) -> Unit): ApiResult<FileUpload> {
        val repo = OrbitRepository.get(context)
        suspend fun <T> on(c: suspend OrbitApi.() -> ApiResult<T>): ApiResult<T> = repo.callAgentById(agentId, UPLOAD_CONNECT_TIMEOUT, call = c)
        var off = up.offset
        var fails = 0
        var sum: String? = null
        while (off < f.size) {
            val md = Transfers.sha256()
            val r = (f.open() ?: return ApiResult.Err(-1, "Can't read ${f.name}")).use { input ->
                if (!Transfers.hashPrefix(input, off, md)) return ApiResult.Err(-1, "${f.name} changed while sending")
                val from = off
                on { putUpload(up.uploadId, from, f.size - from, DigestInputStream(input, md)) { onSent(from + it) } }
            }
            when {
                r is ApiResult.Ok -> {
                    off = r.value.offset
                    fails = 0
                    if (off >= f.size) sum = Transfers.hex(md.digest())
                    continue
                }
                r is ApiResult.Err && r.code in setOf(404, 413, 422, 429, 507) -> return ApiResult.Err(r.code, r.message)
                r is ApiResult.Err && r.code != 409 && ++fails > Transfers.MAX_TRIES -> return ApiResult.Err(r.code, r.message)
            }
            if (fails > 0) delay(Transfers.backoffMs(fails))
            when (val st = on { uploadStatus(up.uploadId) }) {
                is ApiResult.Ok -> st.value.let { off = if (it.fileId != null) f.size else it.offset }
                is ApiResult.Err -> if (st.code == 404) return ApiResult.Err(404, "The upload to the PC stopped; send it again")
            }
        }
        if (sum == null) sum = f.open()?.let { Transfers.sha256Of(it) } // resumed at the very end: hash it once more
        for (n in 1..4) {
            val r = on { finishUpload(up.uploadId, sum) }
            if (r is ApiResult.Ok || r is ApiResult.Err && r.code != 0) {
                return if (r is ApiResult.Err && r.code == 422) ApiResult.Err(422, "${f.name} arrived damaged; send it again") else r
            }
            delay(Transfers.backoffMs(n))
        }
        return ApiResult.Err(0, "Couldn't reach the PC to finish sending ${f.name}")
    }

    /** Text or a link (`share` url/text). */
    suspend fun shareText(context: Context, to: String, toName: String, text: String): ActionOutcome {
        val t = Msgs.clip(text.trim())
        val body = if (Msgs.shareKindOf(t) == Msgs.SHARE_URL) ShareBody(kind = Msgs.SHARE_URL, url = t)
        else ShareBody(kind = Msgs.SHARE_TEXT, text = t)
        return send(context, Msgs.SHARE, to, body, if (body.url != null) "Link sent to $toName" else "Text sent to $toName")
    }

    /** Incoming call (PROTOCOL 12): `pause_media` on every online agent, in parallel. */
    suspend fun pauseMediaEverywhere(context: Context) = coroutineScope {
        val repo = OrbitRepository.get(context)
        repo.state.value.devices.filter { it.agent && it.online }
            .map { d -> async { runCatching { repo.runAction(d.id, Actions.PAUSE_MEDIA) } } }
            .awaitAll()
    }
}
