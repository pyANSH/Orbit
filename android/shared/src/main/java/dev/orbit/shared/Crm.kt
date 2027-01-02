// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonPrimitive
import java.math.BigDecimal
import java.text.NumberFormat
import java.time.LocalDate

// Orbit Notes: the CRM (docs/NOTES.md 11). A record is any note whose front matter says `type: person`, company, deal,
// project or follow-up, wherever it lies. The rules are the dashboard's (agent/web/ui/src/lib/crm.ts; both run
// lib/shared/crm-cases.json), worked out from the phone's own copy of the notes. Pure: `today` always comes in as
// YYYY-MM-DD, and an edit is a function from a note's text to its new text (the app saves it: notes/NotesVault.kt).

/** A property's value, read as the agent reads it. */
sealed interface CrmValue {
    data object None : CrmValue
    data class Text(val value: String) : CrmValue
    data class Num(val value: Double) : CrmValue
    data class Bool(val value: Boolean) : CrmValue
    data class Items(val values: List<CrmValue>) : CrmValue
}

enum class CrmKind(val type: String, val folder: String, val label: String, val many: String) {
    PERSON("person", "CRM/People", "Person", "People"),
    COMPANY("company", "CRM/Companies", "Company", "Companies"),
    DEAL("deal", "CRM/Deals", "Deal", "Deals"),
    PROJECT("project", "CRM/Projects", "Project", "Projects"),
    FOLLOW_UP("follow-up", "CRM/Follow-ups", "Follow-up", "Follow-ups");

    /** The base setup adds: one of them in the vault = the CRM is set up. */
    val base: String get() = "$folder/${folder.substringAfterLast('/')}.base"
    val fields: List<CrmField> get() = Crm.fields(this)
    /** It has a contact log. */
    val logged: Boolean get() = this == PERSON || this == COMPANY || this == DEAL
}

/** A property of a kind. [isLink]: it holds a link to a record, of the kind [link] (null = of any). */
data class CrmField(
    val name: String, val label: String, val type: Type = Type.TEXT, val isLink: Boolean = false, val link: CrmKind? = null,
    val options: List<String> = emptyList(), val default: String? = null,
) {
    enum class Type { TEXT, PHONE, EMAIL, URL, DATE, NUMBER, SELECT }
}

/** A note as the CRM sees it. [links]: the targets it links to (only [Crm.notesOf] asks for them). */
data class CrmNote(val path: String, val title: String, val props: Map<String, CrmValue>, val mtime: Long = 0, val links: List<String> = emptyList())

data class CrmRecord(val path: String, val title: String, val kind: CrmKind, val props: Map<String, CrmValue>, val mtime: Long = 0)

data class CrmFollowUps(
    val overdue: List<CrmRecord>, val today: List<CrmRecord>, val week: List<CrmRecord>, val later: List<CrmRecord>, val undated: List<CrmRecord>,
) {
    val isEmpty: Boolean get() = overdue.isEmpty() && today.isEmpty() && week.isEmpty() && later.isEmpty() && undated.isEmpty()
}

/** [value]: the sum of the deals' values; [noValue]: how many have none. */
data class CrmTotals(val count: Int, val value: Double, val noValue: Int)
data class CrmColumn(val stage: String, val totals: CrmTotals, val records: List<CrmRecord>)
data class CrmPipeline(val columns: List<CrmColumn>, val open: CrmTotals)

data class CrmLinked(
    val people: List<CrmRecord>, val companies: List<CrmRecord>, val deals: List<CrmRecord>, val projects: List<CrmRecord>, val followUps: List<CrmRecord>,
)

data class CrmLink(val target: String, val label: String)
data class CrmContact(val date: String, val text: String)
data class CrmChoice(val label: String, val record: CrmRecord)

/** The stages of deals and the statuses of projects, as a PC last told them; empty = the usual ones. */
@Serializable data class CrmOptions(val stages: List<String> = emptyList(), val statuses: List<String> = emptyList())

/** `POST /api/vault/crm/setup`: the files it made and the ones that were there. */
@Serializable data class VaultCrmSetup(val created: List<String> = emptyList(), val kept: List<String> = emptyList())

/** What a form changed: [props] to write, and [make]: companies and people to add first (field, kind, name). */
data class CrmChange(val props: Map<String, CrmValue>, val make: List<Triple<String, CrmKind, String>>)

/** A form can't be saved as it is; the message says why. */
class CrmInputError(message: String) : Exception(message)

typealias CrmResolve = (target: String, from: String) -> String?

object Crm {
    const val STALE_DAYS = 30L

    private val company = CrmField("company", "Company", isLink = true, link = CrmKind.COMPANY)
    private val person = CrmField("person", "Person", isLink = true, link = CrmKind.PERSON)
    private val phone = CrmField("phone", "Phone", CrmField.Type.PHONE)
    private val email = CrmField("email", "Email", CrmField.Type.EMAIL)
    private val last = CrmField("last_contact", "Last contact", CrmField.Type.DATE)
    private val fieldsOf: Map<CrmKind, List<CrmField>> = mapOf(
        CrmKind.PERSON to listOf(company, CrmField("role", "Role"), phone, email, last),
        CrmKind.COMPANY to listOf(CrmField("website", "Website", CrmField.Type.URL), phone, email, last),
        CrmKind.DEAL to listOf(
            company, person, CrmField("stage", "Stage", CrmField.Type.SELECT, options = listOf("lead", "talking", "proposal", "won", "lost"), default = "lead"),
            CrmField("value", "Value", CrmField.Type.NUMBER), CrmField("close", "Expected close", CrmField.Type.DATE), last,
        ),
        CrmKind.PROJECT to listOf(
            company, person, CrmField("deal", "Deal", isLink = true, link = CrmKind.DEAL),
            CrmField("status", "Status", CrmField.Type.SELECT, options = listOf("planned", "active", "paused", "done"), default = "planned"),
            CrmField("due", "Due", CrmField.Type.DATE),
        ),
        CrmKind.FOLLOW_UP to listOf(
            CrmField("about", "About", isLink = true), CrmField("due", "Due", CrmField.Type.DATE),
            CrmField("status", "Status", CrmField.Type.SELECT, options = listOf("open", "done"), default = "open"),
        ),
    )

    fun fields(kind: CrmKind): List<CrmField> = fieldsOf.getValue(kind)

    /** The CRM's bases are in the vault ([paths]: its files). Showing and editing records never depends on it. */
    fun isSetUp(paths: Iterable<String>): Boolean {
        val want = CrmKind.entries.mapTo(HashSet()) { it.base.lowercase() }
        return paths.any { it.lowercase() in want }
    }

    // ---- values ----

    private fun base(path: String) = path.substringAfterLast('/')
    private fun stem(path: String) = base(path).let { if (it.endsWith(".md", ignoreCase = true)) it.dropLast(3) else it }
    private val byTitle = compareBy<CrmRecord>({ it.title.lowercase() }, { it.path })

    /** The value of the property [name]: that spelling first, then in any case. */
    fun prop(props: Map<String, CrmValue>, name: String): CrmValue =
        props[name] ?: props.entries.firstOrNull { it.key.equals(name, ignoreCase = true) }?.value ?: CrmValue.None
    fun prop(r: CrmRecord, name: String): CrmValue = prop(r.props, name)

    private fun plain(d: Double): String = BigDecimal(d.toString()).let { if (it.signum() == 0) "0" else it.stripTrailingZeros().toPlainString() }

    fun text(v: CrmValue): String = when {
        v is CrmValue.Text -> v.value.trim()
        v is CrmValue.Num && v.value % 1.0 == 0.0 -> plain(v.value)
        else -> ""
    }
    fun text(r: CrmRecord, name: String): String = text(prop(r, name))

    private val dayRe = Regex("[0-9]{4}-[0-9]{2}-[0-9]{2}")
    /** A real date YYYY-MM-DD. */
    fun isDay(s: String): Boolean = dayRe.matches(s) && runCatching { LocalDate.parse(s) }.isSuccess

    /** The day of a date value ("2027-01-05", "2027-01-05T09:30"); "" when it is none. */
    fun day(v: CrmValue): String {
        val s = text(v)
        val d = s.take(10)
        return if (isDay(d) && (s.length == 10 || s[10] == 'T' || s[10] == ' ')) d else ""
    }
    fun day(r: CrmRecord, name: String): String = day(prop(r, name))

    private val numberRe = Regex("[+-]?[0-9]+(\\.[0-9]+)?")
    fun number(s: String): Double? = s.trim().takeIf { numberRe.matches(it) }?.toDoubleOrNull()?.takeIf { it.isFinite() }
    fun number(v: CrmValue): Double? = when (v) {
        is CrmValue.Num -> v.value.takeIf { it.isFinite() }
        is CrmValue.Text -> number(v.value)
        else -> null
    }

    fun fmtValue(n: Double): String = NumberFormat.getNumberInstance().apply { maximumFractionDigits = 2 }.format(n)

    /** "3 deals, 1,200.5 · 1 without a value". */
    fun totalText(t: CrmTotals): String =
        "${t.count} ${if (t.count == 1) "deal" else "deals"}, ${fmtValue(t.value)}" + if (t.noValue > 0) " · ${t.noValue} without a value" else ""

    fun plusDays(day: String, n: Long): String = LocalDate.parse(day).plusDays(n).toString()

    // ---- records and links ----

    fun kindOf(type: String): CrmKind? = CrmKind.entries.firstOrNull { it.type.equals(type.trim(), ignoreCase = true) }

    /** The kind of record a note is, or null. */
    fun recordKind(path: String, props: Map<String, CrmValue>): CrmKind? = if (base(path).startsWith("_")) null else kindOf(text(prop(props, "type")))

    private val conflict = Regex(""".* \(conflict [^()]*\)\.md""", setOf(RegexOption.IGNORE_CASE, RegexOption.DOT_MATCHES_ALL))

    /** The records among [notes], by path. A sync conflict's copy goes by its own file name, to tell it from the record. */
    fun recordsOf(notes: Iterable<CrmNote>): List<CrmRecord> = notes.mapNotNull { n ->
        recordKind(n.path, n.props)?.let { CrmRecord(n.path, if (conflict.matches(n.path)) stem(n.path) else n.title, it, n.props, n.mtime) }
    }.sortedBy { it.path }

    private val linkRe = Regex("""\[\[([^\[\]|#\n]*)(?:#[^\[\]|\n]*)?(?:\|([^\[\]\n]*))?\]\]""")

    /** A value that is one wikilink and nothing else; its label: its own, else the target's name. */
    fun linkOf(v: CrmValue): CrmLink? {
        val m = linkRe.matchEntire((v as? CrmValue.Text)?.value?.trim() ?: return null) ?: return null
        val target = m.groupValues[1].trim()
        if (target.isEmpty()) return null
        return CrmLink(target, m.groupValues[2].trim().ifEmpty { stem(target.replace('\\', '/').trimEnd('/')) })
    }

    private fun items(v: CrmValue): List<CrmValue> = when (v) {
        is CrmValue.Items -> v.values
        CrmValue.None -> emptyList()
        else -> listOf(v)
    }

    /** The links a property holds (a list: each item). */
    fun linksIn(v: CrmValue): List<CrmLink> = items(v).mapNotNull(::linkOf)

    /** A property for people: a list's items joined, a link by its label. */
    fun shown(v: CrmValue): String = when (v) {
        CrmValue.None -> ""
        is CrmValue.Text -> linkOf(v)?.label ?: v.value.trim()
        is CrmValue.Num -> plain(v.value)
        is CrmValue.Bool -> if (v.value) "Yes" else "No"
        is CrmValue.Items -> v.values.map(::shown).filter { it.isNotEmpty() }.joinToString(", ")
    }

    /** The link to write for a note: its name, or its path when another note of [paths] has the same name. */
    fun linkTo(path: String, paths: Iterable<String>): String {
        val name = stem(path)
        val b = base(path)
        return if (paths.any { it != path && base(it).equals(b, ignoreCase = true) }) "[[${if (path.endsWith(".md", true)) path.dropLast(3) else path}|$name]]" else "[[$name]]"
    }

    /** Records to pick from by their title; titles used twice get their path. */
    fun choices(records: List<CrmRecord>): List<CrmChoice> {
        val n = records.groupingBy { it.title.lowercase() }.eachCount()
        return records.sortedWith(byTitle).map { CrmChoice(if (n.getValue(it.title.lowercase()) > 1) "${it.title} · ${it.path}" else it.title, it) }
    }

    /**
     * The record of [kind] (null = any) that typed text names: its title or file name, in any case; else the one whose
     * name is the typed one as a file is named ("Acme Inc." is "Acme Inc.md").
     */
    fun findRecord(records: List<CrmRecord>, kind: CrmKind?, typed: String): CrmRecord? {
        val t = typed.trim()
        if (t.isEmpty()) return null
        val of = records.filter { kind == null || it.kind == kind }
        return choices(of).firstOrNull { it.label.equals(t, ignoreCase = true) }?.record
            ?: of.firstOrNull { it.title.equals(t, ignoreCase = true) } ?: of.firstOrNull { stem(it.path).equals(t, ignoreCase = true) }
            ?: cleanName(t).ifEmpty { null }?.let { clean ->
                fun named(s: String) = cleanName(s).equals(clean, ignoreCase = true)
                of.firstOrNull { named(it.title) } ?: of.firstOrNull { named(stem(it.path)) }
            }
    }

    /** The record a link field means by [typed]; a field for any kind takes every record but follow-ups. */
    fun findLinked(records: List<CrmRecord>, link: CrmKind?, typed: String): CrmRecord? =
        findRecord(if (link == null) records.filter { it.kind != CrmKind.FOLLOW_UP } else records, link, typed)

    // ---- what the pages show ----

    fun isDone(r: CrmRecord): Boolean = text(r, "status").equals("done", ignoreCase = true)
    private fun dueKey(r: CrmRecord) = text(r, "due").replaceFirst(' ', 'T')
    private val byDue = compareBy<CrmRecord> { dueKey(it) }.then(byTitle)

    /** The open follow-ups by when they are due. A time never makes one of today overdue. */
    fun followUps(records: List<CrmRecord>, today: String): CrmFollowUps {
        val week = plusDays(today, 7)
        val by = records.filter { it.kind == CrmKind.FOLLOW_UP && !isDone(it) }.sortedWith(byDue).groupBy {
            val d = day(it, "due")
            when { d.isEmpty() -> 4; d < today -> 0; d == today -> 1; d <= week -> 2; else -> 3 }
        }
        fun of(i: Int) = by[i].orEmpty()
        return CrmFollowUps(of(0), of(1), of(2), of(3), of(4))
    }

    /** A due date on another day, its time kept. */
    fun movedDue(v: CrmValue, to: String): String = if (day(v).isNotEmpty()) to + text(v).drop(10) else to

    private fun totals(l: List<CrmRecord>): CrmTotals {
        val v = l.map { number(prop(it, "value")) }
        return CrmTotals(l.size, Math.round(v.sumOf { it ?: 0.0 } * 100) / 100.0, v.count { it == null })
    }

    fun isClosed(stage: String): Boolean = stage.equals("won", ignoreCase = true) || stage.equals("lost", ignoreCase = true)

    /** The deals by stage: the [stages] given, other stages in use, then the deals without one (""). */
    fun pipeline(records: List<CrmRecord>, stages: List<String>): CrmPipeline {
        val deals = records.filter { it.kind == CrmKind.DEAL }.groupBy { r ->
            val t = text(r, "stage")
            stages.firstOrNull { it.equals(t, ignoreCase = true) } ?: t
        }
        val order = compareBy<CrmRecord> { day(it, "close").ifEmpty { "~" } }.then(byTitle) // no date: after every date
        val more = deals.keys.filter { it.isNotEmpty() && it !in stages }.sortedWith(compareBy({ it.lowercase() }, { it }))
        val columns = (stages.distinct() + more + listOf("").filter { it in deals }).map { s ->
            deals[s].orEmpty().sortedWith(order).let { CrmColumn(s, totals(it), it) }
        }
        return CrmPipeline(columns, totals(columns.filter { !isClosed(it.stage) }.flatMap { it.records }))
    }

    /** What a PC's databases say about the options of stages and statuses. */
    fun optionsOf(dbs: List<VaultDb>): CrmOptions {
        fun of(k: CrmKind, name: String) = dbs.firstOrNull { it.path.equals(k.folder, ignoreCase = true) }?.fields?.firstOrNull { it.name.equals(name, ignoreCase = true) }?.options.orEmpty()
        return CrmOptions(of(CrmKind.DEAL, "stage"), of(CrmKind.PROJECT, "status"))
    }

    /** The options of a select property: a PC's answer, else the usual ones. */
    fun options(o: CrmOptions, kind: CrmKind, f: CrmField): List<String> = when {
        kind == CrmKind.DEAL && f.name == "stage" && o.stages.isNotEmpty() -> o.stages
        kind == CrmKind.PROJECT && f.name == "status" && o.statuses.isNotEmpty() -> o.statuses
        else -> f.options
    }
    fun stages(o: CrmOptions): List<String> = options(o, CrmKind.DEAL, fields(CrmKind.DEAL).first { it.name == "stage" })

    /** People not contacted for more than 30 days, the longest first; never contacted: last. */
    fun stale(records: List<CrmRecord>, today: String): List<CrmRecord> {
        val limit = plusDays(today, -STALE_DAYS)
        fun at(r: CrmRecord) = day(r, "last_contact").ifEmpty { "~" }
        return records.filter { it.kind == CrmKind.PERSON && at(it).let { d -> d == "~" || d < limit } }.sortedWith(compareBy<CrmRecord> { at(it) }.then(byTitle))
    }

    /** The records with a property that links to [record]. */
    fun linked(record: CrmRecord, records: List<CrmRecord>, resolve: CrmResolve): CrmLinked {
        val hits = records.filter { r -> r.path != record.path && r.props.values.any { v -> linksIn(v).any { resolve(it.target, r.path) == record.path } } }
        fun of(k: CrmKind) = hits.filter { it.kind == k }.sortedWith(byTitle)
        val undated = compareBy<CrmRecord> { day(it, "due").isEmpty() }
        val (done, open) = of(CrmKind.FOLLOW_UP).partition(::isDone)
        return CrmLinked(
            of(CrmKind.PERSON), of(CrmKind.COMPANY), of(CrmKind.DEAL), of(CrmKind.PROJECT),
            open.sortedWith(undated.then(byDue)) + done.sortedWith(undated.thenByDescending { dueKey(it) }.then(byTitle)),
        )
    }

    /**
     * The notes that are no records and link to [record], or name it in `with` (a recorded meeting's people: the record's
     * title, file name or one of its aliases, whole, in any case). Newest `date` first, then by when they changed.
     */
    fun notesOf(record: CrmRecord, notes: Iterable<CrmNote>, resolve: CrmResolve): List<CrmNote> {
        val names = (listOf(record.title, stem(record.path)) + items(prop(record, "aliases")).map(::text)).map { it.trim().lowercase() }.filterTo(HashSet()) { it.isNotEmpty() }
        fun here(n: CrmNote) = n.links.any { resolve(it, n.path) == record.path } || items(prop(n.props, "with")).any { w ->
            linkOf(w)?.let { resolve(it.target, n.path) == record.path } ?: (text(w).lowercase() in names)
        }
        fun at(n: CrmNote) = day(prop(n.props, "date"))
        return notes.filter { it.path != record.path && recordKind(it.path, it.props) == null && here(it) }
            .sortedWith(compareByDescending<CrmNote> { at(it) }.thenByDescending { if (at(it).isEmpty()) it.mtime else 0 }.thenBy { it.path })
    }

    // ---- forms: a record's properties as text fields, and back ----

    /** A record's fields as a form shows them: a link by the record's name, a date as written. A list isn't edited ("" here). */
    fun valuesOf(r: CrmRecord, records: List<CrmRecord>, resolve: CrmResolve): Map<String, String> {
        val names = choices(records).associate { it.record.path to it.label }
        return r.kind.fields.associate { f ->
            val v = prop(r, f.name)
            val l = if (f.isLink) linkOf(v) else null
            f.name to when {
                l != null -> names[resolve(l.target, r.path)] ?: l.label
                f.type == CrmField.Type.DATE && day(v).isEmpty() -> ""
                v is CrmValue.Num -> plain(v.value)
                else -> text(v)
            }
        }
    }

    /**
     * What a form changed ([values] against [start]), as properties. A name that matches no company or person is to be
     * added first ([CrmChange.make]); everything else that can't be saved throws [CrmInputError], before anything is made.
     */
    fun changeOf(kind: CrmKind, values: Map<String, String>, start: Map<String, String>, records: List<CrmRecord>, paths: Collection<String>): CrmChange {
        val props = LinkedHashMap<String, CrmValue>()
        val make = ArrayList<Triple<String, CrmKind, String>>()
        for (f in kind.fields) {
            val v = values[f.name].orEmpty().trim()
            if (v == start[f.name].orEmpty().trim()) continue
            val to = f.link
            props[f.name] = when {
                v.isEmpty() -> CrmValue.None
                f.type == CrmField.Type.NUMBER -> CrmValue.Num(number(v) ?: throw CrmInputError("${f.label}: a plain number, such as 1200"))
                !f.isLink -> CrmValue.Text(v)
                else -> {
                    val r = findLinked(records, to, v)
                    when {
                        r != null -> CrmValue.Text(linkTo(r.path, paths))
                        to == CrmKind.COMPANY || to == CrmKind.PERSON -> {
                            if (cleanName(v).isEmpty()) throw CrmInputError("${f.label}: that name can't be used")
                            make += Triple(f.name, to, v)
                            continue
                        }
                        else -> throw CrmInputError("${f.label}: pick one from the list")
                    }
                }
            }
        }
        return CrmChange(props, make)
    }

    /** A record's file name for what was typed; "" when nothing usable is left. "_x" would be no record. */
    fun cleanName(title: String): String = VaultSync.safeName(title.trim().removeSuffix(".md")).trimStart('_', ' ', '.').take(100).trim(' ', '.')

    /**
     * The path of a new record: its kind's folder, and a name no file of the whole vault ([taken]) has (" 2", " 3"… else),
     * so the links to older notes keep their target. Null: no usable name.
     */
    fun freePath(kind: CrmKind, title: String, taken: Collection<String>): String? {
        val name = cleanName(title).ifEmpty { return null }
        val there = taken.mapTo(HashSet()) { base(it).lowercase() }
        return "${kind.folder}/" + generateSequence(1) { it + 1 }.map { "$name${if (it > 1) " $it" else ""}.md" }.first { it.lowercase() !in there }
    }

    /**
     * The title to write into a new record: the typed one when its file got a number because of a note elsewhere (a deal
     * named like its company), so that typing the name still finds it; else "".
     */
    fun keptTitle(kind: CrmKind, title: String, taken: Collection<String>): String {
        val name = cleanName(title)
        val path = freePath(kind, title, taken) ?: return ""
        val here = "${kind.folder}/$name.md"
        return if (base(path) == "$name.md" || taken.any { it.equals(here, ignoreCase = true) }) "" else title.trim()
    }

    /** "Add to CRM": [content] with its `type` set; or [other]: the type the note already has, which stays. */
    class Typed(val content: String?, val other: String?)

    fun addType(content: String, kind: CrmKind): Typed {
        val has = shown(prop(props(content), "type"))
        return if (has.isEmpty()) Typed(setProp(content, "type", CrmValue.Text(kind.type)), null) else if (kindOf(has) == kind) Typed(content, null) else Typed(null, has)
    }

    // ---- a note's text ----

    private const val BOM = "\uFEFF"

    /** Its lines with their line ends; [end]: the front matter's closing line (-1: none). */
    private class Doc(val bom: String, val nl: String, val lines: MutableList<String>, val end: Int)

    private fun bare(l: String) = l.removeSuffix("\n").trimEnd('\r')

    private fun read(content: String): Doc {
        val bom = if (content.startsWith(BOM)) BOM else ""
        val lines = ArrayList<String>()
        var at = bom.length
        while (at < content.length) {
            val i = content.indexOf('\n', at)
            val to = if (i < 0) content.length else i + 1
            lines += content.substring(at, to)
            at = to
        }
        val first = lines.firstOrNull().orEmpty()
        val end = if (first == "---\n" || first == "---\r\n") lines.withIndex().firstOrNull { (i, l) -> i > 0 && bare(l).let { it == "---" || it == "..." } }?.index ?: -1 else -1
        return Doc(bom, if (first.endsWith("\r\n")) "\r\n" else "\n", lines, end)
    }

    private fun jsonText(s: String): String? = runCatching { OrbitJson.decodeFromString<String>(s) }.getOrNull()
    private val blank = charArrayOf(' ', '\t')

    /** The front matter's properties, in order, as the agent reads them (agent/internal/vault/markdown.go). */
    fun props(content: String): Map<String, CrmValue> {
        val d = read(content)
        val out = LinkedHashMap<String, CrmValue>()
        var i = 1
        while (i < d.end) {
            val line = bare(d.lines[i++])
            if (line.isBlank() || line[0] in " \t-" || line.trim().startsWith("#")) continue
            val (key, v) = cutKey(line) ?: continue
            if (key.isEmpty()) continue
            val block = ArrayList<String>()
            while (i < d.end) {
                val l = bare(d.lines[i])
                if (l.isNotBlank() && l[0] !in blank && !l.startsWith("- ") && l != "-") break
                block += l
                i++
            }
            while (block.isNotEmpty() && block.last().isBlank()) block.removeAt(block.lastIndex)
            val value = valueOf(v, block)
            if (key !in out) out[key] = value
        }
        return out
    }

    private fun valueOf(v: String, block: List<String>): CrmValue {
        if (v.isEmpty() && isList(block)) return CrmValue.Items(block.map { it.trim() }.filter { it.isNotEmpty() }.map { scalarOf(it.removePrefix("-")) })
        if (block.isNotEmpty() || v.startsWith("|") || v.startsWith(">") || v.startsWith("{")) { // kept as text
            val head = if (v.startsWith("|") || v.startsWith(">")) "" else v
            return CrmValue.Text((listOf(head).filter { it.isNotEmpty() } + block.map { it.trim() }).joinToString("\n").trim())
        }
        if (v.startsWith("[")) {
            val s = if (v.endsWith("]")) v else uncommented(v)
            if (s.length > 1 && s.endsWith("]")) return CrmValue.Items(inlineItems(s.substring(1, s.length - 1)))
        }
        return scalarOf(v)
    }

    private fun isList(block: List<String>): Boolean {
        val l = block.map { it.trim() }.filter { it.isNotEmpty() }
        return l.isNotEmpty() && l.all { t ->
            val v = t.removePrefix("-").trim()
            (t == "-" || t.startsWith("- ")) && !v.endsWith(":") && (": " !in v || isQuoted(v)) // else a list of maps
        }
    }

    /** "key: value"; the key may be quoted (and then hold ":"). */
    private fun cutKey(line: String): Pair<String, String>? {
        if (line[0] == '"' || line[0] == '\'') {
            val e = quoteEnd(line)
            val rest = if (e < 0) return null else line.substring(e + 1).trimStart(' ')
            return if (rest.startsWith(":")) unquote(line.substring(0, e + 1)) to rest.substring(1).trim() else null
        }
        val i = line.indexOf(':')
        return if (i < 0) null else line.substring(0, i).trim() to line.substring(i + 1).trim()
    }

    /** The quote closing the string [s] starts with; -1 = none. */
    private fun quoteEnd(s: String): Int {
        val q = s[0]
        var i = 1
        while (i < s.length) {
            if (q == '"' && s[i] == '\\') i++
            else if (s[i] == q) { if (q == '\'' && s.getOrNull(i + 1) == '\'') i++ else return i }
            i++
        }
        return -1
    }

    private fun isQuoted(s: String) = s.length >= 2 && (s[0] == '"' && s.last() == '"' || s[0] == '\'' && s.last() == '\'')
    private fun unquote(s: String): String = when {
        !isQuoted(s) -> s
        s[0] == '"' -> jsonText(s) ?: s.substring(1, s.length - 1)
        else -> s.substring(1, s.length - 1).replace("''", "'")
    }

    /** [s] without a trailing " # comment" outside quotes. */
    private fun uncommented(s: String): String {
        var q = ' '
        var i = 0
        while (i < s.length) {
            val c = s[i]
            if (q != ' ') { if (c == '\\' && q == '"') i++ else if (c == q) q = ' ' }
            else if ((c == '"' || c == '\'') && (i == 0 || s[i - 1] in " [{,:(")) q = c
            else if (c == '#' && i > 0 && s[i - 1] == ' ') return s.substring(0, i).trim()
            i++
        }
        return s
    }

    private fun inlineItems(s: String): List<CrmValue> {
        val out = ArrayList<CrmValue>()
        val cur = StringBuilder()
        var q = ' '
        fun flush() { if (cur.isNotBlank()) out += scalarOf(cur.toString()); cur.clear() }
        for (c in s) when {
            q != ' ' -> { cur.append(c); if (c == q) q = ' ' }
            c == ',' -> flush()
            else -> { if (c == '"' || c == '\'') q = c; cur.append(c) }
        }
        flush()
        return out
    }

    // [0-9], not \d: Android's \d takes every script's digits. A leading "+" or 0 (phone numbers) makes it text.
    private val plainNumber = Regex("-?([0-9]+\\.?[0-9]*|\\.[0-9]+)([eE][0-9]+)?")

    private fun scalarOf(raw: String): CrmValue {
        var v = raw.trim()
        if (v.isNotEmpty() && (v[0] == '"' || v[0] == '\'')) {
            val e = quoteEnd(v)
            val rest = if (e < 0) "x" else v.substring(e + 1)
            if (rest.isBlank() || rest[0] in blank && rest.trimStart(*blank).startsWith("#")) return CrmValue.Text(unquote(v.substring(0, e + 1)))
            if (isQuoted(v)) return CrmValue.Text(unquote(v))
        }
        v = v.substringBefore(" #").trim()
        return when (v) {
            "", "~", "null", "Null", "NULL" -> CrmValue.None
            "true", "True", "TRUE" -> CrmValue.Bool(true)
            "false", "False", "FALSE" -> CrmValue.Bool(false)
            else -> {
                val n = if (plainNumber.matches(v) && v.last() in '0'..'9' && !(v[0] == '0' && v.length > 1 && v[1] in '0'..'9')) v.toDoubleOrNull() else null
                if (n != null && n.isFinite()) CrmValue.Num(n) else CrmValue.Text(v)
            }
        }
    }

    private val looksNumber = Regex("[+-]?([0-9]+\\.?[0-9]*|\\.[0-9]+)([eE][+-]?[0-9]+)?")
    private val keywords = setOf("~", "null", "Null", "NULL", "true", "True", "TRUE", "false", "False", "FALSE")

    /** Text that YAML would read as something else (the agent's rule, markdown.go needsQuote). */
    private fun needsQuote(s: String): Boolean = s.isEmpty() || s.trim() != s || s.any { it in "\n\r\t\"" } || s[0] in "[]{}#&*!|>'%@`-?," ||
        ": " in s || " #" in s || s.endsWith(":") || s in keywords || looksNumber.matches(s)

    private fun scalar(v: CrmValue): String = when (v) {
        is CrmValue.Num -> plain(v.value)
        is CrmValue.Bool -> v.value.toString()
        is CrmValue.Text -> if (needsQuote(v.value)) JsonPrimitive(v.value).toString() else v.value
        else -> ""
    }

    private val keyRe = Regex("""^("(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|(?!- )[^\s#'"][^\n]*?)\s*:(?=\s|$)""")

    /** The top-level property a front matter line starts, as written and read. */
    private fun keyAt(line: String): Pair<String, String>? = keyRe.find(bare(line))?.let { m -> m.groupValues[1].let { it to unquote(it) } }

    private fun keyLine(d: Doc, key: String): Int {
        var any = -1
        for (i in 1 until d.end) {
            val n = keyAt(d.lines[i])?.second ?: continue
            if (n == key) return i
            if (any < 0 && n.equals(key, ignoreCase = true)) any = i
        }
        return any
    }

    /** A note's text with one property set; None or "" removes it. Only that property's lines change. */
    fun setProp(content: String, key: String, value: CrmValue): String {
        val d = read(content)
        val gone = value == CrmValue.None || value == CrmValue.Text("")
        if (d.end < 0) return if (gone) content else d.bom + "---${d.nl}$key: ${scalar(value)}${d.nl}---${d.nl}" + d.lines.joinToString("")
        val at = keyLine(d, key)
        if (at < 0) {
            if (gone) return content
            d.lines.add(d.end, "$key: ${scalar(value)}${d.nl}")
        } else {
            var to = at + 1 // the lines that go on with the value
            var i = to
            while (i < d.end) {
                val l = bare(d.lines[i])
                if (l.isNotEmpty() && !l[0].isWhitespace() && l != "-" && !l.startsWith("- ")) break
                i++
                if (l.isNotBlank()) to = i
            }
            val written = keyAt(d.lines[at])!!.first
            repeat(to - at) { d.lines.removeAt(at) }
            if (!gone) d.lines.add(at, "$written: ${scalar(value)}${d.nl}")
        }
        return d.bom + d.lines.joinToString("")
    }

    fun setProps(content: String, props: Map<String, CrmValue>): String = props.entries.fold(content) { c, (k, v) -> setProp(c, k, v) }

    /** The text of a new record: its type and properties in the usual order, with their defaults. */
    fun newRecord(kind: CrmKind, props: Map<String, CrmValue>, body: String = ""): String {
        val lines = kind.fields.mapNotNull { f ->
            val v = props[f.name]?.takeIf { scalar(it).let { s -> s.isNotEmpty() && s != "\"\"" } } ?: f.default?.let(CrmValue::Text)
            v?.let { "${f.name}: ${scalar(it)}\n" }
        }
        return "---\ntype: ${kind.type}\n" + lines.joinToString("") + "---\n" + if (body.isEmpty()) "" else "\n$body\n"
    }

    /** The "## Contact log" section outside code: its heading's line, the line after its last, and which lines are code. */
    private class Section(val head: Int, val end: Int, val code: BooleanArray)

    private fun logSection(d: Doc): Section? {
        val code = BooleanArray(d.lines.size)
        var fence = ""
        var head = -1
        for (i in d.end + 1 until d.lines.size) {
            val l = bare(d.lines[i])
            val t = l.trim()
            val was = fence.isNotEmpty()
            if (!was && (t.startsWith("```") || t.startsWith("~~~"))) fence = t.take(3) else if (was && t.startsWith(fence)) fence = ""
            code[i] = was || fence.isNotEmpty()
            if (code[i]) continue
            if (head < 0) { if (l.trimEnd().equals("## contact log", ignoreCase = true)) head = i }
            else if (l.removePrefix("#").removePrefix("#").let { it != l && (it.isEmpty() || it[0].isWhitespace()) }) return Section(head, i, code)
        }
        return if (head < 0) null else Section(head, d.lines.size, code)
    }

    private fun isItem(l: String) = l.length > 1 && l[0] in "-*+" && l[1] == ' '

    /** A note's text with a contact added to its log (above the others), and last_contact moved up to that day. */
    fun logContact(content: String, day: String, words: String): String {
        val d = read(content)
        val nl = d.nl
        val lines = d.lines
        val line = "- $day ${oneLine(words).ifEmpty { "Contact" }}$nl"
        fun isBlank(i: Int) = i < lines.size && lines[i].isBlank()
        val s = logSection(d)
        if (lines.isNotEmpty() && !lines.last().endsWith("\n")) lines[lines.lastIndex] = lines.last() + nl
        if (s == null) {
            if (lines.isNotEmpty() && !(isBlank(lines.lastIndex) && lines.lastIndex > d.end)) lines += nl
            lines += listOf("## Contact log$nl", nl, line)
        } else {
            var at = s.head + 1
            while (at < s.end && (s.code[at] || !isItem(lines[at]))) at++
            if (at < s.end) lines.add(at, line) else {
                at = s.head + 1
                if (!isBlank(at)) lines.add(at, nl)
                at++
                lines.add(at, line)
                if (at + 1 < lines.size && !isBlank(at + 1)) lines.add(at + 1, nl)
            }
        }
        val out = d.bom + lines.joinToString("")
        return if (day(prop(props(content), "last_contact")) >= day) out else setProp(out, "last_contact", CrmValue.Text(day))
    }

    /** Line breaks and runs of spaces become one space; none at the ends. */
    private fun oneLine(s: String): String = s.map { if (it.isWhitespace()) ' ' else it }.joinToString("").split(' ').filter { it.isNotEmpty() }.joinToString(" ")

    /** The contacts in a note's log, newest first; those of one day as written. */
    fun contactLog(content: String): List<CrmContact> {
        val d = read(content)
        val s = logSection(d) ?: return emptyList()
        return (s.head + 1 until s.end).mapNotNull { i ->
            val l = bare(d.lines[i])
            if (s.code[i] || !isItem(l)) return@mapNotNull null
            val day = l.drop(2).take(10)
            if (isDay(day) && (l.length == 12 || l[12] == ' ')) CrmContact(day, l.drop(13).trim()) else null
        }.sortedByDescending { it.date }
    }
}
