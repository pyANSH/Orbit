// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.ui

import android.annotation.SuppressLint
import android.app.WallpaperColors
import android.app.WallpaperManager
import android.content.Context
import android.os.Build
import android.os.Handler
import android.os.Looper
import androidx.compose.animation.core.Animatable
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.waitForUpOrCancellation
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.hapticfeedback.HapticFeedback
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.ProgressBarRangeInfo
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.disabled
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.onLongClick
import androidx.compose.ui.semantics.progressBarRangeInfo
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.setProgress
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import dev.orbit.launcher.apps.AppRepo
import dev.orbit.shared.ui.Motion
import dev.orbit.ui.MotionKind
import dev.orbit.ui.Orbit
import dev.orbit.ui.OrbitSprings
import dev.orbit.ui.motion
import kotlinx.coroutines.launch

// The launcher's small building blocks. Every control here is at least 48 dp to the touch, says what it is to a
// screen reader, answers a press at once (scale, haptic) and stays still when animations are turned off.

@Composable
fun Glyph(res: Int, tint: Color = Orbit.colors.muted, size: Dp = 18.dp, modifier: Modifier = Modifier, description: String? = null) =
    Icon(painterResource(res), contentDescription = description, tint = tint, modifier = modifier.size(size))

/** A drawable of the shared icon set by the name the deck snapshot carries ("ic_lock"); the Orbit mark when unknown. */
@SuppressLint("DiscouragedApi") // the name comes from Orbit's snapshot; res/raw/keep.xml keeps the whole ic_* set
@Composable
fun iconByName(name: String): Int {
    val context = LocalContext.current
    return remember(name) {
        name.takeIf { Regex("ic_[a-z0-9_]{1,40}").matches(it) }
            ?.let { context.resources.getIdentifier(it, "drawable", context.packageName) }?.takeIf { it != 0 }
            ?: dev.orbit.shared.R.drawable.ic_orbit
    }
}

/** Haptics for a press, a confirmed action, a refusal and a tick of a scrubber or slider. */
class Haptics(private val h: HapticFeedback) {
    fun tick() = h.performHapticFeedback(HapticFeedbackType.SegmentTick)
    fun confirm() = h.performHapticFeedback(HapticFeedbackType.Confirm)
    fun reject() = h.performHapticFeedback(HapticFeedbackType.Reject)
    fun press() = h.performHapticFeedback(HapticFeedbackType.ContextClick)
    fun long() = h.performHapticFeedback(HapticFeedbackType.LongPress)
}

@Composable
fun rememberHaptics(): Haptics = LocalHapticFeedback.current.let { h -> remember(h) { Haptics(h) } }

/**
 * Press feedback for anything tappable: the element shrinks to [Motion.pressScale] under the finger and springs back
 * (not with reduced motion), with a light haptic on the way down. [onClick] runs on release, like a button.
 */
fun Modifier.pressable(enabled: Boolean = true, haptic: Boolean = true, onLongClick: (() -> Unit)? = null, onClick: () -> Unit): Modifier = composed {
    val scale = remember { Animatable(1f) }
    val reduced = Orbit.reducedMotion
    val scope = rememberCoroutineScope()
    val haptics = rememberHaptics()
    val click by rememberUpdatedState(onClick)
    val long by rememberUpdatedState(onLongClick)
    graphicsLayer { scaleX = scale.value; scaleY = scale.value }
        // A screen reader and a keyboard press it through these; a finger goes through the gesture below.
        .semantics {
            if (!enabled) disabled()
            else {
                onClick { click(); true }
                if (onLongClick != null) onLongClick { long?.invoke(); true }
            }
        }
        .pointerInput(enabled, onLongClick != null) {
            if (!enabled) return@pointerInput
            detectTapGestures(
                onPress = {
                    if (!reduced) scope.launch { scale.animateTo(Motion.pressScale, OrbitSprings.snappy()) }
                    tryAwaitRelease()
                    scope.launch { scale.animateTo(1f, OrbitSprings.snappy()) }
                },
                onLongPress = if (onLongClick != null) { { haptics.long(); long?.invoke() } } else null,
                onTap = { if (haptic) haptics.press(); click() },
            )
        }
}

/** Orbit's glass: the surface colour, see-through enough for the wallpaper to tint it, with a hairline edge. */
@Composable
fun Modifier.glass(shape: Shape = RoundedCornerShape(20.dp)): Modifier {
    val c = Orbit.colors
    return this.clip(shape).background(c.surface.copy(alpha = if (c.isDark) 0.62f else 0.72f), shape)
        .border(1.dp, c.line.copy(alpha = if (c.isDark) 0.7f else 0.9f), shape)
}

/** Section label: small capitals with air between the letters. */
@Composable
fun SectionLabel(text: String, modifier: Modifier = Modifier) {
    Text(text.uppercase(), style = MaterialTheme.typography.labelSmall, color = Orbit.colors.faint, modifier = modifier)
}

/** The primary button: one per screen at most. */
@Composable
fun PrimaryButton(label: String, onClick: () -> Unit, modifier: Modifier = Modifier) {
    val c = Orbit.colors
    Box(
        modifier.defaultMinSize(minHeight = 48.dp).pressable(onClick = onClick).clip(RoundedCornerShape(999.dp)).background(c.accent)
            .padding(horizontal = 22.dp).semantics(mergeDescendants = true) { role = Role.Button },
        contentAlignment = Alignment.Center,
    ) { Text(label, style = MaterialTheme.typography.labelLarge, color = c.accentText, maxLines = 1) }
}

/** A quiet button: a pill on the raised layer. */
@Composable
fun QuietButton(label: String, onClick: () -> Unit, modifier: Modifier = Modifier, color: Color = Orbit.colors.text, enabled: Boolean = true) {
    val c = Orbit.colors
    Box(
        modifier.defaultMinSize(minHeight = 48.dp, minWidth = 48.dp).pressable(enabled = enabled, onClick = onClick)
            .clip(RoundedCornerShape(999.dp)).background(c.raised.copy(alpha = 0.9f)).border(1.dp, c.line, RoundedCornerShape(999.dp))
            .padding(horizontal = 18.dp).semantics(mergeDescendants = true) { role = Role.Button },
        contentAlignment = Alignment.Center,
    ) { Text(label, style = MaterialTheme.typography.labelLarge, color = if (enabled) color else c.faint, maxLines = 1, overflow = TextOverflow.Ellipsis) }
}

/** An icon alone, on a 48 dp target. */
@Composable
fun IconButton48(res: Int, description: String, onClick: () -> Unit, modifier: Modifier = Modifier, tint: Color = Orbit.colors.muted, size: Dp = 20.dp, enabled: Boolean = true) {
    Box(
        modifier.size(48.dp).pressable(enabled = enabled, onClick = onClick).semantics { role = Role.Button; contentDescription = description },
        contentAlignment = Alignment.Center,
    ) { Glyph(res, if (enabled) tint else tint.copy(alpha = 0.35f), size) }
}

/** An on/off switch whose knob slides on a spring and whose colour eases in. The whole row it sits in should toggle it. */
@Composable
fun OrbitSwitch(on: Boolean, modifier: Modifier = Modifier) {
    val c = Orbit.colors
    val spec = motion<Float>(MotionKind.Smooth)
    val t = remember { Animatable(if (on) 1f else 0f) }
    LaunchedEffect(on) { t.animateTo(if (on) 1f else 0f, spec) }
    Box(
        modifier.size(52.dp, 32.dp).drawBehind {
            val p = t.value.coerceIn(0f, 1f)
            val track = androidx.compose.ui.graphics.lerp(c.raisedHover, c.live, p)
            drawRoundRect(track, cornerRadius = CornerRadius(size.height / 2))
            val r = size.height / 2 - 4.dp.toPx()
            val x = size.height / 2 + (size.width - size.height) * t.value
            drawCircle(if (c.isDark) Color.White else Color.White, r, Offset(x, size.height / 2))
        },
    )
}

/**
 * A slider that is one filled bar, like a level: drag anywhere on it or tap a spot. [onChange] follows the finger,
 * [onDone] is the value it was let go at (the one worth sending).
 */
@Composable
fun LevelSlider(
    value: Float, onChange: (Float) -> Unit, onDone: (Float) -> Unit, description: String, modifier: Modifier = Modifier,
    color: Color = Orbit.colors.text, enabled: Boolean = true,
) {
    val c = Orbit.colors
    val haptics = rememberHaptics()
    val current by rememberUpdatedState(value)
    val change by rememberUpdatedState(onChange)
    val done by rememberUpdatedState(onDone)
    var last by remember { mutableStateOf(value) }
    Box(
        modifier.fillMaxWidth().height(48.dp)
            .semantics {
                contentDescription = description
                stateDescription = "${(value * 100).toInt()} percent"
                progressBarRangeInfo = ProgressBarRangeInfo(value, 0f..1f)
                if (enabled) setProgress { v -> done(v.coerceIn(0f, 1f)); true }
            }
            .pointerInput(enabled) {
                if (!enabled) return@pointerInput
                detectTapGestures { o -> val v = (o.x / size.width).coerceIn(0f, 1f); haptics.tick(); change(v); done(v) }
            }
            .pointerInput(enabled) {
                if (!enabled) return@pointerInput
                detectHorizontalDragGestures(
                    onDragStart = { last = current },
                    onDragEnd = { done(last) }, onDragCancel = { done(last) },
                ) { ch, dx ->
                    ch.consume()
                    val before = (last * 10).toInt()
                    last = (last + dx / size.width).coerceIn(0f, 1f)
                    if ((last * 10).toInt() != before) haptics.tick()
                    change(last)
                }
            }
            .drawBehind {
                val h = 8.dp.toPx()
                val y = (size.height - h) / 2
                val r = CornerRadius(h / 2)
                drawRoundRect(c.raisedHover.copy(alpha = 0.9f), Offset(0f, y), Size(size.width, h), r)
                val w = (size.width * value.coerceIn(0f, 1f)).coerceAtLeast(h)
                drawRoundRect(if (enabled) color else c.faint, Offset(0f, y), Size(w, h), r)
            },
    )
}

/** An app's icon, decoded off the main thread and kept; a soft disc stands in until it is there. */
@Composable
fun AppIcon(key: String, size: Dp, modifier: Modifier = Modifier) {
    val context = LocalContext.current
    val repo = remember { AppRepo.get(context) }
    val px = with(LocalDensity.current) { ICON_DP.dp.roundToPx() }
    var bitmap by remember(key) { mutableStateOf<ImageBitmap?>(repo.cachedIcon(key)) }
    LaunchedEffect(key) { if (bitmap == null) bitmap = repo.icon(key, px) }
    val b = bitmap
    if (b != null) Image(b, contentDescription = null, modifier = modifier.size(size))
    else Box(modifier.size(size).padding(size / 10).clip(CircleShape).background(Orbit.colors.raised.copy(alpha = 0.6f)))
}

/** An app's icon with, when [dot], the small dot that says a notification is waiting (in the live colour, ringed so it holds on any icon). */
@Composable
fun AppIcon(key: String, size: Dp, dot: Boolean, modifier: Modifier = Modifier) {
    val c = Orbit.colors
    Box(modifier.size(size)) {
        AppIcon(key, size)
        if (dot) Box(Modifier.align(Alignment.TopEnd).size(size / 4.4f).clip(CircleShape).background(c.bg).padding(1.5.dp).clip(CircleShape).background(c.live))
    }
}

/** Icons are drawn once at this size and scaled down where they are shown smaller. */
private const val ICON_DP = 56

/** A row with a title, a line of help under it, and something at its end. The whole row is the touch target. */
@Composable
fun SettingRow(title: String, help: String? = null, onClick: (() -> Unit)? = null, toggled: Boolean? = null, end: @Composable () -> Unit = {}) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().defaultMinSize(minHeight = 64.dp)
            .then(if (onClick != null) Modifier.clickable(remember { MutableInteractionSource() }, null, onClick = onClick) else Modifier)
            .semantics(mergeDescendants = true) {
                if (toggled != null) { role = Role.Switch; toggleableState = if (toggled) ToggleableState.On else ToggleableState.Off }
            }
            .padding(horizontal = 20.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        androidx.compose.foundation.layout.Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleMedium, color = c.text)
            if (help != null) {
                Spacer(Modifier.height(2.dp))
                Text(help, style = MaterialTheme.typography.bodySmall, color = c.muted)
            }
        }
        end()
    }
}

@Composable
fun Hairline(modifier: Modifier = Modifier) {
    Box(modifier.fillMaxWidth().height(1.dp).background(Orbit.colors.line.copy(alpha = 0.6f)))
}

@Composable
fun Gap(h: Dp = 0.dp, w: Dp = 0.dp) = Spacer(Modifier.height(h).width(w))

/**
 * Whether the wallpaper behind the launcher is a light one (then text is dark). Android says so itself from 12 on
 * ("this wallpaper supports dark text"); before that it is judged from the wallpaper's main colour. No permission:
 * these are the colours Android publishes to every app, not the picture.
 */
@Composable
fun rememberLightWallpaper(): Boolean {
    val context = LocalContext.current
    var light by remember { mutableStateOf(lightWallpaper(context)) }
    DisposableEffect(context) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O_MR1) return@DisposableEffect onDispose { }
        val manager = WallpaperManager.getInstance(context)
        val listener = WallpaperManager.OnColorsChangedListener { colors, which ->
            if (which and WallpaperManager.FLAG_SYSTEM != 0) light = isLight(colors)
        }
        runCatching { manager.addOnColorsChangedListener(listener, Handler(Looper.getMainLooper())) }
        light = lightWallpaper(context)
        onDispose { runCatching { manager.removeOnColorsChangedListener(listener) } }
    }
    return light
}

private fun lightWallpaper(context: Context): Boolean {
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O_MR1) return false
    return runCatching { isLight(WallpaperManager.getInstance(context).getWallpaperColors(WallpaperManager.FLAG_SYSTEM)) }.getOrDefault(false)
}

private fun isLight(colors: WallpaperColors?): Boolean {
    if (colors == null || Build.VERSION.SDK_INT < Build.VERSION_CODES.O_MR1) return false
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) return colors.colorHints and WallpaperColors.HINT_SUPPORTS_DARK_TEXT != 0
    return Color(colors.primaryColor.toArgb()).luminance() > 0.6f
}

/** Semantics for a tile that acts like a button. */
fun Modifier.button(description: String): Modifier = semantics(mergeDescendants = true) { role = Role.Button; contentDescription = description }

/** Tracks a finger from down to up without taking the gesture from anything else. */
suspend fun androidx.compose.ui.input.pointer.PointerInputScope.touches(onDown: () -> Unit, onUp: (tap: Boolean) -> Unit) {
    awaitEachGesture {
        awaitFirstDown(requireUnconsumed = false)
        onDown()
        val up = waitForUpOrCancellation()
        onUp(up != null)
    }
}

/** Scrolling content melts into the page at its top and bottom edge instead of being cut by a line. */
fun Modifier.fadeEdges(top: Dp = 14.dp, bottom: Dp = 36.dp): Modifier =
    graphicsLayer { compositingStrategy = androidx.compose.ui.graphics.CompositingStrategy.Offscreen }.drawWithContent {
        drawContent()
        val t = (top.toPx() / size.height).coerceIn(0f, 0.4f)
        val b = (bottom.toPx() / size.height).coerceIn(0f, 0.4f)
        drawRect(
            androidx.compose.ui.graphics.Brush.verticalGradient(0f to Color.Transparent, t to Color.Black, 1f - b to Color.Black, 1f to Color.Transparent),
            blendMode = androidx.compose.ui.graphics.BlendMode.DstIn,
        )
    }
