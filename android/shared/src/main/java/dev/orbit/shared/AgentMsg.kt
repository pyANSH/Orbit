// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import java.time.Duration
import java.time.Instant

// Agent messages (docs/NOTES.md 6): what AI agents on a PC tell and ask the user — alerts, questions (the agent waits
// for the answer), completion reports, and "call me" (urgent: the phones ring). Read with `GET /api/agent/messages`
// from each paired PC (needs "notify" allowed for this phone); answered on the PC that owns the message.

@Serializable
data class AgentMsg(
    val id: String,
    val kind: String = ALERT, // alert | question | report
    val agent: String = "",
    val title: String = "",
    /** Markdown. */
    val body: String = "",
    val level: String = "", // info | success | warn | error
    val options: List<String> = emptyList(),
    val allowText: Boolean = false,
    val urgent: Boolean = false,
    val state: String = DONE, // open | answered | dismissed | expired (questions); done (others)
    val answer: String = "",
    val answeredBy: String = "",
    val answeredAt: String? = null,
    val expires: String? = null,
    /** Reports: the vault note that holds it. */
    val note: String = "",
    /** The PC the agent runs on, as it names itself. */
    val device: String = "",
    val created: String = "",
    val read: Boolean = false,
    /** An open question: its PC writes down a spoken answer ([AgentSpeech]). */
    val speech: Boolean = false,
    /** Where the agent's chat is (PROTOCOL 42.6), as the PC sent it; use [openApp]. */
    val open: AgentOpen? = null,
    /**
     * A form (PROTOCOL 67): several questions answered together. [details] is the agent's own text ([body] is written
     * for apps without forms); [answers] one per question once answered ("" = not answered, from an app without forms).
     */
    val questions: List<AgentQuestion> = emptyList(),
    val details: String = "",
    val answers: List<String> = emptyList(),
    /** The id of the live call this question opened ([LiveCallView]); it opens on the call's screen. "" = an ordinary message. */
    val live: String = "",
) {
    val isQuestion: Boolean get() = kind == QUESTION
    val isForm: Boolean get() = isQuestion && questions.isNotEmpty()
    /** The agent's app to go back to, when its kind is one this app knows ([AgentOpen.usable]); null = no button. */
    val openApp: AgentOpen? get() = open?.usable()
    val createdAt: Instant? get() = Times.parse(created)
    val expiresAt: Instant? get() = Times.parse(expires)

    companion object {
        const val ALERT = "alert"
        const val QUESTION = "question"
        const val REPORT = "report"
        const val OPEN = "open"
        const val ANSWERED = "answered"
        const val DISMISSED = "dismissed"
        const val EXPIRED = "expired"
        const val DONE = "done"
    }
}

/**
 * PROTOCOL 42.6 "Back to the agent's app": [label] is the button's text ("Open in T3 Code"); [web] the hosted app,
 * only for kinds that have one. [env] / [thread] are informational: the phone never builds a link from them, it asks
 * the PC (`POST /api/agent/messages/{id}/open`).
 */
@Serializable
data class AgentOpen(
    val kind: String = "",
    val env: String = "",
    val thread: String = "",
    val label: String = "",
    val web: String = "",
) {
    /** This, when [kind] is known: a label to show, [web] kept only when it is `https://`. Null = ignore it. */
    fun usable(): AgentOpen? {
        if (kind !in KNOWN) return null
        return copy(label = label.trim().ifBlank { DEFAULT_LABELS[kind].orEmpty() }.take(60), web = web.trim().takeIf { isHttps(it) }.orEmpty())
    }

    companion object {
        const val T3CODE = "t3code"
        /** The kinds this app shows a button for; any other is ignored. */
        val KNOWN = setOf(T3CODE)
        private val DEFAULT_LABELS = mapOf(T3CODE to "Open in T3 Code")
        private fun isHttps(u: String): Boolean = u.startsWith("https://", ignoreCase = true) && u.length > 8 && u.none { it.isWhitespace() }
    }
}

/** One question of a form (PROTOCOL 67): its own buttons and, when [allowText], a typed answer. */
@Serializable
data class AgentQuestion(
    val question: String = "",
    /** Markdown. */
    val details: String = "",
    val options: List<String> = emptyList(),
    val allowText: Boolean = false,
) {
    /** Takes a typed answer: the PC allows it, or there is no button to pick. */
    val takesText: Boolean get() = allowText || options.isEmpty()
}

/** `POST /api/agent/messages/{id}/open`'s answer: [locked] = the PC is locked, it opens after sign-in. */
@Serializable data class AgentOpenResult(val ok: Boolean = false, val locked: Boolean = false, val text: String = "")

@Serializable data class AgentMsgList(val messages: List<AgentMsg> = emptyList(), val unread: Int = 0)

@Serializable internal data class AgentAnswerRequest(val answer: String)
@Serializable internal data class AgentFormAnswerRequest(val answers: List<String>)
@Serializable internal data class AgentReadRequest(val ids: List<String> = emptyList())

/** A message with the paired PC it came from (ids are only unique per PC). */
data class AgentItem(val pcId: String, val pcName: String, val msg: AgentMsg) {
    val key: String get() = "$pcId/${msg.id}"
}

enum class AgentFilter(val label: String) { All("All"), Questions("Questions"), Reports("Reports"), Alerts("Alerts") }

object AgentMsgs {
    /** A message key (`pcId/msgId`) taken apart; null when it isn't one. */
    fun parseKey(key: String): Pair<String, String>? {
        val i = key.lastIndexOf('/')
        return if (i <= 0 || i == key.length - 1) null else key.substring(0, i) to key.substring(i + 1)
    }

    /**
     * Every PC's messages as one inbox: newest first (a message without a readable time last), each tagged with
     * its PC. The same PC listed twice counts once.
     */
    fun merge(perPc: Map<String, Pair<String, List<AgentMsg>>>): List<AgentItem> =
        perPc.flatMap { (id, v) -> v.second.distinctBy { it.id }.map { AgentItem(id, v.first, it) } }
            .sortedWith(compareByDescending<AgentItem> { it.msg.createdAt ?: Instant.EPOCH }.thenBy { it.pcId }.thenBy { it.msg.id })

    fun filter(items: List<AgentItem>, f: AgentFilter): List<AgentItem> = when (f) {
        AgentFilter.All -> items
        AgentFilter.Questions -> items.filter { it.msg.kind == AgentMsg.QUESTION }
        AgentFilter.Reports -> items.filter { it.msg.kind == AgentMsg.REPORT }
        AgentFilter.Alerts -> items.filter { it.msg.kind == AgentMsg.ALERT }
    }

    fun unread(items: List<AgentItem>): Int = items.count { !it.msg.read }

    /** What "Delete all" removes: everything but the questions still open on their PC. */
    fun deletable(items: List<AgentItem>): List<AgentItem> = items.filter { it.msg.state != AgentMsg.OPEN }

    /** This answer to `DELETE /api/agent/messages` is an older PC's, which only deletes one message at a time. */
    fun noDeleteAll(code: Int): Boolean = code == 404 || code == 405

    /** A question that still takes an answer (the PC marks it expired a little later than its time). */
    fun isOpen(m: AgentMsg, now: Instant = Instant.now()): Boolean =
        m.isQuestion && m.state == AgentMsg.OPEN && (m.expiresAt?.isAfter(now) ?: true)

    /** The questions waiting for an answer, the one that runs out first on top. */
    fun waiting(items: List<AgentItem>, now: Instant = Instant.now()): List<AgentItem> =
        items.filter { isOpen(it.msg, now) }.sortedBy { it.msg.expiresAt ?: Instant.MAX }

    fun kindLabel(m: AgentMsg): String = when (m.kind) {
        AgentMsg.QUESTION -> "Question"
        AgentMsg.REPORT -> "Report"
        else -> if (m.urgent) "Urgent alert" else "Alert"
    }

    /** Where a message stands, in words: "Waiting for your answer · 4:59 left", "Answered “Yes” on Pixel", "Expired". */
    fun stateLabel(m: AgentMsg, now: Instant = Instant.now()): String = when {
        !m.isQuestion -> when (m.level) {
            "success" -> "Done"
            "warn" -> "Warning"
            "error" -> "Failed"
            else -> if (m.kind == AgentMsg.REPORT) "Report" else "Alert"
        }
        isOpen(m, now) -> "Waiting for your answer" + (countdown(m.expiresAt, now)?.let { " · $it" } ?: "")
        m.state == AgentMsg.ANSWERED && m.isForm -> "Answered ${m.questions.size} questions" + if (m.answeredBy.isNotBlank()) " on ${m.answeredBy}" else ""
        m.state == AgentMsg.ANSWERED -> "Answered “${m.answer.lineSequence().firstOrNull().orEmpty().take(60)}”" + if (m.answeredBy.isNotBlank()) " on ${m.answeredBy}" else ""
        m.state == AgentMsg.DISMISSED -> "Dismissed" + if (m.answeredBy.isNotBlank()) " on ${m.answeredBy}" else ""
        else -> "Expired without an answer"
    }

    /** Time left to answer: "4:59 left", "1 h 12 min left", "2 d left"; null = no limit known; "Expired" when over. */
    fun countdown(expires: Instant?, now: Instant = Instant.now()): String? {
        if (expires == null) return null
        val s = Duration.between(now, expires).seconds
        return when {
            s <= 0 -> "Expired"
            s < 3600 -> "%d:%02d left".format(s / 60, s % 60)
            s < 86_400 -> "${s / 3600} h ${s % 3600 / 60} min left"
            else -> "${s / 86_400} d left"
        }
    }

    /** The share of the answer time that is left, 0..1 (for a progress bar); null without both times. */
    fun remaining(m: AgentMsg, now: Instant = Instant.now()): Float? {
        val from = m.createdAt ?: return null
        val to = m.expiresAt ?: return null
        val all = Duration.between(from, to).toMillis()
        if (all <= 0) return null
        return (Duration.between(now, to).toMillis().toFloat() / all).coerceIn(0f, 1f)
    }

    /** The title of the `alert` a PC broadcasts for a message (server: xtAlertTitle(agent, verb + title)). */
    fun alertTitle(m: AgentMsg): String {
        val title = when (m.kind) {
            AgentMsg.QUESTION -> "asks: "
            AgentMsg.REPORT -> "report: "
            else -> ""
        } + m.title
        return if (m.agent.isEmpty() || title.startsWith(m.agent, ignoreCase = true)) title else "${m.agent}: $title"
    }

    /**
     * The message an `alert` from a PC is about: the newest one of that PC whose broadcast title is [alertTitle]
     * and that is at most [maxAge] old. Null = an ordinary alert (not from an agent, or already gone).
     */
    fun forAlert(msgs: List<AgentMsg>, alertTitle: String, now: Instant = Instant.now(), maxAge: Duration = Duration.ofMinutes(5)): AgentMsg? =
        msgs.filter { alertTitle(it) == alertTitle.trim() && recent(it, now, maxAge) }.maxByOrNull { it.createdAt ?: Instant.EPOCH }

    private fun recent(m: AgentMsg, now: Instant, maxAge: Duration): Boolean {
        val at = m.createdAt ?: return false
        return Duration.between(at, now) <= maxAge
    }

    /** What an answer may be: one of the options, or any text when the question allows it. Null = fine, else why not. */
    fun answerProblem(m: AgentMsg, answer: String, now: Instant = Instant.now()): String? = when {
        !isOpen(m, now) -> "This question is closed"
        answer.isBlank() -> "Write an answer first"
        !m.allowText && answer.trim() !in m.options -> "Choose one of the answers"
        else -> null
    }

    /**
     * What a form's answers may be: one per question, each one of its buttons or, where it takes text, anything
     * typed. Null = fine, else why not (the first question that isn't answered yet).
     */
    fun formProblem(m: AgentMsg, answers: List<String>, now: Instant = Instant.now()): String? {
        if (!isOpen(m, now)) return "This question is closed"
        if (answers.size != m.questions.size) return "Answer every question"
        m.questions.forEachIndexed { i, q ->
            val a = answers[i].trim()
            if (a.isEmpty()) return "Answer question ${i + 1} first"
            if (!q.takesText && a !in q.options) return "Question ${i + 1}: choose one of its answers"
        }
        return null
    }

    /** What to tell the user after asking the PC to open the agent's app: its own words, else a plain one. */
    fun openedText(r: AgentOpenResult, pcName: String, label: String): String = r.text.trim().ifBlank {
        if (r.locked) "Opens on $pcName after you sign in" else label.removePrefix("Open ").let { "Opened ${it.ifBlank { "on $pcName" }}" }
    }

    /** An error answer to `/open`: [errorText], except that 409 means the message has no app to open (any more). */
    fun openErrorText(code: Int, message: String, pcName: String): String =
        if (code == 409) "There's no app to open for this message on $pcName" else errorText(code, message, pcName)

    /** What to tell the user for an error answer from the agent-messages API. */
    fun errorText(code: Int, message: String, pcName: String): String = when {
        code == 0 -> "$pcName isn't in reach"
        // the PC names what this phone isn't allowed there (e.g. approving what AI agents ask to run)
        code == 403 && message.contains("isn't allowed", ignoreCase = true) ->
            message.trim().replaceFirstChar { it.uppercase() }.removeSuffix(".") + ". To change it, on $pcName: Orbithread → Settings → Paired devices → this phone."
        code == 403 -> "$pcName doesn't share notifications with this phone. On $pcName: Orbithread → Settings → Paired devices → this phone → allow Notifications."
        code == 404 && message.contains("no such message", ignoreCase = true) -> "That message is gone"
        code == 404 || code == 405 -> "Update Orbithread on $pcName to see agent messages."
        code == 409 -> message.replaceFirstChar { it.uppercase() }.ifBlank { "It was answered already" }
        else -> message
    }
}
