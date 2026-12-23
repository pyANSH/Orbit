// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.home

import android.text.format.DateFormat
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.graphics.StrokeCap
import dev.orbit.launcher.apps.AppMenu
import dev.orbit.launcher.apps.MenuItem
import dev.orbit.launcher.apps.movingItem
import dev.orbit.launcher.settings.PrefsCodec
import androidx.compose.runtime.produceState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shadow
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import dev.orbit.launcher.apps.AppEntry
import dev.orbit.launcher.settings.ClockStyle
import dev.orbit.launcher.ui.AppIcon
import dev.orbit.launcher.ui.Gap
import dev.orbit.launcher.ui.Glyph
import dev.orbit.launcher.ui.QuietButton
import dev.orbit.launcher.ui.SectionLabel
import dev.orbit.launcher.ui.glass
import dev.orbit.launcher.ui.pressable
import dev.orbit.shared.R
import dev.orbit.ui.Geist
import dev.orbit.ui.Orbit
import dev.orbit.ui.Tabular
import kotlinx.coroutines.delay
import java.time.LocalDateTime
import java.time.format.DateTimeFormatter
import java.util.Locale

/** The time now, renewed on the minute (and at once when the screen comes back). */
@Composable
fun rememberNow(): LocalDateTime = produceState(LocalDateTime.now()) {
    while (true) {
        value = LocalDateTime.now()
        delay(60_000L - System.currentTimeMillis() % 60_000L + 20)
    }
}.value

/** "9:41" and, on a 12-hour clock, "AM" beside it. */
fun clockText(now: LocalDateTime, h24: Boolean): Pair<String, String> =
    if (h24) now.format(DateTimeFormatter.ofPattern("HH:mm", Locale.ENGLISH)) to ""
    else now.format(DateTimeFormatter.ofPattern("h:mm", Locale.ENGLISH)) to now.format(DateTimeFormatter.ofPattern("a", Locale.ENGLISH))

fun dateText(now: LocalDateTime): String = now.format(DateTimeFormatter.ofPattern("EEEE, d MMMM", Locale.ENGLISH))

/** On a wallpaper the type carries a faint shadow of the opposite tone, so it holds on a busy picture. */
@Composable
fun onWallpaper(style: TextStyle): TextStyle {
    val c = Orbit.colors
    return style.copy(shadow = Shadow(if (c.isDark) Color.Black.copy(alpha = 0.35f) else Color.White.copy(alpha = 0.5f), Offset(0f, 1f), 14f))
}

/** Everything home needs that isn't an app: the hand, the meeting, the agents, "Needs you" and the search bar. */
class HomeExtras(
    val hand: Hand = Hand.Right,
    /** The phone's events around now; null = the meeting line asks for the calendar first; turned off = [meetingOn] false. */
    val events: List<CalendarEvent>? = null,
    val meetingOn: Boolean = false,
    val onMeeting: (CalendarEvent?) -> Unit = {},
    val agents: AgentsLine? = null,
    val onAgents: (AgentsTap) -> Unit = {},
    val needs: NeedsCard? = null,
    /** The apps of [NeedsCard.apps], by package, in that order. */
    val needApps: List<AppEntry> = emptyList(),
    val onNeedsOrbit: () -> Unit = {},
    /** "Google", "Claude": what the search bar's own button opens. */
    val searchName: String = "Google",
    /** That app's icon, when the target is an app on this phone. */
    val searchApp: AppEntry? = null,
    val searchIsAssistant: Boolean = false,
    val onSearch: () -> Unit = {},
    val onSearchTarget: () -> Unit = {},
)

/**
 * Home: the time and the date on top, under them the next meeting and one quiet line about the agents, then, at the
 * foot, where the thumb is: "Needs you" (only when something does), the routine's row, six apps (the pinned first,
 * then the [suggested]; a faint line parts the two) and the dock: Orbit, All apps and the search bar, from the thumb's
 * corner ([ThumbLayout.dock]). An app in [dots] (packages) has a notification waiting. Up from anywhere opens all
 * apps, sideways the glance page and the deck, a long press settings. [onOrbit] is null while Orbit isn't installed.
 */
@Composable
fun HomePage(
    clock: ClockStyle, line: GlanceLine, favourites: List<AppEntry>, suggested: List<AppEntry>, dots: Set<String>, showHomeHint: Boolean,
    onGlance: () -> Unit, onLaunch: (AppEntry) -> Unit, onPin: (AppEntry) -> Unit, onHide: (AppEntry) -> Unit, onInfo: (AppEntry) -> Unit, onApps: () -> Unit, onSettings: () -> Unit,
    onSetHome: () -> Unit, onDismissHint: () -> Unit, modifier: Modifier = Modifier,
    moment: MomentOnHome? = null, momentActions: MomentActions? = null, onOrbit: (() -> Unit)? = null, extras: HomeExtras = HomeExtras(),
) {
    val c = Orbit.colors
    val context = LocalContext.current
    val now = rememberNow()
    val h24 = clock.is24(DateFormat.is24HourFormat(context))
    val (time, half) = clockText(now, h24)
    val meeting = remember(extras.events, now, h24) { extras.events?.let { NextMeeting.line(it, now, h24) } }
    BoxWithConstraints(
        modifier.fillMaxSize()
            .pointerInput(Unit) { detectTapGestures(onLongPress = { onSettings() }) }
            .semantics {
                customActions = listOf(
                    CustomAccessibilityAction("Launcher settings") { onSettings(); true },
                    CustomAccessibilityAction("All apps") { onApps(); true },
                    CustomAccessibilityAction("Search") { extras.onSearch(); true },
                )
            }
            .windowInsetsPadding(WindowInsets.safeDrawing),
    ) {
        val wide = maxWidth > maxHeight
        val tall = maxHeight
        val fontScale = androidx.compose.ui.platform.LocalDensity.current.fontScale
        // The clock is as large as the window lets it be, and no larger than is calm.
        val clockSize = (minOf(maxWidth.value * 0.26f, maxHeight.value * if (tall < 400.dp) 0.22f else if (wide) 0.26f else 0.13f)).coerceIn(52f, 116f)
        Column(Modifier.fillMaxSize().padding(horizontal = if (wide) 48.dp else 24.dp)) {
            Gap(h = if (tall < 400.dp) 6.dp else if (wide) 16.dp else 36.dp)
            // ---- the top: the time, the date, the meeting, the agents ----
            Row(verticalAlignment = Alignment.Bottom, modifier = Modifier.padding(start = 2.dp).clearAndSetSemantics { contentDescription = "$time $half, ${dateText(now)}"; heading() }) {
                Text(time, style = onWallpaper(TextStyle(fontFamily = Geist, fontWeight = FontWeight.Light, fontSize = clockSize.sp,
                    lineHeight = clockSize.sp, letterSpacing = (-0.045).em).merge(Tabular)), color = c.text, maxLines = 1, softWrap = false)
                if (half.isNotEmpty()) {
                    Gap(w = 8.dp)
                    Text(half, style = onWallpaper(MaterialTheme.typography.titleMedium), color = c.muted, modifier = Modifier.padding(bottom = (clockSize * 0.14f).dp))
                }
            }
            Text(dateText(now).uppercase(Locale.ENGLISH), style = onWallpaper(MaterialTheme.typography.labelLarge.copy(letterSpacing = 0.14.em, fontWeight = FontWeight.Medium)),
                color = c.muted, modifier = Modifier.padding(start = 4.dp, top = 2.dp).clearAndSetSemantics { })
            Gap(h = if (tall < 400.dp) 4.dp else 14.dp)
            if (extras.meetingOn) MeetingRow(meeting, asks = extras.events == null) { extras.onMeeting(meeting?.event) }
            extras.agents?.let { AgentsRow(it) { extras.onAgents(it.tap) } }
            GlanceRow(line, onGlance)

            Spacer(Modifier.weight(1f))

            // ---- the thumb's half ----
            // Left out where the window is too short for it (a phone on its side); settings offers the same.
            if (showHomeHint && tall >= 400.dp) {
                Column(Modifier.widthIn(max = 520.dp).fillMaxWidth().glass(RoundedCornerShape(20.dp)).padding(start = 16.dp, end = 6.dp, top = 14.dp, bottom = 6.dp)) {
                    Text("Make Orbithread Launcher your home screen?", style = MaterialTheme.typography.bodyMedium, color = c.text, modifier = Modifier.padding(end = 10.dp))
                    Gap(h = 8.dp)
                    Row(Modifier.align(Alignment.End)) {
                        QuietButton("Not now", onDismissHint, color = c.muted)
                        Gap(w = 6.dp)
                        QuietButton("Set as home app", onSetHome)
                    }
                }
                Gap(h = 14.dp)
            }
            val needsFits = tall >= (if (wide) 420.dp else 520.dp) * fontScale.coerceAtLeast(1f)
            val reduced = Orbit.reducedMotion
            androidx.compose.animation.AnimatedVisibility(
                extras.needs != null && needsFits,
                enter = fadeIn(androidx.compose.animation.core.tween(if (reduced) dev.orbit.shared.ui.Motion.reducedMs else 220)),
                exit = fadeOut(androidx.compose.animation.core.tween(if (reduced) dev.orbit.shared.ui.Motion.reducedMs else 160)),
            ) {
                val last = remember { mutableStateOf(extras.needs) }
                if (extras.needs != null) last.value = extras.needs
                last.value?.let { n ->
                    Column {
                        NeedsCardView(n, extras.needApps, dots, onLaunch, { extras.onAgents(AgentsTap.Open(it)) }, extras.onNeedsOrbit)
                        Gap(h = 12.dp)
                    }
                }
            }
            // The moment row: dropped before the clock is squeezed, its labels first.
            val momentFits = tall >= (if (wide) 400.dp else 460.dp) * fontScale.coerceAtLeast(1f)
            val labels = !wide && tall >= 640.dp && fontScale <= 1.3f
            androidx.compose.animation.AnimatedVisibility(
                moment != null && momentActions != null && momentFits,
                enter = fadeIn(androidx.compose.animation.core.tween(if (reduced) dev.orbit.shared.ui.Motion.reducedMs else 260)),
                exit = fadeOut(androidx.compose.animation.core.tween(if (reduced) dev.orbit.shared.ui.Motion.reducedMs else 180)),
            ) {
                // Holds the last moment while it fades away.
                val last = remember { mutableStateOf(moment) }
                if (moment != null) last.value = moment
                val m = last.value
                if (m != null && momentActions != null) Column {
                    MomentRow(m, labels, wide, momentActions)
                    Gap(h = 6.dp)
                }
            }
            // No room for the moment row: its apps lead the free places of the six instead.
            val free = remember(favourites, suggested, moment, momentFits) { freePlaces(favourites, suggested, if (momentFits) emptyList() else moment?.apps.orEmpty()) { it.key } }
            if (favourites.isNotEmpty() || free.isNotEmpty()) {
                val cells = remember(favourites, free) { favourites.map { it to true } + free.map { it to false } }
                val firstSuggested = if (favourites.isEmpty()) null else free.firstOrNull()?.key
                BoxWithConstraints(Modifier.fillMaxWidth().widthIn(max = 520.dp).align(if (ThumbLayout.onLeft(extras.hand)) Alignment.Start else Alignment.End)) {
                    val cell = if (wide) 76.dp else maxWidth / PrefsCodec.MAX_FAVOURITES
                    LazyRow(userScrollEnabled = false, modifier = Modifier.fillMaxWidth()) {
                        items(cells, key = { it.first.key }) { (app, pinned) ->
                            HomeIcon(app, pinned, dot = app.packageName in dots, parted = app.key == firstSuggested, onLaunch, onPin, onHide, onInfo,
                                Modifier.width(cell).movingItem(this))
                        }
                    }
                }
                Gap(h = 12.dp)
            }
            Dock(extras, onApps, Modifier.widthIn(max = 560.dp).fillMaxWidth().align(if (ThumbLayout.onLeft(extras.hand)) Alignment.Start else Alignment.End))
            Gap(h = 18.dp)
        }
    }
}

/** The bottom row, from the thumb's corner: All apps, then the search bar reaching across ([ThumbLayout.dock]). No Orbit button: Orbit is an app on the home screen like the others. */
@Composable
private fun Dock(extras: HomeExtras, onApps: () -> Unit, modifier: Modifier) {
    val c = Orbit.colors
    val left = ThumbLayout.onLeft(extras.hand)
    Row(modifier, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        ThumbLayout.dock(extras.hand, orbit = false).forEach { item ->
            when (item) {
                DockItem.Orbit -> {}
                DockItem.Apps -> Box(
                    Modifier.size(56.dp).pressable(onClick = onApps).glass(CircleShape).semantics { role = Role.Button; contentDescription = "All apps" },
                    contentAlignment = Alignment.Center,
                ) { Glyph(dev.orbit.launcher.R.drawable.ic_layout_grid, c.text, 20.dp) }
                DockItem.Search -> Row(
                    Modifier.weight(1f).height(56.dp).glass(RoundedCornerShape(999.dp)),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    // The target's own button sits at the end nearest the thumb.
                    if (left) { SearchTargetButton(extras); Gap(w = 2.dp) }
                    Row(
                        Modifier.weight(1f).fillMaxHeight().pressable(onClick = extras.onSearch).padding(horizontal = if (left) 8.dp else 18.dp)
                            .semantics(mergeDescendants = true) { role = Role.Button; contentDescription = "Search apps, or ${extras.searchName}" },
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Glyph(R.drawable.ic_search, c.muted, 18.dp)
                        Gap(w = 10.dp)
                        Text("Search", style = MaterialTheme.typography.bodyLarge, color = c.muted, maxLines = 1, modifier = Modifier.weight(1f))
                    }
                    if (!left) { Gap(w = 2.dp); SearchTargetButton(extras) }
                }
            }
        }
    }
}

/** The search bar's own button: straight to Google, the phone's assistant or the assistant app chosen in settings. */
@Composable
private fun SearchTargetButton(extras: HomeExtras) {
    val c = Orbit.colors
    Box(
        Modifier.padding(4.dp).size(48.dp).clip(CircleShape).pressable(onClick = extras.onSearchTarget)
            .semantics { role = Role.Button; contentDescription = if (extras.searchName == "Google") "Search Google" else "Open ${extras.searchName}" },
        contentAlignment = Alignment.Center,
    ) {
        val app = extras.searchApp
        when {
            app != null -> AppIcon(app.key, 30.dp)
            extras.searchIsAssistant -> Glyph(R.drawable.ic_sparkles, c.text, 20.dp)
            else -> Glyph(R.drawable.ic_globe, c.text, 20.dp)
        }
    }
}

/** The next meeting, or, before the calendar may be read, the offer to show it (the tap asks Android). */
@Composable
private fun MeetingRow(m: MeetingLine?, asks: Boolean, onTap: () -> Unit) {
    val c = Orbit.colors
    if (m == null && !asks) return
    Row(
        Modifier.defaultMinSize(minHeight = 44.dp).pressable(onClick = onTap)
            .semantics(mergeDescendants = true) { role = Role.Button; contentDescription = m?.let { "Next meeting: ${it.text}" } ?: "Show your next meeting" },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Glyph(dev.orbit.launcher.R.drawable.ic_calendar, if (m?.now == true) c.live else c.muted, 16.dp, Modifier.padding(start = 4.dp))
        Gap(w = 12.dp)
        Text(
            m?.text ?: "Show your next meeting", style = onWallpaper(MaterialTheme.typography.bodyLarge),
            color = if (m == null) c.muted else c.text, maxLines = 1, overflow = TextOverflow.Ellipsis,
        )
    }
}

/** Where agents are at work, in muted type, and the one thing to look at (a question, a report) after it in the accent. */
@Composable
private fun AgentsRow(a: AgentsLine, onTap: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.defaultMinSize(minHeight = 44.dp).pressable(onClick = onTap)
            .semantics(mergeDescendants = true) { role = Role.Button; contentDescription = a.description },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.padding(start = 8.dp, end = 4.dp).size(8.dp).clip(CircleShape).background(if (a.highlight != null) c.live else c.faint.copy(alpha = 0.7f)))
        Gap(w = 12.dp)
        Column(Modifier.weight(1f, fill = false)) {
            a.highlight?.let { Text(it, style = onWallpaper(MaterialTheme.typography.bodyLarge.copy(fontWeight = FontWeight.Medium)), color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis) }
            a.working?.let { Text(it, style = onWallpaper(MaterialTheme.typography.bodyMedium), color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis) }
        }
    }
}

/** "Needs you": the agents' questions, what Orbit says needs you, and the apps with a notification, in one quiet card. */
@Composable
private fun NeedsCardView(n: NeedsCard, apps: List<AppEntry>, dots: Set<String>, onLaunch: (AppEntry) -> Unit, onQuestion: (String) -> Unit, onOrbit: () -> Unit) {
    val c = Orbit.colors
    Column(Modifier.widthIn(max = 560.dp).fillMaxWidth().glass(RoundedCornerShape(22.dp)).padding(vertical = 6.dp)) {
        SectionLabel("Needs you", Modifier.padding(start = 18.dp, top = 8.dp, bottom = 2.dp).semantics { heading() })
        n.questions.forEach { q ->
            NeedLine(R.drawable.ic_sparkles, "${q.agent.ifBlank { "An agent" }} asks: ${q.title.ifBlank { "a question" }}", c.live, "Answer") { onQuestion(q.id) }
        }
        if (n.more > 0) NeedLine(R.drawable.ic_sparkles, if (n.more == 1) "1 more question" else "${n.more} more questions", c.live, null, onOrbit)
        n.needs.forEach { NeedLine(R.drawable.ic_alert, it, c.warn, null, onOrbit) }
        if (apps.isNotEmpty()) {
            Row(Modifier.fillMaxWidth().padding(horizontal = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                apps.forEach { app ->
                    Box(
                        Modifier.size(52.dp).pressable { onLaunch(app) }.semantics { role = Role.Button; contentDescription = "${app.label}, has a notification" },
                        contentAlignment = Alignment.Center,
                    ) { AppIcon(app.key, 34.dp, app.packageName in dots) }
                }
            }
        }
    }
}

@Composable
private fun NeedLine(icon: Int, text: String, tint: Color, button: String?, onTap: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().defaultMinSize(minHeight = 48.dp).pressable(onClick = onTap).padding(horizontal = 18.dp)
            .semantics(mergeDescendants = true) { role = Role.Button },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Glyph(icon, tint, 16.dp)
        Gap(w = 12.dp)
        Text(text, style = MaterialTheme.typography.bodyMedium, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
        if (button != null) {
            Gap(w = 10.dp)
            Text(button, style = MaterialTheme.typography.labelLarge, color = c.accentText,
                modifier = Modifier.clip(RoundedCornerShape(999.dp)).background(c.accent).padding(horizontal = 12.dp, vertical = 6.dp))
        }
    }
}

/** What fills the six after the [pinned] apps: [moment]'s apps first (empty while they have a row of their own), then the [suggested]. */
internal fun <T> freePlaces(pinned: List<T>, suggested: List<T>, moment: List<T>, key: (T) -> String): List<T> {
    val taken = pinned.map(key).toSet()
    return (moment + suggested).distinctBy(key).filter { key(it) !in taken }.take((PrefsCodec.MAX_FAVOURITES - pinned.size).coerceAtLeast(0))
}

/**
 * One app in the home row. A suggestion looks like a pinned app; the first of them carries a faint line at its left,
 * where the pinned ones end. A long press: unpin a pinned app; pin a suggestion or keep it out of the suggestions.
 */
@Composable
private fun HomeIcon(
    app: AppEntry, pinned: Boolean, dot: Boolean, parted: Boolean,
    onLaunch: (AppEntry) -> Unit, onPin: (AppEntry) -> Unit, onHide: (AppEntry) -> Unit, onInfo: (AppEntry) -> Unit, modifier: Modifier = Modifier,
) {
    val c = Orbit.colors
    var menu by remember { mutableStateOf(false) }
    val actions = if (pinned) listOf(MenuItem("Unpin from home") { onPin(app) }, MenuItem("App info") { onInfo(app) })
    else listOf(MenuItem("Pin to home") { onPin(app) }, MenuItem("Don't suggest this app") { onHide(app) }, MenuItem("App info") { onInfo(app) })
    Box(
        modifier.defaultMinSize(minHeight = 64.dp)
            .drawBehind {
                if (parted) drawLine(c.faint.copy(alpha = 0.45f), Offset(0f, size.height / 2 - 11.dp.toPx()), Offset(0f, size.height / 2 + 11.dp.toPx()), 1.dp.toPx(), StrokeCap.Round)
            }
            .pressable(onLongClick = { menu = true }) { onLaunch(app) }
            .semantics {
                role = Role.Button
                contentDescription = app.label + (if (pinned) "" else ", suggested") + (if (dot) ", has a notification" else "")
                onClick("Open") { onLaunch(app); true }
                customActions = actions.map { a -> CustomAccessibilityAction(a.label) { a.run(); true } }
            },
        contentAlignment = Alignment.Center,
    ) {
        AppIcon(app.key, 52.dp, dot)
        AppMenu(menu, { menu = false }, actions)
    }
}

/** The one line from Orbit. A dot in the accent when something is live; its button only when Orbit needs a hand. */
@Composable
private fun GlanceRow(line: GlanceLine, onTap: () -> Unit) {
    val c = Orbit.colors
    AnimatedContent(line, transitionSpec = { fadeIn() togetherWith fadeOut() }, label = "glance") { l ->
        if (l.text.isBlank()) { Box(Modifier); return@AnimatedContent }
        Row(
            Modifier.defaultMinSize(minHeight = 48.dp).then(if (l.tap != GlanceTap.None) Modifier.pressable(onClick = onTap) else Modifier)
                .semantics(mergeDescendants = true) { if (l.tap != GlanceTap.None) role = Role.Button },
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.padding(start = 4.dp).size(8.dp).clip(CircleShape).background(if (l.live) c.live else c.faint.copy(alpha = 0.7f)))
            Gap(w = 12.dp)
            Text(l.text, style = onWallpaper(MaterialTheme.typography.bodyLarge), color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
            if (l.button != null) {
                Gap(w = 14.dp)
                Text(l.button, style = MaterialTheme.typography.labelLarge, color = c.accentText,
                    modifier = Modifier.clip(RoundedCornerShape(999.dp)).background(c.accent).padding(horizontal = 14.dp, vertical = 8.dp))
            }
        }
    }
}
