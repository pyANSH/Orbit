// SPDX-License-Identifier: GPL-3.0-or-later
@file:OptIn(ExperimentalLayoutApi::class)

package dev.orbit.launcher.deck

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.orbit.launcher.ui.Gap
import dev.orbit.launcher.ui.Hairline
import dev.orbit.launcher.ui.LevelSlider
import dev.orbit.launcher.ui.OrbitSwitch
import dev.orbit.launcher.ui.PrimaryButton
import dev.orbit.launcher.ui.QuietButton
import dev.orbit.launcher.ui.glass
import dev.orbit.launcher.ui.rememberHaptics
import dev.orbit.shared.AgentMsgs
import dev.orbit.shared.Deck
import dev.orbit.shared.DeckAction
import dev.orbit.shared.DeckAgent
import dev.orbit.shared.DeckHome
import dev.orbit.shared.DeckHomeDevice
import dev.orbit.shared.DeckSnapshot
import dev.orbit.ui.Orbit
import dev.orbit.ui.Tabular
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant

/** The questions agents are waiting on: one card each, answered where they stand. */
@Composable
fun AgentCards(s: DeckSnapshot, client: DeckClient) {
    val c = Orbit.colors
    val context = LocalContext.current
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        s.agents.forEach { a -> androidx.compose.runtime.key(a.id) { AgentCard(a, client) } }
        val elsewhere = s.agentsWaiting - s.agents.size
        if (elsewhere > 0) {
            // Kept in Orbit: its app lock is on, or there are more than a deck should hold.
            Row(Modifier.fillMaxWidth().glass().padding(start = 16.dp, end = 8.dp, top = 8.dp, bottom = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(
                    when {
                        s.agents.isNotEmpty() -> "$elsewhere more in Orbithread."
                        elsewhere == 1 -> "A question is waiting in Orbithread."
                        else -> "$elsewhere questions are waiting in Orbithread."
                    },
                    style = MaterialTheme.typography.bodyMedium, color = c.text, modifier = Modifier.weight(1f),
                )
                QuietButton("Open Orbithread", { client.openOrbit(context) })
            }
        }
    }
}

@Composable
private fun AgentCard(a: DeckAgent, client: DeckClient) {
    val c = Orbit.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val haptics = rememberHaptics()
    var sending by remember { mutableStateOf<Int?>(null) }
    var problem by remember { mutableStateOf<String?>(null) }
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    val under = LocalUnderDeck.current
    LaunchedEffect(a.expiresAt, under) { while (a.expiresAt != null && !under) { now = System.currentTimeMillis(); delay(1000) } }

    fun send(action: DeckAction, index: Int) {
        if (sending != null) return
        sending = index
        problem = null
        haptics.confirm()
        scope.launch {
            val r = client.run(action)
            when {
                r == null -> problem = "Orbithread didn't answer."
                r.needsOrbit -> client.openOrbit(context, a.id)
                !r.ok -> { haptics.reject(); problem = r.message.ifBlank { "It didn't work." } }
            }
            sending = null
        }
    }

    Column(
        Modifier.fillMaxWidth().glass(RoundedCornerShape(24.dp)).padding(18.dp)
            .semantics { if (a.urgent) liveRegion = LiveRegionMode.Assertive },
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(listOf(a.agent, a.pc).filter { it.isNotBlank() }.joinToString(" · "), style = MaterialTheme.typography.labelMedium,
                color = if (a.urgent) c.warn else c.live, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            a.expiresAt?.let { AgentMsgs.countdown(Instant.ofEpochMilli(it), Instant.ofEpochMilli(now)) }?.let {
                Text(it, style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.faint)
            }
        }
        Gap(h = 8.dp)
        Text(a.title.ifBlank { "A question" }, style = MaterialTheme.typography.titleLarge, color = c.text, maxLines = 4, overflow = TextOverflow.Ellipsis)
        if (a.body.isNotBlank()) {
            Gap(h = 6.dp)
            Text(a.body, style = MaterialTheme.typography.bodyMedium, color = c.muted, maxLines = 4, overflow = TextOverflow.Ellipsis)
        }
        Gap(h = 14.dp)
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            a.options.forEachIndexed { i, option ->
                val label = if (sending == i) "Sending…" else option
                if (i == 0) PrimaryButton(label, { send(DeckAction(type = Deck.AGENT_ANSWER, id = a.id, value = i), i) })
                else QuietButton(label, { send(DeckAction(type = Deck.AGENT_ANSWER, id = a.id, value = i), i) })
            }
            if (a.options.isEmpty() || a.allowText) QuietButton(if (a.options.isEmpty()) "Answer in Orbithread" else "Write an answer", { client.openOrbit(context, a.id) })
            QuietButton(if (sending == -1) "Dismissing…" else "Dismiss", { send(DeckAction(type = Deck.AGENT_DISMISS, id = a.id), -1) }, color = c.muted)
        }
        problem?.let {
            Gap(h = 10.dp)
            Text(it, style = MaterialTheme.typography.labelMedium, color = c.bad, modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
        }
    }
}

/** Lights, plugs, switches and fans as one quiet list of toggles, a level under a light that is on, and the scenes. */
@Composable
fun HomeControls(home: DeckHome, client: DeckClient) {
    val c = Orbit.colors
    val scope = rememberCoroutineScope()
    var problem by remember { mutableStateOf<String?>(null) }
    var done by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(problem) { if (problem != null) { delay(4500); problem = null } }
    LaunchedEffect(done) { if (done != null) { delay(1600); done = null } }

    fun send(action: DeckAction, change: ((DeckHomeDevice) -> DeckHomeDevice)? = null) {
        if (change != null) client.optimistic { s -> s.copy(home = s.home?.let { h -> h.copy(devices = h.devices.map { if (it.id == action.id) change(it) else it }) }) }
        scope.launch {
            val r = client.run(action)
            if (r?.ok != true) problem = r?.message?.ifBlank { null } ?: "Orbithread didn't answer."
            else if (action.type == Deck.HOME_SCENE) done = action.id
        }
    }

    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        if (home.devices.isNotEmpty()) {
            Column(Modifier.fillMaxWidth().glass(RoundedCornerShape(24.dp))) {
                home.devices.forEachIndexed { i, d ->
                    androidx.compose.runtime.key(d.id) {
                        if (i > 0) Hairline(Modifier.padding(horizontal = 16.dp))
                        HomeRow(d, { on -> send(DeckAction(type = Deck.HOME_DEVICE, id = d.id, on = on)) { it.copy(on = on) } },
                            { level -> send(DeckAction(type = Deck.HOME_DEVICE, id = d.id, value = level)) { it.copy(brightness = level, on = true) } })
                    }
                }
            }
        }
        if (home.scenes.isNotEmpty()) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                home.scenes.forEach { sc ->
                    QuietButton(if (done == sc.id) "${sc.name} ✓" else sc.name, { send(DeckAction(type = Deck.HOME_SCENE, id = sc.id)) }, color = if (done == sc.id) c.live else c.text)
                }
            }
        }
        (problem ?: home.message)?.let {
            Text(it, style = MaterialTheme.typography.labelMedium, color = if (problem != null) c.bad else c.muted,
                modifier = Modifier.padding(horizontal = 4.dp).semantics { liveRegion = LiveRegionMode.Polite })
        }
    }
}

@Composable
private fun HomeRow(d: DeckHomeDevice, onToggle: (Boolean) -> Unit, onLevel: (Int) -> Unit) {
    val c = Orbit.colors
    val haptics = rememberHaptics()
    val on = d.on == true
    val can = d.online && d.on != null
    var dragging by remember { mutableStateOf<Float?>(null) }
    Column(Modifier.fillMaxWidth()) {
        Row(
            Modifier.fillMaxWidth().defaultMinSize(minHeight = 64.dp)
                .clickable(remember { MutableInteractionSource() }, null, enabled = can) { haptics.confirm(); onToggle(!on) }
                .semantics(mergeDescendants = true) {
                    role = Role.Switch
                    contentDescription = d.name
                    stateDescription = d.line
                    toggleableState = if (on) ToggleableState.On else ToggleableState.Off
                }
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(Modifier.weight(1f)) {
                Text(d.name, style = MaterialTheme.typography.titleMedium, color = if (d.online) c.text else c.faint, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(d.line, style = MaterialTheme.typography.labelMedium, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            if (can) OrbitSwitch(on)
        }
        AnimatedVisibility(on && d.online && d.brightness != null, enter = expandVertically() + fadeIn(), exit = shrinkVertically() + fadeOut()) {
            LevelSlider(dragging ?: ((d.brightness ?: 0) / 100f), { dragging = it }, { f -> dragging = null; onLevel((f * 100).toInt().coerceIn(1, 100)) },
                "Brightness of ${d.name}", Modifier.padding(start = 16.dp, end = 16.dp, bottom = 6.dp), color = c.live)
        }
    }
}
