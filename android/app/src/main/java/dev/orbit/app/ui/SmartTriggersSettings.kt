// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitState
import dev.orbit.app.data.SettingsData
import dev.orbit.app.rules.AccessoryEvents
import dev.orbit.app.rules.HomeAway
import dev.orbit.app.sync.granted
import dev.orbit.shared.Features
import dev.orbit.shared.PermFeatures
import dev.orbit.shared.Rules
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

// Settings → Automations (PROTOCOL 26): each PC's own triggers and the built-in ones; and the "Home Wi-Fi" list.

/**
 * Automations: "Your triggers", each paired PC's own (its rules, shown when asked: a PC may ask its user first), then
 * "Built in", what Orbit does by itself here: the switch outside, its options behind a row.
 */
@Composable
fun TriggersPanel(vm: MainViewModel, state: OrbitState, settings: SettingsData, onFeatures: () -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val repo = remember { OrbitRepository.get(context) }
    Column {
        Box(settingHighlight("Your triggers")) { SectionLabel("Your triggers") }
        if (settings.agents.isEmpty()) Panel { SettingRow("No PC paired yet", "Your triggers are kept on your PCs: pair one to see them here") }
        settings.agents.forEach { a ->
            if (state.device(a.id)?.online != true) Panel { SettingRow(a.name, "Offline · its triggers show when it's back", icon = R.drawable.ic_pc) }
            else {
                val m = remember(a.id) { SmartHomeModel(repo, a.id, scope) }
                SmartHomeRoutines(m, title = a.name, one = "trigger")
            }
            Spacer(Modifier.height(8.dp))
        }
        SectionLabel("Built in")
        val off = rememberFeaturesOff(settings)
        Panel {
            if (Features.ALERTS in off) {
                SettingRow("Left-behind alerts", "Off with Find my devices", icon = R.drawable.ic_radar) { TextBtn("Features", onFeatures) }
            } else {
                // A search for Location lands inside the options: open then.
                val target = LocalSettingTarget.current
                var open by rememberSaveable { mutableStateOf(false) }
                LaunchedEffect(target?.seq) { if (target?.title == "Location") open = true }
                LeftBehindMasterRow(settings)
                Divider()
                SettingRow("Left-behind options", "What to watch, sound, vibration and location", { open = !open }) {
                    Glyph(R.drawable.ic_chevron_right, c.muted, 16.dp, Modifier.rotate(if (open) -90f else 90f))
                }
                if (open) {
                    Hint("Alerts when you leave its Wi-Fi or go 200 m away while it stayed disconnected.")
                    LeftBehindAccessories(vm, state, settings)
                    Divider()
                    LeftBehindAlertRows(settings)
                    LocationPanel()
                }
            }
        }
    }
}

/**
 * Master switch of the left-behind alerts; the PCs' smart triggers can switch it too. Turned on here,
 * it asks for what it's missing of Nearby devices and location (PermFeatures: location's disclosure first); background
 * location stays its own later step, the Location rows below.
 */
@Composable
fun LeftBehindMasterRow(settings: SettingsData) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val disclose = rememberDisclosureGate()
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {}
    val set: (Boolean) -> Unit = { on ->
        scope.launch { AccessoryEvents.apply(context.applicationContext, on) }
        val missing = PermFeatures.enablePermissions(PermFeatures.LEFT_BEHIND, Build.VERSION.SDK_INT).filterNot { granted(context, it) }
        if (on && missing.isNotEmpty()) disclose.request(missing.toTypedArray()) { if (it.isNotEmpty()) launcher.launch(it) }
    }
    SettingRow("Left-behind alerts", "When you leave your earbuds, watch or phone behind", { set(!settings.leftBehindAll) }, icon = R.drawable.ic_radar) {
        OrbitSwitch(settings.leftBehindAll, set)
    }
}

/** "Home Wi-Fi" row + its dialog (entries with remove, "This Wi-Fi is home"). */
@Composable
fun HomeWifiRow(
    settings: SettingsData,
    subtitle: String = "Home or away for your triggers, from the Wi-Fi network only, no location",
) {
    var open by rememberSaveable { mutableStateOf(false) }
    val n = settings.homeWifi.entries.size
    SettingRow(
        "Home Wi-Fi", subtitle,
        { open = true }, icon = R.drawable.ic_wifi,
        trailing = { Text(if (n == 0) "None" else "$n", style = MaterialTheme.typography.labelLarge, color = Orbit.colors.muted) },
    )
    if (open) HomeWifiDialog(settings) { open = false }
}

@Composable
private fun HomeWifiDialog(settings: SettingsData, onDismiss: () -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var current by remember { mutableStateOf<dev.orbit.shared.WifiPrint?>(null) }
    var note by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(Unit) {
        while (true) { // the button follows Wi-Fi coming and going while the dialog is open
            current = withContext(Dispatchers.IO) { HomeAway.currentPrint(context) }
            delay(2000)
        }
    }
    val entries = settings.homeWifi.entries
    val isHome = current?.let { cur -> entries.any { it.print.matches(cur) } } == true
    AlertDialog(
        onDismissRequest = onDismiss,
        confirmButton = { TextBtn("Done", onDismiss) },
        title = { Text("Home Wi-Fi", style = MaterialTheme.typography.titleLarge) },
        text = {
            Column {
                Text(
                    "On one of these networks this phone tells your PCs it is home; off them for 2 minutes, away. " +
                        "Networks are recognised by their address range and router, never by location. " +
                        "Only “home” or “away” and the time are sent.",
                    style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(bottom = 8.dp),
                )
                if (entries.isEmpty()) SettingRow("No home Wi-Fi yet", "Added when a PC answers over the home network, or below")
                entries.forEach { e ->
                    SettingRow(
                        e.label, listOfNotNull(e.print.key.takeIf { it != e.label }, "added automatically".takeIf { e.auto }).joinToString(" · "),
                        icon = R.drawable.ic_wifi,
                    ) {
                        IconBtn(R.drawable.ic_trash, "Remove ${e.label}", { scope.launch { HomeAway.remove(context, e.print.key) } })
                    }
                }
                PrimaryButton(
                    if (isHome) "This Wi-Fi is home ✓" else "This Wi-Fi is home",
                    {
                        scope.launch {
                            val ok = withContext(Dispatchers.IO) { HomeAway.addCurrent(context) }
                            note = if (ok) null else "Up to ${Rules.MAX_HOME_WIFI} networks: remove one first"
                        }
                    },
                    Modifier.fillMaxWidth().padding(top = 12.dp), icon = R.drawable.ic_plus,
                    enabled = current != null && !isHome,
                )
                Text(
                    note ?: if (current == null) "Connect to Wi-Fi to add it" else "",
                    style = MaterialTheme.typography.bodySmall, color = if (note != null) c.bad else c.faint,
                    modifier = Modifier.padding(top = 4.dp),
                )
            }
        },
    )
}
