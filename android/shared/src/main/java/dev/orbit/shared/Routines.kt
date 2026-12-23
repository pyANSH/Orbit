// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull

// Routines: a PC's rules (PROTOCOL 26, GET / PUT /api/rules) as the phone shows and edits them, with the Home kinds
// (PROTOCOL 54). A rule stays the JSON object the PC sent: the phone changes only the fields it edits and never drops
// one it doesn't know, so a rule written by a newer PC survives a save from this phone.

object Routines {
    // Triggers.
    const val LEAVE_HOME = "leave_home"
    const val ARRIVE_HOME = "arrive_home"
    const val ACTIVE_ON = "active_on"
    const val BATTERY_BELOW = "battery_below"
    const val BATTERY_FULL = "battery_full"
    const val ACC_CONNECTED = "accessory_connected"
    const val ACC_DISCONNECTED = "accessory_disconnected"
    const val TIME = "time"
    const val CAMERA_MOTION = "camera_motion"
    const val SENSOR = "sensor"
    const val DEVICE_STATE = "device_state"
    const val INVERTER = "inverter"

    // Conditions.
    const val PC_IDLE = "pc_idle"
    const val BETWEEN = "between"
    const val AFTER_DARK = "after_dark"
    const val NOBODY_HOME = "nobody_home"
    const val SOMEONE_HOME = "someone_home"
    const val CODING_ON = "coding_on"

    // Actions.
    const val DEVICE = "device"
    const val SCENE = "scene"
    const val ISLAND_ALERT = "island_alert"
    const val PAUSE_MEDIA = "pause_media"
    const val NOTIFS_HERE = "notifications_here"
    const val LEFT_BEHIND = "left_behind_alerts"
    const val HOME_DEVICE = "home_device"
    const val HOME_SCENE = "home_scene"
    const val CAMERA_ARM = "camera_arm"
    const val SENSOR_ARM = "sensor_arm"
    const val WAIT = "wait"
    const val NOTIFY_PHONE = "notify_phone"

    /** What the phone's editor offers as a new trigger, condition and action (the others are shown, kept, not made). */
    val NEW_TRIGGERS = listOf(LEAVE_HOME, ARRIVE_HOME, CAMERA_MOTION, SENSOR, DEVICE_STATE, INVERTER)

    /** What an inverter trigger waits for (PROTOCOL 54.10), with the words the editor shows. */
    val INVERTER_KINDS = listOf("on_battery" to "Power cut", "on_mains" to "Power back", "battery_below" to "Battery low")

    /** Battery levels the editor offers for battery_below. */
    val INVERTER_LEVELS = listOf(20, 30, 50)
    val NEW_CONDITIONS = listOf(NOBODY_HOME, SOMEONE_HOME, AFTER_DARK, CODING_ON)
    val NEW_ACTIONS = listOf(CAMERA_ARM, SENSOR_ARM, HOME_DEVICE, HOME_SCENE, WAIT, NOTIFY_PHONE)

    /** Sensor states a `sensor` trigger can wait for ("" = any change). */
    val SENSOR_KINDS = listOf("", "motion", "open", "closed", "alarm", "clear")

    const val MAX_WAIT_SEC = 3600
    const val MAX_NOTIFY = 200
    const val MAX_NAME = 64
    const val MAX_CONDITIONS = 8
    const val MAX_ACTIONS = 20

    /** Names of the things a rule points at, for its labels; null = unknown (the label then says so in general). */
    fun interface Names {
        fun of(id: String): String?
    }

    // ---- reading and writing the list -------------------------------------------------------------------------

    /** The rules of a GET / PUT /api/rules answer (`{"rules":[…]}`); malformed entries are left out. */
    fun parse(text: String?): List<JsonObject> {
        val root = runCatching { OrbitJson.parseToJsonElement(text ?: "") }.getOrNull() as? JsonObject ?: return emptyList()
        return (root["rules"] as? JsonArray).orEmpty().mapNotNull { it as? JsonObject }
    }

    /** The PUT /api/rules body for [rules], each exactly as given. */
    fun encode(rules: List<JsonObject>): String = JsonObject(mapOf("rules" to JsonArray(rules))).toString()

    fun id(r: JsonObject): String = r.s("id")
    fun name(r: JsonObject): String = r.s("name")
    fun enabled(r: JsonObject): Boolean = (r["enabled"] as? JsonPrimitive)?.booleanOrNull ?: false
    fun trigger(r: JsonObject): JsonObject = r["trigger"] as? JsonObject ?: JsonObject(emptyMap())
    fun conditions(r: JsonObject): List<JsonObject> = (r["conditions"] as? JsonArray).orEmpty().mapNotNull { it as? JsonObject }
    fun actions(r: JsonObject): List<JsonObject> = (r["actions"] as? JsonArray).orEmpty().mapNotNull { it as? JsonObject }
    fun type(o: JsonObject): String = o.s("type")

    /** [o] with [key] set to [value] (null removes it); every other field kept as it was. */
    fun with(o: JsonObject, key: String, value: JsonElement?): JsonObject =
        JsonObject(if (value == null || value is JsonNull) o - key else o + (key to value))

    fun withEnabled(r: JsonObject, on: Boolean) = with(r, "enabled", JsonPrimitive(on))
    fun withName(r: JsonObject, name: String) = with(r, "name", JsonPrimitive(name))
    fun withTrigger(r: JsonObject, t: JsonObject) = with(r, "trigger", t)
    fun withConditions(r: JsonObject, list: List<JsonObject>) = with(r, "conditions", JsonArray(list))
    fun withActions(r: JsonObject, list: List<JsonObject>) = with(r, "actions", JsonArray(list))

    /** A new rule (the PC gives it its id when it is saved). */
    fun newRule(name: String, trigger: JsonObject, conditions: List<JsonObject> = emptyList(), actions: List<JsonObject> = emptyList()) =
        JsonObject(mapOf(
            "id" to JsonPrimitive(""), "name" to JsonPrimitive(name), "enabled" to JsonPrimitive(true), "trigger" to trigger,
            "conditions" to JsonArray(conditions), "actions" to JsonArray(actions),
        ))

    /** [list] with the rule whose id is [id] replaced by [rule] (appended when there is none, or [id] is ""). */
    fun put(list: List<JsonObject>, id: String, rule: JsonObject): List<JsonObject> {
        val i = if (id.isEmpty()) -1 else list.indexOfFirst { id(it) == id }
        return if (i < 0) list + rule else list.toMutableList().also { it[i] = rule }
    }

    fun remove(list: List<JsonObject>, id: String): List<JsonObject> = list.filterNot { id.isNotEmpty() && id(it) == id }

    /** [r] with its action at [from] moved to [to] (both clamped); the list is unchanged when either is out of range. */
    fun moveAction(r: JsonObject, from: Int, to: Int): JsonObject {
        val acts = actions(r).toMutableList()
        if (from !in acts.indices || to !in acts.indices || from == to) return r
        acts.add(to, acts.removeAt(from))
        return withActions(r, acts)
    }

    // ---- checking before a save ---------------------------------------------------------------------------------

    /**
     * What stops [r] from being saved, as the PC would say it (PUT /api/rules checks the same and more); null = fine.
     * [name] is the name it will be saved with.
     */
    fun problem(r: JsonObject, name: String = name(r)): String? {
        val acts = actions(r)
        val n = name.trim()
        return when {
            n.isEmpty() || n.codePointCount(0, n.length) > MAX_NAME -> "The name must be 1–$MAX_NAME characters"
            type(trigger(r)).isEmpty() -> "Pick when it runs"
            conditions(r).size > MAX_CONDITIONS -> "At most $MAX_CONDITIONS conditions"
            acts.isEmpty() -> "Add at least one action"
            acts.size > MAX_ACTIONS -> "At most $MAX_ACTIONS actions"
            else -> acts.firstNotNullOfOrNull(::actionProblem)
        }
    }

    private fun actionProblem(a: JsonObject): String? = when (type(a)) {
        WAIT -> if ((a.i("delaySec") ?: 0) !in 1..MAX_WAIT_SEC) "A wait is 1 to $MAX_WAIT_SEC seconds" else null
        NOTIFY_PHONE, ISLAND_ALERT -> a.s("text").trim().let { if (it.isEmpty() || it.codePointCount(0, it.length) > MAX_NOTIFY) "The text must be 1–$MAX_NOTIFY characters" else null }
        HOME_DEVICE -> if (a.s("deviceId").isEmpty()) "Pick a device" else null
        HOME_SCENE -> if (a.s("sceneId").isEmpty()) "Pick a Home scene" else null
        CAMERA_ARM, SENSOR_ARM -> if ((a["on"] as? JsonPrimitive)?.booleanOrNull == null) "Arm or disarm?" else null
        else -> null
    }

    /**
     * The words for a refused save. A PC from before phones could edit routines answers 403 "only available on this
     * PC" (or 404); a newer one says which permission the phone lacks, and that is shown as it is.
     */
    fun saveError(code: Int, message: String): String = when {
        code == 404 || (code == 403 && message.contains("only available on this PC")) ->
            "This PC's Orbithread doesn't take routines from a phone yet: update it, or change them on the PC"
        code == 403 -> message.ifBlank { "This PC doesn't allow this phone to change routines" }
        else -> message
    }

    // ---- building the kinds the phone's editor makes ----------------------------------------------------------

    /**
     * A trigger: [device] "" = any; [kind] the state ("" = any) for `sensor` and `device_state`, what happens for
     * `inverter` (on_battery when not given); [percent] for an inverter's battery_below (30 when not given).
     */
    fun trigger(type: String, device: String = "", kind: String = "", percent: Int? = null): JsonObject {
        val k = if (type == INVERTER && INVERTER_KINDS.none { it.first == kind }) "on_battery" else kind
        return obj(
            "type" to JsonPrimitive(type),
            "device" to device.takeIf { it.isNotEmpty() }?.let(::JsonPrimitive),
            "kind" to k.takeIf { it.isNotEmpty() }?.let(::JsonPrimitive),
            "percent" to if (type == INVERTER && k == "battery_below") JsonPrimitive((percent ?: 30).coerceIn(5, 95)) else null,
        )
    }

    fun condition(type: String): JsonObject = obj("type" to JsonPrimitive(type))

    /** Arm or disarm a camera ([camera] "" = every camera). */
    fun cameraArm(camera: String, on: Boolean): JsonObject =
        obj("type" to JsonPrimitive(CAMERA_ARM), "deviceId" to JsonPrimitive(camera), "on" to JsonPrimitive(on))

    fun homeDevice(device: String, on: Boolean): JsonObject = obj(
        "type" to JsonPrimitive(HOME_DEVICE), "deviceId" to JsonPrimitive(device),
        "set" to JsonObject(mapOf("on" to JsonPrimitive(on))),
    )

    /** Arm or disarm a sensor ([sensor] "" = every sensor). */
    fun sensorArm(sensor: String, on: Boolean): JsonObject =
        obj("type" to JsonPrimitive(SENSOR_ARM), "deviceId" to JsonPrimitive(sensor), "on" to JsonPrimitive(on))

    fun homeScene(scene: String): JsonObject = obj("type" to JsonPrimitive(HOME_SCENE), "sceneId" to JsonPrimitive(scene))

    fun wait(sec: Int): JsonObject = obj("type" to JsonPrimitive(WAIT), "delaySec" to JsonPrimitive(sec.coerceIn(1, MAX_WAIT_SEC)))

    /** A notification on every phone; [camera] (optional) is the camera a tap on it opens. */
    fun notifyPhone(text: String, camera: String = ""): JsonObject = obj(
        "type" to JsonPrimitive(NOTIFY_PHONE), "text" to JsonPrimitive(text.trim().take(MAX_NOTIFY)),
        "deviceId" to camera.takeIf { it.isNotEmpty() }?.let(::JsonPrimitive),
    )

    // ---- labels -------------------------------------------------------------------------------------------------

    /** The heading of a type in the editor's pickers. */
    fun typeName(type: String): String = when (type) {
        LEAVE_HOME -> "I leave home"
        ARRIVE_HOME -> "I get home"
        ACTIVE_ON -> "I start using this PC"
        BATTERY_BELOW -> "A battery runs low"
        BATTERY_FULL -> "A battery is full"
        ACC_CONNECTED -> "An accessory connects"
        ACC_DISCONNECTED -> "An accessory disconnects"
        TIME -> "At a time"
        CAMERA_MOTION -> "A camera sees motion"
        SENSOR -> "A sensor changes"
        DEVICE_STATE -> "A device is switched"
        INVERTER -> "Power cut or low battery"
        PC_IDLE -> "The PC is idle"
        BETWEEN -> "Between two times"
        AFTER_DARK -> "After dark"
        NOBODY_HOME -> "Nobody is home"
        SOMEONE_HOME -> "Someone is home"
        CODING_ON -> "Coding mode is on"
        DEVICE -> "Run a device action"
        SCENE -> "Run a scene"
        ISLAND_ALERT -> "Show on the PC"
        PAUSE_MEDIA -> "Pause media"
        NOTIFS_HERE -> "Notifications on this PC only"
        LEFT_BEHIND -> "Left-behind alerts"
        HOME_DEVICE -> "Switch a device"
        HOME_SCENE -> "Run a Home scene"
        CAMERA_ARM -> "Arm or disarm cameras"
        SENSOR_ARM -> "Arm or disarm sensors"
        WAIT -> "Wait"
        NOTIFY_PHONE -> "Notify my phones"
        "" -> "Nothing"
        else -> type.replace('_', ' ').replaceFirstChar { it.uppercase() } // a kind from a newer PC: kept as it is
    }

    /** The trigger as a sentence on its own: "Front door sees motion". */
    fun triggerLabel(t: JsonObject, names: Names): String = triggerPhrase(t, names).replaceFirstChar { it.uppercase() }

    /** The trigger inside a sentence: "any camera sees motion", "Lamp turns on", "I leave home". */
    fun triggerPhrase(t: JsonObject, names: Names): String {
        val dev = t.s("device")
        val kind = t.s("kind")
        fun named(any: String, some: String) = if (dev.isEmpty()) any else names.of(dev) ?: some
        return when (type(t)) {
            CAMERA_MOTION -> "${named("any camera", "a camera")} sees motion"
            SENSOR -> named("any sensor", "a sensor") + when (kind) {
                "" -> " changes"
                "clear" -> " clears"
                "motion" -> " sees motion"
                else -> " is ${SmartHome.sensorLabel(kind).lowercase()}"
            }
            DEVICE_STATE -> named("any device", "a device") + when (kind) {
                "on" -> " turns on"
                "off" -> " turns off"
                else -> " is switched"
            }
            INVERTER -> named("the inverter", "an inverter") + when (kind) {
                "on_mains" -> " is back on mains"
                "battery_below" -> "'s battery drops below ${t.i("percent") ?: 30}%"
                else -> " goes on battery"
            }
            TIME -> "it is ${t.s("at").ifEmpty { "?" }}"
            BATTERY_BELOW -> "a battery is below ${t.i("percent") ?: 20}%"
            else -> decap(typeName(type(t)))
        }
    }

    fun conditionLabel(c: JsonObject): String = when (type(c)) {
        AFTER_DARK -> "after dark" + range(c, "18:30", "06:30")
        BETWEEN -> "between" + range(c, "?", "?")
        PC_IDLE -> "the PC is idle for ${c.i("min") ?: 0} min"
        else -> decap(typeName(type(c)))
    }

    fun actionLabel(a: JsonObject, names: Names): String {
        val dev = a.s("deviceId")
        val on = (a["on"] as? JsonPrimitive)?.booleanOrNull
        return when (type(a)) {
            CAMERA_ARM -> "${if (on == true) "Arm" else "Disarm"} ${if (dev.isEmpty()) "every camera" else names.of(dev) ?: "a camera"}"
            SENSOR_ARM -> "${if (on == true) "Arm" else "Disarm"} ${if (dev.isEmpty()) "every sensor" else names.of(dev) ?: "a sensor"}"
            HOME_DEVICE -> {
                val set = a["set"] as? JsonObject
                val target = names.of(dev) ?: "a device"
                val sw = (set?.get("on") as? JsonPrimitive)?.booleanOrNull
                val toggle = (set?.get("toggle") as? JsonPrimitive)?.booleanOrNull == true
                val bright = set?.i("brightness")
                listOfNotNull(
                    when { toggle -> "Toggle $target"; sw == true -> "Turn on $target"; sw == false -> "Turn off $target"; else -> "Set $target" },
                    bright?.let { "at $it%" },
                ).joinToString(" ")
            }
            HOME_SCENE -> "Run ${names.of(a.s("sceneId")) ?: "a Home scene"}"
            WAIT -> "Wait ${SmartHome.duration((a.i("delaySec") ?: 0).toLong())}"
            NOTIFY_PHONE -> "Notify phones: “${a.s("text")}”" + (names.of(dev)?.let { " (opens $it)" } ?: "")
            ISLAND_ALERT -> "Show “${a.s("text")}” on the PC"
            else -> typeName(type(a))
        }
    }

    /** "When I leave home, if nobody is home: Arm every camera, then Turn on Lamp." */
    fun summary(r: JsonObject, names: Names): String {
        val conds = conditions(r).map(::conditionLabel)
        val acts = actions(r).map { actionLabel(it, names) }
        return buildString {
            append("When ").append(triggerPhrase(trigger(r), names))
            if (conds.isNotEmpty()) append(", if ").append(conds.joinToString(" and "))
            append(": ")
            append(if (acts.isEmpty()) "nothing" else acts.mapIndexed { i, a -> if (i == 0) a else decap(a) }.joinToString(", then "))
        }
    }

    // ---- helpers ------------------------------------------------------------------------------------------------

    private fun range(c: JsonObject, from: String, to: String): String {
        val f = c.s("from")
        val t = c.s("to")
        return if (f.isEmpty() && t.isEmpty() && from != "?") "" else " (${f.ifEmpty { from }}–${t.ifEmpty { to }})"
    }

    /** Lower-cases a label's first letter for the middle of a sentence ("I leave home" keeps its "I"). */
    private fun decap(s: String): String = if (s.startsWith("I ")) s else s.replaceFirstChar { it.lowercase() }

    private fun obj(vararg pairs: Pair<String, JsonElement?>): JsonObject =
        JsonObject(pairs.mapNotNull { (k, v) -> v?.let { k to it } }.toMap())

    private fun JsonObject.s(key: String): String = (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull.orEmpty()
    private fun JsonObject.i(key: String): Int? = (this[key] as? JsonPrimitive)?.takeIf { !it.isString }?.intOrNull
}
