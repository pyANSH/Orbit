// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.background
import dev.orbit.launcher.home.Glance
import dev.orbit.launcher.home.GlanceTap
import dev.orbit.launcher.home.OrbitLink
import dev.orbit.launcher.settings.DeckSection
import dev.orbit.launcher.ui.Gap
import dev.orbit.launcher.ui.fadeEdges
import dev.orbit.launcher.ui.Glyph
import dev.orbit.launcher.ui.IconButton48
import dev.orbit.launcher.ui.PrimaryButton
import dev.orbit.launcher.ui.SectionLabel
import dev.orbit.shared.Deck
import dev.orbit.shared.DeckAction
import dev.orbit.shared.DeckSnapshot
import dev.orbit.shared.R
import dev.orbit.ui.Orbit
import kotlinx.coroutines.launch

/** Whether [section] has anything to draw: a section with nothing collapses, heading and all. */
fun hasContent(section: DeckSection, s: DeckSnapshot): Boolean = when (section) {
    DeckSection.Agents -> s.agentsWaiting > 0
    DeckSection.Shortcuts -> s.shortcuts.isNotEmpty()
    DeckSection.Playing -> s.media.isNotEmpty() || s.volumes.isNotEmpty()
    DeckSection.Home -> s.home != null
}

/**
 * The deck: Orbit's controls as sections, laid out for the window they are in ([DeckLayout]). One column on a phone
 * held upright; real columns, each scrolling by itself, on its side or on a tablet. When Orbit can't be asked, or has
 * nothing to control, the page is one sentence and one button.
 */
@Composable
fun DeckPage(state: DeckState, sections: List<DeckSection>, client: DeckClient, onSettings: () -> Unit, modifier: Modifier = Modifier) {
    val c = Orbit.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val s = state.snapshot
    BoxWithConstraints(modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing)) {
        val layout = DeckLayout.of(maxWidth.value.toInt(), maxHeight.value.toInt())
        if (state.link != OrbitLink.Ready || s == null || !s.ok) {
            val line = Glance.line(state.link, s?.copy(agentsWaiting = 0))
            val retry = state.link == OrbitLink.Ready && s?.state == Deck.UNREACHABLE
            Notice(
                text = line.text, button = if (retry) "Try again" else line.button,
                onClick = {
                    when {
                        retry -> scope.launch { client.run(DeckAction(type = Deck.REFRESH)) }
                        line.tap == GlanceTap.GetOrbit -> client.getOrbit(context)
                        else -> client.openOrbit(context)
                    }
                },
            )
            IconButton48(R.drawable.ic_settings, "Launcher settings", onSettings, Modifier.align(Alignment.TopEnd).padding(end = (layout.paddingDp - 14).dp), tint = c.faint)
            return@BoxWithConstraints
        }
        val shown = sections.filter { hasContent(it, s) }
        Column(Modifier.fillMaxSize()) {
            // One quiet line on top: who is online. It is the page's heading and the way into settings.
            Row(Modifier.fillMaxWidth().padding(start = layout.paddingDp.dp, end = (layout.paddingDp - 14).dp), verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.size(8.dp).clip(CircleShape).background(if (s.devices.names.isNotEmpty()) c.live else c.offline))
                Gap(w = 10.dp)
                Text(Glance.line(OrbitLink.Ready, s.copy(agentsWaiting = 0, media = emptyList())).text, style = MaterialTheme.typography.labelLarge,
                    color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f).semantics { heading() })
                IconButton48(R.drawable.ic_orbit, "Open Orbithread", { client.openOrbit(context) }, tint = c.faint)
                IconButton48(R.drawable.ic_settings, "Launcher settings", onSettings, tint = c.faint)
            }
            if (shown.isEmpty()) {
                Notice("Nothing to control right now.", null, {})
                return@Column
            }
            Row(Modifier.fillMaxSize().padding(horizontal = layout.paddingDp.dp), horizontalArrangement = Arrangement.spacedBy(layout.paddingDp.dp)) {
                DeckLayout.split(shown, layout.panes).forEach { pane ->
                    Column(
                        Modifier.weight(1f).fillMaxHeight().fadeEdges().verticalScroll(rememberScrollState()).padding(PaddingValues(top = 12.dp, bottom = 40.dp)),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        pane.forEachIndexed { i, section ->
                            if (i > 0) Spacer(Modifier.height(10.dp))
                            SectionLabel(section.label, Modifier.padding(start = 4.dp).semantics { heading() })
                            when (section) {
                                DeckSection.Agents -> AgentCards(s, client)
                                DeckSection.Shortcuts -> ShortcutGrid(s.shortcuts, layout.tiles, layout.gapDp, client)
                                DeckSection.Playing -> NowPlaying(s.media, s.volumes, client)
                                DeckSection.Home -> s.home?.let { HomeControls(it, client) }
                            }
                        }
                    }
                }
            }
        }
    }
}

/** A page that has one thing to say: the sentence, and at most one button. */
@Composable
fun Notice(text: String, button: String?, onClick: () -> Unit) {
    val c = Orbit.colors
    Box(Modifier.fillMaxSize().padding(32.dp), contentAlignment = Alignment.Center) {
        if (text.isBlank()) return@Box
        Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.widthIn(max = 420.dp)) {
            Glyph(R.drawable.ic_orbit, c.faint, 28.dp)
            Gap(h = 20.dp)
            Text(text, style = MaterialTheme.typography.headlineSmall, color = c.text, textAlign = TextAlign.Center)
            if (button != null) {
                Gap(h = 24.dp)
                PrimaryButton(button, onClick)
            }
        }
    }
}
