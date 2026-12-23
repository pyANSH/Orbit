// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.widget

import androidx.compose.runtime.Composable
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.DpSize
import androidx.compose.ui.unit.dp
import androidx.glance.GlanceModifier
import androidx.glance.Image
import androidx.glance.ImageProvider
import androidx.glance.LocalContext
import androidx.glance.LocalSize
import androidx.glance.action.Action
import androidx.glance.action.clickable
import androidx.glance.appwidget.LinearProgressIndicator
import androidx.glance.appwidget.action.actionStartActivity
import androidx.glance.appwidget.action.actionStartService
import androidx.glance.appwidget.cornerRadius
import androidx.glance.background
import androidx.glance.layout.Alignment
import androidx.glance.layout.Box
import androidx.glance.layout.Column
import androidx.glance.layout.ColumnScope
import androidx.glance.layout.Row
import androidx.glance.layout.Spacer
import androidx.glance.layout.fillMaxHeight
import androidx.glance.layout.fillMaxSize
import androidx.glance.layout.fillMaxWidth
import androidx.glance.layout.height
import androidx.glance.layout.padding
import androidx.glance.layout.size
import androidx.glance.layout.width
import androidx.glance.text.Text
import androidx.glance.unit.ColorProvider
import dev.orbit.app.R
import dev.orbit.app.quick.QuickActivity
import dev.orbit.app.ui.DeviceUi
import dev.orbit.shared.Actions
import dev.orbit.shared.BatteryLevel
import dev.orbit.shared.Device
import dev.orbit.shared.Format
import dev.orbit.shared.Kinds
import dev.orbit.shared.MediaControl
import dev.orbit.shared.Quick
import dev.orbit.shared.Times
import dev.orbit.shared.ui.DarkTokens

/*
 * The widget pack: ten small, dense widgets next to the one resizable Orbit widget. Each reads the cached state like
 * OrbitWidget; motion comes from Motion.kt (pulse, radar, equalizer, ticker, live clock / countdown).
 */

private fun sizes(vararg s: Pair<Int, Int>) = s.map { DpSize(it.first.dp, it.second.dp) }.toSet()

/** Identity colors of the nested battery rings (outer → inner) and their legend dots. */
private val ORBIT_COLORS = longArrayOf(DarkTokens.live, 0xFF60A5FA, 0xFFA78BFA, 0xFFFBBF24)

private fun levelColor(d: Device): Long = when {
    !d.online || (d.isAccessory && d.connected == false) -> DarkTokens.offline
    d.battery?.charging == true -> DarkTokens.live
    else -> when (BatteryLevel.of(d.battery)) {
        BatteryLevel.BAD -> DarkTokens.bad
        BatteryLevel.WARN -> DarkTokens.warn
        else -> DarkTokens.text
    }
}

private fun cp(argb: Long) = ColorProvider(androidx.compose.ui.graphics.Color(argb))

@Composable
private fun px(dp: Dp): Int = (dp.value * LocalContext.current.resources.displayMetrics.density).toInt().coerceIn(16, 400)

@Composable
private fun Label(text: String, color: ColorProvider = W.muted, size: Int = 11, medium: Boolean = false, modifier: GlanceModifier = GlanceModifier) =
    Text(text, modifier = modifier, style = W.style(color, size, medium), maxLines = 1)

/** Round button with feedback. */
@Composable
private fun Btn(icon: Int, tint: ColorProvider, action: Action, size: Dp = 36.dp, bg: ColorProvider = W.raised, description: String? = null) =
    Box(GlanceModifier.size(size).background(bg).cornerRadius(size / 2).clickable(action), contentAlignment = Alignment.Center) {
        Glyph(icon, tint, size * 0.46f, description = description)
    }

@Composable
private fun PackCtx.DeviceBtn(d: Device, action: String, size: Dp = 36.dp, normal: ColorProvider = W.text) =
    Btn(icon(d, action), tint(d, action, normal), act(d, action), size, description = "${DeviceUi.label(d, action)} ${d.name}")

@Composable
private fun Empty(text: String) = Box(GlanceModifier.fillMaxSize().clickable(openApp()), contentAlignment = Alignment.Center) {
    Label(text, size = 12)
}

// --- 1. Battery orbit: nested rings, lowest device in the middle, legend when wide -----------------------------

internal class BatteryOrbitWidget : PackWidget(sizes(110 to 110, 220 to 110)) {
    @Composable
    override fun Body(c: PackCtx) {
        val ds = c.batteries.take(4)
        if (ds.isEmpty()) return Empty("No batteries yet")
        val size = LocalSize.current
        val ring = minOf(size.height - 24.dp, 150.dp)
        val low = ds.minBy { it.battery!!.level }
        Row(GlanceModifier.fillMaxSize().clickable(openApp()), verticalAlignment = Alignment.CenterVertically) {
            Box(GlanceModifier.size(ring), contentAlignment = Alignment.Center) {
                val rings = ds.mapIndexed { i, d -> Triple(d.battery!!.level / 100f, ORBIT_COLORS[i], d.online) }
                Image(ImageProvider(WidgetArt.orbits(rings, px(ring))), contentDescription = null, modifier = GlanceModifier.size(ring))
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Label(Format.batteryText(low.battery), cp(levelColor(low)), size = if (ring > 100.dp) 20 else 15, medium = true)
                    Label(low.name.take(10), size = 10)
                }
            }
            if (size.width >= 200.dp) {
                Spacer(GlanceModifier.width(12.dp))
                Column(GlanceModifier.defaultWeight()) {
                    ds.forEachIndexed { i, d ->
                        Row(GlanceModifier.fillMaxWidth().padding(vertical = 3.dp), verticalAlignment = Alignment.CenterVertically) {
                            Glyph(R.drawable.widget_dot, cp(ORBIT_COLORS[i]), 8.dp)
                            Spacer(GlanceModifier.width(6.dp))
                            Label(d.name, if (d.online) W.text else W.muted, 12, modifier = GlanceModifier.defaultWeight())
                            if (d.battery?.charging == true && d.online) { Pulse(12.dp); Spacer(GlanceModifier.width(4.dp)) }
                            Label(Format.batteryText(d.battery), cp(levelColor(d)), 12, medium = true)
                        }
                    }
                }
            }
        }
    }
}

// --- 2. Battery bars: one column per device ---------------------------------------------------------------------

internal class BatteryBarsWidget : PackWidget(sizes(110 to 48, 250 to 48, 250 to 110), pad = 10) {
    @Composable
    override fun Body(c: PackCtx) {
        val size = LocalSize.current
        val n = ((size.width - 8.dp) / 46.dp).toInt().coerceIn(2, 8)
        val ds = c.batteries.take(n)
        if (ds.isEmpty()) return Empty("No batteries yet")
        val barH = (size.height - 44.dp).coerceIn(14.dp, 70.dp)
        Row(GlanceModifier.fillMaxSize(), verticalAlignment = Alignment.CenterVertically) {
            for (d in ds) {
                Column(GlanceModifier.defaultWeight().clickable(openApp(d.id)), horizontalAlignment = Alignment.CenterHorizontally) {
                    val charging = d.battery?.charging == true && d.online
                    if (charging) Pulse(14.dp) else Glyph(Kinds.icon(d.kind), if (d.online) W.muted else W.faint, 14.dp)
                    Spacer(GlanceModifier.height(3.dp))
                    Image(ImageProvider(WidgetArt.bar(d.battery!!.level / 100f, levelColor(d), px(8.dp), px(barH))), null, GlanceModifier.size(8.dp, barH))
                    Spacer(GlanceModifier.height(3.dp))
                    Label(Format.batteryText(d.battery), cp(levelColor(d)), 11, medium = true)
                }
            }
        }
    }
}

// --- 3. Now playing: equalizer, live elapsed time, progress, controls ------------------------------------------

internal class NowPlayingWidget : PackWidget(sizes(250 to 70, 180 to 150)) {
    @Composable
    override fun Body(c: PackCtx) {
        val d = c.media ?: return Empty("Nothing playing on your devices")
        val m = d.media!!
        val tall = LocalSize.current.height >= 140.dp
        val pos = m.positionMs?.let { p ->
            val since = if (m.playing) (now() - (Times.parse(m.at)?.toEpochMilli() ?: now())).coerceAtLeast(0) else 0
            (p + since).coerceAtMost(m.durationMs ?: Long.MAX_VALUE)
        }
        val info = @Composable { scope: ColumnScope ->
            Label(m.title?.takeIf { it.isNotBlank() } ?: m.app.ifBlank { "Playing" }, W.text, if (tall) 15 else 14, medium = true)
            Label(listOfNotNull(m.artist?.takeIf { it.isNotBlank() }, d.name).joinToString(" · "), size = 11)
        }
        val progress = @Composable {
            if (pos != null && (m.durationMs ?: 0) > 0) {
                Spacer(GlanceModifier.height(5.dp))
                LinearProgressIndicator(pos.toFloat() / m.durationMs!!, GlanceModifier.fillMaxWidth().height(3.dp), W.live, W.raised)
                if (tall) {
                    Spacer(GlanceModifier.height(2.dp))
                    Row(GlanceModifier.fillMaxWidth()) {
                        Elapsed(pos, m.playing)
                        Spacer(GlanceModifier.defaultWeight())
                        Label(clock(m.durationMs), size = 12)
                    }
                }
            }
        }
        val controls = @Composable {
            // one tap: this PC's audio on this phone (and its earphones); again = back on the PC (PROTOCOL 29)
            if (dev.orbit.app.medialink.PcMedia.canListen(d)) {
                Btn(R.drawable.ic_headphones, W.muted, actionStartService(
                    dev.orbit.app.medialink.PcMedia.toggleListenIntent(LocalContext.current, d.id, d.name), isForegroundService = true),
                    32.dp, description = "Play on this phone")
                Spacer(GlanceModifier.width(4.dp))
            }
            if (m.canPrev) c.DeviceBtn(d, MEDIA_PREFIX + MediaControl.PREVIOUS, 32.dp, W.muted).also { Spacer(GlanceModifier.width(4.dp)) }
            Btn(c.icon(d, MEDIA_PREFIX + MediaControl.PLAY_PAUSE, if (m.playing) R.drawable.ic_pause else R.drawable.ic_play),
                c.tint(d, MEDIA_PREFIX + MediaControl.PLAY_PAUSE, W.bg), act(d, MEDIA_PREFIX + MediaControl.PLAY_PAUSE), 38.dp, W.text,
                if (m.playing) "Pause" else "Play")
            if (m.canNext) Spacer(GlanceModifier.width(4.dp)).also { c.DeviceBtn(d, MEDIA_PREFIX + MediaControl.NEXT, 32.dp, W.muted) }
        }
        val art = @Composable {
            Box(GlanceModifier.size(36.dp).background(W.raised).cornerRadius(10.dp), contentAlignment = Alignment.Center) {
                if (m.playing) Equalizer(20.dp) else Glyph(Kinds.icon(d.kind), W.muted, 18.dp)
            }
        }
        if (tall) Column(GlanceModifier.fillMaxSize().clickable(openApp(d.id))) {
            Row(verticalAlignment = Alignment.CenterVertically) { art(); Spacer(GlanceModifier.width(10.dp)); Label(m.app.ifBlank { d.name }, size = 12) }
            Spacer(GlanceModifier.defaultWeight())
            info(this)
            progress()
            Spacer(GlanceModifier.height(8.dp))
            Row(GlanceModifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalAlignment = Alignment.CenterVertically) { controls() }
        } else Row(GlanceModifier.fillMaxSize(), verticalAlignment = Alignment.CenterVertically) {
            art()
            Spacer(GlanceModifier.width(10.dp))
            Column(GlanceModifier.defaultWeight().clickable(openApp(d.id))) { info(this); progress() }
            Spacer(GlanceModifier.width(8.dp))
            controls()
        }
    }
}

private fun clock(ms: Long?): String = ms?.let { val s = it / 1000; if (s >= 3600) "%d:%02d:%02d".format(s / 3600, s / 60 % 60, s % 60) else "%d:%02d".format(s / 60, s % 60) } ?: ""

// --- 4. Ticker: one line that slides through everything worth knowing -----------------------------------------

/** What the ticker and the clock's status line say, most urgent first. */
internal fun PackCtx.cards(): List<Card> {
    val out = mutableListOf<Card>()
    for (d in st.visible) d.pending?.atInstant?.let { at ->
        out += Card(Actions.info(d.pending!!.action, d.customActions).iconRes, "${d.name}: ${Actions.info(d.pending!!.action, d.customActions).label.lowercase()}",
            "in ${((at.toEpochMilli() - now()) / 60_000).coerceAtLeast(0)} min · open Orbithread to cancel", DarkTokens.warn)
    }
    for (d in batteries) if (d.online && d.battery?.charging != true && BatteryLevel.of(d.battery) != BatteryLevel.NORMAL) {
        out += Card(R.drawable.ic_battery_low, "${d.name} ${Format.batteryText(d.battery)}", "Charge soon", levelColor(d))
    }
    st.visible.filter { it.media?.playing == true }.forEach { d ->
        out += Card(R.drawable.ic_play, d.media!!.line, "Playing on ${d.name}", DarkTokens.live)
    }
    batteries.filter { it.battery?.charging == true && it.online }.forEach { d ->
        out += Card(R.drawable.ic_battery_charging, "${d.name} charging", Format.batteryText(d.battery), DarkTokens.live)
    }
    st.visible.filter { it.isAccessory && it.connected == true }.forEach { d ->
        out += Card(Kinds.icon(d.kind), d.name, listOfNotNull(Format.batteryText(d.battery).ifBlank { null }, st.parentName(d)?.let { "on $it" }).joinToString(" · "))
    }
    st.visible.filter { !it.isAccessory && !it.online && it.agent }.forEach { d ->
        out += Card(Kinds.icon(d.kind), "${d.name} offline", Format.relativeTime(d.lastSeen).let { if (it.isBlank()) "Not reachable" else "Seen $it" }, DarkTokens.offline)
    }
    st.self?.network?.let { n ->
        out += Card(if (n.type == "wifi") R.drawable.ic_wifi else R.drawable.ic_cellular, n.ssid ?: Format.networkLabel(n.type),
            listOfNotNull("This phone", n.latencyMs?.let { "$it ms" }).joinToString(" · "))
    }
    out += Card(R.drawable.ic_orbit, "${st.onlineCount} of ${st.totalCount} online",
        st.lastSyncAt?.let { "Synced ${Format.relativeTime(it)}" } ?: "Orbithread", if (st.onlineCount > 0) DarkTokens.live else DarkTokens.offline)
    return out.take(10)
}

internal class TickerWidget : PackWidget(sizes(180 to 48, 250 to 48), pad = 10) {
    @Composable
    override fun Body(c: PackCtx) {
        Row(GlanceModifier.fillMaxSize().clickable(openApp()), verticalAlignment = Alignment.CenterVertically) {
            Ticker(c.cards(), GlanceModifier.defaultWeight().fillMaxHeight())
            Spacer(GlanceModifier.width(8.dp))
            Column(horizontalAlignment = Alignment.CenterHorizontally) {
                if (c.st.onlineCount > 0) Pulse(14.dp) else Glyph(R.drawable.widget_dot, W.offline, 8.dp)
                Label("${c.st.onlineCount}/${c.st.totalCount}", size = 10)
            }
        }
    }
}

// --- 5. Clock & devices: live time, status line, ring row ------------------------------------------------------

internal class ClockWidget : PackWidget(sizes(250 to 110, 250 to 160)) {
    @Composable
    override fun Body(c: PackCtx) {
        val size = LocalSize.current
        Column(GlanceModifier.fillMaxSize().clickable(openApp()), verticalAlignment = Alignment.CenterVertically) {
            LiveClock()
            Spacer(GlanceModifier.height(4.dp))
            val top = c.cards().first()
            Row(verticalAlignment = Alignment.CenterVertically) {
                Glyph(top.icon, cp(top.tint), 12.dp)
                Spacer(GlanceModifier.width(6.dp))
                Label(top.title + if (top.sub.isNotBlank()) " · ${top.sub}" else "", size = 12)
            }
            if (size.height >= 150.dp) {
                Spacer(GlanceModifier.defaultWeight())
                Row(GlanceModifier.fillMaxWidth()) {
                    c.st.visible.filter { !it.isAccessory || it.connected == true }.take(((size.width - 8.dp) / 48.dp).toInt()).forEach { d ->
                        Column(GlanceModifier.defaultWeight().clickable(openApp(d.id)), horizontalAlignment = Alignment.CenterHorizontally) {
                            RingImage(d, 34.dp)
                            Label(Format.batteryLabel(d).ifBlank { d.name.take(6) }, cp(levelColor(d)), 10)
                        }
                    }
                }
            }
        }
    }
}

// --- 6. Power pad: main PC, live countdown + cancel, four power buttons / Wake ---------------------------------

internal class PowerPadWidget : PackWidget(sizes(150 to 150)) {
    @Composable
    override fun Body(c: PackCtx) {
        val d = c.mainPc ?: return Empty("Pair a PC to control it")
        Column(GlanceModifier.fillMaxSize()) {
            Row(GlanceModifier.fillMaxWidth().clickable(openApp(d.id)), verticalAlignment = Alignment.CenterVertically) {
                Glyph(Kinds.icon(d.kind), if (d.online) W.text else W.faint, 16.dp)
                Spacer(GlanceModifier.width(6.dp))
                Label(d.name, if (d.online) W.text else W.muted, 13, medium = true, modifier = GlanceModifier.defaultWeight())
                if (d.online) Pulse(14.dp) else Glyph(R.drawable.widget_dot, W.offline, 8.dp)
            }
            val meta = listOf(Format.batteryLabel(d), if (d.online) Format.networkLabel(d.network?.type) else "Offline",
                if (d.keepAwake == true) "Awake" else "", if (dev.orbit.shared.Coding.isOn(d)) "Coding" else "", d.volume?.let { if (it.muted) "Muted" else "Vol ${it.level}" } ?: "")
            Label(meta.filter { it.isNotBlank() }.joinToString(" · "), size = 11)
            Spacer(GlanceModifier.defaultWeight())
            val at = d.pending?.atInstant?.toEpochMilli()?.takeIf { it > now() }
            when {
                at != null -> Row(GlanceModifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Column(GlanceModifier.defaultWeight()) {
                        Label(Actions.info(d.pending!!.action, d.customActions).label, W.warn, 11)
                        Countdown(at, big = true)
                    }
                    c.DeviceBtn(d, Actions.CANCEL, 40.dp, W.warn)
                }
                !d.online && d.canWake -> Box(GlanceModifier.fillMaxWidth().height(48.dp).background(W.raised).cornerRadius(16.dp).clickable(act(d, Actions.WAKE)),
                    contentAlignment = Alignment.Center) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Glyph(c.icon(d, Actions.WAKE), c.tint(d, Actions.WAKE, W.live), 18.dp); Spacer(GlanceModifier.width(8.dp)); Label("Wake", W.text, 13, medium = true)
                    }
                }
                else -> {
                    // PROTOCOL 53: Coding mode takes the 4th button while the PC offers it (its on/off action, lit while on).
                    val coding = dev.orbit.shared.Coding.offered(d)
                    val codingOn = dev.orbit.shared.Coding.isOn(d)
                    val power = listOf(Actions.LOCK, Actions.SLEEP, Actions.SCREEN_OFF, Actions.RESTART, Actions.SHUTDOWN).filter { DeviceUi.canRun(d, it) }
                    val acts = if (coding) power.take(3) + dev.orbit.shared.Quick.codingAction(d) else power.take(4)
                    if (acts.isEmpty()) Label("Offline", size = 12)
                    acts.chunked(2).forEach { row ->
                        Row(GlanceModifier.fillMaxWidth().padding(top = 4.dp)) {
                            row.forEachIndexed { i, a ->
                                if (i > 0) Spacer(GlanceModifier.width(6.dp))
                                Box(GlanceModifier.defaultWeight().height(36.dp).background(W.raised).cornerRadius(12.dp).clickable(act(d, a)), contentAlignment = Alignment.Center) {
                                    val normal = when {
                                        Actions.isDestructive(a) -> W.danger
                                        a == Actions.CODING_OFF && codingOn -> W.live
                                        else -> W.text
                                    }
                                    Glyph(c.icon(d, a), c.tint(d, a, normal), 16.dp, description = DeviceUi.label(d, a))
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

// --- 7. Quick pins: the app's Quick row on the home screen ------------------------------------------------------

internal class QuickPinsWidget : PackWidget(sizes(110 to 48, 250 to 48, 250 to 110), pad = 8) {
    @Composable
    override fun Body(c: PackCtx) {
        val pins = Quick.effective(c.s.quickPins, c.st.scenes, c.mainPc?.id).map { Quick.describe(it, c.st.devices, c.st.scenes) }
        if (pins.isEmpty()) return Empty("Pin actions in Orbithread")
        val size = LocalSize.current
        val cols = (size.width / 62.dp).toInt().coerceIn(2, 6)
        val rows = (size.height / 52.dp).toInt().coerceIn(1, 3)
        val ctx = LocalContext.current
        Column(GlanceModifier.fillMaxSize(), verticalAlignment = Alignment.CenterVertically) {
            pins.take(cols * rows).chunked(cols).forEach { row ->
                Row(GlanceModifier.fillMaxWidth().defaultWeight()) {
                    row.forEach { p ->
                        Column(GlanceModifier.defaultWeight().fillMaxHeight().padding(2.dp).background(W.raised).cornerRadius(14.dp)
                            .clickable(actionStartActivity(QuickActivity.intent(ctx, p.action.id))),
                            verticalAlignment = Alignment.CenterVertically, horizontalAlignment = Alignment.CenterHorizontally) {
                            Glyph(p.iconRes, when { !p.available -> W.faint; p.destructive -> W.danger; else -> W.text }, 18.dp)
                            if (size.height >= 70.dp || rows == 1 && size.height >= 48.dp && cols <= 4) Label(p.title, if (p.available) W.text else W.faint, 10)
                        }
                    }
                    repeat(cols - row.size) { Spacer(GlanceModifier.defaultWeight()) }
                }
            }
        }
    }
}

// --- 8. Accessories: every Bluetooth thing, battery and where / when it was last seen --------------------------

internal class AccessoriesWidget : PackWidget(sizes(150 to 110, 250 to 110)) {
    @Composable
    override fun Body(c: PackCtx) {
        val ds = c.st.visible.filter { it.isAccessory }.sortedBy { if (it.connected == true) 0 else 1 }
        if (ds.isEmpty()) return Empty("No Bluetooth accessories yet")
        val size = LocalSize.current
        val on = ds.count { it.connected == true }
        Column(GlanceModifier.fillMaxSize()) {
            Row(GlanceModifier.fillMaxWidth().clickable(openApp()), verticalAlignment = Alignment.CenterVertically) {
                Glyph(R.drawable.ic_bluetooth, W.text, 14.dp)
                Spacer(GlanceModifier.width(6.dp))
                Label("$on connected", W.text, 12, medium = true, modifier = GlanceModifier.defaultWeight())
                if (on > 0) Pulse(12.dp)
            }
            Spacer(GlanceModifier.height(4.dp))
            ds.take(((size.height - 28.dp) / 30.dp).toInt().coerceAtLeast(1)).forEach { d ->
                val conn = d.connected == true
                Row(GlanceModifier.fillMaxWidth().height(30.dp).clickable(openApp(d.id)), verticalAlignment = Alignment.CenterVertically) {
                    Glyph(Kinds.icon(d.kind), if (conn) W.text else W.faint, 16.dp)
                    Spacer(GlanceModifier.width(8.dp))
                    Column(GlanceModifier.defaultWeight()) {
                        Label(d.name, if (conn) W.text else W.muted, 12, medium = conn)
                        Label(if (conn) c.st.parentName(d)?.let { "on $it" } ?: "Connected" else Format.relativeTime(d.lastConnected ?: d.lastSeen).ifBlank { "Not connected" }, size = 10)
                    }
                    d.battery?.let { b ->
                        Column(horizontalAlignment = Alignment.End) {
                            Label("${b.level}%", cp(levelColor(d)), 11, medium = true)
                            LinearProgressIndicator(b.level / 100f, GlanceModifier.width(30.dp).height(3.dp), cp(levelColor(d)), W.raised)
                        }
                    }
                }
            }
        }
    }
}

// --- 9. Find: radar + ring buttons ------------------------------------------------------------------------------

internal class FindWidget : PackWidget(sizes(110 to 48, 250 to 48), pad = 8) {
    @Composable
    override fun Body(c: PackCtx) {
        val ds = c.st.visible.filter { DeviceUi.canRun(it, Actions.RING) }
        val n = ((LocalSize.current.width - 56.dp) / 64.dp).toInt().coerceIn(1, 4)
        Row(GlanceModifier.fillMaxSize(), verticalAlignment = Alignment.CenterVertically) {
            Box(GlanceModifier.size(44.dp).clickable(openApp()), contentAlignment = Alignment.Center) {
                Radar(44.dp)
                Glyph(R.drawable.ic_locate, W.live, 16.dp)
            }
            Spacer(GlanceModifier.width(6.dp))
            if (ds.isEmpty()) Label("Nothing to ring", size = 12)
            ds.take(n).forEach { d ->
                Column(GlanceModifier.defaultWeight().fillMaxHeight().padding(2.dp).background(W.raised).cornerRadius(14.dp).clickable(act(d, Actions.RING)),
                    verticalAlignment = Alignment.CenterVertically, horizontalAlignment = Alignment.CenterHorizontally) {
                    Glyph(c.icon(d, Actions.RING, Kinds.icon(d.kind)), c.tint(d, Actions.RING), 16.dp, description = "Ring ${d.name}")
                    Label(d.name, W.text, 10)
                }
            }
        }
    }
}

// --- 10. Volume: main PC's volume gauge, − mute + ---------------------------------------------------------------

internal class VolumeWidget : PackWidget(sizes(180 to 70)) {
    @Composable
    override fun Body(c: PackCtx) {
        val d = c.mainPc?.takeIf { it.volume != null } ?: c.st.visible.firstOrNull { it.volume != null && it.online }
            ?: return Empty("No PC volume to show")
        val v = d.volume!!
        Row(GlanceModifier.fillMaxSize(), verticalAlignment = Alignment.CenterVertically) {
            Box(GlanceModifier.size(52.dp).clickable(openApp(d.id)), contentAlignment = Alignment.Center) {
                Image(ImageProvider(WidgetArt.gauge(v.level / 100f, if (v.muted) DarkTokens.offline else DarkTokens.live, px(52.dp))), null, GlanceModifier.size(52.dp))
                if (v.muted) Glyph(R.drawable.ic_mute, W.muted, 16.dp) else Label("${v.level}", W.text, 14, medium = true)
            }
            Spacer(GlanceModifier.width(8.dp))
            Column(GlanceModifier.defaultWeight().clickable(openApp(d.id))) {
                Label(d.name, W.text, 12, medium = true)
                Label(d.media?.takeIf { it.playing }?.line ?: if (v.muted) "Muted" else "Volume", size = 10)
            }
            c.DeviceBtn(d, Actions.VOLUME_DOWN, 30.dp, W.muted)
            Spacer(GlanceModifier.width(4.dp))
            c.DeviceBtn(d, Actions.MUTE, 30.dp, if (v.muted) W.warn else W.muted)
            Spacer(GlanceModifier.width(4.dp))
            c.DeviceBtn(d, Actions.VOLUME_UP, 30.dp, W.muted)
        }
    }
}
