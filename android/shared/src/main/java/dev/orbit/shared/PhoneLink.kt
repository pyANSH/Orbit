// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import java.net.URLDecoder
import java.net.URLEncoder
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.Base64
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec

// Direct phone ↔ phone link (docs/PHONE-LINK.md §1–4): wire models, trust rules, pairing QR, relay signatures.

/** The phone-side HTTPS server's port (PHONE-LINK 1). */
const val PHONE_PORT = 17802

/** NSD / mDNS service type phones advertise on a trusted home network. */
const val PHONE_NSD_TYPE = "_orbit._tcp"

/**
 * PHONE-LINK 1: whether the phone link uses the Wi-Fi the phone is on — its listener for home-network peers and the
 * `_orbit._tcp` advertisement with the phone's id. Only on the networks the user's PCs are on: with the "Home network"
 * switch on ([lanSwitch]) and the phone on one of its home Wi-Fi networks ([atHome]: learnt when a paired PC answered
 * over the home network, or added in Settings); on any Wi-Fi only while this phone shows a pairing code ([pairing],
 * 5 min). Looking for a paired phone's new address over NSD likewise runs only at home. Any other Wi-Fi sees nothing.
 */
object PhoneLan {
    fun listen(lanSwitch: Boolean, atHome: Boolean, pairing: Boolean): Boolean = pairing || lanSwitch && atHome
}

/**
 * Orbit's remote-control scope between phones: none. A phone never controls another phone — directly over the phone
 * link or relayed through a PC — so there is no ring, media, volume, sound mode, Do Not Disturb, flashlight or locate
 * from one phone to another. What stays between phones is sync and sending: status (battery, network), left-behind
 * presence, shared location (opt-in), clipboard, links / text / files, screenshots, and the sync messages (media,
 * Do Not Disturb, settings) each receiver opts into with its own Sync switches.
 */
object PhoneScope {
    const val NO_CONTROL = "Orbithread doesn't let one phone control another"
    /**
     * The `caps` of a phone row that offers nothing: never empty, so a client's v2 fallback (deriving caps from
     * `actions` / `media`) can't bring controls back.
     */
    const val NO_CAPS = "none"
}

/**
 * Former phone-to-phone actions (PHONE-LINK 3). The phone link no longer serves them ([PhoneScope]): kept as the
 * protocol vocabulary (older phones may still send them; they are refused) and for the debug demo.
 */
object PhoneActions {
    const val RING = "ring"
    const val RING_STOP = "ring_stop"
    const val MEDIA_PLAY_PAUSE = "media_play_pause"
    const val MEDIA_NEXT = "media_next"
    const val MEDIA_PREV = "media_prev"
    const val MEDIA_SEEK = "media_seek"
    const val VOLUME_SET = "volume_set"
    const val MUTE = "mute"
    const val SOUND_MODE = "sound_mode"
    const val DND = "dnd"
    const val TORCH = "torch"
    const val LOCATE = "locate"

    val ALL = setOf(RING, RING_STOP, MEDIA_PLAY_PAUSE, MEDIA_NEXT, MEDIA_PREV, MEDIA_SEEK, VOLUME_SET, MUTE, SOUND_MODE, DND, TORCH, LOCATE)
    val MEDIA = setOf(MEDIA_PLAY_PAUSE, MEDIA_NEXT, MEDIA_PREV, MEDIA_SEEK)

    /** The permission [action] needs on the target phone; null = unknown action. */
    fun perm(action: String): PhonePerm? = when (action) {
        RING, RING_STOP -> PhonePerm.RING
        MEDIA_PLAY_PAUSE, MEDIA_NEXT, MEDIA_PREV, MEDIA_SEEK, VOLUME_SET, MUTE -> PhonePerm.MEDIA
        SOUND_MODE, DND, TORCH -> PhonePerm.SETTINGS
        LOCATE -> PhonePerm.LOCATION
        else -> null
    }

    /** V3-API 2 action id: ≤ 64 chars `[A-Za-z0-9_-]`. */
    fun validActionId(id: String?): Boolean = id == null || id.length in 1..64 && id.all { it.code < 128 && it.isLetterOrDigit() || it == '_' || it == '-' }

    /** Why [r] is malformed, or null when it is fine. */
    fun problem(r: ActionRequest): String? = when {
        r.action !in ALL -> "Unknown action ${r.action.take(40)}"
        !validActionId(r.actionId) -> "Malformed actionId"
        r.action == VOLUME_SET && (r.value == null || r.value !in 0..100) -> "volume_set needs value 0..100"
        r.action == SOUND_MODE && r.mode !in SoundModes.ALL -> "sound_mode needs mode ring, vibrate or silent"
        (r.action == DND || r.action == TORCH) && r.on == null -> "${r.action} needs on"
        r.action == MEDIA_SEEK && (r.positionMs == null || r.positionMs < 0) -> "media_seek needs positionMs"
        else -> null
    }

    /** "Turn on the flashlight" — what a consent prompt / result says. */
    fun describe(r: ActionRequest): String = when (r.action) {
        RING -> "ring this phone"
        RING_STOP -> "stop ringing"
        MEDIA_PLAY_PAUSE -> "play / pause"
        MEDIA_NEXT -> "skip to the next track"
        MEDIA_PREV -> "go to the previous track"
        MEDIA_SEEK -> "seek the track"
        VOLUME_SET -> "set the volume to ${r.value}%"
        MUTE -> if (r.on == false) "unmute" else "mute"
        SOUND_MODE -> "switch to ${SoundModes.label(r.mode).lowercase()}"
        DND -> if (r.on == true) "turn on Do Not Disturb" else "turn off Do Not Disturb"
        TORCH -> if (r.on == true) "turn on the flashlight" else "turn off the flashlight"
        LOCATE -> "see where this phone is"
        else -> r.action
    }
}

/** Ringer modes (`sound_mode`, `Device.soundMode`). */
object SoundModes {
    const val RING = "ring"
    const val VIBRATE = "vibrate"
    const val SILENT = "silent"
    val ALL = listOf(RING, VIBRATE, SILENT)

    fun label(mode: String?): String = when (mode) {
        RING -> "Ring"
        VIBRATE -> "Vibrate"
        SILENT -> "Silent"
        else -> "—"
    }
}

/** `caps` a phone adds when it can do them (PHONE-LINK 3); V3-API 3 adds ring, send, media, volume. */
object PhoneCaps {
    const val RING = "ring"
    const val SEND = "send"
    const val MEDIA = "media"
    const val VOLUME = "volume"
    const val SOUND = "sound"
    const val DND = "dnd"
    const val TORCH = "torch"
    const val LOCATE = "locate"
    /** The ones that only come from the phone itself (the PCs don't know them). */
    val CONTROL = setOf(SOUND, DND, TORCH, LOCATE, MEDIA, VOLUME)
}

enum class PhonePerm { RING, MEDIA, SETTINGS, LOCATION, SHARE }

enum class Decision { ALLOW, ASK, DENY }

/** Trust levels of a paired phone (V3-API 6 applied to phones). */
object PhoneTrust {
    const val FULL = "full"
    const val CONTROL = "control"
    const val ASK = "ask"
    val LEVELS = listOf(FULL, CONTROL, ASK)

    fun clean(t: String?): String = t?.takeIf { it in LEVELS } ?: FULL

    /**
     * What [trust] lets a paired phone do. [controlOn] = "Let my other phones control this phone": off → only ring and
     * sending (clipboard / links) remain. `control` = like V3-API 6: ring, media and settings, no location or sharing.
     */
    fun decide(trust: String, perm: PhonePerm, controlOn: Boolean): Decision {
        if (!controlOn && perm in CONTROLLED) return Decision.DENY
        return when (clean(trust)) {
            FULL -> Decision.ALLOW
            CONTROL -> if (perm == PhonePerm.LOCATION || perm == PhonePerm.SHARE) Decision.DENY else Decision.ALLOW
            else -> Decision.ASK
        }
    }

    /**
     * An "ask" notification's answer: Deny always counts; Allow only from an unlocked phone (Android 12+ asks for the
     * unlock itself; older ones deliver the tap from the lock screen) — null = ignored, the request still waits.
     */
    fun consentAnswer(allow: Boolean, locked: Boolean): Boolean? = if (allow && locked) null else allow

    /**
     * A `share` (file, text, link) or `clipboard` Msg a PC relayed from a linked phone gets this phone's own trust for
     * that phone, like one posted over the phone link: control → refused, ask → prompt, full → accepted. null = no phone
     * trust applies: posted over the phone link ([direct], checked there already), from a paired PC, or from a device
     * that isn't a linked phone ([linkedTrust] null).
     */
    fun relayedShare(direct: Boolean, fromPairedPc: Boolean, linkedTrust: String?): Decision? =
        if (direct || fromPairedPc || linkedTrust == null) null else decide(linkedTrust, PhonePerm.SHARE, true)

    /** Perms the "Let my other phones control this phone" switch gates. */
    val CONTROLLED = setOf(PhonePerm.MEDIA, PhonePerm.SETTINGS, PhonePerm.LOCATION)

    /** Msg types a paired phone may post directly (`POST /api/msg`) and the permission each needs. */
    fun msgPerm(type: String): PhonePerm? = when (type) {
        // Ring is control: phones don't ring each other (PhoneScope); only PCs ring a phone.
        Msgs.CLIPBOARD, Msgs.SHARE, Msgs.PHONE_SHOT -> PhonePerm.SHARE
        // SYNC §3: media_sync → media; dnd_sync / sync_settings → the "control" level, mapped to media as on the PCs.
        SyncMsgs.MEDIA_SYNC, SyncMsgs.DND_SYNC, SyncMsgs.SYNC_SETTINGS -> PhonePerm.MEDIA
        // calendar_sync is PC-only; timers and focus are gone (Msgs.RETIRED): null, refused.
        else -> null
    }

    /**
     * Sync messages (SYNC §3) from a paired phone: full / control trust take part, "ask" doesn't (no Allow / Deny prompt
     * for background sync). Not gated by "Let my other phones control this phone": the receiver's own sync switches are
     * the opt-in.
     */
    fun decideSync(trust: String): Decision = if (decide(trust, PhonePerm.MEDIA, true) == Decision.ALLOW) Decision.ALLOW else Decision.DENY
}

/** Per-device tokens (PROTOCOL 19.2 applied to phones): 32 random bytes, base64url; stored hashed (incoming). */
object Tokens {
    private val random = SecureRandom()

    fun newToken(): String = Base64.getUrlEncoder().withoutPadding().encodeToString(ByteArray(32).also { random.nextBytes(it) })

    /** Lower-case hex SHA-256 of [token]. */
    fun hash(token: String): String = MessageDigest.getInstance("SHA-256").digest(token.toByteArray()).joinToString("") { "%02x".format(it) }

    fun sameHash(a: String, b: String): Boolean = MessageDigest.isEqual(a.toByteArray(), b.toByteArray())

    /** Plausible token shape (what we mint, or another phone's). */
    fun plausible(t: String?): Boolean = t != null && t.length in 32..128 && t.all { it.code < 128 && it.isLetterOrDigit() || it == '-' || it == '_' }
}

/**
 * Phone A's pairing QR (PHONE-LINK 2): `orbit://phone?v=1&id&name&tsIp&lanIp&port&pin&code`. [tsIp] is its Tailscale
 * IPv4 (empty without Tailscale), [lanIps] its home-network addresses (only when it serves there). [pin] pins its
 * TLS key; [code] is the 8-char one-time code (5 min, single use, 5 tries).
 */
data class PhonePairInfo(
    val id: String,
    val name: String,
    val tsIp: String,
    val lanIps: List<String>,
    val port: Int,
    val pin: String,
    val code: String,
) {
    val address: String get() = tsIp.ifEmpty { lanIps.firstOrNull().orEmpty() }
}

object PhonePairUri {
    private const val PREFIX = "orbit://phone"

    fun isPhone(uri: String): Boolean = uri.trim().startsWith(PREFIX, ignoreCase = true)

    fun build(p: PhonePairInfo): String = buildString {
        append("$PREFIX?v=1")
        append("&id=").append(enc(p.id))
        append("&name=").append(enc(p.name))
        append("&tsIp=").append(enc(p.tsIp))
        if (p.lanIps.isNotEmpty()) append("&lanIp=").append(enc(p.lanIps.joinToString(",")))
        append("&port=").append(p.port)
        append("&pin=").append(p.pin)
        append("&code=").append(p.code)
    }

    /** Null unless a well-formed v1 phone code: tailnet / private literals only, a valid pin and code. */
    fun parse(uri: String): PhonePairInfo? {
        val s = uri.trim()
        if (s.length > 2048 || !isPhone(s)) return null
        val rest = s.substring(PREFIX.length).removePrefix("/")
        if (!rest.startsWith("?")) return null
        val q = rest.removePrefix("?").substringBefore('#').split('&').filter { it.isNotEmpty() }.associate {
            dec(it.substringBefore('=')) to dec(if ('=' in it) it.substringAfter('=') else "")
        }
        if (q["v"] != "1") return null
        val id = q["id"]?.trim()?.takeIf { validId(it) } ?: return null
        val ts = q["tsIp"]?.trim().orEmpty().takeIf { it.isEmpty() || Tailnet.isTailscaleIpv4(it) } ?: return null
        val lan = Lan.privateIps(q["lanIp"].orEmpty().split(','))
        if (ts.isEmpty() && lan.isEmpty()) return null
        val pin = q["pin"]?.trim()?.takeIf { Pin.isValid(it) } ?: return null
        val code = PairCode.normalize(q["code"].orEmpty()).takeIf { PairCode.isValid(it) } ?: return null
        val port = q["port"]?.toIntOrNull()?.takeIf { it in 1..65535 } ?: PHONE_PORT
        val name = cleanName(q["name"]) ?: id
        return PhonePairInfo(id, name, ts, lan, port, pin, code)
    }

    fun validId(id: String): Boolean = id.length in 1..64 && id.none { it.isWhitespace() || it.isISOControl() }

    /** Display name: no control chars, ≤ 64 chars; null when nothing is left. */
    fun cleanName(n: String?): String? = n?.filterNot { it.isISOControl() }?.trim()?.take(64)?.takeIf { it.isNotEmpty() }

    private fun enc(s: String) = URLEncoder.encode(s, "UTF-8").replace("+", "%20")
    private fun dec(s: String): String = runCatching { URLDecoder.decode(s, "UTF-8") }.getOrDefault(s)
}

/**
 * `POST /api/pair` from phone B to phone A (PHONE-LINK 2): A's one-time [code]; B's identity, its own TLS [pin], where
 * A reaches it ([tsIp], [lanIp]) and [token] = the token B minted for A. A answers with its token for B.
 */
@Serializable
data class PhonePairRequest(
    val code: String,
    val id: String,
    val name: String,
    val pin: String,
    val token: String,
    val kind: String = Kinds.PHONE,
    val os: String = "android",
    val tsIp: String? = null,
    val lanIp: String? = null,
    val port: Int = PHONE_PORT,
)

@Serializable
data class PhonePairResponse(val token: String, val id: String, val name: String = "")

/**
 * `phone_action` Msg relayed through a PC when the direct link fails. [req] is the [ActionRequest] JSON exactly as signed;
 * [sig] = [RelaySig] over from, to, device, time, req with the sender's token for the target.
 */
@Serializable
data class PhoneRelayBody(val device: String, val req: String, val time: String, val sig: String)

/** `phone_action_result`: the target's answer to a relayed action (signed with its token for the requester). */
@Serializable
data class PhoneRelayResult(
    val actionId: String,
    val device: String,
    val action: String,
    val state: String,
    val message: String? = null,
    val error: String? = null,
    val location: Location? = null,
    val time: String,
    val sig: String = "",
) {
    fun signed(): String = listOf(actionId, device, action, state, message.orEmpty(), error.orEmpty(),
        location?.let { encodeJson(it) }.orEmpty()).joinToString("\n")
}

/**
 * Relay signatures: HMAC-SHA256 keyed with SHA-256(token) — the sender holds the token, the target its hash; the PC
 * in the middle has neither, so it can carry a control but not forge or alter one.
 */
object RelaySig {
    const val PHONE_ACTION = "phone_action"
    const val PHONE_ACTION_RESULT = "phone_action_result"
    /** Relayed requests older / newer than this are refused (clock skew + inbox delay). */
    const val MAX_AGE_MS = 10 * 60_000L

    fun sign(tokenHashHex: String, vararg parts: String): String {
        val key = hexBytes(tokenHashHex) ?: return ""
        val mac = Mac.getInstance("HmacSHA256").apply { init(SecretKeySpec(key, "HmacSHA256")) }
        val raw = mac.doFinal(("orbit-relay-v1\n" + parts.joinToString("\n")).toByteArray())
        return Base64.getUrlEncoder().withoutPadding().encodeToString(raw)
    }

    fun verify(tokenHashHex: String, sig: String, vararg parts: String): Boolean {
        val want = sign(tokenHashHex, *parts)
        return want.isNotEmpty() && MessageDigest.isEqual(want.toByteArray(), sig.toByteArray())
    }

    /** [time] (RFC3339) within [MAX_AGE_MS] of [nowMs]. */
    fun fresh(time: String, nowMs: Long): Boolean {
        val t = Times.parse(time)?.toEpochMilli() ?: return false
        return kotlin.math.abs(nowMs - t) <= MAX_AGE_MS
    }

    private fun hexBytes(h: String): ByteArray? {
        if (h.length != 64 || !h.all { it in '0'..'9' || it in 'a'..'f' }) return null
        return ByteArray(32) { i -> h.substring(i * 2, i * 2 + 2).toInt(16).toByte() }
    }
}

/**
 * Admits a relayed `phone_action` once: fresh, correctly signed, and its signature not seen before — the PC in the
 * middle can't replay a captured control (a toggle, a locate) within [RelaySig.MAX_AGE_MS] under a new Msg id.
 * Bounded by [max]; only the paired phone can mint new signatures, so nobody else can push old ones out.
 */
class RelayGuard(max: Int = 512) {
    private val seen = SeenIds(max)

    fun admit(tokenHashHex: String, sig: String, time: String, nowMs: Long, vararg parts: String): Boolean =
        RelaySig.fresh(time, nowMs) && RelaySig.verify(tokenHashHex, sig, *parts) && seen.add(sig)
}

/**
 * Left-behind between phones (PHONE-LINK 4), pure rules. Phone A alerts "B left behind?" when B was with A (same home
 * network, over Bluetooth, both on the same Wi-Fi name, or within [TOGETHER_M]) in the last [WINDOW_MS] and now
 * [LeftBehindSignals] says so: A more than [Alerts.LEFT_BEHIND_M] from B's last fix (or, B unreachable, from where they
 * were last together), A off the Wi-Fi they were on together, or both.
 */
object PhoneApart {
    const val TOGETHER_M = 100.0
    const val WINDOW_MS = 30 * 60_000L
    const val SNOOZE_MS = 60 * 60_000L

    /**
     * What A remembers about B. [togetherAt] epoch ms; [spot] = where they were last together (A's fix then); [wifi] /
     * [bssid] = A's Wi-Fi then.
     */
    @Serializable
    data class Memo(
        val togetherAt: Long? = null,
        val spot: Location? = null,
        val peerFix: Location? = null,
        val alertedAt: Long? = null,
        val snoozeUntil: Long? = null,
        val wifi: WifiPrint? = null,
        val bssid: String? = null,
    )

    enum class Verdict { NONE, WAIT, ALERT }

    /**
     * Together now: on the same home network (direct LAN link worked) or reached over Bluetooth ([sameLan]), both on
     * the same Wi-Fi name ([sameWifi]), or both fixes within [TOGETHER_M] (+ accuracy).
     */
    fun together(sameLan: Boolean, mine: Location?, peer: Location?, sameWifi: Boolean = false): Boolean {
        if (sameLan || sameWifi) return true
        if (mine == null || peer == null) return false
        val slack = ((mine.accuracyM ?: 0) + (peer.accuracyM ?: 0)).coerceAtMost(100)
        return Geo.distanceM(mine, peer) <= TOGETHER_M + slack
    }

    /** [m] updated with this observation; [wifi] / [bssid] = A's Wi-Fi now. */
    fun observe(
        m: Memo, nowMs: Long, together: Boolean, mine: Location?, peer: Location?,
        wifi: WifiPrint? = null, bssid: String? = null,
    ): Memo {
        var next = if (peer != null) m.copy(peerFix = peer) else m
        if (together) next = next.copy(togetherAt = nowMs, spot = mine ?: peer ?: next.spot, alertedAt = null, wifi = wifi, bssid = bssid)
        return next
    }

    /**
     * Verdict for [m] at [nowMs]: [reachable] = B answered just now; [mine] = A's fix (null = none yet: WAIT when a fix
     * could decide it); [wifi] = A's Wi-Fi now against [Memo.wifi]. Never alerts twice for one separation, nor while
     * snoozed.
     */
    fun verdict(
        m: Memo, nowMs: Long, reachable: Boolean, together: Boolean, mine: Location?,
        wifi: LeftBehindSignals.Wifi = LeftBehindSignals.Wifi.UNKNOWN,
    ): Verdict = assess(m, nowMs, reachable, together, mine, wifi).first

    /** [verdict] with the [LeftBehindSignals] assessment behind it (null when no rule applies). */
    fun assess(
        m: Memo, nowMs: Long, reachable: Boolean, together: Boolean, mine: Location?,
        wifi: LeftBehindSignals.Wifi = LeftBehindSignals.Wifi.UNKNOWN, what: String = "it", wifiLabel: String? = null,
    ): Pair<Verdict, LeftBehindSignals.Assessment?> {
        val at = m.togetherAt ?: return Verdict.NONE to null
        if (together || nowMs - at > WINDOW_MS) return Verdict.NONE to null
        if (m.alertedAt != null && m.alertedAt >= at) return Verdict.NONE to null
        if (m.snoozeUntil != null && nowMs < m.snoozeUntil) return Verdict.NONE to null
        val ref = if (reachable) m.peerFix else m.spot ?: m.peerFix
        // B still answers but shares no location: both may have left the Wi-Fi together (B over Tailscale or mobile
        // data), so A leaving it says nothing about B.
        if (ref == null && (reachable || wifi != LeftBehindSignals.Wifi.LEFT)) return Verdict.NONE to null
        val a = LeftBehindSignals.decide(LeftBehindSignals.Signals(
            what = what, wifi = wifi, wifiLabel = wifiLabel,
            distanceM = if (ref != null && mine != null) Geo.distanceM(ref, mine) else null,
            accuracyM = mine?.accuracyM, sinceMs = nowMs - at,
        ))
        return (if (a.decision == LeftBehindSignals.Decision.LEFT_BEHIND) Verdict.ALERT else Verdict.WAIT) to a
    }
}
