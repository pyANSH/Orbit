// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import dev.orbit.launcher.apps.Suggest
import dev.orbit.launcher.routine.Activity
import dev.orbit.launcher.routine.ActivityLog
import dev.orbit.launcher.routine.Catalogue
import dev.orbit.launcher.routine.Moment
import dev.orbit.launcher.routine.MomentSetting
import dev.orbit.launcher.routine.Place
import dev.orbit.launcher.routine.PlaceKind
import dev.orbit.launcher.routine.Presets
import dev.orbit.launcher.routine.Quiet
import dev.orbit.launcher.routine.Routine
import dev.orbit.launcher.routine.RoutineApp
import dev.orbit.launcher.routine.RoutineCodec
import dev.orbit.launcher.routine.RoutineInput
import dev.orbit.launcher.routine.RoutineSettings
import dev.orbit.launcher.routine.Schedule
import dev.orbit.launcher.routine.Setup
import dev.orbit.launcher.routine.SetupAnswers
import dev.orbit.launcher.routine.localMinutes
import java.time.DayOfWeek
import java.time.LocalDateTime
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** Routines' decisions on a clock the test holds. 2025-03-03 was a Monday. */
class RoutineTest {
    private val monday10 = LocalDateTime.of(2025, 3, 3, 10, 0)
    private val teams = RoutineApp("com.microsoft.teams/.Main#0", "com.microsoft.teams")
    private val outlook = RoutineApp("com.microsoft.office.outlook/.Main#0", "com.microsoft.office.outlook")
    private val anki = RoutineApp("com.ichi2.anki/.Main#0", "com.ichi2.anki")
    private val duolingo = RoutineApp("com.duolingo/.Main#0", "com.duolingo")
    private val upwork = RoutineApp("com.upwork.android.apps.main/.Main#0", "com.upwork.android.apps.main")
    private val spotify = RoutineApp("com.spotify.music/.Main#0", "com.spotify.music")
    private val keep = RoutineApp("com.google.android.keep/.Main#0", "com.google.android.keep")
    private val game = RoutineApp("com.example.game/.Main#0", "com.example.game", Catalogue.CATEGORY_GAME)
    private val insta = RoutineApp("com.instagram.android/.Main#0", "com.instagram.android")
    private val tool = RoutineApp("com.example.tool/.Main#0", "com.example.tool")
    private val calc = RoutineApp("com.example.calc/.Main#0", "com.example.calc", Catalogue.CATEGORY_PRODUCTIVITY)
    private val apps = listOf(teams, outlook, anki, duolingo, upwork, spotify, keep, game, insta, tool, calc)

    private fun settings(vararg on: Moment, change: (RoutineSettings) -> RoutineSettings = { it }): RoutineSettings {
        var s = RoutineSettings(setupDone = true)
        for (m in Moment.SCHEDULED) s = s.with(m) { it.copy(on = m in on) }
        return change(s)
    }

    private fun input(now: LocalDateTime = monday10, s: RoutineSettings = settings(), log: ActivityLog = ActivityLog(), quiet: Quiet = Quiet(),
                      moving: Boolean = false, headphones: Boolean = false, place: String? = null, hidden: Set<String> = emptySet(), pinned: Set<String> = emptySet()) =
        RoutineInput(now, s, apps, log, quiet, moving, headphones, place, hidden, pinned, self = "dev.orbit.launcher")

    private fun ActivityLog.open(app: RoutineApp, at: LocalDateTime, times: Int = 1, moving: Boolean = false, headphones: Boolean = false) =
        Activity.record(this, app.key, at, moving, headphones, times)

    @Test fun schedulesIncludingMidnight() {
        val day = Schedule(Schedule.WEEKDAYS, 9, 18)
        assertTrue(day.covers(DayOfWeek.MONDAY, 9))
        assertTrue(day.covers(DayOfWeek.FRIDAY, 17))
        assertFalse(day.covers(DayOfWeek.FRIDAY, 18))
        assertFalse(day.covers(DayOfWeek.SATURDAY, 10))
        val night = Presets.WORK.first { it.id == "night" }.schedule
        assertEquals(Schedule(Schedule.WEEKDAYS, 22, 6), night)
        assertTrue(night.covers(DayOfWeek.FRIDAY, 22))
        assertTrue(night.covers(DayOfWeek.SATURDAY, 3)) // Friday's shift, after midnight
        assertFalse(night.covers(DayOfWeek.SATURDAY, 22)) // no shift starts on Saturday
        assertFalse(night.covers(DayOfWeek.MONDAY, 3)) // Sunday started none
        assertTrue(night.covers(DayOfWeek.TUESDAY, 5))
        assertFalse(night.covers(DayOfWeek.TUESDAY, 6))
        assertTrue(Schedule(setOf(DayOfWeek.SUNDAY), 0, 0).covers(DayOfWeek.SUNDAY, 23))
        assertEquals("Weekdays", night.daysText)
        assertEquals("22–6", night.hoursText)
        // the presets the owner asked for
        assertEquals(listOf(6 to 14, 9 to 18, 22 to 6), Presets.WORK.map { it.schedule.start to it.schedule.end })
        assertEquals(listOf(6 to 12, 12 to 18, 18 to 23), Presets.STUDY.map { it.schedule.start to it.schedule.end })
        assertTrue(Presets.STUDY.all { it.schedule.days == Schedule.EVERY_DAY })
        assertEquals(Schedule(Schedule.WEEKDAYS, 10, 18), Presets.default(Moment.Freelance))
    }

    @Test fun aNightShiftShowsWorkAfterMidnight() {
        val s = settings(Moment.Work) { it.with(Moment.Work) { w -> w.copy(schedule = Schedule(Schedule.WEEKDAYS, 22, 6)) } }
        val saturday3 = LocalDateTime.of(2025, 3, 8, 3, 0)
        assertEquals(Moment.Work, Routine.decide(input(saturday3, s))?.moment)
        assertNull(Routine.decide(input(saturday3.plusDays(1), s))) // Sunday 3: Saturday started no shift
    }

    @Test fun nothingWithoutAMomentOrApps() {
        assertNull(Routine.decide(input()))
        // Work on, but no work app installed
        val bare = RoutineInput(monday10, settings(Moment.Work), listOf(game, tool), self = "x")
        assertNull(Routine.decide(bare))
    }

    @Test fun priorityMoveThenScheduledThenListen() {
        val s = settings(Moment.Work)
        assertEquals(Moment.Work, Routine.decide(input(s = s))?.moment)
        assertEquals(Moment.Move, Routine.decide(input(s = s, moving = true, headphones = true))?.moment)
        assertEquals(Moment.Work, Routine.decide(input(s = s, headphones = true))?.moment)
        assertEquals(Moment.Listen, Routine.decide(input(monday10.withHour(20), s, headphones = true))?.moment)
        // Move off: walking means nothing
        val noMove = s.with(Moment.Move) { it.copy(on = false) }
        assertEquals(Moment.Work, Routine.decide(input(s = noMove, moving = true))?.moment)
    }

    @Test fun overlappingMomentsGoByWhatWasOpenedNearNow() {
        val s = settings(Moment.Work, Moment.Study) { it.with(Moment.Study) { m -> m.copy(schedule = Schedule(Schedule.EVERY_DAY, 8, 12)) } }
        // a tie goes to Work
        assertEquals(Moment.Work, Routine.decide(input(s = s))?.moment)
        // Anki opened around ten on several days: Study wins
        var log = ActivityLog()
        for (d in 1..5L) log = log.open(anki, monday10.minusDays(d).withHour(9 + (d % 2).toInt()), 2)
        assertEquals(Moment.Study, Routine.decide(input(s = s, log = log))?.moment)
        // at 16 only Work is on
        assertEquals(Moment.Work, Routine.decide(input(monday10.withHour(16), s, log))?.moment)
    }

    @Test fun workNeedsAMarkedNetworkWhenThereIsOne() {
        val home = Place("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", PlaceKind.Home, "Home")
        val cafe = Place("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", PlaceKind.Study, "Library")
        val s = settings(Moment.Work) { it.copy(places = listOf(home, cafe)) }
        assertEquals(Moment.Work, Routine.decide(input(s = s, place = home.id))?.moment)
        assertNull(Routine.decide(input(s = s, place = cafe.id)))
        // only Home is marked: an office Orbit doesn't know still shows Work in its hours
        assertEquals(Moment.Work, Routine.decide(input(s = s, place = null))?.moment)
        assertEquals(Moment.Work, Routine.decide(input(s = s, place = "ffffffffffffffff"))?.moment)
        // Home and Work are both marked: only there
        val office = Place("eeeeeeeeeeeeeeee", PlaceKind.Work, "Work")
        val all = s.copy(places = s.places + office)
        assertEquals(Moment.Work, Routine.decide(input(s = all, place = office.id))?.moment)
        assertEquals(Moment.Out, Routine.decide(input(s = all, place = null))?.moment) // not Work: away from every marked network
        // the person says the library counts for work too
        val both = s.copy(workPlaces = setOf(PlaceKind.Home, PlaceKind.Study))
        assertEquals(Moment.Work, Routine.decide(input(s = both, place = cafe.id))?.moment)
        // no marked place counts for Work: hours alone
        val none = s.copy(workPlaces = setOf(PlaceKind.Work))
        assertEquals(Moment.Work, Routine.decide(input(s = none, place = null))?.moment)
    }

    /** Mail, documents and notes are opened all day by everyone: they make no hour a study or freelance hour, and aren't work to keep out. */
    @Test fun everydayAppsTellNothing() {
        val mail = RoutineApp("com.google.android.gm/.Main#0", "com.google.android.gm")
        val nine = monday10.withHour(21)
        var log = ActivityLog()
        for (d in 1L..20L) log = log.open(mail, nine.minusDays(d)).open(keep, nine.minusDays(d))
        val s = settings(Moment.Study, Moment.Freelance)
        val i = input(nine, s, log).copy(apps = apps + mail)
        assertEquals(emptySet(), Routine.learnedHours(Moment.Freelance, i))
        assertEquals(emptySet(), Routine.learnedHours(Moment.Study, i))
        assertFalse(mail.key in Routine.damped(i.copy(settings = settings(Moment.Work)), null))
        // picked for the moment, it does
        assertEquals(setOf(21), Routine.learnedHours(Moment.Freelance, i.copy(settings = s.with(Moment.Freelance) { it.copy(picks = listOf(mail.key)) })))
    }

    @Test fun learnedHoursForStudy() {
        val s = settings(Moment.Study) { it.with(Moment.Study) { m -> m.copy(schedule = Schedule(Schedule.EVERY_DAY, 6, 12)) } }
        val tenPm = monday10.withHour(22)
        // Anki at 22 on three days: not yet
        var log = ActivityLog()
        for (d in 1..3L) log = log.open(anki, tenPm.minusDays(d))
        assertNull(Routine.decide(input(tenPm, s, log)))
        // a fourth day: 22 is a study hour now
        log = log.open(anki, tenPm.minusDays(9))
        assertEquals(setOf(22), Routine.learnedHours(Moment.Study, input(tenPm, s, log)))
        assertEquals(Moment.Study, Routine.decide(input(tenPm, s, log))?.moment)
        // days older than four weeks don't count
        var old = ActivityLog()
        for (d in 29..33L) old = old.open(anki, tenPm.minusDays(d))
        assertEquals(emptySet(), Routine.learnedHours(Moment.Study, input(tenPm, s, old)))
        // with learned hours off, only the schedule
        val off = s.with(Moment.Study) { it.copy(learned = false) }
        assertNull(Routine.decide(input(tenPm, off, log)))
        // a game at 22 on many days teaches Study nothing
        var games = ActivityLog()
        for (d in 1..10L) games = games.open(game, tenPm.minusDays(d), 3)
        assertEquals(emptySet(), Routine.learnedHours(Moment.Study, input(tenPm, s, games)))
    }

    @Test fun notNowHidesUntilTheWindowEndsAndThreeMakeItQuiet() {
        val s = settings(Moment.Work)
        val i = input(s = s)
        val q = Routine.notNow(i, Moment.Work)
        assertEquals(localMinutes(monday10.withHour(18)), q.snoozed[Moment.Work])
        assertNull(Routine.decide(input(s = s, quiet = q)))
        assertEquals(Moment.Work, Routine.decide(input(monday10.withHour(18).minusMinutes(1).plusDays(1), s, quiet = q))?.moment)
        // Move and Listen: two hours
        val m = Routine.notNow(input(s = s, moving = true), Moment.Move)
        assertEquals(localMinutes(monday10) + 120, m.snoozed[Moment.Move])
        // three Not now at ten on three days: Work stays quiet at ten, not at eleven
        var quiet = Quiet()
        for (d in 3 downTo 1L) quiet = Routine.notNow(input(monday10.minusDays(d * 7), s, quiet = quiet), Moment.Work)
        assertTrue(Routine.quieted(Moment.Work, input(s = s, quiet = quiet)))
        assertNull(Routine.decide(input(s = s, quiet = quiet)))
        assertEquals(Moment.Work, Routine.decide(input(monday10.withHour(11), s, quiet = quiet))?.moment)
        assertEquals(listOf(10), Routine.quietHours(Moment.Work, quiet, localMinutes(monday10)))
        // an app opened from Work's row at ten since then: no longer quiet
        val opened = Routine.openedFromRow(quiet, Moment.Work, monday10.minusDays(2))
        assertFalse(Routine.quieted(Moment.Work, input(s = s, quiet = opened)))
        // presses older than 60 days are forgotten
        assertFalse(Routine.quieted(Moment.Work, input(monday10.plusDays(70), s, quiet = quiet)))
        // reset
        assertFalse(Routine.quieted(Moment.Work, input(s = s, quiet = Routine.forgetNotNow(quiet, Moment.Work))))
    }

    @Test fun appsOfAMomentNeverFillWithDistractions() {
        val s = settings(Moment.Work)
        // games and Instagram opened all day long, on work hours too
        var log = ActivityLog()
        for (d in 1..10L) log = log.open(game, monday10.minusDays(d), 8).open(insta, monday10.minusDays(d), 8)
        val shown = Routine.decide(input(s = s, log = log))!!
        assertEquals(Moment.Work, shown.moment)
        assertEquals(setOf(teams.key, outlook.key), shown.apps.toSet())
        assertFalse(game.key in shown.scores || insta.key in shown.scores)
        // unless picked
        val picked = s.with(Moment.Work) { it.copy(picks = listOf(insta.key)) }
        assertEquals(insta.key, Routine.decide(input(s = picked, log = log))!!.apps.first())
    }

    @Test fun anAppClearlyTiedToTheMomentJoinsIt() {
        val s = settings(Moment.Work)
        var log = ActivityLog()
        // "tool" mostly in work hours, five opens over three days; Keep as often in and out of work
        for (d in 1..3L) log = log.open(tool, monday10.minusDays(7 * d), 2).open(keep, monday10.minusDays(7 * d), 2).open(keep, monday10.minusDays(7 * d).withHour(20), 2)
        log = log.open(game, monday10.withHour(21).minusDays(7), 10)
        val tied = Routine.tied(Moment.Work, input(s = s, log = log))
        assertTrue(tool.key in tied)
        assertFalse(keep.key in tied) // as much outside work as in it: not twice its usual share
        assertTrue(tool.key in Routine.decide(input(s = s, log = log))!!.apps)
        // only four opens: not yet
        val few = ActivityLog().open(tool, monday10.minusDays(7), 2).open(tool, monday10.minusDays(14), 1).open(tool, monday10.minusDays(21), 1).open(game, monday10.withHour(21), 5)
        assertFalse(tool.key in Routine.tied(Moment.Work, input(s = s, log = few)))
        // a productivity app joins only once it has been opened in the moment
        assertFalse(calc.key in Routine.apps(Moment.Work, input(s = s)).scores)
        assertTrue(calc.key in Routine.apps(Moment.Work, input(s = s, log = ActivityLog().open(calc, monday10.minusDays(7)))).scores)
    }

    @Test fun picksFirstThenEvidenceOverTheRecommendation() {
        val s = settings(Moment.Work)
        // with no evidence, both work apps come from the catalogue alone
        assertEquals(setOf(teams.key, outlook.key), Routine.apps(Moment.Work, input(s = s)).apps.toSet())
        var log = ActivityLog()
        for (d in 1..6L) log = log.open(outlook, monday10.minusDays(d), 3)
        assertEquals(listOf(outlook.key, teams.key), Routine.apps(Moment.Work, input(s = s, log = log)).apps)
        val picked = s.with(Moment.Work) { it.copy(picks = listOf(teams.key)) }
        assertEquals(listOf(teams.key, outlook.key), Routine.apps(Moment.Work, input(s = picked, log = log)).apps)
        // never: removed from the moment, kept out of suggestions, pinned
        val removed = s.with(Moment.Work) { it.copy(removed = listOf(outlook.key)) }
        assertEquals(listOf(teams.key), Routine.apps(Moment.Work, input(s = removed, log = log)).apps)
        assertEquals(listOf(teams.key), Routine.apps(Moment.Work, input(s = s, log = log, hidden = setOf(outlook.key))).apps)
        assertEquals(listOf(teams.key), Routine.apps(Moment.Work, input(s = s, log = log, pinned = setOf(outlook.key))).apps)
        // never the launcher itself
        val self = RoutineInput(monday10, s, listOf(RoutineApp("dev.orbit.launcher/.L#0", "dev.orbit.launcher", Catalogue.CATEGORY_PRODUCTIVITY), teams), self = "dev.orbit.launcher")
        assertEquals(listOf(teams.key), Routine.apps(Moment.Work, self).apps)
    }

    @Test fun atMostFiveAndTheyHoldTheirPlaces() {
        val many = (1..9).map { RoutineApp("com.spotify.music$it/.M#0", "com.example.music$it", Catalogue.CATEGORY_AUDIO) }
        var log = ActivityLog()
        many.forEachIndexed { i, a -> log = log.open(a, monday10.minusDays(1), i + 1, headphones = true) }
        val i = RoutineInput(monday10.withHour(20), settings(), many, log, headphones = true)
        val first = Routine.decide(i)!!
        assertEquals(Moment.Listen, first.moment)
        assertEquals(Routine.SIZE, first.apps.size)
        assertEquals(many.takeLast(5).reversed().map { it.key }, first.apps)
        // what is on screen keeps its order while it still belongs
        val held = Routine.decide(i, first.copy(apps = first.apps.reversed()))!!
        assertEquals(first.apps.reversed(), held.apps)
    }

    @Test fun moveAndListenGoByWhatWasOpenedThen() {
        var log = ActivityLog()
        for (d in 1..4L) log = log.open(keep, monday10.minusDays(d).withHour(8), 2, moving = true).open(tool, monday10.minusDays(d).withHour(8), 3)
        val i = input(monday10.withHour(8), log = log, moving = true)
        val shown = Routine.decide(i)!!
        assertEquals(Moment.Move, shown.moment)
        assertEquals(keep.key, shown.apps.first()) // opened while walking
        assertTrue(spotify.key in shown.apps) // the recommendation
        assertFalse(tool.key in shown.apps) // never opened while walking
    }

    @Test fun keepWorkOutOfFreeTime() {
        val s = settings(Moment.Work)
        val evening = input(monday10.withHour(20), s)
        assertEquals(setOf(teams.key, outlook.key), Routine.damped(evening, null))
        assertEquals(emptySet(), Routine.damped(input(s = s), null)) // at work
        assertEquals(emptySet(), Routine.damped(input(monday10.withHour(20), s.copy(keepWorkOut = false)), null))
        assertEquals(emptySet(), Routine.damped(input(monday10.withHour(20), settings()), null)) // no Work set up
        // the damped apps fall behind in the six, a waiting notification still lifts them
        val now = 29_000_000L
        val history = (listOf(teams, spotify)).fold(dev.orbit.launcher.apps.History()) { h, a -> Suggest.launched(h, a.key, now - 2000, 3).let { x -> Suggest.launched(x, a.key, now - 2000, 3) } }
        val candidates = listOf(teams, spotify).map { Suggest.Candidate(it.key, it.pkg) }
        val plain = Suggest.scores(Suggest.Input(now, 5, candidates, history))
        assertEquals(plain.getValue(teams.key), plain.getValue(spotify.key), 1e-9)
        val damped = Suggest.scores(Suggest.Input(now, 5, candidates, history, damped = Routine.damped(evening, null)))
        assertTrue(damped.getValue(teams.key) < damped.getValue(spotify.key) * 0.5)
        assertTrue(damped.getValue(teams.key) > 0)
        val noted = Suggest.scores(Suggest.Input(now, 5, candidates, history, notes = mapOf(teams.pkg to dev.orbit.launcher.apps.AppNotes(1, now, false)), damped = Routine.damped(evening, null)))
        assertTrue(noted.getValue(teams.key) > noted.getValue(spotify.key))
    }

    @Test fun theMomentFeedsTheSix() {
        val shown = Routine.decide(input(s = settings(Moment.Work)))!!
        val boost = Routine.boost(shown, settings(Moment.Work))
        assertTrue(boost.values.all { it in 0.0..1.0 })
        val now = 29_000_000L
        val s = Suggest.scores(Suggest.Input(now, 2, listOf(teams, game).map { Suggest.Candidate(it.key, it.pkg) }, moment = boost))
        assertTrue(s.getValue(teams.key) > Suggest.MIN_SCORE)
        assertEquals(0.0, s.getValue(game.key))
    }

    @Test fun setupResults() {
        val skipped = Setup.skip(RoutineSettings())
        assertTrue(skipped.setupDone)
        assertTrue(Moment.SCHEDULED.none { skipped.on(it) })
        assertTrue(skipped.on(Moment.Move) && skipped.on(Moment.Listen))
        assertFalse(skipped.learnAll)
        val night = Presets.WORK.first { it.id == "night" }.schedule
        val answered = Setup.answer(RoutineSettings(), SetupAnswers(work = night, study = Presets.STUDY[2].schedule, listen = false, learnAll = true))
        assertTrue(answered.setupDone && answered.on(Moment.Work) && answered.on(Moment.Study) && !answered.on(Moment.Freelance))
        assertEquals(night, answered.of(Moment.Work).schedule)
        assertFalse(answered.on(Moment.Listen))
        assertTrue(answered.on(Moment.Move))
        assertTrue(answered.learnAll)
        // a new install and an update both start with the questions still to ask
        assertFalse(RoutineSettings().setupDone)
        assertFalse(RoutineCodec.decode(null).setupDone)
    }

    @Test fun settingsRoundTripAndGarbage() {
        val s = settings(Moment.Work, Moment.Freelance) {
            it.with(Moment.Work) { w -> w.copy(schedule = Schedule(setOf(DayOfWeek.MONDAY, DayOfWeek.SUNDAY), 22, 6), picks = listOf("a/b#0", "c d/e#0"), removed = listOf("x/y#0")) }
                .with(Moment.Study) { m -> m.copy(learned = false) }
                .copy(places = listOf(Place("0123456789abcdef0123456789abcdef", PlaceKind.Work, "Office 2")), workPlaces = setOf(PlaceKind.Work), keepWorkOut = false, learnAll = true)
        }
        assertEquals(s, RoutineCodec.decode(RoutineCodec.encode(s)))
        assertEquals(RoutineSettings(), RoutineCodec.decode("garbage"))
        assertEquals(RoutineSettings(), RoutineCodec.decode(""))
        val broken = RoutineCodec.decode("v 1\nsetup 1\nm work 1 12x 25 6 1\nm nope 1 1 1 1 1\npick work\nplace home zz Home\nplace mars 0123456789abcdef x\nm study 1\nworkplaces home,,mars")
        assertTrue(broken.setupDone)
        assertEquals(RoutineSettings().of(Moment.Work), broken.of(Moment.Work)) // hour 25: the line is skipped
        assertEquals(emptyList(), broken.places)
        assertEquals(setOf(PlaceKind.Home), broken.workPlaces)
        // never throws on anything
        listOf("v 1\n\u0000", "v 1\nm", "v 1\nplace", "v 1\npick", "v 1\nm work 1 1234567 0 0", "\n\n\n").forEach { RoutineCodec.decode(it) }
        // picks are capped
        val many = "v 1\n" + (1..20).joinToString("\n") { "pick work k$it" }
        assertEquals(RoutineCodec.MAX_PICKS, RoutineCodec.decode(many).of(Moment.Work).picks.size)
        assertEquals(MomentSetting(on = true, schedule = Schedule(Schedule.EVERY_DAY, 0, 0)), RoutineSettings().of(Moment.Move))
    }

    @Test fun withoutRoomForItsRowAMomentsAppsLeadTheSix() {
        fun free(pinned: List<String>, suggested: List<String>, moment: List<String>) = dev.orbit.launcher.home.freePlaces(pinned, suggested, moment) { it }
        assertEquals(listOf("m1", "m2", "s1"), free(listOf("p"), listOf("s1", "m2"), listOf("p", "m1", "m2")))
        assertEquals(listOf("s1", "s2"), free(listOf("p1", "p2", "p3", "p4"), listOf("s1", "s2", "s3"), emptyList()))
    }

    // ---- Out and about

    private val gpay = RoutineApp("com.google.android.apps.nbu.paisa.user/.Main#0", "com.google.android.apps.nbu.paisa.user")
    private val dialer = RoutineApp("com.example.dialer/.Main#0", "com.example.dialer")
    private val uber = RoutineApp("com.ubercab/.Main#0", "com.ubercab")
    private val home = Place("aaaaaaaa", PlaceKind.Home, "Home")
    private val office = Place("bbbbbbbb", PlaceKind.Work, "Work")

    private fun outInput(place: String?, now: LocalDateTime = monday10.withHour(20), homeSeen: Long = 0, s: RoutineSettings = settings { it.copy(places = listOf(home, office)) },
                         moving: Boolean = false) =
        RoutineInput(now, s, apps + listOf(gpay, dialer, uber), moving = moving, place = place, self = "dev.orbit.launcher", homeSeen = homeSeen, phoneApps = setOf(dialer.pkg))

    @Test fun outNeedsAHomeAndBeingOffEveryMarkedNetwork() {
        assertFalse(outInput(place = null, s = settings()).away) // no Home marked: never out
        assertTrue(outInput(place = null).away) // mobile data
        assertTrue(outInput(place = "cccccccc").away) // a café
        assertFalse(outInput(place = home.id).away)
        assertFalse(outInput(place = office.id).away)
        val shown = Routine.decide(outInput(place = null))
        assertEquals(Moment.Out, shown?.moment)
        // paying first, then the phone's own dialer, then a ride
        assertEquals(listOf(gpay.key, dialer.key), shown!!.apps.take(2))
        assertTrue(uber.key in shown.apps)
        assertNull(Routine.decide(outInput(place = home.id)))
    }

    @Test fun justLeftHomeBeatsEveryOtherMoment() {
        val t = monday10.withHour(20)
        assertEquals(Moment.Move, Routine.decide(outInput(place = null, moving = true, homeSeen = localMinutes(t) - 300))?.moment)
        assertEquals(Moment.Out, Routine.decide(outInput(place = null, moving = true, homeSeen = localMinutes(t) - 10))?.moment)
        // Work's hours win over a plain Out and about, not over just leaving
        val work = settings(Moment.Work) { it.copy(places = listOf(home)) }
        assertEquals(Moment.Work, Routine.decide(outInput(place = null, now = monday10, s = work))?.moment)
        assertEquals(Moment.Out, Routine.decide(outInput(place = null, now = monday10, s = work, homeSeen = localMinutes(monday10) - 5))?.moment)
    }

    @Test fun outLearnsFromWhatIsOpenedAway() {
        var log = ActivityLog()
        repeat(6) { d -> log = Activity.record(log, tool.key, monday10.withHour(20).minusDays(d.toLong() + 1), moving = false, headphones = false, away = true) }
        val shown = Routine.decide(outInput(place = null).copy(log = log))!!
        assertTrue(tool.key in shown.apps)
        assertEquals(log, dev.orbit.launcher.routine.ActivityCodec.decode(dev.orbit.launcher.routine.ActivityCodec.encode(log), Routine.today(monday10)))
    }

    @Test fun widgetSlotsRoundTrip() {
        val list = listOf(dev.orbit.launcher.home.WidgetSlot(5, 180), dev.orbit.launcher.home.WidgetSlot(9, 96))
        assertEquals(list, dev.orbit.launcher.home.WidgetCodec.decode(dev.orbit.launcher.home.WidgetCodec.encode(list)))
        assertEquals(listOf(dev.orbit.launcher.home.WidgetSlot(3, dev.orbit.launcher.home.WidgetCodec.MAX_HEIGHT)),
            dev.orbit.launcher.home.WidgetCodec.decode("3 99999\n3 10\nx 5\n-1 100"))
    }
}
