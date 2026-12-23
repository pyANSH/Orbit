// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.home

import android.appwidget.AppWidgetHostView
import android.view.ViewGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import dev.orbit.launcher.ui.Gap
import dev.orbit.launcher.ui.IconButton48
import dev.orbit.launcher.ui.QuietButton
import dev.orbit.launcher.ui.SectionLabel
import dev.orbit.launcher.ui.glass
import dev.orbit.launcher.ui.pressable
import dev.orbit.shared.DeckGlance
import dev.orbit.shared.DeckSnapshot
import dev.orbit.shared.R
import dev.orbit.ui.Orbit
import dev.orbit.ui.Tabular
import kotlinx.coroutines.delay
import java.time.LocalDateTime
import java.time.format.DateTimeFormatter

/** One number of the glance page: [value] over [caption]; [warn] draws it in the warning colour. */
data class GlanceTile(val value: String, val caption: String, val description: String, val warn: Boolean = false)

object GlanceNumbers {
    /** Orbit's own "At a glance" numbers, or, from an Orbit older than them, what the snapshot can tell. */
    fun of(s: DeckSnapshot): DeckGlance = s.glance ?: DeckGlance(
        online = s.devices.online, total = s.devices.total, needs = s.agentsWaiting + s.needs.size, unread = s.reportsUnread,
    )

    /** The four tiles, in Orbit's order: devices online, the lowest battery, what needs you, unread agent messages. */
    fun tiles(g: DeckGlance): List<GlanceTile> = listOf(
        GlanceTile("${g.online}/${g.total}", "online", "${g.online} of ${g.total} devices online", warn = g.total > 0 && g.online == 0),
        g.lowestLevel?.let { GlanceTile("$it%", g.lowestName.ifBlank { "Lowest battery" }, "Lowest battery: ${g.lowestName} at $it percent", warn = it <= 15) }
            ?: GlanceTile("–", "battery", "No battery to report"),
        GlanceTile("${g.needs}", "need you", if (g.needs == 1) "1 thing needs you" else "${g.needs} things need you", warn = g.needs > 0),
        GlanceTile("${g.unread}", "unread", if (g.unread == 1) "1 unread agent message" else "${g.unread} unread agent messages"),
    )

    /** "Good morning" and so on, by the hour. */
    fun greeting(hour: Int): String = when (hour) {
        in 5..11 -> "Good morning"
        in 12..16 -> "Good afternoon"
        in 17..21 -> "Good evening"
        else -> "Good night"
    }

    /** "Phone 82%, charging". Null without a reading. */
    fun phone(level: Int?, charging: Boolean): String? = level?.let { "Phone $it%" + if (charging) ", charging" else "" }
}

/** The glance page's widgets and what can be done with them. [views] keeps each widget's view while the launcher lives. */
class GlanceWidgets(
    val slots: List<WidgetSlot>,
    val host: WidgetHost,
    val views: MutableMap<Int, AppWidgetHostView>,
    val onAdd: () -> Unit,
    val onRemove: (Int) -> Unit,
    val onResize: (id: Int, delta: Int) -> Unit,
    val onMove: (id: Int, delta: Int) -> Unit,
)

/**
 * The leftmost page: the day, the phone, Orbit's "At a glance" (devices online, the lowest battery, what needs you,
 * unread messages) in one strip, what plays and who is online; then the person's widgets, which they add, size,
 * order and remove here. It scrolls; a tap on Orbit's strip opens Orbit.
 */
@Composable
fun GlancePage(
    link: OrbitLink, s: DeckSnapshot?, hand: Hand, battery: Int?, charging: Boolean,
    onOrbit: () -> Unit, onGetOrbit: () -> Unit, widgets: GlanceWidgets, modifier: Modifier = Modifier,
) {
    val c = Orbit.colors
    val left = ThumbLayout.onLeft(hand)
    val align = if (left) TextAlign.Start else TextAlign.End
    var editing by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(widgets.slots.isEmpty()) { if (widgets.slots.isEmpty()) editing = false }
    val now by produceState(LocalDateTime.now()) {
        while (true) { delay(60_000L - System.currentTimeMillis() % 60_000L); value = LocalDateTime.now() }
    }
    BoxWithConstraints(modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing), contentAlignment = Alignment.TopCenter) {
        val wide = maxWidth > maxHeight
        Column(
            Modifier.widthIn(max = 560.dp).fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = if (wide) 48.dp else 20.dp),
            horizontalAlignment = if (left) Alignment.Start else Alignment.End,
        ) {
            Gap(h = if (wide) 24.dp else 56.dp)
            // The day
            Text(GlanceNumbers.greeting(now.hour), style = onWallpaper(MaterialTheme.typography.titleMedium), color = c.muted,
                modifier = Modifier.padding(horizontal = 4.dp))
            Text(now.format(DAY), style = onWallpaper(MaterialTheme.typography.displaySmall), color = c.text, textAlign = align,
                modifier = Modifier.padding(horizontal = 4.dp).semantics { heading() })
            val phone = GlanceNumbers.phone(battery, charging)
            Text(listOfNotNull(now.format(DATE), phone).joinToString("  ·  "), style = onWallpaper(MaterialTheme.typography.bodyLarge), color = c.muted,
                textAlign = align, modifier = Modifier.padding(horizontal = 4.dp))
            Gap(h = 22.dp)

            // Orbit
            SectionLabel("Your devices", Modifier.padding(horizontal = 4.dp, vertical = 6.dp).semantics { heading() })
            if (link != OrbitLink.Ready || s == null || !s.ok) {
                val l = Glance.line(link, s)
                Column(Modifier.fillMaxWidth().glass(RoundedCornerShape(24.dp)).padding(18.dp), horizontalAlignment = if (left) Alignment.Start else Alignment.End) {
                    Text(l.text.ifBlank { "Waiting for Orbithread…" }, style = MaterialTheme.typography.bodyLarge, color = c.muted, textAlign = align)
                    if (l.button != null) {
                        Gap(h = 12.dp)
                        QuietButton(l.button, if (l.tap == GlanceTap.GetOrbit) onGetOrbit else onOrbit)
                    }
                }
            } else {
                Strip(GlanceNumbers.tiles(GlanceNumbers.of(s)), onOrbit)
                val playing = s.media.firstOrNull { it.playing }
                val lines = listOfNotNull(
                    playing?.let { m -> "Playing " + listOf(m.title, m.artist).filter { it.isNotBlank() }.joinToString(" · ").ifBlank { m.app } + if (m.device.isBlank()) "" else ", on ${m.device}" },
                    Glance.online(s),
                    s.working.takeIf { it.isNotEmpty() }?.let { "Coding mode on ${it.joinToString(", ")}" },
                )
                Gap(h = 8.dp)
                lines.forEach { Text(it, style = onWallpaper(MaterialTheme.typography.bodyMedium), color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    textAlign = align, modifier = Modifier.padding(horizontal = 4.dp, vertical = 2.dp)) }
            }
            Gap(h = 22.dp)

            // Widgets
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                SectionLabel("Widgets", Modifier.padding(horizontal = 4.dp).weight(1f).semantics { heading() })
                if (widgets.slots.isNotEmpty()) QuietButton(if (editing) "Done" else "Edit", { editing = !editing })
            }
            Gap(h = 8.dp)
            Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                widgets.slots.forEachIndexed { i, slot ->
                    WidgetCard(slot, widgets, editing, first = i == 0, last = i == widgets.slots.lastIndex)
                }
            }
            if (widgets.slots.isEmpty()) {
                Text("Put the widgets you check most here: weather, calendar, notes, music. All in one place, a swipe from home.",
                    style = onWallpaper(MaterialTheme.typography.bodyMedium), color = c.muted, textAlign = align, modifier = Modifier.padding(horizontal = 4.dp, vertical = 4.dp))
                Gap(h = 8.dp)
            } else Gap(h = 12.dp)
            Row(Modifier.fillMaxWidth(), horizontalArrangement = if (left) Arrangement.spacedBy(10.dp, Alignment.Start) else Arrangement.spacedBy(10.dp, Alignment.End)) {
                if (widgets.slots.size < WidgetCodec.MAX) QuietButton("Add a widget", widgets.onAdd)
                if (link.installed) QuietButton("Open Orbithread", onOrbit)
            }
            Gap(h = 40.dp)
        }
    }
}

/** Orbit's four numbers in one glass strip. */
@Composable
private fun Strip(tiles: List<GlanceTile>, onTap: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().pressable(onClick = onTap).glass(RoundedCornerShape(24.dp)).padding(vertical = 14.dp, horizontal = 6.dp)
            .semantics(mergeDescendants = true) { role = Role.Button; contentDescription = tiles.joinToString(". ") { it.description } + ". Opens Orbithread" },
    ) {
        tiles.forEach { t ->
            Column(Modifier.weight(1f).padding(horizontal = 4.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                Text(t.value, style = MaterialTheme.typography.titleLarge.merge(Tabular), color = if (t.warn) c.warn else c.text, maxLines = 1)
                Gap(h = 2.dp)
                Text(t.caption, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

/** One widget, as wide as the page and as tall as its slot; while editing, its controls under it. */
@Composable
private fun WidgetCard(slot: WidgetSlot, w: GlanceWidgets, editing: Boolean, first: Boolean, last: Boolean) {
    val c = Orbit.colors
    val context = LocalContext.current
    val info = remember(slot.id) { w.host.info(slot.id) }
    val label = remember(info) { info?.let { runCatching { it.loadLabel(context.packageManager) }.getOrNull() }.orEmpty().ifBlank { "Widget" } }
    Column(Modifier.fillMaxWidth()) {
        if (info == null) {
            Row(Modifier.fillMaxWidth().glass(RoundedCornerShape(24.dp)).padding(start = 18.dp, end = 6.dp, top = 6.dp, bottom = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                Text("This widget's app was removed.", style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.weight(1f))
                QuietButton("Remove", { w.onRemove(slot.id) })
            }
            return@Column
        }
        BoxWithConstraints(Modifier.fillMaxWidth().height(slot.height.dp).clip(RoundedCornerShape(24.dp)).semantics { contentDescription = label }) {
            val width = maxWidth.value.toInt()
            AndroidView(
                factory = { ctx ->
                    w.views.getOrPut(slot.id) { w.host.view(ctx, slot.id, info) }.also { v -> (v.parent as? ViewGroup)?.removeView(v) }
                },
                update = { v -> w.host.sized(v, width, slot.height) },
                modifier = Modifier.fillMaxSize(),
            )
        }
        if (editing) {
            Gap(h = 4.dp)
            Row(Modifier.fillMaxWidth().glass(RoundedCornerShape(999.dp)), verticalAlignment = Alignment.CenterVertically) {
                Text(label, style = MaterialTheme.typography.labelLarge, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f).padding(start = 16.dp))
                IconButton48(R.drawable.ic_chevron_left, "Move $label up", { w.onMove(slot.id, -1) }, enabled = !first, modifier = Modifier.rotate90())
                IconButton48(R.drawable.ic_chevron_right, "Move $label down", { w.onMove(slot.id, 1) }, enabled = !last, modifier = Modifier.rotate90())
                Box(Modifier.defaultMinSize(minWidth = 48.dp, minHeight = 48.dp).pressable(enabled = slot.height > WidgetCodec.MIN_HEIGHT) { w.onResize(slot.id, -WidgetCodec.STEP) }
                    .semantics { role = Role.Button; contentDescription = "Make $label shorter" }, contentAlignment = Alignment.Center) {
                    Text("−", style = MaterialTheme.typography.titleLarge, color = c.muted)
                }
                Box(Modifier.defaultMinSize(minWidth = 48.dp, minHeight = 48.dp).pressable(enabled = slot.height < WidgetCodec.MAX_HEIGHT) { w.onResize(slot.id, WidgetCodec.STEP) }
                    .semantics { role = Role.Button; contentDescription = "Make $label taller" }, contentAlignment = Alignment.Center) {
                    Text("+", style = MaterialTheme.typography.titleLarge, color = c.muted)
                }
                IconButton48(R.drawable.ic_trash, "Remove $label", { w.onRemove(slot.id) })
            }
        }
    }
}

/** The left / right chevrons turned to point up / down. */
private fun Modifier.rotate90(): Modifier = this.rotate(90f)

private val DAY = DateTimeFormatter.ofPattern("EEEE")
private val DATE = DateTimeFormatter.ofPattern("d MMMM")
