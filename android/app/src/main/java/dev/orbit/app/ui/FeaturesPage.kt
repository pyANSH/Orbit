// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.content.Context
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.agent.AgentCallCenter
import dev.orbit.app.data.FeatureSwitches
import dev.orbit.app.find.Ringer
import dev.orbit.app.medialink.LinkService
import dev.orbit.shared.MediaLinks
import dev.orbit.app.data.SettingsData
import dev.orbit.shared.Feature
import dev.orbit.shared.FeatureGroup
import dev.orbit.shared.Features
import dev.orbit.shared.ShownFeature

// Settings → Features: the shown features (features.json "shownFeatures") under their seven groups ("featureGroups"),
// one row each (icon, name, what you get, a switch, an arrow), as the dashboard has them (lib/featuregroups.ts). A
// shown feature is one or more of this phone's switches, its parts (features.json "features"); it is on while any part
// here is on. Its switch turns on its main parts (each part through the flow it always had: a module's disclosure and
// permissions, the calendar's permission, so turning on asks only for what those parts need) and turns off all of them.
// The row opens its page (SettingsScreen): a feature of one part here opens that part's page (its switch, its line,
// every setting whose index item names it: SettingsBlocks.kt); one of several parts opens its own page with a switch
// per part, each part's settings under its switch while it's on. Off hides the part's settings, its Home blocks and
// its Quick search results; its settings are kept for when it comes back.

internal fun featuresJson(context: Context): String? =
    runCatching { context.assets.open("features.json").bufferedReader().use { it.readText() } }.getOrNull()

/** features.json's Android half, read once (an app asset). */
fun loadFeatures(context: Context): List<Feature> = Features.parse(featuresJson(context), Features.ANDROID)

/** The groups and shown features this phone has (an app asset), with this phone's words. */
fun loadFeatureGroups(context: Context): List<FeatureGroup> = Features.groups(featuresJson(context), Features.ANDROID)

/** The features that are off now, for hiding: the new switches plus the existing ones (FeatureTable). */
@Composable
fun rememberFeaturesOff(settings: SettingsData?): Set<String> {
    val newOff by FeatureSwitches.off.collectAsStateWithLifecycle()
    return remember(settings, newOff) { FeatureTable.offIds(settings, newOff) }
}

/**
 * Turns feature [id] on or off where it lives; turning on asks only what that feature always asked (a module's
 * disclosure and permissions, the calendar's permission). Remembered once by SettingsScreen, for the list and the pages.
 */
@Composable
fun rememberFeatureSetter(vm: MainViewModel): (String, Boolean) -> Unit {
    val context = LocalContext.current
    val calls = rememberModuleSetter(vm, ModuleIds.CALLS, "Calls & SMS")
    val notifications = rememberModuleSetter(vm, ModuleIds.NOTIFICATIONS, "Notifications")
    val remote = rememberModuleSetter(vm, ModuleIds.REMOTE, "Remote control")
    val calendar = rememberCalendarSetter()
    return { id, on ->
        when (id) {
            Features.CALLS -> calls(on)
            Features.NOTIFICATIONS -> notifications(on)
            Features.REMOTE -> remote(on)
            Features.CLIPBOARD -> vm.setClipboardSync(on)
            Features.CALENDAR -> calendar(on)
            Features.OTHER_NOTIFICATIONS -> vm.setShowOtherNotifications(on)
            else -> if (id in Features.NEW_ON_ANDROID) {
                FeatureSwitches.set(context, id, on)
                if (!on) stopNow(context, id)
            }
        }
    }
}

/** The words of a feature's page. */
object FeatureText {
    const val TURN_ON = "Turn it on to see its settings."
    /** A feature's page while it's off: Features is the one place with its switch. */
    const val OFF_HERE = "Off — turn on in Features"
    const val NOTHING_TO_SET = "Nothing to set here: it works by itself while it’s on."
    const val INTRO = "Turn off what you don’t use. Its settings are kept for when you turn it back on."
    /** A feature of several parts while it's off: its page has a switch per part below. */
    const val SOME_PARTS = "Turn it all on here, or only what you want below."

    /**
     * A part's name on its feature's page, when its own would repeat the feature's (the dashboard's partWords): what it
     * does instead.
     */
    private val PART_NAME = mapOf(Features.FIND to "Ring a lost device", Features.MEDIA to "Control what’s playing")

    fun partName(part: Feature, shown: ShownFeature): String = PART_NAME[part.id]?.takeIf { part.name == shown.name } ?: part.name
}

/**
 * Turns shown feature [f] on or off: on turns on its main parts that are off, off turns off every part that is on,
 * each through [set] (so a part that asks for a permission asks, as its own switch always did). True when a part
 * that leads into a setup (FeatureTable.SETUP) was turned on: its page should open.
 */
fun switchShown(f: ShownFeature, off: Set<String>, on: Boolean, set: (String, Boolean) -> Unit): Boolean {
    val parts = Features.changes(f, off, on)
    parts.forEach { set(it, on) }
    return on && parts.any { it in FeatureTable.SETUP }
}

/** The page a shown feature's row opens: its own when it has several parts here, else its one part's. */
fun pageOf(f: ShownFeature): String = if (f.several) SettingsCats.shownPage(f.id) else SettingsCats.page(f.parts.first())

/** A shown feature's icon: its first part's page icon. */
internal fun iconOf(f: ShownFeature): Int? = SettingsCats.cat(SettingsCats.page(f.parts.first()))?.icon

/**
 * The page's groups and rows: icon, name, what you get, the switch, an arrow. The switch turns the shown feature on or
 * off ([switchShown] through [set]); the rest of the row opens its page ([onOpen], a SettingsCats id). Turning on a
 * feature that leads into a setup (a disclosure, a permission) does that, then opens its page. A group shows its own
 * line only when features.json gives the phone one: the common line is written for a PC.
 */
@Composable
fun FeaturesList(groups: List<FeatureGroup>, off: Set<String>, set: (String, Boolean) -> Unit, onOpen: (String) -> Unit) {
    val c = Orbit.colors
    Column {
        Text(FeatureText.INTRO, style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(start = 4.dp, bottom = 8.dp))
        groups.forEach { g ->
            if (g.name.isNotEmpty()) SectionLabel(g.name) else Spacer(Modifier.height(8.dp))
            g.line?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(start = 4.dp, bottom = 6.dp)) }
            Panel {
                g.features.forEachIndexed { i, f ->
                    if (i > 0) Divider()
                    FeatureRow(f.name, f.line, iconOf(f), Features.isOn(f, off), onOpen = { onOpen(pageOf(f)) }) { want ->
                        if (switchShown(f, off, want, set)) onOpen(pageOf(f))
                    }
                }
            }
        }
    }
}

/** One feature in the list: the row opens its page, the switch is its own control; TalkBack names both. */
@Composable
private fun FeatureRow(name: String, line: String, icon: Int?, on: Boolean, onOpen: () -> Unit, onSwitch: (Boolean) -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().clickable(onClickLabel = "Open $name", role = Role.Button, onClick = onOpen)
            .heightIn(min = 64.dp).padding(start = 16.dp, end = 8.dp, top = 8.dp, bottom = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (icon != null) {
            Glyph(icon, if (on) c.text else c.muted, 20.dp)
            Spacer(Modifier.width(14.dp))
        }
        Column(Modifier.weight(1f)) {
            Text(name, style = MaterialTheme.typography.titleSmall, color = c.text)
            Text(line, style = MaterialTheme.typography.bodySmall, color = c.muted)
        }
        Spacer(Modifier.width(8.dp))
        NamedSwitch(on, name, onSwitch)
        Spacer(Modifier.width(4.dp))
        Glyph(R.drawable.ic_chevron_right, c.muted, 16.dp)
    }
}

/**
 * The top of a feature's page: what you get and its switch (the same switch as its row in Features). A feature whose
 * switch was a setting before (Calls & SMS, Notifications, Calendar…) is that setting: its search result lands here.
 */
@Composable
fun FeatureTop(
    id: String, page: SettingsCat, line: String?, on: Boolean, title: String = page.label, switch: Boolean = true,
    onSwitch: (Boolean) -> Unit,
) {
    val master = FeatureTable.row(id)?.master?.let { m -> SettingsCats.ITEMS.firstOrNull { it.id == m }?.target }
    Panel {
        Box(if (master != null) settingHighlight(master) else Modifier) {
            // [switch] = false: a feature's own page, whose on/off is its row in Features (the one master switch).
            if (switch) SettingRow(title, line, { onSwitch(!on) }, icon = page.icon) { OrbitSwitch(on, onSwitch) }
            else SettingRow(title, line, icon = page.icon) { FeatureState(on) }
        }
    }
}

/** How a feature stands on its own page: On or Off (Features turns it on or off). */
@Composable
fun FeatureState(on: Boolean) {
    val c = Orbit.colors
    Tag(if (on) "On" else "Off", if (on) c.live else c.muted)
}

/** A feature page while its feature is off: says where to turn it on, with the way there. */
@Composable
fun FeatureOffNote(onFeatures: () -> Unit) {
    Row(Modifier.fillMaxWidth().padding(top = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.weight(1f)) { FeatureNote(FeatureText.OFF_HERE) }
        TextBtn("Features", onFeatures)
    }
}

/** The one quiet line of a feature's page: off ("Turn it on…") or nothing to set. */
@Composable
fun FeatureNote(text: String) {
    Text(text, style = MaterialTheme.typography.bodyMedium, color = Orbit.colors.muted, modifier = Modifier.padding(start = 4.dp, top = 12.dp))
}

/** What a feature turned off stops at once (the rest stops at its next check: a watcher, a message, a receiver). */
private fun stopNow(context: Context, id: String) {
    val links = when (id) {
        Features.PHONE_MIC -> listOf(MediaLinks.MIC, MediaLinks.CAMERA)
        Features.MEDIA -> listOf(MediaLinks.LISTEN, MediaLinks.SPEAKERS)
        else -> emptyList()
    }
    links.forEach { k -> runCatching { LinkService.live[k]?.stopLink(tellPc = true) } }
    when (id) {
        Features.FIND -> runCatching { Ringer.stop(context) }
        Features.AGENTS -> runCatching { AgentCallCenter.silence(context) }
    }
}
