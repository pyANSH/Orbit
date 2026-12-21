// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.Manifest
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.find.FindStore
import dev.orbit.app.find.Heading
import dev.orbit.app.find.Locator
import dev.orbit.app.find.Navigate
import dev.orbit.app.find.rememberHeading
import dev.orbit.app.find.rememberPhoneFix
import dev.orbit.shared.FindMath
import dev.orbit.shared.FindSnapshot
import dev.orbit.shared.Format
import dev.orbit.shared.Location
import dev.orbit.shared.Times
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant

// Find my devices (docs/PROTOCOL.md 12): how far away each of the user's devices was last seen and which way, from
// this phone, with an arrow that turns with the phone, and Navigate. Positions come from the paired PCs' device lists
// (only to phones a PC allows "Location"); the last ones are kept for when no PC can be reached. No map, nothing
// fetched from anywhere else.

@Composable
fun FindScreen(vm: MainViewModel, focusId: String?, onBack: () -> Unit) {
    val context = LocalContext.current
    val c = Orbit.colors
    val scope = rememberCoroutineScope()
    val state by vm.state.collectAsStateWithLifecycle()
    var snap by remember { mutableStateOf<FindSnapshot?>(null) }
    var reached by remember { mutableStateOf<Boolean?>(null) } // null: not refreshed yet on this visit
    var hasPcs by remember { mutableStateOf(true) }
    var refreshing by remember { mutableStateOf(false) }
    var focused by rememberSaveable { mutableStateOf(focusId) }
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }

    // Location permission: re-checked when coming back (Android's settings) and after the prompt.
    var permTick by remember { mutableIntStateOf(0) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { permTick++ }
    val hasLocation = remember(permTick) { Locator.hasPermission(context) }
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { permTick++ }
    val disclose = rememberDisclosureGate()
    val askLocation = {
        disclose.request(arrayOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION)) {
            if (it.isNotEmpty()) launcher.launch(it)
        }
    }
    val me by rememberPhoneFix(permTick)
    val heading = rememberHeading(me)

    fun refresh() {
        if (refreshing) return
        scope.launch {
            refreshing = true
            try {
                hasPcs = vm.repo.hasPcs()
                val st = vm.repo.refresh(manual = true)
                val (perPc, ok) = vm.repo.findSources(st)
                snap = FindStore.update(context, st.devices, perPc, st.selfId, ok)
                reached = ok
            } finally { refreshing = false }
        }
    }
    LaunchedEffect(Unit) {
        snap = FindStore.last(context)
        refresh()
    }
    // A live device list (a PC's event stream) between refreshes updates the rows too.
    LaunchedEffect(state.devices) {
        if (reached == true) {
            val (perPc, ok) = vm.repo.findSources(state)
            if (ok) snap = FindStore.update(context, state.devices, perPc, state.selfId, true)
        }
    }
    LaunchedEffect(Unit) { while (true) { delay(30_000); now = System.currentTimeMillis() } }

    val (located, unlocated) = remember(snap, state.selfId) { FindMath.split(snap?.devices.orEmpty(), state.selfId) }
    val focus = focused?.let { id -> located.firstOrNull { it.device.id == id } }

    BackHandler(enabled = true) { if (focus != null) focused = null else onBack() }

    if (focus != null) {
        FocusView(focus, me, heading, hasLocation, Instant.ofEpochMilli(now), askLocation, onClose = { focused = null })
        return
    }

    Column(Modifier.fillMaxSize().background(c.bg)) {
        val sub = when {
            refreshing && snap?.devices.isNullOrEmpty() -> "Asking your PCs…"
            reached == false && snap?.at != null -> null // the notice below says it
            else -> snap?.at?.let { Times.parse(it) }?.let { "Updated " + Format.clock(it, Instant.ofEpochMilli(now)) }
        }
        ScreenHeader("Find my devices", sub, onBack) {
            IconBtn(R.drawable.ic_refresh, "Refresh", { refresh() }, tint = c.text, enabled = !refreshing)
        }
        Refreshable(refreshing, { refresh() }) {
            LazyColumn(
                Modifier.fillMaxSize(),
                contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 88.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (reached == false) item("unreachable") {
                    val at = snap?.at?.let { Times.parse(it) }
                    Notice(
                        if (at != null) "PC not reachable: showing positions from ${Format.clock(at, Instant.ofEpochMilli(now))}"
                        else if (!hasPcs) "Pair a PC to see where your devices are" else "PC not reachable",
                        warn = hasPcs,
                    )
                }
                if (!hasLocation) item("perm") {
                    Panel {
                        Column(Modifier.padding(16.dp)) {
                            Text("Location is off for Orbithread", style = MaterialTheme.typography.titleSmall, color = c.text)
                            Spacer(Modifier.height(4.dp))
                            Text(
                                "To tell how far away your devices are and which way, Orbithread needs this phone's position. It stays on this phone.",
                                style = MaterialTheme.typography.bodySmall, color = c.muted,
                            )
                            Spacer(Modifier.height(12.dp))
                            PrimaryButton("Allow location", askLocation, icon = R.drawable.ic_map_pin)
                        }
                    }
                } else if (me == null) item("fixing") {
                    Notice("Finding this phone's position…", warn = false)
                }
                if (heading.available.not() && located.isNotEmpty()) item("nocompass") {
                    Notice("This phone has no compass: directions are from north.", warn = false)
                }
                if (located.isEmpty() && snap != null && (reached != null || !snap?.devices.isNullOrEmpty())) item("empty") {
                    EmptyState(hasPcs, FindMath.noneFromPcs(snap?.devices.orEmpty(), state.selfId))
                }
                items(located, key = { "loc:" + it.device.id }) { l ->
                    FindRow(l, me, heading, Instant.ofEpochMilli(now), onOpen = { focused = l.device.id }) {
                        Navigate.open(context, l.location, l.device.name)
                    }
                }
                if (unlocated.isNotEmpty()) {
                    item("nolochead") { SectionLabel("No location") }
                    item("noloc") {
                        Panel {
                            unlocated.forEachIndexed { i, u ->
                                if (i > 0) Divider()
                                SettingRow(u.device.name.ifBlank { u.device.id }, u.why, icon = dev.orbit.shared.Kinds.icon(u.device.kind))
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun Notice(text: String, warn: Boolean) {
    val c = Orbit.colors
    Text(
        text, style = MaterialTheme.typography.bodyMedium, color = if (warn) c.warn else c.muted,
        modifier = Modifier.fillMaxWidth().clip(CardShape).background(c.surface).padding(horizontal = 16.dp, vertical = 12.dp),
    )
}

/** No device has a position: why, and where to change it when the PC most likely doesn't allow this phone "Location". */
@Composable
private fun EmptyState(hasPcs: Boolean, noneFromPcs: Boolean) {
    val c = Orbit.colors
    Panel {
        Column(Modifier.padding(16.dp)) {
            Glyph(R.drawable.ic_locate, c.muted, 28.dp)
            Spacer(Modifier.height(8.dp))
            Text("No positions yet", style = MaterialTheme.typography.titleSmall, color = c.text)
            Spacer(Modifier.height(4.dp))
            val text = when {
                !hasPcs -> "Pair a PC first: positions come from your PCs."
                noneFromPcs ->
                    "Your PC sends positions only to phones it allows “Location”. On the PC, open Orbithread's dashboard → " +
                        "Settings → Permissions, pick this phone and set Location to Allow (trust “Full” includes it). " +
                        "Laptops share their own position when Windows or macOS location is on; phones when they report theirs."
                else -> "None of your devices has reported where it is."
            }
            Text(text, style = MaterialTheme.typography.bodySmall, color = c.muted)
        }
    }
}

/** "2 h ago · GPS · ±30 m". */
private fun detail(l: Location, now: Instant): String = listOf(
    Format.relativeTime(l.time, now).ifEmpty { "time unknown" },
    FindMath.sourceWords(l.source),
    FindMath.accuracyWords(l.accuracyM),
).filter { it.isNotEmpty() }.joinToString(" · ")

private class Range(val words: String, val bearing: Double?)

private fun range(l: Location, me: Location?): Range? {
    me ?: return null
    val d = FindMath.distanceM(me, l)
    val bearing = if (FindMath.directionKnown(d, l.accuracyM, me.accuracyM)) FindMath.bearingDeg(me, l) else null
    return Range(FindMath.rangeWords(d, l.accuracyM, me.accuracyM), bearing)
}

@Composable
private fun FindRow(l: FindMath.Located, me: Location?, heading: Heading, now: Instant, onOpen: () -> Unit, onNavigate: () -> Unit) {
    val c = Orbit.colors
    val stale = FindMath.stale(l.location, now)
    val r = range(l.location, me)
    Panel(Modifier.alpha(if (stale) 0.6f else 1f), onClick = onOpen) {
        Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 12.dp, bottom = 12.dp), verticalAlignment = Alignment.CenterVertically) {
            Pointer(r?.bearing, heading, 40.dp)
            Spacer(Modifier.width(14.dp))
            Column(Modifier.weight(1f)) {
                Text(l.device.name.ifBlank { l.device.id }, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                val line = when {
                    r == null -> null
                    r.bearing == null -> r.words
                    else -> r.words + " · " + FindMath.bearingWords(r.bearing)
                }
                line?.let { Text(it, style = MaterialTheme.typography.bodyMedium.merge(Tabular), color = c.text) }
                Text(detail(l.location, now), style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 2)
            }
            Spacer(Modifier.width(8.dp))
            GhostButton("Navigate", onNavigate, icon = R.drawable.ic_navigation)
        }
    }
}

/**
 * The arrow toward a device: turned by the bearing minus the phone's heading, live; with no compass it isn't drawn
 * (the text gives the bearing from north). [bearing] null (no own fix, or the device within the fixes' accuracy) → a dot.
 */
@Composable
private fun Pointer(bearing: Double?, heading: Heading, size: Dp) {
    val c = Orbit.colors
    Box(Modifier.size(size).clip(CircleShape).background(c.raised).clearAndSetSemantics {}, contentAlignment = Alignment.Center) {
        if (bearing == null || !heading.available) {
            Box(Modifier.size(size / 5).clip(CircleShape).background(if (bearing == null) c.muted else c.faint))
        } else Arrow(c.accent, Modifier.size(size * 0.7f).graphicsLayer {
            // Read here (not in composition): the heading changes many times a second and only the layer redraws.
            rotationZ = FindMath.arrowDeg(bearing, heading.degrees ?: 0.0).toFloat()
        })
    }
}

@Composable
private fun Arrow(color: Color, modifier: Modifier) = Canvas(modifier) {
    val w = size.width; val h = size.height
    val p = Path().apply {
        moveTo(w / 2, 0f)
        lineTo(w * 0.9f, h)
        lineTo(w / 2, h * 0.74f)
        lineTo(w * 0.1f, h)
        close()
    }
    drawPath(p, color)
}

/** One device full screen: a big arrow and the distance, updating as the user walks. */
@Composable
private fun FocusView(
    l: FindMath.Located, me: Location?, heading: Heading, hasLocation: Boolean, now: Instant,
    askLocation: () -> Unit, onClose: () -> Unit,
) {
    val c = Orbit.colors
    val context = LocalContext.current
    val r = range(l.location, me)
    Column(Modifier.fillMaxSize().background(c.bg)) {
        ScreenHeader(l.device.name.ifBlank { l.device.id }, detail(l.location, now), onClose)
        Column(
            Modifier.weight(1f).fillMaxWidth().padding(24.dp),
            horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center,
        ) {
            val desc = when {
                r == null -> "Distance unknown"
                r.bearing == null -> r.words
                else -> r.words + ", " + FindMath.bearingWords(r.bearing)
            }
            Box(Modifier.size(240.dp).clip(CircleShape).background(c.surface).semantics { contentDescription = desc }, contentAlignment = Alignment.Center) {
                if (r?.bearing != null && heading.available) Arrow(c.accent, Modifier.size(150.dp).graphicsLayer {
                    rotationZ = FindMath.arrowDeg(r.bearing, heading.degrees ?: 0.0).toFloat()
                }) else Box(Modifier.size(28.dp).clip(CircleShape).background(if (r?.bearing == null) c.muted else c.faint))
            }
            Spacer(Modifier.height(28.dp))
            Text(r?.words ?: "—", style = MaterialTheme.typography.displaySmall.merge(Tabular), color = c.text, textAlign = TextAlign.Center)
            r?.bearing?.let {
                Spacer(Modifier.height(4.dp))
                Text(FindMath.bearingWords(it), style = MaterialTheme.typography.titleMedium.merge(Tabular), color = c.muted)
            }
            if (r?.bearing != null && !heading.available) Text("No compass: the direction is from north", style = MaterialTheme.typography.bodySmall, color = c.muted)
            if (!hasLocation) {
                Spacer(Modifier.height(16.dp))
                PrimaryButton("Allow location", askLocation, icon = R.drawable.ic_map_pin)
            } else if (me == null) Text("Finding this phone's position…", style = MaterialTheme.typography.bodySmall, color = c.muted)
        }
        Row(Modifier.fillMaxWidth().navigationBarsPadding().padding(16.dp), horizontalArrangement = Arrangement.Center) {
            PrimaryButton("Navigate", { Navigate.open(context, l.location, l.device.name) }, icon = R.drawable.ic_navigation)
        }
    }
}
