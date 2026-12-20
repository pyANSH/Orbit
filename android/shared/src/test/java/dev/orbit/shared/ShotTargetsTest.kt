// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** PROTOCOL 31.4 on the phone: the target list (migration, validation, dedupe) and the fan-out scheduling. */
class ShotTargetsTest {
    @Test
    fun migratesTheOldSinglePcOnceAndKeepsAStoredList() {
        assertEquals(listOf("pc:desk"), ShotTargets.migrate(null, "desk"))
        assertEquals(emptyList(), ShotTargets.migrate(null, null))
        // A stored list wins, even an empty one (the user turned it off after the migration).
        assertEquals(emptyList(), ShotTargets.migrate(emptyList(), "desk"))
        assertEquals(listOf("phone:p1"), ShotTargets.migrate(listOf("phone:p1"), "desk"))
        assertEquals(emptyList(), ShotTargets.migrate(null, "bad id"))
    }

    @Test
    fun cleanDropsMalformedAndDuplicates() {
        val raw = listOf("pc:a", "pc:a", "phone:a", "tv:x", "pc:", ":x", "nocolon", "phone:b\n", "pc:" + "x".repeat(200))
        assertEquals(listOf("pc:a", "phone:a"), ShotTargets.clean(raw))
        assertEquals(ShotTargets.MAX, ShotTargets.clean((1..40).map { "pc:$it" }).size)
        assertNull(ShotTargets.parse(null))
        assertEquals(ShotTargets.Target(ShotTargets.PHONE, "p:1"), ShotTargets.parse("phone:p:1"))
    }

    @Test
    fun resolveKeepsOnlyStillPairedDevicesOfTheRightKind() {
        val keys = listOf("pc:desk", "phone:pixel", "pc:gone", "phone:desk", "pc:pixel")
        val r = ShotTargets.resolve(keys, pcIds = setOf("desk"), phoneIds = setOf("pixel"))
        assertEquals(listOf("pc:desk", "phone:pixel"), r.map { it.key })
        assertTrue(r[1].isPhone)
    }

    @Test
    fun allIsEveryPairedDeviceOnce() {
        assertEquals(listOf("pc:desk", "pc:lap", "phone:pixel"), ShotTargets.all(listOf("desk", "lap", "desk"), listOf("pixel")))
        assertEquals(emptyList(), ShotTargets.all(emptyList(), emptyList()))
    }

    @Test
    fun toggleAndWithout() {
        var k = ShotTargets.toggle(emptyList(), "pc:a", true)
        k = ShotTargets.toggle(k, "phone:b", true)
        k = ShotTargets.toggle(k, "pc:a", true)
        assertEquals(listOf("pc:a", "phone:b"), k)
        assertEquals(listOf("phone:b"), ShotTargets.toggle(k, "pc:a", false))
        assertEquals(k, ShotTargets.toggle(k, "junk", true))
        assertEquals(listOf("pc:a"), ShotTargets.without(k, ShotTargets.PHONE, "b"))
        assertEquals(k, ShotTargets.without(k, ShotTargets.PC, "b")) // a PC "b" is not the phone "b"
    }

    @Test
    fun summary() {
        assertEquals("Off", ShotTargets.summary(emptyList()))
        assertEquals("Desk, Pixel", ShotTargets.summary(listOf("Desk", "Pixel")))
        assertEquals("Desk, Pixel + 2 more", ShotTargets.summary(listOf("Desk", "Pixel", "Laptop", "Tab")))
    }

    @Test
    fun eachTargetGetsAShotOnce() {
        val f = ShotFanout()
        assertEquals(listOf("pc:a", "phone:b"), f.offer("s1", listOf("pc:a", "phone:b", "pc:a"), 0))
        assertEquals(emptyList(), f.offer("s1", listOf("pc:a", "phone:b"), 1000))
        // A target added later still gets it once.
        assertEquals(listOf("pc:c"), f.offer("s1", listOf("pc:a", "pc:c"), 2000))
        assertEquals(3, f.waiting())
        // After the dedupe window the same key may go again.
        assertEquals(listOf("pc:a"), ShotFanout(dedupeMs = 1000).run { offer("s", listOf("pc:a"), 0); drain(this); offer("s", listOf("pc:a"), 5000) })
    }

    private fun drain(f: ShotFanout) { while (true) { val j = f.next() ?: break; f.done(j) } }

    @Test
    fun atMostFourInFlightAndOnePerTarget() {
        val f = ShotFanout()
        val targets = (1..6).map { "pc:$it" }
        f.offer("s1", targets, 0)
        f.offer("s2", targets, 0)
        val running = generateSequence { f.next() }.toList()
        assertEquals(4, running.size)
        assertEquals(4, running.map { it.target }.distinct().size) // one per target
        assertTrue(running.all { it.shot == "s1" })
        assertNull(f.next())
        assertEquals(4, f.inFlight())
        f.done(running[0])
        // The freed slot goes to a target that hasn't sent yet (round-robin), not straight back to the same one.
        val n = f.next()!!
        assertEquals("s1", n.shot)
        assertTrue(n.target !in running.map { it.target })
    }

    @Test
    fun aStuckTargetDoesNotHoldUpOthers() {
        val f = ShotFanout()
        f.offer("s1", listOf("pc:slow", "phone:ok"), 0)
        val a = f.next()!!
        val b = f.next()!!
        assertEquals(setOf("pc:slow", "phone:ok"), setOf(a.target, b.target))
        val slow = if (a.target == "pc:slow") a else b
        val ok = if (slow === a) b else a
        f.offer("s2", listOf("pc:slow", "phone:ok"), 1)
        f.offer("s3", listOf("pc:slow", "phone:ok"), 2)
        f.done(ok)
        // "ok" carries on in order while "slow" is still on s1.
        assertEquals(ShotFanout.Job("s2", "phone:ok"), f.next().also { f.done(it!!) })
        assertEquals(ShotFanout.Job("s3", "phone:ok"), f.next().also { f.done(it!!) })
        assertNull(f.next())
        f.done(slow)
        assertEquals(ShotFanout.Job("s2", "pc:slow"), f.next())
    }

    @Test
    fun queuesAreBoundedAndDroppable() {
        val f = ShotFanout(maxQueued = 2)
        for (i in 1..5) f.offer("s$i", listOf("pc:a"), i.toLong())
        assertEquals(2, f.waiting())
        assertEquals("s4", f.next()!!.shot) // the newest ones are kept
        f.offer("s9", listOf("pc:b"), 10)
        f.drop("pc:b")
        assertEquals(1, f.waiting())
        assertFalse(f.next() != null) // pc:a busy, pc:b dropped
    }

    @Test
    fun pendingTakeExpectedOnce() {
        val p = PcShots.Pending()
        val b = PcShotBody("Screenshot.png", 10, "a".repeat(64), "image/png")
        val key = PcShots.phoneKey("pixel")
        p.add(key, b, 0)
        assertNull(p.takeExpected("pixel", "Screenshot.png", 10, 1)) // a PC with the same id is someone else
        assertNull(p.takeExpected(key, "Screenshot.png", 11, 1))
        assertEquals(1, p.size())
        assertEquals(b, p.takeExpected(key, "Screenshot.png", 10, 1)?.body)
        assertNull(p.takeExpected(key, "Screenshot.png", 10, 1)) // one announcement = one file
        assertEquals(0, p.size())
        p.add(PcShots.phoneKey("other"), b, 0, refused = true)
        assertNull(p.takeExpected(PcShots.phoneKey("other"), "Screenshot.png", 10, 1))
        assertEquals(1, p.size()) // the refused one stays: its file is dropped by take
    }
}
