// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import java.time.Instant

// The sessions of the coding agents on a PC, and one session's page (docs/PROTOCOL.md 42 and 62): its steps, and
// for Claude Code the files it changed, its output and replies, and writing to it. Read from each paired PC (needs
// "notify" allowed for this phone); writing needs "agent_prompt" there, which is off until the user allows it.

@Serializable data class AgentStep(val at: String = "", val kind: String = "", val tool: String = "", val text: String = "")

@Serializable
data class AgentSession(
    val id: String,
    val agent: String = "",
    val project: String = "",
    val state: String = "idle", // idle | working | needs | done | ended
    val detail: String = "",
    val updated: String = "",
    /** Oldest first. */
    val steps: List<AgentStep> = emptyList(),
)

/** `GET /api/agent/sessions`: [ended] sessions can still be read, and continued. */
@Serializable data class AgentSessionList(val sessions: List<AgentSession> = emptyList(), val ended: List<AgentSession> = emptyList())

/** A code change ([DIFF]), what a command printed ([OUTPUT]) or what the agent said ([REPLY]). */
@Serializable
data class SessionItem(
    val id: String = "",
    val at: String = "",
    val kind: String = "",
    val tool: String = "",
    val title: String = "",
    val text: String = "",
    val added: Int = 0,
    val removed: Int = 0,
    val created: Boolean = false,
    val failed: Boolean = false,
    /** Characters left out of [text]. */
    val cut: Int = 0,
    /** Why [text] is empty: secret | image. */
    val hidden: String = "",
) {
    companion object {
        const val DIFF = "diff"
        const val OUTPUT = "output"
        const val REPLY = "reply"
    }
}

/** What the user wrote to a session, and where it is. */
@Serializable
data class SessionPrompt(
    val id: String,
    val text: String = "",
    val by: String = "",
    val state: String = "", // waiting | sent | delivered | failed | cancelled
    val how: String = "live", // live | resume
    val reason: String = "",
    val running: Boolean = false,
    val created: String = "",
)

/** Whether this phone can write to the session now, and [text] for people: why not, or what will happen. */
@Serializable data class SessionTalk(val can: Boolean = false, val how: String = "live", val code: String = "", val text: String = "", val ask: Boolean = false)

@Serializable
data class SessionView(
    val session: AgentSession,
    val ended: Boolean = false,
    val content: Boolean = false,
    val items: List<SessionItem> = emptyList(),
    val prompts: List<SessionPrompt> = emptyList(),
    val talk: SessionTalk = SessionTalk(),
)

@Serializable internal data class SessionPromptRequest(val session: String, val text: String, val resume: Boolean)

/** A session with the paired PC it runs on. */
data class PcSession(val pcId: String, val pcName: String, val session: AgentSession) {
    val key: String get() = "$pcId/${session.id}"
}

object AgentSessions {
    /** The longest message a PC takes, in characters. */
    const val MAX_PROMPT = 8000

    enum class Tone { Wait, Good, Bad, Quiet }

    private val RANK = mapOf("needs" to 0, "working" to 1, "idle" to 2, "done" to 3, "ended" to 4)

    /** Every PC's sessions as one list: the one that needs the user first, ended ones last, else the newest first. */
    fun merge(perPc: Map<String, Pair<String, AgentSessionList>>): List<PcSession> =
        perPc.flatMap { (id, v) -> (v.second.sessions + v.second.ended.map { it.copy(state = "ended") }).map { PcSession(id, v.first, it) } }
            .distinctBy { it.key }
            .sortedWith(compareBy<PcSession> { RANK[it.session.state] ?: 3 }.thenByDescending { Times.parse(it.session.updated) ?: Instant.EPOCH })

    fun stateLabel(s: AgentSession): Pair<String, Tone> = when (s.state) {
        "working" -> "Working" to Tone.Good
        "needs" -> "Needs you" to Tone.Wait
        "done" -> "Finished" to Tone.Good
        "ended" -> "Ended" to Tone.Quiet
        else -> "Ready" to Tone.Quiet
    }

    /** Where a message is, in plain words. Handed over is not delivered: only the session's own word is. */
    fun promptLabel(p: SessionPrompt): Pair<String, Tone> = when (p.state) {
        "waiting" -> "Waiting" to Tone.Wait
        "sent" -> (if (p.how == "resume") "Starting" else "Handed over, not confirmed yet") to Tone.Wait
        "delivered" -> (if (p.running) "Delivered · working on it" else "Delivered") to Tone.Good
        "failed" -> "Failed" to Tone.Bad
        "cancelled" -> "Taken back" to Tone.Quiet
        else -> p.state.replaceFirstChar { it.uppercase() } to Tone.Quiet
    }

    /** The button on a message: one nobody took can be taken back, a run in the background stopped. */
    fun stopLabel(p: SessionPrompt): String? = if (p.state == "waiting") "Take back" else if (p.running) "Stop" else null

    /** One file's changes, oldest first. */
    data class FileChange(val file: String, val changes: List<SessionItem>) {
        val added: Int get() = changes.sumOf { it.added }
        val removed: Int get() = changes.sumOf { it.removed }
        val created: Boolean get() = changes.any { it.created }
    }

    /** The changes by file, the one changed last first. */
    fun files(items: List<SessionItem>): List<FileChange> =
        items.withIndex().filter { it.value.kind == SessionItem.DIFF }.groupBy { it.value.title }.entries
            .sortedByDescending { it.value.last().index }.map { (f, l) -> FileChange(f, l.map { it.value }) }

    /** Output and replies, newest first. */
    fun talk(items: List<SessionItem>): List<SessionItem> = items.filter { it.kind == SessionItem.OUTPUT || it.kind == SessionItem.REPLY }.asReversed()

    fun hiddenText(i: SessionItem): String = if (i.hidden == "image") "A picture. Not shown here." else "Not shown: this looks like it holds a secret."

    /** Why [text] can't be sent as it is; null = it can. */
    fun problem(text: String): String? {
        val n = text.trim().let { it.codePointCount(0, it.length) }
        return when {
            n == 0 -> "Write a message first"
            n > MAX_PROMPT -> "${n - MAX_PROMPT} characters too long"
            else -> null
        }
    }

    fun errorText(code: Int, message: String, pcName: String): String = when {
        code == 404 && !message.contains("any more") -> "Update Orbithread on $pcName to open its agents' sessions."
        code == 404 || code == 409 -> message.replaceFirstChar { it.uppercase() }
        else -> AgentMsgs.errorText(code, message, pcName)
    }
}
