// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import dev.orbit.shared.Features
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

// Which rows a Settings page draws (SettingsRows.kt): the index decides the page, and a feature turned off hides its rows.
class SettingsRowsTest {
    private val cats = SettingsCats.ALL.map { it.id }

    /** Every title the Settings code can hide: the string literals passed to IndexedRow / settingShown. */
    private val hiddenTitles: Set<String> by lazy {
        val call = Regex("""(?:IndexedRow|settingShown)\(((?:"[^"]*"\s*,?\s*)+)""")
        val lit = Regex("\"([^\"]*)\"")
        File("src/main/java/dev/orbit/app/ui").listFiles { f -> f.name.endsWith(".kt") && f.name != "SettingsRows.kt" }!!
            .flatMap { f -> call.findAll(f.readText()).flatMap { m -> lit.findAll(m.groupValues[1]).map { it.groupValues[1] } } }
            .toSet()
    }

    private fun page(f: String) = SettingsCats.page(f)

    // The table the report gives: the settings each category and feature page shows (every one; a feature that is off
    // hides its page's). Change it together with the index.
    @Test fun settingsPerPage() {
        val counts = cats.associateWith { c -> SettingsCats.ITEMS.count { it.cat == c } }
        assertEquals(
            mapOf(
                SettingsCats.ORBIT_OFF to 1, SettingsCats.FEATURES to 1,
                SettingsCats.GENERAL to 8, SettingsCats.LOOK to 3, SettingsCats.TRIGGERS to 3, SettingsCats.MISC to 1,
                SettingsCats.PERMS to 3, SettingsCats.PAIR to 3, SettingsCats.PAIRED to 4,
                SettingsCats.CONN to 3, SettingsCats.ABOUT to 6,
                page(Features.CALLS) to 1, page(Features.NOTIFICATIONS) to 2, page(Features.REMOTE) to 1,
                page(Features.SCREEN) to 1, page(Features.CLIPBOARD) to 1, page(Features.SCREENSHOTS) to 0,
                page(Features.FILES) to 0, page(Features.FIND) to 0, page(Features.MEDIA) to 0,
                page(Features.ALERTS) to 2, page(Features.SYNC) to 0,
                page(Features.CALENDAR) to 1, page(Features.NOTES) to 0, page(Features.MEETINGS) to 0, page(Features.AGENTS) to 3, page(Features.HOME) to 0,
                page(Features.OTHER_NOTIFICATIONS) to 2, page(Features.PHONE_MIC) to 0,
            ),
            counts,
        )
        assertEquals(50, SettingsCats.ITEMS.size)
    }

    // A title the code hides must be indexed (a typo would always show).
    @Test fun everyHiddenTitleIsIndexed() {
        assertTrue(hiddenTitles.size >= HIDDEN_MIN)
        val indexed = SettingsCats.ITEMS.flatMap { listOf(it.label, it.target) }.toSet()
        hiddenTitles.forEach { assertTrue("“$it” is hidden by title but not in SettingsCats.ITEMS", it in indexed) }
    }

    // Search finds every setting, on the page it lives on.
    @Test fun searchFindsEverySetting() {
        val otp = SettingsCats.search("one-time").single()
        assertEquals(page(Features.NOTIFICATIONS), otp.first.id)
        assertEquals("Sync codes", otp.second.single().label)
        assertEquals("Theme", SettingsCats.search("dark").single().second.single().label)
        assertEquals(listOf(SettingsCats.CONN), SettingsCats.search("tailscale").map { it.first.id })
    }

    // Jumps: a result, a palette entry or an old route opens the page its setting is on.
    @Test fun routesLandOnTheirSetting() {
        assertEquals(page(Features.CALENDAR), SettingsCats.catOf(SettingsCats.CALENDAR))
        // Every palette entry that opens Settings at a category still resolves to one, a feature's own titled as its page.
        val handledElsewhere = setOf("quick", "permissions", "pair", "add", "find")
        SettingsEntries.filter { it.id !in handledElsewhere }.forEach { e ->
            val to = SettingsCats.catOf(e.id)
            assertNotNull(e.id, to)
            if (SettingsCats.isPage(e.id)) assertEquals(e.id, SettingsCats.cat(e.id)!!.label, e.title)
        }
        assertEquals(SettingsCats.CONN, SettingsCats.catOf("connections"))
    }

    // FEATPAGES: a setting is drawn on its index item's page (its feature's, or its category's) and nowhere else. A
    // block (SettingsBlocks.kt) draws its ids, except a row hidden by a title the index puts on another page.
    @Test fun everySettingIsDrawnOnItsOwnPageOnly() {
        fun drawnOn(item: dev.orbit.shared.SettingsSearch.Item): Set<String> {
            val hidingTitle = listOfNotNull(item.label, item.anchor).firstOrNull { it in hiddenTitles }
            val out = SettingsBlocks.ALL.filter { (cat, blocks) ->
                blocks.any { item.id in it.ids } && (hidingTitle == null || !SettingsCats.elsewhere(cat, hidingTitle))
            }.keys.toMutableSet()
            if (SettingsCats.isSwitch(item)) out += page(item.feature!!) // its page's switch
            if (item.cat in SettingsCats.TOP || item.cat == SettingsCats.PERMS) out += item.cat // the list; its own screen
            return out
        }
        SettingsCats.ITEMS.forEach { i -> assertEquals("${i.id}: drawn on ${drawnOn(i)}, the index says ${i.cat}", setOf(i.cat), drawnOn(i)) }
        // Each block names only settings that exist, and each page and category has its blocks.
        val ids = SettingsCats.ITEMS.map { it.id }.toSet()
        Block.entries.forEach { b -> b.ids.forEach { assertTrue("${b.name}: $it", it in ids) } }
        SettingsBlocks.ALL.keys.forEach { assertNotNull(it, SettingsCats.cat(it)) }
    }

    // A setting that names a feature is on that feature's page; the index alone decides.
    @Test fun theIndexDecidesThePage() {
        SettingsCats.ITEMS.forEach { i ->
            if (i.id in setOf("left-behind", "location")) assertEquals(i.id, SettingsCats.TRIGGERS, i.cat) // a built-in automation
            else if (i.feature != null) assertEquals(i.id, page(i.feature!!), i.cat)
            else assertFalse(i.id, SettingsCats.isPage(i.cat))
        }
        // The sections all of whose rows moved are gone; the rest stay with what's left.
        SettingsCats.GONE.forEach { assertEquals(it, null, SettingsCats.cat(it)) }
        // "Control from your PC" is with the screen feature, Location with left-behind alerts.
        assertEquals(page(Features.SCREEN), SettingsCats.ITEMS.single { it.id == "use-from-pc" }.cat)
        assertEquals(listOf("home-network", "home-wifi", "tailscale"), SettingsCats.ITEMS.filter { it.cat == SettingsCats.CONN }.map { it.id })
    }

    // Features: every setting of a feature hides when it is off, through the same titles (or its whole category goes).
    @Test fun everyFeatureSettingCanHide() {
        SettingsCats.ITEMS.filter { it.feature != null }.forEach { item ->
            val byRow = listOfNotNull(item.label, item.anchor).any { it in hiddenTitles }
            val byCat = !SettingsCats.catShown(item.cat, setOf(item.feature!!))
            // The built-in automations' page stays; TriggersPanel itself says "Off with Find my devices" for these.
            val byPanel = item.cat == SettingsCats.TRIGGERS && item.feature == Features.ALERTS
            assertTrue("“${item.label}” (${item.feature}) has no IndexedRow / settingShown and its category stays", byRow || byCat || byPanel)
        }
    }

    // With every feature on, every category and page shows and no row hides.
    @Test fun nothingOffChangesNothing() {
        SettingsCats.ALL.forEach { assertTrue(it.id, SettingsCats.catShown(it.id)) }
        SettingsCats.ITEMS.forEach { assertFalse(it.label, SettingsCats.featureOff(it.cat, it.label, emptySet())) }
    }

    // There is no Advanced switch: a search finds the row or nothing, and an old id opens where its rows went.
    @Test fun movedAndRemovedRowsHaveAPlace() {
        assertTrue(SettingsCats.search("advanced settings").none { (_, rows) -> rows.any { it.label.contains("advanced", true) } })
        // Do Not Disturb, Lock Orbit and left-behind alerts are in one place each.
        assertEquals(SettingsCats.MISC, SettingsCats.search("disturb on every").single().first.id)
        assertEquals(SettingsCats.MISC, SettingsCats.catOf(page(Features.SYNC)))
        assertEquals(SettingsCats.MISC, SettingsCats.catOf(SettingsCats.SYNC))
        assertEquals(SettingsCats.PERMS, SettingsCats.catOf(SettingsCats.LOCK))
        assertEquals("Lock Orbithread", SettingsCats.rowOf(SettingsCats.LOCK))
        assertEquals(SettingsCats.TRIGGERS, SettingsCats.search("left-behind alerts").first().first.id)
        // The screenshot rows are gone: their section opens Files and photos.
        assertEquals(page(Features.SCREENSHOTS), SettingsCats.catOf(SettingsCats.CLIPS))
        assertEquals(page(Features.SCREEN), SettingsCats.catOf(SettingsCats.SCREEN))
        assertEquals(null, SettingsCats.rowOf(SettingsCats.ABOUT))
    }

    private companion object {
        /** The titles the code hides by today (most rows go with their whole page); fewer means a hiding call was lost. */
        const val HIDDEN_MIN = 2
    }
}
