// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import androidx.compose.animation.AnimatedContentTransitionScope
import androidx.compose.animation.ContentTransform
import androidx.compose.animation.SizeTransform
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.LinearOutSlowInEasing
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathMeasure
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import dev.orbit.ui.Orbit
import dev.orbit.ui.OrbitSprings
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import kotlin.math.hypot
import kotlin.math.sin

// How the deck moves. Each movement says something (what was pressed, what came of it, what changed), ends by itself, and
// is left out with Android's animations off.

/** The light in the grid's lines: a press sends a ring of it out from the finger, and it runs along the lines to the edge. */
@Stable
internal class GridLight(private val scope: CoroutineScope, private val still: Boolean) {
    /** [x] and [y] in cells: 1.5 is the middle of the second column. */
    class Wave(val x: Float, val y: Float, val color: Color) { val age = Animatable(0f) }

    val waves = mutableStateListOf<Wave>()

    fun send(x: Float, y: Float, color: Color = Color.White) {
        if (still) return
        if (waves.size >= MOST) waves.removeAt(0)
        val wave = Wave(x, y, color)
        waves += wave
        scope.launch { try { wave.age.animateTo(1f, tween(WAVE_MS, easing = LinearOutSlowInEasing)) } finally { waves -= wave } }
    }

    companion object {
        const val MOST = 5
        const val WAVE_MS = 1_000
    }
}

@Composable
internal fun rememberGridLight(): GridLight {
    val scope = rememberCoroutineScope()
    val still = Orbit.reducedMotion
    return remember(still) { GridLight(scope, still) }
}

/** A finger on the cell at [column], [row] sends light from where it came down. Takes nothing from the cell. */
internal fun Modifier.sends(light: GridLight, column: Int, row: Int): Modifier = pointerInput(light, column, row) {
    awaitPointerEventScope {
        while (true) awaitPointerEvent(PointerEventPass.Initial).changes.forEach {
            if (it.pressed && !it.previousPressed) light.send(column + it.position.x / size.width, row + it.position.y / size.height)
        }
    }
}

/** The brush that shows only the ring of [w] at its age, on a grid whose cells are [cell]. */
internal fun DrawScope.ring(w: GridLight.Wave, cell: Size): Brush {
    val band = size.maxDimension * 0.17f
    val r = w.age.value * hypot(size.width, size.height)
    val end = r + band
    return Brush.radialGradient(
        ((r - band) / end).coerceAtLeast(0f) to Color.Transparent, r / end to w.color.copy(alpha = 1f - w.age.value), 1f to Color.Transparent,
        center = Offset(w.x * cell.width, w.y * cell.height), radius = end,
    )
}

/** 0 → 1 once, when what it is for first shows; [stage] cuts it into parts that follow each other. */
@Composable
internal fun rememberArrival(): () -> Float {
    val reduced = Orbit.reducedMotion
    val t = remember { Animatable(if (reduced) 1f else 0f) }
    LaunchedEffect(Unit) { t.animateTo(1f, tween(ARRIVAL_MS, easing = LinearEasing)) }
    return t::value
}

private const val ARRIVAL_MS = 850

/** The part of [t] that begins at [from] and takes [span], as its own 0 → 1. */
internal fun stage(t: Float, from: Float, span: Float): Float = ((t - from) / span).coerceIn(0f, 1f)

/** Goes a little past its goal and settles. */
internal val Overshoot = CubicBezierEasing(0.34f, 1.5f, 0.64f, 1f)
internal val Settle = FastOutSlowInEasing

/** One picture gives way to another with a small jump. */
internal fun <T> pop(reduced: Boolean): AnimatedContentTransitionScope<T>.() -> ContentTransform = {
    if (reduced) (fadeIn(snap()) togetherWith fadeOut(snap())) using SizeTransform(clip = false) { _, _ -> snap() }
    else (scaleIn(OrbitSprings.bouncy(), 0.4f) + fadeIn(tween(120))) togetherWith (scaleOut(tween(110), 0.6f) + fadeOut(tween(90))) using SizeTransform(clip = false) { _, _ -> snap() }
}

/** Words or a number give way upwards; the new ones show once the old ones are gone, so the two are never read together. */
internal fun <T> rise(reduced: Boolean): AnimatedContentTransitionScope<T>.() -> ContentTransform = {
    if (reduced) (fadeIn(snap()) togetherWith fadeOut(snap())) using SizeTransform(clip = false) { _, _ -> snap() }
    else (slideInVertically(OrbitSprings.smooth()) { it / 2 } + fadeIn(tween(200, 100))) togetherWith (slideOutVertically(tween(150)) { -it / 2 } + fadeOut(tween(100))) using SizeTransform(clip = false) { _, _ -> OrbitSprings.smooth() }
}

/** The next track comes from the side its button is on: [way] is 1 or -1. */
internal fun <T> turn(reduced: Boolean, way: () -> Int): AnimatedContentTransitionScope<T>.() -> ContentTransform = {
    if (reduced) (fadeIn(snap()) togetherWith fadeOut(snap())) using SizeTransform(clip = false) { _, _ -> snap() }
    else (slideInHorizontally(OrbitSprings.smooth()) { it / 2 * way() } + scaleIn(OrbitSprings.smooth(), 0.9f) + fadeIn(tween(260))) togetherWith
        (slideOutHorizontally(OrbitSprings.smooth()) { -it / 2 * way() } + scaleOut(OrbitSprings.smooth(), 0.9f) + fadeOut(tween(180))) using SizeTransform(clip = false) { _, _ -> snap() }
}

/** A point of light with a tail that runs around [outline]; [lap] is how far around it is, 0 to 1. */
internal class Comet {
    private val measure = PathMeasure()
    private val piece = Path()

    fun draw(scope: DrawScope, outline: Path, lap: Float, color: Color, stroke: Float) {
        measure.setPath(outline, true)
        val all = measure.length
        val step = all * TAIL / PARTS
        for (i in 0 until PARTS) {
            val from = Math.floorMod(((lap - TAIL) * all + i * step).toInt(), all.toInt().coerceAtLeast(1)).toFloat()
            piece.reset()
            measure.getSegment(from, minOf(from + step + 1f, all), piece, true)
            if (from + step > all) measure.getSegment(0f, from + step - all, piece, true)
            scope.drawPath(piece, color.copy(alpha = color.alpha * (i + 1f) / PARTS), style = Stroke(stroke, cap = if (i == PARTS - 1) StrokeCap.Round else StrokeCap.Butt))
        }
    }

    private companion object {
        const val TAIL = 0.42f
        const val PARTS = 14
    }
}

/** Fills [into] with the foot of a box up to [level] (0 to 1), its surface a wave of height [swell] at time [ms]. */
internal fun liquid(into: Path, size: Size, level: Float, swell: Float, ms: Long) {
    val top = size.height * (1f - level)
    into.reset()
    into.moveTo(0f, size.height)
    for (i in 0..SWELL_POINTS) {
        val x = i / SWELL_POINTS.toFloat()
        into.lineTo(size.width * x, top + swell * sin(x * 7f + (ms % 100_000L) / 130f))
    }
    into.lineTo(size.width, size.height)
    into.close()
}

private const val SWELL_POINTS = 24
