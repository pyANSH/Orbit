// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.apps

import java.time.DayOfWeek
import java.time.LocalDateTime
import java.util.Locale
import kotlin.math.exp
import kotlin.math.min
import kotlin.math.pow

/**
 * What is remembered of one app's launches: two fading counters, not a list of events. [score] is the number of
 * launches with each one halving every [Suggest.LAUNCH_HALF]; [slots] is the same per part of the week
 * ([Suggest.slot]) with the slower [Suggest.HABIT_HALF]. Both are as of [at]. Every time here is in minutes since 1970.
 */
data class AppHistory(val score: Double = 0.0, val slots: Map<Int, Double> = emptyMap(), val at: Long = 0)

/** How often one app was opened right after another, fading with [Suggest.FOLLOW_HALF], as of [at]. */
data class Follow(val weight: Double, val at: Long)

/**
 * Everything the suggestions remember: a few numbers per app ([apps], by [AppEntry.key]), which app tends to follow
 * which ([follows]: from, then to), and the app opened last ([lastKey] at [lastAt]). Bounded: [Suggest.MAX_APPS]
 * apps and [Suggest.MAX_FOLLOWERS] followers each.
 */
data class History(
    val apps: Map<String, AppHistory> = emptyMap(),
    val follows: Map<String, Map<String, Follow>> = emptyMap(),
    val lastKey: String? = null,
    val lastAt: Long = 0,
)

/**
 * One app's notifications as the suggestions know them: how many, the newest (minutes), whether none of them alerts, and
 * whether one that does is from a person (only those bring an app into home's "Needs you").
 */
data class AppNotes(val count: Int, val newest: Long, val quiet: Boolean, val personal: Boolean = !quiet)

/**
 * The six apps you are most likely to open next, worked out on the device from what the launcher itself saw, without
 * Android: the same inputs always give the same answer.
 *
 * An app's score is a sum of five parts, each between 0 and its weight:
 *  - launches ([W_LAUNCH]): how often and how lately it was opened; a launch counts half after a week;
 *  - habit ([W_HABIT]): its share of what is opened in this part of the week (a four-hour band, weekday or weekend),
 *    smoothed so that two or three launches don't make a habit; fades over a month;
 *  - sequence ([W_FOLLOW]): how often it followed the app opened last, while that was within the hour;
 *  - notifications ([W_NOTE]): it has a notification that alerts, waiting now; halves every hour it waits;
 *  - new ([W_NEW]): installed in the last two days and never opened, fading over those two days;
 *  - moment ([W_MOMENT]): its score in the moment home shows now (Routines), so search and the six agree with it.
 * An app in [Input.damped] (work apps outside work, "Keep work out of free time") keeps [DAMP] of its first four
 * parts; a waiting notification still lifts it fully. An app not opened for [KEEP] (60 days) is forgotten. Apps below [MIN_SCORE] aren't suggested at all, so with no history there is nothing rather than noise.
 */
object Suggest {
    const val SIZE = 6
    private const val DAY = 1440.0
    const val LAUNCH_HALF = 7 * DAY
    const val HABIT_HALF = 30 * DAY
    const val FOLLOW_HALF = 30 * DAY
    const val NOTE_HALF = 60.0
    const val NEW_FOR = 2 * DAY
    const val FOLLOW_WINDOW = 60L
    /** An app last opened, or a sequence last seen, longer ago than this (minutes) is ignored when reading and dropped when writing. */
    const val KEEP = 60 * DAY

    const val W_LAUNCH = 1.0
    const val W_HABIT = 1.2
    const val W_FOLLOW = 0.8
    const val W_NOTE = 1.5
    const val W_NEW = 0.35
    const val W_MOMENT = 0.6
    /** What a damped app keeps of its launches, habit, sequence and newness. */
    const val DAMP = 0.35

    /** Launches it takes for the launch part to reach about two thirds of its weight. */
    const val LAUNCH_SOFT = 4.0
    /** Smoothing: launches by "nobody" added to a slot's total (habit) and to an app's followers (sequence). */
    const val HABIT_PRIOR = 6.0
    const val FOLLOW_PRIOR = 3.0
    const val MIN_SCORE = 0.05
    /** An app already among the six stays until another beats it by this much. */
    const val STAY = 0.15

    const val MAX_APPS = 300
    const val MAX_FOLLOWERS = 6
    const val SLOTS = 12

    /** The part of the week an hour belongs to: six four-hour bands, on weekdays (0–5) and at the weekend (6–11). */
    fun slot(hour: Int, weekend: Boolean): Int = hour.coerceIn(0, 23) / 4 + if (weekend) 6 else 0

    fun slot(at: LocalDateTime): Int = slot(at.hour, at.dayOfWeek == DayOfWeek.SATURDAY || at.dayOfWeek == DayOfWeek.SUNDAY)

    /** [value] after [minutes] with half-life [half]. Time that ran backwards (a clock set back) fades nothing. */
    fun fade(value: Double, minutes: Long, half: Double): Double = if (minutes <= 0) value else value * 0.5.pow(minutes / half)

    /** [history] after the app [key] was opened at [now] in [slot]. */
    fun launched(history: History, key: String, now: Long, slot: Int): History {
        val old = history.apps[key] ?: AppHistory(at = now)
        val since = now - old.at
        val slots = old.slots.mapValues { fade(it.value, since, HABIT_HALF) }.toMutableMap()
        slots[slot] = (slots[slot] ?: 0.0) + 1.0
        val app = AppHistory(fade(old.score, since, LAUNCH_HALF) + 1.0, slots.filterValues { it >= 0.01 }, now)

        var follows = history.follows
        val from = history.lastKey
        if (from != null && from != key && now - history.lastAt in 0..FOLLOW_WINDOW) {
            val after = follows[from].orEmpty().toMutableMap()
            val was = after[key]
            after[key] = Follow((if (was == null) 0.0 else fade(was.weight, now - was.at, FOLLOW_HALF)) + 1.0, now)
            val kept = after.entries.sortedWith(compareByDescending<Map.Entry<String, Follow>> { fade(it.value.weight, now - it.value.at, FOLLOW_HALF) }.thenBy { it.key })
                .take(MAX_FOLLOWERS).associate { it.key to it.value }
            follows = follows + (from to kept)
        }
        return bound(recent(History(history.apps + (key to app), follows, key, now), now), now)
    }

    /** [history] without apps last opened, and sequences last seen, more than [KEEP] before [now]. */
    fun recent(history: History, now: Long): History {
        fun old(at: Long) = now - at > KEEP
        if (history.apps.values.none { old(it.at) } && history.follows.values.none { to -> to.values.any { old(it.at) } }) return history
        val apps = history.apps.filterValues { !old(it.at) }
        return History(
            apps = apps,
            follows = history.follows.filterKeys { it in apps }.mapValues { (_, to) -> to.filter { (k, f) -> k in apps && !old(f.at) } }.filterValues { it.isNotEmpty() },
            lastKey = history.lastKey?.takeIf { it in apps },
            lastAt = if (history.lastKey in apps) history.lastAt else 0,
        )
    }

    /** At most [MAX_APPS] apps: the ones opened least and longest ago go first, with what followed them. */
    private fun bound(history: History, now: Long): History {
        if (history.apps.size <= MAX_APPS) return history
        val keep = history.apps.entries.sortedWith(compareByDescending<Map.Entry<String, AppHistory>> { fade(it.value.score, now - it.value.at, LAUNCH_HALF) }.thenBy { it.key })
            .take(MAX_APPS).map { it.key }.toSet()
        return prune(history, keep)
    }

    /** [history] without anything about apps that are not [installed] any more. */
    fun prune(history: History, installed: Set<String>): History {
        if (history.apps.keys.all { it in installed } && history.follows.all { (from, to) -> from in installed && to.keys.all { it in installed } } &&
            (history.lastKey == null || history.lastKey in installed)) return history
        return History(
            apps = history.apps.filterKeys { it in installed },
            follows = history.follows.filterKeys { it in installed }.mapValues { (_, to) -> to.filterKeys { it in installed } }.filterValues { it.isNotEmpty() },
            lastKey = history.lastKey?.takeIf { it in installed },
            lastAt = history.lastAt,
        )
    }

    /** An app that could be suggested: its [key], its package (notifications come by package) and when it was installed (minutes). */
    data class Candidate(val key: String, val pkg: String, val installed: Long = 0)

    data class Input(
        val now: Long,
        val slot: Int,
        val apps: List<Candidate>,
        val history: History = History(),
        /** By package. Empty when the launcher may not see notifications. */
        val notes: Map<String, AppNotes> = emptyMap(),
        /** Keys the user chose "Don't suggest this app" for. */
        val hidden: Set<String> = emptySet(),
        /** The launcher's own package: never suggested. */
        val self: String = "",
        /** Per key, 0–1: the app's score in the moment shown on home ([dev.orbit.launcher.routine.Routine.boost]). */
        val moment: Map<String, Double> = emptyMap(),
        /** Keys damped by "Keep work out of free time". */
        val damped: Set<String> = emptySet(),
    )

    /** The score of every app that may be suggested ([Input.apps] that are not hidden and not the launcher). Only installed apps are in [Input.apps]. */
    fun scores(input: Input): Map<String, Double> {
        val now = input.now
        val h = recent(input.history, now)
        val slotTotal = h.apps.values.sumOf { fade(it.slots[input.slot] ?: 0.0, now - it.at, HABIT_HALF) }
        val after = if (h.lastKey != null && now - h.lastAt in 0..FOLLOW_WINDOW) h.follows[h.lastKey].orEmpty() else emptyMap()
        val afterTotal = after.values.sumOf { fade(it.weight, now - it.at, FOLLOW_HALF) }
        val out = LinkedHashMap<String, Double>()
        for (app in input.apps) {
            if (app.key in input.hidden || app.pkg == input.self) continue
            var score = 0.0
            val past = h.apps[app.key]
            if (past != null) {
                score += W_LAUNCH * (1.0 - exp(-fade(past.score, now - past.at, LAUNCH_HALF) / LAUNCH_SOFT))
                score += W_HABIT * fade(past.slots[input.slot] ?: 0.0, now - past.at, HABIT_HALF) / (slotTotal + HABIT_PRIOR)
            } else {
                val age = now - app.installed
                if (app.installed > 0 && age in 0 until NEW_FOR.toLong()) score += W_NEW * (1.0 - age / NEW_FOR)
            }
            after[app.key]?.let { score += W_FOLLOW * fade(it.weight, now - it.at, FOLLOW_HALF) / (afterTotal + FOLLOW_PRIOR) }
            if (app.key in input.damped) score *= DAMP
            input.moment[app.key]?.let { score += W_MOMENT * it.coerceIn(0.0, 1.0) }
            val notes = input.notes[app.pkg]
            if (notes != null && !notes.quiet && notes.count > 0) {
                score += W_NOTE * fade(1.0, now - notes.newest, NOTE_HALF) * (1.0 + 0.1 * min(notes.count - 1, 3)) / 1.3
            }
            out[app.key] = score
        }
        return out
    }

    /**
     * The [size] to show, in the order to show them. [previous] is what is on screen: an app there keeps its place
     * while it still belongs, and only leaves when another's score is higher by more than [STAY], so two apps with
     * nearly the same score don't keep swapping. A newcomer takes the place of the one that left.
     */
    fun top(scores: Map<String, Double>, previous: List<String> = emptyList(), size: Int = SIZE): List<String> {
        val shown = previous.toSet()
        val chosen = scores.entries.filter { it.value >= MIN_SCORE }
            .sortedWith(compareByDescending<Map.Entry<String, Double>> { it.value + if (it.key in shown) STAY else 0.0 }.thenBy { it.key })
            .take(size).map { it.key }
        val staying = chosen.toSet()
        val places = previous.distinct().take(size).map { key -> key.takeIf { it in staying } }.toMutableList()
        val arriving = chosen.filter { it !in places }.sortedWith(compareByDescending<String> { scores.getValue(it) }.thenBy { it }).toMutableList()
        for (i in places.indices) if (places[i] == null && arriving.isNotEmpty()) places[i] = arriving.removeAt(0)
        return places.filterNotNull() + arriving
    }

    fun top(input: Input, previous: List<String> = emptyList(), size: Int = SIZE): List<String> = top(scores(input), previous, size)
}

/** One notification, as much of it as the suggestions look at: who posted it, when (minutes), and what kind it is. */
data class Seen(val pkg: String, val at: Long, val ongoing: Boolean = false, val silent: Boolean = false, val summary: Boolean = false, val personal: Boolean = true, val offer: Boolean = false)

/**
 * The notifications that are showing, boiled down to one [AppNotes] per package. An ongoing notification (music, a
 * download, a service such as Orbit's own) or a silent one doesn't alert, so an app with only those is [AppNotes.quiet]
 * and gets no dot and no boost; so is one with only what its app marks as an offer
 * or a "you may like". Anything else gets its dot, and home's "Needs you" takes only what is from a person ([AppNotes.personal]). A group's summary isn't counted beside the notifications it sums up.
 */
object NoteSignal {
    fun fold(active: List<Seen>, self: String = ""): Map<String, AppNotes> =
        active.filter { it.pkg != self && it.pkg.isNotEmpty() }.groupBy { it.pkg }.mapValues { (_, all) ->
            val alerting = all.filter { !it.ongoing && !it.silent && !it.offer }
            val counted = (alerting.ifEmpty { all }).let { list -> list.filter { !it.summary }.ifEmpty { list } }
            AppNotes(counted.size, counted.maxOf { it.at }, quiet = alerting.isEmpty(), personal = alerting.any { it.personal })
        }
}

/**
 * [History] to one stored string and back. Line by line: the version; `a at score slots key` per app (the key last,
 * it may hold spaces; slots as `3:1.5,9:0.25` or `-`); `f from to at weight` per follower, the apps by their line
 * number; `l app at` for the app opened last. Whatever is stored may be cut off or edited: a broken line is skipped,
 * numbers are kept in range, and nothing here can throw.
 */
object HistoryCodec {
    private const val VERSION = "2"

    fun encode(history: History): String {
        val keys = history.apps.keys.toList()
        val index = keys.withIndex().associate { it.value to it.index }
        val out = StringBuilder(VERSION)
        for (key in keys) {
            val app = history.apps.getValue(key)
            val slots = app.slots.entries.sortedBy { it.key }.joinToString(",") { "${it.key}:${num(it.value)}" }.ifEmpty { "-" }
            out.append("\na ").append(app.at).append(' ').append(num(app.score)).append(' ').append(slots).append(' ').append(key)
        }
        for ((from, to) in history.follows) {
            val f = index[from] ?: continue
            for ((key, follow) in to) index[key]?.let { out.append("\nf ").append(f).append(' ').append(it).append(' ').append(follow.at).append(' ').append(num(follow.weight)) }
        }
        history.lastKey?.let { index[it] }?.let { out.append("\nl ").append(it).append(' ').append(history.lastAt) }
        return out.toString()
    }

    /** [raw] is what [encode] wrote; without it, [oldUsage] is what versions before suggestions kept ("count day key" per line). */
    fun decode(raw: String?, oldUsage: String? = null): History {
        if (raw == null) return fromUsage(oldUsage)
        val lines = raw.lineSequence().toList()
        if (lines.firstOrNull()?.trim() != VERSION) return History()
        val keys = ArrayList<String>()
        val apps = LinkedHashMap<String, AppHistory>()
        val follows = LinkedHashMap<String, MutableMap<String, Follow>>()
        var lastKey: String? = null
        var lastAt = 0L
        for (line in lines.drop(1)) {
            val p = line.split(' ', limit = 5)
            when (p[0]) {
                "a" -> {
                    val at = time(p.getOrNull(1)); val score = number(p.getOrNull(2)); val key = p.getOrNull(4)?.takeIf { it.isNotBlank() && it.length <= 400 }
                    // a line that can't be read still takes its number, so the lines after it keep theirs
                    if (at == null || score == null || key == null || key in apps || apps.size >= Suggest.MAX_APPS) { keys += ""; continue }
                    val slots = p.getOrNull(3).orEmpty().split(',').mapNotNull { part ->
                        val slot = part.substringBefore(':').toIntOrNull()?.takeIf { it in 0 until Suggest.SLOTS } ?: return@mapNotNull null
                        val value = number(part.substringAfter(':', ""))?.takeIf { it > 0 } ?: return@mapNotNull null
                        slot to value
                    }.toMap()
                    keys += key
                    apps[key] = AppHistory(score, slots, at)
                }
                "f" -> {
                    val from = keys.getOrNull(p.getOrNull(1)?.toIntOrNull() ?: -1)?.takeIf { it in apps } ?: continue
                    val to = keys.getOrNull(p.getOrNull(2)?.toIntOrNull() ?: -1)?.takeIf { it in apps } ?: continue
                    val at = time(p.getOrNull(3)) ?: continue
                    val weight = number(p.getOrNull(4))?.takeIf { it > 0 } ?: continue
                    val after = follows.getOrPut(from) { LinkedHashMap() }
                    if (from != to && (to in after || after.size < Suggest.MAX_FOLLOWERS)) after[to] = Follow(weight, at)
                }
                "l" -> {
                    val key = keys.getOrNull(p.getOrNull(1)?.toIntOrNull() ?: -1)?.takeIf { it in apps } ?: continue
                    lastAt = time(p.getOrNull(2)) ?: continue
                    lastKey = key
                }
            }
        }
        return History(apps, follows, lastKey, if (lastKey == null) 0 else lastAt)
    }

    /**
     * What was kept before suggestions: a launch count and the day of the last one. The count becomes the fading
     * score as of noon that day (no more than [OLD_COUNT_CAP]: how the launches were spread isn't known), and the
     * habits and sequences start empty.
     */
    fun fromUsage(raw: String?): History {
        val apps = LinkedHashMap<String, AppHistory>()
        raw.orEmpty().lineSequence().forEach { line ->
            val p = line.split(' ', limit = 3)
            val count = p.getOrNull(0)?.toIntOrNull()?.takeIf { it > 0 } ?: return@forEach
            val day = p.getOrNull(1)?.toLongOrNull()?.takeIf { it in 0..MAX_DAY } ?: return@forEach
            val key = p.getOrNull(2)?.takeIf { it.isNotBlank() && it.length <= 400 } ?: return@forEach
            if (apps.size < Suggest.MAX_APPS) apps[key] = AppHistory(min(count, OLD_COUNT_CAP).toDouble(), emptyMap(), day * 1440 + 720)
        }
        return History(apps)
    }

    const val OLD_COUNT_CAP = 12
    private const val MAX_DAY = 1_000_000L
    private const val MAX_TIME = MAX_DAY * 1440

    private fun num(v: Double): String = String.format(Locale.ROOT, "%.3f", v).trimEnd('0').trimEnd('.')
    private fun number(s: String?): Double? = s?.toDoubleOrNull()?.takeIf { it.isFinite() && it >= 0 && it <= 1e9 }
    private fun time(s: String?): Long? = s?.toLongOrNull()?.takeIf { it in 0..MAX_TIME }
}
