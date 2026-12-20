// SPDX-License-Identifier: GPL-3.0-or-later
@file:OptIn(ExperimentalLayoutApi::class)

package dev.orbit.app.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.gestures.scrollBy
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListItemInfo
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.material3.ripple
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.zIndex
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import kotlinx.coroutines.isActive

// Settings → Appearance, one page (Home's Customise opens it too): the theme and motion, then Home: the six looks as
// small drawn previews, the accents, and the sections with a drag handle, a switch and their styles. Every change is
// saved at once (UiPrefs), so Home is already up to date on the way back.

@Composable
internal fun AppearancePage() {
    val context = LocalContext.current
    val prefs = remember { UiPrefs.get(context) }
    val layout by prefs.homeLayout.collectAsStateWithLifecycle()
    val theme by prefs.theme.collectAsStateWithLifecycle()
    val reduce by prefs.reduceMotion.collectAsStateWithLifecycle()
    var replace by remember { mutableStateOf<HomeLook?>(null) }
    CustomiseBody(
        layout, save = prefs::setHomeLayout,
        pickLook = { look ->
            when {
                look == layout.look && !layout.customised -> Unit
                layout.customised -> replace = look
                else -> prefs.setHomeLayout(layout.withLook(look))
            }
        },
    ) {
        Column(Modifier.padding(horizontal = 16.dp, vertical = 8.dp)) {
            Panel {
                Row(Modifier.then(settingHighlight("Theme")).fillMaxWidth().padding(12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    listOf(UiPrefs.THEME_SYSTEM to "System", UiPrefs.THEME_DARK to "Dark", UiPrefs.THEME_LIGHT to "Light").forEach { (tid, label) ->
                        Box(Modifier.weight(1f)) { TextChip(label, selected = theme == tid) { prefs.setTheme(tid) } }
                    }
                }
                Divider()
                SettingRow("Reduce motion", "Fades instead of moving animations. Also follows Android's Remove animations",
                    { prefs.setReduceMotion(!reduce) }) { OrbitSwitch(reduce) { prefs.setReduceMotion(it) } }
            }
        }
    }
    replace?.let { look ->
        ConfirmDialog(
            "Replace your arrangement?", "Use ${look.label}", { prefs.setHomeLayout(layout.withLook(look)); replace = null }, { replace = null },
            text = "Your order, switches and styles go back to how ${look.label} sets them. The accent stays.", danger = false,
        )
    }
}

@Composable
private fun CustomiseBody(layout: HomeLayout, save: (HomeLayout) -> Unit, pickLook: (HomeLook) -> Unit, top: @Composable () -> Unit) {
    val c = Orbit.colors
    val haptics = rememberHaptics()
    val list = rememberLazyListState()
    val current by rememberUpdatedState(layout)
    // The order on screen while a section is dragged; saved when the finger lifts.
    var order by remember { mutableStateOf(layout.blocks) }
    var dragged by remember { mutableStateOf<HomeBlock?>(null) }
    var dy by remember { mutableFloatStateOf(0f) }
    LaunchedEffect(layout.blocks) { if (dragged == null) order = layout.blocks }
    val edge = with(LocalDensity.current) { 72.dp.toPx() }

    fun info(b: HomeBlock): LazyListItemInfo? = list.layoutInfo.visibleItemsInfo.firstOrNull { it.key == b.id }

    // Swaps the dragged section with a neighbour once its middle passes the neighbour's middle.
    fun follow() {
        val b = dragged ?: return
        val cur = info(b) ?: return
        // Never over the greeting, which stays first.
        info(HomeBlock.Header)?.let { h -> dy = dy.coerceAtLeast((h.offset + h.size - cur.offset).toFloat()) }
        val mid = cur.offset + dy + cur.size / 2f
        val i = order.indexOfFirst { it.block == b }
        val next = order.getOrNull(i + 1)?.let { info(it.block) }
        val prev = order.getOrNull(i - 1)?.takeIf { it.block != HomeBlock.Header }?.let { info(it.block) }
        val (j, target) = when {
            next != null && mid > next.offset + next.size / 2f -> i + 1 to next
            prev != null && mid < prev.offset + prev.size / 2f -> i - 1 to prev
            else -> return
        }
        val landed = if (j > i) target.offset + target.size - cur.size else target.offset
        order = order.toMutableList().also { it.add(j, it.removeAt(i)) }
        dy += cur.offset - landed
        haptics.tick()
    }

    fun drop() {
        if (dragged != null && order != current.blocks) save(current.copy(blocks = order))
        dragged = null
        dy = 0f
    }

    // Near the top or bottom edge the list scrolls under the dragged section.
    LaunchedEffect(dragged) {
        val b = dragged ?: return@LaunchedEffect
        while (isActive && dragged == b) {
            info(b)?.let { cur ->
                val top = cur.offset + dy
                val bottom = top + cur.size
                val start = list.layoutInfo.viewportStartOffset
                val end = list.layoutInfo.viewportEndOffset
                val speed = when {
                    top < start + edge -> -((start + edge - top) / edge).coerceIn(0f, 1f) * 18f
                    bottom > end - edge -> ((bottom - (end - edge)) / edge).coerceIn(0f, 1f) * 18f
                    else -> 0f
                }
                if (speed != 0f) {
                    dy += list.scrollBy(speed)
                    follow()
                }
            }
            withFrameNanos { }
        }
    }

    LazyColumn(Modifier.fillMaxSize().navigationBarsPadding(), list, contentPadding = PaddingValues(bottom = 24.dp)) {
        item("top") { top() }
        item("looks-label") { Box(Modifier.fillMaxWidth().then(settingHighlight("Home look"))) { SheetLabel("Home look") } }
        item("looks") {
            LazyRow(contentPadding = PaddingValues(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                items(HomeLook.entries, key = { it.id }) { look ->
                    LookCard(look, selected = look == layout.look, changed = look == layout.look && layout.customised) { pickLook(look) }
                }
            }
        }
        item("accent-label") { SheetLabel("Accent") }
        item("accent") { AccentRow(layout.accent) { save(layout.withAccent(it)) } }
        item("sections-label") {
            Column(Modifier.padding(start = 20.dp, end = 20.dp, top = 20.dp, bottom = 4.dp)) {
                Text("Sections", style = MaterialTheme.typography.titleSmall, color = c.text, modifier = Modifier.semantics { heading() })
                Text("Drag a handle to reorder. Switch off what you don't need.", style = MaterialTheme.typography.bodySmall, color = c.muted)
            }
        }
        items(order, key = { it.block.id }) { s ->
            val isDragged = dragged == s.block
            val index = order.indexOf(s)
            SectionRow(
                s, isDragged,
                canUp = index > 1, canDown = index in 1 until order.lastIndex,
                onToggle = { save(current.toggle(s.block, it)) },
                onStyle = { save(current.withStyle(s.block, it)) },
                onMove = { by -> save(current.move(s.block, by)) },
                handle = Modifier.pointerInput(s.block) {
                    detectDragGestures(
                        onDragStart = { dragged = s.block; dy = 0f; haptics.long() },
                        onDrag = { change, amount -> change.consume(); dy += amount.y; follow() },
                        onDragEnd = { drop() },
                        onDragCancel = { drop() },
                    )
                },
                modifier = if (isDragged) Modifier.zIndex(1f).graphicsLayer { translationY = dy }
                else Modifier.animateItem(fadeInSpec = null, fadeOutSpec = null, placementSpec = OrbitSprings.smooth()),
            )
        }
        item("reset") {
            Box(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 16.dp)) {
                GhostButton(
                    "Reset to ${layout.look.label}", { save(layout.reset()) }, Modifier.fillMaxWidth(),
                    icon = R.drawable.ic_refresh, enabled = layout.customised,
                )
            }
        }
    }
}

@Composable
private fun SheetLabel(text: String) {
    Text(
        text, style = MaterialTheme.typography.titleSmall, color = Orbit.colors.text,
        modifier = Modifier.padding(start = 20.dp, end = 20.dp, top = 20.dp, bottom = 10.dp).semantics { heading() },
    )
}

/** A look: its drawn preview, name and what it is for; the chosen one outlined in the accent. */
@Composable
private fun LookCard(look: HomeLook, selected: Boolean, changed: Boolean, onClick: () -> Unit) {
    val c = Orbit.colors
    val interaction = remember { MutableInteractionSource() }
    Column(
        Modifier.width(112.dp).pressScale(interaction).clip(RoundedCornerShape(16.dp))
            .clickable(interaction, ripple(), role = Role.RadioButton, onClick = onClick)
            .semantics(mergeDescendants = true) {
                this.selected = selected
                contentDescription = "${look.label} look. ${look.about}" + if (changed) ". Changed" else ""
            }
            .padding(4.dp),
    ) {
        Box(
            Modifier.fillMaxWidth().height(184.dp).clip(RoundedCornerShape(14.dp)).background(c.bg)
                .border(if (selected) 2.dp else 1.dp, if (selected) c.live else c.line, RoundedCornerShape(14.dp)),
        ) { LookPreview(look) }
        Spacer(Modifier.height(8.dp))
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(look.label, style = MaterialTheme.typography.labelLarge, color = c.text, modifier = Modifier.weight(1f), maxLines = 1)
            if (selected) Glyph(R.drawable.ic_check, c.live, 16.dp)
        }
        Text(
            if (changed) "Changed" else look.about, style = MaterialTheme.typography.labelSmall, color = c.muted, maxLines = 2,
            overflow = TextOverflow.Ellipsis, modifier = Modifier.heightIn(min = 30.dp),
        )
    }
}

/** The six accents as swatches; the chosen one ringed. */
@Composable
private fun AccentRow(current: HomeAccent, onPick: (HomeAccent) -> Unit) {
    val c = Orbit.colors
    Column(Modifier.padding(horizontal = 16.dp)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            HomeAccent.entries.forEach { a ->
                val color = Color(if (c.isDark) a.dark else a.light)
                val on = a == current
                Box(
                    Modifier.size(48.dp).clip(CircleShape).clickable(role = Role.RadioButton) { onPick(a) }
                        .semantics { selected = on; contentDescription = a.label },
                    contentAlignment = Alignment.Center,
                ) {
                    if (on) Box(Modifier.size(44.dp).border(2.dp, color, CircleShape))
                    Box(Modifier.size(if (on) 32.dp else 36.dp).clip(CircleShape).background(color))
                }
            }
        }
        Text(
            "${current.label}: rings, charging and what is selected. Warnings keep their colours.",
            style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(start = 4.dp, top = 6.dp),
        )
    }
}

/**
 * One section: drag handle, name, switch, and its styles as chips. The greeting stays first and on (no handle, no
 * switch). TalkBack and switch access get "Move up" / "Move down" instead of the drag.
 */
@Composable
private fun SectionRow(
    s: BlockSetting, dragged: Boolean, canUp: Boolean, canDown: Boolean, onToggle: (Boolean) -> Unit, onStyle: (String) -> Unit,
    onMove: (Int) -> Unit, modifier: Modifier, handle: Modifier,
) {
    val c = Orbit.colors
    val header = s.block == HomeBlock.Header
    Row(
        modifier.fillMaxWidth().padding(horizontal = 8.dp).clip(RoundedCornerShape(16.dp))
            .background(if (dragged) c.raised else Color.Transparent)
            .semantics {
                customActions = listOfNotNull(
                    CustomAccessibilityAction("Move up") { onMove(-1); true }.takeIf { canUp },
                    CustomAccessibilityAction("Move down") { onMove(1); true }.takeIf { canDown },
                )
            }
            .padding(vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (header) Spacer(Modifier.width(48.dp))
        else Box(handle.size(48.dp).semantics { contentDescription = "Drag to reorder ${s.block.label}" }, contentAlignment = Alignment.Center) {
            Glyph(R.drawable.ic_grip, if (dragged) c.text else c.muted, 20.dp)
        }
        Column(Modifier.weight(1f).padding(end = 8.dp)) {
            Text(s.block.label, style = MaterialTheme.typography.titleSmall, color = if (s.on) c.text else c.muted)
            if (header) Text("Always first", style = MaterialTheme.typography.bodySmall, color = c.muted)
            if (s.block.styles.size > 1) {
                Spacer(Modifier.height(6.dp))
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    s.block.styles.forEach { st -> StyleChip(HomeStyle.label(st), st == s.style, enabled = s.on) { onStyle(st) } }
                }
            }
        }
        if (!header) OrbitSwitch(s.on, onToggle)
        Spacer(Modifier.width(8.dp))
    }
}

/** A small chip (32 dp tall, 48 dp touch target). */
@Composable
private fun StyleChip(label: String, selected: Boolean, enabled: Boolean, onClick: () -> Unit) {
    val c = Orbit.colors
    Box(
        Modifier.minimumInteractiveComponentSize().heightIn(min = 32.dp).clip(PillShape)
            .background(if (selected) c.accent else c.raised).clickable(enabled = enabled, role = Role.RadioButton, onClick = onClick)
            .semantics { this.selected = selected; stateDescription = if (selected) "Chosen" else "" }
            .padding(horizontal = 12.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(
            label, style = MaterialTheme.typography.labelMedium,
            color = (if (selected) c.accentText else c.text).let { if (enabled) it else it.copy(alpha = 0.5f) }, maxLines = 1,
        )
    }
}

// ---- The drawn previews ----

/** A miniature of [look]'s page: each section it turns on, drawn in its style with the look's surface and corners. */
@Composable
private fun LookPreview(look: HomeLook) {
    val c = Orbit.colors
    Canvas(Modifier.fillMaxWidth().height(184.dp)) {
        clipRect { drawLook(look, PreviewInk(c.surface, c.raised, c.line, c.text, c.muted, c.live, c.warn)) }
    }
}

private class PreviewInk(val surface: Color, val raised: Color, val line: Color, val text: Color, val muted: Color, val live: Color, val warn: Color)

private fun DrawScope.drawLook(look: HomeLook, ink: PreviewInk) {
    val u = 1.dp.toPx()
    val m = 7 * u
    val w = size.width - 2 * m
    val r = (look.radius / 4f).coerceAtLeast(1.5f) * u
    val gap = when { look.compact -> 4 * u; look == HomeLook.Focus -> 8 * u; else -> 6 * u }
    var y = 10 * u
    fun panel(x: Float, top: Float, pw: Float, ph: Float, radius: Float = r) {
        when (look.surface) {
            HomeSurface.Filled -> drawRoundRect(ink.surface, Offset(x, top), Size(pw, ph), CornerRadius(radius))
            HomeSurface.Outlined -> drawRoundRect(ink.line, Offset(x, top), Size(pw, ph), CornerRadius(radius), style = Stroke(u))
            HomeSurface.Flat -> {
                drawRect(ink.line, Offset(x, top), Size(pw, u))
                drawRect(ink.line, Offset(x, top + ph - u), Size(pw, u))
            }
        }
    }
    fun bar(x: Float, top: Float, bw: Float, bh: Float, color: Color) = drawRoundRect(color, Offset(x, top), Size(bw, bh), CornerRadius(bh / 2))
    fun ring(cx: Float, cy: Float, radius: Float, sweep: Float = 300f, color: Color = ink.live) {
        drawCircle(ink.line, radius, Offset(cx, cy), style = Stroke(1.2f * u))
        drawArc(color, -90f, sweep, false, Offset(cx - radius, cy - radius), Size(2 * radius, 2 * radius), style = Stroke(1.6f * u))
    }

    // The bar of icons.
    repeat(4) { i -> drawCircle(ink.muted.copy(alpha = 0.5f), 1.6f * u, Offset(size.width - m - 2 * u - i * 8 * u, y)) }
    y += 8 * u
    look.blocks.filter { it.on }.let { shown ->
        var i = 0
        while (i < shown.size) {
            val s = shown[i]
            val pairNext = look.board && s.block in setOf(HomeBlock.Agents, HomeBlock.Notes) && shown.getOrNull(i + 1)?.block in setOf(HomeBlock.Agents, HomeBlock.Notes)
            if (pairNext) {
                val half = (w - 4 * u) / 2
                panel(m, y, half, 18 * u); panel(m + half + 4 * u, y, half, 18 * u)
                bar(m + 4 * u, y + 11 * u, half * 0.5f, 3 * u, ink.muted)
                bar(m + half + 8 * u, y + 11 * u, half * 0.5f, 3 * u, ink.muted)
                y += 18 * u + gap
                i += 2
                continue
            }
            y += drawSection(s, look, m, y, w, u, r, ink, ::panel, ::bar, ::ring) + gap
            i++
        }
    }
}

private fun DrawScope.drawSection(
    s: BlockSetting, look: HomeLook, m: Float, y: Float, w: Float, u: Float, r: Float, ink: PreviewInk,
    panel: (Float, Float, Float, Float, Float) -> Unit, bar: (Float, Float, Float, Float, Color) -> Unit,
    ring: (Float, Float, Float, Float, Color) -> Unit,
): Float {
    val rowH = if (look.compact) 7 * u else 9 * u
    return when (s.block) {
        HomeBlock.Header -> when (s.style) {
            HomeStyle.GREETING -> { bar(m, y + 2 * u, w * 0.62f, 7 * u, ink.text); bar(m, y + 12 * u, w * 0.45f, 3 * u, ink.muted); 18 * u }
            HomeStyle.TITLE -> { bar(m, y, w * 0.5f, 5 * u, ink.text); bar(m, y + 7 * u, w * 0.35f, 3 * u, ink.muted); bar(m, y + 13 * u, w * 0.5f, 6 * u, ink.raised); 20 * u }
            else -> { bar(m, y, w * 0.3f, 4 * u, ink.text); bar(m + w * 0.34f, y + 0.5f * u, w * 0.4f, 3 * u, ink.muted); 6 * u }
        }
        HomeBlock.Needs -> { panel(m, y, w, 10 * u, r); drawCircle(ink.warn, 2 * u, Offset(m + 5 * u, y + 5 * u)); bar(m + 10 * u, y + 3.5f * u, w * 0.5f, 3 * u, ink.muted); 10 * u }
        HomeBlock.Summary -> if (s.style == HomeStyle.ROW) {
            panel(m, y, w, 10 * u, r)
            repeat(3) { k -> drawRect(ink.line, Offset(m + w * (k + 1) / 4f, y + 2 * u), Size(u, 6 * u)) }
            repeat(4) { k -> bar(m + w * k / 4f + 3 * u, y + 4 * u, w / 4f - 8 * u, 2.5f * u, ink.text) }
            10 * u
        } else {
            val across = if (look.board) 4 else 2
            val cw = (w - (across - 1) * 3 * u) / across
            val ch = if (look.board) 11 * u else 12 * u
            val rows = 4 / across
            repeat(4) { k ->
                val x = m + (k % across) * (cw + 3 * u)
                val top = y + (k / across) * (ch + 3 * u)
                panel(x, top, cw, ch, r * 0.8f)
                bar(x + 3 * u, top + 3 * u, cw * 0.4f, 3 * u, ink.text)
                if (!look.board) ring(x + cw - 6 * u, top + ch / 2, 3 * u, 240f, ink.live)
            }
            rows * ch + (rows - 1) * 3 * u
        }
        HomeBlock.Pc -> if (s.style == HomeStyle.COMPACT) {
            panel(m, y, w, rowH + 3 * u, r); ring(m + 6 * u, y + (rowH + 3 * u) / 2, 3.2f * u, 360f, ink.live)
            bar(m + 12 * u, y + (rowH + 3 * u) / 2 - 1.5f * u, w * 0.35f, 3 * u, ink.text)
            repeat(3) { k -> drawCircle(ink.muted, 1.6f * u, Offset(m + w - 6 * u - k * 7 * u, y + (rowH + 3 * u) / 2)) }
            rowH + 3 * u
        } else {
            panel(m, y, w, 26 * u, r); ring(m + 8 * u, y + 8 * u, 4.5f * u, 360f, ink.live)
            bar(m + 16 * u, y + 6 * u, w * 0.4f, 4 * u, ink.text)
            val bw = (w - 6 * u - 9 * u) / 4
            repeat(4) { k -> drawRoundRect(ink.raised, Offset(m + 3 * u + k * (bw + 3 * u), y + 15 * u), Size(bw, 8 * u), CornerRadius(r * 0.6f)) }
            26 * u
        }
        HomeBlock.Shortcuts -> when (s.style) {
            HomeStyle.GRID -> {
                val across = if (look.board) 4 else 3
                val cw = (w - (across - 1) * 3 * u) / across
                val ch = if (look.board) cw else 12 * u
                repeat(across) { k -> panel(m + k * (cw + 3 * u), y, cw, ch, r * 0.8f); drawCircle(ink.muted, 1.8f * u, Offset(m + k * (cw + 3 * u) + cw / 2, y + ch / 2)) }
                ch
            }
            HomeStyle.LIST -> {
                panel(m, y, w, 3 * rowH, r)
                repeat(3) { k -> drawCircle(ink.muted, 1.6f * u, Offset(m + 5 * u, y + rowH * k + rowH / 2)); bar(m + 10 * u, y + rowH * k + rowH / 2 - 1.2f * u, w * 0.45f, 2.5f * u, ink.text) }
                3 * rowH
            }
            else -> { repeat(3) { k -> bar(m + k * (w * 0.33f), y, w * 0.3f, 7 * u, ink.raised) }; 7 * u }
        }
        HomeBlock.Devices -> when (s.style) {
            HomeStyle.RINGS -> {
                val cx = m + w / 2
                val cy = y + 26 * u
                ring(cx, cy, 10 * u, 260f, ink.live)
                repeat(7) { k ->
                    val a = Math.toRadians(-90.0 + k * 360.0 / 7)
                    ring(cx + (21 * u * Math.cos(a)).toFloat(), cy + (21 * u * Math.sin(a)).toFloat(), 4 * u, if (k == 3) 360f else 220f + k * 15f, if (k == 5) ink.warn else ink.live)
                }
                52 * u
            }
            HomeStyle.CARDS -> {
                val cw = (w - 3 * u) / 2
                repeat(4) { k ->
                    val x = m + (k % 2) * (cw + 3 * u)
                    val top = y + (k / 2) * (12 * u + 3 * u)
                    panel(x, top, cw, 12 * u, r * 0.8f); ring(x + 5 * u, top + 6 * u, 3 * u, 200f + k * 40f, ink.live)
                    bar(x + 10 * u, top + 4.5f * u, cw * 0.4f, 3 * u, ink.text)
                }
                27 * u
            }
            HomeStyle.BATTERIES -> {
                panel(m, y, w, 3 * rowH, r)
                listOf(0.15f, 0.6f, 0.85f).forEachIndexed { k, f ->
                    val cy = y + rowH * k + rowH / 2
                    bar(m + 3 * u, cy - 1.2f * u, w * 0.25f, 2.5f * u, ink.text)
                    bar(m + w * 0.35f, cy - 1.2f * u, w * 0.55f, 2.5f * u, ink.line)
                    bar(m + w * 0.35f, cy - 1.2f * u, w * 0.55f * f, 2.5f * u, if (k == 0) ink.warn else ink.live)
                }
                3 * rowH
            }
            HomeStyle.LINE -> { panel(m, y, w, 10 * u, r); ring(m + 5 * u, y + 5 * u, 2.8f * u, 280f, ink.live); bar(m + 11 * u, y + 3.5f * u, w * 0.55f, 3 * u, ink.text); 10 * u }
            else -> {
                panel(m, y, w, 4 * rowH, r)
                repeat(4) { k ->
                    val cy = y + rowH * k + rowH / 2
                    ring(m + 5 * u, cy, 3 * u, 160f + k * 50f, if (k == 2) ink.warn else ink.live)
                    bar(m + 11 * u, cy - 1.2f * u, w * 0.4f, 2.5f * u, ink.text)
                    bar(m + w - 12 * u, cy - 1 * u, 8 * u, 2 * u, ink.live)
                }
                4 * rowH
            }
        }
        HomeBlock.Agents, HomeBlock.Notes, HomeBlock.Routines, HomeBlock.Commands -> {
            panel(m, y, w, 2 * rowH, r)
            repeat(2) { k -> bar(m + 4 * u, y + rowH * k + rowH / 2 - 1.2f * u, w * 0.6f, 2.5f * u, if (k == 0) ink.text else ink.muted) }
            2 * rowH
        }
    }
}
