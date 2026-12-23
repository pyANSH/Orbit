// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.app.data.OrbitState
import dev.orbit.app.data.SettingsData
import dev.orbit.shared.ApiResult
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * First run in two pages (HOMEFIRST): "Connect to your PC" (scan the code on the PC, or type it; no Tailscale needed:
 * pairing goes over the home network; once paired the connection test runs by itself and speaks only when it failed,
 * then the page moves on) → "Allow the basics" (only what Orbit needs for its basics: notifications and staying
 * connected, each with its own Allow, both skippable; everything else is asked when its feature is turned on) ending in
 * Open Orbit ([onDone]), always enabled. Nothing blocks: "Skip for
 * now" goes on without a PC. "Run setup again" in Settings opens the same two pages.
 */
@Composable
fun OnboardingScreen(
    vm: MainViewModel, state: OrbitState, settings: SettingsData, onScan: () -> Unit, onCode: () -> Unit,
    onDone: () -> Unit,
) {
    val c = Orbit.colors
    val paired = settings.agents
    var step by rememberSaveable { mutableIntStateOf(CONNECT) }
    // A PC paired on page 1: its test passed (or nothing to test) → on to page 2 by itself, once.
    var tested by remember { mutableStateOf<Map<String, TestResult>>(emptyMap()) }
    val allOk = paired.isNotEmpty() && paired.all { tested[it.id]?.ms != null }
    var moved by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(allOk) {
        if (allOk && step == CONNECT && !moved) {
            delay(1_200) // long enough to read "✓ Connected to …"
            moved = true
            step = ALLOW
        }
    }
    BackHandler(step > CONNECT) { step = CONNECT }
    val reduced = Orbit.reducedMotion

    Column(Modifier.fillMaxSize().background(c.bg).statusBarsPadding().navigationBarsPadding().padding(horizontal = 24.dp)) {
        Row(Modifier.fillMaxWidth().padding(top = 16.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            repeat(STEPS) { i -> Box(Modifier.weight(1f).height(4.dp).clip(PillShape).background(if (i <= step) c.text else c.line)) }
        }
        AnimatedContent(
            step, Modifier.weight(1f).padding(top = 8.dp), // scrolled content stops short of the step bar
            transitionSpec = {
                if (reduced) fadeIn(tween(120)) togetherWith fadeOut(tween(120))
                else {
                    val dir = if (targetState > initialState) 1 else -1
                    (slideInHorizontally(OrbitSprings.smooth()) { it / 3 * dir } + fadeIn()) togetherWith (slideOutHorizontally(tween(180)) { -it / 3 * dir } + fadeOut())
                }
            },
            label = "onboarding",
        ) { s ->
            when (s) {
                CONNECT -> ConnectStep(vm, state, settings, onScan, onCode) { tested = it }
                else -> AllowStep(vm)
            }
        }
        Row(Modifier.fillMaxWidth().padding(vertical = 16.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            when (step) {
                CONNECT -> {
                    Spacer(Modifier.weight(1f))
                    // Never blocks: no PC yet is fine, Home shows how to pair later.
                    if (paired.isEmpty()) TextBtn("Skip for now", { step = ALLOW }, c.muted)
                    else PrimaryButton("Next", { moved = true; step = ALLOW })
                }
                else -> {
                    PrimaryButton("Open Orbithread", onDone, Modifier.weight(1f))
                }
            }
        }
    }
}

private const val CONNECT = 0
private const val ALLOW = 1
private const val STEPS = 2

/** A slide taller than the screen (lists): scrolls, starts at the top. */
@Composable
private fun Scrolling(content: @Composable ColumnScope.() -> Unit) =
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(top = 24.dp),
        horizontalAlignment = Alignment.CenterHorizontally, content = content,
    )

/** One PC's connection test: [ms] and [via] when it answered, else [error]. */
private class TestResult(val ms: Int? = null, val via: String? = null, val error: String? = null)

/**
 * Page 1, "Connect to your PC": scan (the camera is asked for then) or type the code; after pairing "✓ Connected to
 * <PC>" while the test runs by itself ([onTested]); a failure says why, with Try again.
 */
@Composable
private fun ConnectStep(
    vm: MainViewModel, state: OrbitState, settings: SettingsData, onScan: () -> Unit, onCode: () -> Unit,
    onTested: (Map<String, TestResult>) -> Unit,
) {
    val c = Orbit.colors
    val paired = settings.agents
    var run by remember { mutableIntStateOf(0) }
    var results by remember { mutableStateOf(mapOf<String, TestResult>()) }
    val ids = paired.map { it.id }
    LaunchedEffect(run, ids) {
        results = emptyMap()
        coroutineScope {
            ids.forEach { id ->
                launch {
                    // The first request may pick a transport and connect; the second is the time that counts.
                    var r = vm.repo.callAgentById(id, 6_000) { ping(authed = true) }
                    if (r is ApiResult.Ok) r = vm.repo.callAgentById(id, 6_000) { ping(authed = true) }
                    val res = when (r) {
                        is ApiResult.Ok -> TestResult(ms = r.latencyMs, via = vm.repo.transport(id)?.label)
                        is ApiResult.Err -> TestResult(error = r.message)
                    }
                    results = results + (id to res)
                    onTested(results)
                }
            }
        }
    }
    Scrolling {
        Box(Modifier.size(96.dp).clip(CircleShape).background(c.surface), contentAlignment = Alignment.Center) {
            val pcs = paired.mapNotNull { state.device(it.id) }.take(1)
            if (pcs.isEmpty()) Glyph(R.drawable.ic_pc, c.text, 40.dp) else OrbitRing(pcs[0], 88.dp, signal = RingSignal(RingPulse.Wake, 1))
        }
        Spacer(Modifier.height(24.dp))
        Title("Connect to your PC")
        Body("On your PC: open Orbithread, then Add a phone.")
        Spacer(Modifier.height(20.dp))
        if (paired.isEmpty()) {
            PrimaryButton("Scan the code on your PC", onScan, Modifier.fillMaxWidth(), icon = R.drawable.ic_qr)
            Spacer(Modifier.height(8.dp))
            GhostButton("Type a code instead", onCode, Modifier.fillMaxWidth())
        } else {
            Panel(Modifier.fillMaxWidth()) {
                paired.forEachIndexed { i, a ->
                    if (i > 0) Divider()
                    val r = results[a.id]
                    SettingRow(
                        if (r?.error == null) "✓ Connected to ${a.name}" else a.name,
                        when {
                            r == null -> "Checking the connection…"
                            r.ms != null -> listOfNotNull(r.via, "${r.ms} ms").joinToString(" · ")
                            else -> "Can't reach it: ${r.error}"
                        },
                        icon = R.drawable.ic_pc,
                        subtitleColor = if (r?.error != null) c.warn else c.muted,
                    )
                }
            }
            if (results.values.any { it.error != null }) {
                Spacer(Modifier.height(8.dp))
                Text(
                    "Keep the PC on and Orbithread open on it, with both on your home Wi-Fi.",
                    style = MaterialTheme.typography.bodySmall, color = c.muted, textAlign = TextAlign.Center,
                )
                Spacer(Modifier.height(8.dp))
                GhostButton("Try again", { run++ }, Modifier.fillMaxWidth(), enabled = results.size >= paired.size)
            }
            Spacer(Modifier.height(8.dp))
            TextBtn("Add another PC", onScan, c.muted)
        }
    }
}

/**
 * Page 2, "Allow the basics": notifications (Android 13+) and staying connected in the background, with one quiet line
 * that the rest is asked when a feature needs it, and the privacy line. Nothing here is required.
 */
@Composable
private fun AllowStep(vm: MainViewModel) {
    var leaves by rememberSaveable { mutableStateOf(false) }
    Scrolling {
        LogoTile(56.dp)
        Spacer(Modifier.height(16.dp))
        Title("Allow the basics")
        Body("So Orbithread can stay connected to your PC and show its alerts, and questions and calls from AI agents.")
        Spacer(Modifier.height(20.dp))
        BasicsRows(vm)
        Spacer(Modifier.height(12.dp))
        Text(
            "Orbithread asks for anything else only when you turn on a feature that needs it.",
            style = MaterialTheme.typography.bodySmall, color = Orbit.colors.muted, textAlign = TextAlign.Center,
            modifier = Modifier.fillMaxWidth().padding(horizontal = 8.dp),
        )
        Spacer(Modifier.height(16.dp))
        PrivacyCard { leaves = true }
        Spacer(Modifier.height(8.dp))
    }
    if (leaves) LeavesScreen { leaves = false }
}

@Composable
private fun Title(text: String) = Text(
    text, style = MaterialTheme.typography.headlineLarge, color = Orbit.colors.text, textAlign = TextAlign.Center,
    modifier = Modifier.semantics { heading() },
)

@Composable
private fun Body(text: String) {
    Spacer(Modifier.height(8.dp))
    Text(text, style = MaterialTheme.typography.bodyLarge, color = Orbit.colors.muted, textAlign = TextAlign.Center)
}
