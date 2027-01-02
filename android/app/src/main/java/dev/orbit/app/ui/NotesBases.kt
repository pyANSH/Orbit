// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.foundation.ScrollState
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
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
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.app.notes.NotesVault
import dev.orbit.shared.ApiResult
import dev.orbit.shared.VaultBase
import dev.orbit.shared.VaultBaseColumn
import dev.orbit.shared.VaultBaseResult
import dev.orbit.shared.VaultBaseRow
import dev.orbit.shared.VaultBaseView
import dev.orbit.shared.VaultBases
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.util.Locale

// Bases (docs/NOTES.md 9) on the phone, read-only: the list of `.base` files and a base's views (table, board, cards,
// calendar as an agenda). Like databases these ask a PC; their rows are notes, so a tap opens the phone's copy.

private val BasePadding = androidx.compose.foundation.layout.PaddingValues(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 88.dp)

private fun viewsText(views: List<VaultBaseView>): String = when {
    views.isEmpty() -> "No views"
    views.size <= 3 -> views.joinToString(" · ") { it.name.ifBlank { typeName(it.type) } }
    else -> "${views.size} views"
}

private fun typeName(type: String) = when (VaultBases.viewType(type)) {
    "board" -> "Board"
    "cards" -> "Cards"
    "calendar" -> "Calendar"
    "list" -> "List"
    else -> "Table"
}

/** What went wrong asking a PC about bases; a PC with an older Orbit answers 404 / 405. */
private fun baseError(vault: NotesVault, r: ApiResult.Err, pc: String, path: String?): String =
    if ((r.code == 404 && path == null) || r.code == 405) "Update Orbithread on ${pc.ifBlank { "your PC" }} to use bases." else vault.errorText(r, pc)

@Composable
internal fun BasesPage(vault: NotesVault, list: LazyListState, onOpen: (VaultBase) -> Unit) {
    var bases by remember { mutableStateOf<List<VaultBase>?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var tries by remember { mutableIntStateOf(0) }
    LaunchedEffect(tries) {
        error = null
        val (r, pc) = vault.online { vaultBases() }
        when (r) {
            is ApiResult.Ok -> bases = r.value.bases
            is ApiResult.Err -> error = baseError(vault, r, pc, null)
        }
    }
    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = BasePadding, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        val shown = bases
        when {
            error != null && shown == null -> item("error") {
                NotesEmpty(R.drawable.ic_cloud_off, "Bases need a PC", "$error Their rows are notes, so you can still read them offline under Browse.", "Try again") { tries++ }
            }
            shown == null -> item("loading") { NotesEmpty(R.drawable.ic_layout, "Looking for bases…") }
            shown.isEmpty() -> item("empty") { NotesEmpty(R.drawable.ic_layout, "No bases yet", "Make one in Orbithread or Obsidian on a PC: a .base file in your vault.") }
            else -> items(shown, key = { it.path }, contentType = { "row" }) { b ->
                val folder = b.path.substringBeforeLast('/', "")
                NotesRow(R.drawable.ic_layout, b.label, listOfNotNull(folder.ifEmpty { null }, viewsText(b.views)).joinToString(" · "), onClickLabel = "Open") { onOpen(b) }
            }
        }
    }
}

@Composable
internal fun BasePage(vault: NotesVault, path: String, list: LazyListState, onOpen: (String, List<String>) -> Unit) {
    var res by remember(path) { mutableStateOf<VaultBaseResult?>(null) }
    var views by remember(path) { mutableStateOf<List<VaultBaseView>>(emptyList()) }
    var error by remember(path) { mutableStateOf<String?>(null) }
    var view by rememberSaveable(path) { mutableIntStateOf(0) }
    var tries by remember { mutableIntStateOf(0) }
    LaunchedEffect(path, view, tries) {
        error = null
        res = null
        val (r, pc) = vault.online { vaultBaseQuery(path, view) }
        when (r) {
            is ApiResult.Ok -> { res = r.value; views = r.value.views }
            is ApiResult.Err -> error = baseError(vault, r, pc, path)
        }
    }
    val open: (VaultBaseRow) -> Unit = { onOpen(it.path, emptyList()) }
    val hScroll = rememberScrollState()
    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = BasePadding, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (views.size > 1) item("views") {
            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                views.forEachIndexed { i, v ->
                    val label = v.name.ifBlank { typeName(v.type) }
                    ViewChip(label, typeName(v.type), i == view) { if (view != i) view = i }
                }
            }
        }
        val why = error
        if (why != null) {
            item("error") { NotesEmpty(R.drawable.ic_cloud_off, "Can't read this base now", why, "Try again") { tries++ } }
            return@LazyColumn
        }
        val r = res ?: run {
            item("loading") { NotesEmpty(R.drawable.ic_layout, "Reading rows…") }
            return@LazyColumn
        }
        if (r.errors.isNotEmpty()) item("exprs") {
            val first = r.errors.first()
            val n = r.errors.size
            NotesBanner("${if (n == 1) "1 expression" else "$n expressions"} couldn't be worked out: ${first.expr} — ${first.error}")
        }
        if (r.rows.isEmpty()) {
            item("empty") { NotesEmpty(R.drawable.ic_layout, "No notes match this base yet") }
            return@LazyColumn
        }
        item("count") {
            SectionLabel((if (r.total == 1) "1 note" else "${r.total} notes") + if (r.total > r.rows.size) " · ${r.rows.size} shown" else "")
        }
        when (VaultBases.viewType(r.view.type)) {
            "board" -> boardView(r, open)
            "cards" -> cardsView(r, open)
            "calendar" -> calendarView(r, open)
            else -> {
                if (r.view.type != "table") item("unknown") { NotesBanner("This phone can't show ${r.view.type} views yet — here it is as a table.", tint = Orbit.colors.muted) }
                tableView(r, hScroll, open)
            }
        }
    }
}

/** A view of the base to pick: looks like [TextChip], read out as "Board, board view, selected". */
@Composable
private fun ViewChip(label: String, type: String, selected: Boolean, onClick: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.heightIn(min = 48.dp).clip(PillShape).background(if (selected) c.accent else c.raised)
            .selectable(selected, role = Role.Tab, onClick = onClick)
            .semantics { contentDescription = if (label.equals(type, ignoreCase = true)) label else "$label, ${type.lowercase()} view" }
            .padding(horizontal = 16.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(label, style = MaterialTheme.typography.labelLarge, color = if (selected) c.accentText else c.text, maxLines = 1)
    }
}

// ---- a row as one sentence for TalkBack: "Title. Status: doing. Due: 3 Dec." ----------------------------------

private fun spoken(r: VaultBaseRow, cols: List<VaultBaseColumn>): String =
    (listOf(VaultBases.title(r)) + cols.mapNotNull { c -> VaultBases.text(c, VaultBases.value(r, c.id)).takeIf { it.isNotBlank() }?.let { "${VaultBases.label(c)}: $it" } })
        .joinToString(". ")

// ---- table ---------------------------------------------------------------------------------------------------------

private fun colWidth(c: VaultBaseColumn): Dp = when (c.type) {
    "checkbox" -> 72.dp
    "number" -> 96.dp
    "date" -> 120.dp
    else -> 160.dp
}
private val TitleWidth = 200.dp

/** Every row scrolls sideways together: they share [h]. Groups (when the view groups) get a heading each. */
private fun LazyListScope.tableView(r: VaultBaseResult, h: ScrollState, open: (VaultBaseRow) -> Unit) {
    val cols = VaultBases.shown(r)
    val groupCol = r.columns.firstOrNull { it.id == r.groupBy }
    item("head") {
        val c = Orbit.colors
        Row(Modifier.fillMaxWidth().horizontalScroll(h).padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
            Text("Name", Modifier.width(TitleWidth), style = MaterialTheme.typography.labelMedium, color = c.muted, maxLines = 1)
            cols.forEach { col ->
                Spacer(Modifier.width(12.dp))
                Text(VaultBases.label(col), Modifier.width(colWidth(col)), style = MaterialTheme.typography.labelMedium, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
    val groups = if (r.groupBy != null && r.groups.isNotEmpty()) VaultBases.groups(r) else listOf("" to r.rows)
    groups.forEachIndexed { gi, (key, rows) ->
        if (r.groupBy != null && r.groups.isNotEmpty()) {
            if (rows.isEmpty()) return@forEachIndexed
            item("g:$gi") { SectionLabel("${VaultBases.groupLabel(key, groupCol)} · ${rows.size}") }
        }
        items(rows, key = { "t:$gi:" + it.path }, contentType = { "base-row" }) { row -> TableRow(row, cols, h, open) }
    }
}

@Composable
private fun TableRow(r: VaultBaseRow, cols: List<VaultBaseColumn>, h: ScrollState, open: (VaultBaseRow) -> Unit) {
    val c = Orbit.colors
    val today = remember { LocalDate.now() }
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(TileShape).background(c.surface)
            .clickable(onClickLabel = "Open", role = Role.Button) { open(r) }
            .clearAndSetSemantics { contentDescription = spoken(r, cols) }
            .horizontalScroll(h).padding(horizontal = 12.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(VaultBases.title(r), Modifier.width(TitleWidth), style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
        cols.forEach { col ->
            Spacer(Modifier.width(12.dp))
            Text(
                VaultBases.text(col, VaultBases.value(r, col.id), today), Modifier.width(colWidth(col)),
                style = MaterialTheme.typography.bodySmall.merge(Tabular), color = if (col.type == "url") c.live else c.text, maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

// ---- cards and board ------------------------------------------------------------------------------------------------

/** A card: the title and up to [max] values that aren't empty. */
@Composable
private fun BaseCard(r: VaultBaseRow, cols: List<VaultBaseColumn>, max: Int, modifier: Modifier, open: (VaultBaseRow) -> Unit) {
    val c = Orbit.colors
    val today = remember { LocalDate.now() }
    val vals = remember(r, cols) {
        cols.mapNotNull { col -> VaultBases.text(col, VaultBases.value(r, col.id), today).takeIf { it.isNotBlank() }?.let { col to it } }.take(max)
    }
    Column(
        modifier.heightIn(min = 56.dp).clip(TileShape).background(c.surface)
            .clickable(onClickLabel = "Open", role = Role.Button) { open(r) }
            .clearAndSetSemantics { contentDescription = spoken(r, vals.map { it.first }) }
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Text(VaultBases.title(r), style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 3, overflow = TextOverflow.Ellipsis)
        vals.forEach { (col, t) ->
            Text(t, style = MaterialTheme.typography.bodySmall, color = if (col.type == "url") c.live else c.muted, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
    }
}

private fun LazyListScope.cardsView(r: VaultBaseResult, open: (VaultBaseRow) -> Unit) {
    val cols = VaultBases.shown(r)
    items(r.rows.chunked(2), key = { "c:" + it.first().path }, contentType = { "base-cards" }) { pair ->
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            pair.forEach { row -> BaseCard(row, cols, 4, Modifier.weight(1f), open) }
            if (pair.size == 1) Spacer(Modifier.weight(1f))
        }
    }
}

private fun LazyListScope.boardView(r: VaultBaseResult, open: (VaultBaseRow) -> Unit) {
    if (r.groupBy == null || r.groups.isEmpty()) {
        item("nogroup") { NotesEmpty(R.drawable.ic_layout, "This board has no columns yet", "Pick what its columns are (Group by) in Orbithread on a PC.") }
        return
    }
    val cols = VaultBases.shown(r)
    val groupCol = r.columns.firstOrNull { it.id == r.groupBy }
    item("board") {
        val c = Orbit.colors
        Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            VaultBases.groups(r).forEach { (key, rows) ->
                Column(Modifier.width(260.dp).clip(CardShape).background(c.raised).padding(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    val name = VaultBases.groupLabel(key, groupCol)
                    Row(
                        Modifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 4.dp).semantics(mergeDescendants = true) { heading() },
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(name, Modifier.weight(1f), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text("${rows.size}", style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.muted)
                    }
                    if (rows.isEmpty()) Text("Nothing here", Modifier.padding(horizontal = 4.dp, vertical = 8.dp), style = MaterialTheme.typography.bodySmall, color = c.faint)
                    rows.forEach { row -> BaseCard(row, cols, 2, Modifier.fillMaxWidth(), open) }
                }
            }
        }
    }
}

// ---- calendar: an agenda, by month and day -----------------------------------------------------------------------

private val MonthFmt = DateTimeFormatter.ofPattern("MMMM yyyy", Locale.getDefault())
private val DayFmt = DateTimeFormatter.ofPattern("EEE d MMM", Locale.getDefault())

private fun LazyListScope.calendarView(r: VaultBaseResult, open: (VaultBaseRow) -> Unit) {
    val dateId = r.view.date
    if (dateId.isNullOrBlank()) {
        item("nodate") { NotesBanner("This calendar has no date property yet. Pick one in Orbithread on a PC.", tint = Orbit.colors.muted) }
    }
    val agenda = VaultBases.agenda(r.rows, dateId)
    val cols = VaultBases.shown(r).filter { it.id != dateId }
    val today = LocalDate.now()
    var month: Pair<Int, Int>? = null
    agenda.days.forEach { (day, rows) ->
        if (month != day.year to day.monthValue) {
            month = day.year to day.monthValue
            item("m:$day") { SectionLabel(day.format(MonthFmt)) }
        }
        item("d:$day") {
            val c = Orbit.colors
            Text(
                (if (day == today) "Today · " else "") + day.format(DayFmt), Modifier.padding(start = 4.dp, top = 4.dp).semantics { heading() },
                style = MaterialTheme.typography.labelLarge, color = if (day == today) c.live else c.muted,
            )
        }
        items(rows, key = { "a:$day:" + it.path }, contentType = { "row" }) { row -> AgendaRow(row, cols, open) }
    }
    if (agenda.undated.isNotEmpty()) {
        if (agenda.days.isNotEmpty()) item("undated") { SectionLabel("No date") }
        items(agenda.undated, key = { "u:" + it.path }, contentType = { "row" }) { row -> AgendaRow(row, cols, open) }
    }
}

@Composable
private fun AgendaRow(r: VaultBaseRow, cols: List<VaultBaseColumn>, open: (VaultBaseRow) -> Unit) {
    val today = remember { LocalDate.now() }
    val sub = remember(r, cols) { cols.mapNotNull { VaultBases.text(it, VaultBases.value(r, it.id), today).takeIf { t -> t.isNotBlank() } }.take(2).joinToString(" · ") }
    NotesRow(R.drawable.ic_notes, VaultBases.title(r), sub.ifBlank { null }, onClickLabel = "Open") { open(r) }
}
