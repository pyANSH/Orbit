// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.content.Context
import android.os.Build
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.LinearOutSlowInEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.State
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameMillis
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.compose.currentStateAsState
import dev.orbit.app.R
import dev.orbit.app.data.OrbitSettings
import dev.orbit.shared.Guide
import dev.orbit.shared.Modules
import dev.orbit.shared.PermFeatures
import dev.orbit.shared.NoteItem
import dev.orbit.shared.Release
import dev.orbit.shared.Tour
import dev.orbit.shared.TourData
import dev.orbit.shared.TourFeature
import dev.orbit.shared.TourScene
import dev.orbit.shared.ui.Motion
import dev.orbit.shared.ui.Radius
import kotlinx.coroutines.launch
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.floor
import kotlin.math.sin

// The guide: "New in X" (releases.json), "What Orbit can do" (the PC dashboard's tour) and Quick start in one
// slideshow (slide order in :shared Guide). What Orbit can do is the PC dashboard's tour on the phone. Copy comes from tour.json (agent/web/ui/src/lib/shared,
// bundled as an asset; parsing and timing in :shared Tour). Story-style: progress segments, auto-advance every
// Tour.STEP_MS, touch-and-hold pauses, tap the left third / the rest to go back / on, swipe, Skip, Done on the last.
// Reduced motion: no auto-advance, no loops, fades only (still illustrations).

fun loadTour(context: Context): TourData =
    runCatching { context.assets.open("tour.json").bufferedReader().use { it.readText() } }
        .map { Tour.parse(it) }.getOrDefault(TourData())

/** tour.json / releases.json icon names → drawables (explicit: release builds shrink resources, so no getIdentifier). */
internal fun tourIcon(name: String): Int = when (name) {
    "call" -> R.drawable.tour_call
    "clipboard" -> R.drawable.ic_clipboard
    "map_pin", "pin" -> R.drawable.ic_map_pin
    "pc" -> R.drawable.ic_pc
    "laptop" -> R.drawable.ic_laptop
    "music" -> R.drawable.tour_music
    "sparkles" -> R.drawable.tour_sparkles
    "bell" -> R.drawable.ic_bell
    "pointer" -> R.drawable.tour_pointer
    "mouse" -> R.drawable.ic_mouse
    "power" -> R.drawable.ic_power
    "battery" -> R.drawable.ic_battery_full
    "tag" -> R.drawable.ic_tag
    "play" -> R.drawable.ic_play
    "swap" -> R.drawable.tour_swap
    "phone" -> R.drawable.ic_phone
    "link" -> R.drawable.ic_link
    "refresh" -> R.drawable.ic_refresh
    "moon" -> R.drawable.ic_sleep
    "timer" -> R.drawable.tour_timer
    "terminal" -> R.drawable.ic_terminal
    "headphones" -> R.drawable.ic_headphones
    "mic" -> R.drawable.ic_mic
    "camera" -> R.drawable.tour_camera
    "home" -> R.drawable.tour_home
    "upload" -> R.drawable.tour_upload
    "send" -> R.drawable.ic_send
    "message" -> R.drawable.tour_message
    "search" -> R.drawable.ic_search
    "list_checks" -> R.drawable.tour_list_checks
    "coffee" -> R.drawable.tour_coffee
    "keyboard" -> R.drawable.ic_keyboard
    "shield" -> R.drawable.tour_shield
    "puzzle" -> R.drawable.tour_puzzle
    "lock" -> R.drawable.ic_lock
    "key" -> R.drawable.ic_key
    "wifi" -> R.drawable.ic_wifi
    "bluetooth" -> R.drawable.ic_bluetooth
    "globe" -> R.drawable.ic_globe
    "settings" -> R.drawable.ic_settings
    "file" -> R.drawable.ic_file
    "watch" -> R.drawable.ic_watch
    "speaker" -> R.drawable.ic_speaker
    "gamepad" -> R.drawable.ic_gamepad
    // release-note names (releases.json, the dashboard's lib/icons.ts)
    "app_window" -> R.drawable.ic_phone
    "expand" -> R.drawable.ic_laptop
    "image", "folder" -> R.drawable.ic_file
    "gauge" -> R.drawable.ic_settings
    "grip" -> R.drawable.ic_mouse
    "chevron_down" -> R.drawable.ic_chevron_right
    else -> R.drawable.ic_orbit
}

/**
 * The guide over whatever opened it: "New in X" for each of [releases] (newest first; empty = none), then What Orbit
 * can do, then Quick start, whose "Set up permissions" calls [onPermissions] (hidden when null).
 */
@Composable
fun GuideDialog(releases: List<Release>, onDismiss: () -> Unit, onPermissions: (() -> Unit)? = null) {
    Dialog(onDismiss, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        GuideScreen(releases, onDismiss, onPermissions)
    }
}

@Composable
fun GuideScreen(releases: List<Release>, onDone: () -> Unit, onPermissions: (() -> Unit)? = null) {
    val context = LocalContext.current
    val c = Orbit.colors
    val reduced = Orbit.reducedMotion
    val data = remember { loadTour(context) }
    val slides = remember(releases, data) { Guide.slides(releases, data) }
    val n = slides.size
    val quickAt = Guide.quickIndex(slides)
    val pager = rememberPagerState { n }
    val scope = rememberCoroutineScope()
    val progress = remember { mutableFloatStateOf(0f) }
    var held by remember { mutableStateOf(false) }
    val lifecycle by LocalLifecycleOwner.current.lifecycle.currentStateAsState()
    val index = pager.currentPage
    val last = n == 0 || index >= n - 1
    val auto = Tour.autoAdvance(reduced, paused = held || pager.isScrollInProgress || !lifecycle.isAtLeast(Lifecycle.State.RESUMED))

    fun go(to: Int) {
        val k = Tour.step(to, 0, n)
        if (k == pager.currentPage) return
        progress.floatValue = 0f
        // Its own scope: a scroll pauses the clock (restarting its effect) and must not cancel itself.
        scope.launch { if (reduced) pager.scrollToPage(k) else pager.animateScrollToPage(k, animationSpec = tween(420)) }
    }

    LaunchedEffect(index) { progress.floatValue = 0f }
    LaunchedEffect(auto, n) {
        if (!auto || n == 0) return@LaunchedEffect
        var before = withFrameMillis { it }
        while (true) {
            val now = withFrameMillis { it }
            val clock = Tour.tick(pager.currentPage, progress.floatValue, now - before, n, Guide.stepMs(slides.getOrNull(pager.currentPage)))
            before = now
            if (clock.index != pager.currentPage) go(clock.index) else progress.floatValue = clock.progress
            if (clock.progress >= 1f) break // the last slide stays full; nothing left to time
        }
    }

    Column(Modifier.fillMaxSize().background(c.bg).statusBarsPadding().navigationBarsPadding()) {
        Segments(n, index, progress, still = reduced, Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 12.dp).height(3.dp))
        Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 4.dp, top = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            Glyph(R.drawable.ic_orbit, c.text, 16.dp)
            Spacer(Modifier.width(8.dp))
            Text(
                slides.getOrNull(index)?.let(Guide::heading).orEmpty(), style = MaterialTheme.typography.titleSmall, color = c.text,
                maxLines = 1, modifier = Modifier.weight(1f),
            )
            if (quickAt > index) TextBtn("Skip to Quick start", { go(quickAt) }, c.muted)
            IconBtn(R.drawable.ic_close, "Close", onDone)
        }
        val swipePx = with(LocalDensity.current) { 40.dp.toPx() }
        HorizontalPager(
            pager, Modifier.weight(1f).fillMaxWidth(), userScrollEnabled = !reduced, beyondViewportPageCount = 0,
        ) { page ->
            val s = slides[page]
            val quick = s.kind == Guide.Kind.QUICK
            Box(
                Modifier.fillMaxSize()
                    .then(
                        // Quick start has buttons of its own: no tap-to-step there.
                        if (quick) Modifier else Modifier.pointerInput(n, reduced) {
                            detectTapGestures(
                                onPress = { held = true; tryAwaitRelease(); held = false },
                                onLongPress = {}, // a hold only pauses; releasing it doesn't step
                                onTap = { o -> go(pager.currentPage + Tour.tapDir(o.x, size.width.toFloat())) },
                            )
                        },
                    )
                    .then(
                        // Reduced motion: the pager doesn't slide; a swipe jumps (and fades) instead.
                        if (!reduced) Modifier else Modifier.pointerInput(n) {
                            var dx = 0f
                            detectHorizontalDragGestures(
                                onDragStart = { dx = 0f },
                                onDragEnd = { Tour.swipeDir(dx, 0f, swipePx).let { if (it != 0) go(pager.currentPage + it) } },
                                onHorizontalDrag = { _, a -> dx += a },
                            )
                        },
                    ),
            ) {
                // A release slide's `art` is usually a tour scene id ("s3", "audio"): draw that scene's art (its id and
                // icon pick the motif, as the dashboard's artOf does); otherwise it names a motif, or is blank.
                val scene = s.art.takeIf { it.isNotBlank() }?.let { a -> data.scenes.firstOrNull { it.id == a } }
                if (quick) QuickStartPage(onPermissions, active = page == pager.currentPage)
                else ScenePage(
                    if (scene != null) TourScene(scene.id, scene.icon, s.h, s.p) else TourScene(s.art.ifBlank { s.id }, s.icon, s.h, s.p),
                    data.features, s.items,
                    wall = s.kind == Guide.Kind.WALL, active = page == pager.currentPage, announce = !auto,
                )
            }
        }
        Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically) {
            if (last) PrimaryButton("Done", onDone, Modifier.fillMaxWidth())
            else {
                TextBtn("Back", { go(index - 1) }, c.muted, enabled = index > 0)
                Spacer(Modifier.weight(1f))
                GhostButton("Next", { go(index + 1) })
            }
        }
    }
}

/**
 * Quick start: what's done and what's left, live (re-read on resume), leading into the Permissions screen.
 */
@Composable
private fun QuickStartPage(onPermissions: (() -> Unit)?, active: Boolean) {
    val c = Orbit.colors
    val context = LocalContext.current
    val settings by remember { OrbitSettings.get(context).data }.collectAsStateWithLifecycle(null)
    val tick = rememberResumeTick()
    // Only the basics count: everything else is asked when its feature is turned on.
    val perms = remember(tick) { PermFeatures.firstRun(Build.VERSION.SDK_INT).let { ids -> permissionEntries(context).filter { it.id in ids } } }
    val missing = perms.count { !it.granted }
    val s = settings
    val steps = Guide.quickSteps(
        paired = s?.agents?.isNotEmpty() == true, missing = missing, total = perms.size,
        moduleOn = s?.modules?.any { it == Modules.CALLS || it == Modules.NOTIFICATIONS } == true,
    )
    val appear by animateFloatAsState(
        if (active) 1f else 0f, tween(if (Orbit.reducedMotion) Motion.reducedMs else 360), label = "quick",
    )
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 24.dp).graphicsLayer { alpha = appear },
        verticalArrangement = Arrangement.Center,
    ) {
        Text("Set up Orbithread in a minute", style = MaterialTheme.typography.headlineSmall, color = c.text)
        Spacer(Modifier.height(8.dp))
        Text("A few things make everything work. You can change each one later in Settings.", style = MaterialTheme.typography.bodyLarge, color = c.muted)
        Spacer(Modifier.height(20.dp))
        Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.card.dp)).background(c.surface)) {
            steps.forEachIndexed { i, st ->
                if (i > 0) Divider()
                val (title, sub) = when (st.step) {
                    Guide.Step.PAIR -> "Pair a PC" to
                        if (st.done) "Paired with ${s?.agents?.joinToString(", ") { it.name }}" else "On your PC: Orbithread → Pair a device, then scan its code"
                    Guide.Step.PERMISSIONS -> "Allow the basics" to
                        if (st.done) "Notifications and staying connected are allowed"
                        else "$missing of ${perms.size} still off · the rest is asked when you turn a feature on"
                    Guide.Step.MODULES -> "Turn on Calls or Notifications" to
                        if (st.done) "On" else "Settings → Features"
                }
                SettingRow(title, sub, icon = if (st.done) R.drawable.ic_check else R.drawable.ic_chevron_right)
            }
        }
        if (onPermissions != null) {
            Spacer(Modifier.height(16.dp))
            PrimaryButton(if (missing == 0) "Review permissions" else "Set up permissions", onPermissions, Modifier.fillMaxWidth(), icon = R.drawable.ic_key)
        }
        Spacer(Modifier.height(12.dp))
        Text(
            "Tip: long-press a device for its actions; pull down on Home to search and run anything. Change how Home looks with the layout icon in its bar.",
            style = MaterialTheme.typography.bodySmall, color = c.faint,
        )
    }
}

/** Story-style segments: done ones full, the running one fills with [progress] (read at draw time only). */
@Composable
private fun Segments(n: Int, index: Int, progress: State<Float>, still: Boolean, modifier: Modifier) {
    if (n <= 0) return
    val c = Orbit.colors
    val on = c.text
    val off = c.line
    Canvas(modifier) {
        val gap = 3.dp.toPx().coerceAtMost(size.width / (n * 3f))
        val w = (size.width - gap * (n - 1)) / n
        val h = size.height
        val r = CornerRadius(h / 2, h / 2)
        val p = if (still) 1f else progress.value
        for (k in 0 until n) {
            val x = k * (w + gap)
            drawRoundRect(off, Offset(x, 0f), Size(w, h), r)
            val fill = when {
                k < index -> 1f
                k == index -> p
                else -> 0f
            }
            if (fill > 0f) drawRoundRect(on, Offset(x, 0f), Size(w * fill, h), r)
        }
    }
}

@Composable
private fun ScenePage(s: TourScene, features: List<TourFeature>, items: List<NoteItem>, wall: Boolean, active: Boolean, announce: Boolean) {
    val c = Orbit.colors
    val reduced = Orbit.reducedMotion
    // Entry: art settles in, then the copy rises. Reduced motion: a short fade only.
    val appear by animateFloatAsState(
        if (active) 1f else 0f,
        if (reduced) tween(Motion.reducedMs) else tween(420, delayMillis = 60, easing = LinearOutSlowInEasing), label = "appear",
    )
    val rise = with(LocalDensity.current) { 10.dp.toPx() }
    val notes = items.isNotEmpty()
    Column(
        Modifier.fillMaxSize().then(if (notes) Modifier.verticalScroll(rememberScrollState()) else Modifier).padding(horizontal = 24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = if (wall) Arrangement.Top else Arrangement.Center,
    ) {
        if (wall) Spacer(Modifier.height(16.dp))
        else Box(Modifier.graphicsLayer {
            alpha = appear
            if (!reduced) { val k = 0.92f + 0.08f * appear; scaleX = k; scaleY = k }
        }) { SceneArt(s, active = active, still = reduced, artSize = if (notes) 150.dp else 260.dp) }
        Spacer(Modifier.height(if (wall) 0.dp else if (notes) 12.dp else 28.dp))
        Column(
            Modifier.fillMaxWidth().graphicsLayer {
                alpha = appear
                if (!reduced) translationY = (1f - appear) * rise
            }.semantics { if (announce) liveRegion = LiveRegionMode.Polite },
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Text(s.h, style = MaterialTheme.typography.headlineSmall, color = c.text, textAlign = TextAlign.Center)
            Spacer(Modifier.height(8.dp))
            if (s.p.isNotBlank()) Text(s.p, style = MaterialTheme.typography.bodyLarge, color = c.muted, textAlign = TextAlign.Center)
        }
        if (notes) {
            Spacer(Modifier.height(16.dp))
            // A release without slides of its own: its notes, one line each.
            Column(Modifier.fillMaxWidth().graphicsLayer { alpha = appear }, verticalArrangement = Arrangement.spacedBy(12.dp)) {
                items.forEach { n ->
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Box(Modifier.size(30.dp).clip(CircleShape).background(c.surface), contentAlignment = Alignment.Center) {
                            Glyph(tourIcon(n.icon), c.live, 16.dp)
                        }
                        Spacer(Modifier.width(12.dp))
                        Text(n.text, style = MaterialTheme.typography.bodyMedium, color = c.text)
                    }
                }
            }
        }
        if (wall) {
            Spacer(Modifier.height(20.dp))
            FeatureWall(features, active)
        }
    }
}

// --- the feature wall ---

@Composable
private fun FeatureWall(features: List<TourFeature>, active: Boolean) {
    val c = Orbit.colors
    val reduced = Orbit.reducedMotion
    val pop = remember { Animatable(if (reduced) 1f else 0f) }
    LaunchedEffect(active, reduced) {
        if (reduced) pop.snapTo(1f)
        else if (active) { pop.snapTo(0f); pop.animateTo(1f, tween(900, easing = LinearEasing)) }
    }
    val lift = with(LocalDensity.current) { 12.dp.toPx() }
    val n = features.size.coerceAtLeast(1)
    val shape = RoundedCornerShape(Radius.button.dp)
    Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        features.chunked(2).forEachIndexed { row, pair ->
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                pair.forEachIndexed { col, f ->
                    val k = row * 2 + col
                    Row(
                        Modifier.weight(1f)
                            .graphicsLayer {
                                // staggered pop-in, read at layer time (no recomposition per frame)
                                val l = ((pop.value - k * 0.6f / n) / 0.4f).coerceIn(0f, 1f)
                                alpha = l
                                translationY = (1f - l) * lift
                            }
                            .clip(shape).background(c.surface).padding(horizontal = 10.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Box(Modifier.size(26.dp).clip(CircleShape).background(c.raised), contentAlignment = Alignment.Center) {
                            Glyph(tourIcon(f.icon), c.live, 14.dp)
                        }
                        Spacer(Modifier.width(8.dp))
                        Text(f.label, style = MaterialTheme.typography.bodySmall, color = c.text, maxLines = 2, modifier = Modifier.weight(1f, fill = false))
                        if (f.kbd) {
                            Spacer(Modifier.width(6.dp))
                            Text(
                                "${Tour.PHONE_MOD} K", style = MaterialTheme.typography.labelSmall, color = c.muted,
                                modifier = Modifier.clip(RoundedCornerShape(5.dp)).background(c.raised)
                                    .border(1.dp, c.line, RoundedCornerShape(5.dp)).padding(horizontal = 5.dp, vertical = 1.dp),
                            )
                        }
                    }
                }
                if (pair.size == 1) Spacer(Modifier.weight(1f))
            }
        }
    }
}

// --- scene art: the icon in a glowing orbit ring, plus a small motif per scene ---

private enum class Motif { Orbit, Pulse, Countdown, Wave, Cards, Terminal, Home, Radar, Batteries, Sparkle, Quiet, Shutter, Link, Spin, Swap, Pointer, Stream }

private fun motifOf(s: TourScene): Motif = when (s.id) {
    "meetings" -> Motif.Countdown
    // a release slide's `art` may name a motif directly ("wave", "radar", ...)
    in MOTIF_NAMES -> MOTIF_NAMES.getValue(s.id)
    else -> when (s.icon) {
        "call", "bell" -> Motif.Pulse
        "timer", "power" -> Motif.Countdown
        "music", "headphones", "mic", "play" -> Motif.Wave
        "clipboard", "upload" -> Motif.Cards
        "terminal" -> Motif.Terminal
        "home" -> Motif.Home
        "map_pin", "tag" -> Motif.Radar
        "battery" -> Motif.Batteries
        "sparkles" -> Motif.Sparkle
        "moon" -> Motif.Quiet
        "camera" -> Motif.Shutter
        "link" -> Motif.Link
        "refresh" -> Motif.Spin
        "swap" -> Motif.Swap
        "pointer" -> Motif.Pointer
        "pc", "phone" -> Motif.Stream
        else -> Motif.Orbit
    }
}

@Immutable
private data class Ink(val live: Color, val warn: Color, val text: Color, val muted: Color, val line: Color, val surface: Color, val raised: Color)

private const val PERIOD_MS = 3600
/** The frame a still (reduced motion / off-screen) illustration shows. */
private const val STILL_T = 0.38f
private const val TAU = (2 * PI).toFloat()

@Composable
private fun SceneArt(s: TourScene, active: Boolean, still: Boolean, artSize: Dp = 260.dp) {
    val c = Orbit.colors
    val ink = remember(c) { Ink(c.live, c.warn, c.text, c.muted, c.line, c.surface, c.raised) }
    val motif = remember(s.id, s.icon) { motifOf(s) }
    val lifecycle by LocalLifecycleOwner.current.lifecycle.currentStateAsState()
    // One clock for the current scene while the screen is visible; a fixed frame otherwise (no loops off-screen or
    // with reduced motion). Neighbours wait on frame 0, where the clock starts, so a scene never jumps as it lands.
    val phase: State<Float> = if (active && !still && lifecycle.isAtLeast(Lifecycle.State.STARTED)) {
        rememberInfiniteTransition(label = "tourArt")
            .animateFloat(0f, 1f, infiniteRepeatable(tween(PERIOD_MS, easing = LinearEasing), RepeatMode.Restart), label = "t")
    } else remember(still) { mutableFloatStateOf(if (still) STILL_T else 0f) }
    Box(
        Modifier.size(artSize).drawWithCache {
            val u = size.minDimension / 260f
            val r = size.minDimension * 0.29f
            val mid = Offset(size.width / 2, size.height / 2)
            val glow = Brush.radialGradient(listOf(ink.live.copy(alpha = 0.20f), Color.Transparent), mid, r * 1.95f)
            val kit = ArtKit(u, r, Stroke(1.2f * u), Stroke(3f * u, cap = StrokeCap.Round), Stroke(4f * u, cap = StrokeCap.Round))
            onDrawBehind {
                val t = phase.value
                drawCircle(glow, r * 1.95f, center)
                if (motif == Motif.Radar) radarSweep(t, kit, ink)
                drawCircle(ink.surface, r * 0.88f, center)
                orbitRing(t, kit, ink)
                motif(motif, t, kit, ink)
            }
        },
        contentAlignment = Alignment.Center,
    ) {
        Glyph(tourIcon(s.icon), c.text, artSize * 0.23f)
    }
}

/** Size-dependent drawing constants, built once per size in drawWithCache (no allocation per frame). */
private class ArtKit(val u: Float, val r: Float, val hair: Stroke, val stroke3: Stroke, val stroke4: Stroke)

private fun frac(x: Float) = x - floor(x)
private fun clamp01(x: Float) = x.coerceIn(0f, 1f)
private fun smooth(x: Float) = clamp01(x).let { it * it * (3f - 2f * it) }
/** 0 → 1 → 0 over [start, start + len]. */
private fun bump(t: Float, start: Float, len: Float): Float {
    val q = (t - start) / len
    return if (q <= 0f || q >= 1f) 0f else sin(PI.toFloat() * q)
}

private fun DrawScope.polar(deg: Float, radius: Float): Offset {
    val a = deg * (PI.toFloat() / 180f)
    return Offset(center.x + radius * cos(a), center.y + radius * sin(a))
}

private fun DrawScope.circleTopLeft(radius: Float) = Offset(center.x - radius, center.y - radius)

private fun DrawScope.ringArc(color: Color, start: Float, sweep: Float, radius: Float, style: Stroke, alpha: Float = 1f) =
    drawArc(color, start, sweep, false, circleTopLeft(radius), Size(radius * 2, radius * 2), alpha = clamp01(alpha), style = style)

private fun DrawScope.dot(color: Color, p: Offset, radius: Float, alpha: Float = 1f, halo: Boolean = true) {
    if (halo) drawCircle(color, radius * 2.1f, p, alpha = clamp01(alpha) * 0.22f)
    drawCircle(color, radius, p, alpha = clamp01(alpha))
}

/** Track, a faint full ring and a comet arc led by the orbiting dot (as on device rings). */
private fun DrawScope.orbitRing(t: Float, k: ArtKit, ink: Ink) {
    val r = k.r
    drawCircle(ink.line, r, center, style = k.stroke3)
    drawCircle(ink.live, r, center, alpha = 0.30f, style = k.stroke3)
    val a = 360f * t - 90f
    ringArc(ink.live, a - 110f, 110f, r, k.stroke3, 0.95f)
    dot(ink.live, polar(a, r), 3.8f * k.u)
}

private fun DrawScope.radarSweep(t: Float, k: ArtKit, ink: Ink) {
    val a = 360f * t - 90f
    val rr = k.r * 1.62f
    val tl = circleTopLeft(rr)
    val sz = Size(rr * 2, rr * 2)
    for (i in 0 until 6) drawArc(ink.live, a - (i + 1) * 8f, 8.5f, true, tl, sz, alpha = 0.20f * (1f - i / 6f))
}

private fun DrawScope.motif(m: Motif, t: Float, k: ArtKit, ink: Ink) {
    val r = k.r
    val u = k.u
    when (m) {
        Motif.Orbit -> {}
        Motif.Pulse -> for (i in 0 until 3) {
            val q = frac(t * 2f + i / 3f)
            drawCircle(ink.live, r * (1.04f + 0.58f * q), center, alpha = (1f - q) * 0.55f, style = k.stroke3)
        }
        Motif.Countdown -> {
            val rr = r * 1.24f
            drawCircle(ink.line, rr, center, style = k.stroke4)
            val left = 1f - t
            ringArc(ink.live, -90f, 360f * left, rr, k.stroke4)
            dot(ink.live, polar(-90f + 360f * left, rr), 4.2f * u)
            for (i in 0 until 12) {
                val a = i * 30f - 90f
                drawLine(ink.muted, polar(a, r * 1.42f), polar(a, r * (if (i % 3 == 0) 1.54f else 1.49f)), 1.6f * u, StrokeCap.Round, alpha = 0.55f)
            }
        }
        Motif.Wave -> for (i in 0 until 30) {
            val a = i * 12f - 90f
            val v = (0.5f + 0.5f * sin(TAU * 2f * t + i * 0.75f)) * (0.55f + 0.45f * sin(TAU * t + i * 1.3f))
            val len = u * (5f + 20f * abs(v))
            drawLine(ink.live, polar(a, r * 1.16f), polar(a, r * 1.16f + len), 3f * u, StrokeCap.Round, alpha = 0.35f + 0.6f * abs(v))
        }
        Motif.Cards -> {
            val y0 = center.y + r * 1.42f
            val span = r * 1.45f
            dot(ink.muted, Offset(center.x - span, y0), 4f * u, 0.8f, halo = false)
            dot(ink.muted, Offset(center.x + span, y0), 4f * u, 0.8f, halo = false)
            val w = 34f * u
            val h = 22f * u
            for (i in 0 until 2) {
                val q = smooth(frac(t + i / 2f) * 1.25f)
                val x = center.x - span + 2f * span * q
                val y = y0 - sin(PI.toFloat() * q) * r * 0.34f
                val a = sin(PI.toFloat() * q)
                val tl = Offset(x - w / 2, y - h / 2)
                drawRoundRect(ink.raised, tl, Size(w, h), CornerRadius(6f * u), alpha = a)
                drawRoundRect(ink.live, tl, Size(w, h), CornerRadius(6f * u), alpha = a, style = k.hair)
                drawLine(ink.live, Offset(tl.x + 7f * u, y - 3f * u), Offset(tl.x + w - 9f * u, y - 3f * u), 2.2f * u, StrokeCap.Round, alpha = a)
                drawLine(ink.muted, Offset(tl.x + 7f * u, y + 4f * u), Offset(tl.x + w * 0.55f, y + 4f * u), 2.2f * u, StrokeCap.Round, alpha = a)
            }
        }
        Motif.Terminal -> {
            val w = r * 2.5f
            val h = r * 0.5f
            val tl = Offset(center.x - w / 2, center.y + r * 1.16f)
            drawRoundRect(ink.raised, tl, Size(w, h), CornerRadius(8f * u))
            drawRoundRect(ink.line, tl, Size(w, h), CornerRadius(8f * u), style = k.hair)
            val lineH = h / 3.2f
            val widths = TERM_WIDTHS
            var cursorX = tl.x + 12f * u
            var cursorY = tl.y + lineH * 0.9f
            for (i in widths.indices) {
                val p = clamp01(t * 3.4f - i * 0.95f)
                if (p <= 0f) break
                val y = tl.y + lineH * (0.9f + i * 1.1f)
                val x0 = tl.x + 12f * u
                // prompt chevron, then the typed line
                drawLine(ink.live, Offset(x0, y - 2.5f * u), Offset(x0 + 3f * u, y), 1.6f * u, StrokeCap.Round)
                drawLine(ink.live, Offset(x0 + 3f * u, y), Offset(x0, y + 2.5f * u), 1.6f * u, StrokeCap.Round)
                val end = x0 + 9f * u + (w - 30f * u) * widths[i] * p
                drawLine(if (i == widths.lastIndex) ink.live else ink.muted, Offset(x0 + 9f * u, y), Offset(end, y), 2.4f * u, StrokeCap.Round)
                cursorX = end + 4f * u
                cursorY = y
            }
            if (frac(t * 5f) < 0.55f) drawRect(ink.text, Offset(cursorX, cursorY - 3.5f * u), Size(4f * u, 7f * u), alpha = 0.8f)
        }
        Motif.Home -> for (i in 0 until 6) {
            val a = i * 60f - 90f
            val b = bump(frac(t - i / 6f), 0f, 0.3f)
            val p = polar(a, r * 1.46f)
            drawLine(ink.live, polar(a, r * 1.1f), polar(a, r * 1.38f), 1.6f * u, StrokeCap.Round, alpha = 0.15f + 0.6f * b)
            drawCircle(ink.raised, 8f * u, p)
            drawCircle(ink.line, 8f * u, p, style = k.hair)
            dot(ink.live, p, (2.6f + 1.6f * b) * u, 0.35f + 0.65f * b, halo = b > 0.05f)
        }
        Motif.Radar -> {
            drawCircle(ink.line, r * 1.3f, center, style = k.hair)
            drawCircle(ink.line, r * 1.62f, center, style = k.hair)
            val a = 360f * t - 90f
            val blip = 28f
            val since = frac((a - blip) / 360f + 2f)
            dot(ink.live, polar(blip, r * 1.46f), 4.2f * u, 0.25f + 0.75f * clamp01(1f - since * 2.2f))
        }
        Motif.Batteries -> {
            val fade = clamp01((1f - t) / 0.12f)
            for (i in 0 until 3) {
                val rr = r * (1.2f + i * 0.17f)
                drawCircle(ink.line, rr, center, style = k.stroke4)
                val f = BATTERY_LEVELS[i] * smooth((t - i * 0.08f) / 0.45f)
                if (f > 0f) ringArc(if (i == 2) ink.warn else ink.live, -90f, 360f * f, rr, k.stroke4, fade)
            }
        }
        Motif.Sparkle -> for (i in SPARKS.indices step 2) {
            val p = polar(SPARKS[i], r * SPARKS[i + 1])
            val s = 0.5f + 0.5f * sin(TAU * t + i * 0.9f)
            val len = (3f + 8f * s) * u
            val a = 0.3f + 0.7f * s
            drawLine(ink.live, Offset(p.x, p.y - len), Offset(p.x, p.y + len), 2f * u, StrokeCap.Round, alpha = a)
            drawLine(ink.live, Offset(p.x - len, p.y), Offset(p.x + len, p.y), 2f * u, StrokeCap.Round, alpha = a)
        }
        Motif.Quiet -> {
            val back = clamp01((t - 0.82f) / 0.14f)
            for (i in 0 until 8) {
                val p = polar(i * 45f - 90f, r * 1.44f)
                if (i == 2) { dot(ink.live, p, 4.6f * u); continue } // the one that's allowed through
                val d = smooth((t - i * 0.05f) * 3f) * (1f - back)
                drawCircle(ink.text, 3.6f * u, p, alpha = 1f - 0.82f * d)
            }
        }
        Motif.Shutter -> {
            val flash = bump(t, 0.16f, 0.16f)
            if (flash > 0f) {
                drawCircle(ink.text, r * 0.88f, center, alpha = 0.28f * flash)
                drawCircle(ink.text, r * (1.05f + 0.2f * flash), center, alpha = 0.5f * flash, style = k.stroke3)
            }
            val q = smooth((t - 0.26f) / 0.42f)
            if (q > 0f) {
                val a = clamp01((1f - t) / 0.1f)
                val s = 0.35f + 0.65f * q
                val w = 40f * u * s
                val h = 30f * u * s
                val x = center.x + r * 1.18f * q
                val y = center.y + r * 1.12f * q
                val tl = Offset(x - w / 2, y - h / 2)
                drawRoundRect(ink.raised, tl, Size(w, h), CornerRadius(5f * u), alpha = a)
                drawRoundRect(ink.live, tl, Size(w, h), CornerRadius(5f * u), alpha = a, style = k.hair)
                drawCircle(ink.live, 3f * u * s, Offset(x + w * 0.22f, y - h * 0.18f), alpha = a)
            }
        }
        Motif.Link -> {
            val rr = r * 1.42f
            drawCircle(ink.line, rr, center, style = k.hair)
            val a = 360f * t - 90f
            for (i in 0 until 3) {
                val na = i * 120f - 90f
                val near = clamp01(1f - abs(frac((a - na) / 360f + 2.5f) - 0.5f) * 360f / 30f)
                val p = polar(na, rr)
                drawCircle(ink.raised, 10f * u, p)
                drawCircle(if (near > 0f) ink.live else ink.line, 10f * u, p, style = k.hair, alpha = 0.5f + 0.5f * near)
                drawCircle(ink.live, 3f * u, p, alpha = 0.4f + 0.6f * near)
            }
            dot(ink.live, polar(a, rr), 3.4f * u)
        }
        Motif.Spin -> {
            val a = 360f * t
            ringArc(ink.live, a - 90f, 70f, r * 1.3f, k.stroke4)
            ringArc(ink.live, a + 90f, 70f, r * 1.3f, k.stroke4, 0.55f)
            for (i in 0 until 3) dot(ink.muted, polar(i * 120f - 30f, r * 1.58f), 3f * u, 0.7f, halo = false)
        }
        Motif.Swap -> {
            val span = r * 1.45f
            val l = Offset(center.x - span, center.y)
            val rt = Offset(center.x + span, center.y)
            drawCircle(ink.raised, 11f * u, l); drawCircle(ink.line, 11f * u, l, style = k.hair)
            drawCircle(ink.raised, 11f * u, rt); drawCircle(ink.line, 11f * u, rt, style = k.hair)
            val q = smooth(t / 0.7f)
            val lift = sin(PI.toFloat() * q) * span
            val x = center.x - span + 2f * span * q
            dot(ink.live, Offset(x, center.y - lift), 4f * u)
            dot(ink.text, Offset(center.x + span - 2f * span * q, center.y + lift), 4f * u)
        }
        Motif.Pointer -> {
            for (i in 7 downTo 0) {
                val tt = t - i * 0.014f
                val th = TAU * tt
                val rr = r * (1.4f + 0.12f * sin(3f * th))
                val p = Offset(center.x + rr * cos(th), center.y + rr * sin(th))
                if (i == 0) dot(ink.live, p, 4.4f * u) else drawCircle(ink.live, (3.6f - i * 0.35f) * u, p, alpha = 0.5f * (1f - i / 8f))
            }
            val tap = frac(t * 2f)
            if (tap < 0.3f) {
                val th = TAU * (floor(t * 2f) / 2f + 0.05f)
                val rr = r * (1.4f + 0.12f * sin(3f * th))
                drawCircle(ink.live, (6f + 40f * tap) * u, Offset(center.x + rr * cos(th), center.y + rr * sin(th)),
                    alpha = (1f - tap / 0.3f) * 0.6f, style = k.hair)
            }
        }
        Motif.Stream -> {
            val span = r * 1.52f
            val pw = 20f * u
            val ph = 32f * u
            val sw = 36f * u
            val sh = 26f * u
            drawRoundRect(ink.raised, Offset(center.x - span - pw / 2, center.y - ph / 2), Size(pw, ph), CornerRadius(5f * u))
            drawRoundRect(ink.line, Offset(center.x - span - pw / 2, center.y - ph / 2), Size(pw, ph), CornerRadius(5f * u), style = k.hair)
            drawRoundRect(ink.raised, Offset(center.x + span - sw / 2, center.y - sh / 2), Size(sw, sh), CornerRadius(4f * u))
            drawRoundRect(ink.line, Offset(center.x + span - sw / 2, center.y - sh / 2), Size(sw, sh), CornerRadius(4f * u), style = k.hair)
            val from = center.x - span + pw / 2 + 4f * u
            val to = center.x + span - sw / 2 - 4f * u
            for (i in 0 until 4) {
                val q = frac(t * 2f + i / 4f)
                val x = from + (to - from) * q
                if (abs(x - center.x) < r * 1.08f) continue
                dot(ink.live, Offset(x, center.y), 2.6f * u, sin(PI.toFloat() * q).coerceAtLeast(0.2f), halo = false)
            }
        }
    }
}

private val MOTIF_NAMES = Motif.entries.associateBy { it.name.lowercase() }
private val TERM_WIDTHS = floatArrayOf(0.62f, 0.42f, 0.74f)
private val BATTERY_LEVELS = floatArrayOf(0.92f, 0.66f, 0.28f)
/** Sparkle positions: angle (deg), radius (× ring radius) pairs. */
private val SPARKS = floatArrayOf(-62f, 1.42f, 18f, 1.55f, 112f, 1.38f, 196f, 1.52f, 252f, 1.62f)
