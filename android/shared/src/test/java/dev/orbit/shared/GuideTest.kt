// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.io.File
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

class GuideTest {
    // A releases.json fixture with the optional `slides` (4.1.7) next to plain notes (4.1.6 and older).
    private val releasesJson = """[
      {"v":"4.1.7","title":"Slides","items":[{"icon":"bell","text":"One"}],
       "slides":[{"icon":"sparkles","h":"A slideshow","p":"Press {mod} K","art":"s5","extra":true},
                 {"icon":"bell","h":"","p":"dropped: no headline"},
                 {"icon":"","h":"Second"}]},
      {"v":"4.1.6","title":"Your colours","items":[{"icon":"sparkles","text":"Pick a theme"},{"icon":"music","text":"Smoother"}]},
      {"v":"4.1","title":"Focused","items":[{"icon":"laptop","text":"Windows, macOS and Android"}]},
      {"v":"4.0","title":"Empty","items":[]},
      {"v":"","title":"no version","items":[{"icon":"x","text":"dropped"}]},
      {"v":"3.9","title":"Old","items":[{"icon":"key","text":"Old"}]}
    ]"""
    private val list = Releases.parse(releasesJson)
    private val tour = Tour.parse("""{"scenes":[{"id":"s0","icon":"call","h":"Calls"},{"id":"wall","icon":"sparkles","h":"Everything"}],"features":[]}""")

    @Test fun parsesReleasesWithOptionalSlides() {
        assertEquals(listOf("4.1.7", "4.1.6", "4.1", "4.0", "3.9"), list.map { it.v })
        val r = list[0]
        assertEquals(listOf("A slideshow", "Second"), r.slides.map { it.h })
        assertEquals("Press Ctrl K", r.slides[0].p)
        assertEquals("s5", r.slides[0].art)
        assertEquals("", r.slides[1].art)
        assertTrue(list[1].slides.isEmpty())
        assertEquals(2, list[1].items.size)
        assertTrue(Releases.parse("nope").isEmpty())
        assertTrue(Releases.parse("{}").isEmpty())
    }

    @Test fun bundledReleasesParse() {
        // The real file the app bundles as an asset (app/build.gradle.kts); text may change, the shape may not.
        val f = File("../../agent/web/ui/src/lib/shared/releases.json")
        if (!f.exists()) return
        val all = Releases.parse(f.readText())
        assertTrue(all.isNotEmpty())
        assertTrue(all.all { Releases.parseVersion(it.v) != null })
        // newest first
        assertTrue(all.zipWithNext().all { (a, b) -> (Releases.cmp(a.v, b.v) ?: 0) > 0 })
        assertTrue(all.all { Guide.releaseSlides(it).isNotEmpty() || it.items.isEmpty() })
    }

    @Test fun compareVersions() {
        assertEquals(0, Releases.cmp("3.8", "3.8.0"))
        assertTrue(Releases.cmp("4.1.7", "4.1.6")!! > 0)
        assertTrue(Releases.cmp("v4.1", "4.1.6")!! < 0)
        assertEquals(0, Releases.cmp("4.1.0-beta.2", "4.1"))
        assertNull(Releases.cmp("dev", "4.1"))
        assertNull(Releases.parseVersion(""))
        assertNull(Releases.parseVersion(null))
    }

    @Test fun upToCurrent() {
        assertEquals(listOf("4.1.6", "4.1", "4.0", "3.9"), Releases.upTo(list, "4.1.6").map { it.v })
        assertEquals(list, Releases.upTo(list, "dev"))
    }

    @Test fun unseenVersions() {
        assertEquals(listOf("4.1.7", "4.1.6"), Releases.unseen(list, "4.1", "4.1.7").map { it.v })
        assertEquals(listOf("4.1.6"), Releases.unseen(list, "4.1", "4.1.6").map { it.v })
        assertTrue(Releases.unseen(list, "4.1.7", "4.1.7").isEmpty())
        // a downgrade sees nothing new
        assertTrue(Releases.unseen(list, "4.1.7", "4.1").isEmpty())
        // never recorded: the newest few only
        assertEquals(listOf("4.1.7", "4.1.6", "4.1"), Releases.unseen(list, "", "4.1.7").map { it.v })
        assertEquals(listOf("4.1.7", "4.1.6", "4.1"), Releases.unseen(list, null, "4.1.7").map { it.v })
        // a build without a version: nothing
        assertTrue(Releases.unseen(list, "4.1", "dev").isEmpty())
        // patch of a listed minor ("4.1" covers 4.1.x up to a newer entry)
        assertEquals(listOf("4.1"), Releases.unseen(list, "4.0", "4.1.3").map { it.v })
    }

    @Test fun autoShowRules() {
        assertTrue(Releases.shouldAutoShow(list, "4.1.7", "4.1.6", onboarded = true, busy = false))
        assertFalse(Releases.shouldAutoShow(list, "4.1.7", "4.1.6", onboarded = false, busy = false))
        assertFalse(Releases.shouldAutoShow(list, "4.1.7", "4.1.6", onboarded = true, busy = true))
        assertFalse(Releases.shouldAutoShow(list, "4.1.7", "4.1.7", onboarded = true, busy = false))
        assertFalse(Releases.shouldAutoShow(list, "4.1.6", "4.1.7", onboarded = true, busy = false))
        assertFalse(Releases.shouldAutoShow(list, "dev", "", onboarded = true, busy = false))
        assertTrue(Releases.shouldAutoShow(list, "4.1.7", "", onboarded = true, busy = false))
        // a version with no notes (4.0 has none, nothing else is new)
        assertFalse(Releases.shouldAutoShow(list, "4.0.1", "3.9.9", onboarded = true, busy = false))
    }

    @Test fun releaseSlidesOrFallback() {
        val own = Guide.releaseSlides(list[0])
        assertEquals(listOf("new:4.1.7:0", "new:4.1.7:1"), own.map { it.id })
        assertTrue(own.all { it.kind == Guide.Kind.NEW && it.version == "4.1.7" && it.items.isEmpty() })
        assertEquals("sparkles", own[1].icon) // blank icon → sparkles
        val notes = Guide.releaseSlides(list[1]).single()
        assertEquals("Your colours", notes.h)
        assertEquals("sparkles", notes.icon)
        assertEquals(2, notes.items.size)
        assertTrue(Guide.releaseSlides(list[3]).isEmpty()) // no notes, no slide
    }

    @Test fun assemblesTheShow() {
        val s = Guide.slides(Releases.unseen(list, "4.1", "4.1.7"), tour)
        assertEquals(
            listOf("new:4.1.7:0", "new:4.1.7:1", "new:4.1.6", "s0", "wall", Guide.QUICK_ID),
            s.map { it.id },
        )
        assertEquals(listOf(Guide.Kind.NEW, Guide.Kind.NEW, Guide.Kind.NEW, Guide.Kind.SCENE, Guide.Kind.WALL, Guide.Kind.QUICK), s.map { it.kind })
        assertEquals(5, Guide.quickIndex(s))
        assertEquals("New in 4.1.7", Guide.heading(s[0]))
        assertEquals("What Orbithread can do", Guide.heading(s[3]))
        assertEquals("Quick start", Guide.heading(s[5]))
        val tourOnly = Guide.slides(emptyList(), tour, quickStart = false)
        assertEquals(listOf("s0", "wall"), tourOnly.map { it.id })
        assertEquals(-1, Guide.quickIndex(tourOnly))
    }

    @Test fun notesSlidesStayLonger() {
        assertEquals(Tour.STEP_MS, Guide.stepMs(null))
        assertEquals(Tour.STEP_MS + 2 * Guide.ITEM_MS, Guide.stepMs(Guide.releaseSlides(list[1]).single()))
        val many = Guide.Slide(Guide.Kind.NEW, "x", items = List(20) { NoteItem("bell", "n") })
        assertEquals(Guide.MAX_STEP_MS, Guide.stepMs(many))
    }

    @Test fun quickStartSteps() {
        val s = Guide.quickSteps(paired = true, missing = 0, total = 12, moduleOn = false)
        assertEquals(listOf(Guide.Step.PAIR, Guide.Step.PERMISSIONS, Guide.Step.MODULES), s.map { it.step })
        assertEquals(listOf(true, true, false), s.map { it.done })
        assertFalse(Guide.quickSteps(paired = false, missing = 3, total = 12, moduleOn = true)[1].done)
        assertFalse(Guide.quickSteps(paired = false, missing = 0, total = 0, moduleOn = true)[1].done)
    }
}
