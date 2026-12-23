// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable

// Home (PROTOCOL 54) on a phone: a PC's smart devices, cameras, scenes and motion clips, all through that PC's
// authenticated API (GET /api/home/state and the control routes paired devices may use). The phone never talks to a
// device or camera itself and never sees a camera's address, user or password: the PC leaves them out of /state.

/** GET /api/home/state: the PC's Home, trimmed for phones (hidden items, secrets and data points left out). */
@Serializable
data class HomeView(
    val on: Boolean = false,
    val running: Boolean = false,
    val pc: String = "",
    val error: String? = null,
    val devices: List<HomeDevice> = emptyList(),
    val cameras: List<HomeCamera> = emptyList(),
    val scenes: List<HomeScene> = emptyList(),
    /** How many clips the PC keeps (the list itself is GET /api/home/clips). */
    val clips: Int = 0,
)

/** One smart device. [kind] is one of [SmartHome.KINDS]; [armed] only for sensors. */
@Serializable
data class HomeDevice(
    val id: String,
    val name: String = "",
    val category: String? = null,
    val product: String? = null,
    val kind: String = SmartHome.OTHER,
    val cloud: Boolean? = null,
    val hidden: Boolean? = null,
    val armed: Boolean? = null,
    val hasKey: Boolean = false,
    val state: HomeDeviceState? = null,
    /** Where it comes from: null Tuya, "hue" a Hue bridge, "ha" Home Assistant (PROTOCOL 54.8, 54.9). */
    val source: String? = null,
    val ref: String? = null,
    /** Shown, not switched (a Home Assistant reading, an unknown domain). */
    val readOnly: Boolean? = null,
    /** Turning it off asks the user first (PROTOCOL 54.13); set on the PC. */
    val protected: Boolean? = null,
)

/** An inverter or UPS's readouts (PROTOCOL 54.10); null fields weren't reported. [mode] mains | battery | bypass. */
@Serializable
data class HomeInverter(
    val mode: String? = null,
    val onBattery: Boolean? = null,
    val battery: Int? = null,
    val loadW: Double? = null,
    val loadPct: Int? = null,
    val inputV: Double? = null,
    val outputV: Double? = null,
    val charging: Boolean? = null,
    val charge: String? = null,
)

/** A device's last known state. [temp] 0 warm … 100 cool; [sensor] motion | still | open | closed | alarm | normal. */
@Serializable
data class HomeDeviceState(
    val id: String = "",
    val online: Boolean = false,
    val on: Boolean? = null,
    val brightness: Int? = null,
    val temp: Int? = null,
    val color: HomeColor? = null,
    val mode: String? = null,
    val power: Double? = null,
    val sensor: String? = null,
    val battery: Int? = null,
    val via: String? = null,
    val at: String? = null,
    val error: String? = null,
    /** A cover: 0 closed … 100 open. */
    val position: Int? = null,
    val locked: Boolean? = null,
    /** A thermostat's target and the temperature it reads. */
    val target: Double? = null,
    val current: Double? = null,
    /** A reading in words ("21.5 °C", "Cooling"). */
    val text: String? = null,
    val inverter: HomeInverter? = null,
)

@Serializable
data class HomeColor(val h: Int = 0, val s: Int = 0, val v: Int = 0)

/**
 * POST /api/home/devices/{id}/control. Only the fields set are sent (OrbitJson leaves nulls out); [toggle] false is
 * the default and so is sent as false, which the PC reads as "don't toggle".
 */
@Serializable
data class HomeCommand(
    val on: Boolean? = null,
    val toggle: Boolean = false,
    val brightness: Int? = null,
    val temp: Int? = null,
    val color: HomeColor? = null,
    val mode: String? = null,
    val position: Int? = null,
    val locked: Boolean? = null,
    val target: Double? = null,
    /** The user agreed to turn off a protected device (PROTOCOL 54.13); without it the PC answers 409. */
    val confirm: Boolean? = null,
)

/** A stream of a camera: an RFC 6381 [codec] ("avc1.640033", "hvc1.1.2.H150.90") and its size. */
@Serializable
data class HomeStream(val codec: String = "", val width: Int = 0, val height: Int = 0)

/** A camera's motion watch: [last] / [since] RFC 3339. */
@Serializable
data class HomeMotion(
    val watching: Boolean = false,
    val motion: Boolean = false,
    val last: String? = null,
    val since: String? = null,
    val error: String? = null,
)

/** One camera. [live] is what GET /api/home/cameras/{id}/live sends by default (the sub stream). */
@Serializable
data class HomeCamera(
    val id: String,
    val name: String = "",
    val model: String? = null,
    val armed: Boolean = false,
    val ptz: Boolean = false,
    val snapshot: Boolean = false,
    val record: String? = null,
    val live: HomeStream? = null,
    val main: HomeStream? = null,
    val motion: HomeMotion = HomeMotion(),
)

@Serializable
data class HomeScene(val id: String, val name: String = "")

/** POST /api/home/scenes/{id}/run. */
@Serializable
data class HomeSceneResult(val ok: Boolean = false, val done: Int = 0, val total: Int = 0, val message: String? = null)

/** One recording. [id] = "camera/name"; [start] RFC 3339; [live] = still being written. */
@Serializable
data class HomeClip(
    val id: String = "",
    val camera: String = "",
    val name: String = "",
    val start: String = "",
    val seconds: Double = 0.0,
    val bytes: Long = 0,
    val codec: String = "",
    val width: Int? = null,
    val height: Int? = null,
    val live: Boolean? = null,
    val uploaded: Boolean? = null,
)

@Serializable
data class HomeClips(val clips: List<HomeClip> = emptyList())

/** POST /api/home/cameras/{id}/ptz: a move ([pan] / [tilt] / [zoom] -1..1) or [stop]. */
@Serializable
data class HomePtz(val pan: Double? = null, val tilt: Double? = null, val zoom: Double? = null, val stop: Boolean? = null)

object SmartHome {
    const val LIGHT = "light"
    const val PLUG = "plug"
    const val SWITCH = "switch"
    const val FAN = "fan"
    const val AC = "ac"
    const val COVER = "cover"
    const val LOCK = "lock"
    const val SCENE = "scene"
    const val INVERTER = "inverter"
    const val SENSOR = "sensor"
    const val READING = "reading"
    const val OTHER = "other"

    /** The order kinds are listed in, with their headings. */
    val KINDS: List<Pair<String, String>> = listOf(
        INVERTER to "Inverters", LIGHT to "Lights", PLUG to "Plugs", SWITCH to "Switches", FAN to "Fans", AC to "Air conditioners",
        COVER to "Blinds and covers", LOCK to "Locks", SCENE to "Hue and Home Assistant scenes", SENSOR to "Sensors",
        READING to "Readings", OTHER to "Other",
    )

    /** How often the open Home screen asks again when no "home" event says something changed. */
    const val POLL_MS = 5_000L

    /** PTZ speed of a press on an arrow (the PC stops it on release). */
    const val PTZ_SPEED = 0.5

    /**
     * The PC offers Home: its live config lists the features off there ([off], null = not heard yet) without "home".
     * A PC older than Home doesn't list it either, but it doesn't send `onFeatures`, so [LiveConfig] counts Home as
     * off there.
     */
    fun offered(off: Set<String>?): Boolean = off != null && Features.HOME !in off

    /** Devices grouped by kind in [KINDS] order (an unknown kind goes under Other), each group by name. */
    fun groups(devices: List<HomeDevice>): List<Pair<String, List<HomeDevice>>> {
        val known = KINDS.map { it.first }.toSet()
        val by = devices.filter { it.hidden != true }.groupBy { if (it.kind in known) it.kind else OTHER }
        return KINDS.mapNotNull { (k, label) -> by[k]?.sortedBy { it.name.lowercase() }?.let { label to it } }
    }

    /** Whether a device has an on/off switch (and can be a routine's "switch a device"): not sensors, readings,
     *  inverters, locks, scenes or read-only devices. */
    fun switchable(d: HomeDevice): Boolean = d.readOnly != true && d.kind !in setOf(SENSOR, READING, INVERTER, LOCK, SCENE)

    /** [cmd] would turn off the protected [d] without the user's say (PROTOCOL 54.13): ask first, then send it with confirm. */
    fun needsConfirm(d: HomeDevice, cmd: HomeCommand): Boolean =
        d.protected == true && d.readOnly != true && cmd.confirm != true && (cmd.on == false || cmd.toggle && d.state?.on == true)

    /** The PC refused a command because the device is protected (409 with "is protected"): ask, then send it again. */
    fun protectedRefusal(code: Int, message: String): Boolean = code == 409 && message.contains("is protected")

    /** The warning's words. */
    fun protectedTitle(d: HomeDevice): String = "${d.name.ifEmpty { "This device" }} is protected"
    const val PROTECTED_TEXT = "Turn it off anyway?"

    /** Where a device comes from, for its line: "Hue", "Home Assistant", or null (Tuya). */
    fun sourceLabel(d: HomeDevice): String? = when (d.source) {
        "hue" -> "Hue"
        "ha" -> "Home Assistant"
        else -> null
    }

    private fun n1(v: Double): String = String.format(java.util.Locale.ROOT, "%.1f", v).removeSuffix(".0")

    /** One line under a device's name: its state, or why it can't be reached. */
    fun line(d: HomeDevice): String {
        val s = d.state ?: return "No state yet"
        s.error?.takeIf { it.isNotBlank() }?.let { return it }
        if (!s.online) return "Offline"
        val parts = mutableListOf<String>()
        when (d.kind) {
            SENSOR -> {
                s.sensor?.let { parts += sensorLabel(it) } ?: s.text?.let { parts += it }
                if (d.armed == true) parts += "armed"
            }
            INVERTER -> {
                val inv = s.inverter
                inv?.mode?.let { parts += modeLabel(it) }
                inv?.battery?.let { parts += "battery $it%" }
                inv?.loadW?.let { parts += "${n1(it)} W" } ?: inv?.loadPct?.let { parts += "load $it%" }
                if (inv?.charging == true) parts += "charging"
            }
            COVER -> s.position?.let { parts += when { it <= 0 -> "Closed"; it >= 100 -> "Open"; else -> "$it% open" } } ?: s.text?.let { parts += it }
            LOCK -> s.locked?.let { parts += if (it) "Locked" else "Unlocked" } ?: s.text?.let { parts += it }
            SCENE -> parts += s.text ?: "Tap to run"
            READING, OTHER -> s.text?.let { parts += it } ?: s.on?.let { parts += if (it) "On" else "Off" }
            else -> {
                if (d.kind == AC && (s.target != null || s.current != null)) {
                    parts += if (s.on == false) "Off" else s.mode?.let(::words) ?: "On"
                    if (s.on != false) s.target?.let { parts += "set ${n1(it)}°" }
                    s.current?.let { parts += "now ${n1(it)}°" }
                } else {
                    s.on?.let { parts += if (it) "On" else "Off" }
                    if (s.on == true && s.brightness != null && d.kind == LIGHT) parts += "${s.brightness}%"
                    s.power?.let { parts += "${n1(it)} W" }
                }
            }
        }
        if (d.kind != INVERTER) s.battery?.let { parts += "battery $it%" }
        sourceLabel(d)?.let { parts += it }
        return parts.joinToString(" · ").ifEmpty { "Online" }
    }

    fun modeLabel(mode: String): String = when (mode) {
        "battery" -> "On battery"
        "bypass" -> "Bypass"
        "mains" -> "Mains"
        else -> words(mode)
    }

    /** An inverter's readouts as label to value, in the order the screen lists them. */
    fun inverterLines(inv: HomeInverter?): List<Pair<String, String>> {
        inv ?: return emptyList()
        val out = mutableListOf<Pair<String, String>>()
        inv.mode?.let { out += "Power" to if (it == "battery") "On battery (power cut)" else modeLabel(it) }
        inv.battery?.let { out += "Battery" to "$it%" }
        if (inv.charging != null || inv.charge != null) {
            val yes = if (inv.charging == true) "Yes" else "No"
            out += "Charging" to (inv.charge?.let { "$yes · $it" } ?: yes)
        }
        listOfNotNull(inv.loadW?.let { "${n1(it)} W" }, inv.loadPct?.let { "$it%" }).takeIf { it.isNotEmpty() }?.let { out += "Load" to it.joinToString(" · ") }
        inv.inputV?.let { out += "Input" to "${n1(it)} V" }
        inv.outputV?.let { out += "Output" to "${n1(it)} V" }
        return out
    }

    /** "heat_cool" → "Heat cool". */
    fun words(s: String): String = s.replace('_', ' ').replaceFirstChar { it.uppercase() }

    /** A thermostat's next target a half degree [up] or down. */
    fun nudge(target: Double, up: Boolean): Double = Math.round((target + if (up) 0.5 else -0.5) * 2) / 2.0

    fun sensorLabel(s: String): String = when (s) {
        "motion" -> "Motion"
        "still" -> "No motion"
        "open" -> "Open"
        "closed" -> "Closed"
        "alarm" -> "Alarm"
        "normal" -> "Normal"
        else -> s.replaceFirstChar { it.uppercase() }
    }

    /** A camera's motion line: "Motion now", "Watching", or the watch's error. */
    fun motionLine(c: HomeCamera): String = when {
        !c.motion.error.isNullOrBlank() -> c.motion.error
        c.motion.motion -> "Motion now"
        !c.armed -> "Not armed"
        c.motion.watching -> "Watching for motion"
        else -> "Not watching"
    }

    /** H.264 (the only codec the phone's live view decodes): "avc1.…" / "avc3.…". */
    fun isH264(codec: String?): Boolean = codec.orEmpty().lowercase().let { it.startsWith("avc1") || it.startsWith("avc3") || it == "h264" }

    // Paths of the routes a phone uses; ids are escaped as path segments.

    const val STATE = "/api/home/state"
    fun controlPath(id: String) = "/api/home/devices/${seg(id)}/control"
    fun scenePath(id: String) = "/api/home/scenes/${seg(id)}/run"
    fun armPath(id: String) = "/api/home/cameras/${seg(id)}/arm"
    fun ptzPath(id: String) = "/api/home/cameras/${seg(id)}/ptz"
    fun livePath(id: String) = "/api/home/cameras/${seg(id)}/live"
    fun clipsPath(camera: String? = null) = "/api/home/clips" + (camera?.let { "?camera=${OrbitApi.queryEscape(it)}" } ?: "")

    /** The clip's own path, from its id "camera/name" (null when the id isn't that). */
    fun clipPath(c: HomeClip): String? {
        val cam = c.camera.ifEmpty { c.id.substringBefore('/', "") }
        val name = c.name.ifEmpty { c.id.substringAfter('/', "") }
        if (cam.isEmpty() || name.isEmpty()) return null
        return "/api/home/clips/${seg(cam)}/${seg(name)}"
    }

    /** "HH:mm · 42 s · 3.1 MB" for a clip list row (the date goes in the heading). */
    fun clipLine(c: HomeClip, time: String): String = listOfNotNull(
        time.ifEmpty { null },
        duration(c.seconds.toLong()),
        c.bytes.takeIf { it > 0 }?.let { Format.bytes(it) },
        "recording".takeIf { c.live == true },
    ).joinToString(" · ")

    /** "42 s", "3 min 05 s", "1 h 02 min". */
    fun duration(sec: Long): String {
        val s = sec.coerceAtLeast(0)
        return when {
            s < 60 -> "$s s"
            s < 3600 -> "${s / 60} min ${"%02d".format(s % 60)} s"
            else -> "${s / 3600} h ${"%02d".format((s % 3600) / 60)} min"
        }
    }

    private fun seg(s: String): String = OrbitApi.pathEscape(s)
}
