// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import dev.orbit.shared.DeckAgent

enum class LimitTone { Fine, Near, Full }

/** How the deck draws and words an agent's limits. */
object LimitWords {
    const val SEGMENTS = 20
    const val NONE = "Limits show up once Claude Code has been used on your PC."

    fun tone(used: Int): LimitTone = when {
        used >= 90 -> LimitTone.Full
        used >= 75 -> LimitTone.Near
        else -> LimitTone.Fine
    }

    /** How many of the bar's [SEGMENTS] are lit; anything used lights one, and only a full limit lights them all. */
    fun lit(used: Int): Int = when {
        used <= 0 -> 0
        used >= 100 -> SEGMENTS
        else -> ((used + 2) * SEGMENTS / 100).coerceIn(1, SEGMENTS - 1)
    }

    /** "Resets in 2 h 10 min"; empty when the time is unknown or past. Both in epoch seconds. Rounded up, so it never promises too early. */
    fun resets(at: Long, now: Long): String {
        if (at <= 0 || at <= now) return ""
        val minutes = (at - now + 59) / 60
        val days = minutes / 1440
        val hours = minutes % 1440 / 60
        val parts = when {
            days >= 2 -> listOf("$days days")
            days == 1L -> listOf("1 day") + listOfNotNull("$hours h".takeIf { hours > 0 })
            hours > 0 -> listOf("$hours h") + listOfNotNull("${minutes % 60} min".takeIf { minutes % 60 > 0 })
            else -> listOf("$minutes min")
        }
        return "Resets in " + parts.joinToString(" ")
    }
}

/** What the card at the foot of the deck's right column offers for a question. */
object AskCard {
    const val MAX_BUTTONS = 3

    /** The answers to show as buttons. Empty: it is answered in Orbit (locked, words wanted, or too many to choose from here). */
    fun buttons(a: DeckAgent?): List<String> = a?.options?.takeIf { it.size in 1..MAX_BUTTONS }.orEmpty()

    /** "Claude asks: push to main?" */
    fun text(a: DeckAgent?, waiting: Int): String = when {
        a == null -> if (waiting > 1) "$waiting agents have a question." else "An agent has a question."
        else -> "${a.agent.ifBlank { "An agent" }} asks: ${a.title.ifBlank { "a question" }}"
    }
}
