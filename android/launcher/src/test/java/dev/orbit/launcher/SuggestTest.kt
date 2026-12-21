// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import dev.orbit.launcher.apps.AppHistory
import dev.orbit.launcher.apps.AppNotes
import dev.orbit.launcher.apps.Follow
import dev.orbit.launcher.apps.History
import dev.orbit.launcher.apps.HistoryCodec
import dev.orbit.launcher.apps.NoteSignal
import dev.orbit.launcher.apps.Seen
import dev.orbit.launcher.apps.Suggest
import dev.orbit.launcher.apps.Suggest.Candidate
import java.time.LocalDateTime
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** The suggestions' arithmetic, on a clock the test holds: minutes since 1970, started on a Monday at 09:00. */
class SuggestTest {
    private val day = 1440L
    private val monday9 = 29_000_000L / day * day + 4 * day + 9 * 60 // 1970-01-01 was a Thursday
    private val weekdayMorning = Suggest.slot(9, weekend = false)
    private val names = ("abcdefghijklmnop").map { it.toString() }
    private val apps = names.map { Candidate(it, "pkg.$it") }

    private fun input(now: Long, history: History = History(), slot: Int = weekdayMorning, notes: Map<String, AppNotes> = emptyMap(),
                      hidden: Set<String> = emptySet(), apps: List<Candidate> = this.apps) = Suggest.Input(now, slot, apps, history, notes, hidden, self = "dev.orbit.launcher")

    private fun History.open(key: String, at: Long, slot: Int = weekdayMorning, times: Int = 1): History {
        var h = this
        repeat(times) { h = Suggest.launched(h, key, at, slot) }
        return h
    }

    @Test fun theClockIsWhereTheTestThinksItIs() {
        val monday = LocalDateTime.of(2025, 2, 17, 9, 30)
        assertEquals(weekdayMorning, Suggest.slot(monday))
        assertEquals(Suggest.slot(9, weekend = true), Suggest.slot(monday.plusDays(5)))
        assertEquals(Suggest.slot(9, weekend = true), Suggest.slot(monday.plusDays(6)))
        assertEquals((0 until Suggest.SLOTS).toSet(), (0..23).flatMap { h -> listOf(Suggest.slot(h, false), Suggest.slot(h, true)) }.toSet())
        assertEquals(Suggest.slot(8, false), Suggest.slot(11, false))
        assertFalse(Suggest.slot(11, false) == Suggest.slot(12, false))
    }

    @Test fun coldStartSuggestsNothing() {
        assertEquals(emptyList(), Suggest.top(input(monday9)))
        assertTrue(Suggest.scores(input(monday9)).values.all { it == 0.0 })
    }

    @Test fun launchesAlone() {
        // a different slot from "now", and more than an hour ago, so habit and sequence stay out of it
        val evening = Suggest.slot(20, false)
        val h = History().open("a", monday9 - 2 * day, evening, 6).open("b", monday9 - 2 * day, evening, 2).open("c", monday9 - 2 * day, evening, 1)
        assertEquals(listOf("a", "b", "c"), Suggest.top(input(monday9, h)))
        val s = Suggest.scores(input(monday9, h))
        assertTrue(s.getValue("a") > s.getValue("b") && s.getValue("b") > s.getValue("c") && s.getValue("c") > Suggest.MIN_SCORE)
        assertTrue(s.getValue("a") <= Suggest.W_LAUNCH)
        assertEquals(0.0, s.getValue("d"))
    }

    @Test fun lastWeekCountsMoreThanLastMonth() {
        val evening = Suggest.slot(20, false)
        val h = History().open("old", monday9 - 30 * day, evening, 6).open("new", monday9 - 3 * day, evening, 3)
        val all = listOf(Candidate("old", "p.old"), Candidate("new", "p.new"))
        assertEquals(listOf("new", "old"), Suggest.top(input(monday9, h, apps = all)))
        // a launch is worth half after a week
        assertEquals(3.0, Suggest.fade(6.0, 7 * day, Suggest.LAUNCH_HALF), 1e-9)
        assertEquals(6.0, Suggest.fade(6.0, -500, Suggest.LAUNCH_HALF)) // a clock set back fades nothing and boosts nothing
        // and one launch a couple of months ago isn't a suggestion any more
        val once = History().open("a", monday9 - 60 * day, evening)
        assertEquals(emptyList(), Suggest.top(input(monday9, once)))
        assertEquals(listOf("a"), Suggest.top(input(monday9 - 59 * day, once)))
    }

    @Test fun scoresFadeAsTheClockRuns() {
        val h = History().open("a", monday9, Suggest.slot(20, false), 4)
        val at = { days: Long -> Suggest.scores(input(monday9 + days * day, h)).getValue("a") }
        assertTrue(at(1) > at(7) && at(7) > at(30) && at(30) > at(90))
        assertTrue(at(90) < Suggest.MIN_SCORE)
    }

    @Test fun habitFollowsThePartOfTheWeek() {
        val weekendMorning = Suggest.slot(9, weekend = true)
        var h = History()
        // four weeks: "work" on weekday mornings, "play" on weekend mornings, each ten times, ending on the same day
        for (week in 4 downTo 1) {
            h = h.open("work", monday9 - week * 7 * day, weekdayMorning, 5).open("play", monday9 - week * 7 * day, weekendMorning, 5)
        }
        val all = listOf(Candidate("work", "p.work"), Candidate("play", "p.play"))
        assertEquals(listOf("work", "play"), Suggest.top(input(monday9, h, weekdayMorning, apps = all)))
        assertEquals(listOf("play", "work"), Suggest.top(input(monday9, h, weekendMorning, apps = all)))
        // in an hour band neither was opened in, habit says nothing: the two are level
        val night = Suggest.scores(input(monday9, h, Suggest.slot(2, false), apps = all))
        assertEquals(night.getValue("work"), night.getValue("play"), 1e-9)
    }

    @Test fun aFewLaunchesAreNotAHabit() {
        val evening = Suggest.slot(20, false)
        val one = History().open("a", monday9 - 2 * day, weekdayMorning, 1).open("p", monday9 - 2 * day, evening, 1)
        val many = History().open("a", monday9 - 2 * day, weekdayMorning, 20).open("p", monday9 - 2 * day, evening, 20)
        val habit = { h: History -> Suggest.scores(input(monday9, h)).let { it.getValue("a") - it.getValue("p") } }
        // the only app ever opened in this slot: a small share after one launch, most of the weight after twenty
        assertTrue(habit(one) < 0.2 * Suggest.W_HABIT, "${habit(one)}")
        assertTrue(habit(many) > 0.6 * Suggest.W_HABIT, "${habit(many)}")
    }

    @Test fun whatUsuallyFollowsTheAppJustLeft() {
        val evening = Suggest.slot(20, false)
        var h = History()
        // camera then gallery, five evenings running; mail on its own, more often than either
        for (d in 6 downTo 2) h = h.open("mail", monday9 - d * day - 300, evening, 2).open("camera", monday9 - d * day, evening).open("gallery", monday9 - d * day + 2, evening)
        val all = listOf("mail", "camera", "gallery", "other").map { Candidate(it, "p.$it") }
        assertEquals(setOf("gallery"), h.follows.getValue("camera").keys)
        assertNull(h.follows["mail"]) // camera came five hours after mail: not a sequence
        // long after the last app: the sequence says nothing
        val idle = Suggest.scores(input(monday9, h, apps = all))
        // just after opening the camera: gallery moves up, past the more used mail
        val after = h.open("camera", monday9, evening)
        val now = Suggest.scores(input(monday9 + 3, after, apps = all))
        assertTrue(idle.getValue("mail") > idle.getValue("gallery"))
        assertTrue(now.getValue("gallery") > now.getValue("mail"), "$now")
        assertTrue(now.getValue("gallery") - idle.getValue("gallery") > 0.4 * Suggest.W_FOLLOW)
        // an hour and more later it has worn off
        val later = Suggest.scores(input(monday9 + Suggest.FOLLOW_WINDOW + 1, after, apps = all))
        assertTrue(later.getValue("mail") > later.getValue("gallery"))
        // opening the same app twice is not a sequence, and at most a few followers are kept
        assertNull(History().open("a", monday9).open("a", monday9 + 1).follows["a"])
        var wide = History()
        for (n in names) wide = wide.open("hub", monday9, evening).open(n, monday9, evening)
        assertEquals(Suggest.MAX_FOLLOWERS, wide.follows.getValue("hub").size)
    }

    @Test fun aWaitingNotificationIsAStrongBoostThatWearsOff() {
        val evening = Suggest.slot(20, false)
        val h = History().open("a", monday9 - day, evening, 30).open("b", monday9 - day, evening, 1)
        val note = { age: Long, count: Int, quiet: Boolean -> mapOf("pkg.b" to AppNotes(count, monday9 - age, quiet)) }
        assertEquals(listOf("a", "b"), Suggest.top(input(monday9, h)))
        assertEquals(listOf("b", "a"), Suggest.top(input(monday9, h, notes = note(2, 1, false))))
        // a never-opened app with a notification is suggested too
        assertEquals(listOf("c"), Suggest.top(input(monday9, notes = mapOf("pkg.c" to AppNotes(1, monday9, false)))))
        val boost = { age: Long, count: Int, quiet: Boolean -> Suggest.scores(input(monday9, notes = note(age, count, quiet))).getValue("b") }
        assertEquals(boost(0, 1, false) / 2, boost(60, 1, false), 1e-9)
        assertTrue(boost(0, 3, false) > boost(0, 1, false))
        assertEquals(Suggest.W_NOTE, boost(0, 50, false), 1e-9)
        assertTrue(boost(24 * 60, 1, false) < Suggest.MIN_SCORE) // yesterday's notification suggests nothing
        // music, a download, a service: no boost at all
        assertEquals(0.0, boost(0, 4, true))
        assertEquals(listOf("a", "b"), Suggest.top(input(monday9, h, notes = note(0, 4, true))))
    }

    @Test fun aNewAppGetsASmallBoostUntilItIsOpened() {
        val fresh = apps + Candidate("new", "pkg.new", installed = monday9 - 60) + Candidate("older", "pkg.older", installed = monday9 - 3 * day)
        assertEquals(listOf("new"), Suggest.top(input(monday9, apps = fresh)))
        val s = Suggest.scores(input(monday9, apps = fresh)).getValue("new")
        assertTrue(s > Suggest.MIN_SCORE && s <= Suggest.W_NEW)
        assertEquals(0.0, Suggest.scores(input(monday9 + 2 * day, apps = fresh)).getValue("new"))
        // small: one launch of another app yesterday is already more
        val h = History().open("a", monday9 - day, Suggest.slot(20, false), 3)
        assertEquals(listOf("a", "new"), Suggest.top(input(monday9, h, apps = fresh)))
        // once opened it is an app like any other
        val opened = Suggest.launched(History(), "new", monday9 - 30, Suggest.slot(20, false))
        val plain = Suggest.launched(History(), "a", monday9 - 30, Suggest.slot(20, false))
        assertEquals(Suggest.scores(input(monday9, plain)).getValue("a"), Suggest.scores(input(monday9, opened, apps = fresh)).getValue("new") -
            Suggest.W_FOLLOW * 0, 1e-9)
        // an install time in the future (a clock set back) is no boost
        assertEquals(0.0, Suggest.scores(input(monday9, apps = listOf(Candidate("x", "p.x", installed = monday9 + 500)))).getValue("x"))
    }

    @Test fun signalsAddUp() {
        val evening = Suggest.slot(20, false)
        val h = History().open("habit", monday9 - 7 * day, weekdayMorning, 8).open("lately", monday9 - day, evening, 8)
            .open("first", monday9 - day, evening, 3).open("then", monday9 - day + 1, evening, 3).open("first", monday9 - 5, evening)
        val all = listOf("habit", "lately", "first", "then", "noted", "new", "never").map { Candidate(it, "p.$it", installed = if (it == "new") monday9 - 100 else 0) }
        val notes = mapOf("p.noted" to AppNotes(1, monday9 - 10, false), "p.never" to AppNotes(1, monday9 - 10, true))
        val s = Suggest.scores(input(monday9, h, notes = notes, apps = all))
        val top = Suggest.top(input(monday9, h, notes = notes, apps = all))
        assertEquals(6, top.size)
        assertEquals(listOf("habit", "noted"), top.take(2)) // a waiting notification passes all but the strongest habit of this hour
        assertTrue(s.getValue("noted") > s.getValue("lately"))
        assertEquals("new", top.last())             // a new app trails everything with a reason
        assertFalse("never" in top)                 // nothing speaks for it
        assertTrue(s.getValue("habit") > s.getValue("lately") * 0.9) // an old habit holds against fresher use in its own hour
        assertTrue(s.getValue("then") > Suggest.scores(input(monday9 + 2 * 60, h, notes = notes, apps = all)).getValue("then"))
        // the same inputs, the same answer
        assertEquals(top, Suggest.top(input(monday9, h, notes = notes, apps = all.reversed())))
        assertEquals(s, Suggest.scores(input(monday9, h, notes = notes, apps = all)))
    }

    @Test fun onlySixAndTheyDoNotFlicker() {
        val evening = Suggest.slot(20, false)
        var h = History()
        names.take(8).forEachIndexed { i, n -> h = h.open(n, monday9 - day, evening, 16 - i) }
        val first = Suggest.top(input(monday9, h))
        assertEquals(listOf("a", "b", "c", "d", "e", "f"), first)
        // "g" overtakes "f" by a hair: nothing moves
        val hair = h.open("g", monday9 - day, evening, 2)
        val s = Suggest.scores(input(monday9, hair))
        assertTrue(s.getValue("g") > s.getValue("f") && s.getValue("g") - s.getValue("f") < Suggest.STAY)
        assertEquals(first, Suggest.top(input(monday9, hair), previous = first))
        // without what is on screen it would have been swapped in
        assertTrue("g" in Suggest.top(input(monday9, hair)))
        // a clear win takes the place of the one that leaves; everyone else stays put
        val clear = mapOf("pkg.h" to AppNotes(2, monday9, false))
        assertEquals(listOf("a", "b", "c", "d", "e", "h"), Suggest.top(input(monday9, hair, notes = clear), previous = first))
        // the order on screen is kept even when the scores' order changed
        val shuffled = listOf("f", "e", "d", "c", "b", "a")
        assertEquals(shuffled, Suggest.top(input(monday9, h), previous = shuffled))
        // one that is gone leaves its place to the next best, the rest don't slide
        assertEquals(listOf("a", "b", "g", "d", "e", "f"), Suggest.top(input(monday9, h, hidden = setOf("c")), previous = first))
        // fewer than six left: the row closes up in order
        val few = apps.filter { it.key in setOf("a", "c", "f") }
        assertEquals(listOf("a", "c", "f"), Suggest.top(input(monday9, h, apps = few), previous = first))
        assertEquals(listOf("a", "b"), Suggest.top(Suggest.scores(input(monday9, h)), previous = first, size = 2))
    }

    @Test fun neverTheHiddenTheUninstalledOrTheLauncher() {
        val evening = Suggest.slot(20, false)
        val h = History().open("a", monday9 - day, evening, 9).open("b", monday9 - day, evening, 5).open("gone", monday9 - day, evening, 20).open("me", monday9 - day, evening, 20)
        val listed = apps + Candidate("me", "dev.orbit.launcher")
        val notes = mapOf("pkg.a" to AppNotes(3, monday9, false), "dev.orbit.launcher" to AppNotes(1, monday9, false), "pkg.gone" to AppNotes(1, monday9, false))
        assertEquals(listOf("a", "b"), Suggest.top(input(monday9, h, apps = listed)))
        assertEquals(listOf("b"), Suggest.top(input(monday9, h, notes = notes, hidden = setOf("a"), apps = listed), previous = listOf("a", "gone", "me", "b")))
        // forgetting an uninstalled app takes its counters and its sequences along
        val seq = h.open("a", monday9, evening).open("gone", monday9 + 1, evening).open("b", monday9 + 2, evening)
        val pruned = Suggest.prune(seq, setOf("a", "b", "me"))
        assertEquals(setOf("a", "b", "me"), pruned.apps.keys)
        assertTrue(pruned.follows.values.none { "gone" in it } && "gone" !in pruned.follows)
        assertEquals("b", pruned.lastKey)
        assertNull(Suggest.prune(seq, setOf("a", "gone")).lastKey)
        assertTrue(Suggest.prune(seq, seq.apps.keys) === seq) // nothing to forget: nothing rewritten
    }

    @Test fun historyStaysSmall() {
        var h = History()
        for (i in 1..Suggest.MAX_APPS + 40) h = Suggest.launched(h, "k$i", monday9 + i * 120L, i % Suggest.SLOTS)
        assertEquals(Suggest.MAX_APPS, h.apps.size)
        assertTrue("k${Suggest.MAX_APPS + 40}" in h.apps && "k1" !in h.apps) // the ones opened longest ago went
        // a thousand launches of one app are still two numbers and a few slots
        var one = History()
        for (i in 1..1000) one = Suggest.launched(one, "a", monday9 + i * 37L, Suggest.slot(((i * 37) / 60) % 24, false))
        assertEquals(1, one.apps.size)
        assertTrue(one.apps.getValue("a").slots.size <= Suggest.SLOTS)
        assertTrue(HistoryCodec.encode(one).length < 200)
    }

    @Test fun historyIsStoredAndReadBack() {
        val h = History(
            apps = linkedMapOf(
                "com.a/.Main#0" to AppHistory(3.125, mapOf(2 to 1.5, 9 to 0.25), 29_000_100),
                "odd key with spaces#10" to AppHistory(1.0, emptyMap(), 29_000_050),
                "com.c/.C#0" to AppHistory(0.0, mapOf(0 to 2.0), 28_000_000),
            ),
            follows = mapOf("com.a/.Main#0" to mapOf("com.c/.C#0" to Follow(2.5, 29_000_100), "odd key with spaces#10" to Follow(1.0, 29_000_000))),
            lastKey = "odd key with spaces#10", lastAt = 29_000_050,
        )
        assertEquals(h, HistoryCodec.decode(HistoryCodec.encode(h)))
        assertEquals(History(), HistoryCodec.decode(HistoryCodec.encode(History())))
        // what a real run of launches leaves is read back to the third decimal, and ranks the same
        var run = History()
        for (i in 1..40) run = Suggest.launched(run, names[i % 7], monday9 + i * 13L * 60, Suggest.slot((9 + i * 13) % 24, i % 5 == 0))
        val back = HistoryCodec.decode(HistoryCodec.encode(run))
        assertEquals(run.apps.keys, back.apps.keys)
        assertEquals(run.follows.mapValues { it.value.keys }, back.follows.mapValues { it.value.keys })
        assertEquals(run.lastKey, back.lastKey)
        run.apps.forEach { (k, v) -> assertEquals(v.score, back.apps.getValue(k).score, 0.001) }
        val now = monday9 + 41 * 13L * 60
        assertEquals(Suggest.top(input(now, run)), Suggest.top(input(now, back)))
    }

    @Test fun brokenOrForeignHistoryNeverThrows() {
        assertEquals(History(), HistoryCodec.decode(""))
        assertEquals(History(), HistoryCodec.decode("9\na 5 1 - k"))       // a version this build doesn't know
        assertEquals(History(), HistoryCodec.decode("\u0000￿\n\n  \nzzz"))
        val odd = HistoryCodec.decode(
            listOf("2", "a 100 2.5 3:1,99:4,x:1,4:-2,5:NaN k1", "a x 1 - broken", "a 100 -1 - negative", "a 100 1e99 - huge", "a 100 1", "a 100 1 - k1",
                "a 200 1 - k2", "f 0 6 150 2", "f 0 0 150 2", "f 0 1 150 2", "f 6 0 150 -3", "f 9 9 9 9", "f", "l 6 300", "l 44 1", "l x", "q what", "").joinToString("\n"),
        )
        assertEquals(mapOf("k1" to AppHistory(2.5, mapOf(3 to 1.0), 100), "k2" to AppHistory(1.0, emptyMap(), 200)), odd.apps)
        assertEquals(mapOf("k1" to mapOf("k2" to Follow(2.0, 150))), odd.follows) // line numbers still count the broken lines
        assertEquals("k2", odd.lastKey)
        assertEquals(300, odd.lastAt)
        // more than the bounds allow is cut on the way in
        val many = "2\n" + (1..Suggest.MAX_APPS + 30).joinToString("\n") { "a 100 1 - k$it" } + "\n" + (1..20).joinToString("\n") { "f 0 $it 100 1" }
        val cut = HistoryCodec.decode(many)
        assertEquals(Suggest.MAX_APPS, cut.apps.size)
        assertEquals(Suggest.MAX_FOLLOWERS, cut.follows.getValue("k1").size)
    }

    @Test fun whatEarlierVersionsKeptIsCarriedOver() {
        // "count day key" per line, as Orbit Launcher stored it before suggestions
        val old = "3 20000 com.a/.Main#0\n40 19990 odd key with spaces#10\nx 5 k\n-1 5 j\n3 -2 j\n4 4\n\n"
        val h = HistoryCodec.decode(null, old)
        assertEquals(setOf("com.a/.Main#0", "odd key with spaces#10"), h.apps.keys)
        assertEquals(AppHistory(3.0, emptyMap(), 20_000L * 1440 + 720), h.apps.getValue("com.a/.Main#0"))
        assertEquals(HistoryCodec.OLD_COUNT_CAP.toDouble(), h.apps.getValue("odd key with spaces#10").score)
        assertTrue(h.follows.isEmpty() && h.lastKey == null)
        // both are suggestions straight away: the one used far more first, though its last launch is ten days older
        val all = h.apps.keys.map { Candidate(it, it) }
        assertEquals(listOf("odd key with spaces#10", "com.a/.Main#0"), Suggest.top(input(20_001L * 1440, h, apps = all)))
        // and they fade like anything else
        assertEquals(emptyList(), Suggest.top(input(20_120L * 1440, h, apps = all)))
        // once the new history exists, the old value is not looked at again
        assertEquals(History(), HistoryCodec.decode(HistoryCodec.encode(History()), old))
        assertEquals(History(), HistoryCodec.decode(null, null))
        assertEquals(h, HistoryCodec.decode(HistoryCodec.encode(h), "9 9 other"))
    }

    @Test fun notificationsBoilDownToOneLinePerApp() {
        val t = monday9
        // posted
        assertEquals(mapOf("chat" to AppNotes(1, t, false)), NoteSignal.fold(listOf(Seen("chat", t))))
        // not marked as from a person (many apps mark nothing): a dot, but no place in "Needs you"
        assertEquals(mapOf("bank" to AppNotes(1, t, quiet = false, personal = false)), NoteSignal.fold(listOf(Seen("bank", t, personal = false))))
        // marked as an offer: neither
        assertEquals(mapOf("shop" to AppNotes(1, t, true)), NoteSignal.fold(listOf(Seen("shop", t, personal = false, offer = true))))
        // an offer beside a message: the message counts
        assertEquals(mapOf("shop" to AppNotes(1, t, false)), NoteSignal.fold(listOf(Seen("shop", t + 1, personal = false, offer = true), Seen("shop", t))))
        assertEquals(mapOf("chat" to AppNotes(2, t + 5, false), "mail" to AppNotes(1, t + 1, false)),
            NoteSignal.fold(listOf(Seen("chat", t), Seen("mail", t + 1), Seen("chat", t + 5))))
        // removed: what is no longer showing is no longer counted
        assertEquals(mapOf("mail" to AppNotes(1, t + 1, false)), NoteSignal.fold(listOf(Seen("mail", t + 1))))
        assertEquals(emptyMap(), NoteSignal.fold(emptyList()))
        // ongoing or silent: known, but quiet
        assertEquals(mapOf("music" to AppNotes(1, t, true)), NoteSignal.fold(listOf(Seen("music", t, ongoing = true))))
        assertEquals(mapOf("weather" to AppNotes(1, t, true)), NoteSignal.fold(listOf(Seen("weather", t, silent = true))))
        // a message beside the same app's ongoing notification still alerts, and only it is counted
        assertEquals(mapOf("chat" to AppNotes(1, t + 2, false)), NoteSignal.fold(listOf(Seen("chat", t + 9, ongoing = true), Seen("chat", t + 2))))
        // a group's summary isn't counted beside its children, but alone it is
        assertEquals(mapOf("chat" to AppNotes(2, t + 3, false)), NoteSignal.fold(listOf(Seen("chat", t + 8, summary = true), Seen("chat", t + 3), Seen("chat", t))))
        assertEquals(mapOf("chat" to AppNotes(1, t + 8, false)), NoteSignal.fold(listOf(Seen("chat", t + 8, summary = true))))
        // the launcher's own are not looked at
        assertEquals(emptyMap(), NoteSignal.fold(listOf(Seen("dev.orbit.launcher", t), Seen("", t)), self = "dev.orbit.launcher"))
    }
}
