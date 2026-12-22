// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.ZoneId
import java.time.format.TextStyle
import java.util.Locale

// Meetings on the phone (MEET; docs/PROTOCOL.md 49.9): the meetings a PC recorded, read-only, from the vault this phone
// already reads for Notes. Nothing here asks a PC or adds to the protocol: a meeting is what its files say.
//
//   Meetings/2026-12-09 — Pricing review.md     the notes: a row of the Meetings database (date, with, summary)
//   Meetings/2026-12-09 — Pricing review/       transcript.md, audio-me.wav, audio-them.wav, shots/0001.jpg…
//   Meetings/2026-12-09 14-05 Zoom call/        a meeting without notes yet (its first name), or notes.md inside
//
// The marker (.orbit-meeting) and the sound being written are hidden names, which the vault never lists, so a phone
// can't see a running pass: a meeting without notes whose files changed lately "is being written", else has none yet.
// The iPhone has the same rules (ios/Orbit/Core/Meetings.swift); MeetingsTest and MeetingsTests keep them alike.

object Meetings {
    const val FOLDER = "Meetings"
    const val TRANSCRIPT = "transcript.md"
    const val NOTES = "notes.md"
    const val SHOTS = "shots"
    val SOUNDS = listOf("audio-me.wav", "audio-them.wav")
    /** A meeting without notes whose files changed less than this ago may still be getting them. */
    const val WRITING_MS = 3 * 60 * 60 * 1000L
    /** The platforms of the PCs that record meetings (the `meetings` feature's computers: Windows and Mac). */
    private val RECORDING_OS = setOf("windows", "darwin", "macos", "mac")

    enum class State { NOTES, WRITING, NO_NOTES }

    /** What a row's properties say: `date` (`2026-12-09` or `2026-12-09T10:30`), `with` (a list), `summary`. */
    data class Props(val date: String? = null, val with: List<String> = emptyList(), val summary: String = "")

    data class Meeting(
        /** Its key, and what a link into the screen names: the folder's path, else the row's. */
        val id: String,
        val title: String,
        /** The notes' vault path (the row, or the folder's notes.md); null = none yet. */
        val notes: String?,
        val folder: String?,
        val transcript: String?,
        /** The screenshots (shots/…), in order. */
        val pictures: List<String>,
        /** The recording's sound files still kept. */
        val sounds: List<String>,
        val start: LocalDateTime?,
        val with: List<String>,
        val summary: String,
        val state: State,
        /** When its files last changed (ms). */
        val mtime: Long,
    ) {
        val day: LocalDate? get() = start?.toLocalDate()
    }

    /** A row's front matter as VaultLocal.props reads it (a list's items joined with ", "). */
    fun props(pairs: List<Pair<String, String>>): Props {
        fun v(k: String) = pairs.firstOrNull { it.first.equals(k, ignoreCase = true) }?.second?.trim().orEmpty()
        return Props(
            date = v("date").ifEmpty { v("meeting") }.ifEmpty { null },
            with = v("with").split(',').map { it.trim() }.filter { it.isNotEmpty() },
            summary = v("summary"),
        )
    }

    /** `2026-12-09`, `2026-12-09T10:30`, `2026-12-09 10:30:00`; null otherwise. */
    fun parseDate(s: String?): LocalDateTime? {
        val t = s?.trim()?.removeSurrounding("\"")?.takeIf { it.length >= 10 } ?: return null
        val day = runCatching { LocalDate.parse(t.substring(0, 10)) }.getOrNull() ?: return null
        val time = Regex("""^[T ](\d{1,2}):(\d{2})""").find(t.substring(10))
        return if (time == null) day.atStartOfDay()
        else runCatching { day.atTime(time.groupValues[1].toInt(), time.groupValues[2].toInt()) }.getOrNull() ?: day.atStartOfDay()
    }

    private val folderName = Regex("""^(\d{4}-\d{2}-\d{2})(?: (\d{2})-(\d{2}))?(?: — | )?(.*)$""")
    private val rowTime = Regex("""^(.*) (\d{2})-(\d{2})$""")

    /** A name's date, time and title: "2026-12-09 14-05 Zoom call", "2026-12-09 — Pricing review", "… — Meeting 14-05". */
    fun parseName(name: String): Pair<LocalDateTime?, String> {
        val m = folderName.find(name) ?: return null to name
        val day = runCatching { LocalDate.parse(m.groupValues[1]) }.getOrNull() ?: return null to name
        var title = m.groupValues[4].trim()
        var at = if (m.groupValues[2].isNotEmpty()) runCatching { day.atTime(m.groupValues[2].toInt(), m.groupValues[3].toInt()) }.getOrNull() else null
        if (at == null) {
            // Orbit's names without Claude's title end in the time: "Zoom call 14-05", "Meeting 14-05".
            rowTime.find(title)?.let { t ->
                runCatching { day.atTime(t.groupValues[2].toInt(), t.groupValues[3].toInt()) }.getOrNull()?.let { at = it; title = t.groupValues[1] }
            }
        }
        return (at ?: day.atStartOfDay()) to title.ifEmpty { name }
    }

    private fun isPicture(path: String) = path.substringAfterLast('.', "").lowercase() in setOf("jpg", "jpeg", "png", "webp", "gif")

    /**
     * Every meeting in [entries] (the vault's tree: notes, files, folders), newest first. [props]: the rows' front
     * matter by path (what isn't there counts as none). [now] decides "being written"; [zone] turns times into days.
     */
    fun list(entries: List<VaultEntry>, props: Map<String, Props>, now: Long, zone: ZoneId = ZoneId.systemDefault()): List<Meeting> {
        val prefix = "$FOLDER/"
        val inside = entries.filter { it.path.startsWith(prefix) }
        if (inside.isEmpty()) return emptyList()
        val byPath = inside.associateBy { it.path }
        // A meeting's folder, from its entry or from the paths under it (a tree may list files without their folder).
        val folders = LinkedHashMap<String, Long>()
        for (e in inside) {
            val rest = e.path.removePrefix(prefix)
            val top = rest.substringBefore('/')
            if (top.startsWith(".") || top.startsWith("_")) continue
            if (e.isFolder && '/' !in rest || '/' in rest) folders[top] = maxOf(folders[top] ?: 0L, e.mtime)
        }
        val under = inside.groupBy { it.path.removePrefix(prefix).substringBefore('/') }
        fun meeting(row: VaultEntry?, name: String?): Meeting {
            val folder = name?.let { prefix + it }
            val files = name?.let { n -> under[n].orEmpty().filter { it.path.startsWith("$prefix$n/") } }.orEmpty()
            val notes = row?.path ?: folder?.let { "$it/$NOTES" }?.takeIf { byPath[it]?.isNote == true }
            val p = notes?.let { props[it] } ?: Props()
            val (named, nameTitle) = parseName(name ?: row!!.name.removeSuffix(".md"))
            val start = parseDate(p.date) ?: named
            val noteTitle = notes?.let { byPath[it] }?.title?.trim().orEmpty()
            // A row's title is its own; notes.md's only when it says something (an early build's "Meeting, 8 December…").
            val title = when {
                row != null -> noteTitle.takeIf { it.isNotEmpty() && it != row.name.removeSuffix(".md") }?.let { stripDate(it) } ?: nameTitle
                noteTitle.isNotEmpty() && !noteTitle.equals("notes", true) && !Regex("""^.+, \d{1,2} \p{L}+ \d{4} \d{1,2}:\d{2}$""").matches(noteTitle) -> noteTitle
                else -> nameTitle
            }
            val mtime = (files.map { it.mtime } + listOfNotNull(row?.mtime, name?.let { folders[it] })).maxOrNull() ?: 0L
            val state = when {
                notes != null -> State.NOTES
                now - mtime in 0 until WRITING_MS -> State.WRITING
                else -> State.NO_NOTES
            }
            return Meeting(
                id = folder ?: row!!.path,
                title = title,
                notes = notes,
                folder = folder,
                transcript = folder?.let { "$it/$TRANSCRIPT" }?.takeIf { byPath[it] != null },
                pictures = files.filter { !it.isFolder && it.path.startsWith("$folder/$SHOTS/") && isPicture(it.path) }.map { it.path }.sorted(),
                sounds = SOUNDS.mapNotNull { s -> folder?.let { "$it/$s" }?.takeIf { byPath[it] != null } },
                start = start ?: mtime.takeIf { it > 0 }?.let { LocalDateTime.ofInstant(Instant.ofEpochMilli(it), zone) },
                with = p.with,
                summary = p.summary,
                state = state,
                mtime = mtime,
            )
        }
        val out = mutableListOf<Meeting>()
        val taken = HashSet<String>()
        for (row in inside.filter { it.isNote && it.parent == FOLDER && !it.name.startsWith("_") }) {
            val name = row.name.removeSuffix(".md").takeIf { it in folders }
            name?.let { taken += it }
            out += meeting(row, name)
        }
        for (name in folders.keys) if (name !in taken) out += meeting(null, name)
        return out.sortedWith(compareByDescending<Meeting> { it.start }.thenByDescending { it.mtime }.thenBy { it.title.lowercase() })
    }

    private fun stripDate(t: String): String = parseName(t).let { (at, rest) -> if (at != null) rest else t }

    /** The meetings matching every word of [query] in their title, who they were with or their summary. */
    fun search(list: List<Meeting>, query: String): List<Meeting> {
        val words = query.lowercase().split(Regex("\\s+")).filter { it.isNotEmpty() }
        if (words.isEmpty()) return list
        return list.filter { m ->
            val hay = (listOf(m.title, m.summary) + m.with).joinToString(" ").lowercase()
            words.all { it in hay }
        }
    }

    /** The list by day, newest first: "Today", "Yesterday", then "Monday, 7 December" (with the year when it isn't this one). */
    fun byDay(list: List<Meeting>, today: LocalDate): List<Pair<String, List<Meeting>>> =
        list.groupBy { it.day }.entries.map { (d, ms) -> dayLabel(d, today) to ms }

    fun dayLabel(d: LocalDate?, today: LocalDate): String = when {
        d == null -> "Undated"
        d == today -> "Today"
        d == today.minusDays(1) -> "Yesterday"
        d.year == today.year -> "${d.dayOfWeek.getDisplayName(TextStyle.FULL, Locale.ENGLISH)}, ${d.dayOfMonth} ${d.month.getDisplayName(TextStyle.FULL, Locale.ENGLISH)}"
        else -> "${d.dayOfMonth} ${d.month.getDisplayName(TextStyle.FULL, Locale.ENGLISH)} ${d.year}"
    }

    /** What a row says under its title when there are no notes: from the files, never a live progress. */
    fun stateText(s: State): String? = when (s) {
        State.NOTES -> null
        State.WRITING -> "Notes are being written"
        State.NO_NOTES -> "No notes yet"
    }

    /** The first line of a summary, for a row. */
    fun firstLine(summary: String): String = summary.lineSequence().map { it.trim() }.firstOrNull { it.isNotEmpty() }.orEmpty()

    /** Whether [entries] hold a meeting at all (cheap: Home asks it). */
    fun any(entries: List<VaultEntry>): Boolean = entries.any { e ->
        e.path.startsWith("$FOLDER/") && e.path.removePrefix("$FOLDER/").let { r -> !r.startsWith(".") && !r.startsWith("_") && (e.isFolder || (e.isNote && '/' !in r)) }
    }

    /** A paired PC that records meetings (Windows or a Mac running Orbit). */
    fun records(devices: List<Device>): Boolean = devices.any { it.agent && recordsOn(it.os) }

    /** Whether a PC of this platform records meetings (and so processes a phone's recordings, [PhoneMeetings]). */
    fun recordsOn(os: String?): Boolean = os?.lowercase() in RECORDING_OS

    /**
     * Whether Home offers Meetings: the Meetings switch on this phone, Orbit Notes on (the meetings are notes), and
     * something to show (a meeting in the vault, or a paired PC that records them). Off means gone: no entry anywhere.
     */
    fun offered(meetingsOn: Boolean, notesOn: Boolean, hasMeetings: Boolean, pcRecords: Boolean): Boolean =
        meetingsOn && notesOn && (hasMeetings || pcRecords)

    /** Whether the screen may open (a link, a route kept from before): with either switch off it lands on Home. */
    fun canOpen(meetingsOn: Boolean, notesOn: Boolean): Boolean = meetingsOn && notesOn
}
