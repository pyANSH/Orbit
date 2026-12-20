// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.home

import android.appwidget.AppWidgetProviderInfo
import android.content.Context
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.graphics.drawable.toBitmap
import dev.orbit.launcher.ui.Gap
import dev.orbit.launcher.ui.IconButton48
import dev.orbit.launcher.ui.SectionLabel
import dev.orbit.launcher.ui.pressable
import dev.orbit.shared.R
import dev.orbit.ui.Orbit
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** One widget an app offers, ready to list: its app, its name, its size in cells and a picture of it. */
private class Offer(val info: AppWidgetProviderInfo, val app: String, val name: String, val size: String, val picture: ImageBitmap?)

/** Every widget the phone's apps offer, by app; a tap adds it to the glance page. */
@Composable
fun WidgetPicker(host: WidgetHost, onPick: (AppWidgetProviderInfo) -> Unit, onBack: () -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    val offers by produceState<List<Offer>?>(null) { value = withContext(Dispatchers.IO) { load(context, host) } }
    Box(Modifier.fillMaxSize().background(c.bg).windowInsetsPadding(WindowInsets.safeDrawing), contentAlignment = Alignment.TopCenter) {
        Column(Modifier.widthIn(max = 640.dp).fillMaxSize()) {
            Row(Modifier.fillMaxWidth().padding(start = 6.dp, top = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                IconButton48(R.drawable.ic_chevron_left, "Back", onBack, tint = c.text, size = 22.dp)
                Text("Add a widget", style = MaterialTheme.typography.titleLarge, color = c.text, modifier = Modifier.semantics { heading() })
            }
            val list = offers
            when {
                list == null -> Text("Looking for widgets…", style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.padding(20.dp))
                list.isEmpty() -> Text("No app on this phone offers a widget.", style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.padding(20.dp))
                else -> LazyColumn(Modifier.fillMaxSize()) {
                    var last: String? = null
                    list.forEach { o ->
                        if (o.app != last) {
                            last = o.app
                            item(key = "app:" + o.app) { SectionLabel(o.app, Modifier.padding(start = 20.dp, end = 20.dp, top = 18.dp, bottom = 6.dp).semantics { heading() }) }
                        }
                        item(key = o.info.provider.flattenToString() + "/" + o.info.profile.hashCode()) { OfferRow(o) { onPick(o.info) } }
                    }
                    item { Gap(h = 40.dp) }
                }
            }
        }
    }
}

@Composable
private fun OfferRow(o: Offer, onTap: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().defaultMinSize(minHeight = 72.dp).pressable(onClick = onTap).padding(horizontal = 20.dp, vertical = 8.dp)
            .semantics(mergeDescendants = true) { role = Role.Button; contentDescription = "Add ${o.name} from ${o.app}, ${o.size}" },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(96.dp, 64.dp).clip(RoundedCornerShape(12.dp)).background(c.raised), contentAlignment = Alignment.Center) {
            if (o.picture != null) Image(o.picture, null, Modifier.fillMaxSize().padding(4.dp), contentScale = ContentScale.Fit)
        }
        Gap(w = 16.dp)
        Column(Modifier.weight(1f)) {
            Text(o.name, style = MaterialTheme.typography.titleMedium, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
            Text(o.size, style = MaterialTheme.typography.bodySmall, color = c.muted)
        }
    }
}

private fun load(context: Context, host: WidgetHost): List<Offer> {
    val pm = context.packageManager
    val density = context.resources.displayMetrics.densityDpi
    val dp = context.resources.displayMetrics.density
    val apps = HashMap<String, String>()
    return host.providers().mapNotNull { info ->
        runCatching {
            val pkg = info.provider.packageName
            val app = apps.getOrPut(pkg) { runCatching { pm.getApplicationLabel(pm.getApplicationInfo(pkg, 0)).toString() }.getOrDefault(pkg) }
            val name = runCatching { info.loadLabel(pm) }.getOrNull().orEmpty().ifBlank { app }
            val cols = if (android.os.Build.VERSION.SDK_INT >= 31 && info.targetCellWidth > 0) info.targetCellWidth else cells(info.minWidth / dp)
            val rows = if (android.os.Build.VERSION.SDK_INT >= 31 && info.targetCellHeight > 0) info.targetCellHeight else cells(info.minHeight / dp)
            val drawable = runCatching { info.loadPreviewImage(context, density) }.getOrNull() ?: runCatching { info.loadIcon(context, density) }.getOrNull()
            val bitmap = drawable?.let { d ->
                val w = d.intrinsicWidth.takeIf { it > 0 } ?: 192
                val h = d.intrinsicHeight.takeIf { it > 0 } ?: 128
                val scale = minOf(1f, 288f / w, 192f / h)
                runCatching { d.toBitmap((w * scale).toInt().coerceAtLeast(1), (h * scale).toInt().coerceAtLeast(1)).asImageBitmap() }.getOrNull()
            }
            Offer(info, app, name, "$cols × $rows", bitmap)
        }.getOrNull()
    }.sortedWith(compareBy({ it.app.lowercase() }, { it.name.lowercase() }))
}

/** Launcher cells for a size in dp, the way Android's guidelines count them (70 dp × n − 30). */
private fun cells(sizeDp: Float): Int = ((sizeDp + 30f) / 70f).toInt().coerceIn(1, 6)
