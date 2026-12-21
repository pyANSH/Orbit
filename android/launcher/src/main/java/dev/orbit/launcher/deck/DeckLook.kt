// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import android.app.Activity
import androidx.activity.compose.LocalActivity
import androidx.compose.animation.core.AnimationSpec
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.preferredFrameRate
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import dev.orbit.ui.DarkColors
import dev.orbit.ui.Orbit
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withTimeoutOrNull
import kotlin.math.abs

// The deck's look, inspired by hardware control decks: keys on plain black, told apart by thin lines and never by a
// lighter fill, whatever the wallpaper.

/** The lines between the deck's keys and around its cards. */
internal val DeckLine = Color(0xFF3A3A40)

/** Orbit's dark colours with every layer black; what was a lighter layer is an outline here. */
internal val DeckColors = DarkColors.copy(bg = Color.Black, surface = Color.Black, raised = Color.Black, line = DeckLine)

/**
 * One grid of [columns] by [rows] equal cells: a rounded frame and a shared line between neighbours. [light] runs in the
 * lines; [grown] (0 to 1) draws them out from their middles.
 */
internal fun Modifier.gridLines(columns: Int, rows: Int, corner: Dp, light: GridLight? = null, grown: () -> Float = { 1f }): Modifier = clip(RoundedCornerShape(corner)).drawWithContent {
    drawContent()
    val g = grown()
    fun lines(brush: Brush, stroke: Float, alpha: Float) {
        val dx = size.width / 2 * (1 - g)
        val dy = size.height / 2 * (1 - g)
        for (i in 1 until columns) (size.width * i / columns).let { drawLine(brush, Offset(it, dy), Offset(it, size.height - dy), stroke) }
        for (i in 1 until rows) (size.height * i / rows).let { drawLine(brush, Offset(dx, it), Offset(size.width - dx, it), stroke) }
        drawRoundRect(brush, Offset(stroke / 2, stroke / 2), Size(size.width - stroke, size.height - stroke), CornerRadius(corner.toPx() - stroke / 2), alpha, Stroke(stroke))
    }
    lines(SolidColor(DeckLine), 1.dp.toPx(), g)
    light?.waves?.forEach { lines(ring(it, Size(size.width / columns, size.height / rows)), 2.dp.toPx(), 1f) }
}

/** The sideways deck lies over this page: it can't be seen, so its clocks stand still and cost no frames. */
internal val LocalUnderDeck = compositionLocalOf { false }

/** Where the layout sits at a given minute: a step aside every minute, so no line or letter stays on the same pixels. */
object DeckDrift {
    const val STEP_DP = 2
    const val X_STEPS = 4
    const val Y_STEPS = 3

    /** The offset in dp. Each axis goes back and forth at its own length, so the two together cross the whole area. */
    fun at(minute: Long): Pair<Int, Int> = swing(minute, X_STEPS) * STEP_DP to swing(minute, Y_STEPS) * STEP_DP

    /** 0, 1 … [reach] … 0 … -[reach] … -1, and again. */
    private fun swing(minute: Long, reach: Int): Int = reach - abs(Math.floorMod(minute + reach, 4L * reach).toInt() - 2 * reach)
}

/**
 * An untouched deck gets darker: it lies there for hours, and what is bright and stands still wears the screen most.
 * Any touch, or a new question ([DeckRest.wake]), brings it back.
 *
 * With [oneHz] on it is then also [slow], drawing only once a second: everything that moves waits in [tick] and wakes on the same whole second, so
 * it all lands in one frame. A screen that can go down to 1 Hz can then stay there; any other just has less to do.
 * [busy]: something is being chosen on it, which is no rest.
 */
@Stable
internal class DeckRest(private val oneHz: () -> Boolean = { false }, private val busy: () -> Boolean) {
    private var quiet by mutableStateOf(false)
    val resting by derivedStateOf { quiet && !busy() }
    val slow by derivedStateOf { resting && oneHz() }
    private var touched by mutableIntStateOf(0)

    fun wake() { quiet = false; touched++ }

    /** Counts the quiet while the deck is on screen; coming back to it starts over. */
    suspend fun watch() = snapshotFlow { touched }.collectLatest { quiet = false; delay(AFTER_MS); quiet = true }

    /** Waits [ms]; when [slow] until the next whole second, or until that is over. */
    suspend fun tick(ms: Long) {
        if (!slow) delay(ms) else withTimeoutOrNull(toSecond(System.currentTimeMillis())) { snapshotFlow { slow }.first { !it } }
    }

    companion object {
        const val AFTER_MS = 60_000L
        const val FADE_MS = 2_000
        const val ALL = 0.78f // words stay readable on black
        const val PICTURE = 0.55f // on top of [ALL]: covers and key pictures

        /** From [now] to the next whole second, never 0. */
        fun toSecond(now: Long): Long = 1_000L - Math.floorMod(now, 1_000L)
    }
}

/**
 * Asks for the slowest screen while [rest] is slow, once the deck has faded: 1 frame a second where Android lets an app ask
 * for that (15 and up, on screens with a variable rate), and the slowest rate the screen lists everywhere.
 */
@Composable
internal fun Modifier.slowScreen(rest: DeckRest): Modifier {
    val activity = LocalActivity.current
    var slow by remember { mutableStateOf(false) }
    LaunchedEffect(rest.slow, activity) {
        if (!rest.slow) return@LaunchedEffect
        delay(DeckRest.FADE_MS + 500L)
        try {
            slow = true
            activity?.askForRate(activity.slowestRate())
            awaitCancellation()
        } finally {
            slow = false
            activity?.askForRate(0f)
        }
    }
    return if (slow) preferredFrameRate(1f) else this
}

/** The slowest rate at the resolution in use: another resolution would make the screen blink. 0, Android's own choice, when unknown. */
private fun Activity.slowestRate(): Float {
    @Suppress("DEPRECATION") val display = windowManager.defaultDisplay ?: return 0f
    val mode = display.mode ?: return 0f
    return display.supportedModes.filter { it.physicalWidth == mode.physicalWidth && it.physicalHeight == mode.physicalHeight }.minOfOrNull { it.refreshRate } ?: 0f
}

private fun Activity.askForRate(rate: Float) {
    if (window.attributes.preferredRefreshRate != rate) window.attributes = window.attributes.apply { preferredRefreshRate = rate }
}

/** Sees every finger that comes down, takes none of them. */
internal fun Modifier.wakes(rest: DeckRest): Modifier = pointerInput(rest) {
    awaitPointerEventScope { while (true) if (awaitPointerEvent(PointerEventPass.Initial).changes.any { it.pressed != it.previousPressed }) rest.wake() }
}

/** Moves what it is on by [DeckDrift], once a minute while the launcher is on screen: gliding, or in one frame without [glides]. */
@Composable
internal fun Modifier.drifting(glides: Boolean = true): Modifier {
    val lifecycle = LocalLifecycleOwner.current
    var minute by remember { mutableLongStateOf(System.currentTimeMillis() / 60_000L) }
    LaunchedEffect(lifecycle) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            while (true) {
                val now = System.currentTimeMillis()
                minute = now / 60_000L
                delay(60_000L - now % 60_000L)
            }
        }
    }
    val (x, y) = DeckDrift.at(minute)
    // too slow to be seen as a movement
    val spec: AnimationSpec<Float> = if (Orbit.reducedMotion || !glides) snap() else tween(3_000)
    val dx = animateFloatAsState(x.toFloat(), spec, label = "drift x")
    val dy = animateFloatAsState(y.toFloat(), spec, label = "drift y")
    return graphicsLayer {
        translationX = dx.value.dp.toPx()
        translationY = dy.value.dp.toPx()
    }
}
