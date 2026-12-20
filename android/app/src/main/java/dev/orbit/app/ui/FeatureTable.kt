// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import dev.orbit.app.data.SettingsData
import dev.orbit.shared.Features

// The Features table on this phone: for each feature of features.json, what its switch reads and writes and what it
// hides when it is off. A feature that was already a master switch IS that switch here (nothing new to keep in step);
// the others are FeatureSwitches. The settings rows a feature hides are the index items that name it
// (SettingsCats.ITEMS, `feature`): one place, so the pages, search and the palette agree.
// FeatureTableTest fails when a feature has no row, a row has no feature, or the words break the rules.

object FeatureTable {
    /**
     * One feature. [switch] = what it reads and writes, in words for the report and the tests; [isOn] reads it from
     * the settings and the new switches; [hides] = what goes away besides its settings rows; [refuses] = what it turns
     * down when something asks (a PC's message, a shortcut); [new] = a switch of its own (FeatureSwitches). [master] =
     * the index item that is this switch (a setting before Features), drawn as its page's switch, not twice.
     */
    class Row(
        val id: String, val switch: String, val hides: String, val refuses: String,
        val isOn: (SettingsData, Set<String>) -> Boolean, val new: Boolean = false, val master: String? = null,
    )

    /** A module, read the way its switch always read it (Calls and Notifications keep their v2 switch). */
    private fun module(id: String) = { s: SettingsData, _: Set<String> ->
        id in s.modules || (id == ModuleIds.CALLS && s.shareTelephony) || (id == ModuleIds.NOTIFICATIONS && s.sendNotifications)
    }
    private fun own(id: String) = { _: SettingsData, off: Set<String> -> id !in off }

    val ROWS: List<Row> = listOf(
        Row(Features.CALLS, "Calls & SMS module (modules.calls)", "nothing else",
            "the PC's calls, texts and contacts requests (as the module did)", module(ModuleIds.CALLS), master = "m-calls"),
        Row(Features.NOTIFICATIONS, "Notifications module (modules.notifications)", "Notifications rows",
            "replies and dismissals from PCs (as the module did)", module(ModuleIds.NOTIFICATIONS), master = "m-notifs"),
        Row(Features.REMOTE, "Remote control module (modules.remote)", "Touchpad in Quick search and device pages",
            "opening the touchpad", module(ModuleIds.REMOTE), master = "m-remote"),
        Row(Features.SCREEN, "new: screen", "Control from your PC; Screen in Quick search and device pages",
            "opening a PC's screen", own(Features.SCREEN), new = true),
        Row(Features.CLIPBOARD, "Clipboard sync (clipboardSync)", "nothing else",
            "automatic clipboard both ways (as the setting did)", { s, _ -> s.clipboardSync }, master = "clip-sync"),
        Row(Features.SCREENSHOTS, "new: screenshots", "nothing else",
            "PC screenshots, this phone's screenshots and photo requests", own(Features.SCREENSHOTS), new = true),
        Row(Features.FILES, "new: files", "Send on Home and the share sheet's targets",
            "files, links and text sent to this phone", own(Features.FILES), new = true),
        Row(Features.FIND, "new: find", "Ring in Quick search and device pages",
            "rings from PCs and phones", own(Features.FIND), new = true),
        Row(Features.MEDIA, "new: media", "the player on Home; media in Quick search",
            "media controls from PCs; this phone's now-playing in its report", own(Features.MEDIA), new = true),
        Row(Features.ALERTS, "new: alerts", "Battery and left-behind rows",
            "left-behind alerts from other phones", own(Features.ALERTS), new = true),
        Row(Features.SYNC, "new: sync", "nothing else",
            "Do Not Disturb and synced settings from PCs",
            // Shown as a part of Media: on while the others pause too (syncMedia, every device's), off with Media.
            { s, off -> Features.SYNC !in off && Features.MEDIA !in off && s.syncMedia }, new = true),
        Row(Features.CALENDAR, "Calendar (calendarSync)", "its permission row",
            "nothing; it only sends", { s, _ -> s.calendarSync }, master = "calendar"),
        Row(Features.NOTES, "new: notes", "Notes on Home", "the notes sync in the background", own(Features.NOTES), new = true),
        Row(Features.MEETINGS, "new: meetings", "Meetings on Home and its screen",
            "opening the Meetings screen (a link into it lands on Home)", own(Features.MEETINGS), new = true),
        Row(Features.AGENTS, "new: agents", "AI agent call rows; Agents on Home",
            "AI agents' calls and presence checks", own(Features.AGENTS), new = true),
        Row(Features.HOME, "new: home", "Home on a PC's page and its screen",
            "opening Home and camera alerts' live view (the alert still shows)", own(Features.HOME), new = true),
        Row(Features.OTHER_NOTIFICATIONS, "Show other devices' notifications (showOtherNotifications)",
            "Other devices' notification rows", "other devices' notifications (as the setting did)", { s, _ -> s.showOtherNotifications },
            master = "other-notifs"),
        Row(Features.PHONE_MIC, "new: phone-mic", "nothing else", "a PC asking for this phone's mic or camera",
            own(Features.PHONE_MIC), new = true),
    )

    fun row(id: String): Row? = ROWS.firstOrNull { it.id == id }

    /** Features whose turning on leads into a setup (a disclosure, a permission): from Features, it then opens its page. */
    val SETUP = setOf(Features.CALLS, Features.NOTIFICATIONS, Features.CALENDAR)

    /** Every feature that is off now: its settings rows and everything listed under [Row.hides] are hidden. */
    fun offIds(s: SettingsData?, newOff: Set<String>): Set<String> =
        if (s == null) newOff else ROWS.filterNot { it.isOn(s, newOff) }.mapTo(mutableSetOf()) { it.id }
}
