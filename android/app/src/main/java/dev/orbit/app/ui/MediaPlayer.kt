// SPDX-License-Identifier: GPL-3.0-or-later
@file:OptIn(ExperimentalMaterial3Api::class)

package dev.orbit.app.ui

import android.graphics.BitmapFactory
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.SizeTransform
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.app.data.OrbitState
import dev.orbit.shared.ApiResult
import dev.orbit.shared.AudioOutput
import dev.orbit.shared.AudioOutputs
import dev.orbit.app.medialink.PcMedia
import dev.orbit.shared.Device
import dev.orbit.shared.MediaLinks
import dev.orbit.shared.Media
import dev.orbit.shared.MediaControl
import kotlinx.coroutines.delay

/**
 * Player callbacks (PROTOCOL 22). [control]: transport / seek on a device. [outputs] / [setOutput]: a PC's audio
 * outputs. [phoneOutput]: this phone → the system output switcher; another phone → `output_picker` via a PC.
 */
class MediaCallbacks(
    val control: (Device, String, Long?) -> Unit,
    val outputs: suspend (Device) -> ApiResult<AudioOutputs>,
    val setOutput: (Device, AudioOutput) -> Unit,
    val phoneOutput: (Device) -> Unit,
)

/** Devices with a player: online (or this phone) with a media session; playing ones first. */
fun mediaDevices(state: OrbitState): List<Device> =
    state.visible.filter { it.media != null && !it.isAccessory && (it.online || it.id == state.selfId) }
        .sortedBy { if (it.media?.playing == true) 0 else 1 }

/**
 * Floating mini player (REDESIGN 4.2): glass pill above the bottom edge; tap or swipe up morphs it into the full
 * player (shared bounds), swipe down / back collapses. [players]: every device with a session, the first shown.
 */
@Composable
fun FloatingPlayer(players: List<Device>, selfId: String, busy: Set<String>, cb: MediaCallbacks, modifier: Modifier = Modifier) {
    var expanded by rememberSaveable { mutableStateOf(false) }
    var pickedId by rememberSaveable { mutableStateOf<String?>(null) }
    val d = players.firstOrNull { it.id == pickedId } ?: players.firstOrNull() ?: return
    BackHandler(expanded) { expanded = false }
    AnimatedContent(
        expanded, modifier,
        transitionSpec = {
            (fadeIn(tween(180)) togetherWith fadeOut(tween(120))).using(SizeTransform(clip = false) { _, _ -> OrbitSprings.smooth() })
        },
        label = "player",
    ) { full ->
        val swipe = Modifier.pointerInput(full) {
            var total = 0f
            detectVerticalDragGestures(
                onDragStart = { total = 0f },
                onDragEnd = { if (!full && total < -40f) expanded = true else if (full && total > 60f) expanded = false },
            ) { change, dy -> total += dy; change.consume() }
        }
        if (full) FullPlayer(d, players, d.id == selfId, busy, cb, onPick = { pickedId = it.id }, onCollapse = { expanded = false }, modifier = swipe)
        else MiniPlayer(d, d.id == selfId, busy, cb, onExpand = { expanded = true }, modifier = swipe)
    }
}

@Composable
private fun MiniPlayer(d: Device, isSelf: Boolean, busy: Set<String>, cb: MediaCallbacks, onExpand: () -> Unit, modifier: Modifier) {
    val m = d.media ?: return
    val c = Orbit.colors
    val interaction = remember { MutableInteractionSource() }
    Row(
        modifier.padding(horizontal = 12.dp).fillMaxWidth().heightIn(min = 64.dp).shadow(12.dp, IslandShape, clip = false)
            // Light theme: opaque, because the shadow shows through the see-through glass as a grey strip.
            .clip(IslandShape).background(if (c.isDark) c.glass else c.surface)
            .clickable(interaction, null, role = Role.Button, onClickLabel = "Open player", onClick = onExpand)
            .padding(start = 10.dp, end = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        MediaArt(m, 44.dp)
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(m.line.ifBlank { "Playing" }, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(if (isSelf) "This phone" else d.name, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1)
        }
        if (!isSelf) PlayHereButton(d)
        Transport(d, m, busy, cb, small = true)
    }
}

/** One tap: this PC's audio plays on this phone (and its connected earphones) instead — tap again to move it back. */
@Composable
private fun PlayHereButton(d: Device) {
    if (!PcMedia.canListen(d)) return
    val ctx = LocalContext.current
    val running by PcMedia.running.collectAsState()
    val here = running[MediaLinks.LISTEN]?.pcId == d.id
    IconBtn(R.drawable.ic_headphones, if (here) "Play on ${d.name} again" else "Play on this phone",
        { PcMedia.toggleListen(ctx, d.id, d.name) }, tint = if (here) Orbit.colors.accent else Orbit.colors.text)
}

@Composable
private fun FullPlayer(
    d: Device, players: List<Device>, isSelf: Boolean, busy: Set<String>, cb: MediaCallbacks,
    onPick: (Device) -> Unit, onCollapse: () -> Unit, modifier: Modifier,
) {
    val m = d.media ?: return
    val c = Orbit.colors
    var outputsOpen by remember { mutableStateOf(false) }
    Column(
        modifier.padding(horizontal = 12.dp).fillMaxWidth().shadow(16.dp, IslandShape, clip = false).clip(IslandShape).background(c.raised)
            .padding(20.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("Now playing", style = MaterialTheme.typography.labelLarge, color = c.muted, modifier = Modifier.weight(1f))
            IconBtn(R.drawable.ic_chevron_right, "Collapse player", onCollapse, Modifier.graphicsLayer { rotationZ = 90f }, tint = c.text)
        }
        Row(verticalAlignment = Alignment.CenterVertically) {
            MediaArt(m, 96.dp)
            Spacer(Modifier.width(16.dp))
            Column(Modifier.weight(1f)) {
                Text(m.title?.takeIf { it.isNotBlank() } ?: m.line, style = MaterialTheme.typography.titleLarge, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
                m.artist?.takeIf { it.isNotBlank() }?.let { Text(it, style = MaterialTheme.typography.bodyMedium, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                Text(listOf(m.app, if (isSelf) "This phone" else d.name).filter { it.isNotBlank() }.joinToString(" · "),
                    style = MaterialTheme.typography.bodySmall, color = c.faint, maxLines = 1)
            }
        }
        Spacer(Modifier.height(8.dp))
        MediaProgress(m) { pos -> cb.control(d, MediaControl.SEEK, pos) }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center) { Transport(d, m, busy, cb, small = false) }
        Row(verticalAlignment = Alignment.CenterVertically) {
            OutputChip(m.output ?: "Output") { if (d.agent) outputsOpen = true else cb.phoneOutput(d) }
        }
        if (players.size > 1) {
            Row(Modifier.horizontalScroll(rememberScrollState()).padding(top = 4.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                players.forEach { p -> TextChip(p.name, selected = p.id == d.id, icon = if (p.media?.playing == true) R.drawable.ic_play else null) { onPick(p) } }
            }
        }
    }
    if (outputsOpen) AudioOutputSheet(d, cb, onDismiss = { outputsOpen = false })
}

/** Player card of the device screen. */
@Composable
fun MediaCard(d: Device, isSelf: Boolean, busy: Set<String>, cb: MediaCallbacks) {
    val m = d.media ?: return
    val c = Orbit.colors
    var outputsOpen by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxWidth().clip(TileShape).background(c.surface).padding(16.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            MediaArt(m, 56.dp)
            Spacer(Modifier.width(14.dp))
            Column(Modifier.weight(1f)) {
                Text(m.line.ifBlank { "Playing" }, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
                Text(m.app.ifBlank { if (isSelf) "This phone" else d.name }, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1)
            }
        }
        MediaProgress(m) { pos -> cb.control(d, MediaControl.SEEK, pos) }
        Row(verticalAlignment = Alignment.CenterVertically) {
            OutputChip(m.output ?: "Output", Modifier.weight(1f, fill = false)) { if (d.agent) outputsOpen = true else cb.phoneOutput(d) }
            Spacer(Modifier.weight(1f))
            Transport(d, m, busy, cb, small = true)
        }
    }
    if (outputsOpen) AudioOutputSheet(d, cb, onDismiss = { outputsOpen = false })
}

@Composable
internal fun Transport(d: Device, m: Media, busy: Set<String>, cb: MediaCallbacks, small: Boolean) {
    val c = Orbit.colors
    Row(verticalAlignment = Alignment.CenterVertically) {
        IconBtn(R.drawable.ic_previous, "Previous", { cb.control(d, MediaControl.PREVIOUS, null) }, enabled = m.canPrev, tint = c.text)
        val label = if (m.playing) "Pause" else "Play"
        if (small) IconBtn(if (m.playing) R.drawable.ic_pause else R.drawable.ic_play, "$label ${d.name}", { cb.control(d, MediaControl.PLAY_PAUSE, null) },
            tint = c.text)
        else Box(
            Modifier.padding(horizontal = 12.dp).size(64.dp).clip(CircleShape).background(c.accent)
                .clickable(role = Role.Button, onClickLabel = label) { cb.control(d, MediaControl.PLAY_PAUSE, null) }
                .semantics { contentDescription = "$label ${d.name}" },
            contentAlignment = Alignment.Center,
        ) { Glyph(if (m.playing) R.drawable.ic_pause else R.drawable.ic_play, c.accentText, 26.dp) }
        IconBtn(R.drawable.ic_next, "Next", { cb.control(d, MediaControl.NEXT, null) }, enabled = m.canNext, tint = c.text)
    }
}

@Composable
internal fun MediaArt(m: Media, size: Dp) {
    val c = Orbit.colors
    val img = remember(m.art) { MediaControl.artBytes(m.art)?.let { b -> BitmapFactory.decodeByteArray(b, 0, b.size)?.asImageBitmap() } }
    val shape = ButtonShape
    if (img != null) Image(img, null, Modifier.size(size).aspectRatio(1f).clip(shape), contentScale = ContentScale.Crop)
    else Box(Modifier.size(size).clip(shape).background(c.raisedHover), contentAlignment = Alignment.Center) {
        Glyph(R.drawable.ic_headphones, c.muted, size * 0.42f)
    }
}

/** Position · bar · duration. Extrapolated every 0.5 s while playing; no requests (PROTOCOL 22.4). */
@Composable
private fun MediaProgress(m: Media, onSeek: (Long) -> Unit) {
    val c = Orbit.colors
    val duration = m.durationMs?.takeIf { it > 0 } ?: return
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(m) {
        now = System.currentTimeMillis()
        while (m.playing) {
            delay(500)
            now = System.currentTimeMillis()
        }
    }
    var drag by remember(m) { mutableStateOf<Float?>(null) }
    val frac = drag ?: MediaControl.progress(m, now) ?: 0f
    val style = MaterialTheme.typography.labelSmall.merge(Tabular)
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Text(MediaControl.clock((frac * duration).toLong()), style = style, color = c.muted, modifier = Modifier.widthIn(min = 36.dp))
        if (m.canSeek) Slider(
            value = frac, onValueChange = { drag = it },
            onValueChangeFinished = { drag?.let { onSeek((it * duration).toLong()) }; drag = null },
            colors = SliderDefaults.colors(thumbColor = c.text, activeTrackColor = c.text, inactiveTrackColor = c.line),
            modifier = Modifier.weight(1f).height(40.dp),
        ) else Box(Modifier.weight(1f).padding(horizontal = 8.dp).height(4.dp).clip(PillShape).background(c.line)) {
            Box(Modifier.fillMaxWidth(frac).height(4.dp).clip(PillShape).background(c.text))
        }
        Text(MediaControl.clock(duration), style = style, color = c.muted, modifier = Modifier.padding(start = 6.dp))
    }
}

@Composable
private fun OutputChip(label: String, modifier: Modifier = Modifier, onClick: () -> Unit) {
    val c = Orbit.colors
    Row(
        modifier.heightIn(min = 48.dp).clip(PillShape).clickable(role = Role.Button, onClickLabel = "Change output", onClick = onClick)
            .padding(horizontal = 8.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Glyph(R.drawable.ic_speaker, c.muted, 16.dp)
        Spacer(Modifier.width(6.dp))
        Text(label, style = MaterialTheme.typography.labelMedium, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

/**
 * Where a PC's media plays: one list, one tap. The PC's own speakers first (PROTOCOL 22.3, `GET /api/audio/outputs`),
 * then the other devices: this phone, when the PC can send it its sound (29.5).
 */
@Composable
private fun AudioOutputSheet(d: Device, cb: MediaCallbacks, onDismiss: () -> Unit) {
    val c = Orbit.colors
    val ctx = LocalContext.current
    val running by PcMedia.running.collectAsState()
    val here = running[MediaLinks.LISTEN]?.pcId == d.id
    var result by remember { mutableStateOf<ApiResult<AudioOutputs>?>(null) }
    LaunchedEffect(d.id) { result = cb.outputs(d) }
    OrbitSheet(onDismiss, null) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(start = 20.dp, end = 20.dp, bottom = 24.dp)) {
            Text("Play on", style = MaterialTheme.typography.titleMedium, color = c.text, modifier = Modifier.semantics { heading() })
            SectionLabel(d.name)
            when (val r = result) {
                null -> Text("Loading…", style = MaterialTheme.typography.bodySmall, color = c.muted)
                is ApiResult.Err -> Text(
                    if (r.code == 404) "Update Orbithread on ${d.name} to switch speakers" else r.message,
                    style = MaterialTheme.typography.bodySmall, color = c.bad,
                )
                is ApiResult.Ok -> if (r.value.outputs.isEmpty()) {
                    Text("No speakers found", style = MaterialTheme.typography.bodySmall, color = c.muted)
                } else Panel {
                    r.value.outputs.forEachIndexed { i, o ->
                        if (i > 0) Divider()
                        OutputRow(o.name.ifBlank { o.id }, R.drawable.ic_speaker, current = o.default && !here) {
                            if (here) PcMedia.toggleListen(ctx, d.id, d.name)
                            cb.setOutput(d, o)
                            onDismiss()
                        }
                    }
                }
            }
            if (PcMedia.canListen(d)) {
                SectionLabel("Other devices")
                Panel {
                    OutputRow("This phone", R.drawable.ic_phone, current = here) {
                        if (!here) PcMedia.toggleListen(ctx, d.id, d.name)
                        onDismiss()
                    }
                }
            }
        }
    }
}

/** One place to play on: picked with one tap, the current one checked (and said). */
@Composable
private fun OutputRow(name: String, icon: Int, current: Boolean, onClick: () -> Unit) =
    SettingRow(name, onClick = onClick, icon = icon) { if (current) Glyph(R.drawable.ic_check, Orbit.colors.live, 18.dp, description = "Playing here") }
