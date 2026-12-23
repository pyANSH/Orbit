// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.defaultMinSize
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
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.layout
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.unit.dp
import dev.orbit.launcher.routine.Moment
import dev.orbit.launcher.routine.PlaceKind
import dev.orbit.launcher.routine.Presets
import dev.orbit.launcher.routine.SetupAnswers
import dev.orbit.launcher.ui.Gap
import dev.orbit.launcher.ui.OrbitSwitch
import dev.orbit.launcher.ui.PrimaryButton
import dev.orbit.launcher.ui.QuietButton
import dev.orbit.launcher.ui.SettingRow
import dev.orbit.launcher.ui.pressable
import dev.orbit.launcher.ui.rememberHaptics
import dev.orbit.ui.Orbit

/** Said on the first page of setup and in Routines settings. */
const val ROUTINE_PRIVACY = "This stays on your phone. Orbithread Launcher has no internet permission, so nothing you answer or open can be shared with anyone."

/**
 * The first-run questions for Routines: a few short pages, skippable at any time (Skip, or Back). What fills your
 * days (Study, Work, Freelance, or none of them), when, for each one picked, and last the two that need no answer
 * (On the move, Headphones on) with the optional extras. [onDone] gets the answers and, when the phone is on Wi-Fi
 * ([onWifi]), the kind of place it was marked as; [onSkip] leaves Study, Work and Freelance off.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun SetupPage(onWifi: Boolean, onDone: (SetupAnswers, PlaceKind?) -> Unit, onSkip: () -> Unit) {
    val c = Orbit.colors
    val haptics = rememberHaptics()
    var step by rememberSaveable { mutableIntStateOf(0) }
    var chosen by rememberSaveable { mutableStateOf(listOf<String>()) }
    var none by rememberSaveable { mutableStateOf(false) } // "None of these" was tapped: nothing is ticked before an answer
    var presets by rememberSaveable { mutableStateOf(mapOf<String, String>()) }
    var move by rememberSaveable { mutableStateOf(true) }
    var listen by rememberSaveable { mutableStateOf(true) }
    var learnAll by rememberSaveable { mutableStateOf(false) }
    var place by rememberSaveable { mutableStateOf<String?>(null) }
    val asked = Moment.SCHEDULED.filter { it.id in chosen }
    val last = asked.size + 1

    fun finish() {
        fun schedule(m: Moment) = if (m.id !in chosen) null else Presets.of(m).let { list -> (list.firstOrNull { it.id == presets[m.id] } ?: list.first { it.schedule == Presets.default(m) }).schedule }
        onDone(SetupAnswers(schedule(Moment.Study), schedule(Moment.Work), schedule(Moment.Freelance), move, listen, learnAll), PlaceKind.of(place))
    }

    Box(Modifier.fillMaxSize().background(c.bg).windowInsetsPadding(WindowInsets.safeDrawing), contentAlignment = Alignment.TopCenter) {
        Column(Modifier.widthIn(max = 640.dp).fillMaxSize()) {
            Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = 24.dp, vertical = 20.dp)) {
                Text("Routines", style = MaterialTheme.typography.labelLarge, color = c.muted)
                Gap(h = 6.dp)
                when {
                    step == 0 -> {
                        Title("What fills your days?")
                        Text("Home can make room for the apps of the moment you are in. Pick any that fit, or none.", style = MaterialTheme.typography.bodyLarge, color = c.muted)
                        Gap(h = 16.dp)
                        Moment.SCHEDULED.forEach { m ->
                            val on = m.id in chosen
                            val label = when (m) { Moment.Study -> "Studying"; Moment.Work -> "Working"; else -> "Freelancing" }
                            Choice(label, on, multi = true) { haptics.confirm(); none = false; chosen = if (on) chosen - m.id else chosen + m.id }
                        }
                        Choice("None of these", none, multi = false) { haptics.confirm(); none = true; chosen = emptyList() }
                        Gap(h = 16.dp)
                        Text(ROUTINE_PRIVACY, style = MaterialTheme.typography.bodyMedium, color = c.faint)
                    }
                    step <= asked.size -> {
                        val m = asked[step - 1]
                        Title(when (m) { Moment.Study -> "When do you study?"; Moment.Work -> "When do you work?"; else -> "When do you freelance?" })
                        Text("Days and hours can be changed later in Launcher settings, Routines.", style = MaterialTheme.typography.bodyLarge, color = c.muted)
                        Gap(h = 16.dp)
                        val picked = presets[m.id] ?: Presets.of(m).first { it.schedule == Presets.default(m) }.id
                        Presets.of(m).forEach { p ->
                            Choice(p.label, p.id == picked, multi = false, help = p.help) { haptics.confirm(); presets = presets + (m.id to p.id) }
                        }
                    }
                    else -> {
                        Title("Two more, already on")
                        SettingRowFlat("On the move", "While you walk, home shows the apps you use on the way. The phone's motion sensor is read for a moment when the launcher comes on screen, never in the background.",
                            move) { haptics.confirm(); move = !move }
                        SettingRowFlat("Headphones on", "When audio goes to headphones (wired, USB or Bluetooth), home shows what you listen with. A Bluetooth speaker can look the same to the phone.",
                            listen) { haptics.confirm(); listen = !listen }
                        SettingRowFlat("Learn from all app use", "Optional. Also counts apps you open from elsewhere (a notification, another app), using Android's usage access, which you give in Android's settings.",
                            learnAll) { haptics.confirm(); learnAll = !learnAll }
                        if (onWifi) {
                            Gap(h = 12.dp)
                            Text("Use this Wi-Fi as…", style = MaterialTheme.typography.titleMedium, color = c.text)
                            Text("Optional. Work then shows on your home and work Wi-Fi: mark this one here, and the other in Launcher settings when you are there. Orbithread keeps a scrambled code of how the network is set up, not its name; two networks set up alike can look the same.",
                                style = MaterialTheme.typography.bodySmall, color = c.muted)
                            Gap(h = 8.dp)
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                PlaceKind.entries.forEach { k ->
                                    Chip(k.label, place == k.id) { place = if (place == k.id) null else k.id }
                                }
                            }
                        }
                        Gap(h = 16.dp)
                        Text("$ROUTINE_PRIVACY What Orbithread learns is kept for 60 days at most, and Launcher settings can clear it.", style = MaterialTheme.typography.bodyMedium, color = c.faint)
                    }
                }
            }
            Row(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 14.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                QuietButton("Skip", { haptics.confirm(); onSkip() }, color = c.muted)
                Box(Modifier.weight(1f))
                if (step > 0) QuietButton("Back", { step-- })
                PrimaryButton(if (step >= last) "Done" else "Next", { haptics.confirm(); if (step >= last) finish() else step++ })
            }
        }
    }
}

@Composable
private fun Title(text: String) {
    Text(text, style = MaterialTheme.typography.headlineSmall, color = Orbit.colors.text, modifier = Modifier.semantics { heading() })
    Gap(h = 8.dp)
}

/** One answer: a full-width row, ticked when chosen. */
@Composable
private fun Choice(label: String, on: Boolean, multi: Boolean, help: String? = null, onClick: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().padding(vertical = 4.dp).defaultMinSize(minHeight = 56.dp).pressable(onClick = onClick).clip(RoundedCornerShape(18.dp))
            .background(if (on) c.accent.copy(alpha = 0.16f) else c.raised.copy(alpha = 0.6f)).padding(horizontal = 18.dp, vertical = 10.dp)
            .semantics(mergeDescendants = true) { role = if (multi) Role.Checkbox else Role.RadioButton; selected = on; stateDescription = if (on) "Chosen" else "Not chosen" },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text(label, style = MaterialTheme.typography.titleMedium, color = c.text)
            if (help != null) Text(help, style = MaterialTheme.typography.bodySmall, color = c.muted)
        }
        if (on) dev.orbit.launcher.ui.Glyph(dev.orbit.shared.R.drawable.ic_check, c.accent, 18.dp)
    }
}

/** A small pill to pick one of a few. */
@Composable
internal fun Chip(label: String, on: Boolean, onClick: () -> Unit) {
    val c = Orbit.colors
    Box(
        Modifier.defaultMinSize(minHeight = 48.dp).pressable(onClick = onClick).clip(RoundedCornerShape(999.dp)).background(if (on) c.accent else c.raised)
            .padding(horizontal = 16.dp).semantics(mergeDescendants = true) { role = Role.Checkbox; selected = on },
        contentAlignment = Alignment.Center,
    ) { Text(label, style = MaterialTheme.typography.labelLarge, color = if (on) c.accentText else c.text) }
}

@Composable
private fun SettingRowFlat(title: String, help: String, on: Boolean, onClick: () -> Unit) {
    Box(Modifier.layout { m, k ->
        // SettingRow brings its own side padding; this page has its own, so it reaches out to the page's edge.
        val extra = 20.dp.roundToPx()
        val p = m.measure(k.copy(maxWidth = k.maxWidth + 2 * extra, minWidth = 0))
        layout(k.maxWidth, p.height) { p.place(-extra, 0) }
    }) {
        SettingRow(title, help, onClick = onClick, toggled = on) { OrbitSwitch(on) }
    }
}
