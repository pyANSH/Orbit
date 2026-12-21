// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.shared.FeatureGroup
import dev.orbit.shared.Features
import dev.orbit.shared.ShownFeature
import kotlinx.coroutines.delay

// Set up Orbit (Home, after first run): a card at the top of Home that steps through every shown feature this phone has,
// in the Features page's group order, one at a time: turn it on (or set it up, when turning on asks for a permission),
// keep it, or say no. Later hides it until the count chip ("10 of 14 features on") is tapped; Done, after the last
// feature, closes it for good. Not a dialog: Home stays usable under it. Its switches are the Features page's.

/** The pure part of Set up Orbit: the steps, the count and where to go next. SetupStepsTest covers it. */
object SetupSteps {
    /** What a step's main button does: turn the feature on, set it up (a permission or disclosure first), or keep it on. */
    enum class Act { TURN_ON, SET_UP, KEEP }

    /** Every shown feature this phone has, in group order, once each. */
    fun steps(groups: List<FeatureGroup>): List<ShownFeature> = groups.flatMap { it.features }.distinctBy { it.id }

    /** (on, total) over [steps]; a shown feature is on while any of its parts here is on ([off]: the parts that are off). */
    fun count(steps: List<ShownFeature>, off: Set<String>): Pair<Int, Int> = steps.count { Features.isOn(it, off) } to steps.size

    fun countLabel(on: Int, total: Int): String = "$on of $total features on"

    /** "3 of 14": [index] is 0-based. */
    fun progress(index: Int, total: Int): String = "${index + 1} of $total"

    fun act(f: ShownFeature, off: Set<String>): Act = when {
        Features.isOn(f, off) -> Act.KEEP
        f.main.any { it in FeatureTable.SETUP } -> Act.SET_UP
        else -> Act.TURN_ON
    }

    /** The first step not decided yet, or null when every one is. */
    fun firstUndecided(steps: List<ShownFeature>, decided: Set<String>): Int? =
        steps.indexOfFirst { it.id !in decided }.takeIf { it >= 0 }

    /** After step [from]: the next one not decided yet, else the first one not decided, else null (finish). */
    fun next(steps: List<ShownFeature>, decided: Set<String>, from: Int): Int? =
        (from + 1 until steps.size).firstOrNull { steps[it].id !in decided } ?: firstUndecided(steps, decided)

    /** Whether the bar shows by itself when Home opens: not finished, not put off with Later, something to set up. */
    fun showsByItself(done: Boolean, later: Boolean, steps: List<ShownFeature>): Boolean = !done && !later && steps.isNotEmpty()

    /** Where the count chip leads: the step to reopen the bar at, or null for the Features page (every step decided). */
    fun chipTarget(steps: List<ShownFeature>, decided: Set<String>): Int? = firstUndecided(steps, decided)

    const val FOOTER = "Orbithread has no cloud. Your information stays on your devices and travels only between them — " +
        "Orbithread doesn’t send it anywhere or store it anywhere else."

    /** UiPrefs keys. */
    const val KEY_DONE = "setup_bar_done"
    const val KEY_LATER = "setup_bar_later"
    const val KEY_DECIDED = "setup_bar_decided"
}

/** Set up Orbit's state on Home: what was decided (kept in UiPrefs), whether it shows, the step it is on. */
@Stable
class SetupBarState(private val prefs: UiPrefs, steps: List<ShownFeature>) {
    var decided by mutableStateOf(prefs.ids(SetupSteps.KEY_DECIDED))
        private set
    var shown by mutableStateOf(SetupSteps.showsByItself(prefs.flag(SetupSteps.KEY_DONE), prefs.flag(SetupSteps.KEY_LATER), steps))
        private set
    /** The step shown; null = finishing up (every step decided). */
    var index by mutableStateOf(SetupSteps.firstUndecided(steps, decided))
        private set

    fun decide(steps: List<ShownFeature>, at: Int) {
        decided = decided + steps[at].id
        prefs.setIds(SetupSteps.KEY_DECIDED, decided)
        index = SetupSteps.next(steps, decided, at)
    }

    fun back(steps: List<ShownFeature>) {
        index = when (val i = index) {
            null -> steps.lastIndex.coerceAtLeast(0)
            else -> (i - 1).coerceAtLeast(0)
        }
    }

    fun later() {
        prefs.setFlag(SetupSteps.KEY_LATER)
        shown = false
    }

    fun done() {
        prefs.setFlag(SetupSteps.KEY_DONE)
        prefs.clearFlag(SetupSteps.KEY_LATER)
        shown = false
    }

    /** The count chip: reopens the bar at the first step not decided; false when there is none (open Features instead). */
    fun reopen(steps: List<ShownFeature>): Boolean {
        val at = SetupSteps.chipTarget(steps, decided) ?: return false
        prefs.clearFlag(SetupSteps.KEY_LATER)
        index = at
        shown = true
        return true
    }
}

@Composable
fun rememberSetupBar(steps: List<ShownFeature>): SetupBarState {
    val context = LocalContext.current
    return remember(steps) { SetupBarState(UiPrefs.get(context), steps) }
}

/**
 * The bar: one feature at a time (icon, name, what you get, "3 of 14"), its one-line actions, Later and Back, then
 * "Finishing up Orbit" and Done. [set] is the Features page's switch (FeaturesPage.rememberFeatureSetter): turning on a
 * feature that asks for a permission shows its disclosure and Android's prompt right here.
 */
@Composable
fun SetupBar(bar: SetupBarState, steps: List<ShownFeature>, off: Set<String>, set: (String, Boolean) -> Unit, modifier: Modifier = Modifier) {
    val c = Orbit.colors
    val reduced = Orbit.reducedMotion
    val i = bar.index?.takeIf { it < steps.size }
    Column(modifier.fillMaxWidth().clip(TileShape).background(c.surface).padding(16.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                "Set up Orbithread", style = MaterialTheme.typography.titleSmall, color = c.text,
                modifier = Modifier.weight(1f).semantics { heading() },
            )
            if (i != null) Text(
                SetupSteps.progress(i, steps.size), style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.muted,
                modifier = Modifier.semantics { contentDescription = "Feature ${i + 1} of ${steps.size}" },
            )
        }
        Spacer(Modifier.height(8.dp))
        if (i != null) LinearProgressIndicator(
            progress = { (i + 1f) / steps.size }, modifier = Modifier.fillMaxWidth().height(3.dp),
            color = c.accent, trackColor = c.raised, strokeCap = StrokeCap.Round, gapSize = 0.dp, drawStopIndicator = {},
        )
        Spacer(Modifier.height(14.dp))
        if (i != null) Step(steps[i], off, i > 0, onDecide = { act ->
            val f = steps[i]
            when (act) {
                true -> if (!Features.isOn(f, off)) switchShown(f, off, true, set)
                false -> if (Features.isOn(f, off)) switchShown(f, off, false, set)
                null -> Unit
            }
            bar.decide(steps, i)
        }, onBack = { bar.back(steps) }, onLater = bar::later)
        else Finishing(reduced, steps.isNotEmpty(), onBack = { bar.back(steps) }, onDone = bar::done)
        Spacer(Modifier.height(12.dp))
        Text(SetupSteps.FOOTER, style = MaterialTheme.typography.bodySmall, color = c.faint)
    }
}

/** One feature: what it is, then its actions. [onDecide]: true = turn on, false = turn off, null = keep as it is. */
@Composable
private fun Step(f: ShownFeature, off: Set<String>, canBack: Boolean, onDecide: (Boolean?) -> Unit, onBack: () -> Unit, onLater: () -> Unit) {
    val c = Orbit.colors
    val on = Features.isOn(f, off)
    Row(Modifier.fillMaxWidth().semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }, verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.size(40.dp).clip(CircleShape).background(c.raised), contentAlignment = Alignment.Center) {
            Glyph(iconOf(f) ?: R.drawable.ic_sparkles, if (on) c.text else c.muted, 20.dp)
        }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(f.name, style = MaterialTheme.typography.titleMedium, color = c.text)
            Text(f.line, style = MaterialTheme.typography.bodySmall, color = c.muted)
            if (on) Text("On now", style = MaterialTheme.typography.labelSmall, color = c.ok)
        }
    }
    Spacer(Modifier.height(14.dp))
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        when (SetupSteps.act(f, off)) {
            SetupSteps.Act.KEEP -> PrimaryButton("Keep it", { onDecide(null) }, Modifier.weight(1f))
            SetupSteps.Act.SET_UP -> PrimaryButton("Set up", { onDecide(true) }, Modifier.weight(1f))
            SetupSteps.Act.TURN_ON -> PrimaryButton("Turn on", { onDecide(true) }, Modifier.weight(1f))
        }
        GhostButton("I don’t want it", { onDecide(false) }, Modifier.weight(1f))
    }
    Row(Modifier.fillMaxWidth().padding(top = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        if (canBack) IconBtn(R.drawable.ic_chevron_left, "Previous feature", onBack, tint = c.text)
        Spacer(Modifier.weight(1f))
        TextBtn("Later", onLater, color = c.muted)
    }
}

/** After the last feature: a short "Finishing up Orbit", then Done. */
@Composable
private fun Finishing(reduced: Boolean, canBack: Boolean, onBack: () -> Unit, onDone: () -> Unit) {
    val c = Orbit.colors
    var ready by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) {
        delay(if (reduced) 300 else 1200)
        ready = true
    }
    Column(Modifier.fillMaxWidth().semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }) {
        Text(if (ready) "Orbithread is set up" else "Finishing up Orbithread", style = MaterialTheme.typography.titleMedium, color = c.text)
        Spacer(Modifier.height(6.dp))
        if (!ready) LinearProgressIndicator(
            Modifier.fillMaxWidth().height(3.dp), color = c.accent, trackColor = c.raised, strokeCap = StrokeCap.Round, gapSize = 0.dp,
        )
        else Text("Change any feature later in Settings → Features.", style = MaterialTheme.typography.bodySmall, color = c.muted)
    }
    Spacer(Modifier.height(14.dp))
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        if (canBack) IconBtn(R.drawable.ic_chevron_left, "Previous feature", onBack, tint = c.text)
        Spacer(Modifier.weight(1f))
        PrimaryButton("Done", onDone, enabled = ready)
    }
}

/** "10 of 14 features on" for this phone: opens the bar at the first feature not decided, or Features. */
@Composable
fun FeaturesCount(label: String, onClick: () -> Unit, modifier: Modifier = Modifier) {
    val c = Orbit.colors
    Row(
        modifier.heightIn(min = 48.dp).clip(PillShape).clickable(role = Role.Button, onClickLabel = "Set up features", onClick = onClick)
            .padding(horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Glyph(R.drawable.ic_sparkles, c.muted, 16.dp)
        Spacer(Modifier.width(8.dp))
        Text(label, style = MaterialTheme.typography.labelLarge.merge(Tabular), color = c.muted)
        Spacer(Modifier.width(4.dp))
        Glyph(R.drawable.ic_chevron_right, c.faint, 14.dp)
    }
}
