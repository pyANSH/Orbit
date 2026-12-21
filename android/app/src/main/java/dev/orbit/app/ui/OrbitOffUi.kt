// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import dev.orbit.app.R

// "Turn Orbit off" (service/OrbitPower.kt): what the app shows while Orbit is off, and the one question before it goes off.

/** The words, kept in one place (docs/FEATURES.md "Turn Orbit off"). */
object OrbitOffText {
    const val TITLE = "Orbithread is off"
    const val TURN_OFF = "Turn Orbithread off"
    const val TURN_ON = "Turn Orbithread on"
    const val OFF_LINE = "Nothing syncs, shows or makes a sound on this phone until you turn it on."
    const val ASK = "Turn Orbithread off?"
    const val ASK_LINE = "Orbithread stops on this phone: nothing syncs with your devices and nothing shows here. Your PCs see it as off. " +
        "It stays off until you turn it on."
    const val ON_LINE = "Orbithread is on. Turn it off to stop everything on this phone."
}

/** Home while Orbit is off: one line and one button. Settings stays one tap away (it can be read and changed). */
@Composable
fun OrbitOffScreen(busy: Boolean, onTurnOn: () -> Unit, onSettings: () -> Unit) {
    val c = Orbit.colors
    Box(Modifier.fillMaxSize().background(c.bg)) {
        Row(Modifier.fillMaxWidth().statusBarsPadding().padding(start = 8.dp, end = 8.dp, top = 4.dp), horizontalArrangement = Arrangement.End) {
            IconBtn(R.drawable.ic_settings, "Settings", onSettings, tint = c.text)
        }
        Column(
            Modifier.align(Alignment.Center).widthIn(max = 420.dp).padding(horizontal = 32.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Glyph(R.drawable.ic_power, c.muted, 40.dp)
            Spacer(Modifier.height(16.dp))
            Text(OrbitOffText.TITLE, style = MaterialTheme.typography.headlineSmall, color = c.text, modifier = Modifier.semantics { heading() })
            Spacer(Modifier.height(8.dp))
            Text(OrbitOffText.OFF_LINE, style = MaterialTheme.typography.bodyMedium, color = c.muted, textAlign = TextAlign.Center)
            Spacer(Modifier.height(24.dp))
            PrimaryButton(OrbitOffText.TURN_ON, onTurnOn, Modifier.fillMaxWidth(), icon = R.drawable.ic_power, busy = busy)
        }
    }
}

/** Asked once before Orbit goes off (Home's power button, Settings). */
@Composable
fun TurnOffDialog(onConfirm: () -> Unit, onDismiss: () -> Unit) =
    ConfirmDialog(OrbitOffText.ASK, "Turn off", onConfirm, onDismiss, text = OrbitOffText.ASK_LINE)

/** The first thing in Settings: Orbit on or off on this phone (not a feature: always there). */
@Composable
fun OrbitPowerPanel(off: Boolean, busy: Boolean, onTurnOff: () -> Unit, onTurnOn: () -> Unit, modifier: Modifier = Modifier) {
    Panel(modifier) {
        if (off) {
            SettingRow(OrbitOffText.TITLE, OrbitOffText.OFF_LINE, icon = R.drawable.ic_power)
            Box(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, bottom = 12.dp)) {
                PrimaryButton(OrbitOffText.TURN_ON, onTurnOn, Modifier.fillMaxWidth(), icon = R.drawable.ic_power, busy = busy)
            }
        } else {
            SettingRow(OrbitOffText.TURN_OFF, OrbitOffText.ON_LINE, onClick = if (busy) null else onTurnOff, icon = R.drawable.ic_power)
        }
    }
}
