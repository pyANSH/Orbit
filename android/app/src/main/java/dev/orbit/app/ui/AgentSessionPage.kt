// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import dev.orbit.app.R
import dev.orbit.app.agent.AgentSessionsFeed
import dev.orbit.shared.AgentSessions
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Format
import dev.orbit.shared.PcSession
import dev.orbit.shared.SessionItem
import dev.orbit.shared.SessionPrompt
import dev.orbit.shared.SessionView
import dev.orbit.shared.Times
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant

// One coding agent's session (docs/PROTOCOL.md 62): what it does, the files it changed with their diffs, its output
// and replies, and writing to it. Each message shows where it really is: waiting, handed over, delivered or failed.

private fun toneColor(t: AgentSessions.Tone, c: OrbitColors): Color = when (t) {
    AgentSessions.Tone.Wait -> c.warn
    AgentSessions.Tone.Good -> c.live
    AgentSessions.Tone.Bad -> c.bad
    AgentSessions.Tone.Quiet -> c.muted
}

private fun ago(at: String, now: Instant): String = Times.parse(at)?.let { Format.relativeTime(it, now) }.orEmpty()

@Composable
internal fun SessionRow(s: PcSession, now: Instant, onClick: () -> Unit) {
    val c = Orbit.colors
    val (label, tone) = AgentSessions.stateLabel(s.session)
    Row(
        Modifier.fillMaxWidth().heightIn(min = 64.dp).clip(TileShape).background(c.surface)
            .clickable(onClickLabel = "Open the session", role = Role.Button, onClick = onClick).padding(horizontal = 14.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(36.dp).clip(ButtonShape).background(c.raised), contentAlignment = Alignment.Center) { Glyph(R.drawable.ic_terminal, toneColor(tone, c), 18.dp) }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(s.session.project.ifBlank { s.session.agent }, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(listOf(s.session.agent, s.pcName).joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(listOf(label, s.session.detail).filter { it.isNotBlank() }.joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = toneColor(tone, c), maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Spacer(Modifier.width(8.dp))
        Text(ago(s.session.updated, now).removeSuffix(" ago"), style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.faint, maxLines = 1)
    }
}

@Composable
internal fun SessionPage(feed: AgentSessionsFeed, s: PcSession, now: Instant) {
    val c = Orbit.colors
    val scope = rememberCoroutineScope()
    val haptics = rememberHaptics()
    val owner = LocalLifecycleOwner.current
    var view by remember(s.key) { mutableStateOf<SessionView?>(null) }
    var why by remember(s.key) { mutableStateOf<String?>(null) } // why the page can't be read now
    var text by rememberSaveable(s.key) { mutableStateOf("") }
    var busy by remember(s.key) { mutableStateOf(false) }
    var problem by remember(s.key) { mutableStateOf<String?>(null) }
    val shown = remember(s.key) { mutableStateMapOf<String, Boolean>() }

    suspend fun load() {
        when (val r = feed.view(s)) {
            is ApiResult.Ok -> { view = r.value; why = null }
            is ApiResult.Err -> { why = AgentSessions.errorText(r.code, r.message, s.pcName); if (r.code != 0) view = null }
        }
    }
    LaunchedEffect(owner, s.key) {
        owner.lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) { while (true) { load(); delay(3000) } }
    }
    val v = view
    if (v == null) {
        NotesEmpty(if (why == null) R.drawable.ic_terminal else R.drawable.ic_cloud_off, why ?: "Getting the session…")
        return
    }
    fun send() {
        if (busy) return
        busy = true
        problem = null
        scope.launch {
            problem = feed.send(s, text, v.talk.how == "resume")
            if (problem == null) { text = ""; haptics.confirm() } else haptics.reject()
            load()
            busy = false
        }
    }
    val files = remember(v.items) { AgentSessions.files(v.items) }
    val talk = remember(v.items) { AgentSessions.talk(v.items) }

    Column(Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxWidth().weight(1f), contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            why?.let { item("why") { NotesBanner("Not updated: $it") } }
            item("state") {
                val (label, tone) = AgentSessions.stateLabel(v.session)
                Column(Modifier.padding(horizontal = 4.dp).semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }) {
                    Text(label, style = MaterialTheme.typography.titleSmall, color = toneColor(tone, c))
                    if (v.session.detail.isNotBlank()) Text(v.session.detail, style = MaterialTheme.typography.bodyMedium, color = c.text)
                }
            }
            if (v.prompts.isNotEmpty()) {
                item("h-prompts") { SectionLabel("Your messages") }
                items(v.prompts.asReversed(), key = { "p:${it.id}" }) { p ->
                    PromptCard(p, now) { scope.launch { problem = feed.stop(s, p.id); load() } }
                }
            }
            if (v.content) {
                item("h-files") { SectionLabel("Files changed") }
                if (files.isEmpty()) item("no-files") { Hint("None yet.") }
                items(files, key = { "f:${it.file}" }) { f ->
                    val open = shown["f:${f.file}"] == true
                    Fold(f.file.ifBlank { "A file" }, open, true, { shown["f:${f.file}"] = !open }, {
                        if (f.created) Meta("New", c.muted)
                        Meta("+${f.added}", c.live)
                        Meta("−${f.removed}", c.bad)
                    }) { f.changes.forEach { ItemBody(it) } }
                }
                item("h-output") { SectionLabel("Output and replies") }
                if (talk.isEmpty()) item("no-output") { Hint("None yet.") }
                items(talk, key = { "i:${it.id}" }) { i ->
                    val reply = i.kind == SessionItem.REPLY
                    val open = shown["i:${i.id}"] ?: reply
                    Fold(if (reply) "Reply" else i.title.ifBlank { i.tool }, open, !reply, { shown["i:${i.id}"] = !open }, {
                        if (i.failed) Meta("Failed", c.bad)
                        Meta(ago(i.at, now), c.faint)
                    }) { ItemBody(i) }
                }
            } else item("no-content") { Hint("Code changes and output are off on ${s.pcName}. Turn them on there: Orbithread → Settings → AI agents.") }
            item("h-steps") { SectionLabel("Steps") }
            if (v.session.steps.isEmpty()) item("no-steps") { Hint("None yet.") }
            items(v.session.steps.asReversed()) { st ->
                Row(Modifier.fillMaxWidth().padding(horizontal = 4.dp)) {
                    Text(
                        buildAnnotatedString {
                            withStyle(SpanStyle(color = c.text)) { append(if (st.kind == "prompt") "You: " else st.tool.ifBlank { "Tool" } + " ") }
                            append(st.text)
                        },
                        Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 2, overflow = TextOverflow.Ellipsis,
                    )
                    Spacer(Modifier.width(8.dp))
                    Text(ago(st.at, now), style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.faint)
                }
            }
        }
        Column(
            Modifier.fillMaxWidth().heightIn(max = 300.dp).verticalScroll(rememberScrollState()).padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            problem?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad, modifier = Modifier.padding(horizontal = 4.dp).semantics { liveRegion = LiveRegionMode.Assertive }) }
            val note = when {
                busy && v.talk.ask -> "${s.pcName} is asking at its screen…"
                else -> v.talk.text
            }
            if (note.isNotBlank()) Hint(note)
            if (v.talk.can) NotesInput(
                text, { text = it }, if (v.ended) "Continue this session…" else "Write to this session…", R.drawable.ic_edit, single = false, action = ImeAction.Default,
                trailing = { IconBtn(R.drawable.ic_send, "Send the message", ::send, tint = c.text, enabled = !busy && AgentSessions.problem(text) == null) },
            )
            if (text.isNotBlank()) AgentSessions.problem(text)?.let { Hint(it, c.bad) }
        }
    }
}

@Composable
private fun Hint(text: String, color: Color = Orbit.colors.muted) = Text(text, Modifier.padding(horizontal = 4.dp), style = MaterialTheme.typography.bodySmall, color = color)

@Composable
private fun Meta(text: String, color: Color) {
    Text(text, Modifier.padding(start = 8.dp), style = MaterialTheme.typography.labelMedium.merge(Tabular), color = color, maxLines = 1)
}

@Composable
private fun PromptCard(p: SessionPrompt, now: Instant, onStop: () -> Unit) {
    val c = Orbit.colors
    val (label, tone) = AgentSessions.promptLabel(p)
    Column(Modifier.fillMaxWidth().clip(TileShape).background(c.surface).padding(start = 14.dp, end = 14.dp, top = 12.dp, bottom = 12.dp)) {
        Text(p.text, style = MaterialTheme.typography.bodyMedium, color = c.text, maxLines = 8, overflow = TextOverflow.Ellipsis)
        Row(verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f).semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }) {
                Text(label, style = MaterialTheme.typography.labelLarge, color = toneColor(tone, c))
                Text(listOf(p.by, ago(p.created, now)).filter { it.isNotBlank() }.joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = c.faint)
            }
            AgentSessions.stopLabel(p)?.let { TextBtn(it, onStop) }
        }
        if (p.reason.isNotBlank()) Text(p.reason, style = MaterialTheme.typography.bodySmall, color = c.muted)
    }
}

@Composable
private fun Fold(title: String, open: Boolean, mono: Boolean, onToggle: () -> Unit, meta: @Composable () -> Unit, body: @Composable () -> Unit) {
    val c = Orbit.colors
    Column(Modifier.fillMaxWidth().clip(TileShape).background(c.surface)) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 48.dp).clickable(onClickLabel = if (open) "Hide" else "Show", role = Role.Button, onClick = onToggle)
                .semantics { stateDescription = if (open) "Shown" else "Hidden" }.padding(horizontal = 14.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                title, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium.let { if (mono) it.copy(fontFamily = FontFamily.Monospace, fontSize = 13.sp) else it },
                color = c.text, maxLines = 1, overflow = if (mono) TextOverflow.StartEllipsis else TextOverflow.Ellipsis,
            )
            meta()
        }
        if (open) Column(Modifier.padding(start = 10.dp, end = 10.dp, bottom = 10.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) { body() }
    }
}

@Composable
private fun ItemBody(i: SessionItem) {
    val c = Orbit.colors
    when {
        i.hidden.isNotEmpty() -> Hint(AgentSessions.hiddenText(i))
        i.text.isEmpty() -> Hint("No output.")
        i.kind == SessionItem.REPLY -> Text(i.text, Modifier.padding(horizontal = 4.dp), style = MaterialTheme.typography.bodyMedium, color = c.text)
        else -> {
            val diff = i.kind == SessionItem.DIFF
            val shown = remember(i.text, c) {
                if (!diff) buildAnnotatedString { append(i.text) }
                else buildAnnotatedString {
                    i.text.lines().forEachIndexed { n, l ->
                        if (n > 0) append('\n')
                        val style = when {
                            l.startsWith("@@") -> SpanStyle(color = c.muted)
                            l.startsWith("+") -> SpanStyle(background = c.live.copy(alpha = 0.16f))
                            l.startsWith("-") -> SpanStyle(background = c.bad.copy(alpha = 0.16f))
                            else -> SpanStyle()
                        }
                        withStyle(style) { append(l) }
                    }
                }
            }
            Box(Modifier.fillMaxWidth().heightIn(max = 320.dp).clip(ButtonShape).background(c.raised).verticalScroll(rememberScrollState()).horizontalScroll(rememberScrollState()).padding(10.dp)) {
                Text(shown, style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace, fontSize = 12.sp, lineHeight = 17.sp), color = c.text, softWrap = false)
            }
        }
    }
    if (i.cut > 0) Hint("${"%,d".format(java.util.Locale.US, i.cut)} characters left out.")
}
