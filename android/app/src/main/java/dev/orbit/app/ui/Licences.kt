// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.content.Context
import android.content.Intent
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.material3.Text
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri
import dev.orbit.app.R

// Settings → About → Open-source licences: Orbit's own licence (GPL-3.0-or-later), a link to its source, and the
// third-party notices. The texts are the repo's THIRD_PARTY_NOTICES.md, docs/DEPENDENCY_LICENSES.md (the Android
// libraries) and LICENSE, copied into the assets (licences/) by app/build.gradle.kts at build time.

internal const val SOURCE_URL = "https://github.com/pyANSH/Orbit"

/** Settings → About → Privacy: the privacy page (PRIVACY.md in the repository), opened in the browser. */
internal const val PRIVACY_URL = "https://github.com/pyANSH/Orbit/blob/main/PRIVACY.md"

internal fun openPrivacy(context: Context) = openWeb(context, PRIVACY_URL)

/** Opens a web page in the browser (Settings → About's links). */
internal fun openWeb(context: Context, url: String) {
    runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, url.toUri())) }
}

private val LICENCE_TEXTS = listOf(
    "Notices" to "licences/THIRD_PARTY_NOTICES.md",
    "Android libraries" to "licences/DEPENDENCY_LICENSES.md",
    "GPL" to "licences/LICENSE",
)

/** A bundled licence text split into paragraphs, so the long files scroll lazily ("" when missing). */
private fun licenceParagraphs(context: Context, asset: String): List<String> =
    runCatching { context.assets.open(asset).bufferedReader().use { it.readText() } }.getOrDefault("")
        .replace("\r\n", "\n").split(Regex("\n{2,}")).filter { it.isNotBlank() }

@Composable
fun LicencesSheet(onDismiss: () -> Unit) {
    val context = LocalContext.current
    val c = Orbit.colors
    var shown by rememberSaveable { mutableIntStateOf(0) }
    val paragraphs = remember(shown) { licenceParagraphs(context, LICENCE_TEXTS[shown].second) }
    OrbitSheet(onDismiss, toast = null) {
        LazyColumn(Modifier.fillMaxWidth().padding(horizontal = 20.dp)) {
            item(key = "head") {
                Column(Modifier.padding(top = 4.dp, bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Text("Open-source licences", style = MaterialTheme.typography.titleLarge, color = c.text)
                    Text(
                        "Copyright © Ayan Shrivastava (@pyANSH) and the Orbithread contributors. Orbithread is free software under the GNU General Public License, " +
                            "version 3 or later, and comes with no warranty. " +
                            "It uses the open-source components listed here, under their own licences.",
                        style = MaterialTheme.typography.bodyMedium, color = c.muted,
                    )
                    TextChip("Source code", icon = R.drawable.ic_external) {
                        runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, SOURCE_URL.toUri())) }
                    }
                    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        LICENCE_TEXTS.forEachIndexed { i, (label, _) -> TextChip(label, selected = i == shown) { shown = i } }
                    }
                }
            }
            if (paragraphs.isEmpty()) item(key = "none") {
                Text("This text isn't in this build. It's in the source code.", style = MaterialTheme.typography.bodyMedium, color = c.muted)
            }
            itemsIndexed(paragraphs, key = { i, _ -> "$shown:$i" }) { _, p ->
                Text(
                    p, style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace), color = c.text,
                    modifier = Modifier.padding(vertical = 6.dp),
                )
            }
            item(key = "end") { Spacer(Modifier.navigationBarsPadding().height(16.dp)) }
        }
    }
}
