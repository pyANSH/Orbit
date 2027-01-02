// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import java.time.Instant
import java.time.OffsetDateTime
import java.time.temporal.ChronoUnit

// Wire models of docs/PROTOCOL.md section 3 . Optional fields are nullable and omitted
// when null (explicitNulls = false). Lists default to empty; a JSON `null` list (Go nil slice) is coerced to empty.

const val DEFAULT_PORT = 17800

val OrbitJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    encodeDefaults = true
    coerceInputValues = true
}

inline fun <reified T> encodeJson(value: T): String = OrbitJson.encodeToString(value)
inline fun <reified T> decodeJsonOrNull(text: String?): T? =
    text?.let { runCatching { OrbitJson.decodeFromString<T>(it) }.getOrNull() }
inline fun <reified T> decodeJsonOrNull(bytes: ByteArray?): T? = bytes?.let { decodeJsonOrNull<T>(it.decodeToString()) }

@Serializable
data class Battery(val level: Int = 0, val charging: Boolean = false, val plugged: Boolean = false)

/** PROTOCOL "Network". type: wifi | ethernet | cellular | vpn | none | unknown. */
@Serializable
data class NetInfo(
    val type: String = "unknown",
    val ssid: String? = null,
    val signal: Int? = null,
    val lanIp: String? = null,
    val tailscaleIp: String? = null,
    val latencyMs: Int? = null,
)

@Serializable
data class WakeInfo(val mac: String = "", val broadcast: String? = null, val iface: String? = null)

/** PROTOCOL 9 "Location". source: gps | network | windows | disconnect. */
@Serializable
data class Location(
    val lat: Double,
    val lon: Double,
    val accuracyM: Int? = null,
    val time: String? = null,
    val source: String? = null,
) {
    /** `https://maps.google.com/?q=lat,lon` — opens in any browser or the Maps app. */
    val mapsUrl: String get() = "https://maps.google.com/?q=$lat,$lon"
    /** `geo:` URI with a pin, for Android map apps. */
    val geoUri: String get() = "geo:$lat,$lon?q=$lat,$lon"
}

@Serializable
data class Accessory(
    val id: String,
    val name: String = "",
    val kind: String = "other",
    val battery: Battery? = null,
    val connected: Boolean = false,
    /** Where the phone was when it last disconnected (v1.1). */
    val location: Location? = null,
    /** RFC3339, last time it was seen connected (v1.1). */
    val lastConnected: String? = null,
    /** v3: the host can ring it now (a plain Bluetooth tag in range, PHONE-LINK 5); omitted = by kind. */
    val ring: Boolean? = null,
    /** "findhub" for a Find Hub tag the phone only lists (PHONE-LINK 5, [Tags.SOURCE_FIND_HUB]); omitted otherwise. */
    val source: String? = null,
)

@Serializable
data class CustomAction(val id: String, val label: String = "")

@Serializable
data class Status(
    val id: String,
    val name: String = "",
    val hostname: String? = null,
    val kind: String = "pc",
    val os: String? = null,
    val version: String? = null,
    val battery: Battery? = null,
    val network: NetInfo? = null,
    val wake: List<WakeInfo> = emptyList(),
    val accessories: List<Accessory> = emptyList(),
    val uptimeSec: Long? = null,
    val actions: List<String> = emptyList(),
    val customActions: List<CustomAction> = emptyList(),
    val dryRun: Boolean = false,
    val location: Location? = null,
    val time: String? = null,
    // --- v1.4 (PROTOCOL 16) ---
    val pending: PendingAction? = null,
    val keepAwake: Boolean? = null,
    val volume: Volume? = null,
    // --- v1.5 (PROTOCOL 18) ---
    /** Older agents: the system's power saver. 6.x agents send it equal to [orbitSaver]. */
    val powerSaver: Boolean? = null,
    /** PROTOCOL 18: Orbit power saver is on there; [orbitSaverWhy] "hand" or "battery" (it turned on by itself). */
    val orbitSaver: Boolean? = null,
    val orbitSaverWhy: String? = null,
    // --- PROTOCOL 18.1 ---
    /** Gaming mode is on; [gamingUntil] (RFC3339) = switched on by hand until then, null while on = a full-screen game. */
    val gaming: Boolean? = null,
    val gamingUntil: String? = null,
    // --- v2.2 (PROTOCOL 20.3) ---
    /** How else this PC can be reached (home network, Bluetooth); null from older agents. */
    val connect: ConnectInfo? = null,    // --- v2.5 (PROTOCOL 22.1) ---
    /** What this PC is playing; null when nothing has a media session (or an older agent). */
    val media: Media? = null,
    // --- v3.1 phone link (PHONE-LINK 3): a phone's own server ---
    val soundMode: String? = null,
    @Serializable(with = DndFlagSerializer::class) val dnd: Boolean? = null,
    val torch: Boolean? = null,
    val caps: List<String> = emptyList(),
    // --- v3.1 sync (docs/SYNC.md §4) ---
    /** Orbit can switch this device's DND (phones: Do Not Disturb access granted). */
    val dndSettable: Boolean? = null,
    /** PCs only: the device whose DND this PC follows by keeping its toasts quiet. */
    val dndFollowing: String? = null,
    // --- PROTOCOL 53 ---
    /** Coding mode of this PC; null when its Coding mode feature is off (or an older agent). */
    val codingMode: CodingMode? = null,
)

/**
 * PROTOCOL 53 `codingMode` (Status and agent Devices). [source] auto | manual | test | pause; [until] / [pausedUntil]
 * RFC3339; [schedule] auto | manual | off; [watts] / [costToday] only with a power meter.
 */
@Serializable
data class CodingMode(
    val on: Boolean = false,
    val source: String? = null,
    val until: String? = null,
    val schedule: String? = null,
    val pausedUntil: String? = null,
    val pausedBy: String? = null,
    val watts: Double? = null,
    val costToday: Double? = null,
    val currency: String? = null,
    val needsAdmin: Boolean? = null,
    /** "on" / "off" while a hand choice holds (auto waits for it to end), until [handUntil]. */
    val hand: String? = null,
    val handUntil: String? = null,
    /** Auto mode turns it on at this time if nobody touches the PC until then. */
    val autoAt: String? = null,
    /** No input on the PC since then (absent under a minute); Orbit takes the user as away since [awaySince]. */
    val idleSince: String? = null,
    val awaySince: String? = null,
) {
    val untilInstant: Instant? get() = Times.parse(until)
    val pausedUntilInstant: Instant? get() = Times.parse(pausedUntil)
    val handUntilInstant: Instant? get() = Times.parse(handUntil)
    val autoAtInstant: Instant? get() = Times.parse(autoAt)
    val idleSinceInstant: Instant? get() = Times.parse(idleSince)
    val awaySinceInstant: Instant? get() = Times.parse(awaySince)
}

/** PROTOCOL 16 `Status.pending`: [at] RFC3339 when the delayed [action] fires. */
@Serializable
data class PendingAction(val action: String = "", val at: String? = null) {
    val atInstant: Instant? get() = Times.parse(at)
}

/**
 * PROTOCOL 26.6 `Status.upcoming`: a routine about to run on that PC. [pending] names the device whose own `pending`
 * timer this is (that device shows it already); [idle]: it waits for the PC to stay untouched, so input moves it.
 */
@Serializable
data class Upcoming(
    val rule: String = "",
    val name: String = "",
    val what: String = "",
    val at: String? = null,
    val idle: Boolean = false,
    val pending: String? = null,
) {
    val atInstant: Instant? get() = Times.parse(at)
}

/** PROTOCOL 16 `Status.volume` (default render endpoint). */
@Serializable
data class Volume(val level: Int = 0, val muted: Boolean = false)

@Serializable
data class Report(
    val id: String,
    val name: String,
    val kind: String = "phone",
    val os: String = "android",
    val version: String? = null,
    val battery: Battery? = null,
    val network: NetInfo = NetInfo(),
    val accessories: List<Accessory> = emptyList(),
    /** Last known location, only when the location permission is granted (v1.1). */
    val location: Location? = null,
    /** This phone's Bluetooth name (v1.2): agents use it to tell when the phone is connected to them over Bluetooth. */
    val btName: String? = null,
    /** true when the phone can share SMS and calls (v1.2); omitted otherwise. */
    val telephony: Boolean? = null,
    val time: String = Times.now(),
    /** v2.5 (PROTOCOL 22.1): the active media session; [Media.art] omitted when unchanged (= keep). */
    val media: Media? = null,
    /** v3.1 (SYNC §4): this phone's Do Not Disturb is on; omitted when unknown. */
    @Serializable(with = DndFlagSerializer::class) val dnd: Boolean? = null,
    /** v3.1 (SYNC §4): true while Orbit has Do Not Disturb access here (a PC may then switch it with `dnd_set`). */
    val dndSettable: Boolean? = null,
    /**
     * SWITCHES B (PROTOCOL 11.1): true in the one short report a phone sends as Orbit is turned off on it, so the PCs
     * show it as off at once; omitted otherwise. An older PC ignores the field.
     */
    val off: Boolean? = null,
    /**
     * CTRL-CONTRACT 2: whether a PC can control this phone through the Orbit app (its Accessibility service "Control from
     * your PC"). A report without it comes from an older app.
     */
    val control: ControlCaps? = null,
    /** This app has the live call screen ([LiveCallView]): the PC may also invite it without ringing. Older apps omit it. */
    val liveCalls: Boolean? = null,
)

@Serializable
data class Device(
    val id: String,
    val name: String = "",
    val kind: String = "other",
    val os: String? = null,
    /** self | agent | report | tailscale | manual | accessory */
    val source: String = "",
    val agent: Boolean = false,
    val online: Boolean = false,
    val lastSeen: String? = null,
    val host: String? = null,
    val dns: String? = null,
    val port: Int? = null,
    val battery: Battery? = null,
    val network: NetInfo? = null,
    val parentId: String? = null,
    val connected: Boolean? = null,
    val wake: WakeInfo? = null,
    val actions: List<String> = emptyList(),
    val customActions: List<CustomAction> = emptyList(),
    val note: String? = null,
    val hidden: Boolean = false,
    val updatedAt: String? = null,
    val location: Location? = null,
    val lastConnected: String? = null,
    // --- v1.4 (PROTOCOL 16), agents only; older agents omit them ---
    /** Delayed power action scheduled on the agent. */
    val pending: PendingAction? = null,
    val keepAwake: Boolean? = null,
    val volume: Volume? = null,
    // --- v1.5 (PROTOCOL 18) ---
    /** Older agents: the system's power saver. 6.x agents send it equal to [orbitSaver]. */
    val powerSaver: Boolean? = null,
    /** PROTOCOL 18: Orbit power saver is on there; [orbitSaverWhy] "hand" or "battery" (it turned on by itself). */
    val orbitSaver: Boolean? = null,
    val orbitSaverWhy: String? = null,
    // --- PROTOCOL 18.1 ---
    /** Gaming mode is on; [gamingUntil] (RFC3339) = switched on by hand until then, null while on = a full-screen game. */
    val gaming: Boolean? = null,
    val gamingUntil: String? = null,
    // --- v2.5 (PROTOCOL 22.1): agents and phones ---
    val media: Media? = null,
    // --- v3 (V3-API 3) ---
    /** What this device can do (power, wake, media, volume, ring, send, remote, screen, calls, notify). */
    val caps: List<String> = emptyList(),
    /** Paired device trust level: full | control | ask (only on paired devices). */
    val trust: String? = null,
    /** The action id the tile shows as its one button. */
    val primary: String? = null,
    // --- v3.1 phone link (PHONE-LINK 3): phones only, from the phone's own server ---
    /** Ringer mode: ring | vibrate | silent ([SoundModes]). */
    val soundMode: String? = null,
    /** Do Not Disturb is on (an interim `{on,…}` object is accepted too). */
    @Serializable(with = DndFlagSerializer::class) val dnd: Boolean? = null,
    /** Flashlight is on. */
    val torch: Boolean? = null,
    // --- v3.1 sync (docs/SYNC.md §4) ---
    /** Orbit can switch this device's DND (the dashboard's switch / `dnd_set`). */
    val dndSettable: Boolean? = null,
    /** PCs only: the device whose DND this PC follows (it can't switch Windows' DND itself). */
    val dndFollowing: String? = null,
    // --- PROTOCOL 53: agents only, while their Coding mode feature is on ---
    val codingMode: CodingMode? = null,
    // --- PROTOCOL 26.6: agents only, the routines about to run there, soonest first ---
    val upcoming: List<Upcoming> = emptyList(),
) {
    val isAccessory: Boolean get() = parentId != null || source == "accessory"
    val isSelf: Boolean get() = source == "self"
    val canWake: Boolean get() = !wake?.mac.isNullOrBlank()
    val lastSeenAt: Instant? get() = Times.parse(lastSeen)
    val updatedAtInstant: Instant? get() = Times.parse(updatedAt)
}

@Serializable
data class DevicesResponse(val self: String = "", val devices: List<Device> = emptyList(), val time: String? = null)

@Serializable
data class Ping(
    val app: String = "",
    val proto: Int = 0,
    val id: String = "",
    val name: String = "",
    val kind: String = "",
    val os: String = "",
    val version: String = "",
)

/** [value]: `volume_set` level 0..100 (PROTOCOL 16), omitted otherwise. */
@Serializable
data class ActionRequest(
    val action: String,
    val delaySec: Int = 0,
    val value: Int? = null,
    /** v3 (V3-API 2): client-generated id echoed in `action` events. */
    val actionId: String? = null,
    // --- v3.1 phone link (PHONE-LINK 3) ---
    /** `sound_mode`: ring | vibrate | silent. */
    val mode: String? = null,
    /** `dnd`, `torch`, `mute`: on / off. */
    val on: Boolean? = null,
    /** `media_seek`. */
    val positionMs: Long? = null,
    /** `coding_on` / `coding_off` (PROTOCOL 53): "HH:MM", or "auto" to hand it back to the schedule. */
    val until: String? = null,
)

@Serializable
data class ActionResult(val ok: Boolean = false, val action: String? = null, val message: String? = null)

@Serializable
data class WolRequest(val mac: String, val broadcast: String? = null)

@Serializable
data class ErrorBody(val error: String? = null)

/** RFC3339 helpers. Agents send UTC ("Z"), possibly with fractional seconds; offsets are accepted too. */
object Times {
    fun parse(s: String?): Instant? =
        if (s.isNullOrBlank()) null else runCatching { OffsetDateTime.parse(s).toInstant() }.getOrNull()

    fun format(instant: Instant): String = instant.truncatedTo(ChronoUnit.SECONDS).toString()
    fun now(): String = format(Instant.now())
    fun formatMillis(epochMs: Long): String = format(Instant.ofEpochMilli(epochMs))
}
