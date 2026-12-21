// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable

/** PROTOCOL 31.1: Msg `pc_shot` body — a screenshot taken on the sending PC; its bytes follow as a `share` file. */
@Serializable
data class PcShotBody(val name: String = "", val size: Long = -1, val sha256: String = "", val mime: String = "")

/**
 * The phone's refusal of a `pc_shot` (PROTOCOL 31.1 "off → the phone answers 409"): the phone is only ever the HTTP
 * client, so it answers with a Msg `pc_shot` back to that PC carrying [status] 409 and [error] "Off on <phone>".
 */
@Serializable
data class PcShotReply(val sha256: String, val name: String = "", val status: Int, val error: String)

/** `POST /api/screen/shot` body (PROTOCOL 31.2). */
@Serializable
data class ScreenShotRequest(val display: String = PcShots.PRIMARY, val format: String = PcShots.PNG)

/** Pure rules of PC screenshots on the phone (PROTOCOL 31): names, matching the file to its announcement, errors. */
object PcShots {
    const val PRIMARY = "primary"
    const val PNG = "png"
    const val JPEG = "jpeg"
    /** PROTOCOL 31.1: files > 25 MB are never sent as screenshots. */
    const val MAX_AUTO = 25L shl 20
    /** PROTOCOL 31.2: a grab is at most 40 MB. */
    const val MAX_GRAB = 40L shl 20
    /** How long a `pc_shot` waits for its file (the PC dedupes for 10 min). */
    const val PENDING_MS = 10 * 60_000L
    /** MediaStore RELATIVE_PATH under Pictures (album "Orbit"). */
    const val ALBUM = "Orbit"
    private const val MAX_BASE = 120

    private val EXT = mapOf("image/png" to "png", "image/jpeg" to "jpg", "image/webp" to "webp")
    private val ALIASES = mapOf("png" to "image/png", "jpg" to "image/jpeg", "jpeg" to "image/jpeg", "webp" to "image/webp")

    /** Normalized image mime ("image/png", "image/jpeg", "image/webp") from a mime / Content-Type, else null. */
    fun mime(raw: String?): String? {
        val m = raw?.substringBefore(';')?.trim()?.lowercase() ?: return null
        return when (m) { "image/jpg", "image/pjpeg" -> "image/jpeg"; else -> m }.takeIf { it in EXT }
    }

    fun extension(mime: String?): String? = EXT[mime(mime)]

    /** The image type from its first bytes (signature, never the name): PNG / JPEG / WebP, else null. */
    fun sniff(head: ByteArray, len: Int = head.size): String? {
        fun at(i: Int) = if (i < len && i < head.size) head[i].toInt() and 0xFF else -1
        return when {
            at(0) == 0x89 && at(1) == 'P'.code && at(2) == 'N'.code && at(3) == 'G'.code && at(4) == 0x0D && at(5) == 0x0A -> "image/png"
            at(0) == 0xFF && at(1) == 0xD8 && at(2) == 0xFF -> "image/jpeg"
            at(0) == 'R'.code && at(1) == 'I'.code && at(2) == 'F'.code && at(3) == 'F'.code &&
                at(8) == 'W'.code && at(9) == 'E'.code && at(10) == 'B'.code && at(11) == 'P'.code -> "image/webp"
            else -> null
        }
    }

    /** A character that never goes into a saved name: controls, format chars (bidi overrides, zero-width), separators. */
    private fun bad(c: Char): Boolean {
        val t = Character.getType(c)
        return c.isISOControl() || t == Character.FORMAT.toInt() || t == Character.LINE_SEPARATOR.toInt() ||
            t == Character.PARAGRAPH_SEPARATOR.toInt() || c in "<>:\"|?*/\\"
    }

    /**
     * A safe file name for an image of [mime] (null when [mime] isn't PNG / JPEG / WebP): only the last path segment,
     * no control / bidi / format characters or `<>:"|?*`, no leading dots, trailing dots/spaces trimmed, at most
     * [MAX_BASE] characters before the extension; the extension always matches [mime] (an existing matching one is
     * kept, "jpeg" stays "jpeg"; anything else is replaced). Blank → [fallback].
     */
    fun fileName(raw: String?, mime: String?, fallback: String = "Screenshot"): String? {
        val m = mime(mime) ?: return null
        val last = raw.orEmpty().substringAfterLast('/').substringAfterLast('\\')
        val clean = last.filterNot(::bad).replace(Regex("\\s+"), " ").trim().trimStart('.')
        val dot = clean.lastIndexOf('.')
        val ext0 = if (dot > 0) clean.substring(dot + 1).lowercase() else ""
        val keep = ALIASES[ext0] == m
        val base0 = if (dot > 0 && (keep || ext0.length in 1..5 && ext0.all { it.isLetterOrDigit() })) clean.substring(0, dot) else clean
        val base = base0.trimEnd('.', ' ').take(MAX_BASE).trimEnd('.', ' ').ifBlank { fallback.filterNot(::bad).ifBlank { "Screenshot" } }
        return "$base.${if (keep) ext0 else EXT.getValue(m)}"
    }

    /** "Screenshot Desk PC 2026-11-05 013210.png" for a grab ([stamp] = "yyyy-MM-dd HHmmss" local time). */
    fun grabName(pcName: String, stamp: String, mime: String?): String =
        fileName("Screenshot ${pcName.filterNot(::bad).take(40).trim()} $stamp", mime ?: "image/png") ?: "Screenshot $stamp.png"

    /** Human text for a failed `POST /api/screen/shot` (PROTOCOL 31.2). */
    fun grabError(code: Int, pcName: String, message: String? = null): String = when (code) {
        403 -> "Not allowed on $pcName"
        409 -> "$pcName is locked"
        429 -> "Slow down"
        401 -> message?.takeIf { it.isNotBlank() } ?: "Not paired (pair $pcName again)"
        404, 405, 501 -> "Update Orbithread on $pcName to take screenshots"
        413 -> "The screenshot is too large"
        0 -> message?.takeIf { it.isNotBlank() }?.let { "$pcName: $it" } ?: "Can't reach $pcName"
        else -> "Couldn't take a screenshot of $pcName" + (message?.takeIf { it.isNotBlank() && !it.startsWith("HTTP ") }?.let { ": $it" } ?: "")
    }

    /** Key of a linked phone's announcements in [Pending] (PROTOCOL 31.4 `phone_shot`; never equal to a PC id). */
    fun phoneKey(phoneId: String) = "phone:$phoneId"

    /**
     * What a linked phone's `phone_shot` gets here (PROTOCOL 31.4): "Receive screenshots" off → DENY; posted over the
     * phone link ([direct]) → ALLOW (the phone link already applied this phone's trust, and asked); relayed by a PC →
     * [relayedTrust] (this phone's trust for the sender). A DENY is still remembered (as refused) so its `share` file is
     * dropped instead of being saved as a normal file.
     */
    fun phoneShotDecision(receiveOn: Boolean, direct: Boolean, relayedTrust: () -> Decision): Decision = when {
        !receiveOn -> Decision.DENY
        direct -> Decision.ALLOW
        else -> relayedTrust()
    }

    /** The refusal text the PC shows (PROTOCOL 31.1). */
    fun offText(phoneName: String) = "Off on $phoneName"

    /** A candidate PC for the Quick Settings tile / picker. */
    data class Pc(val id: String, val name: String, val online: Boolean)

    /**
     * The PC the "Screenshot PC" tile grabs: [lastId] while it is still paired, else the only / first online paired PC,
     * else the first paired one; null without any.
     */
    fun pick(lastId: String?, pcs: List<Pc>): Pc? =
        pcs.firstOrNull { it.id == lastId } ?: pcs.firstOrNull { it.online } ?: pcs.firstOrNull()

    /** A valid `pc_shot` body: an image mime, a size within [MAX_AUTO], a 64-hex SHA-256 and a name. */
    fun valid(b: PcShotBody): Boolean =
        mime(b.mime) != null && b.size in 1..MAX_AUTO && b.sha256.length == 64 && b.sha256.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' } &&
            b.name.length in 1..512

    /**
     * Announcements waiting for their `share` file, per PC (PROTOCOL 31.1). A `share` file from the same PC with the
     * same size and name (raw or after [Msgs.safeFileName]) is that screenshot; [refused] ones are dropped silently.
     */
    class Pending(private val ttlMs: Long = PENDING_MS, private val max: Int = 32) {
        data class Shot(val pcId: String, val body: PcShotBody, val atMs: Long, val refused: Boolean)

        private val items = ArrayList<Shot>()

        @Synchronized
        fun add(pcId: String, body: PcShotBody, nowMs: Long, refused: Boolean = false) {
            prune(nowMs)
            items.removeAll { it.pcId == pcId && it.body.sha256.equals(body.sha256, true) }
            items += Shot(pcId, body, nowMs, refused)
            while (items.size > max) items.removeAt(0)
        }

        /** The announcement matching a `share` file [name]/[size] from [pcId]; removed once matched. */
        @Synchronized
        fun take(pcId: String, name: String?, size: Long?, nowMs: Long): Shot? {
            val hit = find(pcId, name, size, nowMs) ?: return null
            items.remove(hit)
            return hit
        }

        /**
         * The announced, not refused screenshot a `share` file [name]/[size] from [pcId] is, removed (one announcement =
         * one file: a second matching file gets the normal path); null when none (a refused one stays for [take]).
         */
        @Synchronized
        fun takeExpected(pcId: String, name: String?, size: Long?, nowMs: Long): Shot? {
            val hit = find(pcId, name, size, nowMs)?.takeIf { !it.refused } ?: return null
            items.remove(hit)
            return hit
        }

        private fun find(pcId: String, name: String?, size: Long?, nowMs: Long): Shot? {
            prune(nowMs)
            if (size == null) return null
            val safe = Msgs.safeFileName(name)
            return items.firstOrNull { s ->
                s.pcId == pcId && s.body.size == size && (s.body.name == name || safe != null && Msgs.safeFileName(s.body.name) == safe)
            }
        }

        @Synchronized
        fun size(): Int = items.size

        private fun prune(nowMs: Long) { items.removeAll { nowMs - it.atMs > ttlMs || it.atMs > nowMs + 60_000 } }
    }
}
