// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

/**
 * v2 UX quick actions (DESIGN "v2 UX"): what a Quick button, Quick widget pin, app shortcut, QS tile or palette entry
 * runs. Encoded as short strings ([id]) so they persist and travel in intents:
 *  - `dev:<action>:<deviceId>` one action on one device (action first: device ids contain ':', e.g. `acc:bt:…`)
 *  - `all:<action>`            the action on every online PC that offers it ("Lock all PCs")
 *  - `scene:<sceneId>`         run a scene (same prefix as [Scenes.ACTION_PREFIX])
 *  - `clip`                    send this phone's clipboard to every device
 *  - `cmd:<commandId>:<pcId>`  run a command saved on that PC (PROTOCOL 57; the id only, never its text)
 * [Actions.POWER_SAVER] is a client-side toggle: Orbit power saver (PROTOCOL 18), sent per target as `orbit_saver_on` /
 * `orbit_saver_off`, or the old `power_saver_on` / `power_saver_off` to a PC that doesn't list the new ids;
 * [Actions.GAMING] the same with `gaming_on` / `gaming_off` (PROTOCOL 18.1), [Actions.CODING] with `coding_on` /
 * `coding_off` (PROTOCOL 53; on = until turned off).
 */
sealed interface QuickAction {
    val id: String

    data class OnDevice(val deviceId: String, val action: String) : QuickAction {
        override val id: String get() = "${Quick.DEV}$action:$deviceId"
    }

    data class AllPcs(val action: String) : QuickAction {
        override val id: String get() = Quick.ALL + action
    }

    data class RunScene(val sceneId: String) : QuickAction {
        override val id: String get() = Scenes.ACTION_PREFIX + sceneId
    }

    data object SendClipboard : QuickAction {
        override val id: String get() = Quick.CLIP
    }

    /** A command the person saved on PC [pcId]. All this phone holds is its id, name and icon. */
    data class SavedCommand(val pcId: String, val commandId: String) : QuickAction {
        override val id: String get() = "${Quick.CMD}$commandId:$pcId"
    }
}

/**
 * What the UI shows for a [QuickAction]: [title] ("Ring", "Lock all PCs", "Goodnight") and [subtitle] (device name,
 * "All PCs", "Multi-step", power-saver state). [hold] = needs hold-to-confirm (can't be undone); [undoable] = sent with
 * [Actions.UNDO_DELAY_SEC] and an Undo; [available] = can run now.
 */
data class QuickInfo(
    val action: QuickAction,
    val title: String,
    val subtitle: String,
    val iconRes: Int,
    val destructive: Boolean,
    val hold: Boolean,
    val undoable: Boolean,
    val available: Boolean,
    /** Opens a screen (viewer / clipboard reader) instead of running in the background. */
    val needsUi: Boolean = false,
) {
    /** "Ring Desk PC", "Lock all PCs", "Goodnight". */
    val name: String get() = when (action) {
        is QuickAction.OnDevice -> if (Actions.isToggle(action.action)) "$title · $subtitle" else "$title $subtitle"
        else -> title
    }
}

object Quick {
    const val DEV = "dev:"
    const val ALL = "all:"
    const val CLIP = "clip"
    const val CMD = "cmd:"
    /** The Quick widget shows this many pins. */
    const val WIDGET_PINS = 4
    const val MAX_PINS = 9

    /** Actions offered for "all PCs" (non-destructive, idempotent). */
    val ALL_ACTIONS = listOf(Actions.LOCK, Actions.SLEEP, Actions.SCREEN_OFF, Actions.MUTE, Actions.POWER_SAVER)

    /** App-shortcut / QS-tile aliases, resolved against the current devices (see [alias]). */
    const val ALIAS_LOCK_PC = "@lock_pc"
    const val ALIAS_RING_PC = "@ring_pc"
    const val ALIAS_GOODNIGHT = "@goodnight"
    const val ALIAS_FAVOURITE_SCENE = "@scene"
    const val ALIAS_CLIP = "@clip"

    fun parse(id: String?): QuickAction? {
        if (id.isNullOrBlank() || id.length > 300) return null
        return when {
            id == CLIP -> QuickAction.SendClipboard
            id.startsWith(ALL) -> id.removePrefix(ALL).takeIf { it.isNotBlank() && ':' !in it }?.let { QuickAction.AllPcs(it) }
            id.startsWith(Scenes.ACTION_PREFIX) -> Scenes.idOf(id).takeIf { it.isNotBlank() }?.let { QuickAction.RunScene(it) }
            id.startsWith(CMD) -> {
                val rest = id.removePrefix(CMD)
                val i = rest.indexOf(':')
                if (i <= 0 || i == rest.length - 1 || !RunCommands.validId(rest.substring(0, i))) null
                else QuickAction.SavedCommand(rest.substring(i + 1), rest.substring(0, i))
            }
            id.startsWith(DEV) -> {
                val rest = id.removePrefix(DEV)
                // custom actions are "custom:<id>": the action may itself contain one ':'.
                val (action, device) = if (rest.startsWith(Actions.CUSTOM_PREFIX)) {
                    val after = rest.removePrefix(Actions.CUSTOM_PREFIX)
                    val i = after.indexOf(':')
                    if (i <= 0) return null
                    Actions.CUSTOM_PREFIX + after.substring(0, i) to after.substring(i + 1)
                } else {
                    val i = rest.indexOf(':')
                    if (i <= 0) return null
                    rest.substring(0, i) to rest.substring(i + 1)
                }
                if (device.isBlank()) null else QuickAction.OnDevice(device, action)
            }
            else -> null
        }
    }

    /** Online agents (not accessories) that offer [action] ([Actions.POWER_SAVER]: Orbit power saver, either id). */
    fun pcsFor(action: String, devices: List<Device>): List<Device> =
        devices.filter { it.agent && it.online && !it.isAccessory && !it.hidden && offers(it, action) }

    private fun offers(d: Device, action: String): Boolean =
        if (action == Actions.POWER_SAVER) saverOffered(d) else action in d.actions

    /** Orbit power saver there (PROTOCOL 18): the new ids, or the old ones a 6.x agent maps to it. */
    fun saverOffered(d: Device): Boolean = Actions.ORBIT_SAVER_ON in d.actions || Actions.POWER_SAVER_ON in d.actions

    /** Orbit power saver is on there: `orbitSaver`, or `powerSaver` from an agent that doesn't send it. */
    fun saverOn(d: Device): Boolean = d.orbitSaver ?: (d.powerSaver == true)

    /** Orbit power saver toggle: off when every target is known to be on, else on (the old ids: see [saverWire]). */
    fun saverAction(targets: List<Device>): String =
        if (targets.isNotEmpty() && targets.all { saverOn(it) }) Actions.POWER_SAVER_OFF else Actions.POWER_SAVER_ON

    /** The id [d] takes for [action] (from [saverAction]): the new one when it lists it, else the old one. */
    fun saverWire(d: Device, action: String): String {
        val on = action == Actions.POWER_SAVER_ON
        return when {
            Actions.ORBIT_SAVER_ON in d.actions -> if (on) Actions.ORBIT_SAVER_ON else Actions.ORBIT_SAVER_OFF
            else -> if (on) Actions.POWER_SAVER_ON else Actions.POWER_SAVER_OFF
        }
    }

    /**
     * Gaming mode toggle (PROTOCOL 18.1): off when it was switched on by hand, else on (for its usual 3 hours, also
     * while a full-screen game has it on, so it stays on after the game).
     */
    fun gamingAction(d: Device): String =
        if (d.gaming == true && d.gamingUntil != null) Actions.GAMING_OFF else Actions.GAMING_ON

    /** "Desk PC · on until 23:40", "Desk PC · on while a game runs", or just the name while off. */
    fun gamingSubtitle(d: Device, now: Instant = Instant.now(), zone: ZoneId = ZoneId.systemDefault()): String {
        if (d.gaming != true) return d.name
        val until = d.gamingUntil?.let { runCatching { Instant.parse(it) }.getOrNull() }
            ?: return "${d.name} · on while a game runs"
        val t = until.atZone(zone)
        val pattern = if (t.toLocalDate() == now.atZone(zone).toLocalDate()) "HH:mm" else "EEE HH:mm"
        return "${d.name} · on until ${t.format(DateTimeFormatter.ofPattern(pattern, Locale.getDefault()))}"
    }

    /** Coding mode toggle (PROTOCOL 53): off while on, else on (no time limit). */
    fun codingAction(d: Device): String = if (Coding.isOn(d)) Actions.CODING_OFF else Actions.CODING_ON

    /** "Desk PC · until 09:00" / "Desk PC · auto" / "Desk PC · paused" / "Desk PC · on", or just the name while off. */
    fun codingSubtitle(d: Device, now: Instant = Instant.now(), zone: ZoneId = ZoneId.systemDefault()): String {
        val line = Coding.line(d.codingMode, now, zone)
        return when {
            line.isEmpty() -> d.name
            line == "Coding mode" -> "${d.name} · on"
            else -> "${d.name} · " + line.removePrefix("Coding mode · ")
        }
    }

    /** Whether [d] can run [action] now (wake: when offline with wake info; toggles: their on action). */
    fun canRun(d: Device, action: String): Boolean = Features.ofAction(action).let { it == null || Features.isOn(it) } && when (action) {
        Actions.WAKE -> d.canWake && !d.online
        Actions.POWER_SAVER -> d.online && saverOffered(d)
        Actions.GAMING -> d.online && Actions.GAMING_ON in d.actions
        Actions.CODING -> d.online && Coding.offered(d)
        Actions.TOUCHPAD -> d.online && Actions.SCREEN in d.actions
        else -> d.online && action in d.actions
    }

    /** The (deviceId, wire action) pairs [q] sends right now (empty for scenes / clipboard or nothing to run). */
    fun targets(q: QuickAction, devices: List<Device>): List<Pair<String, String>> = when (q) {
        is QuickAction.OnDevice -> {
            val d = devices.firstOrNull { it.id == q.deviceId }
            when {
                d == null -> emptyList()
                q.action == Actions.POWER_SAVER -> listOf(d.id to saverWire(d, saverAction(listOf(d))))
                q.action == Actions.GAMING -> listOf(d.id to gamingAction(d))
                q.action == Actions.CODING -> listOf(d.id to codingAction(d))
                else -> listOf(d.id to q.action)
            }
        }
        is QuickAction.AllPcs -> {
            val pcs = pcsFor(q.action, devices)
            if (q.action == Actions.POWER_SAVER) saverAction(pcs).let { a -> pcs.map { it.id to saverWire(it, a) } }
            else pcs.map { it.id to q.action }
        }
        else -> emptyList()
    }

    /**
     * [commands]: each PC's saved commands as last heard (PC id → list); the app's own copy unless a test gives one.
     */
    fun describe(
        q: QuickAction, devices: List<Device>, scenes: List<Scene>, commands: Map<String, List<PhoneCommand>> = RunCommands.known,
    ): QuickInfo = when (q) {
        is QuickAction.SavedCommand -> {
            val d = devices.firstOrNull { it.id == q.pcId }
            val cmd = commands[q.pcId]?.firstOrNull { it.id == q.commandId }
            val sub = when {
                d == null -> "Removed device"
                !d.online -> "${d.name} · offline"
                cmd == null -> if (commands.containsKey(q.pcId)) "Not on ${d.name} any more" else d.name
                RunCommands.running(cmd) -> "${d.name} · running"
                else -> d.name
            }
            // A command this phone hasn't heard of yet asks for the hold, like one not marked safe for one tap. It can
            // still be tried, and so can one last heard running: that may have ended since, or may run twice at once.
            // The PC decides, and says why not.
            QuickInfo(q, cmd?.name?.ifBlank { null } ?: "Command", sub, RunCommands.iconRes(cmd?.icon), destructive = false,
                hold = cmd?.oneTap != true, undoable = false, available = d != null && d.online && (cmd != null || !commands.containsKey(q.pcId)))
        }
        is QuickAction.SendClipboard ->
            QuickInfo(q, "Send clipboard", "To all devices", R.drawable.ic_clipboard, destructive = false, hold = false,
                undoable = false, available = true, needsUi = true)
        is QuickAction.RunScene -> {
            val s = scenes.firstOrNull { it.id == q.sceneId }
            // Unknown (not loaded yet) scenes might be destructive: treat them so.
            QuickInfo(q, s?.label ?: "Shortcut", if (s == null) "Shortcut not found" else "Multi-step", Scenes.iconRes(s?.icon),
                destructive = s?.destructive != false, hold = s?.destructive != false, undoable = false, available = s != null)
        }
        is QuickAction.AllPcs -> {
            val pcs = pcsFor(q.action, devices)
            val info = Actions.info(q.action)
            val title = when (q.action) {
                Actions.POWER_SAVER -> "Orbithread power saver"
                Actions.SCREEN_OFF -> "Screens off"
                else -> "${info.label} all PCs"
            }
            val sub = when {
                pcs.isEmpty() -> "No PC online"
                q.action == Actions.POWER_SAVER -> if (saverAction(pcs) == Actions.POWER_SAVER_OFF) "On · tap for off" else "All PCs · off"
                else -> if (pcs.size == 1) pcs[0].name else "${pcs.size} PCs"
            }
            QuickInfo(q, title, sub, info.iconRes, destructive = Actions.isDestructive(q.action),
                hold = Actions.needsHold(q.action), undoable = Actions.isUndoable(q.action), available = pcs.isNotEmpty())
        }
        is QuickAction.OnDevice -> {
            val d = devices.firstOrNull { it.id == q.deviceId }
            val info = Actions.info(q.action, d?.customActions.orEmpty())
            val sub = when {
                d == null -> "Removed device"
                q.action == Actions.POWER_SAVER && saverOn(d) -> "${d.name} · on"
                q.action == Actions.GAMING -> gamingSubtitle(d)
                q.action == Actions.CODING -> codingSubtitle(d)
                else -> d.name
            }
            QuickInfo(q, info.label, sub, info.iconRes, destructive = info.destructive, hold = Actions.needsHold(q.action),
                undoable = Actions.isUndoable(q.action), available = d != null && canRun(d, q.action),
                needsUi = Actions.isScreen(q.action))
        }
    }

    /** First scene called Goodnight / Good night / Night, if any. */
    fun goodnight(scenes: List<Scene>): Scene? =
        scenes.firstOrNull { Fuzzy.normalize(it.label).replace(" ", "") in setOf("goodnight", "night", "bedtime", "nighty") }

    /**
     * Default Quick row (DESIGN v2): Ring PC · Lock all PCs · Goodnight · Orbit power saver · Send clipboard. On the phone
     * itself "Find my phone" makes no sense, so it rings the main PC instead. Missing pieces are left out.
     */
    fun defaults(scenes: List<Scene>, mainPc: String?): List<String> = listOfNotNull(
        mainPc?.let { QuickAction.OnDevice(it, Actions.RING).id },
        QuickAction.AllPcs(Actions.LOCK).id,
        goodnight(scenes)?.let { QuickAction.RunScene(it.id).id },
        QuickAction.AllPcs(Actions.POWER_SAVER).id,
        CLIP,
    )

    /** Effective pins: the user's list ([pinned] non-null) or the defaults, parsed, max [MAX_PINS]. */
    fun effective(pinned: List<String>?, scenes: List<Scene>, mainPc: String?): List<QuickAction> =
        (pinned ?: defaults(scenes, mainPc)).mapNotNull(::parse).distinctBy { it.id }.take(MAX_PINS)

    /** App shortcut / tile [alias] → a concrete action ([favouriteScene]: first pinned scene). */
    fun alias(alias: String, scenes: List<Scene>, mainPc: String?, pins: List<QuickAction> = emptyList()): QuickAction? = when (alias) {
        ALIAS_LOCK_PC -> mainPc?.let { QuickAction.OnDevice(it, Actions.LOCK) }
        ALIAS_RING_PC -> mainPc?.let { QuickAction.OnDevice(it, Actions.RING) }
        ALIAS_GOODNIGHT -> goodnight(scenes)?.let { QuickAction.RunScene(it.id) }
        ALIAS_FAVOURITE_SCENE -> favouriteScene(scenes, pins)?.let { QuickAction.RunScene(it.id) }
        ALIAS_CLIP -> QuickAction.SendClipboard
        else -> parse(alias)
    }

    fun favouriteScene(scenes: List<Scene>, pins: List<QuickAction>): Scene? =
        pins.filterIsInstance<QuickAction.RunScene>().firstNotNullOfOrNull { p -> scenes.firstOrNull { it.id == p.sceneId } }
            ?: goodnight(scenes) ?: scenes.firstOrNull()

    /** Everything that can be pinned, grouped for the editor: general, scenes, then per device. */
    fun candidates(devices: List<Device>, scenes: List<Scene>): List<Pair<String, List<QuickAction>>> {
        val pcs = devices.filter { it.agent && !it.isAccessory }
        val general = listOf<QuickAction>(QuickAction.SendClipboard) + ALL_ACTIONS.filter { a ->
            a == Actions.LOCK || pcs.any { offers(it, a) }
        }.map { QuickAction.AllPcs(it) }
        val out = mutableListOf("General" to general)
        if (scenes.isNotEmpty()) out += "Multi-step" to scenes.map { QuickAction.RunScene(it.id) }
        devices.filter { it.agent && !it.hidden }.forEach { d ->
            val cmds = RunCommands.known[d.id].orEmpty()
            if (cmds.isNotEmpty()) out += "Commands on ${d.name}" to cmds.map { QuickAction.SavedCommand(d.id, it.id) }
        }
        devices.filter { !it.hidden && !it.isSelf }.forEach { d ->
            val ids = deviceActions(d)
            if (ids.isNotEmpty()) out += d.name to ids.map { QuickAction.OnDevice(d.id, it) }
        }
        return out
    }

    /** Pinnable / inline actions of [d] regardless of whether it is online (wake when it has wake info). */
    fun deviceActions(d: Device): List<String> {
        val ids = d.actions.toSet()
        val builtIn = Actions.all.map { it.id }.filter { a ->
            when (a) {
                Actions.WAKE -> d.canWake
                Actions.TOUCHPAD -> Actions.SCREEN in ids
                Actions.CANCEL, Actions.RING_STOP -> false
                else -> a in ids
            }
        }
        val saver = if (saverOffered(d)) listOf(Actions.POWER_SAVER) else emptyList()
        val gaming = if (Actions.GAMING_ON in ids) listOf(Actions.GAMING) else emptyList()
        val coding = if (Coding.offered(d)) listOf(Actions.CODING) else emptyList()
        return builtIn + saver + gaming + coding + d.actions.filter { Actions.isCustom(it) }
    }
}
