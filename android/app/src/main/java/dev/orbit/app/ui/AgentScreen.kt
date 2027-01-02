// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.content.Intent
import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import dev.orbit.app.R
import dev.orbit.app.agent.AgentCallCenter
import dev.orbit.app.agent.AgentInbox
import dev.orbit.app.agent.AgentSessionsFeed
import dev.orbit.app.agent.LiveCallCenter
import dev.orbit.app.agent.SpeakAnswer
import dev.orbit.shared.AgentFilter
import dev.orbit.shared.AgentItem
import dev.orbit.shared.AgentMsg
import dev.orbit.shared.AgentMsgs
import dev.orbit.shared.AgentOpen
import dev.orbit.shared.AgentSpeech
import dev.orbit.shared.Format
import dev.orbit.shared.Markdown
import dev.orbit.shared.MdBlock
import dev.orbit.shared.MdTarget
import dev.orbit.shared.PcSession
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.time.Instant

// Agent messages on the phone (docs/NOTES.md 6): the inbox of what AI agents on the paired PCs tell and ask — alerts,
// questions (the agent waits for the answer), reports — and the full-screen page to read one and answer it.

/** [openKey]: the message (`pcId/msgId`) a notification or the ring asked for; null = the list. */
@Composable
fun AgentScreen(openKey: String?, onBack: () -> Unit, onNote: (String) -> Unit) {
    val context = LocalContext.current
    val inbox = remember { AgentInbox.get(context) }
    val state by inbox.state.collectAsStateWithLifecycle()
    val scope = rememberCoroutineScope()
    val owner = LocalLifecycleOwner.current
    var shownKey by rememberSaveable(openKey) { mutableStateOf(openKey) }
    // The coding agents' sessions (PROTOCOL 62): a section above the messages, and a page of their own.
    val feed = remember { AgentSessionsFeed.get(context) }
    val sessions by feed.list.collectAsStateWithLifecycle()
    var sessionKey by rememberSaveable { mutableStateOf<String?>(null) }
    val session = sessions.firstOrNull { it.key == sessionKey }
    var filter by rememberSaveable { mutableStateOf(AgentFilter.All) }
    val c = Orbit.colors
    val reduced = Orbit.reducedMotion

    // The list is fetched while this screen shows, every 10 s (nothing runs for it in the background).
    LaunchedEffect(owner) {
        owner.lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            while (true) { runCatching { inbox.refresh() }; delay(10_000) }
        }
    }
    LaunchedEffect(owner) {
        owner.lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            while (true) { runCatching { feed.refresh() }; delay(10_000) }
        }
    }
    val now by produceState(Instant.now()) { while (true) { delay(1000); value = Instant.now() } }

    BackHandler(enabled = true) { if (shownKey != null) shownKey = null else if (sessionKey != null) sessionKey = null else onBack() }

    val shown = state.item(shownKey)
    // A live call has its own screen; the list is what stays behind it.
    fun openLive(item: AgentItem) {
        scope.launch { inbox.markRead(listOf(item)) }
        if (!LiveCallCenter.show(context, item)) AgentInbox.toast(context, "Hang up the call you are in first")
    }
    LaunchedEffect(shown?.key) { shown?.takeIf { it.msg.live.isNotEmpty() }?.let { shownKey = null; openLive(it) } }
    // PROTOCOL 42.6: the PC that owns the message opens the agent's app on its chat; how it went shows as a toast.
    var opening by remember { mutableStateOf<String?>(null) } // the key of the message being opened
    fun openOnPc(item: AgentItem) {
        if (opening != null) return
        opening = item.key
        scope.launch {
            val r = inbox.openOnPc(item)
            opening = null
            AgentInbox.toast(context, r.text, long = !r.ok)
        }
    }
    var confirmDelete by remember { mutableStateOf(false) }
    if (confirmDelete) ConfirmDialog(
        "Delete all messages?", "Delete all",
        { confirmDelete = false; scope.launch { inbox.deleteAll()?.let { AgentInbox.toast(context, it, long = true) } } }, { confirmDelete = false },
        text = "They go on every device. Questions still waiting for you stay. Orbithread deletes messages itself after 30 days.",
    )
    Column(Modifier.fillMaxSize().background(c.bg).navigationBarsPadding().imePadding()) {
        if (shownKey == null && sessionKey != null) {
            NotesHeader(
                session?.session?.let { it.project.ifBlank { it.agent } } ?: "Session", session?.let { "${it.session.agent} on ${it.pcName}" } ?: "Looking for it…",
                if (session == null) c.offline else c.live, onBack = { sessionKey = null },
            ) {}
            Box(Modifier.weight(1f)) {
                if (session != null) SessionPage(feed, session, now)
                else NotesEmpty(R.drawable.ic_terminal, "This session isn't there", "It was hidden, or its PC isn't in reach.", "Show the inbox") { sessionKey = null }
            }
            return@Column
        }
        val waiting = remember(state.items, now.epochSecond / 5) { AgentMsgs.waiting(state.items, now).size }
        val status = when {
            shownKey != null && shown != null -> "${shown.msg.agent.ifBlank { "An agent" }} on ${shown.pcName}"
            state.error != null && state.loaded -> "Not updated: ${state.error}"
            waiting == 1 -> "1 question is waiting for you"
            waiting > 1 -> "$waiting questions are waiting for you"
            state.at > 0 -> "Updated ${Format.relativeTime(Instant.ofEpochMilli(state.at), now)}"
            else -> "Looking for your PCs…"
        }
        val dot = when {
            shownKey != null && shown != null -> levelTint(shown.msg, c, now)
            state.error != null -> c.warn
            waiting > 0 -> c.warn
            state.at > 0 -> c.live
            else -> c.offline
        }
        NotesHeader(if (shownKey != null && shown != null) AgentMsgs.kindLabel(shown.msg) else "Agents", status, dot, onBack = { if (shownKey != null) shownKey = null else onBack() }) {
            if (shownKey == null && state.unread > 0) IconBtn(R.drawable.ic_check, "Mark everything read", { scope.launch { inbox.markRead() } }, tint = c.text)
            if (shownKey == null && AgentMsgs.deletable(state.items).isNotEmpty()) IconBtn(R.drawable.ic_trash, "Delete all messages", { confirmDelete = true }, tint = c.text)
        }
        ProgressLine(state.loading && !state.loaded)
        AnimatedContent(
            shownKey, Modifier.weight(1f), label = "agents",
            transitionSpec = { fadeIn(tween(if (reduced) 100 else 180)) togetherWith fadeOut(tween(if (reduced) 100 else 120)) },
        ) { key ->
            val item = state.item(key)
            when {
                key == null -> InboxList(sessions, { sessionKey = it.key }, state, filter, { filter = it }, now, onOpen = { if (it.msg.live.isNotEmpty()) openLive(it) else shownKey = it.key }, opening, ::openOnPc, onRetry = { scope.launch { runCatching { inbox.refresh() } } })
                item != null && item.msg.live.isNotEmpty() -> {} // its own screen opens
                item != null -> MessagePage(inbox, item, now, opening == item.key, { openOnPc(item) }, onDone = { shownKey = null }, onNote = onNote)
                !state.loaded && state.error == null -> NotesEmpty(R.drawable.ic_sparkles, "Getting the message…")
                else -> NotesEmpty(
                    R.drawable.ic_sparkles, "That message isn't here", state.error ?: "It was removed on the PC, or the PC isn't in reach right now.",
                    "Show the inbox",
                ) { shownKey = null }
            }
        }
    }
}

private fun levelTint(m: AgentMsg, c: OrbitColors, now: Instant): Color = when {
    AgentMsgs.isOpen(m, now) -> c.warn
    m.level == "error" -> c.bad
    m.level == "warn" -> c.warn
    m.level == "success" || m.state == AgentMsg.ANSWERED -> c.live
    else -> c.muted
}

private fun kindIcon(m: AgentMsg): Int = when (m.kind) {
    AgentMsg.QUESTION -> R.drawable.ic_help
    AgentMsg.REPORT -> R.drawable.ic_notes
    else -> R.drawable.ic_bell
}

@Composable
private fun InboxList(
    sessions: List<PcSession>, onSession: (PcSession) -> Unit,
    state: AgentInbox.State, filter: AgentFilter, onFilter: (AgentFilter) -> Unit, now: Instant, onOpen: (AgentItem) -> Unit,
    opening: String?, onOpenOnPc: (AgentItem) -> Unit, onRetry: () -> Unit,
) {
    val items = remember(state.items, filter) { AgentMsgs.filter(state.items, filter) }
    val list = rememberLazyListState()
    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 48.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (sessions.isNotEmpty()) {
            item("sessions") { SectionLabel("Sessions") }
            items(sessions, key = { "session:${it.key}" }, contentType = { "session" }) { s -> SessionRow(s, now) { onSession(s) } }
            item("messages") { SectionLabel("Messages") }
        }
        item("filters") {
            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                AgentFilter.entries.forEach { f ->
                    val n = AgentMsgs.filter(state.items, f).count { !it.msg.read }
                    TextChip(if (n > 0) "${f.label} · $n" else f.label, selected = f == filter) { onFilter(f) }
                }
            }
        }
        state.refused.forEach { why -> item("refused:$why") { NotesBanner(why) } }
        when {
            items.isNotEmpty() -> items(items, key = { it.key }, contentType = { "msg" }) { item -> MessageRow(item, now, opening, { onOpenOnPc(item) }) { onOpen(item) } }
            state.items.isNotEmpty() -> item("none") { NotesEmpty(kindIconFor(filter), "No ${filter.label.lowercase()} yet") }
            state.error != null -> item("error") { NotesEmpty(R.drawable.ic_cloud_off, "Can't reach your PCs", state.error, "Try again", tint = Orbit.colors.warn, onAction = onRetry) }
            !state.loaded -> item("loading") { NotesEmpty(R.drawable.ic_sparkles, "Looking for messages…") }
            else -> item("empty") {
                NotesEmpty(
                    R.drawable.ic_sparkles, "Nothing from your agents yet",
                    "When an AI agent on one of your PCs has a question, finishes a task or needs you, it shows up here — and you can answer from the phone.",
                )
            }
        }
    }
}

private fun kindIconFor(f: AgentFilter): Int = when (f) {
    AgentFilter.Questions -> R.drawable.ic_help
    AgentFilter.Reports -> R.drawable.ic_notes
    AgentFilter.Alerts -> R.drawable.ic_bell
    AgentFilter.All -> R.drawable.ic_sparkles
}

@Composable
private fun MessageRow(item: AgentItem, now: Instant, opening: String?, onOpenOnPc: () -> Unit, onClick: () -> Unit) {
    val c = Orbit.colors
    val m = item.msg
    val open = AgentMsgs.isOpen(m, now)
    Row(
        Modifier.fillMaxWidth().heightIn(min = 64.dp).clip(TileShape).background(c.surface)
            .clickable(onClickLabel = if (open) "Answer" else "Open", role = Role.Button, onClick = onClick).padding(horizontal = 14.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(36.dp).clip(ButtonShape).background(c.raised), contentAlignment = Alignment.Center) { Glyph(kindIcon(m), levelTint(m, c, now), 18.dp) }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(
                m.title.ifBlank { AgentMsgs.kindLabel(m) }, style = MaterialTheme.typography.titleSmall.copy(fontWeight = if (m.read) FontWeight.Medium else FontWeight.SemiBold),
                color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis,
            )
            Text(
                listOf(m.agent.ifBlank { "Agent" }, item.pcName).joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = c.muted,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            Text(AgentMsgs.stateLabel(m, now), style = MaterialTheme.typography.bodySmall.merge(Tabular), color = if (open) c.warn else c.faint, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Spacer(Modifier.width(8.dp))
        // Back to the agent's chat on the PC ("Open in T3 Code"), without opening the message first.
        m.openApp?.let { o -> IconBtn(R.drawable.ic_external, "${o.label} on ${item.pcName}", onOpenOnPc, tint = c.text, enabled = opening == null) }
        Column(horizontalAlignment = Alignment.End) {
            m.createdAt?.let { Text(Format.relativeTime(it, now).removeSuffix(" ago"), style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.faint, maxLines = 1) }
            if (!m.read) {
                Spacer(Modifier.height(6.dp))
                Box(Modifier.size(8.dp).clip(CircleShape).background(c.live).semantics { contentDescription = "Unread" })
            }
        }
    }
}

/**
 * One message, full screen: who asks and from which PC, the title, the details (Markdown, shown as plain styled text:
 * nothing of it is ever run) and, for an open question, the answers: its buttons, a text box when it takes free
 * text, Speak ([SpeakAnswer]), the time left, Dismiss. A form (PROTOCOL 67) lists its questions one below another,
 * each with its own buttons and text box, and one Send sends them all. Answers go to the PC that owns the message.
 */
@Composable
private fun MessagePage(inbox: AgentInbox, item: AgentItem, now: Instant, opening: Boolean, onOpenOnPc: () -> Unit, onDone: () -> Unit, onNote: (String) -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val haptics = rememberHaptics()
    val m = item.msg
    val open = AgentMsgs.isOpen(m, now)
    var sending by remember(item.key) { mutableStateOf<String?>(null) } // the answer on its way ("" = dismissing)
    var problem by remember(item.key) { mutableStateOf<String?>(null) }
    var text by rememberSaveable(item.key) { mutableStateOf("") }
    var pick by remember(item.key) { mutableStateOf<String?>(null) } // the answer Speak heard: highlighted until sent
    // a form: the button picked and the text typed per question (typing replaces the pick)
    var picked by rememberSaveable(item.key) { mutableStateOf(List(m.questions.size) { "" }) }
    var typed by rememberSaveable(item.key) { mutableStateOf(List(m.questions.size) { "" }) }
    val formAnswers = m.questions.indices.map { i -> typed.getOrElse(i) { "" }.trim().ifEmpty { picked.getOrElse(i) { "" } } }
    LaunchedEffect(item.key) { inbox.markRead(listOf(item)) }
    // a form's body is written for apps without forms: this page shows the agent's own text and the questions
    val text0 = if (m.isForm) m.details else m.body
    val blocks by produceState<List<MdBlock>>(emptyList(), text0) { value = withContext(Dispatchers.Default) { Markdown.parse(text0) } }

    fun send(answer: String) {
        if (sending != null) return
        sending = answer
        problem = null
        scope.launch {
            val why = inbox.answer(item, answer)
            sending = null
            problem = why
            if (why == null) haptics.confirm() else haptics.reject()
        }
    }
    fun sendForm() {
        if (sending != null) return
        sending = "form"
        problem = null
        scope.launch {
            val why = inbox.answerForm(item, formAnswers)
            sending = null
            problem = why
            if (why == null) haptics.confirm() else haptics.reject()
        }
    }
    fun dismiss() {
        if (sending != null) return
        sending = ""
        problem = null
        scope.launch {
            val why = inbox.dismiss(item)
            sending = null
            problem = why
            if (why == null && !m.isQuestion) onDone()
        }
    }

    Column(Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxWidth().weight(1f), contentPadding = PaddingValues(start = 20.dp, end = 20.dp, top = 8.dp, bottom = 24.dp)) {
            item("title") {
                Text(m.title, style = MaterialTheme.typography.headlineMedium, color = c.text, modifier = Modifier.semantics { heading() })
            }
            item("meta") {
                Text(
                    listOfNotNull(AgentMsgs.stateLabel(m, now), m.createdAt?.let { Format.relativeTime(it, now) }).joinToString(" · "),
                    style = MaterialTheme.typography.bodySmall.merge(Tabular), color = if (open) c.warn else c.faint,
                    modifier = Modifier.padding(top = 6.dp, bottom = 16.dp).semantics { if (!open) liveRegion = LiveRegionMode.Polite },
                )
            }
            if (m.isForm && m.state == AgentMsg.ANSWERED) item("answers") {
                Column(Modifier.fillMaxWidth().padding(bottom = 16.dp).clip(CardShape).background(c.surface).padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("The answers", style = MaterialTheme.typography.labelMedium, color = c.muted)
                    m.questions.forEachIndexed { i, q ->
                        Text("${i + 1}. ${q.question}", style = MaterialTheme.typography.bodyMedium, color = c.muted)
                        Text(m.answers.getOrElse(i) { "" }.ifBlank { "Not answered" }, style = readingStyle())
                    }
                }
            } else if (m.isQuestion && m.state == AgentMsg.ANSWERED && m.answer.isNotBlank()) item("answer") {
                Column(Modifier.fillMaxWidth().padding(bottom = 16.dp).clip(CardShape).background(c.surface).padding(14.dp)) {
                    Text("The answer", style = MaterialTheme.typography.labelMedium, color = c.muted)
                    Spacer(Modifier.height(4.dp))
                    Text(m.answer, style = readingStyle())
                }
            }
            markdownItems(blocks, emptyList()) { t ->
                if (t is MdTarget.Url) runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(t.href))) }
            }
            if (m.isForm && open) m.questions.forEachIndexed { i, q ->
                item("q$i") {
                    val done = formAnswers[i].isNotEmpty()
                    Column(
                        Modifier.fillMaxWidth().padding(top = 12.dp).clip(CardShape).background(c.surface).padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text("${i + 1}. ${q.question}", style = MaterialTheme.typography.titleMedium, color = c.text, modifier = Modifier.semantics { heading() })
                        if (q.details.isNotBlank()) Text(q.details, style = MaterialTheme.typography.bodyMedium, color = c.muted)
                        if (q.options.isNotEmpty()) FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            q.options.forEach { o ->
                                TextChip(o, selected = picked.getOrElse(i) { "" } == o, icon = if (picked.getOrElse(i) { "" } == o) R.drawable.ic_check else null) {
                                    if (sending == null) {
                                        picked = picked.toMutableList().also { it[i] = if (it[i] == o) "" else o }
                                        typed = typed.toMutableList().also { it[i] = "" }
                                    }
                                }
                            }
                        }
                        if (q.takesText) NotesInput(
                            typed.getOrElse(i) { "" },
                            { v -> typed = typed.toMutableList().also { it[i] = v }; if (v.isNotBlank()) picked = picked.toMutableList().also { it[i] = "" } },
                            if (q.options.isEmpty()) "Your answer" else "Or write your own answer", R.drawable.ic_edit, single = false, action = ImeAction.Default,
                        )
                        if (done) Text("Answered", style = MaterialTheme.typography.labelMedium, color = c.live)
                    }
                }
            }
        }
        // The answers stay in reach under long details; with many options or a large font they scroll by themselves.
        Column(
            Modifier.fillMaxWidth().heightIn(max = 380.dp).verticalScroll(rememberScrollState()).padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            problem?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad, modifier = Modifier.padding(horizontal = 4.dp).semantics { liveRegion = LiveRegionMode.Assertive }) }
            when {
                open && m.isForm -> {
                    AnswerTime(m, now)
                    val left = formAnswers.count { it.isEmpty() }
                    PrimaryButton(
                        if (left == 0) "Send ${m.questions.size} answers" else "$left of ${m.questions.size} still to answer", ::sendForm, Modifier.fillMaxWidth(),
                        enabled = sending == null && AgentMsgs.formProblem(m, formAnswers, now) == null, busy = sending == "form", icon = R.drawable.ic_send,
                    )
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center) {
                        TextBtn(if (sending == "") "Dismissing…" else "Dismiss without answering", ::dismiss, c.muted, enabled = sending == null)
                    }
                }
                open -> {
                    AnswerTime(m, now)
                    val primary = pick ?: m.options.firstOrNull()
                    m.options.forEach { o ->
                        if (o == primary) PrimaryButton(o, { send(o) }, Modifier.fillMaxWidth(), enabled = sending == null, busy = sending == o)
                        else GhostButton(o, { send(o) }, Modifier.fillMaxWidth(), enabled = sending == null)
                    }
                    if (m.allowText || m.options.isEmpty()) NotesInput(
                        text, { text = it }, if (m.options.isEmpty()) "Your answer" else "Or write your own answer", R.drawable.ic_edit, single = false, action = ImeAction.Default,
                        trailing = { IconBtn(R.drawable.ic_send, "Send the answer", { send(text) }, tint = c.text, enabled = text.isNotBlank() && sending == null) },
                    )
                    // Speak: what was said goes in the field, or picks an answer; the user sends it. Speaking also picks up
                    // this question's call if it is still ringing.
                    SpeakAnswer(
                        item.pcId, item.pcName, m.id, m.speech, m.options, m.allowText || m.options.isEmpty(), enabled = sending == null,
                        onPickUp = {
                            AgentCallCenter.active.value?.takeIf { it.call.pc == item.pcId && it.call.id == m.id && it.ringing }
                                ?.let { AgentCallCenter.silence(context) }
                        },
                        onHeard = { o ->
                            pick = (o as? AgentSpeech.Outcome.Pick)?.option
                            if (o is AgentSpeech.Outcome.Text) text = o.text
                        },
                    )
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center) {
                        TextBtn(if (sending == "") "Dismissing…" else "Dismiss without answering", ::dismiss, c.muted, enabled = sending == null)
                    }
                }
                m.kind == AgentMsg.REPORT && m.note.isNotBlank() -> {
                    PrimaryButton("Open in Notes", { onNote(m.note) }, Modifier.fillMaxWidth(), icon = R.drawable.ic_notes)
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center) { TextBtn("Back to the inbox", onDone, c.muted) }
                }
                else -> Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center) { TextBtn("Back to the inbox", onDone, c.muted) }
            }
            m.openApp?.let { o -> OpenAppButtons(o, item.pcName, opening, onOpenOnPc) }
        }
    }
}

/** The share of the answer time left, as a thin bar (red near the end). */
@Composable
private fun AnswerTime(m: AgentMsg, now: Instant) {
    val c = Orbit.colors
    AgentMsgs.remaining(m, now)?.let { left ->
        LinearProgressIndicator(
            { left }, Modifier.fillMaxWidth().height(3.dp).semantics { contentDescription = AgentMsgs.countdown(m.expiresAt, now) ?: "" },
            color = if (left < 0.15f) c.bad else c.warn, trackColor = c.line, strokeCap = StrokeCap.Round, gapSize = 0.dp, drawStopIndicator = {},
        )
    }
}

/**
 * PROTOCOL 42.6 "Back to the agent's app": [AgentOpen.label] ("Open in T3 Code") has the PC open the chat; "Open here"
 * opens the hosted app ([AgentOpen.web], always `https://`) in this phone's browser when there is one.
 */
@Composable
internal fun OpenAppButtons(o: AgentOpen, pcName: String, busy: Boolean, onOpenOnPc: () -> Unit) {
    val context = LocalContext.current
    GhostButton(if (busy) "Opening on $pcName…" else o.label, onOpenOnPc, Modifier.fillMaxWidth(), icon = R.drawable.ic_external, enabled = !busy)
    if (o.web.isNotEmpty()) Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center) {
        TextBtn("Open here", { if (!AgentInbox.openWeb(context, o.web)) AgentInbox.toast(context, "No browser on this phone can open it") }, Orbit.colors.muted)
    }
}
