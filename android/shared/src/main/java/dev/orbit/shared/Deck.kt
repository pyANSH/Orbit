// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import java.security.MessageDigest
import java.time.Instant

// The on-device deck link (PROTOCOL 56): Orbit Launcher, a separate app with no network permission and no secrets,
// draws a deck (shortcuts, media, Home, agent questions) from one snapshot the Orbit app hands it, and sends deck
// presses back. Both travel as JSON strings through Orbit's content provider, which only an app signed with Orbit's
// own key may call. Nothing that could reach a PC crosses: no tokens, hosts, addresses or device ids. Every id in a
// snapshot is a [Deck.handle], which only the Orbit app can turn back into the real thing.

object Deck {
    /**
     * The contract's version. Adding a field doesn't change it (both sides ignore what they don't know and default
     * what is missing). It goes up only when an old reader would misread a new writer; a side that gets a higher
     * version than its own says "update" instead of guessing ([readable]).
     */
    const val VERSION = 1

    const val AUTHORITY = "dev.orbit.deck"
    /** Signature-level: declared with the same definition by both apps, held only by apps signed with Orbit's key. */
    const val PERMISSION = "dev.orbit.permission.DECK"
    const val ORBIT_PACKAGE = "dev.orbit"
    /** The provider tells observers of this URI that the snapshot changed. */
    const val URI = "content://$AUTHORITY/state"

    // ContentResolver.call methods. The JSON goes in and comes back under [KEY_JSON].
    /** → [DeckSnapshot]. */
    const val STATE = "state"
    /** [DeckAction] → [DeckResult]. */
    const val RUN = "run"
    /** The deck is on screen: keep the snapshot live for [WATCH_MS]. Call again every [WATCH_RENEW_MS]. */
    const val WATCH = "watch"
    /** The deck left the screen: stop at once. */
    const val UNWATCH = "unwatch"
    /**
     * → the last frame of sound levels as [DeckBands] writes it, empty while there is none. Orbit reads the levels from
     * the PC only while a launcher keeps asking.
     */
    const val BANDS = "bands"
    const val KEY_JSON = "json"

    /** A watch nobody renewed ends by itself, so nothing stays live after a launcher that died. */
    const val WATCH_MS = 90_000L
    const val WATCH_RENEW_MS = 40_000L

    /** Orbit's activity that finishes what needs Orbit's own window (app-lock check, the clipboard, an answer in words). */
    const val ACTION_FINISH = "dev.orbit.deck.FINISH"
    /** A shortcut's or an agent item's handle; none = just open Orbit. */
    const val EXTRA_ID = "id"

    // Snapshot states
    const val OK = "ok"
    const val UNPAIRED = "unpaired"
    const val OFF = "off"
    const val UNREACHABLE = "unreachable"

    // Action types
    const val QUICK = "quick"
    const val UNDO = "undo"
    const val MEDIA = "media"
    const val VOLUME = "volume"
    const val HOME_DEVICE = "home_device"
    const val HOME_SCENE = "home_scene"
    const val AGENT_ANSWER = "agent_answer"
    const val AGENT_DISMISS = "agent_dismiss"
    const val REFRESH = "refresh"

    // Caps: a snapshot stays far below a Binder transaction (1 MB) however much the PCs hold.
    const val MAX_SHORTCUTS = 12
    const val MAX_MEDIA = 4
    const val MAX_VOLUMES = 4
    const val MAX_HOME_DEVICES = 24
    const val MAX_HOME_SCENES = 12
    const val MAX_AGENTS = 6
    const val MAX_OPTIONS = 6
    const val MAX_NAMES = 8
    const val MAX_REPORTS = 3
    const val MAX_NEEDS = 4
    const val MAX_LIMITS = 4
    const val MAX_WINDOWS = 4
    const val TEXT = 80
    const val BODY = 400
    /** Album art is at most [MediaControl.ART_MAX_BYTES] as a base64 data URI; only the first media item carries it. */
    const val ART_CHARS = 36_000
    /** An action's own strings; longer ones are refused, not cut. */
    const val ARG = 64

    /** [s] on one line, at most [max] characters (an ellipsis marks a cut). */
    fun clip(s: String?, max: Int = TEXT): String {
        val one = s.orEmpty().replace(Regex("\\s+"), " ").trim()
        return if (one.length <= max) one else one.take(max - 1).trimEnd() + "…"
    }

    /**
     * What stands for [id] outside the Orbit app: 16 hex characters of a SHA-256 over its [kind] and itself. Stable
     * (the launcher keys its tiles on it), and nothing about the device, PC or message can be read from it.
     */
    fun handle(kind: String, id: String): String =
        Hashes.hex(MessageDigest.getInstance("SHA-256").digest("$kind\u0000$id".toByteArray())).take(16)

    fun isHandle(s: String): Boolean = s.length == 16 && s.all { it in '0'..'9' || it in 'a'..'f' }

    /** Whether this side can read something written at version [v]. */
    fun readable(v: Int): Boolean = v in 1..VERSION

    fun encode(s: DeckSnapshot): String = encodeJson(s)
    fun encode(a: DeckAction): String = encodeJson(a)
    fun encode(r: DeckResult): String = encodeJson(r)
    fun snapshot(json: String?): DeckSnapshot? = decodeJsonOrNull<DeckSnapshot>(json)
    fun result(json: String?): DeckResult? = decodeJsonOrNull<DeckResult>(json)

    /** An action as the provider accepts it: a known type, a readable version, handles where ids go, short strings. */
    fun action(json: String?): DeckAction? {
        if (json == null || json.length > 2_000) return null
        val a = decodeJsonOrNull<DeckAction>(json) ?: return null
        val ok = a.type in TYPES && a.arg.length <= ARG && (a.id.isEmpty() || isHandle(a.id)) &&
            a.ids.size <= MAX_SHORTCUTS && a.ids.all(::isHandle) && (a.value == null || a.value in 0..100)
        return a.takeIf { ok }
    }

    private val TYPES = setOf(QUICK, UNDO, MEDIA, VOLUME, HOME_DEVICE, HOME_SCENE, AGENT_ANSWER, AGENT_DISMISS, REFRESH)
}

/** Everything the deck draws. Lists are already cut to their caps and texts to their lengths. */
@Serializable
data class DeckSnapshot(
    val v: Int = Deck.VERSION,
    /** [Deck.OK], or why there is no deck: [Deck.UNPAIRED], [Deck.OFF], [Deck.UNREACHABLE]. */
    val state: String = Deck.UNPAIRED,
    /** The state in one sentence ("Orbit is off", "None of your PCs is in reach"); empty while [Deck.OK]. */
    val message: String = "",
    /** Orbit's app lock is on: agent questions and Home stay in Orbit ([agentsWaiting] still counts them). */
    val locked: Boolean = false,
    val devices: DeckDevices = DeckDevices(),
    val shortcuts: List<DeckShortcut> = emptyList(),
    val media: List<DeckMedia> = emptyList(),
    val volumes: List<DeckVolume> = emptyList(),
    val home: DeckHome? = null,
    val agents: List<DeckAgent> = emptyList(),
    /** Open questions in all, also the ones not listed (over the cap, or [locked]). */
    val agentsWaiting: Int = 0,
    /** The accent the user picked in Orbit, as ARGB for a dark and a light surface; null = the tokens' own. */
    val accentDark: Long? = null,
    val accentLight: Long? = null,
    // ---- After v5.2 (added fields; an older launcher ignores them, an older Orbit leaves them empty) ----
    /** Orbit's "At a glance" numbers, as its own Home counts them; null from an older Orbit or while not [ok]. */
    val glance: DeckGlance? = null,
    /** Agents' reports not read yet, newest first (none while [locked]; [reportsUnread] still counts them). */
    val reports: List<DeckReport> = emptyList(),
    val reportsUnread: Int = 0,
    /** The PCs whose agents are at work (Coding mode on), by name. */
    val working: List<String> = emptyList(),
    /** What else needs the user, as Orbit's "Needs you" says it (a power action about to run, left behind, low battery). */
    val needs: List<DeckNeed> = emptyList(),
    // ---- The sideways deck (added fields again) ----
    /** How much of each coding agent's limits is used, from whichever PC heard last. Empty when no PC knows. */
    val limits: List<DeckLimit> = emptyList(),
    /** Agent sessions at work right now, over all PCs. */
    val agentsWorking: Int = 0,
) {
    val ok: Boolean get() = state == Deck.OK
}

/**
 * "At a glance": [online] of [total] devices (no accessories, not this phone), the lowest battery among the devices
 * that are here ([lowestName] at [lowestLevel]), what [needs] the user and the [unread] agent messages.
 */
@Serializable
data class DeckGlance(
    val online: Int = 0,
    val total: Int = 0,
    val lowestName: String = "",
    val lowestLevel: Int? = null,
    val needs: Int = 0,
    val unread: Int = 0,
)

/** An agent's report the user hasn't read. [level]: info | success | warn | error. */
@Serializable
data class DeckReport(val id: String, val agent: String = "", val pc: String = "", val title: String = "", val level: String = "")

/** One agent's usage limits as a PC heard them [at] (epoch seconds). [agent] is a short word ("claude"), [name] what to show. */
@Serializable
data class DeckLimit(val agent: String, val name: String = "", val at: Long = 0, val windows: List<DeckWindow> = emptyList())

/** One limit: [used] percent of it, until it starts over at [resetsAt] (epoch seconds; 0 = not known). */
@Serializable
data class DeckWindow(val id: String, val label: String = "", val used: Int = 0, val resetsAt: Long = 0)

/** A PC's `GET /api/deck` (PROTOCOL 60): its agents' [limits], how many sessions are [working], whether it can stream sound levels. */
@Serializable
data class PcDeck(val limits: List<DeckLimit> = emptyList(), val working: Int = 0, val bands: Boolean = false)

/** Limits from several PCs to the ones a deck shows. Everything a PC sent is checked and cut here. */
object DeckLimits {
    private val WORD = Regex("[a-z0-9][a-z0-9_-]{0,15}")
    /** Agents people know come first; any other follows by name. */
    private val FIRST = listOf("claude", "codex")
    const val MAX_WORKING = 99
    /** No limit runs longer than this: a date further off is a mistake, not a reset. */
    private const val FAR = 400L * 86_400

    /** [l] fit to show at [now] (epoch seconds): limits whose reset has passed are gone; null when nothing is left. */
    fun clean(l: DeckLimit, now: Long): DeckLimit? {
        if (!WORD.matches(l.agent)) return null
        val windows = l.windows.filter { WORD.matches(it.id) && (it.resetsAt <= 0 || it.resetsAt > now) }.distinctBy { it.id }.take(Deck.MAX_WINDOWS)
            .map { w -> DeckWindow(w.id, Deck.clip(w.label, 20).ifEmpty { w.id }, w.used.coerceIn(0, 100), w.resetsAt.takeIf { it in 1..now + FAR } ?: 0) }
        if (windows.isEmpty()) return null
        // A PC whose clock is ahead must not win over the others for ever.
        return DeckLimit(l.agent, Deck.clip(l.name, 24).ifEmpty { l.agent }, l.at.coerceIn(0, now), windows)
    }

    fun clean(list: List<DeckLimit>, now: Long): List<DeckLimit> = list.mapNotNull { clean(it, now) }

    /** An account's limits are the same on every PC, so per agent the newest word counts. */
    fun merge(decks: Collection<PcDeck>, now: Long): List<DeckLimit> =
        decks.flatMap { clean(it.limits.take(16), now) }.groupBy { it.agent }.map { (_, same) -> same.maxBy { it.at } }
            .sortedWith(compareBy({ FIRST.indexOf(it.agent).let { i -> if (i < 0) FIRST.size else i } }, { it.name }))
            .take(Deck.MAX_LIMITS)

    fun working(decks: Collection<PcDeck>): Int = decks.sumOf { it.working.coerceIn(0, MAX_WORKING) }.coerceAtMost(MAX_WORKING)
}

/** One frame of sound levels: 16 bands, low to high, one byte each, as 32 lowercase hex characters. Levels only, never sound. */
object DeckBands {
    const val COUNT = 16
    /** A frame older than this is not what is heard now. */
    const val STALE_MS = 500L
    /** The launcher stopped asking: Orbit stops reading the PC's levels. */
    const val ASK_MS = 3_000L

    fun valid(hex: String?): Boolean = hex != null && hex.length == COUNT * 2 && hex.all { it in '0'..'9' || it in 'a'..'f' }

    /** The bands as 0..1, or null for anything that is not exactly one frame. */
    fun parse(hex: String?): FloatArray? = if (!valid(hex)) null else FloatArray(COUNT) { i -> hex!!.substring(i * 2, i * 2 + 2).toInt(16) / 255f }

    fun encode(levels: FloatArray): String = (0 until COUNT).joinToString("") { i -> "%02x".format((levels.getOrElse(i) { 0f }.coerceIn(0f, 1f) * 255).toInt()) }
}

/** One line of "Needs you" that isn't an agent's question. [kind]: pending | left | battery. */
@Serializable
data class DeckNeed(val kind: String, val text: String)

/** Who is online: counts over PCs and phones (not accessories), and the names of the online ones. */
@Serializable
data class DeckDevices(val online: Int = 0, val total: Int = 0, val names: List<String> = emptyList())

/**
 * One Quick pin or PC scene ([QuickInfo] without its device). [hold]: the launcher asks for a long hold first;
 * [undoable]: the result brings Undo handles; [needsOrbit]: Orbit finishes it in its own window ([Deck.ACTION_FINISH]).
 */
@Serializable
data class DeckShortcut(
    val id: String,
    val title: String = "",
    val subtitle: String = "",
    /** A drawable name of the shared icon set ("ic_lock"). */
    val icon: String = "",
    val destructive: Boolean = false,
    val hold: Boolean = false,
    val undoable: Boolean = false,
    val available: Boolean = true,
    val needsOrbit: Boolean = false,
    /**
     * A saved command's last run ([RunCommands.RUNNING], DONE, FAILED, TIMEOUT, STOPPED); empty for every other
     * shortcut and for a command that never ran. Its text, shell and output never come here: they open in Orbit.
     */
    val run: String = "",
    /** The exit code of a run that [RunCommands.FAILED]. */
    val exit: Int? = null,
)

/** What one PC, or this phone, is playing. [positionMs] is as of [at] (epoch ms); extrapolate while [playing]. */
@Serializable
data class DeckMedia(
    val id: String,
    val device: String = "",
    /** "pc" or "phone". */
    val kind: String = "pc",
    val title: String = "",
    val artist: String = "",
    val app: String = "",
    val playing: Boolean = false,
    val positionMs: Long? = null,
    val durationMs: Long? = null,
    val at: Long? = null,
    val canPrev: Boolean = false,
    val canNext: Boolean = false,
    /** `data:image/jpeg;base64,…`, on the first item only. */
    val art: String? = null,
)

@Serializable
data class DeckVolume(val id: String, val device: String = "", val level: Int = 0, val muted: Boolean = false)

/** A PC's Home, cut to what a deck switches: lights, plugs, switches and fans, and its scenes. */
@Serializable
data class DeckHome(
    val pc: String = "",
    val devices: List<DeckHomeDevice> = emptyList(),
    val scenes: List<DeckHomeScene> = emptyList(),
    /** Why Home has nothing to show, in the PC's words; null when fine. */
    val message: String? = null,
)

@Serializable
data class DeckHomeDevice(
    val id: String,
    val name: String = "",
    /** [SmartHome.LIGHT] | plug | switch | fan. */
    val kind: String = SmartHome.OTHER,
    /** "On · 60%", "Offline". */
    val line: String = "",
    val online: Boolean = false,
    val on: Boolean? = null,
    /** 1..100 where the device dims; null = no slider. */
    val brightness: Int? = null,
)

@Serializable
data class DeckHomeScene(val id: String, val name: String = "")

/** An agent's open question. An answer is the index of one of [options], so a cut option still answers in full. */
@Serializable
data class DeckAgent(
    val id: String,
    val agent: String = "",
    val pc: String = "",
    val title: String = "",
    val body: String = "",
    val options: List<String> = emptyList(),
    /** It takes words too (or only words): those are written in Orbit. */
    val allowText: Boolean = false,
    val urgent: Boolean = false,
    /** Epoch ms; null = no limit. */
    val expiresAt: Long? = null,
)

/** One press on the deck. Which fields count depends on [type]; ids are handles from the last snapshot. */
@Serializable
data class DeckAction(
    val v: Int = Deck.VERSION,
    val type: String,
    val id: String = "",
    /** [Deck.MEDIA]: a [MediaControl] transport action. */
    val arg: String = "",
    /** [Deck.VOLUME] 0..100, [Deck.HOME_DEVICE] brightness 1..100, [Deck.AGENT_ANSWER] the option's index. */
    val value: Int? = null,
    /** [Deck.HOME_DEVICE]: switch on or off. */
    val on: Boolean? = null,
    /** [Deck.UNDO]: the handles [DeckResult.undo] gave. */
    val ids: List<String> = emptyList(),
)

/**
 * What came of a [DeckAction], in words fit for the tile. [needsOrbit]: nothing was done, Orbit must finish it in its
 * own window. [undo]: a delayed shutdown or restart was sent; [Deck.UNDO] with these within [undoMs] cancels it.
 */
@Serializable
data class DeckResult(
    val v: Int = Deck.VERSION,
    val ok: Boolean = false,
    val message: String = "",
    val needsOrbit: Boolean = false,
    val undo: List<String> = emptyList(),
    val undoMs: Long = 0,
)

/** What the Orbit app knows when it builds a snapshot. Everything here stays in the Orbit app. */
data class DeckInput(
    val off: Boolean = false,
    val paired: Boolean = true,
    /** Orbit's app lock is on. */
    val locked: Boolean = false,
    val devices: List<Device> = emptyList(),
    val scenes: List<Scene> = emptyList(),
    val pins: List<QuickAction> = emptyList(),
    /** The pin asks for the app lock first (power actions under "Also for power actions"). */
    val needsAuth: (QuickAction) -> Boolean = { false },
    /** A drawable id of the shared icon set → its name. */
    val iconName: (Int) -> String = { "" },
    /** Every PC's agent messages; null = the Agents feature is off. */
    val agents: List<AgentItem>? = emptyList(),
    /** Each PC's Home that answered, by PC id; empty = Home is off, not allowed or not there. */
    val homes: List<Pair<String, HomeView>> = emptyList(),
    /** Each PC's saved commands that answered, by PC id (PROTOCOL 57); empty = none offered. */
    val commands: Map<String, List<PhoneCommand>> = emptyMap(),
    /** Orbit's accent (dark, light) when it isn't the tokens' own. */
    val accent: Pair<Long, Long>? = null,
    /** "At a glance" and the rest of "Needs you", worked out by the app's own Home rules. */
    val glance: DeckGlance? = null,
    val needs: List<DeckNeed> = emptyList(),
    /** Each PC's agent limits and work, by PC id, as it last answered. */
    val decks: Map<String, PcDeck> = emptyMap(),
    val now: Instant = Instant.now(),
)

/** Snapshot building and the way back from a handle, both pure: the provider only fetches and sends. */
object DeckBuild {
    const val K_QUICK = "quick"
    const val K_DEVICE = "device"
    const val K_HOME = "home"
    const val K_SCENE = "home-scene"
    const val K_AGENT = "agent"

    private val SWITCHED = setOf(SmartHome.LIGHT, SmartHome.PLUG, SmartHome.SWITCH, SmartHome.FAN)

    fun snapshot(i: DeckInput): DeckSnapshot {
        if (i.off) return DeckSnapshot(state = Deck.OFF, message = "${OrbitOff.MESSAGE}.")
        val (dark, light) = i.accent?.let { it.first to it.second } ?: (null to null)
        if (!i.paired) return DeckSnapshot(state = Deck.UNPAIRED, message = "Orbithread isn't set up yet.", accentDark = dark, accentLight = light)
        val shown = Devices.countable(i.devices)
        val online = shown.filter { it.online }
        val devices = DeckDevices(online.size, shown.size, online.filter { !it.isSelf }.take(Deck.MAX_NAMES).map { Deck.clip(it.name, 40) })
        val pcs = i.devices.filter { it.agent && !it.isAccessory }
        if (pcs.none { it.online }) {
            val one = pcs.singleOrNull()?.name?.takeIf { it.isNotBlank() }
            return DeckSnapshot(state = Deck.UNREACHABLE, devices = devices, locked = i.locked, accentDark = dark, accentLight = light,
                message = if (one != null) "${Deck.clip(one, 40)} isn't in reach." else "None of your PCs is in reach.")
        }
        val waiting = i.agents?.let { AgentMsgs.waiting(it, i.now) }.orEmpty()
        val reports = i.agents.orEmpty().filter { it.msg.kind == AgentMsg.REPORT && !it.msg.read }
        return DeckSnapshot(
            state = Deck.OK, locked = i.locked, devices = devices,
            shortcuts = shortcuts(i),
            media = media(i.devices),
            volumes = volumes(i.devices),
            home = if (i.locked) null else home(i.homes),
            agents = if (i.locked) emptyList() else waiting.take(Deck.MAX_AGENTS).map(::agent),
            agentsWaiting = waiting.size, accentDark = dark, accentLight = light,
            glance = i.glance?.let { g -> g.copy(lowestName = Deck.clip(g.lowestName, 40), lowestLevel = g.lowestLevel?.coerceIn(0, 100)) },
            reports = if (i.locked) emptyList() else reports.take(Deck.MAX_REPORTS).map(::report),
            reportsUnread = reports.size,
            working = working(i.devices),
            needs = i.needs.take(Deck.MAX_NEEDS).map { DeckNeed(Deck.clip(it.kind, 16), Deck.clip(it.text, 80)) },
            limits = DeckLimits.merge(i.decks.values, i.now.epochSecond),
            agentsWorking = DeckLimits.working(i.decks.values),
        )
    }

    /** The PCs in Coding mode (agents at work there) that are online, by name. */
    fun working(devices: List<Device>): List<String> =
        devices.filter { it.agent && it.online && !it.hidden && !it.isAccessory && it.codingMode?.on == true }
            .take(Deck.MAX_NAMES).map { Deck.clip(it.name, 40) }

    private fun report(a: AgentItem): DeckReport = DeckReport(
        id = Deck.handle(K_AGENT, a.key), agent = Deck.clip(a.msg.agent, 40), pc = Deck.clip(a.pcName, 40),
        title = Deck.clip(a.msg.title, 120), level = Deck.clip(a.msg.level, 16),
    )

    private fun shortcuts(i: DeckInput): List<DeckShortcut> = i.pins.take(Deck.MAX_SHORTCUTS).map { q ->
        val info = Quick.describe(q, i.devices, i.scenes, i.commands)
        val last = (q as? QuickAction.SavedCommand)?.let { c -> i.commands[c.pcId]?.firstOrNull { it.id == c.commandId } }
            ?.let { c -> c.last ?: if (c.running) PhoneRun("", RunCommands.RUNNING) else null }
        DeckShortcut(
            id = Deck.handle(K_QUICK, q.id), title = Deck.clip(info.title, 40), subtitle = Deck.clip(info.subtitle, 60),
            icon = i.iconName(info.iconRes), destructive = info.destructive, hold = info.hold, undoable = info.undoable,
            // a command that runs stays pressable: the press opens it in Orbit, where it can be stopped
            available = info.available || last?.state == RunCommands.RUNNING, needsOrbit = info.needsUi || i.needsAuth(q),
            run = last?.state.orEmpty().take(16), exit = last?.takeIf { it.state == RunCommands.FAILED }?.exit,
        )
    }

    /** The devices whose media a deck may control: this phone and the PCs (never another phone), playing ones first. */
    fun mediaDevices(devices: List<Device>): List<Device> =
        devices.filter { d -> !d.hidden && !d.isAccessory && (d.isSelf || d.agent) && d.online && d.media.let { it != null && (it.playing || !it.title.isNullOrBlank()) } }
            .sortedByDescending { it.media?.playing == true }

    private fun media(devices: List<Device>): List<DeckMedia> = mediaDevices(devices).take(Deck.MAX_MEDIA).mapIndexed { n, d ->
        val m = d.media!!
        DeckMedia(
            id = Deck.handle(K_DEVICE, d.id), device = Deck.clip(d.name, 40), kind = if (d.agent) "pc" else "phone",
            title = Deck.clip(m.title?.takeIf { it.isNotBlank() } ?: m.app.ifBlank { "Playing" }), artist = Deck.clip(m.artist, 60),
            app = Deck.clip(m.app, 40), playing = m.playing, positionMs = m.positionMs, durationMs = m.durationMs,
            at = Times.parse(m.at)?.toEpochMilli(), canPrev = m.canPrev, canNext = m.canNext,
            art = m.art?.takeIf { n == 0 && it.startsWith(MediaControl.ART_PREFIX) && it.length <= Deck.ART_CHARS },
        )
    }

    fun volumeDevices(devices: List<Device>): List<Device> =
        devices.filter { it.agent && it.online && !it.isAccessory && !it.hidden && it.volume != null && Actions.VOLUME_SET in it.actions }

    private fun volumes(devices: List<Device>): List<DeckVolume> = volumeDevices(devices).take(Deck.MAX_VOLUMES).map { d ->
        DeckVolume(Deck.handle(K_DEVICE, d.id), Deck.clip(d.name, 40), d.volume!!.level.coerceIn(0, 100), d.volume.muted)
    }

    /** The Home devices a deck switches, in the order it lists them (lights first, each kind by name). */
    fun homeDevices(v: HomeView): List<HomeDevice> =
        SmartHome.groups(v.devices).flatMap { it.second }.filter { it.kind in SWITCHED && SmartHome.switchable(it) }

    private fun home(homes: List<Pair<String, HomeView>>): DeckHome? {
        val on = homes.filter { it.second.on }
        if (on.isEmpty()) return null
        val devices = on.flatMap { (pc, v) -> homeDevices(v).map { pc to it } }.take(Deck.MAX_HOME_DEVICES).map { (pc, d) ->
            val s = d.state
            DeckHomeDevice(
                id = Deck.handle(K_HOME, "$pc/${d.id}"), name = Deck.clip(d.name, 40), kind = d.kind, line = Deck.clip(SmartHome.line(d), 60),
                online = s?.online == true, on = s?.on, brightness = s?.brightness?.takeIf { d.kind == SmartHome.LIGHT }?.coerceIn(1, 100),
            )
        }
        val scenes = on.flatMap { (pc, v) -> v.scenes.map { pc to it } }.take(Deck.MAX_HOME_SCENES)
            .map { (pc, s) -> DeckHomeScene(Deck.handle(K_SCENE, "$pc/${s.id}"), Deck.clip(s.name.ifBlank { "Scene" }, 40)) }
        val message = on.firstNotNullOfOrNull { it.second.error?.takeIf { e -> e.isNotBlank() } }
        if (devices.isEmpty() && scenes.isEmpty() && message == null) return null
        return DeckHome(Deck.clip(on.first().second.pc, 40), devices, scenes, message?.let { Deck.clip(it, 120) })
    }

    private fun agent(a: AgentItem): DeckAgent = DeckAgent(
        id = Deck.handle(K_AGENT, a.key), agent = Deck.clip(a.msg.agent, 40), pc = Deck.clip(a.pcName, 40),
        title = Deck.clip(a.msg.title, 120), body = Deck.clip(a.msg.body, Deck.BODY),
        options = a.msg.options.take(Deck.MAX_OPTIONS).map { Deck.clip(it, 60) }, allowText = a.msg.allowText,
        urgent = a.msg.urgent, expiresAt = a.msg.expiresAt?.toEpochMilli(),
    )

    // ---- the way back: a handle names something only among what the Orbit app holds now ----

    fun pin(handle: String, pins: List<QuickAction>): QuickAction? =
        pins.take(Deck.MAX_SHORTCUTS).firstOrNull { Deck.handle(K_QUICK, it.id) == handle }

    fun device(handle: String, devices: List<Device>): Device? = devices.firstOrNull { Deck.handle(K_DEVICE, it.id) == handle }

    /** The PC id and device of a Home handle. */
    fun homeDevice(handle: String, homes: List<Pair<String, HomeView>>): Pair<String, HomeDevice>? =
        homes.firstNotNullOfOrNull { (pc, v) -> homeDevices(v).firstOrNull { Deck.handle(K_HOME, "$pc/${it.id}") == handle }?.let { pc to it } }

    fun homeScene(handle: String, homes: List<Pair<String, HomeView>>): Pair<String, HomeScene>? =
        homes.firstNotNullOfOrNull { (pc, v) -> v.scenes.firstOrNull { Deck.handle(K_SCENE, "$pc/${it.id}") == handle }?.let { pc to it } }

    /** An open question by its handle. */
    fun agent(handle: String, items: List<AgentItem>, now: Instant = Instant.now()): AgentItem? =
        AgentMsgs.waiting(items, now).firstOrNull { Deck.handle(K_AGENT, it.key) == handle }

    /** An unread report by its handle. */
    fun report(handle: String, items: List<AgentItem>): AgentItem? =
        items.firstOrNull { it.msg.kind == AgentMsg.REPORT && Deck.handle(K_AGENT, it.key) == handle }

    /** The answer [index] stands for: the option in full, as its PC wants it. */
    fun answer(item: AgentItem, index: Int?): String? = index?.let { item.msg.options.getOrNull(it) }
}
