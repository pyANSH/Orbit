// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.routine

import java.time.LocalDateTime

/**
 * One counter of the activity log: how often the app [key] was opened in hour [hour] (0–23) of day [day] (days
 * since 1970, local), while the phone was [moving] or not, with [headphones] or not, and [away] from home (off every
 * marked Wi-Fi) or not. No minutes, no places.
 */
data class Cell(val day: Long, val hour: Int, val key: String, val moving: Boolean = false, val headphones: Boolean = false, val away: Boolean = false)

/**
 * What Routines learn from: counts of app opens per hour of the last [Activity.KEEP_DAYS] days ([cells]), and when the
 * log began ([began], local minutes since 1970; 0 while it is empty), which tells imported app use apart from what the
 * launcher already counted.
 */
data class ActivityLog(val cells: Map<Cell, Int> = emptyMap(), val began: Long = 0)

/** "Not now" for [moment] at [at] (local minutes since 1970). */
data class NotNow(val moment: Moment, val at: Long)

/**
 * What "Not now" left behind: each press ([notNows], the last [Activity.KEEP_DAYS] days), when an app was last opened
 * from a moment's row per hour of the day ([rowOpens]), and until when a moment is hidden ([snoozed], local minutes).
 */
data class Quiet(
    val notNows: List<NotNow> = emptyList(),
    val rowOpens: Map<Moment, Map<Int, Long>> = emptyMap(),
    val snoozed: Map<Moment, Long> = emptyMap(),
)

/** Local minutes since 1970: the clock Routines keep their memory in. */
fun localMinutes(t: LocalDateTime): Long = t.toLocalDate().toEpochDay() * 1440 + t.hour * 60 + t.minute

/**
 * The activity log's rules, without Android. Anything older than [KEEP_DAYS] days is dropped on every write and
 * ignored on every read, the log holds at most [MAX_CELLS] counters (the oldest days go first) and [MAX_KEYS] apps.
 */
object Activity {
    const val KEEP_DAYS = 60
    const val MAX_CELLS = 6000
    const val MAX_KEYS = 400
    const val MAX_COUNT = 999
    const val MAX_NOT_NOWS = 300

    /** The first day still kept on [today]: today and the 59 before it. */
    fun firstDay(today: Long): Long = today - (KEEP_DAYS - 1)

    /** [log] as of [today]: nothing older than [KEEP_DAYS] days, nothing from more than a day ahead (a clock set back). */
    fun recent(log: ActivityLog, today: Long): ActivityLog {
        val from = firstDay(today)
        if (log.cells.keys.all { it.day in from..today + 1 }) return log
        return log.copy(cells = log.cells.filterKeys { it.day in from..today + 1 })
    }

    /** [log] after [key] was opened [times] times at [at]. */
    fun record(log: ActivityLog, key: String, at: LocalDateTime, moving: Boolean, headphones: Boolean, times: Int = 1, away: Boolean = false): ActivityLog {
        if (key.isBlank() || key.length > 400 || times <= 0) return log
        val today = at.toLocalDate().toEpochDay()
        val from = firstDay(today)
        // only what is too old goes here; a day "ahead" of [at] (a clock set back) is left alone and ignored by reads
        val kept = if (log.cells.keys.all { it.day >= from }) log else log.copy(cells = log.cells.filterKeys { it.day >= from })
        val cell = Cell(today, at.hour, key, moving, headphones, away)
        val cells = LinkedHashMap(kept.cells)
        cells[cell] = ((cells[cell] ?: 0) + times).coerceAtMost(MAX_COUNT)
        return bound(ActivityLog(cells, if (kept.began == 0L) localMinutes(at) else kept.began))
    }

    /** Several opens at once (an import), each at its own time. */
    fun recordAll(log: ActivityLog, opens: List<Pair<LocalDateTime, String>>, today: Long): ActivityLog {
        val cells = LinkedHashMap(recent(log, today).cells)
        val from = firstDay(today)
        for ((t, key) in opens) {
            val day = t.toLocalDate().toEpochDay()
            if (day < from || day > today + 1 || key.isBlank()) continue
            val c = Cell(day, t.hour, key)
            cells[c] = ((cells[c] ?: 0) + 1).coerceAtMost(MAX_COUNT)
        }
        return bound(ActivityLog(cells, log.began))
    }

    /** Forgets apps that are not installed any more ([installed] keys). */
    fun prune(log: ActivityLog, installed: Set<String>): ActivityLog =
        if (log.cells.keys.all { it.key in installed }) log else log.copy(cells = log.cells.filterKeys { it.key in installed })

    private fun bound(log: ActivityLog): ActivityLog {
        var cells = log.cells
        val keys = cells.keys.map { it.key }.toSet()
        if (keys.size > MAX_KEYS) {
            // the apps opened least go first
            val totals = cells.entries.groupBy({ it.key.key }, { it.value }).mapValues { it.value.sum() }
            val keep = totals.entries.sortedWith(compareByDescending<Map.Entry<String, Int>> { it.value }.thenBy { it.key }).take(MAX_KEYS).map { it.key }.toSet()
            cells = cells.filterKeys { it.key in keep }
        }
        if (cells.size > MAX_CELLS) {
            val days = cells.keys.map { it.day }.distinct().sortedDescending()
            var total = 0
            val keepDays = HashSet<Long>()
            for (d in days) {
                val n = cells.keys.count { it.day == d }
                if (total + n > MAX_CELLS) break
                total += n; keepDays += d
            }
            cells = cells.filterKeys { it.day in keepDays }
        }
        return if (cells === log.cells) log else log.copy(cells = cells)
    }

    /** How many days the log has something for, and how many opens it holds. For "What Orbit has learned". */
    fun summary(log: ActivityLog, today: Long): Pair<Int, Int> {
        val r = recent(log, today)
        return r.cells.keys.map { it.day }.distinct().size to r.cells.values.sum()
    }

    // ---- "Not now"

    /** [quiet] as of [now] (local minutes): presses older than [KEEP_DAYS] days and ended snoozes dropped. */
    fun recent(quiet: Quiet, now: Long): Quiet {
        val from = now - KEEP_DAYS * 1440L
        return Quiet(
            notNows = quiet.notNows.filter { it.at in from..now + 1440 }.takeLast(MAX_NOT_NOWS),
            rowOpens = quiet.rowOpens.mapValues { (_, h) -> h.filterValues { it in from..now + 1440 } }.filterValues { it.isNotEmpty() },
            snoozed = quiet.snoozed.filterValues { it > now && it <= now + 3 * 1440 },
        )
    }
}

/** [ActivityLog] to one stored string and back: `1`; `b <began>`; `k <key>` per app (numbered by order); `c <day> <hour> <flags> <app> <count>`. Never throws. */
object ActivityCodec {
    fun encode(log: ActivityLog): String {
        val keys = log.cells.keys.map { it.key }.distinct()
        val index = keys.withIndex().associate { it.value to it.index }
        val out = StringBuilder("1\nb ").append(log.began)
        keys.forEach { out.append("\nk ").append(it) }
        for ((c, n) in log.cells.entries.sortedWith(compareBy({ it.key.day }, { it.key.hour }))) {
            out.append("\nc ").append(c.day).append(' ').append(c.hour).append(' ').append((if (c.moving) 1 else 0) + (if (c.headphones) 2 else 0) + (if (c.away) 4 else 0))
                .append(' ').append(index.getValue(c.key)).append(' ').append(n)
        }
        return out.toString()
    }

    /** What [encode] wrote, read as of [today]: what is older than 60 days is left out. */
    fun decode(raw: String?, today: Long): ActivityLog {
        if (raw.isNullOrEmpty()) return ActivityLog()
        val lines = raw.lineSequence().toList()
        if (lines.firstOrNull()?.trim() != "1") return ActivityLog()
        val keys = ArrayList<String>()
        val cells = LinkedHashMap<Cell, Int>()
        var began = 0L
        val from = Activity.firstDay(today)
        for (line in lines.drop(1)) {
            val p = line.split(' ', limit = 2)
            when (p[0]) {
                "b" -> began = p.getOrNull(1)?.trim()?.toLongOrNull()?.takeIf { it in 0..MAX_MINUTES } ?: 0L
                "k" -> keys += p.getOrNull(1)?.takeIf { it.isNotBlank() && it.length <= 400 && keys.size < Activity.MAX_KEYS }.orEmpty()
                "c" -> {
                    val f = p.getOrNull(1)?.split(' ') ?: continue
                    if (f.size != 5) continue
                    val day = f[0].toLongOrNull()?.takeIf { it in from..today + 1 } ?: continue
                    val hour = f[1].toIntOrNull()?.takeIf { it in 0..23 } ?: continue
                    val flags = f[2].toIntOrNull()?.takeIf { it in 0..7 } ?: continue
                    val key = keys.getOrNull(f[3].toIntOrNull() ?: -1)?.takeIf { it.isNotEmpty() } ?: continue
                    val n = f[4].toIntOrNull()?.takeIf { it > 0 }?.coerceAtMost(Activity.MAX_COUNT) ?: continue
                    if (cells.size >= Activity.MAX_CELLS) continue
                    val c = Cell(day, hour, key, flags and 1 != 0, flags and 2 != 0, flags and 4 != 0)
                    cells[c] = ((cells[c] ?: 0) + n).coerceAtMost(Activity.MAX_COUNT)
                }
            }
        }
        return ActivityLog(cells, began)
    }

    /** [Quiet] to text: `1`; `n <moment> <at>`; `o <moment> <hour> <at>`; `s <moment> <until>`. Never throws. */
    fun encode(quiet: Quiet): String = buildString {
        append("1")
        quiet.notNows.forEach { append("\nn ${it.moment.id} ${it.at}") }
        quiet.rowOpens.forEach { (m, hours) -> hours.forEach { (h, at) -> append("\no ${m.id} $h $at") } }
        quiet.snoozed.forEach { (m, until) -> append("\ns ${m.id} $until") }
    }

    fun decodeQuiet(raw: String?, now: Long): Quiet {
        if (raw.isNullOrEmpty()) return Quiet()
        val lines = raw.lineSequence().toList()
        if (lines.firstOrNull()?.trim() != "1") return Quiet()
        val notNows = ArrayList<NotNow>()
        val rows = HashMap<Moment, MutableMap<Int, Long>>()
        val snoozed = HashMap<Moment, Long>()
        for (line in lines.drop(1)) {
            val p = line.trim().split(' ')
            val m = Moment.of(p.getOrNull(1)) ?: continue
            when (p[0]) {
                "n" -> p.getOrNull(2)?.toLongOrNull()?.takeIf { it in 0..MAX_MINUTES }?.let { if (notNows.size < Activity.MAX_NOT_NOWS * 2) notNows += NotNow(m, it) }
                "o" -> {
                    val h = p.getOrNull(2)?.toIntOrNull()?.takeIf { it in 0..23 } ?: continue
                    val at = p.getOrNull(3)?.toLongOrNull()?.takeIf { it in 0..MAX_MINUTES } ?: continue
                    rows.getOrPut(m) { HashMap() }[h] = at
                }
                "s" -> p.getOrNull(2)?.toLongOrNull()?.takeIf { it in 0..MAX_MINUTES }?.let { snoozed[m] = it }
            }
        }
        return Activity.recent(Quiet(notNows.sortedBy { it.at }, rows, snoozed), now)
    }

    private const val MAX_MINUTES = 1_000_000L * 1440
}
