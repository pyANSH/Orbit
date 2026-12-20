// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.routine

import dev.orbit.launcher.apps.Suggest
import java.time.DayOfWeek
import java.time.LocalDate
import java.time.LocalDateTime
import kotlin.math.abs
import kotlin.math.min
import kotlin.math.pow

/** An app as Routines see it: its key, its package and Android's category for it (-1 when it has none). */
data class RoutineApp(val key: String, val pkg: String, val category: Int = -1)

/**
 * Everything one decision is made from. [now] is the local time; [moving], [headphones] and [place] (the hashed id of
 * the Wi-Fi network, or null) are what the phone noticed while the launcher came on screen. [hidden] are the apps
 * kept out of all suggestions, [pinned] the apps pinned to home (they stay pinned and are left out of the row).
 * [homeSeen] is when the phone was last seen on a Home Wi-Fi (local minutes, 0 never); [phoneApps] the phone's own
 * calling and texting apps (the default dialer and SMS app), which Out and about recommends like its own list.
 */
data class RoutineInput(
    val now: LocalDateTime,
    val settings: RoutineSettings,
    val apps: List<RoutineApp>,
    val log: ActivityLog = ActivityLog(),
    val quiet: Quiet = Quiet(),
    val moving: Boolean = false,
    val headphones: Boolean = false,
    val place: String? = null,
    val hidden: Set<String> = emptySet(),
    val pinned: Set<String> = emptySet(),
    val self: String = "",
    val homeSeen: Long = 0,
    val phoneApps: Set<String> = emptySet(),
) {
    /** Away from home: a Home Wi-Fi is marked and the phone is on none of the marked networks (Home, Work, Study place). */
    val away: Boolean get() = settings.places.any { it.kind == PlaceKind.Home } && settings.places.none { it.id == place }

    /** Left home within [Routine.JUST_LEFT] minutes: the phone was on the Home Wi-Fi a moment ago and isn't now. */
    val justLeft: Boolean get() = away && homeSeen > 0 && localMinutes(now) - homeSeen in 0..Routine.JUST_LEFT
}

/** The moment on home now, with up to [Routine.SIZE] apps in the order to show them, and every candidate's score. */
data class Shown(val moment: Moment, val apps: List<String>, val scores: Map<String, Double>)

/**
 * Which moment the home page makes room for, and with which apps, worked out on the device without Android: the
 * same input always gives the same answer.
 *
 * A moment is on when the person turned it on and its condition holds: away from every marked Wi-Fi with a Home
 * marked ([Moment.Out]), walking ([Moment.Move]), headphones ([Moment.Listen]), or its hours ([Schedule], plus learned
 * hours for Study and Freelance; Work also looks at the marked networks, [atPlace]). Out and about wins in the first
 * [JUST_LEFT] minutes after leaving home (pay, call, get a ride); then Move, then a scheduled moment, then Out and
 * about, then Listen. Of two scheduled moments at once, the
 * one whose apps were opened more within an hour of now (on any day of the log) wins; a tie goes Work, Study,
 * Freelance. A moment with no apps to show is passed over.
 *
 * Its apps: the ones the person picked, in their order, then the best scores. A score is the evidence of the last 60
 * days in the moment's conditions (opens near this hour, on the same kind of day, recent days counting more) plus
 * Orbit's own recommendation ([Catalogue]), which fades as the evidence grows. Study, Work and Freelance never fill up
 * with games, social apps or video: only catalogue apps, apps clearly tied to that moment, and picks.
 */
object Routine {
    const val SIZE = 5
    /** Minutes after the Home Wi-Fi was last seen in which Out and about comes before every other moment. */
    const val JUST_LEFT = 45L
    /** Learned hours: opens of the moment's apps in an hour on this many different days of the last [LEARN_DAYS]. */
    const val LEARN_DAYS = 28
    const val LEARN_MIN_DAYS = 4
    /** "Not now" on On the move or Headphones on hides it this long (minutes). */
    const val SNOOZE = 120L
    /** This many "Not now" in the same hour, without an app opened from the row since, keep a moment quiet in that hour. */
    const val QUIET_AFTER = 3
    /** An app is tied to a scheduled moment with this many opens in it, on this many days, and [TIED_RATIO] times its usual share. */
    const val TIED_OPENS = 5
    const val TIED_DAYS = 3
    const val TIED_RATIO = 2.0
    /** Evidence halves every three weeks. */
    const val RECENT_HALF = 21.0
    /** Evidence that makes the evidence part about half its weight. */
    const val EVIDENCE_SOFT = 1.5
    /** The recommendation's weight with no evidence, and how much evidence halves it. */
    const val PRIOR_WEIGHT = 0.6
    const val PRIOR_FADE = 4.0
    const val MAX_SCORE = 1.0 + PRIOR_WEIGHT
    /** Who wins a tie between scheduled moments. */
    val TIE = listOf(Moment.Work, Moment.Study, Moment.Freelance)

    fun today(now: LocalDateTime): Long = now.toLocalDate().toEpochDay()

    /** The apps whose opening tells of [moment]: Orbit's list without the everyday ones ([Catalogue.telling]), and the person's picks. */
    fun ownApps(moment: Moment, input: RoutineInput): Set<String> {
        val picks = input.settings.of(moment).picks.toSet()
        return input.apps.filter { Catalogue.telling(moment, it.pkg) || it.key in picks }.map { it.key }.toSet() - input.settings.of(moment).removed.toSet()
    }

    /**
     * Hours of the day outside the schedule that count for [moment] (Study and Freelance, with learned hours on): its
     * own apps were opened in that hour on at least [LEARN_MIN_DAYS] different days of the last [LEARN_DAYS].
     */
    fun learnedHours(moment: Moment, input: RoutineInput): Set<Int> {
        if ((moment != Moment.Study && moment != Moment.Freelance) || !input.settings.of(moment).learned) return emptySet()
        val own = ownApps(moment, input)
        if (own.isEmpty()) return emptySet()
        val today = today(input.now)
        val from = today - (LEARN_DAYS - 1)
        return input.log.cells.keys.filter { it.day in from..today && it.key in own }
            .groupBy { it.hour }.filterValues { cells -> cells.map { it.day }.distinct().size >= LEARN_MIN_DAYS }.keys
    }

    /** Whether hour [hour] of [date] belongs to [moment] by its schedule or its learned hours. */
    fun covers(moment: Moment, date: LocalDate, hour: Int, settings: RoutineSettings, learned: Set<Int>): Boolean =
        settings.of(moment).schedule.covers(date.dayOfWeek, hour) || hour in learned

    /**
     * Whether where the phone is fits [moment]. Only Work asks. On a marked network its kind decides. Anywhere else,
     * the hours alone decide until a network of every kind that counts for Work is marked: someone who marked only
     * Home still sees Work at an office Orbit doesn't know. After that, Work is for those networks only.
     */
    fun atPlace(moment: Moment, input: RoutineInput): Boolean {
        if (moment != Moment.Work) return true
        val s = input.settings
        s.places.firstOrNull { it.id == input.place }?.let { return it.kind in s.workPlaces }
        return s.workPlaces.isEmpty() || !s.workPlaces.all { kind -> s.places.any { it.kind == kind } }
    }

    /** Whether [moment] is on and its condition holds now. */
    fun inWindow(moment: Moment, input: RoutineInput, learned: Set<Int> = learnedHours(moment, input)): Boolean = when {
        !input.settings.on(moment) -> false
        moment == Moment.Out -> input.away
        moment == Moment.Move -> input.moving
        moment == Moment.Listen -> input.headphones
        else -> covers(moment, input.now.toLocalDate(), input.now.hour, input.settings, learned) && atPlace(moment, input)
    }

    /** When the stretch of [moment] that holds now ends (local minutes): the first hour after now that isn't its; two hours on for Move and Listen. */
    fun windowEnd(moment: Moment, input: RoutineInput): Long {
        val now = localMinutes(input.now)
        if (!moment.scheduled) return now + SNOOZE
        val learned = learnedHours(moment, input)
        var t = input.now.withMinute(0).withSecond(0).withNano(0)
        repeat(48) {
            t = t.plusHours(1)
            if (!covers(moment, t.toLocalDate(), t.hour, input.settings, learned)) return localMinutes(t)
        }
        return localMinutes(t)
    }

    fun snoozed(moment: Moment, input: RoutineInput): Boolean = (input.quiet.snoozed[moment] ?: 0L) > localMinutes(input.now)

    /** [QUIET_AFTER] "Not now" for [moment] in this hour of the day within 60 days, and no app opened from its row in this hour since. */
    fun quieted(moment: Moment, input: RoutineInput): Boolean = quieted(moment, input.now.hour, input.quiet, localMinutes(input.now))

    fun quieted(moment: Moment, hour: Int, quiet: Quiet, now: Long): Boolean {
        val since = quiet.rowOpens[moment]?.get(hour) ?: Long.MIN_VALUE
        val from = now - Activity.KEEP_DAYS * 1440L
        return quiet.notNows.count { it.moment == moment && it.at >= from && it.at > since && hourOf(it.at) == hour } >= QUIET_AFTER
    }

    /** Hours of the day in which [moment] is kept quiet, for settings. */
    fun quietHours(moment: Moment, quiet: Quiet, now: Long): List<Int> = (0..23).filter { quieted(moment, it, quiet, now) }

    /** "Not now" on [moment]: hidden until its stretch ends, and remembered for [quieted]. */
    fun notNow(input: RoutineInput, moment: Moment): Quiet {
        val now = localMinutes(input.now)
        val q = input.quiet
        return Activity.recent(Quiet(q.notNows + NotNow(moment, now), q.rowOpens, q.snoozed + (moment to windowEnd(moment, input))), now)
    }

    /** An app was opened from [moment]'s row at [at]: "Not now" presses in this hour so far stop counting towards quiet. */
    fun openedFromRow(quiet: Quiet, moment: Moment, at: LocalDateTime): Quiet {
        val now = localMinutes(at)
        return quiet.copy(rowOpens = quiet.rowOpens + (moment to (quiet.rowOpens[moment].orEmpty() + (at.hour to now))))
    }

    /** "Reset" in settings: every "Not now" forgotten. */
    fun forgetNotNow(quiet: Quiet, moment: Moment? = null): Quiet =
        if (moment == null) Quiet() else Quiet(quiet.notNows.filter { it.moment != moment }, quiet.rowOpens - moment, quiet.snoozed - moment)

    private fun hourOf(at: Long): Int = (Math.floorMod(at, 1440L) / 60).toInt()

    private fun hourDistance(a: Int, b: Int): Int = abs(a - b).let { min(it, 24 - it) }

    private fun weekend(d: DayOfWeek) = d == DayOfWeek.SATURDAY || d == DayOfWeek.SUNDAY

    /** How much an open counts by how far its hour is from now: this hour fully, further ones less. */
    private fun near(distance: Int, floor: Double): Double = when (distance) {
        0 -> 1.0
        1 -> 0.7
        2 -> 0.45
        3 -> 0.3
        else -> floor
    }

    /** Whether a counter of the log was in [moment]'s conditions. */
    private fun inConditions(moment: Moment, cell: Cell, input: RoutineInput, learned: Set<Int>): Boolean = when (moment) {
        Moment.Out -> cell.away
        Moment.Move -> cell.moving
        Moment.Listen -> cell.headphones
        else -> covers(moment, LocalDate.ofEpochDay(cell.day), cell.hour, input.settings, learned)
    }

    /** Per app, the opens of the last 60 days in [moment]'s conditions, weighed by hour, kind of day and age. */
    fun evidence(moment: Moment, input: RoutineInput, learned: Set<Int> = learnedHours(moment, input)): Map<String, Double> {
        val today = today(input.now)
        val nowWeekend = weekend(input.now.dayOfWeek)
        val floor = if (moment.scheduled) 0.2 else 0.15
        val out = HashMap<String, Double>()
        for ((cell, n) in Activity.recent(input.log, today).cells) {
            if (!inConditions(moment, cell, input, learned)) continue
            val age = (today - cell.day).coerceAtLeast(0)
            val sameKind = weekend(LocalDate.ofEpochDay(cell.day).dayOfWeek) == nowWeekend
            val w = n * near(hourDistance(cell.hour, input.now.hour), floor) * (if (sameKind) 1.0 else 0.6) * 0.5.pow(age / RECENT_HALF)
            out[cell.key] = (out[cell.key] ?: 0.0) + w
        }
        return out
    }

    /**
     * Apps clearly tied to a scheduled [moment]: at least [TIED_OPENS] opens in its hours on at least [TIED_DAYS] days,
     * and their share of what is opened in those hours at least [TIED_RATIO] times their share of everything.
     */
    fun tied(moment: Moment, input: RoutineInput, learned: Set<Int> = learnedHours(moment, input)): Set<String> {
        val cells = Activity.recent(input.log, today(input.now)).cells
        val inside = cells.filterKeys { inConditions(moment, it, input, learned) }
        val totalIn = inside.values.sum().toDouble()
        val totalAll = cells.values.sum().toDouble()
        if (totalIn <= 0 || totalAll <= 0) return emptySet()
        val all = cells.entries.groupBy({ it.key.key }, { it.value }).mapValues { it.value.sum() }
        return inside.entries.groupBy { it.key.key }.filter { (key, list) ->
            val opens = list.sumOf { it.value }
            val days = list.map { it.key.day }.distinct().size
            opens >= TIED_OPENS && days >= TIED_DAYS && opens / totalIn >= TIED_RATIO * (all.getValue(key) / totalAll)
        }.keys
    }

    /**
     * [moment]'s apps: up to [SIZE], picks first, then by score; [previous] is what its row shows now, kept in place
     * the way the six are ([Suggest.top]). Never the launcher, an app removed from this moment, one kept out of all
     * suggestions, or a pinned one.
     */
    fun apps(moment: Moment, input: RoutineInput, previous: List<String> = emptyList()): Shown {
        val setting = input.settings.of(moment)
        val never = input.hidden + setting.removed + input.pinned
        val usable = input.apps.filter { it.pkg != input.self && it.key !in never && it.pkg.isNotEmpty() }
        val learned = learnedHours(moment, input)
        val ev = evidence(moment, input, learned)
        val tied = if (moment.scheduled) tied(moment, input, learned) else emptySet()
        val picks = setting.picks.filter { p -> usable.any { it.key == p } }.take(SIZE)
        fun prior(a: RoutineApp) = if (moment == Moment.Out && a.pkg in input.phoneApps) 0.95 else Catalogue.prior(moment, a.pkg, a.category)
        val candidates = usable.filter { a ->
            val prior = prior(a)
            val e = ev[a.key] ?: 0.0
            a.key in picks || if (moment.scheduled) {
                !Catalogue.distraction(a.pkg, a.category) && (Catalogue.listed(moment, a.pkg) || a.key in tied || (prior > 0 && e > 0))
            } else e > 0 || prior > 0
        }
        val total = candidates.sumOf { ev[it.key] ?: 0.0 }
        val scores = LinkedHashMap<String, Double>()
        for (a in candidates) {
            val e = ev[a.key] ?: 0.0
            scores[a.key] = e / (e + EVIDENCE_SOFT) + prior(a) * PRIOR_WEIGHT * PRIOR_FADE / (PRIOR_FADE + total)
        }
        val rest = Suggest.top(scores.filterKeys { it !in picks }, previous.filter { it !in picks }, SIZE - picks.size)
        return Shown(moment, picks + rest, scores)
    }

    /** Opens of [keys] within an hour either side of now's hour, on any day of the log. */
    private fun nearNow(keys: Collection<String>, input: RoutineInput): Int {
        val set = keys.toSet()
        return Activity.recent(input.log, today(input.now)).cells.entries.filter { it.key.key in set && hourDistance(it.key.hour, input.now.hour) <= 1 }.sumOf { it.value }
    }

    /** The moment to show now, or null. [previous] is what home shows now: its apps keep their places while they still belong. */
    fun decide(input: RoutineInput, previous: Shown? = null): Shown? {
        fun build(m: Moment): Shown? {
            if (snoozed(m, input) || quieted(m, input)) return null
            return apps(m, input, previous?.takeIf { it.moment == m }?.apps.orEmpty()).takeIf { it.apps.isNotEmpty() }
        }
        val out = inWindow(Moment.Out, input)
        if (out && input.justLeft) build(Moment.Out)?.let { return it }
        if (inWindow(Moment.Move, input)) build(Moment.Move)?.let { return it }
        val scheduled = Moment.SCHEDULED.filter { inWindow(it, input) }.mapNotNull { build(it) }
            .sortedWith(compareByDescending<Shown> { nearNow(it.apps, input) }.thenBy { TIE.indexOf(it.moment) })
        scheduled.firstOrNull()?.let { return it }
        if (out) build(Moment.Out)?.let { return it }
        if (inWindow(Moment.Listen, input)) build(Moment.Listen)?.let { return it }
        return null
    }

    /**
     * "Keep work out of free time": outside Work's hours (and place), the work apps (Orbit's list and the person's
     * Work picks) are damped in the six. Not when Work is off or the switch is; never the apps [shown] now.
     */
    fun damped(input: RoutineInput, shown: Shown?): Set<String> {
        val s = input.settings
        if (!s.keepWorkOut || !s.on(Moment.Work) || inWindow(Moment.Work, input)) return emptySet()
        val keep = shown?.apps.orEmpty().toSet()
        val picks = s.of(Moment.Work).picks.toSet()
        return input.apps.filter { (Catalogue.telling(Moment.Work, it.pkg) || it.key in picks) && it.key !in keep }.map { it.key }.toSet()
    }

    /** The shown moment's scores on the six's scale (0–1), for [Suggest.Input.moment]. Picks count fully. */
    fun boost(shown: Shown?, settings: RoutineSettings): Map<String, Double> {
        if (shown == null) return emptyMap()
        val picks = settings.of(shown.moment).picks.toSet()
        return shown.scores.mapValues { (k, v) -> if (k in picks) 1.0 else (v / MAX_SCORE).coerceIn(0.0, 1.0) }
    }

    /** "What Orbit has learned": per moment, the apps with the most evidence (at most [n]). */
    fun learned(input: RoutineInput, n: Int = 3): Map<Moment, List<String>> = Moment.entries.associateWith { m ->
        val ev = evidence(m, input)
        val shown = apps(m, input).scores.keys
        ev.filterKeys { it in shown }.entries.sortedWith(compareByDescending<Map.Entry<String, Double>> { it.value }.thenBy { it.key }).take(n).map { it.key }
    }.filterValues { it.isNotEmpty() }
}
