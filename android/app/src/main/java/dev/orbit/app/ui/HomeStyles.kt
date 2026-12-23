// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.AnimationVector1D
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGesturesAfterLongPress
import androidx.compose.foundation.gestures.scrollBy
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.ripple
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.isTraversalGroup
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.onLongClick
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.traversalIndex
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.orbit.app.R
import dev.orbit.app.tags.OwnTags
import dev.orbit.shared.Device
import dev.orbit.shared.Kinds
import dev.orbit.shared.Tags
import kotlinx.coroutines.delay

// Home's bar, the greeting's three styles and the devices section's styles (cards, rings, batteries, one line); the
// list rows are in GlanceScreen. The choices (what counts, where the bubbles go, what a badge counts) are pure
// functions in HomeGlance, the arrangement in HomeLayout, so both are unit-tested.

/** Room the pinned player takes (bar + its bottom gap), kept free at the end of the list. */
internal val PLAYER_ROOM = 80.dp

/** Gap between two steps of Home's opening stagger; the arcs start drawing [ARC_LAG_MS] after their card appears. */
internal const val STAGGER_MS = 40
private const val ARC_LAG_MS = 120

/** UiPrefs flag: the "tap / hold" tip was closed or the user long-pressed a device once. */
internal const val HOLD_HINT = "home_hold_hint"

/** Icons only: search, then Customise, agents (unread badge), notes, meetings and settings. */
@Composable
internal fun HomeBar(unread: Int, showPlaces: Boolean, onCustomise: () -> Unit, cb: HomeCallbacks, meetings: Boolean = false) {
    val c = Orbit.colors
    Row(Modifier.fillMaxWidth().statusBarsPadding().padding(start = 8.dp, end = 8.dp, top = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        IconBtn(R.drawable.ic_search, "Search and commands", cb.palette, tint = c.text)
        Spacer(Modifier.weight(1f))
        // Opens Settings → Appearance.
        IconBtn(R.drawable.ic_layout, "Customise Home", onCustomise, tint = c.text)
        if (showPlaces && dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.AGENTS)) {
            Box {
                IconBtn(
                    R.drawable.ic_sparkles, if (unread == 0) "Agent messages" else if (unread == 1) "Agent messages, 1 unread" else "Agent messages, $unread unread",
                    cb.agents, tint = c.text,
                )
                if (unread > 0) Text(
                    if (unread > 9) "9+" else unread.toString(), style = MaterialTheme.typography.labelSmall.merge(Tabular).copy(letterSpacing = 0.sp),
                    color = c.bg, textAlign = TextAlign.Center,
                    modifier = Modifier.align(Alignment.TopEnd).padding(top = 6.dp, end = 4.dp).clip(CircleShape).background(c.live)
                        .widthIn(min = 16.dp).padding(horizontal = 4.dp).clearAndSetSemantics {},
                )
            }
        }
        // Features: Orbit Notes off takes its icon away.
        if (showPlaces && dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.NOTES)) IconBtn(R.drawable.ic_notes, "Notes", cb.notes, tint = c.text)
        // Meetings (MEET): only while Home offers it (Meetings.offered); its switch off takes it away.
        if (showPlaces && meetings) IconBtn(R.drawable.ic_meetings, "Meetings", cb.meetings, tint = c.text)
        // Turn Orbit off: always on Home, one tap and a question away.
        IconBtn(R.drawable.ic_power, "Turn Orbithread off", cb.turnOff, tint = c.text)
        IconBtn(R.drawable.ic_settings, "Settings", cb.settings, tint = c.text)
    }
}

// ---- The greeting ----

/**
 * The page's first section in its [style]: "greeting" (big, the status line and, when something needs the user, a
 * second line unless that section follows at once), "title" (smaller, with the date and one status pill) or "compact" (one line). The status leads to the
 * devices it talks about ([onStatus]).
 */
@Composable
internal fun HomeHeader(style: String, g: GlanceState, play: Boolean, needsBelow: Boolean, onStatus: (() -> Unit)?, onNeeds: () -> Unit) {
    val c = Orbit.colors
    val dot = when (g.status.tone) {
        HomeGlance.Tone.Good -> c.live
        HomeGlance.Tone.Warn -> c.warn
        HomeGlance.Tone.Quiet -> c.offline
    }
    when (style) {
        HomeStyle.TITLE -> Column(Modifier.fillMaxWidth().padding(start = 20.dp, end = 16.dp, top = 4.dp)) {
            Text(
                g.greeting, style = MaterialTheme.typography.headlineSmall, color = c.text,
                modifier = Modifier.settleIn(play, 0).semantics { heading() },
            )
            Text(g.date, style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.settleIn(play, 0))
            Spacer(Modifier.height(12.dp))
            StatusPill(g.status.text, dot, onStatus, Modifier.settleIn(play, 1))
        }
        HomeStyle.COMPACT -> HomeLine(
            g.status.text, onStatus, "Show devices",
            Modifier.settleIn(play, 0).padding(start = 12.dp, end = 12.dp), lead = g.greeting,
        ) { Box(Modifier.size(8.dp).clip(CircleShape).background(dot)) }
        else -> {
            // Not when "Needs you" comes right after: it would say the same thing twice.
            val needs = HomeGlance.needsYou(g.attention).takeIf { !needsBelow }
            Column(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, top = 8.dp)) {
                Text(
                    g.greeting, style = MaterialTheme.typography.headlineLarge, color = c.text,
                    modifier = Modifier.settleIn(play, 0).padding(horizontal = 8.dp).semantics { heading() },
                )
                Spacer(Modifier.height(2.dp))
                HomeLine(g.status.text, onStatus, "Show devices", Modifier.settleIn(play, 1)) {
                    Box(Modifier.size(8.dp).clip(CircleShape).background(dot))
                }
                if (needs != null) HomeLine(needs, onNeeds, "Show what needs you", Modifier.settleIn(play, 2)) {
                    Glyph(R.drawable.ic_alert, c.warn, 16.dp)
                }
            }
        }
    }
}

/** The status as one pill (title style): dot, text, chevron when it leads somewhere. */
@Composable
private fun StatusPill(text: String, dot: androidx.compose.ui.graphics.Color, onClick: (() -> Unit)?, modifier: Modifier) {
    val c = Orbit.colors
    val interaction = remember { MutableInteractionSource() }
    Row(
        modifier.pressScale(interaction).heightIn(min = 36.dp).clip(PillShape).background(c.raised)
            .then(if (onClick != null) Modifier.clickable(interaction, ripple(), role = Role.Button, onClickLabel = "Show devices", onClick = onClick) else Modifier)
            .semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }
            .padding(start = 12.dp, end = if (onClick != null) 8.dp else 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(8.dp).clip(CircleShape).background(dot))
        Spacer(Modifier.width(8.dp))
        AnimatedContent(text, transitionSpec = { fadeIn(tween(160)) togetherWith fadeOut(tween(120)) }, label = "statusPill") { t ->
            Text(t, style = MaterialTheme.typography.labelLarge, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        if (onClick != null) {
            Spacer(Modifier.width(2.dp))
            Glyph(R.drawable.ic_chevron_right, c.faint, 16.dp)
        }
    }
}

/**
 * One tappable line: a mark (dot or icon), the text (fades when it changes) and a chevron. [lead]: a word in the
 * text colour before it (the compact greeting).
 */
@Composable
private fun HomeLine(text: String, onClick: (() -> Unit)?, clickLabel: String, modifier: Modifier, lead: String? = null, mark: @Composable () -> Unit) {
    val c = Orbit.colors
    val interaction = remember { MutableInteractionSource() }
    Row(
        modifier.pressScale(interaction).heightIn(min = 40.dp).clip(PillShape)
            .then(if (onClick != null) Modifier.clickable(interaction, ripple(), role = Role.Button, onClickLabel = clickLabel, onClick = onClick) else Modifier)
            .semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }
            .padding(horizontal = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (lead != null) {
            Text(lead, style = MaterialTheme.typography.titleMedium, color = c.text, maxLines = 1, modifier = Modifier.semantics { heading() })
            Spacer(Modifier.width(10.dp))
        }
        Box(Modifier.size(16.dp), contentAlignment = Alignment.Center) { mark() }
        Spacer(Modifier.width(6.dp))
        AnimatedContent(text, Modifier.weight(1f, fill = false), transitionSpec = { fadeIn(tween(160)) togetherWith fadeOut(tween(120)) }, label = "homeLine") { t ->
            Text(t, style = MaterialTheme.typography.bodyMedium, color = c.muted, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        if (onClick != null) {
            Spacer(Modifier.width(2.dp))
            Glyph(R.drawable.ic_chevron_right, c.faint, 16.dp)
        }
    }
}

/** The one-time tip under the devices. */
@Composable
internal fun HoldHint(onClose: () -> Unit, modifier: Modifier = Modifier) {
    val c = Orbit.colors
    Row(
        modifier.fillMaxWidth().clip(ButtonShape).background(c.surface).padding(start = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Glyph(R.drawable.ic_help, c.muted, 16.dp)
        Spacer(Modifier.width(10.dp))
        Text("Tap a device to open it. Hold it for quick actions.", style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.weight(1f))
        IconBtn(R.drawable.ic_close, "Hide tip", onClose, tint = c.muted)
    }
}

/** No device to draw yet: static placeholder cards while the first sync runs (no shimmer loop). */
@Composable
internal fun DeviceCardsLoading() {
    val c = Orbit.colors
    val skin = LocalHomeSkin.current
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        repeat(2) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                repeat(2) {
                    Row(Modifier.weight(1f).heightIn(min = 64.dp).tile().padding(horizontal = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                        OrbitRing(RingModel(1f, thin = true, tone = RingTone.Offline, online = false, charging = false), null, skin.ring)
                        Spacer(Modifier.width(12.dp))
                        Box(Modifier.width(64.dp).height(12.dp).clip(PillShape).background(c.raised))
                    }
                }
            }
        }
    }
}

// ---- Cards ----

/**
 * One card per device (ring, name, one short line), two per row (one with big fonts or on a narrow screen), "+N more"
 * past [HomeGlance.TOP_MAX] (tap: all of them). [order0]: the first card's place in the opening stagger.
 */
@Composable
internal fun DeviceCards(
    devices: List<Device>, badges: Map<String, HomeGlance.Badge>, data: HomeData, tiles: TileCallbacks, play: Boolean, order0: Int,
) {
    var all by rememberSaveable { mutableStateOf(false) }
    val cut = if (all) HomeGlance.Overflow(devices.size, 0) else HomeGlance.overflow(devices.size)
    BoxWithConstraints(Modifier.fillMaxWidth()) {
        val narrow = maxWidth < 328.dp || LocalDensity.current.fontScale > 1.3f
        val cols = if (narrow || devices.size == 1) 1 else 2
        Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            val cells: List<Device?> = devices.take(cut.shown) + if (cut.more > 0) listOf(null) else emptyList()
            cells.chunked(cols).forEachIndexed { r, row ->
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    row.forEachIndexed { i, d ->
                        val order = order0 + r * cols + i
                        val m = Modifier.weight(1f)
                        if (d == null) MoreCard(cut.more, { all = true }, order, play, m)
                        else key(d.id) { DeviceCard(d, badges[d.id], data.signals[d.id], tiles, order, play, m) }
                    }
                    if (row.size < cols) Spacer(Modifier.weight(1f))
                }
            }
        }
    }
}

/** Ring (battery arc, bolt while charging, badge), name and one line. Tap opens it, long-press = radial menu. */
@Composable
private fun DeviceCard(d: Device, badge: HomeGlance.Badge?, signal: RingSignal?, tiles: TileCallbacks, order: Int, play: Boolean, modifier: Modifier) {
    val c = Orbit.colors
    val skin = LocalHomeSkin.current
    val context = LocalContext.current
    val interaction = remember { MutableInteractionSource() }
    var ringBox by remember { mutableStateOf<LayoutCoordinates?>(null) }
    val findHub = Tags.isFindHub(d)
    val model = ringModel(d)
    val icon = remember(d.id) { OwnTags.iconOf(context, d) } ?: Kinds.icon(d.kind)
    val lit = model.online || findHub
    val pending = d.pending?.takeIf { d.online && it.action.isNotBlank() } != null
    Row(
        modifier.settleIn(play, order).pressScale(interaction).heightIn(min = skin.rowMin).tile()
            .deviceGestures(d, tiles, interaction) { ringBox?.takeIf { it.isAttached }?.boundsInRoot()?.center ?: Offset.Zero }
            .semantics(mergeDescendants = true) {
                contentDescription = (listOf(HomeGlance.deviceDescription(d)) + badge?.labels.orEmpty()).joinToString(", ")
            }
            .padding(start = 10.dp, end = 12.dp, top = 10.dp, bottom = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        DeviceRing(
            if (findHub) FIND_HUB_RING else model, icon, skin.ring, badge?.count ?: 0, Modifier.onGloballyPositioned { ringBox = it }, signal,
            drawInMs = if (play) order * STAGGER_MS + ARC_LAG_MS else -1,
        )
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(d.name, style = MaterialTheme.typography.titleSmall, color = if (lit) c.text else c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(
                if (findHub) "In Find Hub" else HomeGlance.deviceLine(d), style = MaterialTheme.typography.bodySmall.merge(Tabular),
                color = when {
                    pending -> c.warn
                    !lit -> c.faint
                    HomeGlance.charging(d) -> c.live
                    d.battery != null -> batteryColor(d.battery).takeIf { it != c.text } ?: c.muted
                    else -> c.muted
                },
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

/** "+N more": shows the devices past [HomeGlance.TOP_MAX]. */
@Composable
private fun MoreCard(more: Int, onClick: () -> Unit, order: Int, play: Boolean, modifier: Modifier) {
    val c = Orbit.colors
    val skin = LocalHomeSkin.current
    val interaction = remember { MutableInteractionSource() }
    Box(
        modifier.settleIn(play, order).pressScale(interaction).heightIn(min = skin.rowMin).clip(skin.inner).background(c.raised)
            .clickable(interaction, ripple(), role = Role.Button, onClickLabel = "Show all devices", onClick = onClick)
            .semantics(mergeDescendants = true) { contentDescription = "$more more devices" },
        contentAlignment = Alignment.Center,
    ) { Text("+$more more", style = MaterialTheme.typography.titleSmall, color = c.text) }
}

// ---- Rings ----

/**
 * The rings style: Orbit in the middle (a ring of how many devices are online), the devices evenly around it from 12
 * o'clock clockwise (TalkBack reads them in that order after the centre). Too narrow, too many or too big a font:
 * the cards instead. Past [HomeGlance.TOP_MAX] a "+N" bubble lists the rest under the ring.
 */
@Composable
internal fun DeviceRings(
    summary: HomeGlance.Summary, devices: List<Device>, badges: Map<String, HomeGlance.Badge>, data: HomeData,
    tiles: TileCallbacks, play: Boolean, order0: Int, rest: @Composable (List<Device>) -> Unit,
) {
    var all by rememberSaveable { mutableStateOf(false) }
    BoxWithConstraints(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
        val fontScale = LocalDensity.current.fontScale
        val size = minOf(maxWidth, 420.dp)
        val slots = HomeGlance.overflow(devices.size).slots
        if (!HomeGlance.ringFits(maxWidth.value + 32f, size.value, fontScale, slots)) {
            DeviceCards(devices, badges, data, tiles, play, order0)
        } else Column(horizontalAlignment = Alignment.CenterHorizontally) {
            RingView(summary, devices, badges, data, tiles, { all = !all }, size, fontScale, play, order0)
            val cut = HomeGlance.overflow(devices.size)
            if (all && cut.more > 0) {
                Spacer(Modifier.height(8.dp))
                rest(devices.drop(cut.shown))
            }
        }
    }
}

@Composable
private fun RingView(
    summary: HomeGlance.Summary, devices: List<Device>, badges: Map<String, HomeGlance.Badge>, data: HomeData,
    tiles: TileCallbacks, onMore: () -> Unit, size: Dp, fontScale: Float, play: Boolean, order0: Int,
) {
    val c = Orbit.colors
    val cut = HomeGlance.overflow(devices.size)
    val label = HomeGlance.ringLabel(fontScale)
    val geo = HomeGlance.ringGeometry(size.value, cut.slots, label)
    val points = HomeGlance.ringPoints(cut.slots)
    val centre = rememberSettle(play, order0)
    val onlineRing = RingModel(
        if (summary.count == 0) 0f else (summary.online.toFloat() / summary.count).coerceAtLeast(0.02f), thin = false,
        tone = RingTone.Live, online = summary.online > 0, charging = false,
    )

    Box(Modifier.size(size).semantics { isTraversalGroup = true }, contentAlignment = Alignment.Center) {
        Box(
            Modifier.size(geo.centre.dp).settle(centre)
                .semantics(mergeDescendants = true) {
                    traversalIndex = -1f
                    contentDescription = "${summary.headline}, ${summary.detail}"
                    liveRegion = LiveRegionMode.Polite
                },
            contentAlignment = Alignment.Center,
        ) {
            Box(Modifier.fillMaxSize().padding(6.dp).clip(CircleShape).background(c.surface))
            OrbitRing(onlineRing, null, geo.centre.dp, ambient = false, drawInMs = if (play) order0 * STAGGER_MS + ARC_LAG_MS else -1)
            Column(Modifier.padding(20.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                LogoTile(30.dp)
                Spacer(Modifier.height(8.dp))
                Text(
                    summary.centre, style = MaterialTheme.typography.labelLarge.merge(Tabular), color = c.text,
                    textAlign = TextAlign.Center, maxLines = 2, overflow = TextOverflow.Ellipsis,
                )
            }
        }
        devices.take(cut.shown).forEachIndexed { i, d ->
            val (x, y) = points[i]
            key(d.id) {
                val enter = rememberSettle(play, order0 + 1 + i)
                RingBubble(
                    d, badges[d.id], data.signals[d.id], tiles, geo.bubble.dp, label.dp,
                    drawInMs = if (play) (order0 + 1 + i) * STAGGER_MS + ARC_LAG_MS else -1,
                    Modifier.offset { ringOffset(x, y, geo.radius * (0.8f + 0.2f * enter.value)) }
                        .graphicsLayer { alpha = enter.value.coerceIn(0f, 1f) }.semantics { traversalIndex = i.toFloat() },
                )
            }
        }
        if (cut.more > 0) {
            val (x, y) = points[cut.shown]
            val enter = rememberSettle(play, order0 + 1 + cut.shown)
            MoreBubble(
                cut.more, geo.bubble.dp, label.dp, onMore,
                Modifier.offset { ringOffset(x, y, geo.radius * (0.8f + 0.2f * enter.value)) }
                    .graphicsLayer { alpha = enter.value.coerceIn(0f, 1f) }.semantics { traversalIndex = cut.shown.toFloat() },
            )
        }
    }
}

/** Where a bubble's cell (bubble + name) sits: its centre on the circle of [radiusDp] at unit direction ([x], [y]). */
private fun androidx.compose.ui.unit.Density.ringOffset(x: Float, y: Float, radiusDp: Float) =
    androidx.compose.ui.unit.IntOffset((x * radiusDp).dp.roundToPx(), (y * radiusDp).dp.roundToPx())

@Composable
private fun RingBubble(
    d: Device, badge: HomeGlance.Badge?, signal: RingSignal?, tiles: TileCallbacks, size: Dp, label: Dp, drawInMs: Int, modifier: Modifier,
) {
    val c = Orbit.colors
    val context = LocalContext.current
    val interaction = remember { MutableInteractionSource() }
    var ringBox by remember { mutableStateOf<LayoutCoordinates?>(null) }
    val icon = remember(d.id) { OwnTags.iconOf(context, d) } ?: Kinds.icon(d.kind)
    val findHub = Tags.isFindHub(d)
    val model = ringModel(d)
    Column(
        modifier.width(size + 20.dp).pressScale(interaction)
            .deviceGestures(d, tiles, interaction) { ringBox?.takeIf { it.isAttached }?.boundsInRoot()?.center ?: Offset.Zero }
            .semantics(mergeDescendants = true) {
                contentDescription = (listOf(HomeGlance.deviceDescription(d)) + badge?.labels.orEmpty()).joinToString(", ")
            },
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        DeviceRing(
            if (findHub) FIND_HUB_RING else model, icon, size, badge?.count ?: 0, Modifier.onGloballyPositioned { ringBox = it }, signal,
            drawInMs = drawInMs, backdrop = true,
        )
        Text(
            d.name, style = MaterialTheme.typography.labelSmall, color = if (model.online || findHub) c.text else c.muted, textAlign = TextAlign.Center,
            maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.fillMaxWidth().height(label),
        )
    }
}

@Composable
private fun MoreBubble(more: Int, size: Dp, label: Dp, onClick: () -> Unit, modifier: Modifier) {
    val c = Orbit.colors
    val interaction = remember { MutableInteractionSource() }
    Column(
        modifier.width(size + 20.dp).pressScale(interaction)
            .clickable(interaction, null, role = Role.Button, onClickLabel = "Show all devices", onClick = onClick)
            .semantics(mergeDescendants = true) { contentDescription = "$more more devices" },
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Box(Modifier.size(size).padding(size * 0.09f).clip(CircleShape).background(c.raised), contentAlignment = Alignment.Center) {
            Text("+$more", style = MaterialTheme.typography.titleMedium.merge(Tabular), color = c.text)
        }
        Spacer(Modifier.height(label))
    }
}

// ---- Batteries ----

/** A bar per device that reports a battery, lowest first; the rest are named on one line under them. */
@Composable
internal fun DeviceBatteries(devices: List<Device>, tiles: TileCallbacks) {
    val c = Orbit.colors
    val skin = LocalHomeSkin.current
    val list = remember(devices) { HomeGlance.byBattery(devices) }
    val without = devices.size - list.size
    Column(Modifier.fillMaxWidth().panel()) {
        list.forEachIndexed { i, d ->
            if (i > 0) RowLine(skin.pad)
            BatteryLine(d, tiles)
        }
        if (without > 0) {
            if (list.isNotEmpty()) RowLine()
            Text(
                if (without == 1) "1 device without a battery" else "$without devices without a battery",
                style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(horizontal = skin.pad, vertical = 12.dp),
            )
        }
    }
}

@Composable
private fun BatteryLine(d: Device, tiles: TileCallbacks) {
    val c = Orbit.colors
    val skin = LocalHomeSkin.current
    var box by remember { mutableStateOf<LayoutCoordinates?>(null) }
    val online = ringModel(d).online
    val level = d.battery?.level?.coerceIn(0, 100) ?: 0
    val charging = HomeGlance.charging(d)
    val color = when {
        !online -> c.offline
        charging -> c.live
        else -> batteryColor(d.battery).takeIf { it != c.text } ?: c.live
    }
    Row(
        Modifier.fillMaxWidth().heightIn(min = if (skin.compact) 44.dp else 52.dp).onGloballyPositioned { box = it }
            .deviceGestures(d, tiles) { box?.takeIf { it.isAttached }?.boundsInRoot()?.center ?: Offset.Zero }
            .semantics(mergeDescendants = true) { contentDescription = HomeGlance.deviceDescription(d) }
            .padding(horizontal = skin.pad),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            d.name, style = MaterialTheme.typography.titleSmall, color = if (online) c.text else c.muted, maxLines = 1,
            overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(0.42f),
        )
        Spacer(Modifier.width(12.dp))
        BatteryBar(level, color, Modifier.weight(0.58f))
        Spacer(Modifier.width(12.dp))
        Box(Modifier.width(52.dp), contentAlignment = Alignment.CenterEnd) {
            if (charging) Row(verticalAlignment = Alignment.CenterVertically) {
                Glyph(R.drawable.ic_bolt, c.live, 12.dp)
                Text("$level%", style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.live)
            } else Text(
                if (online) "$level%" else "Offline", style = MaterialTheme.typography.labelMedium.merge(Tabular),
                color = if (online) color.takeIf { it != c.live } ?: c.text else c.faint, maxLines = 1,
            )
        }
    }
}

// ---- One line ----

/** "6 devices · Buds at 12%" with a ring of how many are online; tap shows them all ([expanded] under it). */
@Composable
internal fun DevicesLine(summary: HomeGlance.Summary, text: String, expanded: Boolean, onToggle: () -> Unit) {
    val c = Orbit.colors
    val skin = LocalHomeSkin.current
    val interaction = remember { MutableInteractionSource() }
    val ring = RingModel(
        if (summary.count == 0) 1f else (summary.online.toFloat() / summary.count).coerceAtLeast(0.02f), thin = summary.count == 0,
        tone = if (summary.online > 0) RingTone.Live else RingTone.Offline, online = summary.online > 0, charging = false,
    )
    Row(
        Modifier.fillMaxWidth().pressScale(interaction).panel().heightIn(min = skin.rowMin)
            .clickable(interaction, ripple(), role = Role.Button, onClickLabel = if (expanded) "Hide devices" else "Show devices", onClick = onToggle)
            .semantics(mergeDescendants = true) {}
            .padding(start = skin.pad, end = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        OrbitRing(ring, null, 28.dp, ambient = false)
        Spacer(Modifier.width(12.dp))
        Text(text, style = MaterialTheme.typography.bodyMedium.merge(Tabular), color = c.text, modifier = Modifier.weight(1f), maxLines = 2, overflow = TextOverflow.Ellipsis)
        Glyph(R.drawable.ic_chevron_right, c.faint, 18.dp, Modifier.graphicsLayer { rotationZ = if (expanded) -90f else 90f })
    }
}

// ---- shared ----

/**
 * The opening stagger's progress for the part at [order] (0 → 1 with the smooth spring after order × [STAGGER_MS]);
 * already 1 when [play] is false. Read only in layout / draw lambdas, so the stagger never recomposes the page.
 */
@Composable
internal fun rememberSettle(play: Boolean, order: Int): Animatable<Float, AnimationVector1D> {
    val p = remember { Animatable(if (play) 0f else 1f) }
    LaunchedEffect(Unit) {
        if (p.value >= 1f) return@LaunchedEffect
        delay(order.toLong() * STAGGER_MS)
        p.animateTo(1f, OrbitSprings.smooth())
    }
    return p
}

/** Fades and lifts in with [p] (12 dp). */
internal fun Modifier.settle(p: Animatable<Float, AnimationVector1D>): Modifier = graphicsLayer {
    alpha = p.value.coerceIn(0f, 1f)
    translationY = (1f - p.value) * 12.dp.toPx()
}

@Composable
internal fun Modifier.settleIn(play: Boolean, order: Int): Modifier = settle(rememberSettle(play, order))

/**
 * Tap opens [d]; long-press opens the radial menu around [center] (root coordinates) and a drag picks an action. TalkBack
 * gets "Show actions" and one custom action per radial item instead of the drag. [interaction]: the caller's press scale
 * shares it (cards, bubbles); without one the press shows as a ripple (list rows).
 */
@Composable
internal fun Modifier.deviceGestures(d: Device, cb: TileCallbacks, interaction: MutableInteractionSource? = null, center: () -> Offset): Modifier {
    val haptics = rememberHaptics()
    val source = interaction ?: remember { MutableInteractionSource() }
    var box by remember { mutableStateOf<LayoutCoordinates?>(null) }
    val device by rememberUpdatedState(d)
    val callbacks by rememberUpdatedState(cb)
    val centre by rememberUpdatedState(center)
    val radialActions = DeviceUi.radialActions(d)
    return this.onGloballyPositioned { box = it }
        .clickable(source, if (interaction == null) ripple() else null, role = Role.Button, onClickLabel = "Open ${d.name}") { cb.open(d) }
        .pointerInput(d.id) {
            // After the long-press the drag is the menu's: it consumes every move, so the list doesn't scroll.
            detectDragGesturesAfterLongPress(
                onDragStart = { haptics.long(); callbacks.radialOpen(device, centre()) },
                onDrag = { change, _ ->
                    change.consume()
                    box?.takeIf { it.isAttached }?.let { callbacks.radialDrag(it.localToRoot(change.position)) }
                },
                onDragEnd = { callbacks.radialRelease() },
                onDragCancel = { callbacks.radialRelease() },
            )
        }
        .semantics {
            onLongClick("Show actions") { cb.radialOpen(d, center()); true }
            customActions = radialActions.map { a -> CustomAccessibilityAction("${DeviceUi.label(d, a)} ${d.name}") { cb.run(d, a); true } }
        }
}

/** Scrolls until the item with [key] is on screen, then puts it at the top (the status line, "N need you"). */
internal suspend fun LazyListState.scrollToKey(key: Any, reduced: Boolean) {
    repeat(30) {
        layoutInfo.visibleItemsInfo.firstOrNull { it.key == key }?.let { hit ->
            if (reduced) scrollToItem(hit.index) else animateScrollToItem(hit.index)
            return
        }
        if (!canScrollForward) return
        scrollBy(layoutInfo.viewportSize.height * 0.8f)
    }
}
