// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import dev.orbit.app.BuildConfig
import dev.orbit.app.R
import dev.orbit.shared.Features
import dev.orbit.shared.SettingsSearch
import kotlinx.coroutines.delay

// Settings categories and the search index (SettingsScreen), mirroring the desktop's lib/settings.ts (same groups, in
// the same order) with the phone's own settings: no Island, Notes or Integrations; battery and left-behind
// alerts, Calendar and AI agent calls are phone-only.
// Feature pages: every feature of Settings → Features has a page of its own (SettingsCats.page), and a setting whose
// index item names a feature lives on that page and nowhere else (the index decides: ITEMS). The sections whose rows
// all moved (Calls & notifications, Sync & automation, Calendar, Clipboard & screenshots, AI agent calls) are gone;
// their ids still open where the rows went (catOf).

/** A category row in the list: [group] names its heading ("" = none). */
data class SettingsCat(val id: String, val label: String, val icon: Int, val group: String, val words: String = "") {
    val search: SettingsSearch.Cat get() = SettingsSearch.Cat(id, label, words)
}

object SettingsCats {
    const val GENERAL = "general"
    const val LOOK = "appearance"
    const val LOCK = "lock"
    const val PERMS = "permissions"
    const val PAIR = "pairing"
    const val PAIRED = "paired"
    const val CONN = "connections"
    const val ABOUT = "about"
    /** The Features page: at the top of the list (drawn there, not as a category row). */
    const val FEATURES = "features"
    /** Turn Orbit off: the panel at the very top of the list (drawn there, not as a category row). */
    const val ORBIT_OFF = "orbit-off"
    /** The two at the top of the list, drawn by the list itself: in [ALL] so search finds them. */
    val TOP = setOf(ORBIT_OFF, FEATURES)

    // Sections that are gone: every row moved to a feature's page. Kept as the [item]s' home and as old ids (catOf).
    const val MODULES = "modules"
    const val SYNC = "sync"
    const val CALENDAR = "calendar"
    const val CLIPS = "clips"
    const val AGENT_CALLS = "agent-calls"
    /** Battery & left-behind alerts, Location included: all on Battery and left-behind's page. */
    const val ALERTS = "alerts"
    /** Screen sharing: Screen view & control went to its page, "Use this phone from your PC" to Connections. */
    const val SCREEN = "screen"
    /** The sections above: no category any more. */
    val GONE = setOf(MODULES, SYNC, CALENDAR, CLIPS, AGENT_CALLS, ALERTS, SCREEN)

    /** A feature's page (features.json id): its switch, its line and the settings whose index item names it. */
    fun page(feature: String) = PAGE + feature
    /** The feature of page [cat], or null when [cat] is a category. */
    fun featureOf(cat: String?): String? = cat?.takeIf { it.startsWith(PAGE) }?.removePrefix(PAGE)
    fun isPage(cat: String?): Boolean = featureOf(cat) != null
    private const val PAGE = "feature:"
    /** A shown feature's page when it has several parts here (Features.groups): its switch, then each part's. */
    fun shownPage(shown: String) = SHOWN + shown
    /** The shown feature of page [cat], or null. */
    fun shownOf(cat: String?): String? = cat?.takeIf { it.startsWith(SHOWN) }?.removePrefix(SHOWN)
    private const val SHOWN = "shown:"
    /** The feature pages' group: never a heading, never in the list (the Features page lists them). */
    const val PAGES = "pages"

    /** Headings in order, by what people come to do; "" and "end" have none (About sits apart at the end). */
    val GROUPS = listOf("", PAGES, "Privacy & security", "Devices", "Advanced", "end")

    /**
     * The feature pages, in features.json's order (one per switch, its part), named as Features names them on Android:
     * the shown feature's name when the part is all of it here, else the part's own (FeatureTableTest checks both). A
     * part of a shown feature with several parts here opens on that feature's page ([shownPage]), its switch and rows
     * under the others'. [SettingsCat.words] lets search find a page by what it is about.
     */
    val FEATURE_PAGES = listOf(
        SettingsCat(page(Features.CALLS), "Calls and texts", R.drawable.ic_phone, PAGES, "calls sms phone answer"),
        SettingsCat(page(Features.NOTIFICATIONS), "Phone notifications", R.drawable.ic_bell, PAGES, "notifications mirror send"),
        SettingsCat(page(Features.REMOTE), "Mouse and keyboard", R.drawable.ic_mouse, PAGES, "remote control trackpad keyboard mouse"),
        SettingsCat(page(Features.SCREEN), "Screens", R.drawable.ic_pc, PAGES, "screen sharing view control remote desktop labs experimental"),
        SettingsCat(page(Features.CLIPBOARD), "Clipboard", R.drawable.ic_clipboard, PAGES, "clipboard sync copy paste"),
        SettingsCat(page(Features.SCREENSHOTS), "Screenshots and photos", R.drawable.ic_camera, PAGES, "screenshots photos pictures gallery"),
        SettingsCat(page(Features.FILES), "Files and sending", R.drawable.ic_file, PAGES, "files send share links text"),
        SettingsCat(page(Features.FIND), "Find my devices", R.drawable.ic_ring, PAGES, "find ring lost"),
        SettingsCat(page(Features.MEDIA), "Media", R.drawable.ic_play, PAGES, "media music play pause"),
        SettingsCat(page(Features.ALERTS), "Battery and left-behind", R.drawable.ic_battery, PAGES, "battery alerts accessories earbuds watch forget"),
        SettingsCat(page(Features.SYNC), "Sync and automation", R.drawable.ic_refresh, PAGES, "dnd smart triggers rules home"),
        SettingsCat(page(Features.CALENDAR), "Calendar", R.drawable.ic_table, PAGES, "meetings events"),
        SettingsCat(page(Features.NOTES), "Orbit Notes", R.drawable.ic_notes, PAGES, "notes"),
        SettingsCat(page(Features.MEETINGS), "Meetings", R.drawable.ic_meetings, PAGES, "meetings calls transcripts recordings minutes"),
        SettingsCat(page(Features.AGENTS), "AI agents", R.drawable.ic_terminal, PAGES, "ai agents claude codex mcp calls"),
        SettingsCat(page(Features.HOME), "Home", R.drawable.ic_plug, PAGES, "smart home lights plugs cameras clips routines tuya"),
        SettingsCat(page(Features.OTHER_NOTIFICATIONS), "Other devices’ notifications", R.drawable.ic_archive, PAGES, "other phone mirrored pop up"),
        SettingsCat(page(Features.PHONE_MIC), "Phone mic and camera", R.drawable.ic_mic, PAGES, "microphone camera speaker"),
    )

    // Ids are deep links too ("modules", "labs"…), so an id keeps its meaning when its label changes.
    val ALL = listOf(
        SettingsCat(ORBIT_OFF, "Turn Orbit off", R.drawable.ic_power, "", "power stop everything"),
        SettingsCat(FEATURES, "Features", R.drawable.ic_sparkles, "", "switches"),
        SettingsCat(GENERAL, "General", R.drawable.ic_phone, "", "this phone device name battery background widget"),
        SettingsCat(LOOK, "Appearance", R.drawable.ic_show, "", "look theme colour color dark light"),
    ) + FEATURE_PAGES + listOf(
        SettingsCat(LOCK, "Lock Orbit", R.drawable.ic_lock, "Privacy & security", "security app lock pin fingerprint"),
        SettingsCat(PERMS, "Permissions", R.drawable.tour_shield, "Privacy & security", "privacy access allow grant"),
        SettingsCat(PAIR, "Pair a device", R.drawable.ic_qr, "Devices", "add new pc phone scan qr"),
        SettingsCat(PAIRED, "Paired devices", R.drawable.ic_link, "Devices", "trust unpair pcs phones computers"),
        SettingsCat(CONN, "Connections", R.drawable.ic_globe, "Advanced", "network home wifi away tailscale lan adb"),
        SettingsCat(ABOUT, "About", R.drawable.ic_help, "end", "version"),
    )

    fun cat(id: String?): SettingsCat? = ALL.firstOrNull { it.id == id }

    /**
     * [id]: the item's stable key. [cat]: the section it belongs to when it names no feature; one that names a feature
     * ([FEATURE_OF]) is on that feature's page instead, and [cat] is where it was before (its old route, [HOME]).
     */
    private fun item(id: String, cat: String, label: String, words: String = "", anchor: String? = null) =
        Entry(cat, SettingsSearch.Item(FEATURE_OF[id]?.let { page(it) } ?: cat, label, words, anchor, id, FEATURE_OF[id]))

    private class Entry(val home: String, val item: SettingsSearch.Item)

    /**
     * The settings each feature hides when it is off (Features; FeatureTable.kt). Kept beside the index so a new row
     * is tagged where it is added; FeatureTableTest checks every id here is indexed and every feature is known.
     */
    private val FEATURE_OF: Map<String, String> = mapOf(
        Features.CALLS to listOf("m-calls", "share-calls", "pause-on-call"),
        Features.NOTIFICATIONS to listOf("m-notifs", "send-notifs", "otp", "replies", "excluded"),
        Features.OTHER_NOTIFICATIONS to listOf("other-notifs", "popups-inorbit", "popups-apps", "notif-list"),
        Features.REMOTE to listOf("m-remote"),
        Features.SCREEN to listOf("screen-view"),
        Features.ALERTS to listOf("low-battery", "full-battery", "left-behind", "left-try", "location"),
        Features.MEDIA to listOf("y-media", "other-media"),
        Features.SYNC to listOf("y-dnd", "home-wifi"),
        Features.CALENDAR to listOf("calendar"),
        Features.CLIPBOARD to listOf("clip-sync"),
        Features.SCREENSHOTS to listOf("shots-send", "shots-receive", "photos"),
        Features.PHONE_MIC to listOf("always-allowed"),
        Features.AGENTS to listOf("full-screen-calls", "priority-calls", "try-call", "try-priority"),
    ).flatMap { (f, ids) -> ids.map { it to f } }.toMap()

    /**
     * The settings shown only with About → Advanced settings on: tuning, test and developer rows, and the switches a
     * feature's own switch (Features) already covers. Their values keep applying while hidden.
     */
    val ADVANCED: Set<String> = setOf(
        "wifi-name", "orbit-saver-follow", "use-from-pc", "share-calls", "send-notifs", "left-try", "try-call", "try-priority",
    )

    fun isAdvanced(i: SettingsSearch.Item): Boolean = i.id in ADVANCED

    /** Whether every setting the row titled [title] in [cat] names is advanced. */
    fun advancedOnly(cat: String, title: String): Boolean = named(cat, title).let { it.isNotEmpty() && it.all(::isAdvanced) }

    /** [search] without the advanced settings while Advanced settings is off (a category found only by them goes too). */
    fun search(query: String, advanced: Boolean): List<Pair<SettingsCat, List<SettingsSearch.Item>>> =
        search(query).mapNotNull { (k, items) ->
            val kept = if (advanced) items else items.filterNot(::isAdvanced)
            if (items.isNotEmpty() && kept.isEmpty()) null else k to kept
        }

    /** The index ids each feature hides (for FeatureTableTest and the report). */
    fun featureItems(): Map<String, List<String>> = FEATURE_OF.entries.groupBy({ it.value }, { it.key })

    /** Every setting the search finds; the label (or anchor) is the title of the row it scrolls to. */
    private val ENTRIES = listOf(
        // Never a feature's: found whatever is off (FeatureTableTest).
        item("orbit-off", ORBIT_OFF, "Turn Orbit off", "turn on power pause stop everything flight airplane quiet"),
        item("features", FEATURES, "Features", "turn on off switch calls notifications remote screen clipboard screenshots files find media alerts sync calendar notes agents"),
        item("name", GENERAL, "Name", "rename phone"),
        item("report", GENERAL, "Share battery and network", "report state"),
        item("wifi-name", GENERAL, "Show Wi-Fi name", "ssid wifi location"),
        item("background", GENERAL, "Run in background", "background closed autostart rings files"),
        item("battery-opt", GENERAL, "Battery", "optimisation optimization unrestricted doze"),
        item("post-notifs", GENERAL, "Notifications", "allow post rings"),
        item("widget", GENERAL, "Widget devices", "widget home screen order"),
        item("orbit-saver", GENERAL, "Orbit power saver", "eco save power battery energy low power refresh animations"),
        item("orbit-saver-follow", GENERAL, "With Battery Saver", "android battery saver power saver eco automatic"),
        item("theme", LOOK, "Theme", "dark light system mode"),
        item("reduce-motion", LOOK, "Reduce motion", "animations"),
        item("home-look", LOOK, "Home look", "home screen layout customise customize sections order accent colour color overview focus board console rings cards greeting"),
        item("lock", LOCK, "Lock Orbit", "pin password fingerprint face biometric"),
        item("lock-actions", LOCK, "Also for power actions & screen control", "shut down restart sign out", anchor = "Lock Orbit"),
        item("permissions", PERMS, "Permissions", "allow grant access location microphone camera sms notification nearby bluetooth contacts calendar photos"),
        item("scan", PAIR, "Scan a pairing code", "qr pc phone camera"),
        item("phone-code", PAIR, "Show this phone's code", "pair phone qr"),
        item("add-device", PAIR, "Add a device", "bluetooth nas address earbuds watch tag other"),
        item("paired-pcs", PAIRED, "Paired PCs", "unpair trust computer"),
        item("paired-phones", PAIRED, "Paired phones", "unpair trust phone"),
        item("share-location", PAIRED, "Share location with my phones", "location find left behind"),
        item("hidden", PAIRED, "Hidden devices", "unhide show hidden"),
        item("screen-view", SCREEN, "Screen view & control", "screen share remote desktop labs experimental"),
        item("use-from-pc", CONN, "Use this phone from your PC", "adb wireless debugging developer mirror screen control accessibility mouse keyboard"),
        item("m-calls", MODULES, "Calls & SMS", "phone call answer sms text reply telephony", anchor = "Calls & SMS"),
        item("share-calls", MODULES, "Share calls & SMS with my devices", "phone call sms text", anchor = "Calls & SMS"),
        item("m-notifs", MODULES, "Notifications", "mirror send notification access", anchor = "Notifications"),
        item("send-notifs", MODULES, "Send my notifications", "mirror share", anchor = "Notifications"),
        item("otp", MODULES, "Forward one-time codes", "otp 2fa sms", anchor = "Notifications"),
        item("replies", MODULES, "Replies from PCs", "reply answer message whatsapp telegram button action", anchor = "Notifications"),
        item("other-notifs", MODULES, "Show other devices' notifications", "mirror other phone", anchor = "Notifications"),
        item("excluded", MODULES, "Excluded apps", "exclude block", anchor = "Notifications"),
        item("pause-on-call", MODULES, "Pause PC media on incoming call", "pause call"),
        item("m-remote", MODULES, "Remote control", "trackpad keyboard mouse"),
        item("popups-inorbit", MODULES, "Notifications from other devices", "in orbit only pop up popup quiet keep inside mirrored alerts"),
        item("popups-apps", MODULES, "Allowed to pop up", "allow allowlist approved apps popup", anchor = "Notifications from other devices"),
        item("notif-list", MODULES, "Notifications in Orbit", "list inbox received mirrored alerts clear dismiss"),
        item("low-battery", ALERTS, "Low battery", "battery alert"),
        item("full-battery", ALERTS, "Fully charged", "charge 100"),
        item("left-behind", ALERTS, "Left-behind alerts", "forget earbuds watch accessories"),
        item("left-try", ALERTS, "Test alert", "try left behind sound vibration", anchor = "Left-behind alerts"),
        item("location", ALERTS, "Location", "gps background last seen"),
        item("y-media", SYNC, "Sync media", "pause play music"),
        item("y-dnd", SYNC, "Sync Do Not Disturb", "dnd quiet"),
        item("other-media", SYNC, "Show other devices' media", "notification controls snooze"),
        item("home-wifi", SYNC, "Home Wi-Fi", "home away smart triggers wifi automation rules"),
        item("calendar", CALENDAR, "Show my calendar on my PCs", "meetings events island join"),
        item("clip-sync", CLIPS, "Clipboard sync", "copy paste"),
        item("shots-send", CLIPS, "Send new screenshots to", "screenshot send"),
        item("shots-receive", CLIPS, "Receive screenshots", "screenshot pictures"),
        item("photos", CLIPS, "Share photos with", "photos gallery browse"),
        item("always-allowed", CLIPS, "Always allowed", "mic microphone camera revoke"),
        item("full-screen-calls", AGENT_CALLS, "Full-screen calls", "lock screen"),
        item("priority-calls", AGENT_CALLS, "Priority calls through Do Not Disturb", "dnd silent alarm"),
        item("try-call", AGENT_CALLS, "Try a call", "test ring"),
        item("try-priority", AGENT_CALLS, "Try a priority call", "test ring alarm"),
        item("home-network", CONN, "Home network", "lan wifi local"),
        item("tailscale", CONN, "Away from home", "tailscale vpn tailnet anywhere remote"),
        item("version", ABOUT, "Updates", "update version new release play store"),
        item("guide", ABOUT, "Tour and what's new", "tour quick start guide help learn orbit get to know"),
        item("releases", ABOUT, "All release notes", "changelog"),
        item("licences", ABOUT, "Open-source licences", "license licence gpl source code notices third party"),
        item("privacy-page", ABOUT, "Privacy", "privacy policy data what leaves tracking analytics"),
        item("setup", ABOUT, "Run setup again", "onboarding welcome"),
        item("advanced", ABOUT, "Advanced settings", "developer tuning test more options hidden show all"),
    )

    /** Every setting, in the index's order (see [ENTRIES]). */
    val ITEMS: List<SettingsSearch.Item> = ENTRIES.map { it.item }

    /** Where each item was before feature pages (its [item] `cat`): the report's table and [catOf]'s old ids. */
    val HOME: Map<String, String> = ENTRIES.associate { it.item.id to it.home }

    /** Old ids (palette entries, deep links, the one-page sections, the old Labs category) → their category. */
    private val ALIASES = mapOf(
        "phone" to GENERAL, "quick" to GENERAL, "pcs" to PAIRED, "phones" to PAIRED, "media" to CLIPS, "pair" to PAIR,
        "labs" to SCREEN,
    )

    /** Old ids whose rows went to a category that stays, and the row a jump there scrolls to. */
    private val MOVED_ROWS = mapOf(SCREEN to (CONN to "Use this phone from your PC"))

    /** The row a jump to old id [anchor] scrolls to, or null (most ids name a whole page). */
    fun rowOf(anchor: String?): String? = MOVED_ROWS[ALIASES[anchor] ?: anchor]?.second

    /**
     * A gone section's id → where its rows went: the one page that took them all, or Features when they went to
     * several (Calls & notifications → Calls and texts, Phone notifications, Remote control…).
     */
    fun moved(old: String): String {
        val pages = ITEMS.filter { HOME[it.id] == old && it.cat != old }.map { it.cat }.distinct()
        return pages.singleOrNull() ?: FEATURES
    }

    /** The category or page a jump to [anchor] opens: a category, a page, an old id or a gone section's id. */
    fun catOf(anchor: String?): String? {
        val id = ALIASES[anchor] ?: anchor ?: return null
        return when {
            ALL.any { it.id == id } -> id
            id in MOVED_ROWS -> MOVED_ROWS.getValue(id).first
            id in GONE -> moved(id)
            else -> null
        }
    }

    /** Whether index item [i] shows: its feature isn't off ([off] = FeatureTable.offIds). */
    fun itemOn(i: SettingsSearch.Item, off: Set<String>): Boolean = i.feature == null || i.feature !in off

    /** A category shows unless every one of its settings belongs to a feature that is off (Calendar with Calendar off). */
    fun catShown(cat: String, off: Set<String> = emptySet()): Boolean {
        val all = ITEMS.filter { it.cat == cat }
        return all.isEmpty() || all.any { itemOn(it, off) }
    }

    /** Whether [i] is its feature's switch (FeatureTable `master`: Calls & SMS, Calendar…), drawn as its page's switch. */
    fun isSwitch(i: SettingsSearch.Item): Boolean = i.feature?.let { FeatureTable.row(it)?.master } == i.id

    /** Whether the row titled [title] in [cat] is hidden by Features: everything named or anchored there is off. */
    fun featureOff(cat: String, title: String, off: Set<String>): Boolean {
        if (off.isEmpty()) return false
        val named = named(cat, title)
        return named.isNotEmpty() && named.none { itemOn(it, off) }
    }

    /**
     * Whether the row titled [title] belongs to another category or page, not to [cat]: a block two pages share
     * (SettingsBlocks.kt) draws on each only the rows indexed there.
     */
    fun elsewhere(cat: String, title: String): Boolean =
        named(cat, title).isEmpty() && ITEMS.any { it.cat != cat && (it.label.equals(title, true) || it.target.equals(title, true)) }

    private fun named(cat: String, title: String) =
        ITEMS.filter { it.cat == cat && (it.label.equals(title, true) || it.target.equals(title, true)) }

    fun search(query: String): List<Pair<SettingsCat, List<SettingsSearch.Item>>> =
        SettingsSearch.search(query, ALL.map { it.search }, ITEMS).mapNotNull { h -> cat(h.cat.id)?.let { it to h.items } }
}

/** The row a search result points at: a [SettingRow] (or [settingHighlight]) with this title; [seq] restarts the tint. */
@Immutable
data class SettingTarget(val title: String, val seq: Int)

val LocalSettingTarget = compositionLocalOf<SettingTarget?> { null }

/** When this row is the search's pick: scroll it into view and tint it for 1.6 s (like the desktop). */
@Composable
fun settingHighlight(title: String): Modifier {
    val t = LocalSettingTarget.current
    if (t == null || !t.title.equals(title, ignoreCase = true)) return Modifier
    val c = Orbit.colors
    val req = remember { BringIntoViewRequester() }
    var lit by remember { mutableStateOf(false) }
    val tint by animateColorAsState(if (lit) c.live.copy(alpha = 0.16f) else Color.Transparent, tween(if (lit) 150 else 600), label = "hit")
    LaunchedEffect(t.seq) {
        withFrameNanos {} // laid out first
        withFrameNanos {}
        runCatching { req.bringIntoView() }
        lit = true
        delay(1600)
        lit = false
    }
    return Modifier.bringIntoViewRequester(req).background(tint)
}
