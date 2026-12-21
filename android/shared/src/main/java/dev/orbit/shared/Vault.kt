// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.doubleOrNull
import java.time.LocalDate

// Orbit Notes (docs/NOTES.md): a PC's vault of Markdown notes, files and databases, read and written through
// `/api/vault/…` with this phone's token (the PC must allow "files" for it).

@Serializable
data class VaultEntry(
    val path: String,
    val kind: String = "file", // note | file | folder
    val size: Long = 0,
    val mtime: Long = 0,
    val title: String? = null,
    val tags: List<String> = emptyList(),
) {
    val name: String get() = path.substringAfterLast('/')
    val parent: String get() = path.substringBeforeLast('/', "")
    val isNote: Boolean get() = kind == "note"
    val isFolder: Boolean get() = kind == "folder"
    val label: String get() = title?.takeIf { isNote && it.isNotBlank() } ?: name
}

@Serializable data class VaultTree(val entries: List<VaultEntry> = emptyList())

@Serializable data class VaultLink(val target: String, val path: String? = null)

@Serializable data class VaultRef(val path: String, val title: String = "")

@Serializable
data class VaultNote(
    val path: String,
    val title: String = "",
    val content: String = "",
    val props: JsonObject = JsonObject(emptyMap()),
    val propOrder: List<String> = emptyList(),
    val tags: List<String> = emptyList(),
    val links: List<VaultLink> = emptyList(),
    val backlinks: List<VaultRef> = emptyList(),
    val hash: String = "",
    val size: Long = 0,
    val mtime: Long = 0,
)

@Serializable
data class VaultHit(
    val path: String,
    val kind: String = "note",
    val title: String = "",
    val score: Double = 0.0,
    val snippet: String? = null,
    val tags: List<String> = emptyList(),
    val mtime: Long = 0,
)

@Serializable data class VaultHits(val hits: List<VaultHit> = emptyList())

@Serializable data class VaultField(val name: String, val type: String = "text", val options: List<String> = emptyList())

@Serializable
data class VaultDb(
    val path: String,
    val name: String = "",
    val description: String? = null,
    val fields: List<VaultField> = emptyList(),
    val rows: Int = 0,
)

@Serializable data class VaultDbs(val dbs: List<VaultDb> = emptyList())

@Serializable
data class VaultRow(
    val path: String,
    val title: String = "",
    val props: JsonObject = JsonObject(emptyMap()),
    val mtime: Long = 0,
    val hash: String = "",
)

@Serializable data class VaultQueryResult(val db: VaultDb? = null, val rows: List<VaultRow> = emptyList())

@Serializable internal data class VaultWriteRequest(val content: String, val ifHash: String = "")
@Serializable internal data class VaultAppendRequest(val text: String)
@Serializable internal data class VaultMoveRequest(val from: String, val to: String)
@Serializable internal data class VaultQueryRequest(val path: String, val limit: Int = 200, val text: String? = null)

object Vault {
    const val FILES = "Files"
    const val INBOX = "Inbox"
    /** `ifHash` for a note that must not exist yet. */
    const val IF_NEW = "new"

    /** Where a quick capture goes: `Inbox/2026-11-14.md`. */
    fun inboxPath(day: LocalDate): String = "$INBOX/$day.md"

    /** A capture line: "- 09:41 text" (multi-line text indented under it). */
    fun captureLine(text: String, time: String): String {
        val lines = text.trim().lines()
        return "- $time " + lines.first() + lines.drop(1).joinToString("") { "\n  $it" }
    }

    const val APK_MIME = "application/vnd.android.package-archive"

    /** An Android app package in the vault: Notes offers "Install" (the system installer asks first), not "Open". */
    fun isApk(name: String): Boolean = name.substringAfterLast('.', "").trim().lowercase() == "apk"

    /** What to tell the user for an error answer from the vault API. */
    fun errorText(code: Int, message: String, pcName: String): String = when {
        code == 403 && ("files" in message.lowercase() || "forbidden" in message.lowercase() || "permission" in message.lowercase()) ->
            "$pcName doesn't share notes with this phone. On $pcName: Orbithread → Settings → Paired devices → this phone → allow Files."
        code == 404 && message.contains("not found", ignoreCase = true) -> "Not found (deleted or moved?)"
        code == 404 || code == 405 -> "Update Orbithread on $pcName to use Notes."
        code == 409 -> "It changed on another device since you opened it. Your text is kept here: copy it, reload, and edit again."
        code == 503 -> message.ifBlank { "$pcName can't open its notes folder." }
        else -> message
    }

    /** Entries directly inside [folder] ("" = the vault root): folders first, then by name. */
    fun children(entries: List<VaultEntry>, folder: String): List<VaultEntry> =
        entries.filter { it.parent == folder }
            .sortedWith(compareBy<VaultEntry> { !it.isFolder }.thenBy { it.label.lowercase() })

    /** A property value as text: lists joined with ", ", whole numbers without ".0". */
    fun propText(v: JsonElement?): String = when (v) {
        null, is JsonNull -> ""
        is JsonArray -> v.joinToString(", ") { propText(it) }
        is JsonObject -> v.toString()
        is JsonPrimitive -> when {
            v.isString -> v.content
            v.booleanOrNull != null -> if (v.booleanOrNull == true) "yes" else "no"
            v.doubleOrNull != null -> v.doubleOrNull!!.let { d -> if (d == Math.floor(d) && kotlin.math.abs(d) < 1e15) d.toLong().toString() else d.toString() }
            else -> v.content
        }
    }

    fun isImage(path: String): Boolean = path.substringAfterLast('.', "").lowercase() in setOf("png", "jpg", "jpeg", "gif", "webp", "bmp", "avif")

    /**
     * Where a picture or link written in the note [from] points, as vault paths to try in order (docs/NOTES.md 1 and 4):
     * first relative to the note's folder (`./` and `../` allowed), then from the vault's root. [target] is the path
     * as written with its %-escapes already decoded. A path that climbs out of the vault is never one; empty = none.
     */
    fun candidates(from: String, target: String): List<String> {
        val t = target.trim().replace('\\', '/')
        if (t.isEmpty()) return emptyList()
        val dir = from.substringBeforeLast('/', "")
        val near = if (t.startsWith("/") || dir.isEmpty()) null else normalize("$dir/$t")
        return listOfNotNull(near, normalize(t)).filter { it.isNotEmpty() }.distinct()
    }

    /** [p] without `.`, `..` and empty parts; null when a `..` would climb above the vault's root. */
    fun normalize(p: String): String? {
        val out = ArrayDeque<String>()
        for (s in p.split('/')) when (s) {
            "", "." -> {}
            ".." -> out.removeLastOrNull() ?: return null
            else -> out.addLast(s)
        }
        return out.joinToString("/")
    }
}

// ---- Markdown ------------------------------------------------------------------------------------------------
// A small, safe Markdown reader for showing notes: the text becomes blocks of styled spans. Nothing is ever
// interpreted as HTML; links are only http(s)/mailto URLs, other notes ([[wiki links]], relative .md links) or tags.

sealed interface MdTarget {
    data class Url(val href: String) : MdTarget
    /** A link to another note or file as written; resolve it with the note's `links`. */
    data class Note(val target: String) : MdTarget
    data class Tag(val name: String) : MdTarget
    /**
     * A picture of the vault: `![alt](path)` ([target] decoded, relative to the note: Vault.candidates) or
     * Obsidian's `![[name.png]]` ([wiki]: found by name like a wiki link). Web pictures are never one: they stay [Url].
     */
    data class Picture(val target: String, val alt: String, val wiki: Boolean = false) : MdTarget
}

data class MdSpan(
    val text: String,
    val bold: Boolean = false,
    val italic: Boolean = false,
    val strike: Boolean = false,
    val code: Boolean = false,
    val link: MdTarget? = null,
)

sealed interface MdBlock {
    data class Heading(val level: Int, val spans: List<MdSpan>) : MdBlock
    data class Paragraph(val spans: List<MdSpan>) : MdBlock
    /** A list item; [marker] "•" or "1."; [checked] non-null for task items. */
    data class Item(val depth: Int, val marker: String, val checked: Boolean?, val spans: List<MdSpan>) : MdBlock
    data class Quote(val spans: List<MdSpan>) : MdBlock
    data class Code(val text: String) : MdBlock
    data class Table(val rows: List<List<List<MdSpan>>>) : MdBlock
    data object Rule : MdBlock
    /** A picture of the vault written in a paragraph: shown in place (in a list, quote or table it stays a link). */
    data class Image(val picture: MdTarget.Picture) : MdBlock
}

object Markdown {
    /** The body of a note without its front matter (properties are shown on their own). */
    fun body(content: String): String {
        val c = content.removePrefix("\uFEFF")
        if (!c.startsWith("---\n") && !c.startsWith("---\r\n")) return content
        val lines = c.lines()
        for (i in 1 until lines.size) {
            val t = lines[i].trimEnd('\r')
            if (t == "---" || t == "...") return lines.drop(i + 1).joinToString("\n")
        }
        return content
    }

    private val heading = Regex("""^(#{1,6})\s+(.*?)\s*#*\s*$""")
    internal val item = Regex("""^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$""")
    internal val task = Regex("""^\[([ xX])]\s+(.*)$""")
    internal val rule = Regex("""^\s{0,3}([-*_])(\s*\1){2,}\s*$""")
    private val tableSep = Regex("""^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$""")

    fun parse(content: String): List<MdBlock> {
        val lines = body(content).lines().map { it.trimEnd('\r') }
        val out = mutableListOf<MdBlock>()
        val para = StringBuilder()
        fun flush() {
            if (para.isNotBlank()) out += pictures(inline(para.toString().trim()))
            para.clear()
        }
        var i = 0
        while (i < lines.size) {
            val line = lines[i]
            val t = line.trim()
            when {
                fenceOf(t) != null -> {
                    flush()
                    val fence = fenceOf(t)!!
                    val code = mutableListOf<String>()
                    i++
                    while (i < lines.size && !closes(lines[i], fence)) code += lines[i++]
                    out += MdBlock.Code(code.joinToString("\n"))
                }
                t.isEmpty() -> flush()
                rule.matches(line) -> { flush(); out += MdBlock.Rule }
                heading.matches(t) && line.startsWith("#") -> {
                    flush()
                    val m = heading.find(t)!!
                    out += MdBlock.Heading(m.groupValues[1].length, inline(m.groupValues[2]))
                }
                t.startsWith(">") -> {
                    flush()
                    val q = StringBuilder()
                    while (i < lines.size && lines[i].trim().startsWith(">")) {
                        if (q.isNotEmpty()) q.append(' ')
                        q.append(lines[i].trim().removePrefix(">").trim())
                        i++
                    }
                    out += MdBlock.Quote(inline(q.toString()))
                    continue
                }
                item.matches(line) -> {
                    flush()
                    val m = item.find(line)!!
                    val depth = m.groupValues[1].replace("\t", "  ").length / 2
                    val mark = m.groupValues[2]
                    var text = m.groupValues[3]
                    var checked: Boolean? = null
                    task.find(text)?.let { tm -> checked = tm.groupValues[1] != " "; text = tm.groupValues[2] }
                    out += MdBlock.Item(depth.coerceAtMost(6), if (mark[0].isDigit()) mark.trimEnd(')').trimEnd('.') + "." else "•", checked, inline(text))
                }
                t.startsWith("|") && i + 1 < lines.size && tableSep.matches(lines[i + 1]) -> {
                    flush()
                    val rows = mutableListOf(cells(t))
                    i += 2
                    while (i < lines.size && lines[i].trim().startsWith("|")) rows += cells(lines[i++].trim())
                    out += MdBlock.Table(rows)
                    continue
                }
                else -> {
                    if (para.isNotEmpty()) para.append(if (line.endsWith("  ")) "\n" else " ")
                    para.append(t)
                }
            }
            i++
        }
        flush()
        return out
    }

    /** A paragraph's spans, its pictures taken out as blocks of their own (the text around them stays paragraphs). */
    internal fun pictures(spans: List<MdSpan>): List<MdBlock> {
        if (spans.none { it.link is MdTarget.Picture }) return listOf(MdBlock.Paragraph(spans))
        val out = mutableListOf<MdBlock>()
        val run = mutableListOf<MdSpan>()
        fun text() {
            if (run.any { it.text.isNotBlank() }) {
                val first = run.first().let { it.copy(text = it.text.trimStart()) }
                val last = run.last().let { it.copy(text = it.text.trimEnd()) }
                out += MdBlock.Paragraph(if (run.size == 1) listOf(first.copy(text = first.text.trimEnd())) else listOf(first) + run.subList(1, run.size - 1) + last)
            }
            run.clear()
        }
        for (s in spans) {
            val p = s.link as? MdTarget.Picture
            if (p == null) run += s else { text(); out += MdBlock.Image(p) }
        }
        text()
        return out
    }

    /**
     * [content] with its [index]-th task item (`- [ ]` / `- [x]`, counted the way [parse] lists them) ticked or
     * unticked; null when there is no such item. Nothing else of the text changes.
     */
    fun toggleTask(content: String, index: Int): String? {
        val all = content.split("\n")
        val skip = all.size - body(content).split("\n").size // the front matter's lines
        var n = 0
        var i = skip.coerceAtLeast(0)
        while (i < all.size) {
            val line = all[i].trimEnd('\r')
            val t = line.trim()
            val fence = fenceOf(t)
            if (fence != null) {
                i++
                while (i < all.size && !closes(all[i].trimEnd('\r'), fence)) i++
            } else if (t.isNotEmpty() && !rule.matches(line)) {
                val m = item.find(line)
                val tm = m?.let { task.find(it.groupValues[3]) }
                if (m != null && tm != null) {
                    if (n++ == index) {
                        val at = m.groups[3]!!.range.first + 1 // the character between the brackets
                        val done = all[i][at] != ' '
                        return all.toMutableList().also { it[i] = all[i].substring(0, at) + (if (done) ' ' else 'x') + all[i].substring(at + 1) }.joinToString("\n")
                    }
                }
            }
            i++
        }
        return null
    }

    /** The opening fence of a code block (CommonMark: 3+ backticks or tildes; a backtick fence's info has none). */
    internal fun fenceOf(t: String): String? {
        val c = t.firstOrNull()?.takeIf { it == '`' || it == '~' } ?: return null
        val run = t.takeWhile { it == c }
        if (run.length < 3 || c == '`' && '`' in t.substring(run.length)) return null
        return run
    }

    /** Whether [line] closes the block [fence] opened: the same character, at least as many, nothing after. */
    internal fun closes(line: String, fence: String): Boolean {
        val t = line.trim()
        return t.length >= fence.length && t.all { it == fence[0] }
    }

    private fun cells(row: String): List<List<MdSpan>> =
        row.trim().removePrefix("|").removeSuffix("|").split('|').map { inline(it.trim()) }

    /** Inline Markdown to spans. Emphasis only toggles when its closing marker follows, so a lone "*" is text. */
    fun inline(s: String): List<MdSpan> {
        val out = mutableListOf<MdSpan>()
        val buf = StringBuilder()
        var bold = false
        var italic = false
        var strike = false
        fun emit(span: MdSpan? = null) {
            if (buf.isNotEmpty()) {
                out += MdSpan(buf.toString(), bold, italic, strike)
                buf.clear()
            }
            span?.let { out += it.copy(bold = bold || it.bold, italic = italic || it.italic, strike = strike || it.strike) }
        }
        var i = 0
        while (i < s.length) {
            val c = s[i]
            val rest = s.substring(i)
            when {
                c == '\\' && i + 1 < s.length && !s[i + 1].isLetterOrDigit() -> { buf.append(s[i + 1]); i += 2; continue }
                c == '`' -> {
                    val end = s.indexOf('`', i + 1)
                    if (end > i) { emit(MdSpan(s.substring(i + 1, end), code = true)); i = end + 1; continue }
                }
                rest.startsWith("![[") || rest.startsWith("[[") -> {
                    val open = if (c == '!') 3 else 2
                    val end = s.indexOf("]]", i + open)
                    if (end > 0) {
                        val inner = s.substring(i + open, end)
                        val target = inner.substringBefore('|').substringBefore('#').trim()
                        val label = inner.substringAfter('|', "").trim().ifEmpty { inner.substringBefore('|').trim() }
                        if (c == '!' && Vault.isImage(target)) {
                            // ![[shot.png|300]]: Obsidian's size, not a caption.
                            val alt = inner.substringAfter('|', "").trim().takeUnless { it.matches(Regex("""\d+(x\d+)?""")) }.orEmpty()
                            emit(MdSpan("🖼 " + alt.ifEmpty { target.substringAfterLast('/') }, link = MdTarget.Picture(target, alt, wiki = true)))
                        } else if (target.isNotEmpty() || label.isNotEmpty()) {
                            emit(MdSpan((if (c == '!') "📎 " else "") + label, link = if (target.isNotEmpty()) MdTarget.Note(target) else null))
                        }
                        i = end + 2
                        continue
                    }
                }
                c == '[' || (c == '!' && rest.startsWith("![")) -> {
                    val img = c == '!'
                    val textStart = i + if (img) 2 else 1
                    val close = s.indexOf("](", textStart)
                    // `(<a path with spaces>)`: the brackets hold the path, a ")" inside it included.
                    var open = close + 2
                    while (close >= 0 && open < s.length && s[open] == ' ') open++
                    val angle = close >= 0 && open < s.length && s[open] == '<'
                    val gt = if (angle) s.indexOf('>', open + 1) else -1
                    // the ")" that closes the link: parentheses inside it pair up (`(javascript:alert(3))`, `Foo_(bar)`)
                    val end = when {
                        close < 0 -> -1
                        gt > 0 -> s.indexOf(')', gt + 1)
                        else -> {
                            var depth = 0
                            var k = close + 2
                            while (k < s.length && s[k] != '\n' && !(s[k] == ')' && depth == 0)) {
                                if (s[k] == '(') depth++ else if (s[k] == ')') depth--
                                k++
                            }
                            if (k < s.length && s[k] == ')') k else -1
                        }
                    }
                    if (close >= 0 && end > close && '\n' !in s.substring(i, end)) {
                        val text = s.substring(textStart, close)
                        val href = if (gt > 0) s.substring(open + 1, gt).trim()
                        else s.substring(close + 2, end).trim().removePrefix("<").substringBefore('>').substringBefore(" \"").trim()
                        val link = target(href)
                        if (img && link is MdTarget.Note && Vault.isImage(link.target)) {
                            val alt = text.trim()
                            emit(MdSpan("🖼 " + alt.ifEmpty { link.target.substringAfterLast('/') }, link = MdTarget.Picture(link.target, alt)))
                        } else {
                            val label = (if (img) "🖼 " else "") + text.ifBlank { href }
                            emit(MdSpan(label, link = link))
                        }
                        i = end + 1
                        continue
                    }
                }
                rest.startsWith("**") || rest.startsWith("__") -> {
                    val m = rest.substring(0, 2)
                    if (bold || s.indexOf(m, i + 2) > i + 2) { emit(); bold = !bold; i += 2; continue }
                }
                rest.startsWith("~~") -> {
                    if (strike || s.indexOf("~~", i + 2) > i + 2) { emit(); strike = !strike; i += 2; continue }
                }
                (c == '*' || c == '_') -> {
                    val wordInside = c == '_' && i > 0 && s[i - 1].isLetterOrDigit() && i + 1 < s.length && s[i + 1].isLetterOrDigit()
                    if (!wordInside && (italic || s.indexOf(c, i + 1) > i + 1)) { emit(); italic = !italic; i++; continue }
                }
                c == '#' && (i == 0 || s[i - 1].isWhitespace() || s[i - 1] in "(,;") -> {
                    var j = i + 1
                    while (j < s.length && (s[j].isLetterOrDigit() || s[j] in "_/-")) j++
                    val name = s.substring(i + 1, j)
                    if (name.isNotEmpty() && !name.all { it.isDigit() } && (name[0].isLetterOrDigit() || name[0] == '_')) {
                        emit(MdSpan("#$name", link = MdTarget.Tag(name)))
                        i = j
                        continue
                    }
                }
                (rest.startsWith("https://") || rest.startsWith("http://")) && (i == 0 || !s[i - 1].isLetterOrDigit()) -> {
                    var j = i
                    while (j < s.length && !s[j].isWhitespace() && s[j] !in "<>\"") j++
                    while (j > i && s[j - 1] in ".,;:!?)") j--
                    val url = s.substring(i, j)
                    emit(MdSpan(url, link = MdTarget.Url(url)))
                    i = j
                    continue
                }
            }
            buf.append(c)
            i++
        }
        emit()
        return merge(out)
    }

    /** The link target of a Markdown link: web and mail links, or another note / file of the vault. */
    fun target(href: String): MdTarget? {
        val h = href.trim()
        val lower = h.lowercase()
        return when {
            lower.startsWith("https://") || lower.startsWith("http://") || lower.startsWith("mailto:") -> MdTarget.Url(h)
            ':' in h.substringBefore('/') || h.startsWith("#") || h.isEmpty() -> null // javascript:, data:, intent:… never
            else -> MdTarget.Note(decode(h.substringBefore('#')))
        }
    }

    private fun decode(s: String): String = runCatching { java.net.URLDecoder.decode(s.replace("+", "%2B"), "UTF-8") }.getOrDefault(s)

    private fun merge(spans: List<MdSpan>): List<MdSpan> {
        val out = mutableListOf<MdSpan>()
        for (s in spans) {
            if (s.text.isEmpty()) continue
            val last = out.lastOrNull()
            if (last != null && last.link == null && s.link == null && last.copy(text = "") == s.copy(text = "")) out[out.size - 1] = last.copy(text = last.text + s.text)
            else out += s
        }
        return out
    }

    /** Resolves a link target against a note's `links` (the PC resolved them): the vault path, or null. */
    fun resolve(target: String, links: List<VaultLink>): String? =
        links.firstOrNull { it.target == target }?.path?.takeIf { it.isNotBlank() }
            ?: links.firstOrNull { it.target.equals(target, ignoreCase = true) }?.path?.takeIf { it.isNotBlank() }
}
