// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import java.time.Instant

// The Morning card (docs/PROTOCOL.md 63): once a day a PC tells the phone in use what its agents finished in the quiet
// hours, what failed and what waits. `agent_morning_end` takes it away: it was seen on another device.

/** One line. [id] is its message; a session that left no message has none, and opens the inbox. */
@Serializable data class AgentMorningLine(val kind: String = "", val id: String = "", val agent: String = "", val title: String = "", val project: String = "")

/** `agent_morning`. [lines] are the first of [total]; [until] (RFC3339): the next quiet hours, the card goes then. */
@Serializable data class AgentMorningBody(
    val pc: String = "", val pcName: String = "", val title: String = "",
    val lines: List<AgentMorningLine> = emptyList(), val total: Int = 0, val until: String? = null,
)

/** `agent_morning_end`. */
@Serializable data class AgentMorningEndBody(val pc: String = "")

@Serializable internal data class AgentMorningSeen(val ids: List<String> = emptyList())

object AgentMorning {
    const val CARD = "agent_morning"
    const val END = "agent_morning_end"
    /** As many lines as fit an expanded notification. */
    const val LINES = 6

    /** What [l] says: "Failed: Build broke". */
    fun line(l: AgentMorningLine): String {
        val kind = when (l.kind) {
            "waiting" -> "Waits for you"
            "failed" -> "Failed"
            "missed" -> "Not answered in time"
            else -> "Finished"
        }
        val what = l.title.replace(Regex("\\s+"), " ").trim().ifEmpty { l.agent.ifBlank { "An agent" } }
        return "$kind: ${what.take(120)}"
    }

    /** "and 3 more", null when every line shows. */
    fun more(b: AgentMorningBody): String? = (maxOf(b.total, b.lines.size) - minOf(b.lines.size, LINES)).takeIf { it > 0 }?.let { "and $it more" }

    /** How long the card may stay, in ms; null: it came too late (the next quiet hours began) or says nothing. */
    fun stays(b: AgentMorningBody, now: Instant): Long? {
        if (b.lines.isEmpty() || b.title.isBlank()) return null
        val until = Times.parse(b.until) ?: return DAY
        return (until.toEpochMilli() - now.toEpochMilli()).takeIf { it > 0 }?.coerceAtMost(DAY)
    }

    private const val DAY = 24 * 3_600_000L
}
