// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.app.data.OrbitState
import dev.orbit.app.data.SettingsData
import dev.orbit.shared.Commands
import dev.orbit.shared.Contact
import dev.orbit.shared.SettingEntry
import dev.orbit.shared.Suggestion

/** Palette targets: settings sections and settings-like actions ("pair", "add"). */
val SettingsEntries: List<SettingEntry> = listOf(
    SettingEntry("features", "Features", listOf("features", "turn on", "turn off", "switches")),
    SettingEntry("quick", "Shortcuts", listOf("pin", "quick", "favourites", "scenes")),
    SettingEntry("permissions", "Permissions", listOf("allow", "grant", "access", "location", "microphone", "camera", "sms", "notification access", "battery")),
    SettingEntry("phone", "General", listOf("this phone", "name", "report", "background", "battery", "widget", "power saver", "eco")),
    SettingEntry("pcs", "Paired devices", listOf("unpair", "computers", "phones", "trust", "hidden")),
    // Each feature's page (Settings → Features → its row): what used to be Calls & notifications, Sync & automation,
    // Clipboard & screenshots, Battery & left-behind alerts, Calendar and AI agent calls.
    SettingEntry("feature:calls", "Calls and texts", listOf("calls", "sms", "texts")),
    SettingEntry("feature:notifications", "Phone notifications", listOf("notifications", "one-time codes", "sync codes")),
    SettingEntry("feature:other-notifications", "Other devices’ notifications", listOf("other notifications", "other phone")),
    SettingEntry("feature:remote", "Remote control", listOf("remote", "trackpad", "keyboard", "mouse")),
    SettingEntry("feature:screen", "Screen sharing", listOf("screen", "screen sharing", "screen view", "control from your pc", "mirror", "accessibility")),
    SettingEntry("feature:clipboard", "Clipboard", listOf("clipboard", "clipboard sync", "copy", "paste")),
    SettingEntry("feature:screenshots", "Screenshots and photos", listOf("screenshots", "photos", "pictures")),
    SettingEntry("feature:phone-mic", "Phone mic and camera", listOf("mic", "microphone", "camera")),
    SettingEntry("feature:media", "Media", listOf("media", "pause the others", "music")),
    SettingEntry("feature:alerts", "Battery and left-behind", listOf("low battery", "fully charged")),
    SettingEntry("feature:calendar", "Calendar", listOf("meetings", "events")),
    SettingEntry("feature:agents", "AI agents", listOf("ai", "agents", "agent calls", "full screen", "priority")),
    SettingEntry("triggers", "Automations", listOf("triggers", "smart triggers", "routines", "left behind", "earbuds", "location", "gps")),
    SettingEntry("misc", "Miscellaneous", listOf("do not disturb", "dnd", "quiet hours")),
    SettingEntry("connections", "Connections", listOf("home network", "home wi-fi", "away from home", "tailscale", "lan")),
    SettingEntry("lock", "Lock Orbithread", listOf("lock", "app lock", "pin", "fingerprint", "security")),
    SettingEntry("appearance", "Appearance", listOf("theme", "dark", "light", "motion", "animations", "home style", "customise home")),
    SettingEntry("about", "About Orbithread", listOf("version", "update", "check for updates", "what's new", "tour", "release notes", "source code", "licences", "privacy")),
    SettingEntry("find", "Find my devices", listOf("find", "where", "locate", "lost", "distance", "direction", "navigate", "map")),
    SettingEntry("pair", "Pair a PC", listOf("scan qr", "pairing code", "add pc")),
    SettingEntry("add", "Add device", listOf("bluetooth", "other device", "nas")),
)

private val EXAMPLES = listOf("lock laptop", "shutdown pc in 30", "call mom", "lock all", "send clipboard")

/**
 * Pull-down search / command palette (REDESIGN 4.2): "lock laptop", "shutdown pc in 30", "call mom". Enter runs the
 * top result; destructive results are held to confirm.
 */
@Composable
fun PaletteOverlay(
    state: OrbitState, settings: SettingsData?, contacts: List<Contact>,
    onRun: (Suggestion) -> Unit, onClose: () -> Unit, active: Boolean = true,
) {
    val c = Orbit.colors
    var query by rememberSaveable { mutableStateOf("") }
    val focus = remember { FocusRequester() }
    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
    BackHandler(active) { onClose() } // not while fading out: that Back belongs to the screen below
    // Features: a result of a feature that is off (Screen, Ring, a page of its settings) isn't offered.
    val off = rememberFeaturesOff(settings)
    val suggestions = remember(query, state, contacts, settings?.usage, off) {
        Commands.suggest(query, Commands.Context(
            state.devices, state.scenes, contacts, SettingsEntries, settings?.usage.orEmpty(), System.currentTimeMillis(), state.selfId,
        )).filter { s -> dev.orbit.shared.Features.ofCommand(s.command)?.let { it !in off } ?: true }
    }
    val run: (Suggestion) -> Unit = { s -> onRun(s); onClose() }

    Column(Modifier.fillMaxSize().background(c.bg).statusBarsPadding().imePadding()) {
        Row(
            Modifier.padding(horizontal = 12.dp, vertical = 8.dp).fillMaxWidth().heightIn(min = 56.dp).clip(PillShape).background(c.surface)
                .padding(start = 16.dp, end = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Glyph(R.drawable.ic_search, c.muted, 20.dp)
            Spacer(Modifier.width(12.dp))
            Box(Modifier.weight(1f)) {
                if (query.isEmpty()) Text("Search or type “lock laptop”", style = MaterialTheme.typography.bodyLarge, color = c.faint, maxLines = 1)
                BasicTextField(
                    query, { query = it }, Modifier.fillMaxWidth().focusRequester(focus).semantics { contentDescription = "Search devices and actions" },
                    singleLine = true, textStyle = MaterialTheme.typography.bodyLarge.copy(color = c.text), cursorBrush = SolidColor(c.text),
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Go, autoCorrectEnabled = false),
                    keyboardActions = KeyboardActions(onGo = { suggestions.firstOrNull()?.let { s -> if (!s.hold) run(s) } }),
                )
            }
            if (query.isNotEmpty()) IconBtn(R.drawable.ic_close, "Clear search", { query = "" })
            else IconBtn(R.drawable.ic_close, "Close search", onClose)
        }
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = 12.dp, end = 12.dp, top = 4.dp, bottom = 24.dp)) {
            if (query.isBlank() || suggestions.isEmpty()) item {
                Column(Modifier.padding(horizontal = 8.dp, vertical = 12.dp)) {
                    if (query.isNotBlank()) {
                        Text("Nothing matches “$query”.", style = MaterialTheme.typography.bodyMedium, color = c.text)
                        Spacer(Modifier.height(4.dp))
                    }
                    Text("Try a device, an action, a shortcut, a contact or a setting:", style = MaterialTheme.typography.bodySmall, color = c.muted)
                    Spacer(Modifier.height(10.dp))
                    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        EXAMPLES.forEach { ex -> TextChip(ex) { query = ex } }
                    }
                }
            }
            if (query.isNotBlank()) items(suggestions.size) { i ->
                val s = suggestions[i]
                val row: @Composable (Boolean) -> Unit = { hint ->
                    Row(Modifier.fillMaxWidth().heightIn(min = 60.dp).padding(horizontal = 12.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                        Box(Modifier.size(40.dp).clip(PillShape).background(c.surface), contentAlignment = Alignment.Center) {
                            Glyph(s.iconRes, if (s.hold) c.danger else c.text, 18.dp)
                        }
                        Spacer(Modifier.width(14.dp))
                        Column(Modifier.weight(1f)) {
                            Text(s.title, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Text(
                                when {
                                    hint -> "Hold to confirm"
                                    s.hold -> "Hold · ${s.subtitle}"
                                    s.undoable -> "${s.subtitle} · undo for a few seconds"
                                    else -> s.subtitle
                                },
                                style = MaterialTheme.typography.bodySmall, color = if (hint) c.danger else c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis,
                            )
                        }
                        if (i == 0 && !s.hold) Text("Enter", style = MaterialTheme.typography.labelSmall, color = c.faint)
                    }
                }
                if (s.hold) HoldSurface(s.title, { run(s) }, Modifier.fillMaxWidth(), shape = CardShape) { hint -> row(hint) }
                else Box(Modifier.fillMaxWidth().clip(CardShape).clickable(onClickLabel = s.title) { run(s) }) { row(false) }
            }
        }
    }
}
