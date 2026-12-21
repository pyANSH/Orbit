// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.MapSerializer
import kotlinx.serialization.builtins.serializer
import java.time.Instant

/**
 * A command saved on a PC as this phone sees it (PROTOCOL 57): what to draw and how its last run ended. The PC never
 * sends the command's text, its shell or its folder, and this phone can only name it by [id] to start it.
 */
@Serializable
data class PhoneCommand(
    val id: String,
    val name: String = "",
    val icon: String? = null,
    /** The person at the PC marked it safe for one tap; without that the phone asks for a hold first. */
    val oneTap: Boolean = false,
    val running: Boolean = false,
    val last: PhoneRun? = null,
)

/** How a run went, without what it printed. [mine]: this phone started it, so it may read its output. */
@Serializable
data class PhoneRun(
    val id: String,
    val state: String = "",
    val exit: Int = 0,
    val ms: Long = 0,
    val startedAt: String = "",
    val mine: Boolean = false,
)

/** GET /api/run/commands. [ask]: that PC asks at its own screen before each run this phone starts. */
@Serializable
data class PhoneCommandList(val commands: List<PhoneCommand> = emptyList(), val ask: Boolean = false)

/** A run with what it printed so far (at most 64 KB; [cut]: there was more). Only the phone that started it gets one. */
@Serializable
data class CommandRun(
    val id: String,
    val command: String = "",
    val name: String = "",
    val state: String = "",
    val exit: Int = 0,
    val startedAt: String = "",
    val ms: Long = 0,
    val by: String = "",
    val output: String = "",
    val cut: Boolean = false,
    val error: String? = null,
)

/** How a run's state reads: one of five tones the screens colour. */
enum class RunTone { None, Running, Ok, Failed, Warn }

/** Saved commands (PROTOCOL 57): the routes, the states and the words for them. Pure but for [known]. */
object RunCommands {
    /** The PC feature (features.json "commands"); off there, the PC answers 403 to every route below. */
    const val FEATURE = "commands"
    const val LIST = "/api/run/commands"
    fun runPath(commandId: String) = "$LIST/${urlEncode(commandId)}"
    fun statePath(runId: String) = "/api/run/runs/${urlEncode(runId)}"
    fun stopPath(runId: String) = "${statePath(runId)}/stop"

    const val RUNNING = "running"
    const val DONE = "done"
    const val FAILED = "failed"
    const val TIMEOUT = "timeout"
    const val STOPPED = "stopped"

    /** While something runs its state is asked for this often; otherwise the list every [IDLE_POLL_MS]. */
    const val RUN_POLL_MS = 1_200L
    const val IDLE_POLL_MS = 15_000L
    /** Starting waits this long for the answer: a PC that asks first gives its person a minute. */
    const val START_TIMEOUT_MS = 75_000

    private val ID = Regex("[a-z0-9]{4,16}")
    /** A command id as the PC makes them. Anything else never reaches a URL. */
    fun validId(id: String): Boolean = ID.matches(id)

    /**
     * Each paired PC's commands as last heard (PC id → list), so a pinned command can be drawn without a request.
     * Set by the app when a PC answers, and from [unpack] when it starts.
     */
    @Volatile var known: Map<String, List<PhoneCommand>> = emptyMap()

    /** The PC offers Commands: its live config was heard ([off] non-null) and doesn't list it as off. */
    fun offered(off: Set<String>?): Boolean = off != null && FEATURE !in off

    fun running(c: PhoneCommand): Boolean = c.running || c.last?.state == RUNNING

    fun tone(state: String?): RunTone = when (state) {
        null, "" -> RunTone.None
        RUNNING -> RunTone.Running
        DONE -> RunTone.Ok
        FAILED -> RunTone.Failed
        else -> RunTone.Warn // ran out of time, or stopped
    }

    /** "Running", "Worked", "Failed, exit 3", "Ran out of time", "Stopped"; empty for a command that never ran. */
    fun word(state: String?, exit: Int = 0): String = when (state) {
        null, "" -> ""
        RUNNING -> "Running"
        DONE -> "Worked"
        FAILED -> if (exit > 0) "Failed, exit $exit" else "Failed"
        TIMEOUT -> "Ran out of time"
        STOPPED -> "Stopped"
        else -> state.replaceFirstChar { it.uppercase() }
    }

    /** "0.4 s", "48 s", "3 min 5 s", "1 h 2 min". */
    fun took(ms: Long): String {
        if (ms < 950) return "${maxOf(1, Math.round(ms / 100.0).toInt()) / 10.0} s"
        val s = Math.round(ms / 1000.0)
        return when {
            s < 60 -> "$s s"
            s < 3600 -> if (s % 60 == 0L) "${s / 60} min" else "${s / 60} min ${s % 60} s"
            else -> if (s % 3600 < 60) "${s / 3600} h" else "${s / 3600} h ${(s % 3600) / 60} min"
        }
    }

    /** A command's last run in one line: "Worked in 48 s · 3 min ago", "Running for 12 s", "Not run yet". */
    fun line(last: PhoneRun?, now: Instant = Instant.now()): String {
        if (last == null) return "Not run yet"
        val w = word(last.state, last.exit)
        if (last.state == RUNNING) return "$w for ${took(last.ms)}"
        val how = when (last.state) {
            DONE -> "$w in ${took(last.ms)}"
            TIMEOUT -> "$w after ${took(last.ms)}"
            FAILED -> "$w after ${took(last.ms)}"
            else -> w
        }
        val ago = Format.relativeTime(last.startedAt, now)
        return if (ago.isBlank()) how else "$how · $ago"
    }

    /** A finished or running run in one line for its sheet: "Failed, exit 3 after 2 s". */
    fun line(r: CommandRun): String {
        val w = word(r.state, r.exit)
        return when (r.state) {
            RUNNING -> "$w for ${took(r.ms)}"
            DONE -> "$w in ${took(r.ms)}"
            FAILED, TIMEOUT -> "$w after ${took(r.ms)}"
            else -> w
        }
    }

    /** The command's icon among the shared set; the dashboard's picker offers exactly these names. */
    fun iconRes(icon: String?): Int = when (icon?.lowercase()) {
        "play" -> R.drawable.ic_play
        "refresh" -> R.drawable.ic_refresh
        "power" -> R.drawable.ic_power
        "download" -> R.drawable.ic_archive
        "upload" -> R.drawable.ic_upload
        "folder" -> R.drawable.ic_folder
        "database" -> R.drawable.ic_table
        "globe" -> R.drawable.ic_globe
        "server" -> R.drawable.ic_server
        "package" -> R.drawable.ic_archive
        "sparkles" -> R.drawable.ic_sparkles
        "moon" -> R.drawable.ic_sleep
        "coffee" -> R.drawable.ic_coffee
        "music" -> R.drawable.ic_volume_up
        "lock" -> R.drawable.ic_lock
        else -> R.drawable.ic_terminal
    }

    /**
     * Why the PC ([pc]: its name) didn't start, read or stop a command, in words a person can act on. The PC's own
     * sentence is kept when it has one that says more than the code.
     */
    fun explain(code: Int, message: String, pc: String?): String {
        val name = pc?.ifBlank { null } ?: "The PC"
        return when {
            code == 0 -> if (message == OrbitOff.MESSAGE) "$message." else "$name isn't reachable right now."
            code == 403 && message.contains("module off", ignoreCase = true) -> "Commands is turned off on $name."
            code == 403 && message.contains("wasn't allowed", ignoreCase = true) -> "It wasn't allowed on $name."
            code == 403 -> "$name doesn't let this phone run commands. Allow “Run saved commands” for it there."
            code == 404 && message.contains("run", ignoreCase = true) && !message.contains("command", ignoreCase = true) -> "$name no longer keeps that run."
            code == 404 -> "That command isn't on $name any more."
            code == 409 -> "It is already running on $name."
            code == 429 -> "$name is running as many commands as it allows. Try again when one has ended."
            code == 423 || code == 503 -> message.ifBlank { "$name can't run it right now." }
            else -> message.ifBlank { "$name refused ($code)." }
        }
    }

    /** [known] with [pcId]'s list replaced (null: that PC has none to offer any more). */
    fun with(all: Map<String, List<PhoneCommand>>, pcId: String, list: List<PhoneCommand>?): Map<String, List<PhoneCommand>> =
        if (list == null) all - pcId else all + (pcId to list)

    /**
     * [all] as the phone keeps it between starts, so a pinned command still has its name and icon before its PC
     * answers: ids, names, icons and the one-tap mark. How runs went is left out: it would be old by then.
     */
    fun pack(all: Map<String, List<PhoneCommand>>): String =
        OrbitJson.encodeToString(KEPT, all.mapValues { (_, l) -> l.map { PhoneCommand(it.id, it.name, it.icon, it.oneTap) } })

    fun unpack(s: String?): Map<String, List<PhoneCommand>> =
        if (s.isNullOrBlank()) emptyMap() else runCatching { OrbitJson.decodeFromString(KEPT, s) }.getOrDefault(emptyMap())

    private val KEPT = MapSerializer(String.serializer(), ListSerializer(PhoneCommand.serializer()))

    private fun urlEncode(s: String): String = java.net.URLEncoder.encode(s, "UTF-8")
}
