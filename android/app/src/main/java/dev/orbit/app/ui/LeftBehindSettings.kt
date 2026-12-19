// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.os.Handler
import android.os.Looper
import androidx.compose.foundation.layout.Box
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.MenuDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.foundation.layout.heightIn
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import dev.orbit.app.R
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.data.SettingsData
import dev.orbit.app.find.LeftBehindAlert
import dev.orbit.app.find.LeftBehindHealth
import dev.orbit.shared.LeftBehindStyle
import kotlinx.coroutines.launch

// Settings → Alerts → LEFT BEHIND: how the alert sounds here (sound, vibration, duration), whether it can show full
// screen (and the fix), a test alert, and the signals that decide it. System states are re-read on every resume.

@Composable
fun LeftBehindAlertRows(vm: MainViewModel, settings: SettingsData) {
    val c = Orbit.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var tick by remember { mutableIntStateOf(0) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { tick++ }
    val store = remember { OrbitSettings.get(context.applicationContext) }
    val style = settings.leftBehindStyle

    // Tuning: Advanced settings only (the values keep applying while hidden).
    AdvancedOnly {
    ChoiceRow("Sound", "A short double beep on the alarm volume", R.drawable.ic_speaker, style.soundEverySec,
        LeftBehindStyle.SOUND_OPTIONS, LeftBehindStyle::everyLabel) { scope.launch { store.setLeftBehindSound(it) } }
    ChoiceRow("Vibration", "A double buzz in its own rhythm", R.drawable.ic_vibrate, style.vibrateEverySec,
        LeftBehindStyle.VIBRATE_OPTIONS, LeftBehindStyle::everyLabel) { scope.launch { store.setLeftBehindVibrate(it) } }
    ChoiceRow("Duration", "Then quiet; the alert stays until answered", R.drawable.ic_sleep, style.durationMin,
        LeftBehindStyle.DURATION_OPTIONS, LeftBehindStyle::durationLabel) { scope.launch { store.setLeftBehindDuration(it) } }
    Divider()
    }

    val fullScreen = remember(tick) { LeftBehindHealth.fullScreenAllowed(context) }
    val issues = remember(tick) { LeftBehindHealth.issues(context) }
    SettingRow(
        "Full-screen alert", if (fullScreen) "Allowed · covers the lock screen" else "Not allowed · only a pop-up shows",
        icon = R.drawable.ic_bell, subtitleColor = if (fullScreen) c.muted else c.warn,
    ) { if (!fullScreen) TextBtn("Allow", { LeftBehindHealth.open(context, LeftBehindHealth.Fix.FULL_SCREEN) }) }
    // Everything else that could hide or delay it, one row each with its fix.
    issues.filter { it.fix != LeftBehindHealth.Fix.FULL_SCREEN }.forEach { issue ->
        val fix = issue.fix
        SettingRow(issue.text, null, subtitleColor = c.warn) { if (fix != null) TextBtn("Fix", { LeftBehindHealth.open(context, fix) }) }
    }
    IndexedRow("Test alert") { // Advanced
    Divider()
    SettingRow("Test alert", "Shows here only, with your sound and vibration", icon = R.drawable.ic_play) {
        TextBtn("In 10 s", {
            vm.toast("Lock your phone: the test alert comes in 10 s")
            val app = context.applicationContext
            Handler(Looper.getMainLooper()).postDelayed({ LeftBehindAlert.test(app) }, 10_000L)
        }, c.muted)
        TextBtn("Now", { LeftBehindAlert.test(context) })
    }
    }
    // Diagnostics: Advanced settings only.
    AdvancedOnly {
    Divider()
    val (used, missing) = remember(tick) { LeftBehindHealth.signals(context) }
    SettingRow("Signals used", used + (missing?.let { "\n$it" } ?: ""), icon = R.drawable.ic_radar,
        subtitleColor = if (missing == null) c.muted else c.warn)
    // Why the newest real check did (or didn't) alert: time, outcome, and the signals' reason.
    val last = remember(tick) { LeftBehindHealth.lastCheck(context) }
    SettingRow(last ?: "Last check: none yet", if (last == null) "Runs after a disconnect or when your phones move apart" else null)
    }
    Divider()
}

/** A setting with a few fixed choices: the current one on the right, the list in a menu. */
@Composable
private fun ChoiceRow(
    title: String, subtitle: String, icon: Int, value: Int, options: List<Int>, label: (Int) -> String, onPick: (Int) -> Unit,
) {
    val c = Orbit.colors
    var open by remember { mutableStateOf(false) }
    SettingRow(title, subtitle, { open = true }, icon = icon) {
        Box {
            Text(label(value), style = MaterialTheme.typography.labelLarge, color = c.muted)
            OrbitMenu(open, { open = false }) {
                options.forEach { o ->
                    DropdownMenuItem(
                        text = { Text(label(o), style = MaterialTheme.typography.bodyMedium) },
                        onClick = { open = false; onPick(o) },
                        colors = MenuDefaults.itemColors(textColor = if (o == value) c.accent else c.text),
                        modifier = Modifier.heightIn(min = 48.dp),
                    )
                }
            }
        }
    }
}
