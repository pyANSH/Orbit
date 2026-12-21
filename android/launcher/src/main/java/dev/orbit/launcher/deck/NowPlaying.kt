// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import android.graphics.BitmapFactory
import android.util.Base64
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.Animatable
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.basicMarquee
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.Matrix
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.asComposePath
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.graphics.shapes.CornerRounding
import androidx.graphics.shapes.Morph
import androidx.graphics.shapes.RoundedPolygon
import androidx.graphics.shapes.circle
import androidx.graphics.shapes.rectangle
import androidx.graphics.shapes.toPath
import androidx.palette.graphics.Palette
import dev.orbit.launcher.ui.Gap
import dev.orbit.launcher.ui.Glyph
import dev.orbit.launcher.ui.IconButton48
import dev.orbit.launcher.ui.LevelSlider
import dev.orbit.launcher.ui.glass
import dev.orbit.launcher.ui.pressable
import dev.orbit.launcher.ui.rememberHaptics
import dev.orbit.shared.Deck
import dev.orbit.shared.DeckAction
import dev.orbit.shared.DeckMedia
import dev.orbit.shared.DeckVolume
import dev.orbit.shared.MediaControl
import dev.orbit.shared.R
import dev.orbit.ui.MotionKind
import dev.orbit.ui.Orbit
import dev.orbit.ui.Tabular
import dev.orbit.ui.motion
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

internal class Art(val image: ImageBitmap, val tint: Color?)

/** The album art of a snapshot (a small JPEG as a data URI) and the colour that stands out in it, off the main thread. */
@Composable
internal fun rememberArt(uri: String?): Art? = produceState<Art?>(null, uri) {
    value = if (uri == null) null else withContext(Dispatchers.Default) {
        runCatching {
            val bytes = Base64.decode(uri.substringAfter("base64,", ""), Base64.DEFAULT)
            val bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size) ?: return@runCatching null
            val p = Palette.from(bitmap).maximumColorCount(12).generate()
            val swatch = p.vibrantSwatch ?: p.lightVibrantSwatch ?: p.mutedSwatch ?: p.dominantSwatch
            Art(bitmap.asImageBitmap(), swatch?.rgb?.let { Color(it) })
        }.getOrNull()
    }
}.value

/**
 * What is playing, as one card: the art and the colour it lends the card, the title, who plays it, the three
 * controls, how far the track is, and the PC's volume. Other players wait below as one line each.
 */
@Composable
fun NowPlaying(media: List<DeckMedia>, volumes: List<DeckVolume>, client: DeckClient) {
    val c = Orbit.colors
    val scope = rememberCoroutineScope()
    val main = media.firstOrNull()
    var problem by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(problem) { if (problem != null) { delay(4500); problem = null } }

    fun control(m: DeckMedia, action: String) {
        scope.launch { controlMedia(client, m, action)?.let { problem = it } }
    }

    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        if (main != null) {
            val art = rememberArt(main.art)
            val tint by animateColorAsState(
                art?.tint?.let { lerp(c.surface, it, if (c.isDark) 0.26f else 0.18f).copy(alpha = 0.86f) } ?: c.surface.copy(alpha = if (c.isDark) 0.62f else 0.74f),
                motion(MotionKind.Smooth), label = "art tint",
            )
            val accent by animateColorAsState(art?.tint?.let { lerp(it, c.text, 0.35f) } ?: c.text, motion(MotionKind.Smooth), label = "art accent")
            Column(Modifier.fillMaxWidth().glass(RoundedCornerShape(24.dp), tint)) {
                Row(Modifier.padding(start = 16.dp, top = 16.dp, end = 16.dp), verticalAlignment = Alignment.CenterVertically) {
                    Box(Modifier.size(64.dp).clip(RoundedCornerShape(14.dp)).background(c.raised), contentAlignment = Alignment.Center) {
                        if (art != null) Image(art.image, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.size(64.dp))
                        else Glyph(if (main.kind == "phone") R.drawable.ic_phone else R.drawable.ic_speaker, c.faint, 24.dp)
                    }
                    Gap(w = 14.dp)
                    Column(Modifier.weight(1f)) {
                        Text(main.title, style = MaterialTheme.typography.titleMedium, color = c.text, maxLines = 1,
                            modifier = if (Orbit.reducedMotion) Modifier else Modifier.basicMarquee(iterations = 2))
                        Text(listOf(main.artist, main.device).filter { it.isNotBlank() }.joinToString(" · "),
                            style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
                Row(Modifier.fillMaxWidth().padding(horizontal = 8.dp, vertical = 6.dp), horizontalArrangement = Arrangement.SpaceEvenly, verticalAlignment = Alignment.CenterVertically) {
                    IconButton48(R.drawable.ic_previous, "Previous track", { control(main, MediaControl.PREVIOUS) }, tint = c.text, size = 22.dp, enabled = main.canPrev)
                    PlayPause(main.playing, accent, c.bg) { control(main, MediaControl.PLAY_PAUSE) }
                    IconButton48(R.drawable.ic_next, "Next track", { control(main, MediaControl.NEXT) }, tint = c.text, size = 22.dp, enabled = main.canNext)
                }
                TrackLine(main, accent)
                val volume = volumes.firstOrNull { it.id == main.id } ?: volumes.firstOrNull()
                if (volume != null) VolumeRow(volume, client, accent) { problem = it }
                Gap(h = 6.dp)
            }
        } else {
            // Nothing plays: the volume of the PCs is still worth a slider.
            volumes.take(2).forEach { v ->
                Column(Modifier.fillMaxWidth().glass(RoundedCornerShape(20.dp))) { VolumeRow(v, client, c.text, named = true) { problem = it } }
            }
        }
        media.drop(1).forEach { m ->
            Row(Modifier.fillMaxWidth().glass(RoundedCornerShape(16.dp)).padding(start = 16.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f).padding(vertical = 10.dp)) {
                    Text(m.title, style = MaterialTheme.typography.labelLarge, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Text(listOf(m.artist, m.device).filter { it.isNotBlank() }.joinToString(" · "), style = MaterialTheme.typography.labelMedium, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                IconButton48(if (m.playing) R.drawable.ic_pause else R.drawable.ic_play, if (m.playing) "Pause on ${m.device}" else "Play on ${m.device}", { control(m, MediaControl.PLAY_PAUSE) }, tint = c.text)
            }
        }
        problem?.let { Text(it, style = MaterialTheme.typography.labelMedium, color = c.bad, modifier = Modifier.padding(horizontal = 4.dp)) }
    }
}

/** Sends [action] to the player [m], showing play and pause at once; what went wrong, in words, or null. */
internal suspend fun controlMedia(client: DeckClient, m: DeckMedia, action: String): String? {
    if (action == MediaControl.PLAY_PAUSE) client.optimistic { s -> s.copy(media = s.media.map { if (it.id == m.id) it.copy(playing = !it.playing, at = System.currentTimeMillis(), positionMs = position(it)) else it }) }
    val r = client.run(DeckAction(type = Deck.MEDIA, id = m.id, arg = action))
    return if (r?.ok == true) null else r?.message?.ifBlank { null } ?: "Orbithread didn't answer."
}

internal fun position(m: DeckMedia, now: Long = System.currentTimeMillis()): Long? {
    val base = m.positionMs ?: return null
    val p = if (m.playing && m.at != null) base + (now - m.at!!).coerceAtLeast(0) else base
    return m.durationMs?.takeIf { it > 0 }?.let { p.coerceIn(0, it) } ?: p.coerceAtLeast(0)
}

/** How far the track is: a hairline that moves by itself while it plays, with the two times. */
@Composable
private fun TrackLine(m: DeckMedia, color: Color) {
    val c = Orbit.colors
    val duration = m.durationMs?.takeIf { it > 0 } ?: return
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(m.playing, m.at) {
        now = System.currentTimeMillis()
        while (m.playing) { delay(500); now = System.currentTimeMillis() }
    }
    val pos = position(m, now) ?: return
    val f = (pos.toFloat() / duration).coerceIn(0f, 1f)
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(MediaControl.clock(pos), style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.muted)
        Box(Modifier.weight(1f).padding(horizontal = 10.dp).height(3.dp).drawBehind {
            val r = androidx.compose.ui.geometry.CornerRadius(size.height / 2)
            drawRoundRect(c.raisedHover, cornerRadius = r)
            drawRoundRect(color, size = Size(size.width * f, size.height), cornerRadius = r)
        })
        Text(MediaControl.clock(duration), style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.muted)
    }
}

/** A PC's volume as a level you drag; the number follows the finger, the PC gets the value it is let go at. */
@Composable
private fun VolumeRow(v: DeckVolume, client: DeckClient, color: Color, named: Boolean = false, onProblem: (String) -> Unit) {
    val c = Orbit.colors
    val scope = rememberCoroutineScope()
    var dragging by remember { mutableStateOf<Float?>(null) }
    // Until Orbit's next snapshot carries the new level, show the one that was sent.
    var sent by remember(v.id) { mutableStateOf<Int?>(null) }
    LaunchedEffect(v.level) { sent = null }
    val level = dragging ?: ((sent ?: v.level) / 100f)
    Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp), verticalAlignment = Alignment.CenterVertically) {
        Glyph(if (v.muted && dragging == null && sent == null) R.drawable.ic_mute else R.drawable.ic_volume_up, c.muted, 18.dp)
        Gap(w = 12.dp)
        Column(Modifier.weight(1f)) {
            if (named) Text(v.device, style = MaterialTheme.typography.labelMedium, color = c.muted, modifier = Modifier.padding(top = 10.dp))
            LevelSlider(level, { dragging = it }, { f ->
                val value = (f * 100).toInt().coerceIn(0, 100)
                dragging = null
                sent = value
                scope.launch {
                    val r = client.run(DeckAction(type = Deck.VOLUME, id = v.id, value = value))
                    if (r?.ok != true) { sent = null; onProblem(r?.message?.ifBlank { null } ?: "Orbithread didn't answer.") }
                }
            }, "Volume on ${v.device}", color = color)
        }
        Gap(w = 12.dp)
        Text("${(level * 100).toInt()}", style = MaterialTheme.typography.labelLarge.merge(Tabular), color = c.muted, modifier = Modifier.width(28.dp))
    }
}

private val circle = RoundedPolygon.circle(numVertices = 8)
private val squircle = RoundedPolygon.rectangle(width = 1.9f, height = 1.9f, rounding = CornerRounding(0.62f, smoothing = 0.6f))
private val buttonMorph = Morph(circle, squircle)

/**
 * Play and pause as one button that changes shape with the music: a disc while paused, a soft square while it
 * plays, and inside it the triangle opens into the two bars. Both move on the same spring; with animations off they
 * simply switch.
 */
@Composable
fun PlayPause(playing: Boolean, color: Color, on: Color, size: Dp = 64.dp, onClick: () -> Unit) {
    val spec = motion<Float>(MotionKind.Bouncy)
    val t = remember { Animatable(if (playing) 1f else 0f) }
    LaunchedEffect(playing) { t.animateTo(if (playing) 1f else 0f, spec) }
    val haptics = rememberHaptics()
    val path = remember { android.graphics.Path() }
    Box(
        Modifier.size(size).pressable(haptic = false) { haptics.confirm(); onClick() }
            .semantics { role = Role.Button; contentDescription = if (playing) "Pause" else "Play" }
            .drawBehind {
                val p = t.value
                // the container: disc → soft square (androidx.graphics.shapes morphs the outline)
                val outline = buttonMorph.toPath(p.coerceIn(0f, 1f), path).asComposePath()
                val m = Matrix().apply { translate(this@drawBehind.size.width / 2, this@drawBehind.size.height / 2); scale(this@drawBehind.size.minDimension / 2 * 0.86f, this@drawBehind.size.minDimension / 2 * 0.86f) }
                outline.transform(m)
                drawPath(outline, color)
                // the glyph: each half of the triangle becomes one bar
                val w = this@drawBehind.size.minDimension * 0.30f
                val h = this@drawBehind.size.minDimension * 0.34f
                val cx = this@drawBehind.size.width / 2 + (1 - p) * w * 0.10f
                val cy = this@drawBehind.size.height / 2
                val gap = w * 0.22f * p
                fun x(v: Float) = cx + v
                val left = Path().apply {
                    moveTo(x(-w / 2), cy - h / 2)
                    lineTo(x(-gap), cy - h / 2 + (1 - p) * h / 4)
                    lineTo(x(-gap), cy + h / 2 - (1 - p) * h / 4)
                    lineTo(x(-w / 2), cy + h / 2)
                    close()
                }
                val right = Path().apply {
                    moveTo(x(gap), cy - h / 2 + (1 - p) * h / 4)
                    lineTo(x(w / 2), cy - h / 2 + (1 - p) * h / 2)
                    lineTo(x(w / 2), cy + h / 2 - (1 - p) * h / 2)
                    lineTo(x(gap), cy + h / 2 - (1 - p) * h / 4)
                    close()
                }
                drawPath(left, on)
                drawPath(right, on)
            },
    )
}
