// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.content.Context
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import dev.orbit.shared.Release
import dev.orbit.shared.Releases

// The full changelog (Settings → About → All release notes), from the same releases.json the PC dashboard shows
// (agent/web/ui/src/lib/shared, bundled as an asset by app/build.gradle.kts; parsed in :shared Releases). The
// slideshow (ui/Tour.kt GuideDialog) shows the newest ones as "New in X" slides.

fun loadReleases(context: Context): List<Release> =
    runCatching { context.assets.open("releases.json").bufferedReader().use { it.readText() } }
        .map { Releases.parse(it) }.getOrDefault(emptyList())

/** The running app's version name ("" when unreadable). */
@Suppress("DEPRECATION")
internal fun appVersion(context: Context): String =
    runCatching { context.packageManager.getPackageInfo(context.packageName, 0).versionName }.getOrNull().orEmpty()

@Composable
fun WhatsNewSheet(current: String, onDismiss: () -> Unit) {
    val context = LocalContext.current
    val list = remember(current) { Releases.upTo(loadReleases(context), current) }
    val c = Orbit.colors
    OrbitSheet(onDismiss, toast = null) {
        LazyColumn(Modifier.fillMaxWidth().padding(horizontal = 20.dp)) {
            item(key = "head") {
                Column(Modifier.padding(top = 4.dp, bottom = 12.dp)) {
                    Text("All release notes", style = MaterialTheme.typography.titleLarge, color = c.text)
                    Text("Orbithread $current", style = MaterialTheme.typography.bodySmall, color = c.muted)
                }
            }
            if (list.isEmpty()) item(key = "none") {
                Text("No release notes in this build.", style = MaterialTheme.typography.bodyMedium, color = c.muted)
            }
            list.forEachIndexed { i, r ->
                item(key = r.v) {
                    Column(Modifier.padding(vertical = 10.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(r.title, style = MaterialTheme.typography.titleMedium, color = c.text, modifier = Modifier.weight(1f))
                            Tag(r.v, if (i == 0) c.accent else c.muted)
                        }
                        Spacer(Modifier.height(8.dp))
                        Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            r.items.forEach { n ->
                                Row(verticalAlignment = Alignment.CenterVertically) {
                                    Glyph(tourIcon(n.icon), if (i == 0) c.accent else c.muted, 18.dp)
                                    Spacer(Modifier.width(12.dp))
                                    Text(n.text, style = MaterialTheme.typography.bodyMedium, color = c.text)
                                }
                            }
                        }
                    }
                    if (i < list.lastIndex) Divider()
                }
            }
            item(key = "end") { Spacer(Modifier.navigationBarsPadding().height(16.dp)) }
        }
    }
}
