// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import android.os.SystemClock
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandHorizontally
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.animation.shrinkHorizontally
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
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameMillis
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipPath
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.lerp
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
import dev.orbit.ui.Geist
import dev.orbit.ui.MotionKind
import dev.orbit.ui.Orbit
import dev.orbit.ui.OrbitSprings
import dev.orbit.ui.OrbitThemeBase
import dev.orbit.ui.Tabular
import dev.orbit.ui.motion
import kotlin.math.cos
import kotlin.math.hypot
import kotlin.math.roundToInt
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** The sideways deck's own colours: light on black whatever the wallpaper ([DeckColors]). */
private object Panel {
    val bg = Color.Black
    val line = DeckLine
    val off = Color(0xFF27272A)
    val text = Color(0xFFFAFAFA)
    val muted = Color(0xFFA1A1AA)
    val ok = Color(0xFF34D399)
    val warn = Color(0xFFEAB308)
    val bad = Color(0xFFEF4444)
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

// A key's icon and its name read as one: both keep their place from the key's middle, so a row lines up however long the names are.
private const val KEY_ICON = 32
private const val PRESSED = 0.88f
private const val TILT = 22f // degrees, at a key's very edge
private const val KEY_ICON_UP = 13
private const val KEY_WORDS_DOWN = 10

/**
 * The phone on its side: what plays on the left (only while there is something), twelve keys in
 * the middle, the agents and their limits on the right.
 * [live]: nothing lies over it, so it may move. The pixel pictures move on one slow tick ([PixelLoops.FRAME_MS]) that
 * stops with the screen, under another page and with animations off; what answers a touch or a change ([GridLight] and
 * the rest of DeckMotion.kt) runs at the screen's own pace and ends by itself. With [oneHz], at rest all of it
 * slows to one frame a second ([DeckRest]).
 */
@Composable
fun SidewaysDeck(state: DeckState, client: DeckClient, pictures: DeckPictures, live: Boolean, oneHz: Boolean, onSettings: () -> Unit, modifier: Modifier = Modifier) {
    OrbitThemeBase(DeckColors) {
        val reduced = Orbit.reducedMotion
        val lifecycle = LocalLifecycleOwner.current
        val slows by rememberUpdatedState(oneHz)
        val rest = remember(pictures) { DeckRest({ slows }) { pictures.editing || pictures.sheetFor != null } }
        val frame = remember { mutableIntStateOf(PixelLoops.STILL) }
        var moving by remember { mutableStateOf(false) }
        LaunchedEffect(lifecycle, live, reduced) {
            if (!live || reduced) return@LaunchedEffect
            lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
                moving = true
                try { while (true) { rest.tick(PixelLoops.FRAME_MS); frame.intValue++ } } finally { moving = false }
            }
        }
        LaunchedEffect(lifecycle, live, rest) { if (live) lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) { rest.watch() } else rest.wake() }
        LaunchedEffect(state.snapshot?.agents?.firstOrNull()?.id, pictures.editing) { rest.wake() }
        val dim by animateFloatAsState(if (rest.resting) 1f else 0f, if (reduced) snap() else tween(if (rest.resting) DeckRest.FADE_MS else 200), label = "rest")
        val picture = { 1f - dim * (1f - DeckRest.PICTURE) }
        BoxWithConstraints(
            modifier.fillMaxSize().slowScreen(rest).background(Panel.bg).wakes(rest).semantics { paneTitle = "Deck" }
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
            Row(Modifier.fillMaxSize().drifting(glides = !rest.slow).graphicsLayer { alpha = 1f - dim * (1f - DeckRest.ALL) }.padding(pad), horizontalArrangement = Arrangement.Start) {
                val arrival = rememberArrival()
                val media = if (ready) s?.media?.firstOrNull() else null
                val last = remember { mutableStateOf(media) }.apply { if (media != null) value = media } // still drawn while its column closes
                AnimatedVisibility(
                    media != null, enter = expandHorizontally(motion(MotionKind.Smooth), Alignment.Start) + fadeIn(motion(MotionKind.Smooth)),
                    exit = shrinkHorizontally(motion(MotionKind.Smooth), Alignment.Start) + fadeOut(motion(MotionKind.Snappy)),
                ) {
                    last.value?.let { m ->
                        Column(Modifier.padding(end = edge).width(column).fillMaxHeight().arrives(arrival, -units.dp(36))) { Playing(m, client, units, frame::intValue, moving, column, picture, rest) }
                    }
                }
                Box(Modifier.weight(1f).fillMaxHeight()) {
                    if (ready) Keys(s.shortcuts, client, pictures, units, moving && !rest.slow, frame::intValue, picture, listOfNotNull(media?.title, media?.artist).joinToString())
                    else Trouble(state, client)
                }
                Column(Modifier.padding(start = edge).width(column).fillMaxHeight().arrives(arrival, units.dp(36))) {
                    AnimatedContent(pictures.editing, Modifier.weight(1f).fillMaxWidth(), rise(reduced), label = "editing") { editing ->
                        Box(Modifier.fillMaxSize()) {
                            if (editing) Editing(pictures, units, onSettings) else {
                                Limits(if (ready) s?.limits.orEmpty() else emptyList(), units, ready)
                                IconButton48(R.drawable.ic_edit, "Change the keys' pictures", { pictures.editing = true },
                                    Modifier.align(Alignment.TopEnd).offset(16.dp, (-15).dp), tint = Panel.muted, size = 15.dp)
                            }
                        }
                    }
                    // A question pushes the count of agents out, and the next question the one before it.
                    if (ready) AnimatedContent(s, Modifier.fillMaxWidth(), rise(reduced), label = "agents", contentKey = { it.agents.firstOrNull()?.id ?: "${it.agentsWaiting > 0}" }) {
                        AgentsCard(it, client, units, frame::intValue)
                    }
                }
            }
            val open = pictures.sheetFor
            val lastOpen = remember { mutableStateOf(open) }.apply { if (open != null) value = open }
            AnimatedVisibility(open != null, enter = fadeIn(motion(MotionKind.Snappy)), exit = fadeOut(motion(MotionKind.Snappy))) {
                lastOpen.value?.let { k ->
                    PictureSheet(k, s?.shortcuts?.firstOrNull { it.id == k }?.title.orEmpty(), pictures, units, frame::intValue,
                        if (reduced) Modifier else Modifier.animateEnterExit(scaleIn(OrbitSprings.bouncy(), 0.86f), scaleOut(OrbitSprings.snappy(), 0.94f)))
                }
            }
        }
    }
}

/** A column that comes in from its side when the deck opens. */
private fun Modifier.arrives(arrival: () -> Float, from: Dp): Modifier = graphicsLayer {
    val p = stage(arrival(), 0.1f, 0.7f)
    alpha = p
    translationX = from.toPx() * (1f - Settle.transform(p))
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
private fun androidx.compose.foundation.layout.ColumnScope.Playing(m: DeckMedia, client: DeckClient, units: Units, frame: () -> Int, moving: Boolean, column: Dp, light: () -> Float, rest: DeckRest) {
    val scope = rememberCoroutineScope()
    var problem by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(problem) { if (problem != null) { delay(4500); problem = null } }
    val reduced = Orbit.reducedMotion
    var way by remember { mutableIntStateOf(1) }
    fun control(action: String) {
        if (action != MediaControl.PLAY_PAUSE) way = if (action == MediaControl.PREVIOUS) -1 else 1
        scope.launch { controlMedia(client, m, action)?.let { problem = it } }
    }

    val art = rememberArt(m.art)
    // The cover steps back while the music is paused.
    val near = animateFloatAsState(if (m.playing) 1f else 0.9f, motion(MotionKind.Bouncy), label = "cover")
    Column(Modifier.weight(1f)) {
        // The cover takes what the rest leaves, up to a square.
        AnimatedContent(
            art, Modifier.weight(1f, fill = false).fillMaxWidth().height(column).graphicsLayer { alpha = light(); scaleX = near.value; scaleY = near.value }.clip(RoundedCornerShape(units.dp(16))),
            turn(reduced) { way }, label = "cover",
        ) { a ->
            if (a != null) Image(a.image, null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop) else PixelPicture(44, 44, frame, Modifier.fillMaxSize(), PixelLoops::sun)
        }
        Column(Modifier.padding(top = units.dp(10)).clipToBounds().semantics(mergeDescendants = true) { }) {
            AnimatedContent(m.title.ifBlank { m.app.ifBlank { "Playing" } }, Modifier.fillMaxWidth(), turn(reduced) { way }, label = "title") {
                Text(it, style = units.text(15f, FontWeight.SemiBold), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.fillMaxWidth())
            }
            AnimatedContent(problem to listOf(m.artist, m.device).filter { it.isNotBlank() }.joinToString(" · "), Modifier.fillMaxWidth(), turn(reduced) { way }, label = "artist") { (wrong, by) ->
                Text(wrong ?: by, style = units.text(12f, color = if (wrong != null) Panel.high else Panel.muted), maxLines = if (wrong != null) 2 else 1, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.fillMaxWidth().then(if (wrong != null) Modifier.semantics { liveRegion = LiveRegionMode.Polite } else Modifier))
            }
        }
    }
    Spacer(Modifier.height(units.dp(12)))
    Bands(m, client, units, moving, rest)
    Progress(m, units, moving, rest)
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
        IconButton48(R.drawable.ic_previous, "Previous track", { control(MediaControl.PREVIOUS) }, tint = Panel.text, size = units.dp(20), enabled = m.canPrev)
        PlayPause(m.playing, Panel.text, size = maxOf(units.dp(54), 48.dp)) { control(MediaControl.PLAY_PAUSE) }
        IconButton48(R.drawable.ic_next, "Next track", { control(MediaControl.NEXT) }, tint = Panel.text, size = units.dp(20), enabled = m.canNext)
    }
}

/** The equalizer: the player's real levels when its PC can measure them, a made-up dance when it can't, a line while paused. */
@Composable
private fun Bands(m: DeckMedia, client: DeckClient, units: Units, moving: Boolean, rest: DeckRest) {
    val levels = remember { FloatArray(dev.orbit.shared.DeckBands.COUNT) { i -> if (m.playing) Equalizer.decorative(i, PixelLoops.STILL) else 0f } }
    val caps = remember { levels.copyOf() }
    val speed = remember { FloatArray(levels.size) }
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
            rest.tick(if (silent > 50) 1_000L else PixelLoops.FRAME_MS)
        }
    }
    LaunchedEffect(moving, m.playing) {
        if (!moving) {
            // Standing still: one frame of a song, or the line of a pause.
            for (i in levels.indices) { levels[i] = if (m.playing) Equalizer.decorative(i, PixelLoops.STILL) else 0f; caps[i] = levels[i] }
            drawn.intValue++
        } else {
            // At the screen's own pace while someone may be looking, slower on a deck that rests, and not at all once a pause has settled.
            var before = withFrameMillis { it }
            while (m.playing || caps.any { it > 0.002f } || levels.any { it > 0.002f }) {
                if (rest.resting) rest.tick(50)
                // Once a second, not from inside a frame: what is written there shows in a second one.
                val now = if (rest.slow) SystemClock.uptimeMillis() else withFrameMillis { it }
                val ms = (now - before).coerceIn(1, 1_000).toFloat()
                before = now
                val real = heard[0]
                Equalizer.ease(levels, ms) { i -> if (!m.playing) 0f else real?.get(i) ?: Equalizer.decorative(i, (now % 10_000_000L) / PixelLoops.FRAME_MS.toFloat()) }
                Equalizer.caps(caps, speed, levels, ms)
                drawn.intValue++
            }
        }
    }
    Canvas(Modifier.fillMaxWidth().height(units.dp(54))) { drawn.intValue; bands(levels, caps) }
}

/** 16 columns of blocks on a grid of 352 × 124. The top block is lit as far as the level reaches into it, so a column glides. */
private fun androidx.compose.ui.graphics.drawscope.DrawScope.bands(levels: FloatArray, caps: FloatArray) {
    val sx = size.width / 352f
    val sy = size.height / 124f
    for (i in levels.indices) {
        val lit = levels[i] * Equalizer.SEGMENTS
        for (y in 0 until Equalizer.SEGMENTS) {
            val a = if (y == 0) 1f else (lit - y).coerceIn(0f, 1f)
            if (a > 0f) drawRect(if (y > 8) Panel.high else if (y > 5) Panel.mid else Panel.low, Offset((i * 22 + 2) * sx, (124 - y * 11 - 9) * sy), Size(17 * sx, 8 * sy), a)
        }
        val cap = caps[i] * Equalizer.SEGMENTS
        if (cap > 1f) drawRect(Panel.text, Offset((i * 22 + 2) * sx, (124 - cap * 11 - 3).coerceAtLeast(0f) * sy), Size(17 * sx, 2.5f * sy), 0.8f)
    }
}

@Composable
private fun Progress(m: DeckMedia, units: Units, moving: Boolean, rest: DeckRest) {
    val duration = m.durationMs?.takeIf { it > 0 }
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(m.playing, m.at, moving) {
        now = System.currentTimeMillis()
        while (m.playing && moving) { rest.tick(1_000); now = System.currentTimeMillis() }
    }
    val at = if (duration != null) position(m, now) else null
    val goal = if (at != null && duration != null) (at.toFloat() / duration).coerceIn(0f, 1f) else 0f
    val glide = animateFloatAsState(goal, if (rest.slow) snap() else motion(MotionKind.Smooth), label = "progress")
    val still = rest.slow // straight to where it is: even a snap takes a second frame
    Box(
        Modifier.padding(top = units.dp(10), bottom = units.dp(8)).fillMaxWidth().height(maxOf(units.dp(3), 2.dp))
            .then(if (at != null && duration != null) Modifier.semantics { contentDescription = "${MediaControl.clock(at)} of ${MediaControl.clock(duration)}" } else Modifier)
            .drawBehind {
                val r = CornerRadius(size.height / 2)
                drawRoundRect(Panel.off, cornerRadius = r)
                if (at != null && duration != null) drawRoundRect(Panel.muted, size = Size(size.width * (if (still) goal else glide.value.coerceIn(0f, 1f)), size.height), cornerRadius = r)
            },
    )
}

// ---- the keys ----

@Composable
private fun Keys(shortcuts: List<DeckShortcut>, client: DeckClient, pictures: DeckPictures, units: Units, moving: Boolean, frame: () -> Int, dimmed: () -> Float, song: String) {
    val context = LocalContext.current
    val light = rememberGridLight()
    val arrival = rememberArrival()
    LaunchedEffect(Unit) { light.send(COLUMNS / 2f, DECK_KEYS / COLUMNS / 2f) }
    // A new song sends its light in from the side it plays on.
    val heard = remember { arrayOf(song) }
    LaunchedEffect(song) { if (heard[0] != song) { heard[0] = song; if (song.isNotEmpty()) light.send(0f, DECK_KEYS / COLUMNS / 2f, Panel.low) } }
    Column(Modifier.fillMaxSize().gridLines(COLUMNS, DECK_KEYS / COLUMNS, units.dp(18), light) { Settle.transform(stage(arrival(), 0f, 0.7f)) }) {
        for (row in 0 until DECK_KEYS / COLUMNS) Row(Modifier.weight(1f).fillMaxWidth()) {
            for (i in row * COLUMNS until (row + 1) * COLUMNS) {
                val s = shortcuts.getOrNull(i)
                val column = i - row * COLUMNS
                // From the middle out, each key a moment after the one inside it.
                val after = hypot(column - 1.5f, row - 1f) / 1.8f * 0.4f
                val place = Modifier.weight(1f).fillMaxHeight().sends(light, column, row).graphicsLayer {
                    val p = stage(arrival(), 0.1f + after, 0.5f)
                    alpha = p
                    scaleX = 0.6f + 0.4f * Overshoot.transform(p)
                    scaleY = scaleX
                }
                if (s != null) key(s.id) { DeckKey(s, client, pictures, units, frame, moving, dimmed, i, { light.send(column + 0.5f, row + 0.5f, it) }, place) }
                // The first free place says what it is for; the rest stay quiet.
                else key(i) { AddKey(units, loud = i == shortcuts.size, place) { client.openOrbit(context) } }
            }
        }
    }
}

@Composable
private fun AddKey(units: Units, loud: Boolean, modifier: Modifier, onClick: () -> Unit) {
    BoxWithConstraints(modifier.alpha(if (loud) 1f else 0.45f).pressable(onClick = onClick).clearAndSetSemantics { role = Role.Button; contentDescription = "Add a key in Orbithread"; onClick { onClick(); true } }) {
        Glyph(R.drawable.ic_plus, Panel.muted, units.dp(KEY_ICON), Modifier.align(Alignment.Center).offset(y = -units.dp(KEY_ICON_UP)))
        Text("Add key", style = units.text(12.5f, FontWeight.Medium, Panel.muted).copy(textAlign = TextAlign.Center), maxLines = 1,
            modifier = Modifier.align(Alignment.TopCenter).fillMaxWidth().padding(start = units.dp(6), end = units.dp(6), top = maxHeight / 2 + units.dp(KEY_WORDS_DOWN)))
    }
}

/**
 * One key. Its rules are [TileControl]'s, shared with the upright deck; here the result is a ring of light around the
 * key, and words in place of its name when there is something to say. A long press on a key that runs on the tap opens
 * its picture sheet; on one that runs after a hold the hold is taken, so its picture is reached with the pencil.
 */
@Composable
private fun DeckKey(s: DeckShortcut, client: DeckClient, pictures: DeckPictures, units: Units, frame: () -> Int, moving: Boolean, dimmed: () -> Float, index: Int, send: (Color) -> Unit, modifier: Modifier) {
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
    // What came of the press runs through the grid too, from the key it came to.
    val good = state is TileState.Done || (state as? TileState.Ended)?.ok == true
    val wrong = state is TileState.Failed || (state as? TileState.Ended)?.ok == false
    LaunchedEffect(good, wrong) { if (good) send(Panel.ok) else if (wrong) send(Panel.bad) }
    val lap = if (pulses && moving) rememberInfiniteTransition(label = "runs").animateFloat(0f, 1f, infiniteRepeatable(tween(1_500, easing = LinearEasing)), label = "lap") else null
    // While a picture is chosen the keys sway, each at its own pace.
    val sway = if (editing && moving) rememberInfiniteTransition(label = "editing").animateFloat(-1f, 1f, infiniteRepeatable(tween(150 + index * 37 % 60), RepeatMode.Reverse), label = "sway") else null
    var finger by remember { mutableStateOf(Offset(0.5f, 0.5f)) }
    val comet = remember { Comet() }
    val outline = remember { Path() }
    val fill = remember { Path() }
    val inside = remember { Path() }
    val corner = units.dp(12)
    BoxWithConstraints(
        modifier.graphicsLayer {
            scaleX = press.value; scaleY = press.value
            // it gives most under the finger
            val push = (1f - press.value) / (1f - PRESSED)
            rotationX = (0.5f - finger.y) * TILT * push
            rotationY = (finger.x - 0.5f) * TILT * push
            rotationZ = (sway?.value ?: 0f) * 1.1f
            alpha = if (s.available || state !is TileState.Idle || editing) 1f else 0.5f
        }
            .clipToBounds()
            .drawWithContent {
                drawContent()
                // Over the picture and the label: the light runs just inside the key's lines.
                val stroke = units.dp(2.5f).toPx()
                val inset = units.dp(4).toPx() + stroke / 2
                if (ring.alpha > 0f) {
                    outline.reset()
                    outline.addRoundRect(RoundRect(inset, inset, size.width - inset, size.height - inset, CornerRadius(corner.toPx())))
                    // At work: a light runs around the key.
                    drawPath(outline, ring.copy(alpha = ring.alpha * if (lap != null) 0.18f else 1f), style = Stroke(stroke))
                    if (lap != null) comet.draw(this, outline, lap.value, ring, stroke)
                }
            }
            .then(
                if (editing) Modifier.semantics(mergeDescendants = true) { role = Role.Button; onClick("Change its picture") { pictures.open(s.id); true } }
                else Modifier.tileSemantics(tile).semantics { customActions = listOf(CustomAccessibilityAction("Change its picture") { pictures.open(s.id); true }) },
            )
            .pointerInput(tile, s.hold) {
                awaitEachGesture {
                    val down = awaitFirstDown(requireUnconsumed = false)
                    if (tile.state is TileState.Undo) return@awaitEachGesture // the key is the Undo button now
                    finger = Offset(down.position.x / size.width, down.position.y / size.height)
                    val choosing = pictures.editing
                    haptics.press()
                    if (!reduced) scope.launch { press.animateTo(PRESSED, OrbitSprings.snappy()) }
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
                    scope.launch { press.animateTo(1f, if (reduced) OrbitSprings.reduced() else OrbitSprings.bouncy()) }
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
        val drawable = with(LocalDensity.current) { rememberPicture(file, units.dp(170).roundToPx(), units.dp(130).roundToPx()) } // one size, also while the keys make room for the music
        val pictured = loop != null || drawable != null
        when {
            loop != null -> PixelPicture(26, 24, frame, Modifier.fillMaxSize().graphicsLayer { alpha = dimmed() }) { g, t -> PixelLoops.draw(loop, g, t) }
            drawable != null -> PictureView(drawable, moving, Modifier.fillMaxSize().graphicsLayer { alpha = dimmed() })
        }
        if (state is TileState.Holding) Canvas(Modifier.fillMaxSize()) {
            // The hold fills the key from the foot, inside its ring: full means it runs.
            val inset = units.dp(4).toPx()
            inside.reset()
            inside.addRoundRect(RoundRect(inset, inset, size.width - inset, size.height - inset, CornerRadius(corner.toPx())))
            liquid(fill, size, TileMachine.holdProgress(state, tile.now), if (reduced) 0f else units.dp(3).toPx(), tile.now)
            clipPath(inside) { drawPath(fill, Panel.bad.copy(alpha = 0.45f)) }
        }
        val answer = state is TileState.Done || state is TileState.Failed || state is TileState.Undo || state is TileState.Ended
        val glyph = when {
            state is TileState.Done || (state as? TileState.Ended)?.ok == true -> R.drawable.ic_check
            state is TileState.Failed || state is TileState.Ended -> R.drawable.ic_alert
            pictured || state is TileState.Undo -> null
            else -> iconByName(s.icon)
        }
        val under = glyph != null && !pictured // the words stand right under the icon; over a picture, or under Undo, at the foot
        val tint = when { wrong -> Panel.high; answer -> Panel.ok; s.destructive -> Panel.high; else -> Panel.text }
        AnimatedContent(
            if (answer && pictured) null else glyph?.let { it to tint }, Modifier.align(Alignment.Center).offset(y = -units.dp(KEY_ICON_UP)).size(units.dp(KEY_ICON)), pop(reduced), Alignment.Center, "icon",
        ) { icon -> if (icon != null) Glyph(icon.first, icon.second, units.dp(KEY_ICON)) }
        Column(
            Modifier.align(if (under) Alignment.TopCenter else Alignment.BottomCenter).fillMaxWidth()
                .then(if (pictured) Modifier.background(Brush.verticalGradient(0f to Color.Transparent, 0.6f to Color(0xCC000000), 1f to Color(0xCC000000))) else Modifier)
                .padding(start = units.dp(6), end = units.dp(6), top = if (under) maxHeight / 2 + units.dp(KEY_WORDS_DOWN) else units.dp(16), bottom = if (under) 0.dp else units.dp(8)),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            val says = answer || state is TileState.Holding || state is TileState.Hint
            val words = Words(if (says && tile.line.isNotBlank()) tile.line else s.title, answer, wrong)
            AnimatedContent(words, transitionSpec = rise(reduced), contentAlignment = Alignment.TopCenter, label = "words") { w ->
                WordsThatFit(w.text, units.text(if (w.answer) 11.5f else 12.5f, FontWeight.Medium, if (w.wrong) Panel.high else Panel.text).copy(textAlign = TextAlign.Center), maxLines = if (w.answer) 3 else 2)
            }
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

/** What a key says; another one takes its place with a movement. */
private data class Words(val text: String, val answer: Boolean, val wrong: Boolean)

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
                    // Fills when it first shows, one bar after the other, and from where it was after that.
                    var goal by remember { mutableIntStateOf(0) }
                    LaunchedEffect(w.used) { if (goal == 0) delay(120L * (n * 2 + i)); goal = w.used }
                    val used = animateFloatAsState(if (Orbit.reducedMotion) w.used.toFloat() else goal.toFloat(), if (Orbit.reducedMotion) snap() else tween(900, easing = Settle), label = "used")
                    // Under the first, which starts over soonest, and under any that is nearly used up.
                    val resets = if (i == 0 || tone != LimitTone.Fine) LimitWords.resets(w.resetsAt, now) else ""
                    Column(Modifier.clearAndSetSemantics { contentDescription = "${l.name}, ${w.label}: ${w.used} percent used. $resets" }) {
                        Row(Modifier.fillMaxWidth()) {
                            Text(w.label, style = units.text(11.5f, color = Panel.muted), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f).alignByBaseline())
                            Text("${used.value.roundToInt()}%", style = units.text(14f, FontWeight.SemiBold).merge(Tabular), modifier = Modifier.alignByBaseline())
                        }
                        val on by animateColorAsState(when (tone) { LimitTone.Fine -> Panel.ok; LimitTone.Near -> Panel.warn; LimitTone.Full -> Panel.bad }, motion(MotionKind.Smooth), label = "tone")
                        Canvas(Modifier.padding(top = units.dp(4)).fillMaxWidth().height(units.dp(9))) {
                            val gap = units.dp(2.5f).toPx()
                            val wide = (size.width - gap * (LimitWords.SEGMENTS - 1)) / LimitWords.SEGMENTS
                            val lit = if (w.used == 0) 0f else LimitWords.lit(w.used) * (used.value / w.used)
                            for (k in 0 until LimitWords.SEGMENTS) drawRoundRect(lerp(Panel.off, on, (lit - k).coerceIn(0f, 1f)), Offset(k * (wide + gap), 0f), Size(wide, size.height), CornerRadius(units.dp(2).toPx()))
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
    val edge by animateColorAsState(if (asks) Panel.warn else Panel.line, if (Orbit.reducedMotion) OrbitSprings.reduced() else OrbitSprings.smooth(), label = "ask")
    // A question's edge breathes, slowly, until it is answered.
    val card = Modifier.fillMaxWidth().drawBehind {
        val stroke = (if (asks) 1.5.dp else 1.dp).toPx()
        val breath = if (asks) 0.7f + 0.3f * cos(frame() * PixelLoops.FRAME_MS / 2_800f * 2 * Math.PI.toFloat()) else 1f
        drawRoundRect(edge.copy(alpha = edge.alpha * breath), Offset(stroke / 2, stroke / 2), Size(size.width - stroke, size.height - stroke), CornerRadius(units.dp(18).toPx() - stroke / 2), Stroke(stroke))
    }

    if (!asks) {
        Column(
            Modifier.pressable { client.openOrbit(context) }.then(card).padding(units.dp(12))
                .clearAndSetSemantics { role = Role.Button; contentDescription = "${s.agentsWorking} ${working(s.agentsWorking)}. Open Orbithread"; onClick { client.openOrbit(context); true } },
        ) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                AnimatedContent(s.agentsWorking, Modifier.weight(1f), rise(Orbit.reducedMotion), label = "working") { n ->
                    Text("$n", style = units.text(38f, FontWeight.SemiBold).let { it.copy(lineHeight = it.fontSize) })
                }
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
            .clip(RoundedCornerShape(units.dp(12))).border(if (first) 1.5.dp else 1.dp, if (first) Panel.text else Panel.line, RoundedCornerShape(units.dp(12))).padding(horizontal = units.dp(8)),
        contentAlignment = Alignment.Center,
    ) { Text(label, style = units.text(13f, FontWeight.SemiBold, if (first) Panel.text else Panel.muted).copy(textAlign = TextAlign.Center), maxLines = 2, overflow = TextOverflow.Ellipsis) }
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
private fun PictureSheet(key: String, title: String, pictures: DeckPictures, units: Units, frame: () -> Int, card: Modifier) {
    val now = pictures.choices[key]
    val loop = PixelLoops.Loop.of(now)
    Box(
        Modifier.fillMaxSize().background(Color(0xB3000000)).pointerInput(Unit) { detectTapGestures { pictures.close() } }
            .semantics { paneTitle = "Picture for $title" },
        contentAlignment = Alignment.Center,
    ) {
        Column(
            card.width(units.dp(620)).clip(RoundedCornerShape(units.dp(26))).background(Panel.bg).border(1.dp, Panel.line, RoundedCornerShape(units.dp(26))).pointerInput(Unit) { detectTapGestures { } }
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
        Box(Modifier.fillMaxWidth().height(units.dp(84)).clip(shape).border(if (on) units.dp(2.5f) else 1.dp, if (on) Panel.text else Panel.line, shape), contentAlignment = Alignment.Center) { face() }
        Text(label, style = units.text(12f, FontWeight.Medium, if (on) Panel.text else Panel.muted).copy(textAlign = TextAlign.Center), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = units.dp(6)))
    }
}
