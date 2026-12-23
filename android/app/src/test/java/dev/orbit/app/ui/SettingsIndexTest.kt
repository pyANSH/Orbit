// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SettingsIndexTest {
    private fun labels(q: String) = SettingsCats.search(q).flatMap { (k, items) -> items.map { k.id to it.label } }

    private val others = SettingsCats.page(dev.orbit.shared.Features.OTHER_NOTIFICATIONS)

    @Test fun findsNotificationsFromOtherDevices() {
        // Which apps pop up is decided on a notification itself; there is no row to find.
        assertTrue(labels("allowlist").isEmpty())
        assertEquals(listOf(others to "Notifications in Orbithread"), labels("inbox"))
    }

    @Test fun everyCategoryIsInAGroupAndEveryItemInACategory() {
        SettingsCats.ALL.forEach { assertTrue(it.id, it.group in SettingsCats.GROUPS) }
        SettingsCats.ITEMS.forEach { assertTrue(it.label, SettingsCats.cat(it.cat) != null) }
        assertEquals(SettingsCats.ITEMS.size, SettingsCats.ITEMS.map { it.cat to it.label }.toSet().size)
    }

    @Test fun groupsFollowTheDesktop() {
        val order = SettingsCats.GROUPS.flatMap { g -> SettingsCats.ALL.filter { it.group == g }.map { it.id } }
        assertEquals(SettingsCats.ALL.map { it.id }, order)
        assertEquals(SettingsCats.GROUPS.indexOf("Privacy & security"), SettingsCats.GROUPS.indexOf(SettingsCats.cat(SettingsCats.PERMS)!!.group))
        assertEquals("Devices", SettingsCats.cat(SettingsCats.CONN)!!.group)
    }

    @Test fun oldIdsStillOpenTheirCategory() {
        // "Control from your PC" is with the screen feature; the old ids open it there, at that row.
        val screen = SettingsCats.page(dev.orbit.shared.Features.SCREEN)
        assertEquals(screen, SettingsCats.catOf("labs"))
        assertEquals(screen, SettingsCats.catOf("screen"))
        assertEquals("Control from your PC", SettingsCats.rowOf("screen"))
        assertEquals("Control from your PC", SettingsCats.rowOf("labs"))
        assertEquals(null, SettingsCats.rowOf("alerts"))
        assertEquals(SettingsCats.GENERAL, SettingsCats.catOf("phone"))
        assertEquals(SettingsCats.PAIRED, SettingsCats.catOf("pcs"))
        assertEquals(SettingsCats.page(dev.orbit.shared.Features.ALERTS), SettingsCats.catOf("alerts"))
        // FEATPAGES: a section that's gone opens the one page that took its rows, or Features when several did.
        assertEquals(SettingsCats.FEATURES, SettingsCats.catOf("modules"))
        assertEquals(SettingsCats.MISC, SettingsCats.catOf("sync"))
        val shots = SettingsCats.page(dev.orbit.shared.Features.SCREENSHOTS)
        assertEquals(shots, SettingsCats.catOf("clips"))
        assertEquals(shots, SettingsCats.catOf("media"))
        assertEquals(SettingsCats.page(dev.orbit.shared.Features.CALENDAR), SettingsCats.catOf("calendar"))
        assertEquals(SettingsCats.page(dev.orbit.shared.Features.AGENTS), SettingsCats.catOf("agent-calls"))
        SettingsCats.GONE.forEach { assertTrue(it, SettingsCats.cat(SettingsCats.catOf(it)) != null) }
        // Every feature page opens itself, but Sync's: its one row is Do Not Disturb's, in Miscellaneous.
        SettingsCats.FEATURE_PAGES.forEach {
            assertEquals(it.id, if (it.id == SettingsCats.page(dev.orbit.shared.Features.SYNC)) SettingsCats.MISC else it.id, SettingsCats.catOf(it.id))
        }
        assertEquals(null, SettingsCats.catOf("nowhere"))
    }

    @Test fun synonymsFindMovedSettings() {
        // Wireless debugging is no setting: it shows on the phone's own page while it's on.
        assertTrue(labels("adb").isEmpty())
        assertEquals(listOf(SettingsCats.page(dev.orbit.shared.Features.SCREEN) to "Control from your PC"), labels("mirror screen"))
        assertEquals(listOf(SettingsCats.TRIGGERS to "Your triggers", SettingsCats.CONN to "Home Wi-Fi"), labels("smart triggers"))
        assertEquals(listOf(SettingsCats.page(dev.orbit.shared.Features.REMOTE) to "Remote control"), labels("trackpad"))
    }

    // A feature's page is found by its name, also one with nothing to set.
    @Test fun findsAFeaturePageByName() {
        assertTrue(SettingsCats.search("find my").any { it.first.id == SettingsCats.page(dev.orbit.shared.Features.FIND) })
    }

    // Home's notice says "Allow Nearby devices"; searching its words must lead to the permission.
    @Test fun nearbyDevicesFindsPermissions() {
        assertEquals(listOf(SettingsCats.PERMS to "Permissions"), labels("nearby"))
    }

    // Features: search still finds a setting of a feature turned off (Settings shows it as "Turned off in Features").
    @Test fun searchFindsSettingsOfAFeatureTurnedOff() {
        val hit = SettingsCats.search("calendar").flatMap { it.second }.firstOrNull { it.id == "calendar" }
        assertEquals(dev.orbit.shared.Features.CALENDAR, hit?.feature)
        assertFalse(SettingsCats.itemOn(hit!!, setOf(dev.orbit.shared.Features.CALENDAR)))
    }
}
