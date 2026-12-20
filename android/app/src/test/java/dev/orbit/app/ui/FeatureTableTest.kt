// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import dev.orbit.app.data.SettingsData
import dev.orbit.shared.Features
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

// The Features table (FeatureTable.kt) against features.json and the settings index: one row per Android feature and
// no other, the new switches are exactly Features.NEW_ON_ANDROID, every tagged index id exists, the words fit.
class FeatureTableTest {
    private val file = File("../../agent/web/ui/src/lib/shared/features.json")
    private fun json() = file.also { assertTrue("features.json not found at ${it.absolutePath}", it.exists()) }.readText()
    private fun android() = Features.parse(json())

    @Test fun everyFeatureHasARowAndEveryRowAFeature() {
        val ids = android().map { it.id }.toSet()
        val rows = FeatureTable.ROWS.map { it.id }
        assertEquals("a row twice", rows.size, rows.toSet().size)
        assertEquals("features without a row", emptySet<String>(), ids - rows.toSet())
        assertEquals("rows without a feature", emptySet<String>(), rows.toSet() - ids)
    }

    @Test fun theNewSwitchesAreExactlyTheFeaturesWithoutOne() {
        assertEquals(Features.NEW_ON_ANDROID, FeatureTable.ROWS.filter { it.new }.map { it.id }.toSet())
        FeatureTable.ROWS.forEach { assertTrue(it.id, it.switch.isNotBlank() && it.hides.isNotBlank() && it.refuses.isNotBlank()) }
    }

    @Test fun wordsFitAndKeepTheRules() {
        android().forEach { assertEquals(it.id, emptyList<String>(), Features.problems(it)) }
    }

    @Test fun everyTaggedSettingIsIndexedAndNamesAnAndroidFeature() {
        val ids = android().map { it.id }.toSet()
        val indexed = SettingsCats.ITEMS.map { it.id }.toSet()
        SettingsCats.featureItems().forEach { (f, items) ->
            assertTrue("$f isn't an Android feature", f in ids)
            items.forEach { assertTrue("$it ($f) isn't in the index", it in indexed) }
        }
        SettingsCats.ITEMS.filter { it.feature != null }.forEach { assertTrue(it.id, it.feature in ids) }
        // Not features (pairing, permissions, lock, look, connections, about…) never hide.
        val never = setOf(SettingsCats.PAIR, SettingsCats.PAIRED, SettingsCats.PERMS, SettingsCats.MISC, SettingsCats.LOOK, SettingsCats.CONN, SettingsCats.ABOUT, SettingsCats.GENERAL)
        SettingsCats.ITEMS.filter { it.cat in never }.forEach { assertEquals(it.id, null, it.feature) }
    }

    @Test fun nothingIsOffOnAnExistingInstall() {
        // Defaults as a fresh read gives them, apart from what was always off by default (calendar; calls and
        // notifications as modules on a fresh install): the new switches start on.
        val off = FeatureTable.offIds(SettingsData(), emptySet())
        // Pausing the others was always off until turned on (syncMedia, every device's): its page offers it.
        assertEquals(setOf(Features.SYNC), off.filter { it in Features.NEW_ON_ANDROID }.toSet())
        assertFalse(Features.SYNC in FeatureTable.offIds(SettingsData(syncMedia = true), emptySet()))
        assertTrue(Features.SYNC in FeatureTable.offIds(SettingsData(syncMedia = true), setOf(Features.MEDIA)))
        assertTrue(Features.CALENDAR in off) // calendarSync has always been off by default
    }

    @Test fun offHidesItsRowsEverywhereAndKeepsTheRest() {
        val off = setOf(Features.CALENDAR, Features.MEDIA, Features.AGENTS)
        val calendar = SettingsCats.page(Features.CALENDAR)
        val agents = SettingsCats.page(Features.AGENTS)
        assertFalse(SettingsCats.catShown(calendar, off))
        assertTrue(SettingsCats.catShown(calendar))
        assertFalse(SettingsCats.catShown(agents, off))
        assertTrue(SettingsCats.featureOff(agents, "Full-screen calls", off))
        assertFalse(SettingsCats.featureOff(agents, "Full-screen calls", emptySet()))
        // Do Not Disturb isn't a feature's: it stays whatever is off.
        assertTrue(SettingsCats.catShown(SettingsCats.MISC, Features.NEW_ON_ANDROID))
        // Another feature turned off never hides a page's own rows.
        assertFalse(SettingsCats.featureOff(SettingsCats.page(Features.NOTIFICATIONS), "Notifications", setOf(Features.OTHER_NOTIFICATIONS)))
    }

    // FEATPAGES: every Android feature has a page, named as Features names it (its shown feature's name when it is all
    // of it here), in its order; its switch, when it was a setting before, is one of its page's settings.
    @Test fun everyFeatureHasItsPage() {
        val android = android()
        val shown = Features.shown(json())
        assertEquals(android.map { SettingsCats.page(it.id) }, SettingsCats.FEATURE_PAGES.map { it.id })
        assertEquals(
            android.map { p -> Features.shownOf(p.id, shown)?.takeIf { !it.several }?.name ?: p.name },
            SettingsCats.FEATURE_PAGES.map { it.label },
        )
        SettingsCats.FEATURE_PAGES.forEach { assertEquals(it.id, SettingsCats.PAGES, it.group) }
        FeatureTable.ROWS.filter { it.master != null }.forEach { r ->
            val m = SettingsCats.ITEMS.single { it.id == r.master }
            assertEquals(r.id, r.id, m.feature)
            assertTrue(r.id, SettingsCats.isSwitch(m))
        }
        assertEquals(6, FeatureTable.ROWS.count { it.master != null })
        assertTrue(FeatureTable.SETUP.all { FeatureTable.row(it)?.new == false })
    }

    // Features and Turn Orbit off: found by search, never hidden by a feature being off.
    @Test fun featuresAndOrbitOffAreAlwaysFound() {
        assertEquals(SettingsCats.FEATURES, SettingsCats.catOf(SettingsCats.FEATURES))
        val everything = FeatureTable.ROWS.map { it.id }.toSet()
        listOf("features" to "features", "orbit-off" to "turn orbit off", "orbit-off" to "turn on", "orbit-off" to "flight").forEach { (id, q) ->
            val hit = SettingsCats.search(q).flatMap { it.second }.firstOrNull { it.id == id }
            assertTrue("“$q” doesn't find $id", hit != null && hit.feature == null && SettingsCats.itemOn(hit, everything))
        }
        SettingsCats.TOP.forEach { assertTrue(it, SettingsCats.catShown(it, everything)) }
    }

    // Settings → Features: the groups, one switch per shown feature, and where each row leads.
    @Test fun featuresListsShownFeaturesByGroup() {
        val groups = Features.groups(json())
        val shown = groups.flatMap { it.features }
        // Every part's page exists, so every row and every part row has somewhere to go.
        shown.flatMap { it.parts }.forEach { assertTrue(it, SettingsCats.cat(SettingsCats.page(it)) != null) }
        val files = shown.single { it.id == "files" }
        assertEquals(SettingsCats.shownPage("files"), pageOf(files))
        assertEquals("files", SettingsCats.shownOf(pageOf(files)))
        val calls = shown.single { it.id == "calls" }
        assertEquals(SettingsCats.page(Features.CALLS), pageOf(calls))
        assertEquals(null, SettingsCats.shownOf(SettingsCats.page(Features.CALLS)))
    }

    @Test fun aShownSwitchSwitchesItsPartsThroughTheirOwnSetters() {
        val notif = dev.orbit.shared.ShownFeature("notifications", "Notifications", "Line.",
            listOf(Features.NOTIFICATIONS, Features.OTHER_NOTIFICATIONS), listOf(Features.NOTIFICATIONS, Features.OTHER_NOTIFICATIONS))
        val calls = mutableListOf<Pair<String, Boolean>>()
        val set = { id: String, on: Boolean -> calls += id to on; Unit }
        // On from off: both main parts, in order; Notifications leads into its setup, so its page opens.
        assertTrue(switchShown(notif, setOf(Features.NOTIFICATIONS, Features.OTHER_NOTIFICATIONS), true, set))
        assertEquals(listOf(Features.NOTIFICATIONS to true, Features.OTHER_NOTIFICATIONS to true), calls)
        // Off: every part that is on, and nothing to open.
        calls.clear()
        assertFalse(switchShown(notif, setOf(Features.OTHER_NOTIFICATIONS), false, set))
        assertEquals(listOf(Features.NOTIFICATIONS to false), calls)
        // A part whose own name repeats its feature's says what it does.
        val find = dev.orbit.shared.ShownFeature("find", "Find my devices", "Line.", listOf(Features.FIND, Features.ALERTS), listOf(Features.FIND))
        assertEquals("Ring a lost device", FeatureText.partName(dev.orbit.shared.Feature(Features.FIND, "Find my devices", "x"), find))
        assertEquals("Battery and left-behind", FeatureText.partName(dev.orbit.shared.Feature(Features.ALERTS, "Battery and left-behind", "x"), find))
    }
}
