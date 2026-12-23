// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.content.Intent
import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.notes.NotesVault
import dev.orbit.shared.Markdown
import dev.orbit.shared.MdBlock
import dev.orbit.shared.MdTarget
import dev.orbit.shared.Meetings
import dev.orbit.shared.Vault
import dev.orbit.shared.VaultEntry
import dev.orbit.shared.VaultFiles
import dev.orbit.shared.VaultLocal
import dev.orbit.shared.VaultSync
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.format.DateTimeFormatter
import java.time.format.TextStyle
import java.util.Locale

// Meetings on the phone (MEET; docs/PROTOCOL.md 49.9): every meeting a PC recorded, one tap from Home, newest first by
// day, searchable; a meeting's notes, transcript and pictures with Notes' own reader. Read-only: it reads the copy of
// the vault Notes keeps on this phone (NotesVault), so it works wherever Notes works, also offline. Writing notes and
// reading again stay on the PC. "Open in Notes" opens the same note in Notes, to edit it. Record (MeetingRecord.kt)
// records on the phone and sends the recording to a PC or Mac, which writes the notes.

private enum class MeetingTab(val label: String) { NOTES("Notes"), TRANSCRIPT("Transcript"), PICTURES("Pictures") }

/**
 * [openId]: a meeting to show at once (coming back from Notes); [onOpenNote]: the meeting shown and a note of it, opened
 * in Notes. Back leaves a meeting for the list, then the screen.
 */
@Composable
fun MeetingsScreen(openId: String?, onBack: () -> Unit, onOpenNote: (meetingId: String, path: String) -> Unit) {
    val context = LocalContext.current
    val vault = remember { NotesVault.get(context) }
    val state by vault.state.collectAsStateWithLifecycle()
    val scope = rememberCoroutineScope()
    val c = Orbit.colors
    val reduced = Orbit.reducedMotion
    var query by rememberSaveable { mutableStateOf("") }
    var openedId by rememberSaveable { mutableStateOf(openId) }
    var refreshing by remember { mutableStateOf(false) }
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    var snack by remember { mutableStateOf<Triple<String, String?, (() -> Unit)?>?>(null) }
    var viewing by remember { mutableStateOf<Pair<String, String>?>(null) } // a picture full screen: its path, caption
    var sound by remember { mutableStateOf<VaultEntry?>(null) } // playing under the page
    var opened by remember { mutableStateOf<VaultEntry?>(null) } // a video, PDF or text file, or the sheet for anything else
    var recordSheet by rememberSaveable { mutableStateOf(false) }
    val list = rememberLazyListState()

    LaunchedEffect(Unit) { vault.load() }
    // Opening Meetings (and coming back to Orbit) brings the copy up to date, as Notes does.
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { vault.requestSync() }
    LaunchedEffect(Unit) { while (true) { delay(60_000); now = System.currentTimeMillis() } }
    LaunchedEffect(snack) { if (snack != null) { delay(if (snack?.second != null) 8000 else 5000); snack = null } }

    // The rows' date, with and summary: only the start of each note (its properties), read again when the copy changes.
    val heads = remember(state.entries) {
        state.entries.filter { it.isNote && it.path.startsWith(Meetings.FOLDER + "/") && (it.parent == Meetings.FOLDER || it.name == Meetings.NOTES) }.map { it.path }
    }
    val props by produceState(emptyMap<String, Meetings.Props>(), heads, state.revision) {
        value = vault.heads(heads).mapValues { Meetings.props(VaultLocal.props(it.value)) }
    }
    val all = remember(state.entries, props, now) { Meetings.list(state.entries, props, now) }
    val meeting = openedId?.let { id -> all.firstOrNull { it.id == id } }

    BackHandler(enabled = true) {
        when {
            openedId != null -> openedId = null
            query.isNotEmpty() -> query = ""
            else -> onBack()
        }
    }
    fun refresh() {
        if (refreshing) return
        scope.launch { refreshing = true; vault.sync(); now = System.currentTimeMillis(); refreshing = false }
    }
    val fileActions = remember { vaultFileActions(context, vault, scope) { t, a, run -> snack = t?.let { Triple(it, a, run) } } }
    fun openLink(t: MdTarget, from: String, m: Meetings.Meeting) {
        when (t) {
            is MdTarget.Url -> runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(t.href))) }
                .onFailure { snack = Triple("No app can open that link", null, null) }
            is MdTarget.Picture -> state.links.picture(t, from)?.let { viewing = it to t.alt }
            is MdTarget.Tag -> Unit
            is MdTarget.Note -> {
                val path = state.links.resolve(t.target, from)
                val file = path?.let { p -> state.entries.firstOrNull { it.path == p } }
                when {
                    path == null -> snack = Triple("That isn't on this phone yet. Pull down to sync.", null, null)
                    Vault.isImage(path) -> viewing = path to ""
                    path in state.notes -> onOpenNote(m.id, path)
                    file == null || file.isFolder -> snack = Triple("That isn't on this phone yet. Pull down to sync.", null, null)
                    VaultFiles.kind(path) == VaultFiles.Kind.SOUND -> sound = file
                    else -> opened = file
                }
            }
        }
    }

    Box(Modifier.fillMaxSize().background(c.bg)) {
        Column(Modifier.fillMaxSize().navigationBarsPadding().imePadding()) {
            NotesHeader(
                if (meeting == null) "Meetings" else "Meeting", VaultSync.statusText(state.status, java.time.Instant.ofEpochMilli(now)), statusTint(state.status, c),
                onBack = { if (openedId != null) openedId = null else onBack() },
            ) {
                val m = meeting
                val note = m?.notes ?: m?.transcript
                if (m != null && note != null) IconBtn(R.drawable.ic_notes, "Open in Notes", { onOpenNote(m.id, note) }, tint = c.text)
            }
            ProgressLine(state.status.syncing && !refreshing)
            AnimatedContent(
                meeting?.id, Modifier.weight(1f), label = "meetings",
                transitionSpec = { fadeIn(tween(if (reduced) 100 else 180)) togetherWith fadeOut(tween(if (reduced) 100 else 120)) },
            ) { id ->
                val m = id?.let { i -> all.firstOrNull { it.id == i } }
                if (m == null) Refreshable(refreshing, ::refresh) {
                    MeetingList(all, state.loaded, query, { query = it }, list, onOpen = { openedId = it.id }, onSync = ::refresh,
                        onRecord = { recordSheet = true }, onSnack = { snack = Triple(it, null, null) })
                } else MeetingPage(
                    m, vault, state,
                    onPicture = { p, alt -> viewing = p to alt },
                    onLink = { t, from -> openLink(t, from, m) },
                )
            }
            // Sound plays under the page, so the notes stay readable while listening (as in Notes).
            val playing = remember { arrayOfNulls<VaultEntry>(1) }
            sound?.let { playing[0] = it }
            AnimatedVisibility(
                sound != null,
                enter = expandVertically(tween(if (reduced) 100 else 220)) + fadeIn(tween(if (reduced) 100 else 180)),
                exit = shrinkVertically(tween(if (reduced) 100 else 180)) + fadeOut(tween(120)),
            ) {
                playing[0]?.let { e -> key(e.path) { SoundPanel(e, fileActions) { sound = null } } }
            }
        }
        snack?.let { (text, action, run) ->
            Row(
                Modifier.align(Alignment.BottomCenter).navigationBarsPadding().padding(start = 16.dp, end = 16.dp, bottom = if (sound != null) 200.dp else 12.dp)
                    .fillMaxWidth().clip(TileShape).background(c.raised).padding(horizontal = 16.dp, vertical = 12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(text, style = MaterialTheme.typography.bodyMedium, color = c.text, modifier = Modifier.weight(1f))
                if (action != null && run != null) TextBtn(action, { snack = null; run() }, c.live)
            }
        }
    }

    viewing?.let { (path, alt) -> PictureViewer(path, alt, state) { viewing = null } }
    if (recordSheet) RecordSheet(onDismiss = { recordSheet = false }, onStarted = { recordSheet = false })
    opened?.let { e ->
        when (VaultFiles.kind(e.path)) {
            VaultFiles.Kind.VIDEO -> VideoViewer(e, fileActions) { opened = null }
            VaultFiles.Kind.PDF -> PdfViewer(e, fileActions) { opened = null }
            VaultFiles.Kind.TEXT -> TextViewer(e, fileActions) { opened = null }
            else -> FileSheet(e, fileActions) { opened = null }
        }
    }
}

@Composable
private fun MeetingList(
    all: List<Meetings.Meeting>, loaded: Boolean, query: String, onQuery: (String) -> Unit, list: LazyListState,
    onOpen: (Meetings.Meeting) -> Unit, onSync: () -> Unit, onRecord: () -> Unit, onSnack: (String) -> Unit,
) {
    val context = LocalContext.current
    val shown = remember(all, query) { Meetings.search(all, query) }
    val groups = remember(shown) { Meetings.byDay(shown, LocalDate.now()) }
    val time = remember { timeFormat(context) }
    LazyColumn(
        Modifier.fillMaxSize(), state = list, contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 88.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        item("record") { PhoneRecordings(onRecord, onSnack) }
        if (all.isNotEmpty()) item("search") { NotesInput(query, onQuery, "Search meetings and people", R.drawable.ic_search) }
        when {
            !loaded -> item("loading") { NotesEmpty(R.drawable.ic_meetings, "Reading your meetings…") }
            all.isEmpty() -> item("empty") {
                NotesEmpty(
                    R.drawable.ic_meetings, "No meetings yet",
                    "Meetings recorded on your Windows PC or Mac, or here with Record, show here with their notes, once Notes has synced.", "Sync now", onAction = onSync,
                )
            }
            shown.isEmpty() -> item("none") { NotesEmpty(R.drawable.ic_search, "No meetings match “${query.trim()}”") }
            else -> groups.forEach { (label, ms) ->
                item("day:$label") { SectionLabel(label, Modifier.padding(top = 12.dp)) }
                items(ms, key = { it.id }, contentType = { "meeting" }) { m -> MeetingRow(m, time) { onOpen(m) } }
            }
        }
    }
}

@Composable
private fun MeetingRow(m: Meetings.Meeting, time: DateTimeFormatter, onClick: () -> Unit) {
    val c = Orbit.colors
    val sub = Meetings.firstLine(m.summary).ifEmpty { m.with.takeIf { it.isNotEmpty() }?.joinToString(", ")?.let { "With $it" }.orEmpty() }
    val state = Meetings.stateText(m.state)
    Row(
        Modifier.fillMaxWidth().heightIn(min = 64.dp).clip(TileShape).background(c.surface)
            .clickable(role = Role.Button, onClickLabel = "Open the meeting", onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 12.dp),
        verticalAlignment = Alignment.Top,
    ) {
        Text(
            m.start?.takeIf { it.toLocalTime() != java.time.LocalTime.MIDNIGHT }?.format(time).orEmpty(),
            style = MaterialTheme.typography.labelLarge.merge(Tabular), color = c.muted, maxLines = 1,
            modifier = Modifier.width(56.dp).padding(top = 2.dp),
        )
        Column(Modifier.weight(1f)) {
            Text(m.title, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (sub.isNotEmpty()) Text(sub, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (state != null) Text(state, style = MaterialTheme.typography.bodySmall, color = if (m.state == Meetings.State.WRITING) c.live else c.faint, maxLines = 1)
        }
    }
}

@Composable
private fun MeetingPage(
    m: Meetings.Meeting, vault: NotesVault, state: NotesVault.State, onPicture: (String, String) -> Unit, onLink: (MdTarget, String) -> Unit,
) {
    val c = Orbit.colors
    val context = LocalContext.current
    val tabs = remember(m) {
        listOfNotNull(MeetingTab.NOTES, MeetingTab.TRANSCRIPT.takeIf { m.transcript != null }, MeetingTab.PICTURES.takeIf { m.pictures.isNotEmpty() })
    }
    var tab by rememberSaveable(m.id) { mutableStateOf(if (m.notes == null && m.transcript != null) MeetingTab.TRANSCRIPT else MeetingTab.NOTES) }
    // The notes' "Transcript" link turns to the Transcript tab; every other link is the screen's.
    val link: (MdTarget, String) -> Unit = { t, from ->
        if (t is MdTarget.Note && m.transcript != null && state.links.resolve(t.target, from) == m.transcript) tab = MeetingTab.TRANSCRIPT else onLink(t, from)
    }
    val path = when (tab) { MeetingTab.NOTES -> m.notes; MeetingTab.TRANSCRIPT -> m.transcript; MeetingTab.PICTURES -> null }
    LaunchedEffect(path) { path?.let { vault.freshen(it) } }
    val blocks by produceState<List<MdBlock>?>(null, path, state.revision) {
        value = path?.let { p -> vault.text(p)?.let { t -> withContext(Dispatchers.Default) { Markdown.parse(t) } } }
    }
    val list = rememberLazyListState()
    val time = remember { timeFormat(context) }
    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = PaddingValues(start = 20.dp, end = 20.dp, top = 4.dp, bottom = 96.dp)) {
        item("title") { Text(m.title, style = MaterialTheme.typography.headlineMedium, color = c.text, modifier = Modifier.semantics { heading() }) }
        item("meta") {
            Text(
                listOfNotNull(m.start?.let { whenText(it, time) }, m.with.takeIf { it.isNotEmpty() }?.let { "With " + it.joinToString(", ") })
                    .joinToString(" · "),
                style = MaterialTheme.typography.bodySmall, color = c.faint, modifier = Modifier.padding(top = 4.dp, bottom = 12.dp),
            )
        }
        if (tabs.size > 1) item("tabs") {
            Row(Modifier.fillMaxWidth().padding(bottom = 16.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                tabs.forEach { t ->
                    val on = t == tab
                    Text(
                        if (t == MeetingTab.PICTURES) "${t.label} ${m.pictures.size}" else t.label,
                        style = MaterialTheme.typography.labelLarge, color = if (on) c.bg else c.text,
                        modifier = Modifier.clip(PillShape).background(if (on) c.text else c.surface)
                            .clickable(role = Role.Tab) { tab = t }.semantics { selected = on }
                            .padding(horizontal = 14.dp, vertical = 8.dp),
                    )
                }
            }
        }
        when (tab) {
            MeetingTab.PICTURES -> items(m.pictures, key = { it }) { p ->
                Box(Modifier.padding(bottom = 12.dp)) { NotePicture(MdTarget.Picture(p, ""), "", state, onPicture) }
            }
            else -> {
                val shown = blocks
                when {
                    path == null -> item("none") {
                        NotesEmpty(
                            R.drawable.ic_meetings, Meetings.stateText(m.state) ?: "No notes yet",
                            if (m.state == Meetings.State.WRITING) "Your PC is writing them. They show here once it has and Notes has synced."
                            else "Your PC writes them when a meeting ends. Write them from Meetings on your PC.",
                        )
                    }
                    shown == null -> item("loading") {
                        NotesEmpty(R.drawable.ic_notes, if (path in state.notes) "Reading…" else "Not on this phone yet", if (path in state.notes) null else "It arrives when one of your PCs is in reach.")
                    }
                    else -> {
                        // The title is shown above: a first "# Title" line that only repeats it is left out.
                        val body = if ((shown.firstOrNull() as? MdBlock.Heading)?.let { h -> h.level == 1 } == true && tab == MeetingTab.NOTES) shown.drop(1) else shown
                        markdownItems(body, emptyList(), picture = { p -> NotePicture(p, path, state, onPicture) }) { link(it, path) }
                    }
                }
            }
        }
    }
}

/** The phone's own clock format: 14:05, or 2:05 PM. */
private fun timeFormat(context: android.content.Context): DateTimeFormatter =
    DateTimeFormatter.ofPattern(if (android.text.format.DateFormat.is24HourFormat(context)) "HH:mm" else "h:mm a", Locale.getDefault())

/** "Wednesday, 9 December, 14:05" (the year when it isn't this one); no time for a meeting known only by its day. */
private fun whenText(t: LocalDateTime, time: DateTimeFormatter): String {
    val d = t.toLocalDate()
    val day = "${d.dayOfWeek.getDisplayName(TextStyle.FULL, Locale.ENGLISH)}, ${d.dayOfMonth} ${d.month.getDisplayName(TextStyle.FULL, Locale.ENGLISH)}" +
        if (d.year != LocalDate.now().year) " ${d.year}" else ""
    return if (t.toLocalTime() == java.time.LocalTime.MIDNIGHT) day else "$day, ${t.format(time)}"
}
