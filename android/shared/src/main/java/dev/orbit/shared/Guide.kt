// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable

// The phone's guide: one story-style slideshow that merges What's new (releases.json), What Orbit can do (tour.json)
// and Quick start. Both files live in agent/web/ui/src/lib/shared (the PC dashboard's lib/guide.ts reads the same
// ones) and are bundled as app assets. Pure logic here (versions, when it opens by itself, slide order, the Quick
// start checklist); the app draws it (app ui/Tour.kt) and remembers the last version seen (UiPrefs).

@Serializable
data class NoteItem(val icon: String = "", val text: String = "")

/** One "New in X" slide of a release (optional in releases.json; [art] picks an illustration, else the icon's). */
@Serializable
data class ReleaseSlide(val icon: String = "", val h: String = "", val p: String = "", val art: String = "")

@Serializable
data class Release(
    val v: String = "",
    val title: String = "",
    val items: List<NoteItem> = emptyList(),
    val slides: List<ReleaseSlide> = emptyList(),
)

object Releases {
    /** An upgrade from a build that never recorded a version shows at most this many releases (newest first). */
    const val MAX_UNSEEN = 3

    /** releases.json → releases (newest first, as written); entries without a version are dropped. Empty on bad JSON. */
    fun parse(json: String, mod: String = Tour.PHONE_MOD): List<Release> = runCatching {
        OrbitJson.decodeFromString<List<Release>>(json).filter { it.v.isNotBlank() }.map { r ->
            r.copy(
                items = r.items.filter { it.text.isNotBlank() }.map { it.copy(text = Tour.modText(it.text, mod)) },
                slides = r.slides.filter { it.h.isNotBlank() }.map { it.copy(h = Tour.modText(it.h, mod), p = Tour.modText(it.p, mod)) },
            )
        }
    }.getOrDefault(emptyList())

    /** "3.4.1", "v3.4", "3.4.0-beta.2" → [3, 4, 1]; null without a leading number ("dev", ""). */
    fun parseVersion(v: String?): List<Int>? {
        val m = Regex("""^\s*v?(\d+)(?:\.(\d+))?(?:\.(\d+))?""").find(v ?: "") ?: return null
        return m.groupValues.drop(1).map { it.toIntOrNull() ?: 0 }
    }

    /** Compares "3.8" with "3.8.0" as equal; null when either isn't a version. */
    fun cmp(a: String?, b: String?): Int? {
        val x = parseVersion(a) ?: return null
        val y = parseVersion(b) ?: return null
        for (i in 0..2) if (x[i] != y[i]) return x[i].compareTo(y[i])
        return 0
    }

    /** Releases up to the running version, newest first (all of them for a dev build without a version). */
    fun upTo(list: List<Release>, current: String): List<Release> =
        list.filter { (cmp(it.v, current) ?: 0) <= 0 }.ifEmpty { list }

    /**
     * Releases newer than [lastSeen] up to [current], newest first. A blank / unreadable [lastSeen] (an upgrade from a
     * build that never recorded one) counts as "saw nothing" but shows only the newest [MAX_UNSEEN].
     */
    fun unseen(list: List<Release>, lastSeen: String?, current: String): List<Release> {
        if (parseVersion(current) == null) return emptyList()
        val upTo = list.filter { (cmp(it.v, current) ?: 1) <= 0 }
        if (parseVersion(lastSeen) == null) return upTo.take(MAX_UNSEEN)
        return upTo.filter { (cmp(it.v, lastSeen) ?: 0) > 0 }
    }

    /**
     * Open the guide by itself once after the version changes (the PC's shouldShowWhatsNew): never before onboarding
     * is done (the app records the version during onboarding, so a fresh install never shows it), never over something
     * else ([busy]: the caller retries), never for a build without a version, never when nothing new has notes.
     */
    fun shouldAutoShow(list: List<Release>, current: String, lastSeen: String?, onboarded: Boolean, busy: Boolean): Boolean {
        if (!onboarded || busy || parseVersion(current) == null) return false
        if (parseVersion(lastSeen) != null && (cmp(current, lastSeen) ?: 0) <= 0) return false
        return unseen(list, lastSeen, current).any { it.items.isNotEmpty() || it.slides.isNotEmpty() }
    }
}

object Guide {
    enum class Kind { NEW, SCENE, WALL, QUICK }

    /**
     * One slide. [NEW]: a release's slide ([version], optional [art]) or, for a release without slides, its notes as
     * one slide ([items]). [SCENE] / [WALL]: tour.json. [QUICK]: the Quick start checklist, always last.
     */
    data class Slide(
        val kind: Kind,
        val id: String,
        val icon: String = "",
        val h: String = "",
        val p: String = "",
        val version: String = "",
        val art: String = "",
        val items: List<NoteItem> = emptyList(),
    )

    const val QUICK_ID = "quick"
    /** A notes slide stays up longer: this much per line on top of [Tour.STEP_MS], up to [MAX_STEP_MS]. */
    const val ITEM_MS = 1200L
    const val MAX_STEP_MS = 12_000L

    /** One release → its "New in X" slides: its own [Release.slides], else its notes as a single slide. */
    fun releaseSlides(r: Release): List<Slide> =
        if (r.slides.isNotEmpty()) r.slides.mapIndexed { i, s ->
            Slide(Kind.NEW, "new:${r.v}:$i", s.icon.ifBlank { "sparkles" }, s.h, s.p, r.v, s.art)
        } else if (r.items.isEmpty()) emptyList()
        else listOf(Slide(Kind.NEW, "new:${r.v}", r.items.first().icon.ifBlank { "sparkles" }, r.title.ifBlank { "New in ${r.v}" }, "", r.v, items = r.items))

    /**
     * The whole show: "New in X" for each of [releases] (newest first), then the tour's scenes (its feature wall
     * last), then Quick start when [quickStart].
     */
    fun slides(releases: List<Release>, tour: TourData, quickStart: Boolean = true): List<Slide> = buildList {
        releases.forEach { addAll(releaseSlides(it)) }
        tour.scenes.forEach { s -> add(Slide(if (s.id == Tour.WALL) Kind.WALL else Kind.SCENE, s.id, s.icon, s.h, s.p)) }
        if (quickStart) add(Slide(Kind.QUICK, QUICK_ID))
    }

    /** Index of Quick start ("Skip to Quick start"), or -1. */
    fun quickIndex(slides: List<Slide>): Int = slides.indexOfFirst { it.kind == Kind.QUICK }

    /** The header over a slide. */
    fun heading(s: Slide): String = when (s.kind) {
        Kind.NEW -> "New in ${s.version}"
        Kind.QUICK -> "Quick start"
        else -> "What Orbithread can do"
    }

    /** How long [s] stays up with auto-advance. */
    fun stepMs(s: Slide?): Long =
        (Tour.STEP_MS + ITEM_MS * (s?.items?.size ?: 0)).coerceAtMost(MAX_STEP_MS)

    // ---- Quick start ----

    enum class Step { PAIR, PERMISSIONS, MODULES }

    data class QuickStep(val step: Step, val done: Boolean)

    /** The checklist: pair a PC, allow what Orbit needs ([missing] permissions left of [total]), turn on a module. */
    fun quickSteps(paired: Boolean, missing: Int, total: Int, moduleOn: Boolean): List<QuickStep> = listOf(
        QuickStep(Step.PAIR, paired),
        QuickStep(Step.PERMISSIONS, total > 0 && missing <= 0),
        QuickStep(Step.MODULES, moduleOn),
    )
}
