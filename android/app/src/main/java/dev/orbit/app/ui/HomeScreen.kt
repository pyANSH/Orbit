// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.content.Context
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.shared.Away
import dev.orbit.app.data.LiveEvents
import dev.orbit.app.data.OrbitState
import dev.orbit.app.data.SettingsData
import dev.orbit.app.sync.NetworkCollector
import dev.orbit.shared.Device
import dev.orbit.shared.Format
import dev.orbit.shared.QuickAction

/** Everything Home shows. */
class HomeData(
    val state: OrbitState,
    val settings: SettingsData?,
    val signals: Map<String, RingSignal>,
    val busy: Set<String>,
    val feedback: Map<String, Feedback>,
    val pins: List<QuickAction>,
    val calls: List<IslandCall>,
    val ringing: Boolean,
    val consents: List<LiveEvents.Consent>,
    val toast: Toast?,
    val undo: UndoOffer?,
    /** A Retry the user tapped is running (not the background refresh, which must never disable the button). */
    val retrying: Boolean = false,
)

class HomeCallbacks(
    val tiles: TileCallbacks,
    val shortcuts: ShortcutCallbacks,
    val island: IslandCallbacks,
    val media: MediaCallbacks,
    val radialPick: (Device, String) -> Unit,
    val palette: () -> Unit,
    val settings: () -> Unit,
    val scan: () -> Unit,
    val address: () -> Unit,
    val connections: () -> Unit,
    val refresh: () -> Unit,
    val cancelPending: (Device) -> Unit,
    val withMe: (Device) -> Unit,
    val undo: () -> Unit,
    /** Orbit Notes (docs/NOTES.md): the vault every paired PC holds, kept on this phone too. */
    val notes: () -> Unit = {},
    /** Agent messages (docs/NOTES.md 6): what AI agents on the PCs tell and ask. */
    val agents: () -> Unit = {},
    /** One agent message (its `pcId/msgId` key), from Home's Agents section. */
    val agent: (String) -> Unit = {},
    /** One note (its vault path), from Home's Notes section. */
    val note: (String) -> Unit = {},
    /** Meetings (MEET): the meetings a PC recorded, read from Orbit Notes. */
    val meetings: () -> Unit = {},
    /** Turn Orbit off (asks first): the bar's power button. */
    val turnOff: () -> Unit = {},
    /** Settings → Features, at a feature's page when given (a SettingsCats id), else the list. */
    val features: (String?) -> Unit = {},
    /** The Features page's switch (rememberFeatureSetter), for Set up Orbit; null = no bar. */
    val featureSet: ((String, Boolean) -> Unit)? = null,
)

fun meta(d: Device, state: OrbitState): String {
    val host = d.parentId?.let(state::device)
    // V3-API 8: a PC's Bluetooth accessory says where it is ("With Desk PC" / "Last connected 10:42 · Laptop").
    if (d.isAccessory && host?.agent == true) return Format.pcAccessoryLine(d, host.name)
    val line = Format.networkLine(d, if (d.isAccessory) state.parentName(d) else null, via = state.via[d.id])
    // PROTOCOL 53: "Wi-Fi · Home · 34 ms · Coding mode · until 09:00" while it's on (or paused).
    val coding = if (d.online) dev.orbit.shared.Coding.line(d.codingMode) else ""
    return if (coding.isEmpty()) line else "$line · $coding"
}

/**
 * Why no PC answers, and what to try (HOMEFIRST: in home-network words; no Tailscale nagging). [tunnelQuiet]: Tailscale
 * is on but no PC answers through it (opening the Tailscale app wakes a tunnel the phone put to sleep).
 */
internal class Problem(val title: String, val text: String, val tunnelQuiet: Boolean = false)

internal fun connectionProblem(context: Context, state: OrbitState, settings: SettingsData?): Problem? {
    val agents = settings?.agents.orEmpty()
    if (agents.isEmpty() || state.lastSyncAt == null) return null
    if (agents.any { state.device(it.id)?.online == true }) return null
    // Away from home without Tailscale: each PC says "Not at home" on its own card; nothing is wrong, no card.
    if (agents.all { state.agentErrors[it.id] == Away.NOT_HOME }) return null
    val tsOn = NetworkCollector.tailnetNetwork(context) != null
    val homeOn = settings?.lanEnabled == true
    val err = agents.firstNotNullOfOrNull { a -> state.agentErrors[a.id]?.takeIf { it != Away.NOT_HOME }?.let { "${a.name}: $it" } }
    // Tailscale is on and every PC reached through it timed out: the PCs are off, or the tunnel passes nothing
    // (battery savers freeze the Tailscale app while its VPN icon stays).
    val tsAgents = agents.filter { it.host.isNotBlank() }
    val quiet = tsOn && tsAgents.isNotEmpty() && tsAgents.all { state.agentErrors[it.id] == dev.orbit.shared.Steps.NO_ANSWER }
    // every PC answered "not paired" (401): it removed this phone, whatever the connection
    val unpaired = agents.all { state.agentErrors[it.id]?.startsWith("Not paired") == true }
    return when {
        unpaired -> Problem(if (agents.size == 1) "${agents[0].name} removed this phone" else "Your PCs removed this phone",
            "Pair again: on the PC, open Orbithread, then Add a phone.")
        !homeOn && !tsOn -> Problem("Home network is off", "Turn on Home network in Settings → Connections to reach your PCs on your Wi-Fi.")
        quiet -> Problem("Your PCs don't answer over Tailscale",
            "Tailscale is on, but nothing came back through it. Check that the PC is on. If it is, open Tailscale once: the phone may have put it to sleep.",
            tunnelQuiet = true)
        else -> Problem("Can't reach your PCs", (err?.let { "$it. " } ?: "") + "Check that the PC is on, Orbithread is running on it and both are on your home Wi-Fi.")
    }
}

@Composable
internal fun ProblemCard(p: Problem, trying: Boolean, onRetry: () -> Unit, onConnections: () -> Unit, modifier: Modifier = Modifier) {
    val c = Orbit.colors
    val context = LocalContext.current
    Column(
        modifier.fillMaxWidth().clip(TileShape).background(c.surface).semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }
            .padding(16.dp),
    ) {
        Row(verticalAlignment = Alignment.Top) {
            Glyph(R.drawable.ic_wifi_off, c.warn, 20.dp)
            Spacer(Modifier.width(12.dp))
            Column(Modifier.weight(1f)) {
                Text(p.title, style = MaterialTheme.typography.titleSmall, color = c.text)
                Spacer(Modifier.height(2.dp))
                Text(p.text, style = MaterialTheme.typography.bodySmall, color = c.muted)
            }
        }
        Spacer(Modifier.height(12.dp))
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            // Retry is always there: the PC may have come back by itself, and the card must never be a dead end.
            PrimaryButton(if (trying) "Trying…" else "Retry", onRetry, Modifier.weight(1f), icon = R.drawable.ic_refresh, busy = trying)
            if (p.tunnelQuiet) GhostButton("Open Tailscale", { openTailscale(context) }, Modifier.weight(1f))
            else GhostButton("Connections", onConnections, Modifier.weight(1f))
        }
    }
}

@Composable
internal fun PairCard(onScan: () -> Unit, onAddress: () -> Unit) {
    val c = Orbit.colors
    Column(Modifier.fillMaxWidth().clip(TileShape).background(c.surface).padding(20.dp)) {
        Text("Pair a PC to get started", style = MaterialTheme.typography.titleMedium, color = c.text)
        Spacer(Modifier.height(4.dp))
        Text("On your PC: open Orbithread, then Add a phone. Scan the code it shows.", style = MaterialTheme.typography.bodySmall, color = c.muted)
        Spacer(Modifier.height(14.dp))
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            PrimaryButton("Scan QR", onScan, Modifier.weight(1f), icon = R.drawable.ic_qr)
            GhostButton("Type a code", onAddress, Modifier.weight(1f))
        }
    }
}
