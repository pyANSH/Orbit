// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.util.Locale

// Bases (docs/NOTES.md 9): Obsidian `.base` files, answered by a PC (`/api/vault/bases`, `/api/vault/base/query`).
// The phone shows them read-only.

@Serializable data class VaultBaseView(val name: String = "", val type: String = "table")

@Serializable data class VaultBase(val path: String, val name: String = "", val views: List<VaultBaseView> = emptyList()) {
    val label: String get() = name.ifBlank { path.substringAfterLast('/').removeSuffix(".base") }
}

@Serializable data class VaultBaseList(val bases: List<VaultBase> = emptyList())

/** The view a query answered: [date] (calendar) and [image] (cards) only when the view sets them. */
@Serializable
data class VaultBaseViewRef(val name: String = "", val type: String = "table", val index: Int = 0, val date: String? = null, val image: String? = null)

@Serializable
data class VaultBaseColumn(val id: String, val name: String = "", val type: String = "text", val options: List<String> = emptyList(), val editable: Boolean = false)

/** A group of a grouped view: [rows] index into the result's rows; [key] "" = notes without a value. */
@Serializable data class VaultBaseGroup(val key: String = "", val rows: List<Int> = emptyList())

@Serializable
data class VaultBaseRow(
    val path: String,
    val title: String = "",
    val props: JsonObject = JsonObject(emptyMap()),
    val values: JsonObject = JsonObject(emptyMap()),
    val mtime: Long = 0,
    val hash: String = "",
)

@Serializable data class VaultBaseError(val expr: String = "", val error: String = "")

@Serializable
data class VaultBaseResult(
    val view: VaultBaseViewRef = VaultBaseViewRef(),
    val views: List<VaultBaseView> = emptyList(),
    val columns: List<VaultBaseColumn> = emptyList(),
    val groupBy: String? = null,
    val groups: List<VaultBaseGroup> = emptyList(),
    val rows: List<VaultBaseRow> = emptyList(),
    val total: Int = 0,
    val errors: List<VaultBaseError> = emptyList(),
)

/** `view`: the view's index in the base (0 = the first). */
@Serializable internal data class VaultBaseQueryRequest(val path: String, val view: Int? = null, val text: String? = null)

object VaultBases {
    const val EXT = ".base"

    /** The view a type is shown as: Obsidian's `kanban` is the board. */
    fun viewType(type: String): String = if (type == "kanban") "board" else type

    fun isBase(path: String): Boolean = path.endsWith(EXT, ignoreCase = true)

    /** The front matter key behind a property id ("note.status" and "status" → "status"); null for file.*, formula.*, this.*. */
    fun propKey(id: String): String? = when {
        id.startsWith("file.") || id.startsWith("formula.") || id.startsWith("this.") -> null
        id.startsWith("note.") -> id.removePrefix("note.")
        else -> id
    }

    /** A row's value for a property id: the server's values first, then the front matter. */
    fun value(r: VaultBaseRow, id: String): JsonElement? = r.values[id] ?: propKey(id)?.let { r.props[it] }

    fun isEmpty(v: JsonElement?): Boolean = when (v) {
        null, is JsonNull -> true
        is JsonArray -> v.all { isEmpty(it) }
        is JsonPrimitive -> v.isString && v.content.isBlank()
        else -> false
    }

    /** A column's name for people. */
    fun label(c: VaultBaseColumn): String = c.name.ifBlank { if (c.id == "file.name") "Name" else c.id.removePrefix("note.") }

    /** The columns shown beside a row's title: all but the name (the title is shown), the board's group and the card's picture. */
    fun shown(r: VaultBaseResult): List<VaultBaseColumn> =
        r.columns.filter { it.id != "file.name" && it.id != "file.basename" && it.id != r.groupBy && it.id != r.view.image }

    /** A row's title: the note's title, else its file name without `.md`. */
    fun title(r: VaultBaseRow): String = r.title.ifBlank { r.path.substringAfterLast('/').removeSuffix(".md") }

    private val dayRe = Regex("""^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2}))?""")
    private val dayFmt = DateTimeFormatter.ofPattern("d MMM", Locale.ENGLISH)
    private val dayYearFmt = DateTimeFormatter.ofPattern("d MMM yyyy", Locale.ENGLISH)

    /** The day of a date value ("2026-12-03", "2026-12-03T09:30"; a list: its first); null when it isn't one. */
    fun dayOf(v: JsonElement?): LocalDate? {
        val p = (if (v is JsonArray) v.firstOrNull() else v) as? JsonPrimitive ?: return null
        if (!p.isString) return null
        val m = dayRe.find(p.content.trim()) ?: return null
        return runCatching { LocalDate.of(m.groupValues[1].toInt(), m.groupValues[2].toInt(), m.groupValues[3].toInt()) }.getOrNull()
    }

    /** A date ("2026-12-03" or with a time) for people: "3 Dec", "3 Dec 2025, 09:30"; anything else as its text. */
    fun dateText(s: String, today: LocalDate): String {
        val m = dayRe.find(s.trim()) ?: return s
        val d = runCatching { LocalDate.of(m.groupValues[1].toInt(), m.groupValues[2].toInt(), m.groupValues[3].toInt()) }.getOrNull() ?: return s
        val day = d.format(if (d.year == today.year) dayFmt else dayYearFmt)
        return if (m.groupValues[4].isNotEmpty()) "$day, ${m.groupValues[4]}:${m.groupValues[5]}" else day
    }

    /** A value as a cell shows it: dates as dates, checkboxes as yes / no, links without their scheme, lists joined. */
    fun text(c: VaultBaseColumn?, v: JsonElement?, today: LocalDate = LocalDate.now()): String {
        if (isEmpty(v)) return ""
        val type = c?.type ?: "text"
        if (v is JsonArray) return v.filterNot { isEmpty(it) }.joinToString(", ") { text(c, it, today) }
        val p = v as? JsonPrimitive
        return when {
            p != null && !p.isString && p.booleanOrNull != null -> if (p.booleanOrNull == true) "Yes" else "No"
            type == "checkbox" && p != null && p.content.lowercase() in setOf("true", "false") -> if (p.content.equals("true", true)) "Yes" else "No"
            type == "url" && p != null -> p.content.replace(Regex("^https?://(www\\.)?", RegexOption.IGNORE_CASE), "")
            p != null && p.isString && (type == "date" || dayRe.matches(p.content.trim())) -> dateText(p.content, today)
            else -> Vault.propText(v)
        }
    }

    /** A group's heading: "No value" for the group of notes without one; checkboxes as Yes / No. */
    fun groupLabel(key: String, c: VaultBaseColumn?): String = when {
        key.isEmpty() -> "No value"
        c?.type == "checkbox" && key == "true" -> "Yes"
        c?.type == "checkbox" && key == "false" -> "No"
        c?.type == "date" -> dateText(key, LocalDate.now())
        else -> key
    }

    /** The server's groups with their rows (indexes out of range are skipped). */
    fun groups(r: VaultBaseResult): List<Pair<String, List<VaultBaseRow>>> =
        r.groups.map { g -> g.key to g.rows.mapNotNull { r.rows.getOrNull(it) } }

    /** A calendar as an agenda: the rows with a [dateId] day, by day (oldest first), and those without one. */
    class Agenda(val days: List<Pair<LocalDate, List<VaultBaseRow>>>, val undated: List<VaultBaseRow>)

    fun agenda(rows: List<VaultBaseRow>, dateId: String?): Agenda {
        if (dateId.isNullOrBlank()) return Agenda(emptyList(), rows)
        val dated = sortedMapOf<LocalDate, MutableList<VaultBaseRow>>()
        val undated = ArrayList<VaultBaseRow>()
        for (r in rows) {
            val d = dayOf(value(r, dateId))
            if (d == null) undated.add(r) else dated.getOrPut(d) { ArrayList() }.add(r)
        }
        return Agenda(dated.map { (d, l) -> d to l.toList() }, undated)
    }
}
