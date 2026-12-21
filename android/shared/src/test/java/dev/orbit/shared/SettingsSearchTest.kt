// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import dev.orbit.shared.SettingsSearch.Cat
import dev.orbit.shared.SettingsSearch.Item
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertTrue

class SettingsSearchTest {
    private val cats = listOf(
        Cat("look", "Appearance", "theme colour"),
        Cat("sync", "Sync"),
        Cat("lock", "App lock", "security"),
    )
    private val items = listOf(
        Item("look", "Theme", "dark light system"),
        Item("look", "Reduce motion", "animations"),
        Item("sync", "Sync Do Not Disturb", "dnd quiet"),
        Item("lock", "Lock Orbithread", "pin fingerprint", anchor = "Lock Orbithread"),
        Item("lock", "Also for power actions", "shut down", anchor = "Lock Orbithread"),
    )
    private fun find(q: String) = SettingsSearch.search(q, cats, items)

    @Test fun everyWordMustStartAWord() {
        assertEquals(listOf("Theme"), find("dark").single().items.map { it.label })
        assertEquals(listOf("Lock Orbithread"), find("pin").single().items.map { it.label })
        assertEquals(listOf("Sync Do Not Disturb"), find("do not").single().items.map { it.label })
        assertTrue(find("ark").isEmpty()) // inside a word: no match
        assertTrue(find("dark pin").isEmpty())
    }

    @Test fun categoryNameMatchesItsItemsAndItself() {
        val hit = find("appear").single()
        assertEquals("look", hit.cat.id)
        assertEquals(listOf("Theme", "Reduce motion"), hit.items.map { it.label })
        assertEquals(emptyList(), find("security").single().items)
    }

    @Test fun ordersByCategoryAndIgnoresCaseAndApostrophes() {
        assertEquals(listOf("look", "sync", "lock"), find("s").map { it.cat.id }) // system, Sync, shut/security
        assertEquals(listOf("Theme"), find("THEME").first().items.map { it.label })
        assertEquals(listOf("others", "media"), SettingsSearch.words("Other’s media"))
    }

    @Test fun blankFindsNothingAndAnchorDefaultsToLabel() {
        assertTrue(find("  ").isEmpty())
        assertEquals("Theme", items[0].target)
        assertEquals("Lock Orbithread", items[4].target)
    }
}
