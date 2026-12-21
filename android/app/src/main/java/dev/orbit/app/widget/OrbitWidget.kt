// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.widget

import android.content.Context
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.DpSize
import androidx.compose.ui.unit.dp
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.booleanPreferencesKey
import androidx.datastore.preferences.core.longPreferencesKey
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.glance.GlanceId
import androidx.glance.GlanceModifier
import androidx.glance.Image
import androidx.glance.ImageProvider
import androidx.glance.LocalContext
import androidx.glance.LocalSize
import androidx.glance.action.ActionParameters
import androidx.glance.action.actionParametersOf
import androidx.glance.action.clickable
import androidx.glance.appwidget.GlanceAppWidget
import androidx.glance.appwidget.GlanceAppWidgetReceiver
import androidx.glance.appwidget.SizeMode
import androidx.glance.appwidget.action.ActionCallback
import androidx.glance.appwidget.action.actionRunCallback
import androidx.glance.appwidget.cornerRadius
import androidx.glance.appwidget.lazy.LazyColumn
import androidx.glance.appwidget.lazy.items
import androidx.glance.appwidget.provideContent
import androidx.glance.appwidget.state.updateAppWidgetState
import androidx.glance.background
import androidx.glance.currentState
import androidx.glance.layout.Alignment
import androidx.glance.layout.Box
import androidx.glance.layout.Column
import androidx.glance.layout.Row
import androidx.glance.layout.Spacer
import androidx.glance.layout.fillMaxSize
import androidx.glance.layout.fillMaxWidth
import androidx.glance.layout.height
import androidx.glance.layout.padding
import androidx.glance.layout.size
import androidx.glance.layout.width
import androidx.glance.state.PreferencesGlanceStateDefinition
import androidx.glance.text.Text
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.data.OrbitState
import dev.orbit.app.sync.SyncWorker
import dev.orbit.app.ui.DeviceUi
import dev.orbit.app.ui.ringModel
import dev.orbit.shared.Device
import dev.orbit.shared.Format
import dev.orbit.shared.Kinds

/**
 * The one Orbit widget (REDESIGN 3): resizable. Short = one device's ring + its primary action (the first widget
 * device); tall = header + every widget device as a ring row with its primary action. Reads the cached state only
 * (no network while drawing).
 */
class OrbitWidget : GlanceAppWidget() {
    override val sizeMode = SizeMode.Responsive(setOf(TINY, SHORT, TALL))
    override val stateDefinition = PreferencesGlanceStateDefinition

    override suspend fun provideGlance(context: Context, id: GlanceId) {
        val settings = OrbitSettings.get(context)
        val initialIds = settings.snapshot().widgetDeviceIds
        provideContent {
            val prefs = currentState<Preferences>() // read first: every update() then recomposes this scope
            val ids by settings.widgetDeviceIds.collectAsState(initialIds)
            val st = OrbitRepository.cachedState(context)
            if (dev.orbit.shared.OrbitOff.off) OrbitOffWidget() // Turn Orbit off: says so instead of acting
            else Content(st, st.widgetDevices(ids), Feedback.from(prefs, now()))
        }
    }

    companion object {
        internal val REFRESHING_AT = longPreferencesKey("refreshing_at")
        internal val BUSY = stringPreferencesKey("busy")
        internal val BUSY_AT = longPreferencesKey("busy_at")
        internal val RESULT = stringPreferencesKey("result")
        internal val RESULT_OK = booleanPreferencesKey("result_ok")
        internal val RESULT_AT = longPreferencesKey("result_at")
        internal const val FEEDBACK_MS = 2_000L
        internal const val BUSY_MS = 30_000L
        internal const val REFRESH_MS = 30_000L
    }
}

private val TINY = DpSize(110.dp, 48.dp)
private val SHORT = DpSize(200.dp, 48.dp)
private val TALL = DpSize(200.dp, 150.dp)

/** Per-instance transient state: the device whose action runs, then ✓ / ✕ for a moment. */
internal data class Feedback(val busy: String?, val result: String?, val ok: Boolean, val refreshing: Boolean) {
    companion object {
        fun from(p: Preferences, now: Long) = Feedback(
            busy = p[OrbitWidget.BUSY]?.takeIf { now - (p[OrbitWidget.BUSY_AT] ?: 0) < OrbitWidget.BUSY_MS },
            result = p[OrbitWidget.RESULT]?.takeIf { now - (p[OrbitWidget.RESULT_AT] ?: 0) < OrbitWidget.FEEDBACK_MS },
            ok = p[OrbitWidget.RESULT_OK] ?: false,
            refreshing = now - (p[OrbitWidget.REFRESHING_AT] ?: 0L) < OrbitWidget.REFRESH_MS,
        )
    }
}

@Composable
private fun Content(st: OrbitState, rows: List<Device>, fb: Feedback) {
    val size = LocalSize.current
    val tall = size.height >= TALL.height && size.width >= TALL.width
    Column(GlanceModifier.fillMaxSize().widgetBackground().padding(10.dp), verticalAlignment = Alignment.CenterVertically) {
        when {
            rows.isEmpty() -> Empty(st)
            tall -> {
                Header(st, fb.refreshing)
                Spacer(GlanceModifier.height(6.dp))
                LazyColumn(GlanceModifier.fillMaxSize()) {
                    items(rows, itemId = { it.id.hashCode().toLong() }) { d -> DeviceRow(st, d, fb, ring = 36.dp, compact = false) }
                }
            }
            else -> DeviceRow(st, rows.first(), fb, ring = 44.dp, compact = size.width < SHORT.width)
        }
    }
}

@Composable
private fun Header(st: OrbitState, refreshing: Boolean) {
    Row(GlanceModifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Row(GlanceModifier.defaultWeight().clickable(openApp()), verticalAlignment = Alignment.CenterVertically) {
            Text("Orbithread", style = W.style(W.text, 14, medium = true), maxLines = 1)
            Spacer(GlanceModifier.width(8.dp))
            Text(if (refreshing) "Syncing…" else "${st.onlineCount} / ${st.totalCount}", style = W.style(W.muted, 12), maxLines = 1)
        }
        Box(GlanceModifier.size(32.dp).clickable(actionRunCallback<RefreshCallback>()), contentAlignment = Alignment.Center) {
            Glyph(R.drawable.ic_refresh, if (refreshing) W.faint else W.muted, 16.dp, description = "Refresh")
        }
    }
}

@Composable
internal fun RingImage(d: Device, size: Dp) {
    val context = LocalContext.current
    val px = (size.value * context.resources.displayMetrics.density).toInt().coerceIn(48, 160)
    val m = ringModel(d)
    Box(GlanceModifier.size(size), contentAlignment = Alignment.Center) {
        Image(ImageProvider(WidgetRing.bitmap(m, px)), contentDescription = null, modifier = GlanceModifier.size(size))
        Glyph(Kinds.icon(d.kind), if (m.online) W.text else W.faint, size * 0.36f)
    }
}

/** Ring · name + meta · primary action button. [compact]: ring + button only. */
@Composable
private fun DeviceRow(st: OrbitState, d: Device, fb: Feedback, ring: Dp, compact: Boolean) {
    val primary = DeviceUi.primaryAction(d)
    val online = ringModel(d).online
    Row(GlanceModifier.fillMaxWidth().padding(vertical = 3.dp), verticalAlignment = Alignment.CenterVertically) {
        Row(GlanceModifier.defaultWeight().clickable(openApp(d.id)), verticalAlignment = Alignment.CenterVertically) {
            RingImage(d, ring)
            if (!compact) {
                Spacer(GlanceModifier.width(10.dp))
                Column(GlanceModifier.defaultWeight()) {
                    Text(d.name, style = W.style(if (online) W.text else W.muted, 13, medium = true), maxLines = 1)
                    val meta = listOf(Format.batteryLabel(d), if (online) "" else "Offline").filter { it.isNotBlank() }.joinToString(" · ")
                        .ifEmpty { if (d.isAccessory) st.parentName(d).orEmpty() else Format.networkLabel(d.network?.type) }
                    Text(meta, style = W.style(if (d.battery != null && online) W.level(d.battery) else W.muted, 11), maxLines = 1)
                }
            }
        }
        if (primary != null) {
            Spacer(GlanceModifier.width(6.dp))
            val busy = fb.busy == d.id
            val result = fb.result == d.id
            val icon = when {
                busy -> R.drawable.ic_refresh
                result -> if (fb.ok) R.drawable.ic_check else R.drawable.ic_close
                else -> DeviceUi.icon(d, primary)
            }
            val tint = when {
                busy -> W.muted
                result -> if (fb.ok) W.ok else W.bad
                else -> W.text
            }
            Box(
                GlanceModifier.size(40.dp).background(W.raised).cornerRadius(20.dp)
                    .clickable(actionRunCallback<PrimaryCallback>(actionParametersOf(DeviceParam to d.id, ActionParam to primary))),
                contentAlignment = Alignment.Center,
            ) { Glyph(icon, tint, 18.dp, description = "${DeviceUi.label(d, primary)} ${d.name}") }
        }
    }
}

/** Every Orbit widget while Orbit is off: one line; a tap opens Orbit (Home has Turn on). */
@Composable
internal fun OrbitOffWidget() {
    Box(GlanceModifier.fillMaxSize().widgetBackground().padding(10.dp).clickable(openApp()), contentAlignment = Alignment.CenterStart) {
        Text(dev.orbit.shared.OrbitOff.MESSAGE, style = W.style(W.muted, 12), maxLines = 2)
    }
}

@Composable
private fun Empty(st: OrbitState) {
    Box(GlanceModifier.fillMaxSize().clickable(openApp()), contentAlignment = Alignment.CenterStart) {
        Text(if (st.devices.isEmpty()) "Open Orbithread to pair with your PC" else "No devices to show", style = W.style(W.muted, 12))
    }
}

internal val ActionParam = ActionParameters.Key<String>("action")

/** The primary button (and every pack widget button): runs the action through the repository with ✓ / ✕ feedback. */
class PrimaryCallback : ActionCallback {
    override suspend fun onAction(context: Context, glanceId: GlanceId, parameters: ActionParameters) {
        val deviceId = parameters[DeviceParam] ?: return
        val action = parameters[ActionParam] ?: return
        runFromWidget(context, glanceId, deviceId, action, parameters[KeyParam] ?: deviceId)
    }
}

/** Refresh icon: marks the widget "Syncing…", runs a manual refresh (it updates every widget), clears the mark. */
class RefreshCallback : ActionCallback {
    override suspend fun onAction(context: Context, glanceId: GlanceId, parameters: ActionParameters) {
        val widget = Widgets.of(context, glanceId)
        updateAppWidgetState(context, glanceId) { it[OrbitWidget.REFRESHING_AT] = now() }
        widget.update(context, glanceId)
        OrbitRepository.get(context).refresh(manual = true)
        updateAppWidgetState(context, glanceId) { it.remove(OrbitWidget.REFRESHING_AT) }
        widget.update(context, glanceId)
    }
}

/** The widget's receiver (manifest: "Orbit"). */
class StatusWidgetReceiver : GlanceAppWidgetReceiver() {
    override val glanceAppWidget: GlanceAppWidget = OrbitWidget()

    override fun onEnabled(context: Context) {
        super.onEnabled(context)
        SyncWorker.refreshNow(context) // first widget placed: fill it with fresh data
    }
}
