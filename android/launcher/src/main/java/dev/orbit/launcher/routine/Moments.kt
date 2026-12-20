// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.routine

import java.time.DayOfWeek

/**
 * The parts of a day the home page can make room for. Three are times the person sets ([scheduled]): studying,
 * working, freelancing. Three follow what the phone notices while the launcher is on screen: away from home, off
 * every marked Wi-Fi ([Out]), walking ([Move]) and headphones plugged in or connected ([Listen]). [id] is what is stored.
 */
enum class Moment(val id: String, val title: String, val scheduled: Boolean) {
    Study("study", "Study time", true),
    Work("work", "Work", true),
    Freelance("freelance", "Freelance", true),
    Out("out", "Out and about", false),
    Move("move", "On the move", false),
    Listen("listen", "Headphones on", false);

    /** How the moment is named in a sentence: "Not in Study time". */
    val short: String get() = when (this) {
        Study -> "Study time"
        Work -> "Work"
        Freelance -> "Freelance"
        Out -> "Out and about"
        Move -> "On the move"
        Listen -> "Headphones on"
    }

    companion object {
        fun of(id: String?): Moment? = entries.firstOrNull { it.id == id }
        val SCHEDULED = listOf(Study, Work, Freelance)
    }
}

/**
 * When a moment is on: on [days], from [start] o'clock to [end] o'clock (whole hours, 0–23). An [end] at or before
 * [start] runs past midnight, and the hours after midnight belong to the day it started: a night shift on Friday
 * 22–6 still counts on Saturday at 3. [start] equal to [end] is the whole day.
 */
data class Schedule(val days: Set<DayOfWeek>, val start: Int, val end: Int) {
    val crossesMidnight: Boolean get() = end < start

    /** Whether hour [hour] of a day that is a [day] falls in this schedule. */
    fun covers(day: DayOfWeek, hour: Int): Boolean = when {
        start == end -> day in days
        start < end -> day in days && hour >= start && hour < end
        else -> (day in days && hour >= start) || (day.minus(1) in days && hour < end)
    }

    /** "9–18", "22–6", "all day". */
    val hoursText: String get() = if (start == end) "all day" else "$start–$end"

    /** "Weekdays", "Every day", "Mon, Wed, Fri". */
    val daysText: String get() = when (days) {
        DayOfWeek.entries.toSet() -> "Every day"
        WEEKDAYS -> "Weekdays"
        WEEKEND -> "Weekends"
        emptySet<DayOfWeek>() -> "No days"
        else -> DayOfWeek.entries.filter { it in days }.joinToString(", ") { it.name.take(1) + it.name.substring(1, 3).lowercase() }
    }

    companion object {
        val WEEKDAYS = setOf(DayOfWeek.MONDAY, DayOfWeek.TUESDAY, DayOfWeek.WEDNESDAY, DayOfWeek.THURSDAY, DayOfWeek.FRIDAY)
        val WEEKEND = setOf(DayOfWeek.SATURDAY, DayOfWeek.SUNDAY)
        val EVERY_DAY = DayOfWeek.entries.toSet()
    }
}

/** A ready-made schedule to pick in setup. Every one can be changed afterwards. */
data class Preset(val id: String, val label: String, val help: String, val schedule: Schedule)

object Presets {
    val WORK = listOf(
        Preset("morning", "Morning shift", "6 to 14 on weekdays", Schedule(Schedule.WEEKDAYS, 6, 14)),
        Preset("day", "Day shift", "9 to 18 on weekdays", Schedule(Schedule.WEEKDAYS, 9, 18)),
        Preset("night", "Night shift", "22 to 6, starting on weekdays", Schedule(Schedule.WEEKDAYS, 22, 6)),
    )
    val STUDY = listOf(
        Preset("morning", "Mornings", "6 to 12, every day", Schedule(Schedule.EVERY_DAY, 6, 12)),
        Preset("afternoon", "Afternoons", "12 to 18, every day", Schedule(Schedule.EVERY_DAY, 12, 18)),
        Preset("evening", "Evenings", "18 to 23, every day", Schedule(Schedule.EVERY_DAY, 18, 23)),
    )
    val FREELANCE = listOf(
        Preset("flexible", "Flexible", "Around 10 to 18 on weekdays; hours you often freelance outside that count too", Schedule(Schedule.WEEKDAYS, 10, 18)),
        Preset("evening", "Evenings", "18 to 23, every day", Schedule(Schedule.EVERY_DAY, 18, 23)),
        Preset("weekend", "Weekends", "10 to 18 on Saturday and Sunday", Schedule(Schedule.WEEKEND, 10, 18)),
    )

    fun of(moment: Moment): List<Preset> = when (moment) {
        Moment.Study -> STUDY
        Moment.Work -> WORK
        Moment.Freelance -> FREELANCE
        else -> emptyList()
    }

    /** The schedule a moment has until the person picks one. */
    fun default(moment: Moment): Schedule = when (moment) {
        Moment.Study -> STUDY[1].schedule
        Moment.Work -> WORK[1].schedule
        Moment.Freelance -> FREELANCE[0].schedule
        else -> Schedule(Schedule.EVERY_DAY, 0, 0)
    }
}

/**
 * One moment's settings. [picks] are apps the person chose for it, shown first and in this order; [removed] are apps
 * they took out of it ("Not in Work"). [learned]: hours outside the schedule count too when the moment's apps are
 * often opened then (Study and Freelance).
 */
data class MomentSetting(
    val on: Boolean,
    val schedule: Schedule,
    val learned: Boolean = true,
    val picks: List<String> = emptyList(),
    val removed: List<String> = emptyList(),
)

/** What a marked Wi-Fi network is to the person. */
enum class PlaceKind(val id: String, val label: String) {
    Home("home", "Home"), Work("work", "Work"), Study("study", "Study place");

    companion object { fun of(id: String?): PlaceKind? = entries.firstOrNull { it.id == id } }
}

/**
 * A Wi-Fi network the person marked. [id] is a salted hash of how the network is set up ([PlaceId]), never its name
 * or where it is; [name] is what the person sees ("Home"). Two networks set up alike can have the same [id].
 */
data class Place(val id: String, val kind: PlaceKind, val name: String)

/** Everything Routines remember besides the activity log. Lives with the launcher's other settings on this device. */
data class RoutineSettings(
    /** The first-run questions were answered or skipped. */
    val setupDone: Boolean = false,
    val moments: Map<Moment, MomentSetting> = DEFAULT_MOMENTS,
    val places: List<Place> = emptyList(),
    /** Which kinds of place count as being at work. */
    val workPlaces: Set<PlaceKind> = setOf(PlaceKind.Home, PlaceKind.Work),
    /** "Keep work out of free time". Counts only while Work is on. */
    val keepWorkOut: Boolean = true,
    /** "Learn from all app use" (usage access). Counts only while Android's usage access is given too. */
    val learnAll: Boolean = false,
) {
    fun of(moment: Moment): MomentSetting = moments[moment] ?: DEFAULT_MOMENTS.getValue(moment)
    fun on(moment: Moment): Boolean = of(moment).on
    fun with(moment: Moment, change: (MomentSetting) -> MomentSetting): RoutineSettings = copy(moments = moments + (moment to change(of(moment))))

    companion object {
        val DEFAULT_MOMENTS: Map<Moment, MomentSetting> = Moment.entries.associateWith { m -> MomentSetting(on = !m.scheduled, schedule = Presets.default(m)) }
    }
}

/** What the first-run questions gave. Pure, so what a skip or an answer turns into is tested. */
data class SetupAnswers(
    val study: Schedule? = null,
    val work: Schedule? = null,
    val freelance: Schedule? = null,
    val move: Boolean = true,
    val listen: Boolean = true,
    val learnAll: Boolean = false,
)

object Setup {
    /** Skipped (at any step, or Back): Study, Work and Freelance stay off, On the move and Headphones on stay on. */
    fun skip(settings: RoutineSettings): RoutineSettings = answer(settings, SetupAnswers())

    fun answer(settings: RoutineSettings, a: SetupAnswers): RoutineSettings {
        var s = settings.copy(setupDone = true, learnAll = a.learnAll)
        for ((m, schedule) in listOf(Moment.Study to a.study, Moment.Work to a.work, Moment.Freelance to a.freelance)) {
            s = s.with(m) { it.copy(on = schedule != null, schedule = schedule ?: it.schedule) }
        }
        return s.with(Moment.Move) { it.copy(on = a.move) }.with(Moment.Listen) { it.copy(on = a.listen) }
    }
}

/**
 * [RoutineSettings] to one stored string and back. Line by line: `v 1`; `setup 1`; `m <moment> <on> <days> <start>
 * <end> <learned>` (days as 1–7, Monday first, or `-`); `pick <moment> <key>` and `drop <moment> <key>` (the key last,
 * it may hold spaces); `place <kind> <id> <name>`; `workplaces home,work`; `keepwork 1`; `learnall 0`. Anything cut
 * off, edited or unknown is skipped or kept in range, and nothing here can throw.
 */
object RoutineCodec {
    const val MAX_PICKS = 5
    const val MAX_REMOVED = 100
    const val MAX_PLACES = 12
    const val MAX_NAME = 40

    fun encode(s: RoutineSettings): String = buildString {
        append("v 1")
        if (s.setupDone) append("\nsetup 1")
        for (m in Moment.entries) {
            val x = s.of(m)
            val days = DayOfWeek.entries.filter { it in x.schedule.days }.joinToString("") { it.value.toString() }.ifEmpty { "-" }
            append("\nm ${m.id} ${bit(x.on)} $days ${x.schedule.start} ${x.schedule.end} ${bit(x.learned)}")
            x.picks.forEach { append("\npick ${m.id} $it") }
            x.removed.forEach { append("\ndrop ${m.id} $it") }
        }
        s.places.forEach { append("\nplace ${it.kind.id} ${it.id} ${it.name}") }
        append("\nworkplaces ${s.workPlaces.joinToString(",") { it.id }.ifEmpty { "-" }}")
        append("\nkeepwork ${bit(s.keepWorkOut)}")
        append("\nlearnall ${bit(s.learnAll)}")
    }

    fun decode(raw: String?): RoutineSettings {
        if (raw.isNullOrBlank()) return RoutineSettings()
        val lines = raw.lineSequence().toList()
        if (lines.firstOrNull()?.trim() != "v 1") return RoutineSettings()
        var s = RoutineSettings()
        val picks = HashMap<Moment, MutableList<String>>()
        val drops = HashMap<Moment, MutableList<String>>()
        val places = ArrayList<Place>()
        for (line in lines.drop(1)) {
            val p = line.split(' ', limit = 3)
            when (p[0]) {
                "setup" -> s = s.copy(setupDone = p.getOrNull(1) == "1")
                "m" -> {
                    val m = Moment.of(p.getOrNull(1)) ?: continue
                    val f = p.getOrNull(2)?.split(' ') ?: continue
                    if (f.size < 5) continue
                    val days = f[1].mapNotNull { c -> c.digitToIntOrNull()?.takeIf { it in 1..7 }?.let { DayOfWeek.of(it) } }.toSet()
                    val start = f[2].toIntOrNull()?.takeIf { it in 0..23 } ?: continue
                    val end = f[3].toIntOrNull()?.takeIf { it in 0..23 } ?: continue
                    s = s.with(m) { it.copy(on = f[0] == "1", schedule = Schedule(days, start, end), learned = f[4] == "1") }
                }
                "pick", "drop" -> {
                    val m = Moment.of(p.getOrNull(1)) ?: continue
                    val key = p.getOrNull(2)?.trim()?.takeIf { it.isNotEmpty() && it.length <= 400 } ?: continue
                    val list = (if (p[0] == "pick") picks else drops).getOrPut(m) { ArrayList() }
                    if (key !in list && list.size < (if (p[0] == "pick") MAX_PICKS else MAX_REMOVED)) list += key
                }
                "place" -> {
                    val f = p.getOrNull(2)?.split(' ', limit = 2) ?: continue
                    val kind = PlaceKind.of(p.getOrNull(1)) ?: continue
                    val id = f[0].takeIf { it.matches(Regex("[0-9a-f]{8,64}")) } ?: continue
                    val name = f.getOrNull(1)?.trim()?.take(MAX_NAME)?.ifEmpty { null } ?: kind.label
                    if (places.size < MAX_PLACES && places.none { it.id == id }) places += Place(id, kind, name)
                }
                "workplaces" -> s = s.copy(workPlaces = p.getOrNull(1).orEmpty().split(',').mapNotNull { PlaceKind.of(it.trim()) }.toSet())
                "keepwork" -> s = s.copy(keepWorkOut = p.getOrNull(1) != "0")
                "learnall" -> s = s.copy(learnAll = p.getOrNull(1) == "1")
            }
        }
        for (m in Moment.entries) {
            val pk = picks[m].orEmpty()
            s = s.with(m) { it.copy(picks = pk, removed = drops[m].orEmpty().filter { k -> k !in pk }) }
        }
        return s.copy(places = places)
    }

    private fun bit(b: Boolean) = if (b) "1" else "0"
}
