// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable
import java.security.MessageDigest
import java.time.Instant
import java.time.LocalDateTime
import java.time.format.DateTimeFormatter

// Orbit Notes offline (docs/NOTES.md 4, last paragraph): the phone's own copy of the vault's notes, what a sync has
// to fetch, the queue of edits made offline, local search and bulk-import helpers. Pure logic: the app (notes/
// NotesVault.kt) does the files and the network.

/** One note of the phone's copy. */
@Serializable
data class VaultLocalNote(
    val path: String,
    /** The PC's hash of the version this copy is based on; "" = the note was made here and no PC has it yet. */
    val hash: String = "",
    /** The PC tree's mtime and size when it was fetched: what a sync compares. */
    val remoteMtime: Long = 0,
    val remoteSize: Long = 0,
    /** When it last changed (PC's time, or the edit made here). */
    val mtime: Long = 0,
    val title: String = "",
    val tags: List<String> = emptyList(),
) {
    val name: String get() = path.substringAfterLast('/')
    val parent: String get() = path.substringBeforeLast('/', "")
    val label: String get() = title.ifBlank { name.removeSuffix(".md") }
    fun entry(): VaultEntry = VaultEntry(path, "note", remoteSize, mtime, title, tags)
}

/** The index of the phone's copy: its notes, and the PC's folders and files (listed, fetched on demand). */
@Serializable
data class VaultIndex(
    val notes: List<VaultLocalNote> = emptyList(),
    val others: List<VaultEntry> = emptyList(),
    val syncedAt: Long = 0,
    val via: String = "",
    val viaName: String = "",
)

/** An edit made on the phone that a PC doesn't have yet. */
@Serializable
data class VaultEdit(
    /** Queue position: edits are sent in this order. */
    val id: Long,
    /** Grows when a later edit of the same note is folded into this one. */
    val rev: Int = 0,
    val path: String,
    val kind: String = WRITE,
    /** [WRITE]: the whole note. [APPEND]: the text to add. */
    val text: String,
    /** [WRITE]: the hash the edit started from ([Vault.IF_NEW] = a new note). */
    val baseHash: String = "",
    val at: Long = 0,
    /** Sent once without an answer: check the PC before sending an append again. */
    val tried: Boolean = false,
    /** A PC refused it for good (bad name, too big): kept, not retried by itself. */
    val error: String? = null,
) {
    companion object {
        const val WRITE = "write"
        const val APPEND = "append"
    }
}

data class VaultPlan(val fetch: List<VaultEntry>, val drop: List<String>)

/** What the Notes screen says about the copy. */
data class VaultStatus(
    val syncing: Boolean = false,
    val done: Int = 0,
    val total: Int = 0,
    val syncedAt: Long = 0,
    val viaName: String = "",
    /** The last try reached a PC; null = not tried yet. */
    val online: Boolean? = null,
    val pending: Int = 0,
    val failed: Int = 0,
    /** A PC answered but refused (no Files permission, old Orbit…). */
    val error: String? = null,
)

object VaultSync {
    /**
     * What a sync fetches and drops: notes of the PC's tree that are new or whose mtime / size changed since they
     * were fetched, and local notes the PC no longer has. Notes with an edit waiting ([pending]) are left alone:
     * sending the edit settles them (docs/NOTES.md 4).
     */
    fun plan(local: Collection<VaultLocalNote>, remote: List<VaultEntry>, pending: Set<String>): VaultPlan {
        val have = local.associateBy { it.path }
        val notes = remote.filter { it.isNote }
        val fetch = notes.filter { r ->
            if (r.path in pending) return@filter false
            val l = have[r.path] ?: return@filter true
            l.hash.isEmpty() || l.remoteMtime != r.mtime || l.remoteSize != r.size
        }
        val there = notes.mapTo(HashSet()) { it.path }
        val drop = local.filter { it.path !in there && it.path !in pending }.map { it.path }
        return VaultPlan(fetch, drop)
    }

    /**
     * Adds an edit to the queue. One entry per note: a later edit is folded into the waiting one, which keeps its
     * place and the hash it started from, so the PC still sees what the phone's text was based on.
     */
    fun enqueue(queue: List<VaultEdit>, path: String, kind: String, text: String, baseHash: String, now: Long): List<VaultEdit> {
        val i = queue.indexOfFirst { it.path == path }
        if (i < 0) return queue + VaultEdit((queue.maxOfOrNull { it.id } ?: 0L) + 1, 0, path, kind, text, if (kind == VaultEdit.WRITE) baseHash else "", now)
        val old = queue[i]
        val merged = when {
            kind == VaultEdit.WRITE && old.kind == VaultEdit.WRITE -> old.copy(text = text)
            // The new text already holds what was to be appended.
            kind == VaultEdit.WRITE -> old.copy(kind = VaultEdit.WRITE, text = text, baseHash = baseHash)
            old.kind == VaultEdit.WRITE -> old.copy(text = appended(old.text, text))
            else -> old.copy(text = old.text.trimEnd('\n') + "\n" + text)
        }
        return queue.toMutableList().also { it[i] = merged.copy(rev = old.rev + 1, at = now, tried = false, error = null) }
    }

    /** The edits to send now, oldest first; the ones a PC refused for good wait for the user. */
    fun sendOrder(queue: List<VaultEdit>): List<VaultEdit> = queue.filter { it.error == null }.sortedBy { it.id }

    /**
     * The queue after [sent] reached a PC whose note now has [newHash]: gone, unless the note was edited again
     * meanwhile; then the newer text stays, based on what the PC has now.
     */
    fun settled(queue: List<VaultEdit>, sent: VaultEdit, newHash: String): List<VaultEdit> = queue.mapNotNull { e ->
        when {
            e.id != sent.id -> e
            e.rev == sent.rev -> null
            e.kind == VaultEdit.WRITE -> e.copy(baseHash = newHash)
            else -> e
        }
    }

    /** A note's text with [text] added the way the PC's append does it. */
    fun appended(content: String, text: String): String {
        var c = content
        if (c.isNotEmpty() && !c.endsWith("\n")) c += "\n"
        if (c.isNotEmpty() && text.isNotBlank() && !c.endsWith("\n\n") && text.trimStart(' ').startsWith("#")) c += "\n"
        c += text
        return if (c.endsWith("\n")) c else c + "\n"
    }

    private val conflictTime = DateTimeFormatter.ofPattern("yyyy-MM-dd HHmm")

    /**
     * Where the phone's version goes when the PC's changed meanwhile: `dir/name (conflict 2026-11-14 1530 Pixel).md`,
     * the PCs' own naming. [n] > 1 adds a number when that name is taken too.
     */
    fun conflictPath(path: String, at: LocalDateTime, who: String, n: Int = 1): String {
        val dir = path.substringBeforeLast('/', "")
        val name = path.substringAfterLast('/')
        val dot = name.lastIndexOf('.')
        val stem = if (dot > 0) name.substring(0, dot) else name
        val ext = if (dot > 0) name.substring(dot) else ""
        val device = safeName(who).take(30).trim().ifEmpty { "phone" }
        // The PC refuses names over 120 bytes: the stem gives way, never the conflict mark.
        val mark = " (conflict ${at.format(conflictTime)} $device${if (n > 1) " $n" else ""})"
        var keep = stem
        while (keep.isNotEmpty() && (keep + mark + ext).toByteArray().size > MAX_SEGMENT) keep = keep.dropLast(1)
        val file = keep.trimEnd(' ', '.').ifEmpty { "Note" } + mark + ext
        return if (dir.isEmpty()) file else "$dir/$file"
    }

    /** A name the vault stores: no path or Windows-unsafe characters, no leading / trailing dots and spaces. */
    fun safeName(s: String): String = s.map { ch -> if (ch < ' ' || ch == '\u007f' || ch in "<>:\"/\\|?*#^[]") ' ' else ch }
        .joinToString("").split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ").trim(' ', '.')

    /** The path of a new note called [name] in [folder]; null when nothing usable is left of the name. */
    fun newNotePath(folder: String, name: String): String? {
        val stem = safeName(name.trim().removeSuffix(".md")).take(100).trim(' ', '.')
        if (stem.isEmpty()) return null
        return (if (folder.isEmpty()) "" else "$folder/") + "$stem.md"
    }

    fun sha256(bytes: ByteArray): String =
        MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { "%02x".format(it) }

    fun sha256(text: String): String = sha256(text.toByteArray(Charsets.UTF_8))

    /** "Synced · 2 min ago via Desktop", "Offline — 3 edits waiting", "Syncing 12 of 80…". */
    fun statusText(s: VaultStatus, now: Instant = Instant.now()): String {
        val edits = when (s.pending) {
            0 -> null
            1 -> "1 edit waiting"
            else -> "${s.pending} edits waiting"
        }
        val ago = if (s.syncedAt > 0) Format.relativeTime(Instant.ofEpochMilli(s.syncedAt), now) else null
        return when {
            s.syncing -> if (s.total > 0) "Syncing ${s.done.coerceAtMost(s.total)} of ${s.total}…" else "Syncing…"
            s.error != null -> s.error
            s.online == false -> when {
                edits != null -> "Offline — $edits"
                ago != null -> "Offline · synced $ago"
                else -> "Offline — no PC reachable yet"
            }
            s.failed > 0 -> if (s.failed == 1) "1 edit couldn't be sent" else "${s.failed} edits couldn't be sent"
            edits != null -> edits
            ago != null -> "Synced · $ago" + if (s.viaName.isNotBlank()) " via ${s.viaName}" else ""
            else -> "Not synced yet"
        }
    }

    /** The PCs to try, best first: the one asked for, then the ones seen online (the one that worked last first), then the rest. */
    fun pcOrder(paired: List<String>, lastGood: String?, online: Set<String>, preferred: String? = null): List<String> =
        paired.distinct().sortedWith(compareBy({ it != preferred }, { it !in online }, { it != lastGood }))

    private const val MAX_SEGMENT = 120
}

// ---- what a note says about itself, read on the phone (the PC's answer replaces it at the next sync) ----------

object VaultLocal {
    private val h1 = Regex("""^#\s+(.+?)\s*#*\s*$""")
    private val inlineTag = Regex("""(?:^|[\s(,;])#([\p{L}\p{N}_][\p{L}\p{N}_/-]*)""")
    private val wiki = Regex("""!?\[\[([^\]\n]+)]]""")
    private val mdLink = Regex("""\[[^\]\n]*]\(([^)\n]+)\)""")

    /** Front matter as written: key → value lines (a list's items as "- a" lines joined with ", "). */
    fun props(content: String): List<Pair<String, String>> {
        val c = content.removePrefix("\uFEFF")
        if (!c.startsWith("---\n") && !c.startsWith("---\r\n")) return emptyList()
        val out = mutableListOf<Pair<String, String>>()
        for (raw in c.lineSequence().drop(1)) {
            val line = raw.trimEnd('\r')
            if (line == "---" || line == "...") return out
            val t = line.trim()
            if (t.isEmpty() || t.startsWith("#")) continue
            if (t.startsWith("- ") && line.first().let { it == ' ' || it == '-' } && out.isNotEmpty()) {
                val (k, v) = out.last()
                out[out.size - 1] = k to listOf(v, unquote(t.removePrefix("- "))).filter { it.isNotEmpty() }.joinToString(", ")
                continue
            }
            val colon = line.indexOf(':')
            if (colon <= 0 || line.first().isWhitespace()) continue
            out += line.substring(0, colon).trim() to unquote(line.substring(colon + 1).trim().removeSurrounding("[", "]"))
        }
        return emptyList() // never closed: not front matter
    }

    private fun unquote(s: String): String =
        s.split(',').joinToString(", ") { it.trim().removeSurrounding("\"").removeSurrounding("'") }.trim().let { if (it == ",") "" else it }

    /** Front matter `title`, else the first `# heading`, else the file name (the PC's rule). */
    fun title(path: String, content: String): String {
        props(content).firstOrNull { it.first == "title" }?.second?.takeIf { it.isNotBlank() }?.let { return it }
        for (line in Markdown.body(content).lineSequence()) {
            val t = line.trim()
            if (t.startsWith("```") || t.startsWith("~~~")) break
            h1.find(t)?.let { return it.groupValues[1] }
        }
        return path.substringAfterLast('/').removeSuffix(".md")
    }

    /** `tags` of the front matter and `#tags` of the text (not in code). */
    fun tags(content: String): List<String> {
        val out = LinkedHashSet<String>()
        props(content).firstOrNull { it.first == "tags" || it.first == "tag" }?.second
            ?.split(',', ' ')?.map { it.trim().removePrefix("#") }?.filterTo(out) { it.isNotEmpty() }
        var fence: String? = null
        for (line in Markdown.body(content).lineSequence()) {
            val t = line.trim()
            if (fence != null) {
                if (Markdown.closes(line, fence)) fence = null
                continue
            }
            fence = Markdown.fenceOf(t)
            if (fence != null) continue
            for (m in inlineTag.findAll(line.replace(Regex("`[^`]*`"), ""))) {
                val name = m.groupValues[1].trimEnd('/', '-')
                if (name.isNotEmpty() && !name.all { it.isDigit() }) out += name
            }
        }
        return out.toList()
    }

    /**
     * The link targets a note names: the `[[links]]` in its properties first (a text or a list's items), then those of
     * its text: `[[Note]]`, `[[Folder/Note|label]]`, `![[image.png]]`, `[text](Note.md)`.
     */
    fun linkTargets(content: String): List<String> {
        val out = LinkedHashSet<String>()
        val body = Markdown.body(content)
        fun add(text: String) { wiki.findAll(text).mapTo(out) { it.groupValues[1].substringBefore('|').substringBefore('#').trim() } }
        if (body.length < content.length) for (v in Crm.props(content).values) when (v) {
            is CrmValue.Text -> add(v.value)
            is CrmValue.Items -> v.values.forEach { if (it is CrmValue.Text) add(it.value) }
            else -> {}
        }
        add(body)
        mdLink.findAll(body).forEach { m -> (Markdown.target(m.groupValues[1].substringBefore(" \"")) as? MdTarget.Note)?.let { out += it.target } }
        return out.filter { it.isNotEmpty() }
    }
}

/**
 * Resolves link targets against the vault's paths as the PC does: next to the linking note, from the vault's root, then
 * the shortest path that ends in the target; each as written first, then with `.md`. Any case.
 */
class VaultLinks(paths: Collection<String>) {
    private val byPath = paths.associateBy { it.lowercase() }
    private val byName: Map<String, List<String>> = paths.groupBy { it.substringAfterLast('/').lowercase() }
        .mapValues { (_, v) -> v.sortedWith(compareBy({ it.length }, { it })) }

    fun resolve(target: String, from: String = ""): String? {
        var t = target.replace('\\', '/').trim()
        val near = t == "." || t == ".." || t.startsWith("./") || t.startsWith("../") // only ever next to the note
        t = t.trim('/')
        if (t.isEmpty()) return null
        val tries = listOf(t, "$t.md")
        val dir = from.substringBeforeLast('/', "")
        for (c in tries) {
            Vault.normalize("$dir/$c")?.let { byPath[it.lowercase()] }?.let { return it }
            if (!near) byPath[c.lowercase()]?.let { return it }
        }
        if (near) return null
        for (c in tries) {
            val end = "/" + c.lowercase()
            byName[end.substringAfterLast('/')]?.firstOrNull { "/$it".lowercase().endsWith(end) }?.let { return it }
        }
        return null
    }

    /**
     * The vault path of a picture written in the note [from]: the first of Vault.candidates the vault has (in its own
     * spelling), an `![[embed]]` by name too; else the first to try (the copy's list may be behind). Null: it points
     * out of the vault.
     */
    fun picture(p: MdTarget.Picture, from: String): String? {
        val tries = Vault.candidates(from, p.target)
        tries.firstNotNullOfOrNull { byPath[it.lowercase()] }?.let { return it }
        if (p.wiki) resolve(p.target, from)?.let { return it }
        return tries.firstOrNull()
    }

    /** The notes of [docs] (path → text) that link to [path]. */
    fun backlinks(path: String, docs: Map<String, String>): List<String> =
        docs.filter { (p, text) -> p != path && VaultLocal.linkTargets(text).any { resolve(it, p) == path } }.keys.sorted()
}

// ---- search on the phone ---------------------------------------------------------------------------------

/** A parsed search: the PC's syntax (docs/NOTES.md 3) — words (prefix), "phrase", -word, tag:x / #x, in:folder. */
data class VaultQuery(
    val words: List<String> = emptyList(),
    val phrases: List<String> = emptyList(),
    val not: List<String> = emptyList(),
    val tags: List<String> = emptyList(),
    val folders: List<String> = emptyList(),
) {
    /** What to highlight in a result or an opened note. */
    val terms: List<String> get() = (phrases + words).distinct()
    val isEmpty: Boolean get() = words.isEmpty() && phrases.isEmpty() && tags.isEmpty() && folders.isEmpty()
}

data class VaultLocalHit(
    val path: String,
    val kind: String,
    val title: String,
    val snippet: String,
    /** The matches inside [snippet] and [title]. */
    val snippetMatches: List<IntRange>,
    val titleMatches: List<IntRange>,
    val tags: List<String>,
    val mtime: Long,
    val score: Double,
)

object VaultSearch {
    class Doc(val path: String, val kind: String, val title: String, val tags: List<String>, val mtime: Long, val text: String)

    private val token = Regex(""""([^"]*)"|(\S+)""")

    fun parse(q: String): VaultQuery {
        val words = mutableListOf<String>()
        val phrases = mutableListOf<String>()
        val not = mutableListOf<String>()
        val tags = mutableListOf<String>()
        val folders = mutableListOf<String>()
        for (m in token.findAll(q)) {
            val phrase = m.groups[1]?.value
            if (phrase != null) { if (phrase.isNotBlank()) phrases += phrase.trim().lowercase(); continue }
            val w = m.groupValues[2]
            val l = w.lowercase()
            when {
                l.startsWith("tag:") -> l.removePrefix("tag:").removePrefix("#").trim('/').takeIf { it.isNotEmpty() }?.let { tags += it }
                l.startsWith("#") && l.length > 1 -> tags += l.removePrefix("#").trim('/')
                l.startsWith("in:") || l.startsWith("path:") -> l.substringAfter(':').trim('/').takeIf { it.isNotEmpty() }?.let { folders += it }
                l.startsWith("-") && l.length > 1 -> not += l.removePrefix("-")
                else -> l.trim('"').takeIf { it.isNotEmpty() }?.let { words += it }
            }
        }
        return VaultQuery(words, phrases, not, tags.filter { it.isNotEmpty() }, folders)
    }

    /** Ranked matches: every part of the query must match; title and tag matches rank above text, newer above older. */
    fun search(docs: Iterable<Doc>, query: VaultQuery, limit: Int = 50): List<VaultLocalHit> {
        if (query.isEmpty) return emptyList()
        val hits = mutableListOf<VaultLocalHit>()
        for (d in docs) {
            val path = d.path.lowercase()
            val parent = "/" + path.substringBeforeLast('/', "") + "/"
            if (query.folders.any { f -> "/$f/" !in parent }) continue
            val dtags = d.tags.map { it.lowercase() }
            if (query.tags.any { t -> dtags.none { it == t || it.startsWith("$t/") } }) continue
            val name = d.path.substringAfterLast('/')
            if (query.not.any { n -> wordAt(d.text, n, 0) >= 0 || wordAt(d.title, n, 0) >= 0 }) continue
            var score = 0.0
            var ok = true
            for (w in query.words) {
                val inTitle = wordAt(d.title, w, 0) >= 0 || wordAt(name, w, 0) >= 0
                val n = count(d.text, w, word = true)
                if (!inTitle && n == 0 && dtags.none { it.startsWith(w) }) { ok = false; break }
                score += (if (inTitle) 10.0 else 0.0) + minOf(n, 8) + if (d.title.equals(w, ignoreCase = true)) 10.0 else 0.0
            }
            if (!ok) continue
            for (p in query.phrases) {
                val inTitle = d.title.contains(p, ignoreCase = true)
                val n = count(d.text, p, word = false)
                if (!inTitle && n == 0) { ok = false; break }
                score += (if (inTitle) 12.0 else 0.0) + minOf(n, 8) * 2
            }
            if (!ok) continue
            val terms = query.terms
            val (snippet, ranges) = snippet(d.text, terms)
            hits += VaultLocalHit(d.path, d.kind, d.title.ifBlank { name }, snippet, ranges, matches(d.title.ifBlank { name }, terms), d.tags, d.mtime, score)
        }
        return hits.sortedWith(compareByDescending<VaultLocalHit> { it.score }.thenByDescending { it.mtime }.thenBy { it.path }).take(limit)
    }

    /** Where [terms] occur in [text] (words at a word start, as the search matches them), merged and in order. */
    fun matches(text: String, terms: List<String>, max: Int = 200): List<IntRange> {
        val found = mutableListOf<IntRange>()
        for (t in terms) {
            if (t.isEmpty()) continue
            val word = ' ' !in t
            var i = 0
            while (found.size < max) {
                val at = if (word) wordAt(text, t, i) else text.indexOf(t, i, ignoreCase = true)
                if (at < 0) break
                found += at until at + t.length
                i = at + t.length
            }
        }
        found.sortBy { it.first }
        val out = mutableListOf<IntRange>()
        for (r in found) {
            val last = out.lastOrNull()
            if (last != null && r.first <= last.last + 1) out[out.size - 1] = last.first..maxOf(last.last, r.last) else out += r
        }
        return out
    }

    /** About [width] characters around the first match, on one line, with the matches inside it. */
    fun snippet(text: String, terms: List<String>, width: Int = 140): Pair<String, List<IntRange>> {
        val body = Markdown.body(text)
        val first = matches(body, terms, max = 1).firstOrNull()?.first
        var start = if (first == null) 0 else (first - width / 3).coerceAtLeast(0)
        if (start > 0) { val sp = body.indexOf(' ', start); if (sp in start until (first ?: 0)) start = sp + 1 }
        if (first == null) while (start < body.length && (body[start].isWhitespace() || body[start] == '#')) start++
        var end = (start + width).coerceAtMost(body.length)
        if (end < body.length) { val sp = body.lastIndexOf(' ', end); if (sp > start + width / 2) end = sp }
        // One line: every whitespace character becomes one space, so positions stay where they are.
        val flat = buildString {
            if (start > 0 && first != null) append('…')
            for (i in start until end) append(if (body[i].isWhitespace()) ' ' else body[i])
            if (end < body.length) append('…')
        }
        return flat to matches(flat, terms)
    }

    /** The first place at or after [from] where [term] starts a word of [text], ignoring case; -1 = none. */
    fun wordAt(text: String, term: String, from: Int): Int {
        var i = from
        while (true) {
            val at = text.indexOf(term, i, ignoreCase = true)
            if (at < 0) return -1
            if (at == 0 || !text[at - 1].isLetterOrDigit() || !term[0].isLetterOrDigit()) return at
            i = at + 1
        }
    }

    private fun count(text: String, term: String, word: Boolean): Int {
        var n = 0
        var i = 0
        while (n < 50) {
            val at = if (word) wordAt(text, term, i) else text.indexOf(term, i, ignoreCase = true)
            if (at < 0) break
            n++
            i = at + term.length
        }
        return n
    }
}

// ---- bulk import ------------------------------------------------------------------------------------------

object VaultImport {
    /** One file found by [walk]: where it goes (relative, folders kept) and what it is. */
    data class Found<T>(val path: String, val node: T)

    private const val MAX_DEPTH = 24

    /**
     * Every file under [root] with its path relative to the picked folder, the folder's own name first
     * (`Trip/day 1.md`, `Trip/photos/a.jpg`): what `X-Orbit-Name` takes. Hidden names (`.obsidian`, `.git`,
     * `.DS_Store`) and `__MACOSX` are skipped, like the PC does. At most [max] files.
     */
    fun <T> walk(root: T, rootName: String, isDir: (T) -> Boolean, name: (T) -> String, children: (T) -> List<T>, max: Int = 5000): List<Found<T>> {
        val out = mutableListOf<Found<T>>()
        fun visit(node: T, prefix: String, depth: Int) {
            if (depth > MAX_DEPTH) return
            for (child in children(node).sortedBy { name(it).lowercase() }) {
                if (out.size >= max) return
                val seg = segment(name(child)) ?: continue
                val p = if (prefix.isEmpty()) seg else "$prefix/$seg"
                if (isDir(child)) visit(child, p, depth + 1) else out += Found(p, child)
            }
        }
        visit(root, segment(rootName) ?: "", 0)
        return out
    }

    /** One path segment of an import, or null when it is skipped (hidden, empty). */
    fun segment(name: String): String? {
        val s = name.replace('/', ' ').replace('\\', ' ').trim()
        return s.takeIf { it.isNotEmpty() && !it.startsWith(".") && it != "__MACOSX" }
    }

    private val zipMimes = setOf("application/zip", "application/x-zip-compressed", "application/x-zip", "multipart/x-zip")

    /**
     * A .zip to unpack as notes (a Notion or Obsidian export): named `.zip`, or of a zip type without another
     * extension — and, when its first bytes are known ([head]), really a zip. Office files, APKs and EPUBs are zip
     * inside but keep their own extension: they stay files.
     */
    fun isZip(name: String, mime: String? = null, head: ByteArray? = null): Boolean {
        val ext = name.substringAfterLast('.', "").lowercase()
        val named = ext == "zip" || (ext.isEmpty() && mime?.lowercase() in zipMimes)
        if (!named) return false
        if (head == null) return true
        return head.size >= 4 && head[0] == 'P'.code.toByte() && head[1] == 'K'.code.toByte() &&
            ((head[2].toInt() == 3 && head[3].toInt() == 4) || (head[2].toInt() == 5 && head[3].toInt() == 6))
    }

    /** "Imported 12 notes and files into Imported/2026-11-14 1530 · 2 skipped". */
    fun resultText(r: VaultImportResult): String {
        val what = if (r.imported == 1) "1 file" else "${r.imported} files"
        return "Imported $what into ${r.folder}" + if (r.skipped.isNotEmpty()) " · ${r.skipped.size} skipped" else ""
    }
}

@Serializable data class VaultSkipped(val path: String = "", val reason: String = "")

@Serializable
data class VaultImportResult(val folder: String = "", val imported: Int = 0, val skipped: List<VaultSkipped> = emptyList())
