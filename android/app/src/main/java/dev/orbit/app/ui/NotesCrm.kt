// SPDX-License-Identifier: GPL-3.0-or-later
@file:OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)

package dev.orbit.app.ui

import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.DatePicker
import androidx.compose.material3.DatePickerDefaults
import androidx.compose.material3.DatePickerDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SelectableDates
import androidx.compose.material3.Text
import androidx.compose.material3.rememberDatePickerState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.notes.NotesVault
import dev.orbit.shared.Crm
import dev.orbit.shared.CrmField
import dev.orbit.shared.CrmInputError
import dev.orbit.shared.CrmKind
import dev.orbit.shared.CrmNote
import dev.orbit.shared.CrmOptions
import dev.orbit.shared.CrmRecord
import dev.orbit.shared.CrmResolve
import dev.orbit.shared.CrmValue
import dev.orbit.shared.Format
import dev.orbit.shared.VaultBases
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import java.time.Instant
import java.time.LocalDate

// The CRM on the phone (docs/NOTES.md 11): the day's follow-ups, the deals by stage, people, companies and projects, and
// a page per record. Everything comes from the phone's own notes (NotesVault.crm, shared/Crm.kt), so it works with no PC
// in reach; a change is an ordinary edit of one note, queued for the PCs. Only "Set up the CRM" asks a PC.

private val CrmPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 88.dp)

private enum class CrmTab(val label: String, val kind: CrmKind? = null) {
    TODAY("Today"), DEALS("Deals"), PEOPLE("People", CrmKind.PERSON), COMPANIES("Companies", CrmKind.COMPANY), PROJECTS("Projects", CrmKind.PROJECT)
}

/** What a form is for: a new record (with [about] filled in), or the fields of [record]. */
internal class CrmForm(val kind: CrmKind, val record: CrmRecord? = null, val about: String = "")

/** Where the CRM page stands, so that Back from a record finds it as it was, and which of its sheets is open. */
internal class CrmPlace {
    internal var tab by mutableStateOf(0)
    internal var stage by mutableStateOf<String?>(null)
    internal var filter by mutableStateOf("")
    internal var later by mutableStateOf(false)
    internal var undated by mutableStateOf(false)
    internal var allStale by mutableStateOf(false)
    /** The "New" sheet. */
    internal var adding by mutableStateOf(false)
    internal var form by mutableStateOf<CrmForm?>(null)
    internal var logging by mutableStateOf<CrmRecord?>(null)
    /** "Add to CRM" for this note. */
    internal var typing by mutableStateOf<String?>(null)
}

/** The changes the CRM's pages make: each one property of one note, with Undo. [scope] outlives the page. */
internal class CrmOps(private val vault: NotesVault, private val scope: CoroutineScope, private val say: (String, String?, (() -> Unit)?) -> Unit) {
    fun tell(text: String) = say(text, null, null)

    private fun set(r: CrmRecord, key: String, value: CrmValue, done: String) {
        scope.launch {
            val before = Crm.prop(r, key)
            var old = ""
            var new = ""
            val ok = vault.editCrm(r.path) { old = it; new = Crm.setProp(it, key, value); new }
            if (!ok) return@launch tell("“${r.title}” isn't on this phone any more")
            say(done, "Undo") {
                // The note as it was; when it changed since, only this property goes back.
                scope.launch { vault.editCrm(r.path) { cur -> if (cur == new) old else if (before is CrmValue.Items) null else Crm.setProp(cur, key, before) } }
            }
        }
    }

    fun finish(r: CrmRecord) = if (Crm.isDone(r)) set(r, "status", CrmValue.Text("open"), "“${r.title}” is open again") else set(r, "status", CrmValue.Text("done"), "Finished “${r.title}”")

    fun move(r: CrmRecord, to: String, today: String) {
        val next = Crm.movedDue(Crm.prop(r, "due"), to)
        if (next != Crm.text(r, "due")) set(r, "due", CrmValue.Text(next), "Moved “${r.title}” to ${dateText(next, today)}")
    }

    fun stage(r: CrmRecord, to: String) = set(r, "stage", CrmValue.Text(to), "Moved “${r.title}” to $to")

    fun log(r: CrmRecord, day: String, words: String) {
        scope.launch {
            tell(if (vault.editCrm(r.path) { Crm.logContact(it, day, words) }) "Logged with “${r.title}”" else "“${r.title}” isn't on this phone any more")
        }
    }

    fun addType(path: String, kind: CrmKind, then: () -> Unit) {
        scope.launch {
            var other: String? = null
            val ok = vault.editCrm(path) { cur -> Crm.addType(cur, kind).let { other = it.other; it.content } }
            val has = other
            if (ok) then() else tell(if (has != null) hasType(has) else "This note isn't on this phone any more")
        }
    }

    fun setUp(busy: (Boolean) -> Unit) {
        scope.launch {
            busy(true)
            val why = vault.setUpCrm()
            busy(false)
            tell(why ?: "The CRM is set up")
        }
    }
}

internal fun hasType(type: String) = "This note already has the type “$type”."

private fun dateText(date: String, today: String): String = VaultBases.dateText(date.replaceFirst(' ', 'T'), LocalDate.parse(today))

/** What the CRM's rows need to say what a record is about. */
private class CrmView(val records: List<CrmRecord>, val state: NotesVault.State, val options: CrmOptions, val today: String) {
    val byPath = records.associateBy { it.path }
    val resolve: CrmResolve = { target, from -> state.links.resolve(target, from) }
    /** The links of a property by their records' names. */
    fun names(r: CrmRecord, key: String): String = Crm.linksIn(Crm.prop(r, key)).joinToString(", ") { l -> byPath[resolve(l.target, r.path)]?.title ?: l.label }
    fun waiting(path: String) = state.pending(path) != null
}

@Composable
private fun rememberCrm(vault: NotesVault, state: NotesVault.State, today: String): CrmView? {
    val records by vault.crm.collectAsStateWithLifecycle()
    val options by vault.crmOptions.collectAsStateWithLifecycle()
    LaunchedEffect(Unit) { vault.startCrm() }
    return remember(records, state.notes, state.others, state.queue, options, today) { records?.let { CrmView(it, state, options, today) } }
}

private fun kindIcon(k: CrmKind) = when (k) {
    CrmKind.PERSON -> R.drawable.ic_meetings
    CrmKind.COMPANY -> R.drawable.ic_briefcase
    CrmKind.DEAL -> R.drawable.ic_tag
    CrmKind.PROJECT -> R.drawable.ic_layout
    CrmKind.FOLLOW_UP -> R.drawable.tour_timer
}

private fun contactText(r: CrmRecord, today: String) = Crm.day(r, "last_contact").let { if (it.isEmpty()) "Never contacted" else "Last contact ${dateText(it, today)}" }

// ---- pieces ------------------------------------------------------------------------------------------------------------

/** A record as a row with its own buttons at the end. Waiting edits have the dot of every Notes row. */
@Composable
private fun CrmRow(title: String, sub: String, waiting: Boolean, onOpen: () -> Unit, subTint: Color = Orbit.colors.muted, struck: Boolean = false, below: (@Composable () -> Unit)? = null, end: @Composable RowScope.() -> Unit = {}) {
    val c = Orbit.colors
    Column(Modifier.fillMaxWidth().clip(TileShape).background(c.surface)) {
        Row(Modifier.heightIn(min = 56.dp).padding(end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f).heightIn(min = 56.dp).clickable(onClickLabel = "Open", role = Role.Button, onClick = onOpen).padding(start = 14.dp, end = 8.dp, top = 10.dp, bottom = 10.dp), verticalArrangement = Arrangement.Center) {
                Text(
                    title, style = MaterialTheme.typography.titleSmall, color = if (struck) c.muted else c.text, maxLines = 3, overflow = TextOverflow.Ellipsis,
                    textDecoration = if (struck) TextDecoration.LineThrough else null,
                )
                if (sub.isNotEmpty()) Text(sub, style = MaterialTheme.typography.bodySmall, color = subTint, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
            if (waiting) { WaitingDot(); Spacer(Modifier.width(8.dp)) }
            end()
        }
        below?.invoke()
    }
}

/** A choice among some: a tab, a stage, an option. [spoken]: what TalkBack reads instead of [label]. */
@Composable
private fun CrmChip(label: String, selected: Boolean, role: Role, spoken: String? = null, onClick: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.heightIn(min = 48.dp).clip(PillShape).background(if (selected) c.accent else c.raised).selectable(selected, role = role, onClick = onClick)
            .then(if (spoken != null) Modifier.semantics { contentDescription = spoken } else Modifier).padding(horizontal = 16.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) { Text(label, style = MaterialTheme.typography.labelLarge.merge(Tabular), color = if (selected) c.accentText else c.text, maxLines = 1) }
}

private const val DAY_MS = 86_400_000L

/** Picks a day. [max]: the last one that can be picked. */
@Composable
private fun DayDialog(start: String, max: String?, onPick: (String) -> Unit, onDismiss: () -> Unit) {
    val c = Orbit.colors
    val last = remember(max) { max?.let { LocalDate.parse(it).toEpochDay() } ?: Long.MAX_VALUE }
    val picked = rememberDatePickerState(
        initialSelectedDateMillis = LocalDate.parse(start).toEpochDay() * DAY_MS,
        selectableDates = remember(last) { object : SelectableDates { override fun isSelectableDate(utcTimeMillis: Long) = Math.floorDiv(utcTimeMillis, DAY_MS) <= last } },
    )
    val colors = DatePickerDefaults.colors(containerColor = c.surface)
    DatePickerDialog(
        onDismissRequest = onDismiss, colors = colors, tonalElevation = 0.dp,
        confirmButton = { TextBtn("OK", { picked.selectedDateMillis?.let { onPick(LocalDate.ofEpochDay(Math.floorDiv(it, DAY_MS)).toString()) } ?: onDismiss() }) },
        dismissButton = { TextBtn("Cancel", onDismiss, c.muted) },
    ) { DatePicker(picked, colors = colors) }
}

/** "Move" of a follow-up: today, tomorrow, next week or a day to pick. */
@Composable
private fun MoveButton(r: CrmRecord, today: String, ops: CrmOps) {
    var menu by remember { mutableStateOf(false) }
    var picking by remember { mutableStateOf(false) }
    Box {
        IconBtn(R.drawable.tour_timer, "Move ${r.title} to another day", { menu = true }, tint = Orbit.colors.text)
        OrbitMenu(menu, { menu = false }) {
            for ((label, days) in listOf("Today" to 0L, "Tomorrow" to 1L, "Next week" to 7L)) MenuItem(label, R.drawable.tour_timer) { menu = false; ops.move(r, Crm.plusDays(today, days), today) }
            MenuItem("Pick a date…", R.drawable.ic_edit) { menu = false; picking = true }
        }
    }
    if (picking) DayDialog(Crm.day(r, "due").ifEmpty { today }, null, onPick = { picking = false; ops.move(r, it, today) }, onDismiss = { picking = false })
}

@Composable
private fun FollowRow(r: CrmRecord, v: CrmView, ops: CrmOps, showAbout: Boolean, onOpen: (String) -> Unit) {
    val done = Crm.isDone(r)
    val day = Crm.day(r, "due")
    val late = !done && day.isNotEmpty() && day < v.today
    val due = if (day.isEmpty()) "No date" else dateText(Crm.text(r, "due"), v.today)
    CrmRow(
        r.title, listOf(if (late) "Overdue, $due" else due, if (showAbout) v.names(r, "about") else "").filter { it.isNotEmpty() }.joinToString(" · "), v.waiting(r.path),
        onOpen = { onOpen(r.path) }, subTint = if (late) Orbit.colors.bad else Orbit.colors.muted, struck = done,
    ) {
        if (!done) MoveButton(r, v.today, ops)
        IconBtn(if (done) R.drawable.ic_rotate_ccw else R.drawable.ic_check, if (done) "Reopen ${r.title}" else "Finish ${r.title}", { ops.finish(r) }, tint = Orbit.colors.text)
    }
}

/** A heading that folds what is under it. */
@Composable
private fun FoldLabel(text: String, open: Boolean, onToggle: () -> Unit) {
    Box(Modifier.fillMaxWidth().clip(TileShape).clickable(role = Role.Button, onClickLabel = if (open) "Hide" else "Show", onClick = onToggle).semantics { stateDescription = if (open) "Shown" else "Hidden" }) {
        SectionLabel(text, Modifier.heightIn(min = 48.dp)) { Text(if (open) "Hide" else "Show", Modifier.padding(end = 12.dp), style = MaterialTheme.typography.labelLarge, color = Orbit.colors.muted) }
    }
}

// ---- the CRM page ------------------------------------------------------------------------------------------------------

private const val SETUP_TEXT = "Adds folders for people, companies, deals, projects and follow-ups, each with a table that opens in Obsidian too. Your own files stay as they are. This needs one of your PCs in reach."

@Composable
internal fun CrmPage(vault: NotesVault, state: NotesVault.State, place: CrmPlace, list: LazyListState, today: String, ops: CrmOps, onRecord: (String) -> Unit) {
    val scope = rememberCoroutineScope()
    val v = rememberCrm(vault, state, today)
    val ready = remember(state.others) { Crm.isSetUp(state.others.map { it.path }) }
    var busy by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) { vault.refreshCrmOptions() }
    val tab = CrmTab.entries[place.tab]
    val follow = remember(v) { v?.let { Crm.followUps(it.records, it.today) } }
    val stale = remember(v) { v?.let { Crm.stale(it.records, it.today) }.orEmpty() }
    val pipe = remember(v) { v?.let { Crm.pipeline(it.records, Crm.stages(it.options)) } }
    val found = remember(v, tab, place.filter) {
        val kind = tab.kind
        if (v == null || kind == null) emptyList() else {
            val words = place.filter.lowercase().split(' ').filter { it.isNotEmpty() }
            v.records.filter { r -> r.kind == kind && (words.isEmpty() || (listOf(r.title) + r.props.entries.map { (k, p) -> Crm.shown(p) + " " + v.names(r, k) }).joinToString("\n").lowercase().let { t -> words.all { it in t } }) }
                .sortedWith(compareBy({ it.title.lowercase() }, { it.path }))
        }
    }
    val setUp = { if (!busy) ops.setUp { busy = it } }

    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = CrmPadding, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (v == null || follow == null || pipe == null) {
            item("loading") { NotesEmpty(R.drawable.ic_briefcase, "Reading your notes…") }
            return@LazyColumn
        }
        if (v.records.isEmpty() && !ready) {
            item("empty") {
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    NotesEmpty(R.drawable.ic_briefcase, "People, companies, deals and follow-ups", "Each one is a note of your own. Start with a person here, with or without a PC.", "New person") { place.form = CrmForm(CrmKind.PERSON) }
                    NotesEmpty(R.drawable.ic_layout, "Set up the CRM", SETUP_TEXT, if (busy) "Setting up…" else "Set up the CRM", onAction = setUp)
                }
            }
            return@LazyColumn
        }
        if (!ready) item("setup") { NotesBanner("Set up the CRM: $SETUP_TEXT", icon = R.drawable.ic_briefcase, tint = Orbit.colors.muted, action = if (busy) "Setting up…" else "Set up", onAction = setUp) }
        item("tabs") {
            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                CrmTab.entries.forEachIndexed { i, t ->
                    CrmChip(t.label, i == place.tab, Role.Tab) { if (i != place.tab) { place.tab = i; place.filter = ""; scope.launch { list.scrollToItem(0) } } }
                }
            }
        }
        when (tab) {
            CrmTab.TODAY -> {
                if (follow.isEmpty) item("none") { NotesEmpty(R.drawable.ic_check, "No open follow-ups", "Add one with New, or from a person's page.") }
                fun group(label: String, rows: List<CrmRecord>, open: Boolean = true, onToggle: (() -> Unit)? = null) {
                    if (rows.isEmpty()) return
                    item("g:$label") { if (onToggle == null) SectionLabel("$label · ${rows.size}") else FoldLabel("$label · ${rows.size}", open, onToggle) }
                    if (open) items(rows, key = { "f:" + it.path }, contentType = { "follow" }) { FollowRow(it, v, ops, showAbout = true, onRecord) }
                }
                group("Overdue", follow.overdue)
                group("Today", follow.today)
                group("Next 7 days", follow.week)
                group("Later", follow.later, place.later) { place.later = !place.later }
                group("No date", follow.undated, place.undated) { place.undated = !place.undated }
                item("stale-label") { SectionLabel("Not contacted lately · ${stale.size}") }
                if (stale.isEmpty()) item("stale-none") { CrmHint("You were in touch with everyone in the last ${Crm.STALE_DAYS} days.") }
                items(if (place.allStale) stale else stale.take(STALE_SHOWN), key = { "s:" + it.path }, contentType = { "stale" }) { r ->
                    CrmRow(r.title, listOf(contactText(r, today), v.names(r, "company")).filter { it.isNotEmpty() }.joinToString(" · "), v.waiting(r.path), { onRecord(r.path) }) {
                        IconBtn(R.drawable.tour_message, "Log a contact with ${r.title}", { place.logging = r }, tint = Orbit.colors.text)
                    }
                }
                if (stale.size > STALE_SHOWN) item("stale-all") { TextBtn(if (place.allStale) "Fewer" else "All ${stale.size}", { place.allStale = !place.allStale }, Orbit.colors.muted) }
            }
            CrmTab.DEALS -> dealsTab(v, pipe, place, ops, onRecord)
            else -> {
                val kind = tab.kind!!
                item("filter") {
                    NotesInput(
                        place.filter, { place.filter = it }, "Filter ${kind.many.lowercase()}", R.drawable.ic_search,
                        trailing = if (place.filter.isEmpty()) null else ({ IconBtn(R.drawable.ic_close, "Clear the filter", { place.filter = "" }) }),
                    )
                }
                if (found.isEmpty()) item("none") { NotesEmpty(kindIcon(kind), if (place.filter.isBlank()) "No ${kind.many.lowercase()} yet" else "Nothing matches that filter") }
                items(found, key = { "r:" + it.path }, contentType = { "row" }) { r ->
                    val sub = when (kind) {
                        CrmKind.PERSON -> listOf(Crm.text(r, "role"), v.names(r, "company"), contactText(r, today))
                        CrmKind.COMPANY -> listOf(Crm.text(r, "email"), Crm.text(r, "phone"), contactText(r, today))
                        else -> listOf(Crm.text(r, "status"), v.names(r, "company"), Crm.day(r, "due").let { if (it.isEmpty()) "" else "Due ${dateText(it, today)}" })
                    }
                    NotesRow(kindIcon(kind), AnnotatedString(r.title), AnnotatedString(sub.filter { it.isNotEmpty() }.joinToString(" · ")), waiting = v.waiting(r.path), subtitleLines = 2, onClickLabel = "Open") { onRecord(r.path) }
                }
            }
        }
    }
}

private const val STALE_SHOWN = 8

@Composable
private fun CrmHint(text: String) = Text(text, Modifier.padding(horizontal = 4.dp, vertical = 6.dp), style = MaterialTheme.typography.bodySmall, color = Orbit.colors.muted)

private fun stageName(s: String) = s.ifEmpty { "No stage" }

/** A phone is too narrow for a board: a row of stages with their counts and totals, and the deals of the one picked. */
private fun LazyListScope.dealsTab(v: CrmView, pipe: dev.orbit.shared.CrmPipeline, place: CrmPlace, ops: CrmOps, onRecord: (String) -> Unit) {
    val column = pipe.columns.firstOrNull { it.stage == place.stage } ?: pipe.columns.firstOrNull { it.records.isNotEmpty() && !Crm.isClosed(it.stage) } ?: pipe.columns.first()
    item("open") { Text("Open: ${Crm.totalText(pipe.open)}", Modifier.padding(start = 4.dp, top = 4.dp).semantics { liveRegion = LiveRegionMode.Polite }, style = MaterialTheme.typography.titleSmall, color = Orbit.colors.text) }
    item("stages") {
        Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            pipe.columns.forEach { s ->
                CrmChip("${stageName(s.stage)} · ${s.totals.count} · ${Crm.fmtValue(s.totals.value)}", s === column, Role.Tab, "${stageName(s.stage)}, ${Crm.totalText(s.totals)}") { place.stage = s.stage }
            }
        }
    }
    item("sum") { SectionLabel("${stageName(column.stage)} · ${Crm.totalText(column.totals)}") }
    if (column.records.isEmpty()) item("none") { CrmHint("No deals here.") }
    val stages = Crm.stages(v.options)
    items(column.records, key = { "d:" + it.path }, contentType = { "deal" }) { r ->
        val value = Crm.prop(r, "value").let { p -> Crm.number(p)?.let(Crm::fmtValue) ?: Crm.shown(p) }
        val close = Crm.day(r, "close").let { if (it.isEmpty()) "" else "Close ${dateText(it, v.today)}" }
        CrmRow(
            r.title, listOf(value, v.names(r, "company"), v.names(r, "person"), close).filter { it.isNotEmpty() }.joinToString(" · "), v.waiting(r.path), { onRecord(r.path) },
            below = {
                var menu by remember { mutableStateOf(false) }
                Box(Modifier.padding(start = 2.dp, bottom = 4.dp)) {
                    Box(
                        Modifier.heightIn(min = 48.dp).clip(PillShape).clickable(role = Role.Button) { menu = true }.semantics { contentDescription = "Move ${r.title} to stage" }.padding(horizontal = 12.dp),
                        contentAlignment = Alignment.Center,
                    ) { Text("Move to stage", style = MaterialTheme.typography.labelLarge, color = Orbit.colors.muted) }
                    OrbitMenu(menu, { menu = false }) {
                        stages.filter { !it.equals(column.stage, ignoreCase = true) }.forEach { s -> MenuItem(s, R.drawable.ic_chevron_right) { menu = false; ops.stage(r, s) } }
                    }
                }
            },
        )
    }
}

// ---- a record's page ---------------------------------------------------------------------------------------------------

private fun start(context: Context, intent: Intent): Boolean = runCatching { context.startActivity(intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }.isSuccess

/** A website as a link that may be opened: http(s) only, a bare domain gets https. */
private fun webLink(s: String): Uri? = when {
    s.startsWith("https://", true) || s.startsWith("http://", true) -> s.toUri()
    Regex("[A-Za-z0-9-]+(\\.[A-Za-z0-9-]+)+([/?#].*)?").matches(s) -> "https://$s".toUri()
    else -> null
}

@Composable
internal fun CrmRecordPage(
    vault: NotesVault, state: NotesVault.State, place: CrmPlace, path: String, list: LazyListState, today: String, ops: CrmOps,
    context: Context, onRecord: (String) -> Unit, onNote: (String) -> Unit, onBack: () -> Unit,
) {
    val c = Orbit.colors
    val v = rememberCrm(vault, state, today) ?: return NotesEmpty(R.drawable.ic_briefcase, "Reading your notes…")
    val r = v.byPath[path] ?: return NotesEmpty(
        R.drawable.ic_briefcase, "Not in the CRM", "“${path.substringAfterLast('/').removeSuffix(".md")}” was moved or deleted, or has no CRM type any more.", "Back", onAction = onBack,
    )
    var text by remember(path) { mutableStateOf<String?>(null) }
    var notes by remember(path) { mutableStateOf<List<CrmNote>>(emptyList()) }
    LaunchedEffect(r, state.revision) {
        text = vault.text(path)
        notes = vault.crmNotes(r)
    }
    LaunchedEffect(path) { vault.freshen(path) }
    val log = remember(text) { text?.let(Crm::contactLog).orEmpty() }
    val linked = remember(v, r) { Crm.linked(r, v.records, v.resolve) }
    val waiting = state.pending(path)
    val phone = Crm.text(r, "phone")
    val mail = Crm.text(r, "email")
    val site = webLink(Crm.text(r, "website"))

    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = CrmPadding, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        item("title") {
            Column(Modifier.padding(horizontal = 4.dp)) {
                Text(r.title, style = MaterialTheme.typography.headlineMedium, color = c.text, modifier = Modifier.semantics { heading() })
                Text(
                    listOfNotNull(r.kind.label, if (waiting?.error != null) "couldn't be sent" else if (waiting != null) "waiting to reach your PCs" else null).joinToString(" · "),
                    style = MaterialTheme.typography.bodySmall, color = if (waiting != null) c.warn else c.muted, modifier = Modifier.padding(top = 4.dp),
                )
            }
        }
        item("reach") {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (r.kind == CrmKind.FOLLOW_UP) {
                    TextChip(if (Crm.isDone(r)) "Reopen" else "Finish", selected = !Crm.isDone(r), icon = if (Crm.isDone(r)) R.drawable.ic_rotate_ccw else R.drawable.ic_check) { ops.finish(r) }
                    if (!Crm.isDone(r)) MoveButton(r, today, ops)
                }
                if (phone.isNotEmpty()) {
                    TextChip("Call", icon = R.drawable.tour_call) { callHere(context, phone) }
                    TextChip("Message", icon = R.drawable.tour_message) { textHere(context, phone) }
                }
                if (mail.isNotEmpty()) TextChip("Mail", icon = R.drawable.ic_send) { if (!start(context, Intent(Intent.ACTION_SENDTO, Uri.fromParts("mailto", mail, null)))) ops.tell("No app here can send mail") }
                if (site != null) TextChip("Website", icon = R.drawable.ic_globe) { if (!start(context, Intent(Intent.ACTION_VIEW, site))) ops.tell("No app can open that link") }
                TextChip("Open note", icon = R.drawable.ic_notes) { onNote(path) }
            }
        }
        item("fields") {
            Column(Modifier.fillMaxWidth().clip(CardShape).background(c.surface).padding(top = 6.dp)) {
                r.kind.fields.forEach { f -> FieldRow(f, r, v) { target -> if (target in v.byPath) onRecord(target) else onNote(target) } }
                Box(Modifier.padding(start = 4.dp)) { TextBtn("Edit", { place.form = CrmForm(r.kind, r) }) }
            }
        }
        if (r.kind != CrmKind.FOLLOW_UP || linked.followUps.isNotEmpty()) {
            item("follow-label") {
                SectionLabel("Follow-ups") { if (r.kind != CrmKind.FOLLOW_UP) TextBtn("Add a follow-up", { place.form = CrmForm(CrmKind.FOLLOW_UP, about = aboutLabel(r, v.records)) }) }
            }
            if (linked.followUps.isEmpty()) item("follow-none") { CrmHint("None.") }
            items(linked.followUps, key = { "f:" + it.path }, contentType = { "follow" }) { FollowRow(it, v, ops, showAbout = false, onRecord) }
        }
        if (r.kind.logged) {
            item("log-label") { SectionLabel("Contact log") { TextBtn("Log a contact", { place.logging = r }) } }
            if (log.isEmpty()) { if (text != null) item("log-none") { CrmHint("Nothing logged yet.") } }
            else item("log") {
                Column(Modifier.fillMaxWidth().clip(CardShape).background(c.surface).padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    log.forEach { l ->
                        Row(Modifier.semantics(mergeDescendants = true) {}) {
                            Text(dateText(l.date, today), Modifier.width(104.dp).padding(end = 8.dp), style = MaterialTheme.typography.bodySmall.merge(Tabular), color = c.muted)
                            Text(l.text, style = MaterialTheme.typography.bodyMedium, color = c.text)
                        }
                    }
                }
            }
        }
        fun section(label: String, rows: List<CrmRecord>) {
            if (rows.isEmpty()) return
            item("l:$label") { SectionLabel(label) }
            items(rows, key = { "l:" + it.path }, contentType = { "row" }) { x ->
                val sub = when (x.kind) { CrmKind.DEAL -> Crm.text(x, "stage"); CrmKind.PROJECT -> Crm.text(x, "status"); CrmKind.PERSON -> Crm.text(x, "role"); else -> "" }
                NotesRow(kindIcon(x.kind), x.title, sub, waiting = v.waiting(x.path), onClickLabel = "Open") { onRecord(x.path) }
            }
        }
        section("People", linked.people)
        section("Companies", linked.companies)
        section("Deals", linked.deals)
        section("Projects", linked.projects)
        if (notes.isNotEmpty()) {
            item("notes-label") { SectionLabel("Notes") }
            items(notes, key = { "n:" + it.path }, contentType = { "row" }) { n ->
                val day = Crm.day(Crm.prop(n.props, "date"))
                NotesRow(
                    R.drawable.ic_notes, n.title, if (day.isNotEmpty()) dateText(day, today) else if (n.mtime > 0) "Changed ${Format.relativeTime(Instant.ofEpochMilli(n.mtime))}" else null,
                    waiting = v.waiting(n.path), onClickLabel = "Open",
                ) { onNote(n.path) }
            }
        }
    }
}

private fun aboutLabel(r: CrmRecord, records: List<CrmRecord>) = aboutChoices(records).firstOrNull { it.record.path == r.path }?.label.orEmpty()

/** What a follow-up can be about: every record but follow-ups. */
private fun aboutChoices(records: List<CrmRecord>) = Crm.choices(records.filter { it.kind != CrmKind.FOLLOW_UP })

/** A field of a record: its name and value; a link opens what it links to. */
@Composable
private fun FieldRow(f: CrmField, r: CrmRecord, v: CrmView, onLink: (String) -> Unit) {
    val c = Orbit.colors
    val p = Crm.prop(r, f.name)
    val links = Crm.linksIn(p)
    Row(Modifier.fillMaxWidth().padding(horizontal = 14.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(f.label, Modifier.width(112.dp).padding(end = 8.dp, top = 8.dp, bottom = 8.dp), style = MaterialTheme.typography.bodySmall, color = c.muted)
        if (links.isNotEmpty()) Column(Modifier.weight(1f)) {
            links.forEach { l ->
                val target = v.resolve(l.target, r.path)
                val name = v.byPath[target]?.title ?: l.label
                Box(
                    if (target == null) Modifier.padding(vertical = 8.dp) else Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(TileShape).clickable(onClickLabel = "Open", role = Role.Button) { onLink(target) },
                    contentAlignment = Alignment.CenterStart,
                ) { Text(name, style = MaterialTheme.typography.bodyMedium, color = if (target == null) c.text else c.live) }
            }
        } else {
            val shown = when {
                f.type == CrmField.Type.DATE -> dateText(Crm.shown(p), v.today)
                f.type == CrmField.Type.NUMBER && p is CrmValue.Num -> Crm.fmtValue(p.value)
                else -> Crm.shown(p)
            }
            Text(shown.ifEmpty { "Not set" }, Modifier.weight(1f).padding(vertical = 8.dp), style = MaterialTheme.typography.bodyMedium, color = if (shown.isEmpty()) c.faint else c.text)
        }
    }
}

// ---- sheets ------------------------------------------------------------------------------------------------------------

/** The CRM's sheets, over whichever page asked for them. [onMade]: a new record (or a note that became one) to open. */
@Composable
internal fun CrmSheets(vault: NotesVault, state: NotesVault.State, place: CrmPlace, today: String, ops: CrmOps, onMade: (String) -> Unit) {
    if (place.adding) KindSheet("New", { it.label }, { place.adding = false }) { k -> place.adding = false; place.form = CrmForm(k) }
    place.typing?.let { path ->
        KindSheet("Add to the CRM as", { it.label }, { place.typing = null }, "The note stays where it is and only gets a type.") { k -> place.typing = null; ops.addType(path, k) { onMade(path) } }
    }
    place.form?.let { f -> FormSheet(vault, state, f, today, ops, { place.form = null }) { path -> place.form = null; if (f.record == null && f.kind != CrmKind.FOLLOW_UP) onMade(path) } }
    place.logging?.let { r -> LogSheet(r, today, { place.logging = null }) { day, words -> place.logging = null; ops.log(r, day, words) } }
}

@Composable
private fun KindSheet(title: String, label: (CrmKind) -> String, onDismiss: () -> Unit, text: String? = null, onPick: (CrmKind) -> Unit) {
    val c = Orbit.colors
    OrbitSheet(onDismiss, toast = null) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(start = 12.dp, end = 12.dp, bottom = 24.dp)) {
            Text(title, style = MaterialTheme.typography.headlineSmall, color = c.text, modifier = Modifier.padding(start = 8.dp, bottom = 8.dp).semantics { heading() })
            if (text != null) Text(text, style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(start = 8.dp, bottom = 8.dp))
            CrmKind.entries.forEach { k ->
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 52.dp).clip(TileShape).clickable(role = Role.Button) { onPick(k) }.padding(horizontal = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Glyph(kindIcon(k), c.text, 20.dp)
                    Spacer(Modifier.width(14.dp))
                    Text(label(k), style = MaterialTheme.typography.titleSmall, color = c.text)
                }
            }
        }
    }
}

/** A day in a form: tap to pick, and a cross to empty it. [value]: as the property holds it, a time included. */
@Composable
private fun DayField(label: String, value: String, today: String, max: String? = null, onClear: (() -> Unit)? = null, onPick: (String) -> Unit) {
    val c = Orbit.colors
    var picking by remember { mutableStateOf(false) }
    Row(
        Modifier.fillMaxWidth().heightIn(min = 56.dp).clip(ButtonShape).background(c.raised).clickable(role = Role.Button, onClickLabel = "Pick a date") { picking = true }.padding(start = 16.dp, end = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f).padding(vertical = 8.dp)) {
            Text(label, style = MaterialTheme.typography.bodySmall, color = c.muted)
            Text(if (value.isEmpty()) "Not set" else dateText(value, today), style = MaterialTheme.typography.bodyLarge, color = if (value.isEmpty()) c.faint else c.text)
        }
        if (onClear != null && value.isNotEmpty()) IconBtn(R.drawable.ic_close, "Clear ${label.lowercase()}", onClear) else Glyph(R.drawable.tour_timer, modifier = Modifier.padding(end = 12.dp))
    }
    if (picking) DayDialog(value.take(10).takeIf(Crm::isDay) ?: today, max, onPick = { picking = false; onPick(it) }, onDismiss = { picking = false })
}

/** A new record, or the fields of one that is there. What can't be saved says why and keeps what was typed. */
@Composable
private fun FormSheet(vault: NotesVault, state: NotesVault.State, form: CrmForm, today: String, ops: CrmOps, onDismiss: () -> Unit, onSaved: (String) -> Unit) {
    val c = Orbit.colors
    val scope = rememberCoroutineScope()
    val v = rememberCrm(vault, state, today) ?: return
    val kind = form.kind
    var base by remember { mutableStateOf(form.record) }
    var start by remember { mutableStateOf(form.record?.let { Crm.valuesOf(it, v.records, v.resolve) }.orEmpty()) }
    val values = remember {
        mutableStateMapOf<String, String>().apply {
            putAll(start)
            if (form.record == null) kind.fields.forEach { f -> put(f.name, f.default.orEmpty()) }
            if (form.record == null && kind == CrmKind.FOLLOW_UP) { put("about", form.about); put("due", today) }
        }
    }
    var title by remember { mutableStateOf("") }
    var body by remember { mutableStateOf("") }
    var error by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }

    fun save() {
        if (busy) return
        busy = true
        error = null
        scope.launch {
            try {
                val path = vault.saveCrm(kind, base, values.toMap(), start, title, body)
                ops.tell(if (base == null) "Added “${path.substringAfterLast('/').removeSuffix(".md")}”" else "Saved")
                onSaved(path)
            } catch (e: CrmInputError) {
                error = e.message
                // What changed elsewhere shows; what was typed here stays.
                val cur = base?.let { b -> vault.crm.value?.firstOrNull { it.path == b.path } }
                if (cur != null && cur != base) {
                    val next = Crm.valuesOf(cur, vault.crm.value.orEmpty(), v.resolve)
                    for ((k, x) in next) if (values[k] == start[k]) values[k] = x
                    start = next
                    base = cur
                }
            } finally { busy = false }
        }
    }

    OrbitSheet(onDismiss, toast = null) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(start = 20.dp, end = 20.dp, bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(form.record?.title ?: "New ${kind.label.lowercase()}", style = MaterialTheme.typography.headlineSmall, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.semantics { heading() })
            if (form.record == null) Field(title, { title = it; error = null }, if (kind == CrmKind.FOLLOW_UP) "What to do" else "Name", keyboard = KeyboardOptions(capitalization = if (kind == CrmKind.PERSON) KeyboardCapitalization.Words else KeyboardCapitalization.Sentences))
            for (f in kind.fields) {
                if (form.record == null && f.name == "last_contact") continue // a contact is logged
                val value = values[f.name].orEmpty()
                val set = { s: String -> values[f.name] = s; error = null }
                val held = base?.let { Crm.prop(it, f.name) }
                when {
                    held is CrmValue.Items -> Column { // a list is changed in the note
                        Text(f.label, style = MaterialTheme.typography.bodySmall, color = c.muted)
                        Text(v.names(base!!, f.name).ifEmpty { Crm.shown(held) }, style = MaterialTheme.typography.bodyLarge, color = c.text)
                    }
                    f.type == CrmField.Type.DATE -> DayField(f.label, value, today, onClear = { set("") }) { set(Crm.movedDue(CrmValue.Text(value), it)) }
                    f.type == CrmField.Type.SELECT -> Column {
                        Text(f.label, style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(bottom = 6.dp))
                        val options = Crm.options(v.options, kind, f).let { o -> if (value.isEmpty() || value in o) o else listOf(value) + o }
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            options.forEach { o -> CrmChip(o, o == value, Role.RadioButton, "${f.label}: $o") { set(o) } }
                        }
                    }
                    f.isLink -> LinkField(f, value, start[f.name].orEmpty(), v, base?.path, set)
                    else -> Field(
                        value, set, f.label,
                        keyboard = when (f.type) {
                            CrmField.Type.PHONE -> KeyboardOptions(keyboardType = KeyboardType.Phone)
                            CrmField.Type.EMAIL -> KeyboardOptions(keyboardType = KeyboardType.Email)
                            CrmField.Type.URL -> KeyboardOptions(keyboardType = KeyboardType.Uri)
                            CrmField.Type.NUMBER -> KeyboardOptions(keyboardType = KeyboardType.Decimal)
                            else -> KeyboardOptions(capitalization = KeyboardCapitalization.Sentences)
                        },
                    )
                }
            }
            if (form.record == null) Field(body, { body = it }, "Note", keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences))
            error?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad, modifier = Modifier.semantics { liveRegion = LiveRegionMode.Assertive }) }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
                TextBtn("Cancel", onDismiss, c.muted)
                PrimaryButton(if (form.record == null) "Add" else "Save", ::save, busy = busy)
            }
        }
    }
}

/** A link by name: the records that match what is typed are offered; a company or person that is new is added too. */
@Composable
private fun LinkField(f: CrmField, value: String, start: String, v: CrmView, self: String?, onChange: (String) -> Unit) {
    val c = Orbit.colors
    val kind = f.link
    val offered = remember(v.records, kind, self) { (if (kind == null) aboutChoices(v.records) else Crm.choices(v.records.filter { it.kind == kind })).filter { it.record.path != self } }
    val typed = value.trim()
    val exact = typed.isEmpty() || typed == start.trim() || Crm.findLinked(v.records, kind, typed) != null
    val matches = if (typed == start.trim() && typed.isNotEmpty() || offered.any { it.label.equals(typed, ignoreCase = true) }) emptyList() else offered.filter { it.label.contains(typed, ignoreCase = true) }.take(LINKS_SHOWN)
    Column {
        Field(value, onChange, f.label, keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Words))
        if (matches.isNotEmpty()) Row(Modifier.horizontalScroll(rememberScrollState()).padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            matches.forEach { m -> TextChip(m.label, icon = kindIcon(m.record.kind)) { onChange(m.label) } }
        }
        if (!exact) Text(
            if (kind == CrmKind.COMPANY || kind == CrmKind.PERSON) "New ${kind.label.lowercase()}: it is added too." else "Pick one from the list",
            style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(start = 4.dp, top = 4.dp),
        )
    }
}

private const val LINKS_SHOWN = 8

@Composable
private fun LogSheet(r: CrmRecord, today: String, onDismiss: () -> Unit, onLog: (String, String) -> Unit) {
    val c = Orbit.colors
    var day by remember { mutableStateOf(today) }
    var words by remember { mutableStateOf("") }
    var error by remember { mutableStateOf<String?>(null) }
    fun log() { if (day > today) error = "Pick today or an earlier day" else onLog(day, words) }
    OrbitSheet(onDismiss, toast = null) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(start = 20.dp, end = 20.dp, bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text("Log a contact with ${r.title}", style = MaterialTheme.typography.headlineSmall, color = c.text, modifier = Modifier.semantics { heading() })
            Field(words, { words = it }, "What was it about?", keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences), onDone = ::log)
            DayField("Day", day, today, max = today) { day = it; error = null }
            error?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad) }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
                TextBtn("Cancel", onDismiss, c.muted)
                PrimaryButton("Log", ::log)
            }
        }
    }
}
