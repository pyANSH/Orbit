// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import android.text.format.DateFormat
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.Animatable
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.waitForUpOrCancellation
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.calculateEndPadding
import androidx.compose.foundation.layout.calculateStartPadding
import androidx.compose.foundation.layout.displayCutout
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.PointerEventTimeoutCancellationException
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.paneTitle
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import dev.orbit.launcher.home.Glance
import dev.orbit.launcher.home.GlanceTap
import dev.orbit.launcher.home.OrbitLink
import dev.orbit.launcher.home.clockText
import dev.orbit.launcher.home.dateText
import dev.orbit.launcher.home.rememberNow
import dev.orbit.launcher.settings.ClockStyle
import dev.orbit.launcher.ui.Glyph
import dev.orbit.launcher.ui.IconButton48
import dev.orbit.launcher.ui.iconByName
import dev.orbit.launcher.ui.pressable
import dev.orbit.launcher.ui.rememberHaptics
import dev.orbit.shared.Deck
import dev.orbit.shared.DeckAction
import dev.orbit.shared.DeckLimit
import dev.orbit.shared.DeckLimits
import dev.orbit.shared.DeckMedia
import dev.orbit.shared.DeckShortcut
import dev.orbit.shared.DeckSnapshot
import dev.orbit.shared.MediaControl
import dev.orbit.shared.R
import dev.orbit.shared.RunCommands
import dev.orbit.shared.RunTone
import dev.orbit.ui.DarkColors
import dev.orbit.ui.Geist
import dev.orbit.ui.Orbit
import dev.orbit.ui.OrbitSprings
import dev.orbit.ui.OrbitThemeBase
import dev.orbit.ui.Tabular
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.cos

/** The sideways deck's own colours: it is a lit panel on black whatever the wallpaper, like a hardware deck. */
private object Panel {
    val bg = Color(0xFF09090B)
    val key = Color(0xFF1C1C20)
    val button = Color(0xFF2C2C32)
    val off = Color(0xFF27272A)
    val text = Color(0xFFFAFAFA)
    val muted = Color(0xFFA1A1AA)
    val ok = Color(0xFF34D399)
    val warn = Color(0xFFEAB308)
    val bad = Color(0xFFEF4444)
    val ask = Color(0xFF33270A)
    val low = Color(0xFFA78BFA)
    val mid = Color(0xFFE879F9)
    val high = Color(0xFFFB7185)
}

/** The deck is drawn to one picture of 860 × 410 units: everything keeps its proportions on any phone. */
@Immutable
private class Units(val u: Float, private val textScale: Float) {
    fun dp(n: Float): Dp = (n * u).dp
    fun dp(n: Int): Dp = (n * u).dp

    /** Text in the same units, never too small to read; a larger font size in Android's settings counts as far as the keys have room. */
    fun text(n: Float, weight: FontWeight = FontWeight.Normal, color: Color = Panel.text): TextStyle {
        val size = maxOf(n * u, 10f) * textScale
        return TextStyle(fontFamily = Geist, fontWeight = weight, fontSize = size.sp, lineHeight = (size * 1.25f).sp, color = color)
    }
}

const val DECK_KEYS = 12
private const val COLUMNS = 4

/**
 * The phone on its side: what plays on the left, twelve keys in the middle, the agents and their limits on the right.
 * [live]: nothing lies over it, so it may move. Everything moves on one slow tick ([PixelLoops.FRAME_MS]) that stops
 * with the screen, under another page and with animations off.
 */
@Composable
fun SidewaysDeck(state: DeckState, client: DeckClient, clock: ClockStyle, pictures: DeckPictures, live: Boolean, onSettings: () -> Unit, modifier: Modifier = Modifier) {
    OrbitThemeBase(DarkColors) {
        val reduced = Orbit.reducedMotion
        val lifecycle = LocalLifecycleOwner.current
        val frame = remember { mutableIntStateOf(PixelLoops.STILL) }
        var moving by remember { mutableStateOf(false) }
        LaunchedEffect(lifecycle, live, reduced) {
            if (!live || reduced) return@LaunchedEffect
            lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
                moving = true
                try { while (true) { delay(PixelLoops.FRAME_MS); frame.intValue++ } } finally { moving = false }
            }
        }
        BoxWithConstraints(
            modifier.fillMaxSize().background(Panel.bg).semantics { paneTitle = "Deck" }
                .pointerInput(Unit) { detectTapGestures { } }, // what is beside a key is the deck, not the page under it
        ) {
            val density = LocalDensity.current
            val dir = LocalLayoutDirection.current
            val u = minOf(maxWidth.value / 860f, maxHeight.value / 410f)
            // fontScale is taken out of sp and put back in up to 1.15: past that a key's name no longer fits its key
            val units = remember(u, density.fontScale) { Units(u, density.fontScale.coerceIn(0.85f, 1.15f) / density.fontScale) }
            val cut = WindowInsets.displayCutout.asPaddingValues()
            val side = units.dp(26)
            val edge = units.dp(18)
            val pad = PaddingValues(
                start = maxOf(side, cut.calculateStartPadding(dir) + 8.dp), end = maxOf(side, cut.calculateEndPadding(dir) + 8.dp),
                top = maxOf(edge, cut.calculateTopPadding()), bottom = maxOf(edge, cut.calculateBottomPadding()),
            )
            val s = state.snapshot
            val ready = state.link == OrbitLink.Ready && s != null && s.ok
            val column = maxOf(units.dp(176), 150.dp) // three 48 dp buttons side by side
            Row(Modifier.fillMaxSize().padding(pad), horizontalArrangement = Arrangement.spacedBy(edge)) {
                val media = if (ready) s?.media?.firstOrNull() else null
                Column(Modifier.width(column).fillMaxHeight()) {
                    if (media != null) Playing(media, client, units, frame::intValue, moving) else Quiet(clock, units, frame::intValue)
                }
                Box(Modifier.weight(1f).fillMaxHeight()) {
                    if (ready) Keys(s.shortcuts, client, pictures, units, frame::intValue, moving)
                    else Trouble(state, client)
                }
                Column(Modifier.width(column).fillMaxHeight()) {
                    Box(Modifier.weight(1f).fillMaxWidth()) {
                        if (pictures.editing) Editing(pictures, units, onSettings) else {
                            Limits(if (ready) s?.limits.orEmpty() else emptyList(), units, ready)
                            IconButton48(R.drawable.ic_edit, "Change the keys' pictures", { pictures.editing = true },
                                Modifier.align(Alignment.TopEnd).offset(16.dp, (-15).dp), tint = Panel.muted, size = 15.dp)
                        }
                    }
                    if (ready) AgentsCard(s, client, units, frame::intValue)
                }
            }
            val open = pictures.sheetFor
            if (open != null) PictureSheet(open, s?.shortcuts?.firstOrNull { it.id == open }?.title.orEmpty(), pictures, units, frame::intValue)
        }
    }
}

/** Orbit can't be asked, or has nothing to ask about: one sentence and one button where the keys would be. */
@Composable
private fun Trouble(state: DeckState, client: DeckClient) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val line = Glance.line(state.link, state.snapshot?.copy(agentsWaiting = 0))
    val retry = state.link == OrbitLink.Ready && state.snapshot?.state == Deck.UNREACHABLE
    Notice(line.text, if (retry) "Try again" else line.button) {
        when {
            retry -> scope.launch { client.run(DeckAction(type = Deck.REFRESH)) }
            line.tap == GlanceTap.GetOrbit -> client.getOrbit(context)
            else -> client.openOrbit(context)
        }
    }
}

// ---- what plays ----

@Composable
private fun androidx.compose.foundation.layout.ColumnScope.Playing(m: DeckMedia, client: DeckClient, units: Units, frame: () -> Int, moving: Boolean) {
    val scope = rememberCoroutineScope()
    var problem by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(problem) { if (problem != null) { delay(4500); problem = null } }
    fun control(action: String) { scope.launch { controlMedia(client, m, action)?.let { problem = it } } }

    val art = rememberArt(m.art)
    val cover = Modifier.fillMaxWidth().height(units.dp(104)).clip(RoundedCornerShape(units.dp(16)))
    if (art != null) Image(art.image, null, cover, contentScale = ContentScale.Crop) else PixelPicture(44, 28, frame, cover, PixelLoops::sun)
    Column(Modifier.padding(top = units.dp(10)).semantics(mergeDescendants = true) { }) {
        Text(m.title.ifBlank { m.app.ifBlank { "Playing" } }, style = units.text(15f, FontWeight.SemiBold), maxLines = 1, overflow = TextOverflow.Ellipsis)
        val wrong = problem
        Text(wrong ?: listOf(m.artist, m.device).filter { it.isNotBlank() }.joinToString(" · "), style = units.text(12f, color = if (wrong != null) Panel.high else Panel.muted),
            maxLines = if (wrong != null) 2 else 1, overflow = TextOverflow.Ellipsis, modifier = if (wrong != null) Modifier.semantics { liveRegion = LiveRegionMode.Polite } else Modifier)
    }
    Spacer(Modifier.weight(1f))
    Bands(m, client, units, frame, moving)
    Progress(m, units, moving)
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
        IconButton48(R.drawable.ic_previous, "Previous track", { control(MediaControl.PREVIOUS) }, tint = Panel.text, size = units.dp(20), enabled = m.canPrev)
        PlayPause(m.playing, Panel.text, Panel.bg, size = maxOf(units.dp(54), 48.dp)) { control(MediaControl.PLAY_PAUSE) }
        IconButton48(R.drawable.ic_next, "Next track", { control(MediaControl.NEXT) }, tint = Panel.text, size = units.dp(20), enabled = m.canNext)
    }
}

/** Nothing plays: the time, under the sun the covers stand in for. */
@Composable
private fun androidx.compose.foundation.layout.ColumnScope.Quiet(clock: ClockStyle, units: Units, frame: () -> Int) {
    val now = rememberNow()
    val (time, half) = clockText(now, clock.is24(DateFormat.is24HourFormat(LocalContext.current)))
    PixelPicture(44, 28, frame, Modifier.fillMaxWidth().height(units.dp(104)).clip(RoundedCornerShape(units.dp(16))), PixelLoops::sun)
    Column(Modifier.padding(top = units.dp(14)).clearAndSetSemantics { contentDescription = "$time $half, ${dateText(now)}. Nothing is playing." }) {
        Row {
            Text(time, style = units.text(46f, FontWeight.Medium).merge(Tabular), maxLines = 1, softWrap = false, modifier = Modifier.alignByBaseline())
            if (half.isNotEmpty()) Text(half, style = units.text(14f, color = Panel.muted), modifier = Modifier.alignByBaseline().padding(start = units.dp(6)))
        }
        Text(dateText(now), style = units.text(12f, color = Panel.muted), maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
    Spacer(Modifier.weight(1f))
    Canvas(Modifier.fillMaxWidth().height(units.dp(62))) { bands { 0f } }
    Text("Nothing playing", style = units.text(12f, color = Panel.muted), modifier = Modifier.padding(top = units.dp(10)).clearAndSetSemantics { })
}

/** The equalizer: the player's real levels when its PC can measure them, a made-up dance when it can't, a line while paused. */
@Composable
private fun Bands(m: DeckMedia, client: DeckClient, units: Units, frame: () -> Int, moving: Boolean) {
    val levels = remember { FloatArray(dev.orbit.shared.DeckBands.COUNT) { i -> if (m.playing) Equalizer.decorative(i, PixelLoops.STILL) else 0f } }
    val drawn = remember { mutableIntStateOf(0) }
    val heard = remember { arrayOfNulls<FloatArray>(1) }
    LaunchedEffect(moving, m.id, m.playing) {
        heard[0] = null
        if (!moving || !m.playing || m.kind != "pc") return@LaunchedEffect
        var silent = 0
        while (true) {
            val b = client.bands()
            heard[0] = b
            silent = if (b == null) silent + 1 else 0
            // No levels for a while: this PC has none to give. Keep asking, slowly; it may start to.
            delay(if (silent > 50) 1_000L else PixelLoops.FRAME_MS)
        }
    }
    LaunchedEffect(moving, m.playing) {
        if (!moving) {
            // Standing still: one frame of a song, or the line of a pause.
            for (i in levels.indices) levels[i] = if (m.playing) Equalizer.decorative(i, PixelLoops.STILL) else 0f
            drawn.intValue++
        } else snapshotFlow(frame).collect { t ->
            val before = levels.sumOf { Equalizer.blocks(it) }
            val real = heard[0]
            Equalizer.ease(levels) { i -> if (!m.playing) 0f else real?.get(i) ?: Equalizer.decorative(i, t) }
            if (m.playing || levels.sumOf { Equalizer.blocks(it) } != before) drawn.intValue++
        }
    }
    Canvas(Modifier.fillMaxWidth().height(units.dp(62))) { drawn.intValue; bands { levels[it] } }
}

/** 16 columns of blocks on a grid of 352 × 124. */
private fun androidx.compose.ui.graphics.drawscope.DrawScope.bands(level: (Int) -> Float) {
    val sx = size.width / 352f
    val sy = size.height / 124f
    for (i in 0 until 16) for (y in 0 until Equalizer.blocks(level(i)))
        drawRect(if (y > 8) Panel.high else if (y > 5) Panel.mid else Panel.low, Offset((i * 22 + 2) * sx, (124 - y * 11 - 9) * sy), Size(17 * sx, 8 * sy))
}

@Composable
private fun Progress(m: DeckMedia, units: Units, moving: Boolean) {
    val duration = m.durationMs?.takeIf { it > 0 }
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(m.playing, m.at, moving) {
        now = System.currentTimeMillis()
        while (m.playing && moving) { delay(1_000); now = System.currentTimeMillis() }
    }
    val at = if (duration != null) position(m, now) else null
    Box(
        Modifier.padding(top = units.dp(10), bottom = units.dp(8)).fillMaxWidth().height(maxOf(units.dp(3), 2.dp))
            .then(if (at != null && duration != null) Modifier.semantics { contentDescription = "${MediaControl.clock(at)} of ${MediaControl.clock(duration)}" } else Modifier)
            .drawBehind {
                val r = CornerRadius(size.height / 2)
                drawRoundRect(Panel.off, cornerRadius = r)
                if (at != null && duration != null) drawRoundRect(Panel.text, size = Size(size.width * (at.toFloat() / duration).coerceIn(0f, 1f), size.height), cornerRadius = r)
            },
    )
}

// ---- the keys ----

@Composable
private fun Keys(shortcuts: List<DeckShortcut>, client: DeckClient, pictures: DeckPictures, units: Units, frame: () -> Int, moving: Boolean) {
    val context = LocalContext.current
    val gap = units.dp(10)
    Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.spacedBy(gap)) {
        for (row in 0 until DECK_KEYS / COLUMNS) Row(Modifier.weight(1f).fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(gap)) {
            for (i in row * COLUMNS until (row + 1) * COLUMNS) {
                val s = shortcuts.getOrNull(i)
                val place = Modifier.weight(1f).fillMaxHeight()
                if (s != null) key(s.id) { DeckKey(s, client, pictures, units, frame, moving, place) }
                // The first free place says what it is for; the rest stay quiet.
                else key(i) { AddKey(units, loud = i == shortcuts.size, place) { client.openOrbit(context) } }
            }
        }
    }
}

/** A key's face: the panel and the light on its upper edge. */
private fun Modifier.face(units: Units): Modifier {
    val shape = RoundedCornerShape(units.dp(18))
    return clip(shape).background(Panel.key).border(units.dp(1), Brush.verticalGradient(0f to Color(0x14FFFFFF), 0.25f to Color.Transparent), shape)
}

@Composable
private fun AddKey(units: Units, loud: Boolean, modifier: Modifier, onClick: () -> Unit) {
    Box(modifier.alpha(if (loud) 1f else 0.45f).pressable(onClick = onClick).clearAndSetSemantics { role = Role.Button; contentDescription = "Add a key in Orbithread"; onClick { onClick(); true } }.face(units)) {
        Glyph(R.drawable.ic_plus, Panel.muted, units.dp(28), Modifier.align(Alignment.Center).offset(y = -units.dp(9)))
        Text("Add key", style = units.text(12.5f, FontWeight.Medium, Panel.muted).copy(textAlign = TextAlign.Center), maxLines = 1,
            modifier = Modifier.align(Alignment.BottomCenter).fillMaxWidth().padding(horizontal = units.dp(6), vertical = units.dp(8)))
    }
}

/**
 * One key. Its rules are [TileControl]'s, shared with the upright deck; here the result is a ring of light around the
 * key, and words in place of its name when there is something to say. A long press on a key that runs on the tap opens
 * its picture sheet; on one that runs after a hold the hold is taken, so its picture is reached with the pencil.
 */
@Composable
private fun DeckKey(s: DeckShortcut, client: DeckClient, pictures: DeckPictures, units: Units, frame: () -> Int, moving: Boolean, modifier: Modifier) {
    val scope = rememberCoroutineScope()
    val haptics = rememberHaptics()
    val reduced = Orbit.reducedMotion
    val tile = rememberTile(s, client)
    val state = tile.state
    val press = remember { Animatable(1f) }
    val editing = pictures.editing
    val pulses = (tile.runs || state is TileState.Running) && !editing
    val ring by animateColorAsState(
        when {
            editing -> Panel.text.copy(alpha = 0.45f)
            pulses -> Panel.text
            state is TileState.Done || (state as? TileState.Ended)?.ok == true -> Panel.ok
            state is TileState.Failed || state is TileState.Ended -> Panel.bad
            state is TileState.Undo -> Panel.warn
            state is TileState.Holding -> Panel.bad
            else -> Color.Transparent
        }, if (reduced) OrbitSprings.reduced() else OrbitSprings.snappy(), label = "ring",
    )
    val corner = units.dp(18)
    BoxWithConstraints(
        modifier.graphicsLayer { scaleX = press.value; scaleY = press.value; alpha = if (s.available || state !is TileState.Idle || editing) 1f else 0.5f }
            .face(units)
            .drawWithContent {
                drawContent()
                // Over the picture and the label: the light runs along the key's edge.
                val stroke = units.dp(2.5f).toPx()
                // .7 s bright to dim and back, on the same tick as everything else
                val glow = if (pulses && moving) 0.25f + 0.75f * abs(cos(frame() * PixelLoops.FRAME_MS / 700f * Math.PI.toFloat() / 2)) else 1f
                if (ring.alpha > 0f) drawRoundRect(ring.copy(alpha = ring.alpha * glow), Offset(stroke / 2, stroke / 2), Size(size.width - stroke, size.height - stroke), CornerRadius(corner.toPx() - stroke / 2), Stroke(stroke))
            }
            .then(
                if (editing) Modifier.semantics(mergeDescendants = true) { role = Role.Button; onClick("Change its picture") { pictures.open(s.id); true } }
                else Modifier.tileSemantics(tile).semantics { customActions = listOf(CustomAccessibilityAction("Change its picture") { pictures.open(s.id); true }) },
            )
            .pointerInput(tile, s.hold) {
                awaitEachGesture {
                    awaitFirstDown(requireUnconsumed = false)
                    if (tile.state is TileState.Undo) return@awaitEachGesture // the key is the Undo button now
                    val choosing = pictures.editing
                    haptics.press()
                    if (!reduced) scope.launch { press.animateTo(0.94f, OrbitSprings.snappy()) }
                    if (!choosing) tile.down()
                    var tap = false
                    var long = false
                    if (choosing || s.hold) tap = waitForUpOrCancellation() != null
                    else try {
                        tap = withTimeout(viewConfiguration.longPressTimeoutMillis) { waitForUpOrCancellation() } != null
                    } catch (_: PointerEventTimeoutCancellationException) {
                        long = true
                        haptics.long()
                        pictures.open(s.id)
                        // The finger is still down: what it does until it lifts belongs to no key.
                        do { val e = awaitPointerEvent(); e.changes.forEach { it.consume() } } while (e.changes.any { it.pressed })
                    }
                    scope.launch { press.animateTo(1f, if (reduced) OrbitSprings.reduced() else OrbitSprings.snappy()) }
                    when {
                        long -> Unit
                        choosing -> if (tap) pictures.open(s.id)
                        else -> tile.up(tap)
                    }
                }
            },
    ) {
        val choice = pictures.choices[s.id]
        val loop = PixelLoops.Loop.of(choice)
        val file = remember(choice) { if (loop == null) pictures.file(choice) else null }
        val drawable = rememberPicture(file, constraints.maxWidth, constraints.maxHeight)
        val pictured = loop != null || drawable != null
        when {
            loop != null -> PixelPicture(26, 24, frame, Modifier.fillMaxSize()) { g, t -> PixelLoops.draw(loop, g, t) }
            drawable != null -> PictureView(drawable, moving, Modifier.fillMaxSize())
        }
        if (state is TileState.Holding) Canvas(Modifier.fillMaxSize()) {
            // The hold fills the key from the foot: full means it runs.
            val h = size.height * TileMachine.holdProgress(state, tile.now)
            drawRect(Panel.bad.copy(alpha = 0.45f), Offset(0f, size.height - h), Size(size.width, h))
        }
        val answer = state is TileState.Done || state is TileState.Failed || state is TileState.Undo || state is TileState.Ended
        val glyph = when {
            state is TileState.Done || (state as? TileState.Ended)?.ok == true -> R.drawable.ic_check
            state is TileState.Failed || state is TileState.Ended -> R.drawable.ic_alert
            pictured || state is TileState.Undo -> null
            else -> iconByName(s.icon)
        }
        if (glyph != null && !(answer && pictured)) Glyph(
            glyph, when { state is TileState.Failed || (state as? TileState.Ended)?.ok == false -> Panel.high; answer -> Panel.ok; s.destructive -> Panel.high; else -> Panel.text },
            units.dp(28), Modifier.align(Alignment.Center).offset(y = -units.dp(if (answer) 22 else 9)),
        )
        Column(
            Modifier.align(Alignment.BottomCenter).fillMaxWidth()
                .then(if (pictured) Modifier.background(Brush.verticalGradient(0f to Color.Transparent, 0.6f to Color(0xCC000000), 1f to Color(0xCC000000))) else Modifier)
                .padding(start = units.dp(6), end = units.dp(6), top = units.dp(16), bottom = units.dp(8)),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            val says = answer || state is TileState.Holding || state is TileState.Hint
            val failed = state is TileState.Failed || (state as? TileState.Ended)?.ok == false
            WordsThatFit(if (says && tile.line.isNotBlank()) tile.line else s.title,
                units.text(if (answer) 11.5f else 12.5f, FontWeight.Medium, if (failed) Panel.high else Panel.text).copy(textAlign = TextAlign.Center), maxLines = if (answer) 3 else 2)
            // How the command's last run went, when it didn't go well: worth a word even long after.
            val tone = RunCommands.tone(s.run)
            if (state is TileState.Idle && (tone == RunTone.Failed || tone == RunTone.Warn)) Text(tile.line, style = units.text(10.5f, color = if (tone == RunTone.Failed) Panel.high else Panel.warn).copy(textAlign = TextAlign.Center),
                maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (state is TileState.Undo) Box(
            Modifier.align(Alignment.TopCenter).heightIn(min = 48.dp).fillMaxWidth().pressable { tile.undo() }.semantics { role = Role.Button; contentDescription = "Undo ${s.title}" },
            contentAlignment = Alignment.Center,
        ) {
            val left = TileMachine.undoLeft(state, tile.now)
            Text("Undo", style = units.text(13f, FontWeight.SemiBold, Panel.bg), modifier = Modifier.clip(RoundedCornerShape(999.dp)).background(Panel.text).drawWithContent {
                drawContent()
                drawRect(Panel.bg.copy(alpha = 0.25f), Offset(size.width * left, 0f), Size(size.width * (1 - left), size.height))
            }.padding(horizontal = units.dp(16), vertical = units.dp(7)))
        }
    }
}

// ---- limits and agents ----

/** A key's words, a little smaller when the longest one is wider than the key: it would break in the middle. */
@Composable
private fun WordsThatFit(text: String, style: androidx.compose.ui.text.TextStyle, maxLines: Int) {
    val measurer = androidx.compose.ui.text.rememberTextMeasurer()
    BoxWithConstraints(contentAlignment = Alignment.Center) {
        val room = constraints.maxWidth
        val fit = remember(text, style, room) {
            val longest = text.split(' ').maxOfOrNull { measurer.measure(it, style, maxLines = 1, softWrap = false).size.width } ?: 0
            if (longest <= room) style else style.copy(fontSize = style.fontSize * (room * 0.98f / longest).coerceAtLeast(0.7f))
        }
        Text(text, style = fit, maxLines = maxLines, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun Limits(limits: List<DeckLimit>, units: Units, ready: Boolean) {
    var now by remember { mutableLongStateOf(System.currentTimeMillis() / 1000) }
    // A reset can pass while the deck lies there: the limit then goes, rather than claim an old number.
    LaunchedEffect(limits) { while (true) { now = System.currentTimeMillis() / 1000; delay(20_000) } }
    val shown = remember(limits, now) { DeckLimits.clean(limits, now) }
    if (shown.isEmpty()) {
        if (ready) Text(LimitWords.NONE, style = units.text(12f, color = Panel.muted), modifier = Modifier.padding(end = 30.dp))
        return
    }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = units.dp(12)), verticalArrangement = Arrangement.spacedBy(units.dp(14))) {
        shown.forEachIndexed { n, l ->
            Column(verticalArrangement = Arrangement.spacedBy(units.dp(8))) {
                Text(l.name, style = units.text(13f, FontWeight.SemiBold), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(end = if (n == 0) 30.dp else 0.dp).semantics { heading() })
                l.windows.forEachIndexed { i, w ->
                    val tone = LimitWords.tone(w.used)
                    // Under the first, which starts over soonest, and under any that is nearly used up.
                    val resets = if (i == 0 || tone != LimitTone.Fine) LimitWords.resets(w.resetsAt, now) else ""
                    Column(Modifier.clearAndSetSemantics { contentDescription = "${l.name}, ${w.label}: ${w.used} percent used. $resets" }) {
                        Row(Modifier.fillMaxWidth()) {
                            Text(w.label, style = units.text(11.5f, color = Panel.muted), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f).alignByBaseline())
                            Text("${w.used}%", style = units.text(14f, FontWeight.SemiBold).merge(Tabular), modifier = Modifier.alignByBaseline())
                        }
                        val lit = LimitWords.lit(w.used)
                        val on = when (tone) { LimitTone.Fine -> Panel.ok; LimitTone.Near -> Panel.warn; LimitTone.Full -> Panel.bad }
                        Canvas(Modifier.padding(top = units.dp(4)).fillMaxWidth().height(units.dp(9))) {
                            val gap = units.dp(2.5f).toPx()
                            val wide = (size.width - gap * (LimitWords.SEGMENTS - 1)) / LimitWords.SEGMENTS
                            for (k in 0 until LimitWords.SEGMENTS) drawRoundRect(if (k < lit) on else Panel.off, Offset(k * (wide + gap), 0f), Size(wide, size.height), CornerRadius(units.dp(2).toPx()))
                        }
                        if (resets.isNotEmpty()) Text(resets, style = units.text(11.5f, color = Panel.muted), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = units.dp(4)))
                    }
                }
            }
        }
    }
}

/** The card at the foot: how many agents work, or the question one of them asks, with its answers. */
@Composable
private fun AgentsCard(s: DeckSnapshot, client: DeckClient, units: Units, frame: () -> Int) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val haptics = rememberHaptics()
    val first = s.agents.firstOrNull()
    val asks = first != null || s.agentsWaiting > 0
    var sending by remember(first?.id) { mutableStateOf<Int?>(null) }
    var problem by remember(first?.id) { mutableStateOf<String?>(null) }
    val bg by animateColorAsState(if (asks) Panel.ask else Panel.key, if (Orbit.reducedMotion) OrbitSprings.reduced() else OrbitSprings.smooth(), label = "ask")
    val card = Modifier.fillMaxWidth().clip(RoundedCornerShape(units.dp(18))).background(bg)

    if (!asks) {
        Column(
            Modifier.pressable { client.openOrbit(context) }.then(card).padding(units.dp(12))
                .clearAndSetSemantics { role = Role.Button; contentDescription = "${s.agentsWorking} ${working(s.agentsWorking)}. Open Orbithread"; onClick { client.openOrbit(context); true } },
        ) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text("${s.agentsWorking}", style = units.text(38f, FontWeight.SemiBold).let { it.copy(lineHeight = it.fontSize) }, modifier = Modifier.weight(1f))
                // Nobody at work: the two stand still, half lit.
                val busy = s.agentsWorking > 0
                PixelPicture(PixelLoops.INVADERS_W, PixelLoops.INVADERS_H, if (busy) frame else ({ 0 }), Modifier.size(units.dp(60), units.dp(36)).alpha(if (busy) 1f else 0.35f), PixelLoops::invaders)
            }
            Text(working(s.agentsWorking), style = units.text(12f, color = Panel.muted), modifier = Modifier.padding(top = units.dp(5)))
        }
        return
    }

    fun answer(i: Int) {
        val a = first ?: return
        if (sending != null) return
        sending = i
        problem = null
        haptics.confirm()
        scope.launch {
            val r = client.run(DeckAction(type = Deck.AGENT_ANSWER, id = a.id, value = i))
            when {
                r == null -> problem = "Orbithread didn't answer."
                r.needsOrbit -> client.openOrbit(context, a.id)
                !r.ok -> { haptics.reject(); problem = r.message.ifBlank { "It didn't work." } }
            }
            sending = null
        }
    }
    Column(card.padding(units.dp(12)), verticalArrangement = Arrangement.spacedBy(units.dp(8))) {
        // The question itself opens it in Orbit, where all of it is.
        Column(Modifier.fillMaxWidth().pressable { client.openOrbit(context, first?.id) }.semantics(mergeDescendants = true) { role = Role.Button; liveRegion = LiveRegionMode.Polite }) {
            Text(AskCard.text(first, s.agentsWaiting), style = units.text(12.5f, FontWeight.Medium), maxLines = 4, overflow = TextOverflow.Ellipsis)
            if (!first?.body.isNullOrBlank()) Text(first?.body.orEmpty(), style = units.text(11f, color = Panel.muted), maxLines = 3, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = units.dp(3)))
            if (s.agentsWaiting > 1 && first != null) Text("${s.agentsWaiting - 1} more waiting", style = units.text(11f, color = Panel.muted), maxLines = 1)
        }
        problem?.let { Text(it, style = units.text(11f, color = Panel.high), maxLines = 2, modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite }) }
        val options = AskCard.buttons(first)
        when {
            options.isEmpty() -> AnswerButton("Answer in Orbithread", true, units, Modifier.fillMaxWidth()) { client.openOrbit(context, first?.id) }
            // Two short words side by side; anything longer gets the width.
            options.size == 2 && options.all { it.length <= 9 } -> Row(horizontalArrangement = Arrangement.spacedBy(units.dp(6))) {
                options.forEachIndexed { i, o -> AnswerButton(if (sending == i) "…" else o, i == 0, units, Modifier.weight(1f)) { answer(i) } }
            }
            else -> options.forEachIndexed { i, o -> AnswerButton(if (sending == i) "Sending…" else o, i == 0, units, Modifier.fillMaxWidth()) { answer(i) } }
        }
    }
}

private fun working(n: Int): String = if (n == 1) "agent working" else "agents working"

@Composable
private fun AnswerButton(label: String, first: Boolean, units: Units, modifier: Modifier, onClick: () -> Unit) {
    Box(
        modifier.pressable(onClick = onClick).height(maxOf(units.dp(44), 48.dp)).semantics(mergeDescendants = true) { role = Role.Button }
            .clip(RoundedCornerShape(units.dp(12))).background(if (first) Panel.text else Panel.button).padding(horizontal = units.dp(8)),
        contentAlignment = Alignment.Center,
    ) { Text(label, style = units.text(13f, FontWeight.SemiBold, if (first) Panel.bg else Panel.text).copy(textAlign = TextAlign.Center), maxLines = 2, overflow = TextOverflow.Ellipsis) }
}

// ---- changing a key's picture ----

/** The pencil was pressed: where the limits were, what to do next, and the way to the settings this screen has no other room for. */
@Composable
private fun Editing(pictures: DeckPictures, units: Units, onSettings: () -> Unit) {
    Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(units.dp(8))) {
        Text("Pick a key", style = units.text(13f, FontWeight.SemiBold), modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
        Text("Tap the one whose picture you want to change.", style = units.text(12f, color = Panel.muted))
        AnswerButton("Done", true, units, Modifier.fillMaxWidth()) { pictures.close() }
        AnswerButton("Deck settings", false, units, Modifier.fillMaxWidth()) { pictures.close(); onSettings() }
    }
}

@Composable
private fun PictureSheet(key: String, title: String, pictures: DeckPictures, units: Units, frame: () -> Int) {
    val now = pictures.choices[key]
    val loop = PixelLoops.Loop.of(now)
    Box(
        Modifier.fillMaxSize().background(Color(0xB3000000)).pointerInput(Unit) { detectTapGestures { pictures.close() } }
            .semantics { paneTitle = "Picture for $title" },
        contentAlignment = Alignment.Center,
    ) {
        Column(
            Modifier.width(units.dp(620)).clip(RoundedCornerShape(units.dp(26))).background(Panel.key).pointerInput(Unit) { detectTapGestures { } }
                .padding(start = units.dp(22), end = units.dp(22), bottom = units.dp(22), top = units.dp(10)),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(if (title.isBlank()) "Key picture" else "Picture for $title", style = units.text(16f, FontWeight.SemiBold), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f).semantics { heading() })
                IconButton48(R.drawable.ic_close, "Close", pictures::close, tint = Panel.muted)
            }
            Row(Modifier.padding(top = units.dp(8)), horizontalArrangement = Arrangement.spacedBy(units.dp(10))) {
                val tile = Modifier.weight(1f)
                Choice(if (pictures.copying) "Copying…" else "Photo or GIF", now != null && loop == null, units, tile, { if (!pictures.copying) pictures.pick(key) }) {
                    Glyph(R.drawable.ic_plus, Panel.text, units.dp(26))
                }
                PixelLoops.Loop.entries.forEach { l ->
                    Choice(l.label, loop == l, units, tile, { pictures.choose(key, l) }) { PixelPicture(26, 24, frame, Modifier.fillMaxSize()) { g, t -> PixelLoops.draw(l, g, t) } }
                }
                Choice("None", now == null, units, tile, { pictures.choose(key, null) }) { Glyph(R.drawable.ic_close, Panel.muted, units.dp(22)) }
            }
            val wrong = pictures.problem
            Text(wrong ?: "A GIF, an animated WebP or a still picture, up to 10 MB. It is copied into the launcher and stays on this phone.",
                style = units.text(12f, color = if (wrong != null) Panel.high else Panel.muted), modifier = Modifier.padding(top = units.dp(14)).semantics { if (wrong != null) liveRegion = LiveRegionMode.Assertive })
        }
    }
}

@Composable
private fun Choice(label: String, on: Boolean, units: Units, modifier: Modifier, onClick: () -> Unit, face: @Composable () -> Unit) {
    val shape = RoundedCornerShape(units.dp(16))
    Column(modifier.pressable(onClick = onClick).semantics(mergeDescendants = true) { role = Role.RadioButton; selected = on }, horizontalAlignment = Alignment.CenterHorizontally) {
        Box(Modifier.fillMaxWidth().height(units.dp(84)).clip(shape).background(Panel.button).then(if (on) Modifier.border(units.dp(2.5f), Panel.text, shape) else Modifier), contentAlignment = Alignment.Center) { face() }
        Text(label, style = units.text(12f, FontWeight.Medium, if (on) Panel.text else Panel.muted).copy(textAlign = TextAlign.Center), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = units.dp(6)))
    }
}
