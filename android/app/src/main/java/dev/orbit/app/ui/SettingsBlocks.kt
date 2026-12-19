// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import dev.orbit.shared.Features

// What each Settings category and each feature's page is made of. A block is a piece the settings composables drew
// before features had pages, moved as it was (SettingsScreen.kt BlockView draws it); [Block.ids] = the index items it
// can draw. A block two pages share (the notification panel, SyncSection, the PC media panel) draws on each page only
// the rows indexed there: settingShown hides a row the index puts on another page (SettingsCats.elsewhere).
// SettingsPagesTest fails when a setting is drawn outside its index item's page, on two pages, or nowhere.

/** One block; [ids] = the index items whose rows it can draw (before [SettingsCats.elsewhere] hides some). */
enum class Block(vararg ids: String) {
    GENERAL("name", "report", "wifi-name", "background", "battery-opt", "post-notifs", "widget", "orbit-saver", "orbit-saver-follow"),
    LOOK("theme", "reduce-motion", "home-look"),
    LOCK("lock", "lock-actions"),
    PAIR("scan", "phone-code", "add-device"),
    PAIRED("paired-pcs", "paired-phones", "share-location", "hidden"),
    ADB("use-from-pc"),
    CONNECTIONS("home-network", "tailscale"),
    ABOUT("version", "guide", "releases", "licences", "privacy-page", "setup", "advanced"),

    /** Calls & SMS's details (TelephonyPanel): what was under its module switch. */
    TELEPHONY("share-calls"),
    PAUSE_ON_CALL("pause-on-call"),
    /** Notifications' details (NotificationSyncPanel); two of its rows belong to other pages. */
    NOTIFICATION_SYNC("send-notifs", "otp", "replies", "other-notifs", "excluded", "pause-on-call"),
    /** "From your other devices" (OtherNotificationsPanel). */
    OTHER_NOTIFICATIONS("popups-inorbit", "popups-apps", "notif-list"),
    /** Remote control's details: a hint, nothing to set. */
    REMOTE_HINT,
    SCREEN_VIEW("screen-view"),
    /** AlertsPanel and, below it, the Location row (its section's whole page before). */
    ALERTS("low-battery", "full-battery", "left-behind", "left-try", "location"),
    /** SyncSection: Media's two rows and Sync's Do Not Disturb. */
    SYNC("y-media", "y-dnd", "other-media"),
    HOME_WIFI("home-wifi"),
    /** CalendarSection without its switch (the page's switch is that switch). */
    CALENDAR,
    /** PcMediaSection: Screenshots and photos' three, Phone mic and camera's Always allowed. */
    PC_MEDIA("shots-send", "shots-receive", "photos", "always-allowed"),
    AGENT_CALLS("full-screen-calls", "priority-calls", "try-call", "try-priority"),
    ;

    val ids: List<String> = ids.toList()
}

object SettingsBlocks {
    private val CATEGORIES: Map<String, List<Block>> = mapOf(
        SettingsCats.GENERAL to listOf(Block.GENERAL),
        SettingsCats.LOOK to listOf(Block.LOOK),
        SettingsCats.LOCK to listOf(Block.LOCK),
        SettingsCats.PAIR to listOf(Block.PAIR),
        SettingsCats.PAIRED to listOf(Block.PAIRED),
        SettingsCats.CONN to listOf(Block.CONNECTIONS, Block.ADB),
        SettingsCats.ABOUT to listOf(Block.ABOUT),
    )

    /** Each feature's page below its switch, in the order and under the headings the rows had before. */
    private val PAGES: Map<String, List<Block>> = mapOf(
        Features.CALLS to listOf(Block.TELEPHONY, Block.PAUSE_ON_CALL),
        Features.NOTIFICATIONS to listOf(Block.NOTIFICATION_SYNC),
        Features.REMOTE to listOf(Block.REMOTE_HINT),
        Features.SCREEN to listOf(Block.SCREEN_VIEW),
        Features.SCREENSHOTS to listOf(Block.PC_MEDIA),
        Features.MEDIA to listOf(Block.SYNC),
        Features.ALERTS to listOf(Block.ALERTS),
        Features.SYNC to listOf(Block.SYNC, Block.HOME_WIFI),
        Features.CALENDAR to listOf(Block.CALENDAR),
        Features.AGENTS to listOf(Block.AGENT_CALLS),
        Features.OTHER_NOTIFICATIONS to listOf(Block.OTHER_NOTIFICATIONS),
        Features.PHONE_MIC to listOf(Block.PC_MEDIA),
    ).mapKeys { SettingsCats.page(it.key) }

    /** The blocks of category or page [cat], in order; none for a page with nothing to set (Files, Find…). */
    fun of(cat: String): List<Block> = CATEGORIES[cat] ?: PAGES[cat] ?: emptyList()

    /** Every category and page that has blocks (for the tests). */
    val ALL: Map<String, List<Block>> get() = CATEGORIES + PAGES
}
