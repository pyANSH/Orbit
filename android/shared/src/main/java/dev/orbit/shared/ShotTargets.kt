// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

/**
 * PROTOCOL 31.4 on the phone: "Send new screenshots to" is a list of targets — paired PCs and linked phones
 * (PHONE-LINK). Stored as typed keys (`pc:<id>` / `phone:<id>`) so a PC and a phone never get confused; empty = off.
 * Replaces the single-PC setting `screenshots_to`, which is read once as `[pc:<id>]` ([migrate]).
 */
object ShotTargets {
    const val PC = "pc"
    const val PHONE = "phone"
    /** More than anyone picks; keeps a corrupt store from fanning out without bound. */
    const val MAX = 16
    private const val MAX_ID = 128

    data class Target(val kind: String, val id: String) {
        val key: String get() = "$kind:$id"
        val isPhone: Boolean get() = kind == PHONE
    }

    fun pc(id: String) = "$PC:$id"
    fun phone(id: String) = "$PHONE:$id"

    private fun validId(id: String) = id.length in 1..MAX_ID && id.none { it.isISOControl() || it.isWhitespace() }

    /** A stored key back to its target; null when malformed. */
    fun parse(key: String?): Target? {
        val k = key ?: return null
        val kind = k.substringBefore(':', "")
        val id = k.substringAfter(':', "")
        return if ((kind == PC || kind == PHONE) && validId(id)) Target(kind, id) else null
    }

    /** Malformed keys dropped, duplicates removed (first kept), at most [MAX]. */
    fun clean(keys: List<String>?): List<String> =
        keys.orEmpty().mapNotNull { parse(it)?.key }.distinct().take(MAX)

    /**
     * The targets to use: the stored list when there is one (even empty = off), else the legacy single PC
     * ([legacyPc], `screenshots_to`) as a one-entry list, else off.
     */
    fun migrate(stored: List<String>?, legacyPc: String?): List<String> = when {
        stored != null -> clean(stored)
        legacyPc != null && validId(legacyPc) -> listOf(pc(legacyPc))
        else -> emptyList()
    }

    /** The stored targets that are still paired here ([pcIds] = paired PCs, [phoneIds] = linked phones), in order. */
    fun resolve(keys: List<String>, pcIds: Set<String>, phoneIds: Set<String>): List<Target> =
        clean(keys).mapNotNull { parse(it) }.filter { if (it.isPhone) it.id in phoneIds else it.id in pcIds }

    /** Every paired PC, then every linked phone: where screenshots go while nobody picked. */
    fun all(pcIds: Collection<String>, phoneIds: Collection<String>): List<String> = clean(pcIds.map(::pc) + phoneIds.map(::phone))

    /** [key] added (at the end) or removed. */
    fun toggle(keys: List<String>, key: String, on: Boolean): List<String> {
        val cur = clean(keys)
        if (parse(key) == null) return cur
        return if (on) clean(cur + key) else cur - key
    }

    /** Every target of [id] of [kind] removed (it was unpaired). */
    fun without(keys: List<String>, kind: String, id: String): List<String> = clean(keys) - "$kind:$id"

    /** "Desk PC, Pixel 8 + 1 more" for the setting's summary; "Off" when empty. */
    fun summary(names: List<String>, shown: Int = 2): String = when {
        names.isEmpty() -> "Off"
        names.size <= shown -> names.joinToString(", ")
        else -> names.take(shown).joinToString(", ") + " + ${names.size - shown} more"
    }
}

/**
 * Fan-out of new screenshots to their targets (PROTOCOL 31.4): each (screenshot, target) pair goes once within
 * [dedupeMs]; at most [maxInFlight] targets send at once and each target one screenshot at a time (its own queue, in
 * order), so a slow or failing target never holds up the others. A target's queue keeps the newest [maxQueued].
 * Thread-safe; the caller runs each [Job] from [next] and reports it with [done].
 */
class ShotFanout(
    private val maxInFlight: Int = 4,
    private val dedupeMs: Long = 10 * 60_000L,
    private val maxQueued: Int = 8,
    private val maxRemembered: Int = 512,
) {
    data class Job(val shot: String, val target: String)

    /** target → its waiting shots; insertion order = round-robin order. */
    private val queues = LinkedHashMap<String, ArrayDeque<String>>()
    private val busy = HashSet<String>()
    /** "$target\n$shot" → when it was queued (the per-target dedupe). */
    private val seen = LinkedHashMap<String, Long>()

    /** Queues [shot] for each of [targets] not given it yet; returns the targets it was queued for. */
    @Synchronized
    fun offer(shot: String, targets: List<String>, nowMs: Long): List<String> {
        prune(nowMs)
        val out = ArrayList<String>()
        for (t in targets.distinct()) {
            val k = "$t\n$shot"
            if (k in seen) continue
            seen[k] = nowMs
            val q = queues.getOrPut(t) { ArrayDeque() }
            q.addLast(shot)
            while (q.size > maxQueued) q.removeFirst()
            out += t
        }
        while (seen.size > maxRemembered) seen.remove(seen.keys.first())
        return out
    }

    /**
     * The next job to run, or null (nothing waiting, [maxInFlight] already running, or every waiting target busy).
     * Targets take turns: the one served goes to the back.
     */
    @Synchronized
    fun next(): Job? {
        if (busy.size >= maxInFlight) return null
        val t = queues.entries.firstOrNull { (t, q) -> t !in busy && q.isNotEmpty() }?.key ?: return null
        val q = queues.remove(t)!!
        val shot = q.removeFirst()
        if (q.isNotEmpty()) queues[t] = q
        busy += t
        return Job(shot, t)
    }

    /** [job] finished (sent or failed): its target may take its next one. */
    @Synchronized
    fun done(job: Job) { busy -= job.target }

    /** Drops everything waiting for [target] (it was removed from the list); a running job still finishes. */
    @Synchronized
    fun drop(target: String) { queues.remove(target) }

    @Synchronized
    fun inFlight(): Int = busy.size

    @Synchronized
    fun waiting(): Int = queues.values.sumOf { it.size }

    private fun prune(nowMs: Long) {
        val it = seen.entries.iterator()
        while (it.hasNext()) { val e = it.next(); if (nowMs - e.value > dedupeMs || e.value > nowMs + 60_000) it.remove() }
    }
}
