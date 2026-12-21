// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import android.content.Context
import android.os.SystemClock
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.Animatable
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameMillis
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.onLongClick
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.orbit.launcher.ui.Glyph
import dev.orbit.launcher.ui.Haptics
import dev.orbit.launcher.ui.iconByName
import dev.orbit.launcher.ui.pressable
import dev.orbit.launcher.ui.rememberHaptics
import dev.orbit.launcher.ui.touches
import dev.orbit.shared.Deck
import dev.orbit.shared.DeckAction
import dev.orbit.shared.DeckShortcut
import dev.orbit.shared.RunCommands
import dev.orbit.shared.RunTone
import dev.orbit.shared.R
import dev.orbit.shared.ui.Motion
import dev.orbit.ui.MotionKind
import dev.orbit.ui.Orbit
import dev.orbit.ui.OrbitSprings
import dev.orbit.ui.motion
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch

/** The shortcuts as rows of [columns] keys; a short last row keeps the keys' size. */
@Composable
fun ShortcutGrid(shortcuts: List<DeckShortcut>, columns: Int, gapDp: Int, client: DeckClient) {
    androidx.compose.foundation.layout.BoxWithConstraints {
        // Square keys while they are small; a wide key stops growing taller, so a deck on its side keeps its rows.
        val width = (maxWidth - gapDp.dp * (columns - 1)) / columns
        val height = width.coerceIn(88.dp, 112.dp)
        Column(verticalArrangement = Arrangement.spacedBy(gapDp.dp)) {
            shortcuts.chunked(columns).forEach { row ->
                Row(horizontalArrangement = Arrangement.spacedBy(gapDp.dp)) {
                    row.forEach { s -> androidx.compose.runtime.key(s.id) { ShortcutTile(s, client, Modifier.weight(1f).height(height)) } }
                    repeat(columns - row.size) { Spacer(Modifier.weight(1f)) }
                }
            }
        }
    }
}

/**
 * One key between the finger and Orbit: holds [TileMachine]'s state, sends what it decides and takes the answer. The
 * deck's two looks ([ShortcutTile], the sideways deck's keys) draw it; the rules are here once.
 */
@Stable
class TileControl(first: DeckShortcut, private val client: DeckClient, private val context: Context, private val scope: CoroutineScope, private val haptics: Haptics) {
    /** The latest word about this key, which the gestures read when they happen. */
    var shortcut by mutableStateOf(first)
        internal set
    var state by mutableStateOf<TileState>(TileState.Idle)
        private set
    var now by mutableLongStateOf(SystemClock.uptimeMillis())
        private set
    private var lastRun = first.run

    /** A tap opens the command in Orbit instead of starting it. */
    val watching: Boolean get() = TileMachine.watching(state, shortcut.run)
    /** Its command runs on the PC, and nothing newer is to be said. */
    val runs: Boolean get() = shortcut.run == RunCommands.RUNNING && (state == TileState.Idle || state is TileState.Done)
    /** Time only runs while the key is waiting on it (a hold, a message, the Undo window). */
    val timed: Boolean get() = state !is TileState.Idle && state !is TileState.Running

    fun apply(step: TileMachine.Step) {
        state = step.state
        when (val e = step.effect) {
            TileEffect.Run, is TileEffect.Cancel -> {
                haptics.confirm()
                scope.launch {
                    val action = if (e is TileEffect.Cancel) DeckAction(type = Deck.UNDO, ids = e.ids) else DeckAction(type = Deck.QUICK, id = shortcut.id)
                    val r = client.run(action)
                    val next = TileMachine.result(state, r, SystemClock.uptimeMillis())
                    if (next.state is TileState.Failed) haptics.reject()
                    apply(next)
                }
            }
            TileEffect.OpenOrbit -> client.openOrbit(context, shortcut.id)
            null -> Unit
        }
    }

    fun down() = apply(TileMachine.down(state, shortcut.hold, SystemClock.uptimeMillis(), shortcut.run))
    fun up(tap: Boolean) = apply(TileMachine.up(state, shortcut.hold, tap, SystemClock.uptimeMillis(), shortcut.run))
    fun undo() = apply(TileMachine.undo(state))

    /** What a screen reader's double-tap does: a key that wants a hold explains itself, any other runs. */
    fun click() = when {
        shortcut.hold && !watching -> state = TileState.Hint(SystemClock.uptimeMillis() + TileMachine.HINT_MS)
        else -> apply(TileMachine.up(state, hold = false, tap = true, now = SystemClock.uptimeMillis(), run = shortcut.run))
    }

    /** A screen reader's double-tap-and-hold on a key that wants a hold. */
    fun hold() = apply(TileMachine.Step(TileState.Running, TileEffect.Run))

    internal fun tick() {
        now = SystemClock.uptimeMillis()
        val step = TileMachine.tick(state, now)
        if (step.state != state || step.effect != null) apply(step)
    }

    /** A saved command's run, as the snapshot reports it: when it ends, the key says how for a while. */
    internal fun ran() {
        val step = TileMachine.ran(state, lastRun, shortcut.run, shortcut.exit, SystemClock.uptimeMillis())
        lastRun = shortcut.run
        if (step.state != state) {
            if ((step.state as? TileState.Ended)?.ok == false) haptics.reject() else haptics.confirm()
            apply(step)
        }
    }

    /** What the key has to say under, or instead of, its name. */
    val line: String get() = when (val st = state) {
        is TileState.Holding -> "Keep holding"
        is TileState.Hint -> "Hold to run"
        TileState.Running -> "Sending…"
        is TileState.Done -> st.message.ifBlank { "Done" }
        is TileState.Failed -> st.message
        is TileState.Undo -> st.message
        is TileState.Ended -> st.message
        // a command's last run stands where its PC's name would: the name says less than how it went
        TileState.Idle -> when {
            shortcut.run == RunCommands.RUNNING -> "Running · tap to open"
            shortcut.run.isNotEmpty() -> TileMachine.runLine(shortcut.run, shortcut.exit)
            else -> shortcut.subtitle
        }
    }
}

/** The [TileControl] of [s], kept while its key is on screen. */
@Composable
fun rememberTile(s: DeckShortcut, client: DeckClient): TileControl {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val haptics = rememberHaptics()
    val tile = remember(s.id) { TileControl(s, client, context, scope, haptics) }
    SideEffect { tile.shortcut = s }
    LaunchedEffect(tile, s.run, s.exit) { tile.shortcut = s; tile.ran() }
    LaunchedEffect(tile, tile.timed) { while (tile.timed) { withFrameMillis { }; tile.tick() } }
    return tile
}

/** How a screen reader finds and presses the key. */
fun Modifier.tileSemantics(tile: TileControl): Modifier = semantics(mergeDescendants = true) {
    role = Role.Button
    stateDescription = tile.line
    liveRegion = LiveRegionMode.Polite
    onClick(if (tile.watching) "Open in Orbithread" else if (tile.shortcut.hold) "Hold to run" else "Run") { tile.click(); true }
    // A double-tap explains, a double-tap-and-hold runs: the same two steps as a finger.
    if (tile.shortcut.hold) onLongClick("Run") { tile.hold(); true }
}

/**
 * One deck key (a Quick pin or a PC shortcut). It feels like a key: it gives under the finger, ticks, and tells
 * what came of the press in words where the press was. Its rules are [TileMachine]'s: a plain key runs on the tap,
 * one that can't be taken back fills a ring while held, one that can offers Undo.
 */
@Composable
fun ShortcutTile(s: DeckShortcut, client: DeckClient, modifier: Modifier = Modifier) {
    val c = Orbit.colors
    val scope = rememberCoroutineScope()
    val haptics = rememberHaptics()
    val reduced = Orbit.reducedMotion
    val tile = rememberTile(s, client)
    val state = tile.state
    val now = tile.now
    val press = remember { Animatable(1f) }
    val runs = tile.runs
    val spin = remember { Animatable(0f) }
    LaunchedEffect(runs, reduced) {
        if (runs && !reduced) while (true) { spin.snapTo(0f); spin.animateTo(360f, androidx.compose.animation.core.tween(1100, easing = androidx.compose.animation.core.LinearEasing)) }
    }

    val hold = TileMachine.holdProgress(state, now)
    val danger = s.destructive
    val base = c.surface.copy(alpha = if (c.isDark) 0.62f else 0.74f)
    val target = when (val st = state) {
        is TileState.Holding -> lerp(base, c.danger.copy(alpha = 0.30f), hold)
        is TileState.Failed -> lerp(base, c.bad, 0.16f)
        is TileState.Done -> lerp(base, c.live, 0.14f)
        is TileState.Ended -> lerp(base, if (st.ok) c.live else c.bad, 0.15f)
        is TileState.Undo -> lerp(base, c.warn, 0.14f)
        else -> if (st is TileState.Running) c.raised.copy(alpha = 0.8f) else base
    }
    val bg by animateColorAsState(target, motion(MotionKind.Smooth), label = "tile")
    val edge by animateColorAsState(
        when (val st = state) {
            is TileState.Ended -> (if (st.ok) c.live else c.bad).copy(alpha = 0.65f)
            is TileState.Holding -> c.danger
            is TileState.Failed -> c.bad.copy(alpha = 0.7f)
            is TileState.Done -> c.live.copy(alpha = 0.6f)
            else -> c.line.copy(alpha = 0.8f)
        }, motion(MotionKind.Smooth), label = "edge",
    )
    val shape = RoundedCornerShape(20.dp)
    val line = tile.line
    val lineColor = when (val st = state) {
        is TileState.Ended -> if (st.ok) c.live else c.bad
        TileState.Idle -> when (RunCommands.tone(s.run)) {
            RunTone.Failed -> c.bad
            RunTone.Warn -> c.warn
            RunTone.Running, RunTone.Ok -> c.live
            RunTone.None -> c.muted
        }
        is TileState.Failed -> c.bad
        is TileState.Holding, is TileState.Hint -> if (danger) c.danger else c.muted
        is TileState.Done -> c.live
        else -> c.muted
    }

    Box(
        modifier
            .graphicsLayer { scaleX = press.value; scaleY = press.value; alpha = if (s.available || state != TileState.Idle) 1f else 0.5f }
            .clip(shape).background(bg, shape).border(1.dp, edge, shape)
            .tileSemantics(tile)
            .pointerInput(tile, s.hold) {
                touches(
                    onDown = {
                        if (tile.state is TileState.Undo) return@touches
                        haptics.press()
                        if (!reduced) scope.launch { press.animateTo(Motion.pressScale, OrbitSprings.snappy()) }
                        tile.down()
                    },
                    onUp = { tap ->
                        scope.launch { press.animateTo(1f, if (reduced) OrbitSprings.reduced() else OrbitSprings.bouncy()) }
                        tile.up(tap)
                    },
                )
            },
    ) {
        Column(Modifier.fillMaxSize().padding(horizontal = 12.dp, vertical = 14.dp)) {
            Box(Modifier.size(32.dp), contentAlignment = Alignment.Center) {
                // The hold ring: fills around the icon for as long as the hold takes.
                Box(Modifier.fillMaxSize().drawBehind {
                    if (runs) {
                        // The command runs on its PC: a ring turns around its icon until the snapshot says it ended.
                        val stroke = 2.5.dp.toPx()
                        drawArc(c.live.copy(alpha = 0.22f), 0f, 360f, false, Offset(stroke / 2, stroke / 2), Size(size.width - stroke, size.height - stroke), style = Stroke(stroke))
                        drawArc(c.live, spin.value - 90f, if (reduced) 360f else 96f, false, Offset(stroke / 2, stroke / 2), Size(size.width - stroke, size.height - stroke), style = Stroke(stroke, cap = StrokeCap.Round))
                    }
                    if (hold > 0f) {
                        val stroke = 2.5.dp.toPx()
                        drawArc(c.danger.copy(alpha = 0.25f), 0f, 360f, false, Offset(stroke / 2, stroke / 2), Size(size.width - stroke, size.height - stroke), style = Stroke(stroke))
                        drawArc(c.danger, -90f, 360f * hold, false, Offset(stroke / 2, stroke / 2), Size(size.width - stroke, size.height - stroke), style = Stroke(stroke, cap = StrokeCap.Round))
                    }
                })
                when (state) {
                    TileState.Running -> Busy(c.muted)
                    is TileState.Done -> Glyph(R.drawable.ic_check, c.live, 20.dp)
                    is TileState.Failed -> Glyph(R.drawable.ic_alert, c.bad, 20.dp)
                    is TileState.Ended -> Glyph(if (state.ok) R.drawable.ic_check else R.drawable.ic_alert, if (state.ok) c.live else c.bad, 20.dp)
                    else -> Glyph(iconByName(s.icon), if (danger) c.danger else c.text, if (hold > 0f || runs) 16.dp else 22.dp)
                }
            }
            Spacer(Modifier.weight(1f))
            // What the PC answered takes the key's whole label for a moment: a sentence cut after two words says nothing.
            val answer = state is TileState.Done || state is TileState.Failed || state is TileState.Undo || state is TileState.Ended
            if (answer && line.isNotBlank()) {
                Text(line, style = MaterialTheme.typography.labelMedium, color = if (state is TileState.Undo) c.text else lineColor, maxLines = 3, overflow = TextOverflow.Ellipsis)
            } else {
                Text(s.title, style = MaterialTheme.typography.labelLarge, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
                if (line.isNotBlank()) Text(line, style = MaterialTheme.typography.labelMedium, color = lineColor, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
        val undo = state as? TileState.Undo
        if (undo != null) {
            // Undo for as long as the PC waits: the bar under the word runs out with the time.
            val left = TileMachine.undoLeft(undo, now)
            Box(
                Modifier.align(Alignment.TopEnd).padding(6.dp).heightIn(min = 48.dp)
                    .pressable { tile.undo() }
                    .semantics { role = Role.Button; contentDescription = "Undo ${s.title}" },
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    "Undo", style = MaterialTheme.typography.labelLarge, color = c.accentText,
                    modifier = Modifier.clip(RoundedCornerShape(999.dp)).background(c.accent).drawWithContent {
                        drawContent()
                        drawRect(c.accentText.copy(alpha = 0.22f), Offset(size.width * left, 0f), Size(size.width * (1 - left), size.height))
                    }.padding(horizontal = 14.dp, vertical = 8.dp),
                )
            }
        }
    }
}

/** "Working on it": three dots that breathe in turn; still dots when animations are off. */
@Composable
fun Busy(color: Color, modifier: Modifier = Modifier) {
    val reduced = Orbit.reducedMotion
    var t by remember { mutableStateOf(0f) }
    LaunchedEffect(reduced) {
        if (reduced) return@LaunchedEffect
        val start = withFrameMillis { it }
        while (true) withFrameMillis { t = ((it - start) % 1200L) / 1200f }
    }
    Box(modifier.size(22.dp, 8.dp).drawBehind {
        val r = size.height / 2.6f
        for (i in 0..2) {
            val phase = ((t - i * 0.18f) % 1f + 1f) % 1f
            val a = if (reduced) 0.7f else 0.3f + 0.7f * kotlin.math.abs(kotlin.math.sin(phase * Math.PI)).toFloat()
            drawCircle(color.copy(alpha = a), r, Offset(size.width * (0.18f + i * 0.32f), size.height / 2))
        }
    })
}
