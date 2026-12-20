// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.io.File
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** Shown features and groups (Features.shown / groups): features.json read per phone, and what a shown switch changes. */
class FeatureGroupsTest {
    private val file = File("../../agent/web/ui/src/lib/shared/features.json")
    private fun json() = file.also { assertTrue(it.exists(), "features.json not found at ${it.absolutePath}") }.readText()

    @Test fun theBundledFileGivesEveryPhoneItsGroups() {
        listOf(Features.ANDROID, Features.IOS).forEach { p ->
            val parts = Features.parse(json(), p).map { it.id }
            val groups = Features.groups(json(), p)
            assertTrue(groups.isNotEmpty(), "$p has no groups")
            assertTrue(groups.all { it.name.isNotBlank() && it.features.isNotEmpty() }, "$p: a group without a name or features")
            val shown = groups.flatMap { it.features }
            assertEquals(shown.size, shown.map { it.id }.toSet().size, "$p: a shown feature in two groups")
            // Every switch of this phone is in exactly one shown feature, and nothing else is.
            val inShown = shown.flatMap { it.parts }
            assertEquals(inShown.size, inShown.toSet().size, "$p: a part in two shown features")
            // but the ones that are always on (Downloads), which no phone lists.
            assertEquals(parts.toSet() - Features.alwaysOn(json()), inShown.toSet(), p)
            shown.forEach { f ->
                assertTrue(f.main.isNotEmpty() && f.parts.containsAll(f.main), "$p ${f.id}: main ${f.main} of ${f.parts}")
                assertEquals(emptyList(), Features.problems(Feature(f.id, f.name, f.line)), "$p ${f.id}")
            }
        }
    }

    @Test fun androidShowsOnlyItsOwnPartsWithItsOwnWords() {
        val shown = Features.groups(json()).flatMap { it.features }.associateBy { it.id }
        // Screens and control: Phone screen and Shared mouse are the PCs'; the phone has the screen and the mouse.
        val screen = shown.getValue("screen")
        assertEquals("Screens and control", screen.name)
        assertEquals(setOf(Features.SCREEN, Features.REMOTE), screen.parts.toSet())
        // One switch for each: it turns on everything the feature has here.
        assertEquals(listOf(Features.MEDIA, Features.SYNC), shown.getValue("media").parts)
        shown.values.forEach { assertEquals(it.parts.toSet(), it.main.toSet(), it.id) }
        // Automations is only the calendar here, in the phone's words.
        assertEquals(listOf(Features.CALENDAR), shown.getValue("automation").parts)
        assertEquals("Calendar", shown.getValue("automation").name)
        // A shown feature of one part without words of its own is named as its part.
        assertEquals(Features.parse(json()).single { it.id == Features.CALLS }.name, shown.getValue("calls").name)
        // The PCs' own features aren't on the phone.
        listOf("island", "quick-search", "voice", "downloads").forEach { assertNull(shown[it], it) }
        assertTrue(Features.groups(json()).none { g -> g.features.isEmpty() })
    }

    @Test fun downloadsAreAlwaysOnAndNeverListed() {
        assertEquals(setOf("downloads"), Features.alwaysOn(json()))
        assertEquals(emptySet(), Features.alwaysOn(null))
        // An always-on switch is in no list and no count, also from a file that still shows it.
        val file = sample.replaceFirst("{", """{"alwaysOn":["a"],""")
        assertEquals(listOf("b"), Features.shown(file).first { it.id == "ab" }.parts)
        assertTrue(Features.groups(file).flatMap { it.features }.none { "a" in it.parts })
        assertNull(Features.pcCount(file, on = setOf("a"), off = emptySet()))
    }

    @Test fun aPartThatIsOffAloneIsOffered() {
        val f = ShownFeature("files", "Files", "Line.", listOf("files", "screenshots", "x"), listOf("files", "screenshots"))
        assertEquals(listOf("screenshots"), Features.missing(f, setOf("screenshots", "x")), "only main parts")
        assertEquals(emptyList(), Features.missing(f, emptySet()))
        assertEquals(emptyList(), Features.missing(f, f.parts.toSet()), "all off: the switch turns them on")
    }

    private val sample = """{
      "features": [
        {"id":"a","name":"Alpha","line":"Does a.","on":["android","win"]},
        {"id":"b","name":"Beta","line":"Does b.","on":["android"],"android":{"name":"Beta here"}},
        {"id":"c","name":"Gamma","line":"Does c.","on":["win"]},
        {"id":"d","name":"Delta","line":"Does d.","on":["android","ios"]}
      ],
      "shownFeatures": [
        {"id":"ab","name":"Both","line":"A and b.","parts":["a","b","zz"],"main":["b"],"android":{"line":"A and b here."}},
        {"id":"c","parts":["c"],"main":["c"]},
        {"id":"d","parts":["c","d"],"main":["c"]},
        {"id":"lonely","name":"Lonely","line":"In no group.","parts":["a"],"main":["a"]}
      ],
      "featureGroups": [
        {"id":"g1","name":"First","line":"For a PC.","features":["ab","c"],"android":{"line":"For a phone."}},
        {"id":"g2","name":"Second","line":"Only c.","features":["c"]},
        {"id":"g3","name":"Third","line":"D.","features":["d","nope"]}
      ]
    }"""

    @Test fun aShownFeatureKeepsOnlyThePartsThisPhoneHas() {
        val shown = Features.shown(sample).associateBy { it.id }
        val ab = shown.getValue("ab")
        assertEquals(listOf("a", "b"), ab.parts, "an unknown part and another device's are dropped")
        assertEquals(listOf("b"), ab.main)
        assertEquals("Both", ab.name)
        assertEquals("A and b here.", ab.line, "the phone's own line wins")
        assertTrue(ab.several)
        assertNull(shown["c"], "no part on Android: not shown")
        // Its name and line come from its first part when it has none; its main part isn't here, so its switch turns on what is.
        val d = shown.getValue("d")
        assertEquals(listOf("d"), d.parts)
        assertEquals(listOf("d"), d.main)
        assertEquals("Delta", d.name)
        assertFalse(d.several)
    }

    @Test fun groupsKeepTheirOrderAndDropWhatIsEmpty() {
        val groups = Features.groups(sample)
        assertEquals(listOf("g1", "g3"), groups.map { it.id }, "g2 has nothing on Android")
        assertEquals(listOf("ab"), groups[0].features.map { it.id })
        assertEquals("For a phone.", groups[0].line, "the phone's own line")
        assertNull(groups[1].line, "no line of the phone's own: none (the common one is a PC's)")
        assertEquals(listOf("d"), groups[1].features.map { it.id }, "an unknown shown id is skipped")
        assertTrue(groups.flatMap { it.features }.none { it.id == "lonely" }, "a shown feature no group lists isn't shown")
        // The other phone reads the same file its own way.
        assertEquals(listOf("g3"), Features.groups(sample, Features.IOS).map { it.id })
    }

    @Test fun aFileWithoutGroupsStillListsEverySwitch() {
        val old = """{"features":[{"id":"a","name":"Alpha","line":"Does a.","on":["android"]},{"id":"b","name":"Beta","line":"Does b.","on":["android"]}]}"""
        val g = Features.groups(old).single()
        assertEquals("", g.name)
        assertEquals(listOf("a", "b"), g.features.map { it.id })
        assertEquals(listOf(listOf("a"), listOf("b")), g.features.map { it.parts })
        // A broken shownFeatures (no parts) doesn't take the features down with it.
        val broken = old.dropLast(1) + ""","shownFeatures":[{"id":"x"}],"featureGroups":[]}"""
        assertEquals(2, Features.parse(broken).size)
        assertEquals(listOf("a", "b"), Features.groups(broken).single().features.map { it.id })
        assertEquals(emptyList(), Features.groups(null))
        assertEquals(emptyList(), Features.groups("{"))
    }

    @Test fun aShownFeatureIsOnWhileAnyPartIsOn() {
        val f = ShownFeature("media", "Media", "Line.", listOf("media", "sync"), listOf("media"))
        assertTrue(Features.isOn(f, emptySet()))
        assertTrue(Features.isOn(f, setOf("media")), "sync is still on")
        assertFalse(Features.isOn(f, setOf("media", "sync")))
    }

    @Test fun itsSwitchTurnsOnItsMainPartsAndOffEveryPart() {
        val f = ShownFeature("media", "Media", "Line.", listOf("media", "sync"), listOf("media"))
        assertEquals(listOf("media"), Features.changes(f, setOf("media", "sync"), on = true), "on: only main, sync stays off")
        assertEquals(emptyList(), Features.changes(f, setOf("sync"), on = true), "main already on: nothing")
        assertEquals(listOf("media", "sync"), Features.changes(f, emptySet(), on = false), "off: every part that is on")
        assertEquals(listOf("sync"), Features.changes(f, setOf("media"), on = false))
    }

    @Test fun aPartFindsItsShownFeature() {
        val shown = Features.shown(json())
        assertEquals("files", Features.shownOf(Features.SCREENSHOTS, shown)?.id)
        assertEquals("find", Features.shownOf(Features.ALERTS, shown)?.id)
        assertEquals("media", Features.shownOf(Features.SYNC, shown)?.id)
        assertEquals("notifications", Features.shownOf(Features.OTHER_NOTIFICATIONS, shown)?.id)
        assertEquals("automation", Features.shownOf(Features.CALENDAR, shown)?.id)
        assertNull(Features.shownOf("focus", shown))
    }

    @Test fun removedFeaturesAreGoneQuietly() {
        // A stored "off" from Focus and timers is dropped; the rest stays.
        assertEquals(setOf(Features.MEDIA), Features.storedOff(setOf("focus", Features.MEDIA, "leave", "extensions")))
        assertEquals(emptySet(), Features.storedOff(null))
        val ids = Features.parse(json()).map { it.id }
        listOf("focus", "leave", "extensions").forEach { assertFalse(it in ids, it) }
        // An older PC's timers and focus belong to no feature and no phone may send them.
        Msgs.RETIRED.forEach { t ->
            assertNull(Features.ofMessage(t))
            assertNull(PhoneTrust.msgPerm(t))
        }
        assertEquals(setOf("timer", "focus"), Msgs.RETIRED)
    }

    @Test fun storedShortcutsOfRemovedFeaturesAreDropped() {
        // The PC's "focus" and "leave" shortcuts were never phone shortcuts; a list that has them still loads.
        val pins = Quick.effective(listOf("focus", "leave", "leave:30", Quick.CLIP, "dev:lock:pc1"), emptyList(), null)
        assertEquals(listOf(QuickAction.SendClipboard, QuickAction.OnDevice("pc1", Actions.LOCK)), pins)
    }
}
