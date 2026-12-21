// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.home

import dev.orbit.shared.Deck
import dev.orbit.shared.DeckSnapshot

/** Whether the Orbit app can be asked at all. */
enum class OrbitLink {
    /** Not asked yet. */
    Unknown,
    Ready,
    /** Orbit isn't installed. */
    Missing,
    /** Orbit is installed but older than the deck link. */
    Old,
    /** Orbit is signed with another key than this launcher: Android won't let them talk. */
    Stranger,
    /** Orbit speaks a newer deck than this launcher reads. */
    Newer;

    /** Orbit is on this device, so it can be opened, whether or not the two can talk. */
    val installed: Boolean get() = this != Unknown && this != Missing
}

/** What a tap on the line does. */
enum class GlanceTap { None, OpenDeck, OpenOrbit, GetOrbit }

/** [live]: something is happening now (drawn in the accent). */
data class GlanceLine(val text: String, val tap: GlanceTap = GlanceTap.None, val button: String? = null, val live: Boolean = false)

/**
 * The one line under the clock: the single thing about Orbit worth a glance right now. An agent waiting for you
 * beats everything; then what stands in the way (not installed, not set up, off, out of reach); then what is playing;
 * then who is online. Home itself shows [home]; the deck and the resting clock show this.
 */
object Glance {
    fun line(link: OrbitLink, s: DeckSnapshot?): GlanceLine = when {
        link == OrbitLink.Missing -> GlanceLine("Orbithread isn't installed.", GlanceTap.GetOrbit, "Get Orbithread")
        link == OrbitLink.Old -> GlanceLine("Update Orbithread to use it from here.", GlanceTap.OpenOrbit, "Open Orbithread")
        link == OrbitLink.Stranger -> GlanceLine("This launcher and Orbithread come from different builds, so they can't talk.")
        link == OrbitLink.Newer -> GlanceLine("Update Orbithread Launcher to keep up with Orbithread.")
        s == null -> GlanceLine("")
        s.state == Deck.UNPAIRED -> GlanceLine("Orbithread isn't set up.", GlanceTap.OpenOrbit, "Open Orbithread")
        s.state == Deck.OFF -> GlanceLine("Orbithread is off.", GlanceTap.OpenOrbit, "Open Orbithread")
        s.agentsWaiting > 0 -> GlanceLine(agents(s), GlanceTap.OpenDeck, live = true)
        s.state == Deck.UNREACHABLE -> GlanceLine(s.message.ifBlank { "None of your PCs is in reach." }, GlanceTap.OpenDeck)
        else -> playing(s) ?: GlanceLine(online(s), GlanceTap.OpenDeck)
    }

    /**
     * Home's Orbit line, under the meeting and the agents: only what stands in the way, or what is playing. The agents
     * have their own line ([Agents.line]) and who is online is on the glance page, so otherwise it says nothing.
     */
    fun home(link: OrbitLink, s: DeckSnapshot?): GlanceLine = when {
        link != OrbitLink.Ready || s == null || s.state == Deck.UNPAIRED || s.state == Deck.OFF -> line(link, s)
        s.state == Deck.UNREACHABLE -> line(link, s.copy(agentsWaiting = 0))
        else -> playing(s) ?: GlanceLine("")
    }

    internal fun agents(s: DeckSnapshot): String {
        val first = s.agents.firstOrNull()
        return when {
            s.agentsWaiting > 1 -> "${s.agentsWaiting} agents need you."
            first == null -> "An agent needs you."
            first.title.isBlank() -> "${first.agent.ifBlank { "An agent" }} needs you."
            else -> "${first.agent.ifBlank { "An agent" }} asks: ${first.title}"
        }
    }

    private fun playing(s: DeckSnapshot): GlanceLine? {
        val m = s.media.firstOrNull { it.playing } ?: return null
        val what = listOf(m.title, m.artist).filter { it.isNotBlank() }.joinToString(" · ").ifBlank { m.app.ifBlank { "Something" } }
        return GlanceLine(if (m.device.isBlank()) what else "$what, on ${m.device}", GlanceTap.OpenDeck, live = true)
    }

    internal fun online(s: DeckSnapshot): String {
        val names = s.devices.names
        return when {
            names.isEmpty() -> "Nothing else is online."
            names.size == 1 -> "${names[0]} is online."
            names.size == 2 -> "${names[0]} and ${names[1]} are online."
            else -> "${names[0]}, ${names[1]} and ${names.size - 2} more are online."
        }
    }
}

/** What a tap on the agents line opens: one question or report in Orbit ([handle]), or the deck's Agents. */
sealed interface AgentsTap {
    data class Open(val handle: String) : AgentsTap
    data object Deck : AgentsTap
    data object Orbit : AgentsTap
}

/**
 * The agents in one quiet line under the meeting: [working] says where agents are at work ("Agents at work on Desk PC"),
 * [highlight] is the one thing to look at, drawn in the accent: a question waiting beats a new report.
 */
data class AgentsLine(val working: String?, val highlight: String?, val tap: AgentsTap) {
    /** What the screen reader says, in the order drawn: the highlight first. */
    val description: String get() = listOfNotNull(highlight, working).joinToString(". ")
}

object Agents {
    /** Null when there is nothing to say: no agent at work, none asking, no new report (or Orbit can't be asked). */
    fun line(link: OrbitLink, s: DeckSnapshot?): AgentsLine? {
        if (link != OrbitLink.Ready || s == null || !s.ok) return null
        val working = when (s.working.size) {
            0 -> null
            1 -> "Agents at work on ${s.working[0]}"
            2 -> "Agents at work on ${s.working[0]} and ${s.working[1]}"
            else -> "Agents at work on ${s.working.size} PCs"
        }
        val q = s.agents.firstOrNull()
        val r = s.reports.firstOrNull()
        val (highlight, tap) = when {
            s.agentsWaiting > 1 -> "${s.agentsWaiting} questions waiting" to AgentsTap.Deck
            s.agentsWaiting == 1 && q != null -> "${q.agent.ifBlank { "An agent" }} asks: ${q.title.ifBlank { "a question" }}" to AgentsTap.Open(q.id)
            s.agentsWaiting == 1 -> "A question is waiting" to AgentsTap.Orbit // locked: counted, not shown
            s.reportsUnread > 1 -> "${s.reportsUnread} new reports" to AgentsTap.Orbit
            s.reportsUnread == 1 && r != null -> "New report: ${r.title.ifBlank { r.agent.ifBlank { "an agent" } }}" to AgentsTap.Open(r.id)
            s.reportsUnread == 1 -> "A new report" to AgentsTap.Orbit
            else -> null to AgentsTap.Orbit
        }
        if (working == null && highlight == null) return null
        return AgentsLine(working, highlight, tap)
    }

    /**
     * "Needs you" on home, in one card: the agents' open questions, what else Orbit says needs you (a power action
     * about to run, something left behind, a low battery), and the apps with a notification waiting. Empty = no card.
     */
    fun needs(link: OrbitLink, s: DeckSnapshot?, notified: List<String>): NeedsCard? {
        val ready = link == OrbitLink.Ready && s != null && s.ok
        val questions = if (ready) s!!.agents.take(2) else emptyList()
        val waiting = if (ready) s!!.agentsWaiting else 0
        val needs = if (ready) s!!.needs.take(3) else emptyList()
        val apps = notified.take(MAX_NOTIFIED)
        if (waiting == 0 && needs.isEmpty() && apps.isEmpty()) return null
        return NeedsCard(questions, (waiting - questions.size).coerceAtLeast(0), needs.map { it.text }, apps)
    }

    const val MAX_NOTIFIED = 5
}

/** [more]: questions waiting beyond the [questions] listed (or all of them while Orbit's lock hides them). */
data class NeedsCard(val questions: List<dev.orbit.shared.DeckAgent>, val more: Int, val needs: List<String>, val apps: List<String>)
