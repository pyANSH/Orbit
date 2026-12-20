// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import java.io.InputStream
import java.security.MessageDigest

/**
 * Better file transfers (PROTOCOL 43), the parts that need no Android: resume offsets, SHA-256, folder paths.
 */
object Transfers {
    /** Tries of one transfer before it gives up (a drop, a switch between Tailscale and the home network…). */
    const val MAX_TRIES = 8
    /** Partial downloads older than this are thrown away. */
    const val KEEP_PART_MS = 24L * 3600 * 1000
    private const val MAX_REL = 1024
    private const val MAX_DEPTH = 32
    /** A folder send with more files than this, or more bytes than [FOLDER_ASK_BYTES], waits for one Save. */
    const val FOLDER_ASK_FILES = 50
    const val FOLDER_ASK_BYTES = 200L shl 20
    /** Room a download needs beyond itself: the private part plus the copy in Downloads, and this to spare. */
    const val SPARE_BYTES = 256L shl 20

    /** A folder send this big waits for the user's Save (one consent for the whole folder). */
    fun folderNeedsSave(count: Int?, total: Long?): Boolean = (count ?: 0) > FOLDER_ASK_FILES || (total ?: 0L) > FOLDER_ASK_BYTES

    /** [bytes] still to arrive fit in [usable] bytes of free space (part + copy + spare). */
    fun fits(bytes: Long, usable: Long): Boolean = usable >= 2 * bytes.coerceAtLeast(0) + SPARE_BYTES

    /** Wait before try [n] (1, 2…): 2, 4, 8 … 60 s. */
    fun backoffMs(n: Int): Long = (2000L shl (n - 1).coerceIn(0, 5)).coerceAtMost(60_000L)

    /** The Range header that asks for the bytes from [have] on; null for a fresh download. */
    fun rangeHeader(have: Long): String? = if (have > 0) "bytes=$have-" else null

    /**
     * Where an answer to a download starts: 206 with "bytes N-…/…" → N, 200 → 0 (the whole file again), anything
     * else (a range we didn't ask for) → null.
     */
    fun startOf(code: Int, contentRange: String?): Long? = when (code) {
        200 -> 0L
        206 -> contentRange?.trim()?.removePrefix("bytes ")?.substringBefore('-')?.toLongOrNull()?.takeIf { it >= 0 }
        else -> null
    }

    fun validSha(s: String?): Boolean = s != null && s.length == 64 && s.all { it in '0'..'9' || it in 'a'..'f' }

    fun hex(d: ByteArray): String = d.joinToString("") { "%02x".format(it) }

    fun sha256(): MessageDigest = MessageDigest.getInstance("SHA-256")

    /** Feeds the first [n] bytes of [input] to [md]; false when the stream is shorter. */
    fun hashPrefix(input: InputStream, n: Long, md: MessageDigest): Boolean {
        val buf = ByteArray(64 * 1024)
        var left = n
        while (left > 0) {
            val r = input.read(buf, 0, minOf(buf.size.toLong(), left).toInt())
            if (r < 0) return false
            md.update(buf, 0, r)
            left -= r
        }
        return true
    }

    /** SHA-256 of a whole stream (closed afterwards). */
    fun sha256Of(input: InputStream): String = input.use { s ->
        val md = sha256()
        val buf = ByteArray(64 * 1024)
        while (true) {
            val r = s.read(buf)
            if (r < 0) break
            md.update(buf, 0, r)
        }
        hex(md.digest())
    }

    /**
     * The folders a file of a folder send goes into under the Download folder: [folder] then [rel]'s folders, each made a
     * safe name; null when it isn't a plain relative path (empty, ".", ".." or blank parts, backslashes, too deep or
     * too long) — the file is then refused. The last part of [rel] (the file's name) is not included. Same rule as the
     * PC's relParts: senders turn a backslash in a name into '_' ([senderRel]), so a backslash here is never a name.
     */
    fun folderParts(folder: String?, rel: String?): List<String>? {
        if (folder.isNullOrBlank() || rel.isNullOrEmpty() || rel.length > MAX_REL || rel.any { it == '\\' || it == '\u0000' }) return null
        val parts = rel.split('/')
        if (parts.size > MAX_DEPTH) return null
        if (parts.any { it.isEmpty() || it == "." || it == ".." || it.trim(' ', '.').isEmpty() }) return null
        val out = (listOf(folder) + parts.dropLast(1)).map { safeDir(it) ?: return null }
        return out
    }

    /** A sender's path inside a folder: '/'-separated, a backslash in a name turned into '_'. */
    fun senderRel(rel: String): String = rel.replace('\\', '_')

    /** A folder name made safe: no separators, control or format characters, reserved characters or leading dots. */
    fun safeDir(name: String): String? = name.filterNot {
        it.isISOControl() || it in "<>:\"|?*/\\" || Character.getType(it) == Character.FORMAT.toInt()
    }.trim().trim('.').trim().take(120).takeIf { it.isNotBlank() }

    /** Name of the private partial file of [fileId] from agent [via] (the same share again resumes it). */
    fun partName(via: String, fileId: String): String = hex(sha256().digest("$via\u0000$fileId".toByteArray())).take(32) + ".part"
}

/** A file of a folder send waiting for the folder's Save. */
@Serializable
data class PendingFile(val share: ShareBody, val from: String)

@Serializable
data class FolderState(val state: String, val at: Long, val pending: List<PendingFile> = emptyList())

/**
 * One consent per big folder send (PROTOCOL 43.3, phone): the first file of a folder over [Transfers.FOLDER_ASK_FILES]
 * files or [Transfers.FOLDER_ASK_BYTES] asks (Save on one notification), later files wait with it; Save lets all of
 * them (and the ones still coming) download without asking again. Small folders go as files do. States are
 * forgotten after a day.
 */
class FolderGate(val states: MutableMap<String, FolderState> = mutableMapOf()) {
    sealed interface Step {
        /** Download it; [approved]: the user said Save for its folder (no per-file Save). */
        data class Go(val approved: Boolean) : Step
        /** Wait for the folder's Save; [first]: show the question now. */
        data class Ask(val first: Boolean) : Step
    }

    fun offer(p: PendingFile, now: Long): Step {
        prune(now)
        val b = p.share
        val key = b.batch ?: return Step.Go(false)
        val st = states[key]
        if (st?.state == OK) return Step.Go(true)
        if (!Transfers.folderNeedsSave(b.count, b.total)) return Step.Go(false)
        if (st == null) {
            states[key] = FolderState(ASK, now, listOf(p))
            return Step.Ask(true)
        }
        if (st.pending.size < MAX_PENDING && st.pending.none { it.share.fileId == b.fileId && it.share.via == b.via }) {
            states[key] = st.copy(pending = st.pending + p)
        }
        return Step.Ask(false)
    }

    /** Save on the folder: what waited, to download now; later files go straight. */
    fun approve(batch: String, now: Long): List<PendingFile> {
        val st = states[batch] ?: FolderState(ASK, now)
        states[batch] = FolderState(OK, now)
        return st.pending
    }

    private fun prune(now: Long) {
        states.entries.removeAll { now - it.value.at > KEEP_MS }
    }

    companion object {
        const val ASK = "ask"
        const val OK = "ok"
        const val MAX_PENDING = 10_000
        const val KEEP_MS = 24L * 3600 * 1000
    }
}
