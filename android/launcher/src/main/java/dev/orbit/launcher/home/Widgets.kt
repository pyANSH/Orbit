// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.home

import android.appwidget.AppWidgetHost
import android.appwidget.AppWidgetHostView
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProviderInfo
import android.content.Context
import android.os.Build
import android.os.Bundle

/**
 * A widget on the glance page: Android's [id] for it (from [WidgetHost]) and the height it is shown at, in dp. Its
 * width is the page's.
 */
data class WidgetSlot(val id: Int, val height: Int)

/** [WidgetSlot]s to one stored string and back: `id height` per line. Never throws. */
object WidgetCodec {
    const val MAX = 24
    const val MIN_HEIGHT = 64
    const val MAX_HEIGHT = 640
    const val STEP = 48

    fun decode(raw: String?): List<WidgetSlot> = raw.orEmpty().lineSequence().mapNotNull { line ->
        val p = line.trim().split(' ')
        val id = p.getOrNull(0)?.toIntOrNull()?.takeIf { it > 0 } ?: return@mapNotNull null
        val h = p.getOrNull(1)?.toIntOrNull()?.coerceIn(MIN_HEIGHT, MAX_HEIGHT) ?: DEFAULT_HEIGHT
        WidgetSlot(id, h)
    }.distinctBy { it.id }.take(MAX).toList()

    fun encode(list: List<WidgetSlot>): String = list.distinctBy { it.id }.take(MAX).joinToString("\n") { "${it.id} ${it.height}" }

    /** The height to start a new widget at: what it asks for, kept in range. [minHeightDp] is its minimum height in dp. */
    fun startHeight(minHeightDp: Int): Int = (if (minHeightDp <= 0) DEFAULT_HEIGHT else minHeightDp + 16).coerceIn(MIN_HEIGHT * 2, MAX_HEIGHT / 2 + 80)

    const val DEFAULT_HEIGHT = 180
}

/**
 * The launcher's widget host: Android draws the widgets other apps offer into views this hands out. It listens for
 * their updates only while the launcher is on screen ([start] / [stop]). Ids are allocated here and freed when a
 * widget is removed, or when one is left over (an add that was cancelled, settings cleared).
 */
class WidgetHost private constructor(private val app: Context) {
    val manager: AppWidgetManager = AppWidgetManager.getInstance(app)
    val host = AppWidgetHost(app, HOST_ID)

    fun start() { runCatching { host.startListening() } }
    fun stop() { runCatching { host.stopListening() } }

    fun allocate(): Int = host.allocateAppWidgetId()
    fun delete(id: Int) { runCatching { host.deleteAppWidgetId(id) } }
    fun info(id: Int): AppWidgetProviderInfo? = runCatching { manager.getAppWidgetInfo(id) }.getOrNull()

    /** Every widget the apps of this phone offer, in every profile the launcher sees. */
    fun providers(): List<AppWidgetProviderInfo> = runCatching {
        val users = app.getSystemService(android.os.UserManager::class.java)?.userProfiles.orEmpty()
        if (users.isEmpty()) manager.installedProviders else users.flatMap { runCatching { manager.getInstalledProvidersForProfile(it) }.getOrDefault(emptyList()) }
    }.getOrDefault(emptyList())

    /** Frees ids the host holds that no slot shows. */
    fun forgetAllBut(keep: Set<Int>) {
        runCatching { host.appWidgetIds.filter { it !in keep }.forEach { delete(it) } }
    }

    fun view(context: Context, id: Int, info: AppWidgetProviderInfo): AppWidgetHostView = host.createView(context, id, info)

    /** Tells the widget the size it is drawn at, so it lays itself out for it. */
    fun sized(view: AppWidgetHostView, widthDp: Int, heightDp: Int) {
        runCatching {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                view.updateAppWidgetSize(Bundle(), listOf(android.util.SizeF(widthDp.toFloat(), heightDp.toFloat())))
            } else {
                @Suppress("DEPRECATION")
                view.updateAppWidgetSize(null, widthDp, heightDp, widthDp, heightDp)
            }
        }
    }

    /** Whether the widget wants its setup screen before it is shown (not when the setup is optional). */
    fun needsConfigure(info: AppWidgetProviderInfo): Boolean {
        if (info.configure == null) return false
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P &&
            info.widgetFeatures and AppWidgetProviderInfo.WIDGET_FEATURE_CONFIGURATION_OPTIONAL != 0) return false
        return true
    }

    companion object {
        const val HOST_ID = 0x0B17
        @Volatile private var instance: WidgetHost? = null
        fun get(context: Context): WidgetHost = instance ?: synchronized(this) {
            instance ?: WidgetHost(context.applicationContext).also { instance = it }
        }
    }
}
