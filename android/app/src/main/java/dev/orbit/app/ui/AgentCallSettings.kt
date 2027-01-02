// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.agent.AgentCallCenter
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.find.LeftBehindHealth
import kotlinx.coroutines.launch

/**
 * Settings › Agent calls (docs/NOTES.md 6, "calls"): what this phone lets an agent's call do. A call follows Silent
 * and Do Not Disturb by itself; the two things only the user can grant are the full screen (Android 14+) and letting
 * priority calls through Do Not Disturb. Both rows say how it stands and lead to the system screen.
 */
@Composable
fun AgentCallsSection(label: Boolean = true) {
    val c = Orbit.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val settings by remember { OrbitSettings.get(context).data }.collectAsStateWithLifecycle(null)
    val read = settings?.readAgentCalls ?: true
    val set: (Boolean) -> Unit = { on -> scope.launch { OrbitSettings.get(context).setReadAgentCalls(on) } }
    val tick = rememberResumeTick()
    val fullScreen = remember(tick) { LeftBehindHealth.fullScreenAllowed(context) }
    val dndAccess = remember(tick) { AgentCallCenter.dndAccess(context) }
    // Coming back with the access just granted creates the channel that bypasses Do Not Disturb.
    val bypass = remember(tick) { AgentCallCenter.priorityBypassesDnd(context) }
    Column {
        if (label) SectionLabel("Agent calls")
        Panel {
            SettingRow(
                "Full-screen calls", if (fullScreen) "Allowed · a call covers the lock screen" else "Not allowed · a call is a pop-up with Answer",
                icon = R.drawable.ic_sparkles, subtitleColor = if (fullScreen) c.muted else c.warn,
            ) { if (!fullScreen) TextBtn("Allow", { LeftBehindHealth.open(context, LeftBehindHealth.Fix.FULL_SCREEN) }) }
            IndexedRow("Priority calls through Do Not Disturb") {
            Divider()
            SettingRow(
                "Priority calls through Do Not Disturb",
                when {
                    bypass -> "Allowed · they ring on Silent and in Do Not Disturb"
                    dndAccess -> "Turned off for the “Priority agent calls” category · they still ring, but Do Not Disturb hides them"
                    else -> "Needs Do Not Disturb access · until then they ring on Silent, but Do Not Disturb hides them"
                },
                icon = R.drawable.ic_bell, subtitleColor = if (bypass) c.muted else c.warn,
            ) { if (!dndAccess) TextBtn("Allow", { AgentCallCenter.openDndAccess(context) }) }
            }
            IndexedRow("Read questions aloud") {
            Divider()
            SettingRow("Read questions aloud", "After you answer a call, on the earpiece or your headset. A spoken answer then goes when you say “yes, send”. Off, a live call still listens, but its lines aren’t spoken",
                { set(!read) }, icon = R.drawable.ic_speaker) { OrbitSwitch(read, set) }
            }
            Hint("An agent calls with a question it needs answered, once per question, and Orbithread limits how often. Which agents may call, and whether priority calls are on, is set on the PC: Settings → AI agents.")
        }
    }
}
