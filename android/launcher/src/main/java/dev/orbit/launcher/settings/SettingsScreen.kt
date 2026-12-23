// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import dev.orbit.launcher.apps.AppEntry
import dev.orbit.launcher.apps.DrawerMode
import dev.orbit.launcher.deck.DeckTurn
import dev.orbit.launcher.home.Hand
import dev.orbit.launcher.home.SearchTarget
import dev.orbit.launcher.home.SearchTargets
import dev.orbit.launcher.ui.Glyph
import androidx.compose.foundation.layout.heightIn
import dev.orbit.launcher.ui.AppIcon
import dev.orbit.launcher.ui.Gap
import dev.orbit.launcher.ui.Hairline
import dev.orbit.launcher.ui.IconButton48
import dev.orbit.launcher.ui.OrbitSwitch
import dev.orbit.launcher.ui.QuietButton
import dev.orbit.launcher.ui.SectionLabel
import dev.orbit.launcher.ui.SettingRow
import dev.orbit.launcher.ui.pressable
import dev.orbit.launcher.ui.rememberHaptics
import dev.orbit.shared.R
import dev.orbit.ui.Orbit

/**
 * The launcher's few settings, on one page: home app, deck mode, the deck's sections and their order, the pinned
 * apps, suggestions and Routines (a page of their own, [onRoutines]), the clock. Nothing here leaves the device.
 */
@Composable
fun SettingsPage(
    prefs: LauncherPrefs, store: PrefsStore, favourites: List<AppEntry>, hidden: List<AppEntry>, notesGranted: Boolean, isHome: Boolean,
    accentFromOrbit: Boolean, version: String, onSetHome: () -> Unit, onNotes: (Boolean) -> Unit, onCleared: () -> Unit, onBack: () -> Unit,
    onRoutines: () -> Unit = {}, onClear: () -> Unit = { store.clearHistory() }, orbitMissing: Boolean = false, onOrbit: () -> Unit = {},
    assistants: List<AppEntry> = emptyList(), calendarGranted: Boolean = false, onMeeting: (Boolean) -> Unit = { store.setMeeting(it) },
) {
    val c = Orbit.colors
    val haptics = rememberHaptics()
    val phone = DeckTurn.phone(LocalConfiguration.current.smallestScreenWidthDp)
    Box(Modifier.fillMaxSize().background(c.bg).windowInsetsPadding(WindowInsets.safeDrawing), contentAlignment = Alignment.TopCenter) {
        Column(Modifier.widthIn(max = 640.dp).fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = 40.dp)) {
            Row(Modifier.fillMaxWidth().padding(start = 6.dp, top = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                IconButton48(R.drawable.ic_chevron_left, "Back", onBack, tint = c.text, size = 22.dp)
                Text("Launcher settings", style = MaterialTheme.typography.titleLarge, color = c.text, modifier = Modifier.semantics { heading() })
            }
            Gap(h = 8.dp)

            SettingRow("Home app", if (isHome) "Orbithread Launcher is your home screen." else "Another app is your home screen.", onClick = if (isHome) null else onSetHome) {
                if (!isHome) QuietButton("Set as home app", onSetHome)
            }
            Hairline(Modifier.padding(horizontal = 20.dp))
            SettingRow("Orbithread app", if (orbitMissing) "Not on this device. Opens its download page in your browser." else "Pairing, your PCs and everything else live there.", onClick = onOrbit) {
                QuietButton(if (orbitMissing) "Get Orbithread" else "Open Orbithread", onOrbit)
            }

            Label("Deck")
            if (phone) {
                SettingRow(
                    "Open the deck when turned sideways",
                    "Turn the phone on its side on any home page for a full-screen deck: what is playing, your shortcuts as keys, your agents and their limits. It also turns while Android's rotation is locked.",
                    onClick = { haptics.confirm(); store.setSidewaysDeck(!prefs.sidewaysDeck) }, toggled = prefs.sidewaysDeck,
                ) { OrbitSwitch(prefs.sidewaysDeck) }
                Hairline(Modifier.padding(horizontal = 20.dp))
                SettingRow(
                    "1 Hz when the deck is dark",
                    "After a minute without a touch, the sideways deck moves once a second instead of smoothly, to save battery. Screens that support 1 Hz can slow down to it.",
                    onClick = { haptics.confirm(); store.setDeckOneHz(!prefs.deckOneHz) }, toggled = prefs.deckOneHz,
                ) { OrbitSwitch(prefs.deckOneHz) }
                Hairline(Modifier.padding(horizontal = 20.dp))
            }
            SettingRow(
                "Use this device as a deck",
                if (phone) "Upright too, for a phone on a stand: full screen. The deck page (swipe left from home) stays visible."
                else "For a tablet on a stand: full screen. The deck page (swipe left from home) stays visible.",
                onClick = { haptics.confirm(); store.setDeckMode(!prefs.deckMode) }, toggled = prefs.deckMode,
            ) { OrbitSwitch(prefs.deckMode) }
            Hairline(Modifier.padding(horizontal = 20.dp))
            SettingRow(
                "Keep the screen on while charging", "While the deck shows. On battery the screen turns off as usual.",
                onClick = { haptics.confirm(); store.setDeckAwake(!prefs.deckAwake) }, toggled = prefs.deckAwake,
            ) { OrbitSwitch(prefs.deckAwake) }

            Label("Hand")
            Choices(Hand.entries.map { it.label to (prefs.hand == it) }) { i -> haptics.confirm(); store.setHand(Hand.entries[i]) }
            Text("Home's buttons, the search bar, the app drawer's buttons and its letter strip sit on this side, in reach of your thumb.",
                style = MaterialTheme.typography.bodySmall, color = c.faint, modifier = Modifier.padding(horizontal = 20.dp, vertical = 4.dp))

            Label("Search")
            Text("Typing in the search bar looks through your apps first. The search bar's own button, and the row after the apps, go to:",
                style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.padding(horizontal = 20.dp, vertical = 4.dp))
            val targets = buildList {
                add(Triple<SearchTarget, String, AppEntry?>(SearchTarget.Google, "Google", null))
                add(Triple<SearchTarget, String, AppEntry?>(SearchTarget.Assistant, "The phone's assistant", null))
                assistants.forEach { add(Triple<SearchTarget, String, AppEntry?>(SearchTarget.App(it.packageName), SearchTargets.known(it.packageName)?.name ?: it.label, it)) }
                (prefs.search as? SearchTarget.App)?.takeIf { t -> assistants.none { it.packageName == t.pkg } }?.let {
                    add(Triple<SearchTarget, String, AppEntry?>(it, (SearchTargets.known(it.pkg)?.name ?: "This app") + " (not installed: opens its website)", null))
                }
            }
            targets.forEach { (t, name, app) ->
                val on = prefs.search == t
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 56.dp).pressable { haptics.confirm(); store.setSearch(t) }.padding(horizontal = 20.dp)
                        .semantics(mergeDescendants = true) { role = Role.RadioButton; selected = on },
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (app != null) AppIcon(app.key, 32.dp) else Glyph(if (t == SearchTarget.Google) R.drawable.ic_globe else R.drawable.ic_sparkles, c.muted, 20.dp, Modifier.padding(6.dp))
                    Gap(w = 14.dp)
                    Text(name, style = MaterialTheme.typography.titleMedium, color = c.text, maxLines = 1, modifier = Modifier.weight(1f))
                    if (on) Glyph(R.drawable.ic_check, c.text, 20.dp)
                }
            }
            if (assistants.isEmpty()) Text("Claude, ChatGPT, Gemini, Perplexity or Copilot show up here once installed.",
                style = MaterialTheme.typography.bodySmall, color = c.faint, modifier = Modifier.padding(horizontal = 20.dp, vertical = 4.dp))

            Label("App drawer")
            Choices(DrawerMode.entries.map { it.label to (prefs.drawer == it) }) { i -> haptics.confirm(); store.setDrawer(DrawerMode.entries[i]) }

            Label("Next meeting")
            SettingRow(
                "Show my next meeting",
                when {
                    !prefs.meeting -> "Off."
                    calendarGranted -> "Under the clock: the meeting on now, or the next one in the coming day and a half. Read from this phone's calendar while home is on screen; nothing is kept or sent."
                    else -> "Under the clock. Tap the line on home to let Orbithread Launcher read this phone's calendar; nothing is kept or sent."
                },
                onClick = { haptics.confirm(); onMeeting(!prefs.meeting) }, toggled = prefs.meeting,
            ) { OrbitSwitch(prefs.meeting) }

            Label("Deck sections")
            prefs.sections.forEachIndexed { i, s ->
                SettingRow(s.section.label, if (s.on) null else "Hidden", onClick = { haptics.confirm(); store.setSections(prefs.sections.map { if (it.section == s.section) it.copy(on = !it.on) else it }) }, toggled = s.on) {
                    IconButton48(R.drawable.ic_chevron_left, "Move ${s.section.label} up", { store.setSections(PrefsCodec.move(prefs.sections, i, -1)) }, Modifier.rotated(90f), enabled = i > 0)
                    IconButton48(R.drawable.ic_chevron_right, "Move ${s.section.label} down", { store.setSections(PrefsCodec.move(prefs.sections, i, 1)) }, Modifier.rotated(90f), enabled = i < prefs.sections.lastIndex)
                    OrbitSwitch(s.on)
                }
            }
            Text("A section with nothing to show stays out of the way by itself.", style = MaterialTheme.typography.bodySmall, color = c.faint, modifier = Modifier.padding(horizontal = 20.dp, vertical = 4.dp))

            Label("Pinned to home")
            if (favourites.isEmpty()) {
                Text("No apps pinned. In the app list, press and hold an app and choose Pin to home. Up to ${PrefsCodec.MAX_FAVOURITES} fit.",
                    style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp))
            }
            favourites.forEachIndexed { i, app ->
                val keys = favourites.map { it.key }
                Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 8.dp, top = 4.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    AppIcon(app.key, 36.dp)
                    Gap(w = 14.dp)
                    Text(app.label, style = MaterialTheme.typography.titleMedium, color = c.text, maxLines = 1, modifier = Modifier.weight(1f))
                    IconButton48(R.drawable.ic_chevron_left, "Move ${app.label} earlier", { store.setFavourites(PrefsCodec.move(keys, i, -1)) }, enabled = i > 0)
                    IconButton48(R.drawable.ic_chevron_right, "Move ${app.label} later", { store.setFavourites(PrefsCodec.move(keys, i, 1)) }, enabled = i < favourites.lastIndex)
                    IconButton48(R.drawable.ic_close, "Unpin ${app.label}", { store.setFavourites(keys - app.key) }, size = 16.dp)
                }
            }

            Label("Suggestions")
            SettingRow(
                "Suggest apps",
                "The free places on home and the top of the app list show the apps you are most likely to open next, worked out from what you open here, and when (counted by hour, for 60 days at most). Off keeps nothing of what you open.",
                onClick = { haptics.confirm(); store.setSuggest(!prefs.suggest) }, toggled = prefs.suggest,
            ) { OrbitSwitch(prefs.suggest) }
            if (prefs.suggest) {
                val notes = prefs.suggestNotes && notesGranted
                Hairline(Modifier.padding(horizontal = 20.dp))
                SettingRow(
                    "Use notifications for suggestions",
                    when {
                        notes -> "An app with a new notification moves up and its icon gets a dot. Orbithread Launcher looks only at which app it is from, its kind and when it came, never at what it says."
                        prefs.suggestNotes -> "Waiting for notification access. Tap to turn it on for Orbithread Launcher in Android's settings."
                        notesGranted -> "Off. Android's notification access for Orbithread Launcher is still on, but the launcher isn't listening; you can take it back in Android's settings."
                        else -> "An app with a new notification moves up and its icon gets a dot. Opens Android's notification access. Orbithread Launcher looks only at which app a notification is from, its kind and when it came, never at what it says."
                    },
                    onClick = { haptics.confirm(); onNotes(!notes) }, toggled = notes,
                ) { OrbitSwitch(notes) }
                Hairline(Modifier.padding(horizontal = 20.dp))
                SettingRow("Routines", "Room on home for the apps of the moment you are in: study, work, freelance, on the move, headphones on.", onClick = onRoutines) {
                    IconButton48(R.drawable.ic_chevron_right, "Open Routines", onRoutines)
                }
                Hairline(Modifier.padding(horizontal = 20.dp))
                SettingRow("Clear suggestion history", "Forget what was opened and when, and every Not now. Suggestions start again from nothing.") {
                    QuietButton("Clear", { haptics.confirm(); onClear(); onCleared() })
                }
                if (hidden.isNotEmpty()) {
                    Text("Not suggested", style = MaterialTheme.typography.labelLarge, color = c.muted, modifier = Modifier.padding(start = 20.dp, top = 12.dp, bottom = 2.dp))
                    hidden.forEach { app ->
                        Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, top = 4.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                            AppIcon(app.key, 36.dp)
                            Gap(w = 14.dp)
                            Text(app.label, style = MaterialTheme.typography.titleMedium, color = c.text, maxLines = 1, modifier = Modifier.weight(1f))
                            QuietButton("Suggest again", { store.setHidden(prefs.hidden - app.key) })
                        }
                    }
                }
            }
            Text("All of this is worked out on this device and stays on it. Orbithread Launcher can't go online.", style = MaterialTheme.typography.bodySmall, color = c.faint,
                modifier = Modifier.padding(horizontal = 20.dp, vertical = 6.dp))

            Label("Clock")
            Row(Modifier.padding(horizontal = 20.dp, vertical = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                ClockStyle.entries.forEach { style ->
                    val on = prefs.clock == style
                    Box(
                        Modifier.pressable { store.setClock(style) }.clip(RoundedCornerShape(999.dp)).background(if (on) c.accent else c.raised)
                            .padding(horizontal = 16.dp, vertical = 14.dp).semantics { role = Role.RadioButton; selected = on },
                    ) { Text(style.label, style = MaterialTheme.typography.labelLarge, color = if (on) c.accentText else c.text) }
                }
            }

            Label("Look")
            SettingRow("Accent", if (accentFromOrbit) "The one you picked in Orbithread: Settings, Appearance." else "Orbithread's own. Pick another in Orbithread: Settings, Appearance.")
            Hairline(Modifier.padding(horizontal = 20.dp))
            SettingRow("Text and background", "Follow your wallpaper: dark text on a light one, light text on a dark one.")

            Label("About")
            SettingRow("Orbithread Launcher $version", "It can't go online: it has no internet permission. What it shows of your PCs comes from the Orbithread app on this device, and these settings stay here.")
        }
    }
}

/** A row of pills, one of them chosen. */
@Composable
private fun Choices(options: List<Pair<String, Boolean>>, onPick: (Int) -> Unit) {
    val c = Orbit.colors
    Row(Modifier.padding(horizontal = 20.dp, vertical = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        options.forEachIndexed { i, (label, on) ->
            Box(
                Modifier.pressable { onPick(i) }.clip(RoundedCornerShape(999.dp)).background(if (on) c.accent else c.raised)
                    .padding(horizontal = 16.dp, vertical = 14.dp).semantics { role = Role.RadioButton; selected = on },
            ) { Text(label, style = MaterialTheme.typography.labelLarge, color = if (on) c.accentText else c.text) }
        }
    }
}

@Composable
private fun Label(text: String) {
    Gap(h = 18.dp)
    SectionLabel(text, Modifier.padding(horizontal = 20.dp, vertical = 6.dp).semantics { heading() })
}

private fun Modifier.rotated(degrees: Float): Modifier = rotate(degrees)
