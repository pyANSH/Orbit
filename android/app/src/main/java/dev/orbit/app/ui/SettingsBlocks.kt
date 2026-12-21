// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import dev.orbit.shared.Features

// What each Settings category and each feature's page is made of. A block is a piece the settings composables drew
// before features had pages, moved as it was (SettingsScreen.kt BlockView draws it); [Block.ids] = the index items it
// can draw; settingShown hides a row the index puts on another page (SettingsCats.elsewhere).
// SettingsPagesTest fails when a setting is drawn outside its index item's page, on two pages, or nowhere.

/** One block; [ids] = the index items whose rows it can draw (before [SettingsCats.elsewhere] hides some). */
enum class Block(vararg ids: String) {
    GENERAL("name", "report", "background", "battery-opt", "post-notifs", "widget", "orbit-saver", "setup"),
    LOOK("theme", "reduce-motion", "home-look"),
    /** Each PC's own triggers, then what Orbit does by itself (left-behind alerts, their options inside). */
    TRIGGERS("my-triggers", "left-behind", "location"),
    MISC("y-dnd"),
    /** Permissions' own screen (PermissionsScreen), Lock Orbit on it. */
    PERMS("permissions", "lock", "lock-actions"),
    PAIR("scan", "phone-code", "add-device"),
    PAIRED("paired-pcs", "paired-phones", "share-location", "hidden"),
    CONNECTIONS("home-network", "home-wifi", "tailscale"),
    ABOUT("version", "guide", "releases", "source", "licences", "privacy-page"),

    NOTIFICATIONS("otp"),
    /** The list of what other devices sent. */
    OTHER_NOTIFICATIONS("notif-list"),
    REMOTE_HINT,
    CONTROL("use-from-pc"),
    ALERTS("low-battery", "full-battery"),
    /** CalendarSection without its switch (the page's switch is that switch). */
    CALENDAR,
    AGENT_CALLS("full-screen-calls", "priority-calls", "read-calls"),
    ;

    val ids: List<String> = ids.toList()
}

object SettingsBlocks {
    private val CATEGORIES: Map<String, List<Block>> = mapOf(
        SettingsCats.GENERAL to listOf(Block.GENERAL),
        SettingsCats.LOOK to listOf(Block.LOOK),
        SettingsCats.TRIGGERS to listOf(Block.TRIGGERS),
        SettingsCats.MISC to listOf(Block.MISC),
        SettingsCats.PERMS to listOf(Block.PERMS),
        SettingsCats.PAIR to listOf(Block.PAIR),
        SettingsCats.PAIRED to listOf(Block.PAIRED),
        SettingsCats.CONN to listOf(Block.CONNECTIONS),
        SettingsCats.ABOUT to listOf(Block.ABOUT),
    )

    /** Each feature's page below its state. The permissions it still misses follow (missingPermissions, Permissions.kt). */
    private val PAGES: Map<String, List<Block>> = mapOf(
        Features.NOTIFICATIONS to listOf(Block.NOTIFICATIONS),
        Features.REMOTE to listOf(Block.REMOTE_HINT),
        Features.SCREEN to listOf(Block.CONTROL),
        Features.ALERTS to listOf(Block.ALERTS),
        Features.CALENDAR to listOf(Block.CALENDAR),
        Features.AGENTS to listOf(Block.AGENT_CALLS),
        Features.OTHER_NOTIFICATIONS to listOf(Block.OTHER_NOTIFICATIONS),
    ).mapKeys { SettingsCats.page(it.key) }

    /** The blocks of category or page [cat], in order; none for a page with nothing to set (Calls, Files…). */
    fun of(cat: String): List<Block> = CATEGORIES[cat] ?: PAGES[cat] ?: emptyList()

    /** Every category and page that has blocks (for the tests). */
    val ALL: Map<String, List<Block>> get() = CATEGORIES + PAGES
}
