// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.control.ControlState
import dev.orbit.shared.ControlRules

// "Control from your PC" (CTRL-CONTRACT): the row on Screens and control's page, and the help
// for Android 13+'s "restricted setting". The Permissions page has the same row ("control"); both open Android's
// Accessibility settings only after the prominent disclosure (Disclosure.CONTROL).

/** Status, the one button (after the disclosure), where to look in Android's settings, and the restricted-setting help. */
@Composable
fun ControlPanel() {
    val c = Orbit.colors
    val context = LocalContext.current
    val tick = rememberResumeTick()
    val live by ControlState.status.collectAsStateWithLifecycle()
    // one truth (ControlState): turned on in Android's settings and connected; turned on but not connected yet is
    // "starting", never "off": the person is never asked to turn on what is on
    LaunchedEffect(tick) { ControlState.refresh(context) } // back from Android's settings: look again
    val status = live
    val on = status != ControlRules.Service.OFF
    val gate = rememberDisclosureGate()
    Column {
        SettingRow(
            "Control from your PC",
            when (status) {
                ControlRules.Service.ON -> "On · your PC's mouse, keyboard and Phone screen work here"
                ControlRules.Service.STARTING -> "On · Android is starting it…"
                ControlRules.Service.NOT_RUNNING -> "On, but Android hasn't started it · turn it off and on again in Android's settings"
                ControlRules.Service.OFF -> "Off · turn it on to use this phone from your PC"
            },
            icon = R.drawable.ic_pc,
            subtitleColor = when (status) {
                ControlRules.Service.ON, ControlRules.Service.STARTING -> c.live
                else -> c.muted
            },
        ) {
            if (on) TextBtn("Settings", { ControlState.openSettings(context) }) else TextBtn("Turn on", { gate.openControl() })
        }
        if (status == ControlRules.Service.NOT_RUNNING) {
            Hint(
                "It's turned on, but Android hasn't started it (some phones hold it back after an update or after their " +
                    "settings were changed). Tap Settings, turn Control from your PC off, then on again.",
            )
        }
        if (!on) {
            Hint(
                "In Android's Accessibility settings, find Control from your PC (on some phones it's under Downloaded apps or " +
                    "Installed apps) and turn it on. You do this once.",
            )
            ControlRestrictedHelp()
        }
    }
}

/**
 * Android 13+ greys out an Accessibility service of an app installed outside an app store until it is allowed in App
 * info. The words name what to look for, not one phone's menu path (Realme / ColorOS words it a little differently).
 */
@Composable
fun ControlRestrictedHelp() {
    val context = LocalContext.current
    val tick = rememberResumeTick()
    val restricted = remember(tick) { ControlState.mayBeRestricted(context) }
    if (!restricted) return
    Column {
        Hint(
            "Greyed out, or Android says it's a restricted setting? Android 13 and newer hold this back for apps installed " +
                "outside an app store. Open App info, tap the ⋮ menu (top right; on some phones under More) and choose Allow " +
                "restricted settings, confirm, then come back and turn it on. On some phones that menu appears only after " +
                "you've tried to turn it on once.",
        )
        Row(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 8.dp)) {
            GhostButton("Open App info", { openAppInfo(context) }, Modifier.weight(1f), icon = R.drawable.ic_settings)
        }
    }
}
