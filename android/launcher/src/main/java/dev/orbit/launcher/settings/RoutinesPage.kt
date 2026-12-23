// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.settings

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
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
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.orbit.launcher.apps.AppEntry
import dev.orbit.launcher.routine.Activity
import dev.orbit.launcher.routine.ActivityState
import dev.orbit.launcher.routine.Moment
import dev.orbit.launcher.routine.MomentSetting
import dev.orbit.launcher.routine.Place
import dev.orbit.launcher.routine.PlaceKind
import dev.orbit.launcher.routine.Presets
import dev.orbit.launcher.routine.Routine
import dev.orbit.launcher.routine.RoutineApp
import dev.orbit.launcher.routine.RoutineCodec
import dev.orbit.launcher.routine.RoutineInput
import dev.orbit.launcher.routine.RoutineSettings
import dev.orbit.launcher.routine.RoutineStore
import dev.orbit.launcher.routine.localMinutes
import dev.orbit.launcher.ui.AppIcon
import dev.orbit.launcher.ui.Gap
import dev.orbit.launcher.ui.Hairline
import dev.orbit.launcher.ui.IconButton48
import dev.orbit.launcher.ui.OrbitSwitch
import dev.orbit.launcher.ui.QuietButton
import dev.orbit.launcher.ui.SectionLabel
import dev.orbit.launcher.ui.SettingRow
import dev.orbit.launcher.ui.pressable
import dev.orbit.launcher.ui.rememberHaptics
import dev.orbit.shared.R
import dev.orbit.ui.Orbit
import java.time.DayOfWeek
import java.time.LocalDateTime

/**
 * Routines settings: each moment (on or off, days, hours, learned hours, its apps), the marked Wi-Fi networks, the
 * switches that go with them, and what Orbit has learned, with the way to clear it. [place] is the Wi-Fi network the
 * phone is on now (its id), or null. [focus]: the moment to open at once ("Change apps" on home).
 */
@Composable
fun RoutinesPage(
    prefs: LauncherPrefs, store: PrefsStore, routines: RoutineStore, activity: ActivityState, apps: List<AppEntry>, place: String?, usageGranted: Boolean,
    focus: Moment?, onUsageAccess: () -> Unit, onSetupAgain: () -> Unit, onCleared: () -> Unit, onBack: () -> Unit,
) {
    val c = Orbit.colors
    val haptics = rememberHaptics()
    val s = prefs.routine
    var open by rememberSaveable(focus) { mutableStateOf(focus?.id) }
    val byKey = remember(apps) { apps.associateBy { it.key } }
    val input = remember(s, activity, apps, prefs.hidden, prefs.favourites) {
        RoutineInput(
            LocalDateTime.now(), s, apps.map { RoutineApp(it.key, it.packageName, it.category) }, activity.log, activity.quiet,
            hidden = prefs.hidden.toSet(), pinned = prefs.favourites.toSet(),
        )
    }
    val moment = Moment.of(open)
    if (moment != null) {
        BackHandler { open = null }
        MomentPage(moment, s, store, routines, activity, input, byKey, apps, onBack = { open = null })
        return
    }

    Page("Routines", onBack) {
        Text("Home makes room for the apps of the moment you are in: a short row above the six, with the moment's name. Its name opens Not now, Change apps and these settings.",
            style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.padding(horizontal = 20.dp, vertical = 4.dp))
        if (!prefs.suggest) Text("Suggest apps is off in Launcher settings, so home shows no moment and nothing is learned.", style = MaterialTheme.typography.bodyMedium,
            color = c.text, modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp))

        Label("Moments")
        Moment.entries.forEachIndexed { i, m ->
            if (i > 0) Hairline(Modifier.padding(horizontal = 20.dp))
            val ms = s.of(m)
            SettingRow(m.title, summary(m, ms, s.places.any { it.kind == PlaceKind.Home }), onClick = { open = m.id }) {
                Toggle(ms.on, "${m.title} on") { haptics.confirm(); store.setRoutine { it.with(m) { x -> x.copy(on = !x.on) } } }
                IconButton48(R.drawable.ic_chevron_right, "Change ${m.title}", { open = m.id })
            }
        }

        Label("Places")
        Text("Mark the Wi-Fi networks of your places. Once one of each kind that counts for Work is marked, Work shows only there; until then its hours decide anywhere else. Orbithread keeps a scrambled code of how a network is set up, never its name or where it is; two networks set up alike can look the same.",
            style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(horizontal = 20.dp, vertical = 4.dp))
        val here = s.places.firstOrNull { it.id == place }
        when {
            place == null -> Text("The phone isn't on Wi-Fi now. Join the network of a place to mark it.", style = MaterialTheme.typography.bodyMedium, color = c.muted,
                modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp))
            here != null -> Text("You are on ${here.name} now.", style = MaterialTheme.typography.bodyMedium, color = c.text, modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp))
            s.places.size < RoutineCodec.MAX_PLACES -> Column(Modifier.padding(horizontal = 20.dp, vertical = 8.dp)) {
                Text("Use this Wi-Fi as…", style = MaterialTheme.typography.titleMedium, color = c.text)
                Gap(h = 6.dp)
                Chips(PlaceKind.entries.map { it.label }, null) { k -> store.setRoutine { r -> markPlace(r, place, PlaceKind.entries[k]) } }
            }
        }
        s.places.forEach { p ->
            Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 8.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(p.name + if (p.id == place) " (here)" else "", style = MaterialTheme.typography.titleMedium, color = c.text, modifier = Modifier.weight(1f))
                    QuietButton("Forget", { store.setRoutine { r -> r.copy(places = r.places.filter { it.id != p.id }) } }, color = c.muted)
                }
                Gap(h = 4.dp)
                Chips(PlaceKind.entries.map { it.label }, PlaceKind.entries.indexOf(p.kind)) { k ->
                    store.setRoutine { r -> r.copy(places = r.places.map { if (it.id == p.id) rekind(it, PlaceKind.entries[k], r.places) else it }) }
                }
            }
        }
        if (s.places.isNotEmpty()) {
            Text("Count for Work", style = MaterialTheme.typography.titleSmall, color = c.text, modifier = Modifier.padding(start = 20.dp, top = 8.dp))
            Box(Modifier.padding(horizontal = 20.dp, vertical = 6.dp)) {
                ChipsMulti(PlaceKind.entries.map { it.label }, PlaceKind.entries.map { it in s.workPlaces }) { k ->
                    val kind = PlaceKind.entries[k]
                    store.setRoutine { r -> r.copy(workPlaces = if (kind in r.workPlaces) r.workPlaces - kind else r.workPlaces + kind) }
                }
            }
        }

        Label("More")
        SettingRow(
            "Keep work out of free time",
            if (s.on(Moment.Work)) "Outside your work hours, work apps (mail, chat, meetings) move down in the six. They aren't hidden, a pinned one stays, and a new notification still lifts one."
            else "Counts once Work is on.",
            onClick = { haptics.confirm(); store.setRoutine { it.copy(keepWorkOut = !it.keepWorkOut) } }, toggled = s.keepWorkOut,
        ) { OrbitSwitch(s.keepWorkOut) }
        Hairline(Modifier.padding(horizontal = 20.dp))
        val learning = s.learnAll && usageGranted
        SettingRow(
            "Learn from all app use",
            when {
                learning -> "On. Apps you open from elsewhere (a notification, another app) count too, read from Android's usage access when the launcher comes on screen. Android keeps this detail only for some days, so what came before is lost."
                s.learnAll -> "Waiting for usage access. Tap to give it to Orbithread Launcher in Android's settings."
                usageGranted -> "Off. Android's usage access for Orbithread Launcher is still on, but nothing is read; you can take it back in Android's settings."
                else -> "Off. Only what you open from the launcher counts. On opens Android's usage access page."
            },
            onClick = {
                haptics.confirm()
                if (s.learnAll && !usageGranted) onUsageAccess()
                else { store.setRoutine { it.copy(learnAll = !it.learnAll) }; if (!s.learnAll && !usageGranted) onUsageAccess() }
            },
            toggled = learning,
        ) { OrbitSwitch(learning) }

        Label("What Orbithread has learned")
        val today = Routine.today(LocalDateTime.now())
        val (days, opens) = remember(activity.log) { Activity.summary(activity.log, today) }
        Text(if (opens == 0) "Nothing yet. It counts which app was opened in which hour, on this phone, for 60 days at most."
            else "$opens opens over $days ${if (days == 1) "day" else "days"}, counted by hour, kept for 60 days at most.",
            style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.padding(horizontal = 20.dp, vertical = 4.dp))
        val learned = remember(input) { Routine.learned(input) }
        learned.forEach { (m, keys) ->
            Text("${m.title}: " + keys.mapNotNull { byKey[it]?.label }.joinToString(", "), style = MaterialTheme.typography.bodyMedium, color = c.text,
                maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(horizontal = 20.dp, vertical = 3.dp))
        }
        Gap(h = 6.dp)
        SettingRow("Set up again", "The first questions again: what fills your days, and when.") { QuietButton("Start", onSetupAgain) }
        Hairline(Modifier.padding(horizontal = 20.dp))
        SettingRow("Clear suggestion history", "Forget what was opened and when, and every Not now. Your moments, apps and places stay.") {
            QuietButton("Clear", { haptics.confirm(); store.clearHistory(); routines.clear(); onCleared() })
        }
        Text(ROUTINE_PRIVACY, style = MaterialTheme.typography.bodySmall, color = c.faint, modifier = Modifier.padding(horizontal = 20.dp, vertical = 10.dp))
    }
}

/** One moment: on or off, when, and its apps. */
@Composable
private fun MomentPage(
    m: Moment, s: RoutineSettings, store: PrefsStore, routines: RoutineStore, activity: ActivityState, input: RoutineInput, byKey: Map<String, AppEntry>,
    apps: List<AppEntry>, onBack: () -> Unit,
) {
    val c = Orbit.colors
    val haptics = rememberHaptics()
    val ms = s.of(m)
    var adding by rememberSaveable(m) { mutableStateOf(false) }
    fun change(f: (MomentSetting) -> MomentSetting) = store.setRoutine { it.with(m, f) }
    if (adding) {
        BackHandler { adding = false }
        AppPicker(m, apps.filter { it.key !in ms.picks && !it.work }, onPick = { key ->
            change { it.copy(picks = (it.picks + key).take(RoutineCodec.MAX_PICKS), removed = it.removed - key) }
            adding = false
        }, onBack = { adding = false })
        return
    }
    Page(m.title, onBack) {
        SettingRow(m.title, explain(m), onClick = { haptics.confirm(); change { it.copy(on = !it.on) } }, toggled = ms.on) { OrbitSwitch(ms.on) }

        if (m.scheduled) {
            Label("When")
            Box(Modifier.padding(horizontal = 20.dp, vertical = 4.dp)) {
                val presets = Presets.of(m)
                Chips(presets.map { it.label }, presets.indexOfFirst { it.schedule == ms.schedule }.takeIf { it >= 0 }) { i -> change { it.copy(schedule = presets[i].schedule) } }
            }
            Text("Days", style = MaterialTheme.typography.titleSmall, color = c.text, modifier = Modifier.padding(start = 20.dp, top = 10.dp))
            Box(Modifier.padding(horizontal = 20.dp, vertical = 6.dp)) {
                ChipsMulti(DayOfWeek.entries.map { it.name.take(1) + it.name.substring(1, 3).lowercase() }, DayOfWeek.entries.map { it in ms.schedule.days }) { i ->
                    val d = DayOfWeek.entries[i]
                    change { it.copy(schedule = it.schedule.copy(days = if (d in it.schedule.days) it.schedule.days - d else it.schedule.days + d)) }
                }
            }
            HourRow("Starts at", ms.schedule.start) { h -> change { it.copy(schedule = it.schedule.copy(start = h)) } }
            HourRow("Ends at", ms.schedule.end) { h -> change { it.copy(schedule = it.schedule.copy(end = h)) } }
            Text(when {
                ms.schedule.start == ms.schedule.end -> "Start and end the same: all day."
                ms.schedule.crossesMidnight -> "Runs past midnight: the hours after it count with the day it started."
                else -> "${ms.schedule.daysText}, ${ms.schedule.hoursText}."
            }, style = MaterialTheme.typography.bodySmall, color = c.faint, modifier = Modifier.padding(horizontal = 20.dp, vertical = 2.dp))
            if (m != Moment.Work) {
                Gap(h = 6.dp)
                SettingRow(
                    "Learn my hours", "Hours outside these count too when you open this moment's apps then on ${Routine.LEARN_MIN_DAYS} or more of the last ${Routine.LEARN_DAYS} days.",
                    onClick = { haptics.confirm(); change { it.copy(learned = !it.learned) } }, toggled = ms.learned,
                ) { OrbitSwitch(ms.learned) }
            }
        }

        val now = localMinutes(LocalDateTime.now())
        val quiet = Routine.quietHours(m, activity.quiet, now)
        if (quiet.isNotEmpty()) {
            Label("Kept quiet")
            SettingRow(
                "At " + quiet.joinToString(", ") { "%d:00".format(it) },
                "You pressed Not now ${Routine.QUIET_AFTER} times in ${if (quiet.size == 1) "this hour" else "these hours"} without opening an app from the row, so ${m.title} stays away then.",
            ) { QuietButton("Reset", { routines.quiet { Routine.forgetNotNow(it, m) } }) }
        }

        Label("Your apps")
        Text("Shown first, in this order. Up to ${RoutineCodec.MAX_PICKS}; Orbithread fills the rest from what you open in this moment.",
            style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(horizontal = 20.dp, vertical = 2.dp))
        val picks = ms.picks.filter { it in byKey }
        picks.forEachIndexed { i, key ->
            val app = byKey.getValue(key)
            AppLine(app) {
                IconButton48(R.drawable.ic_chevron_left, "Move ${app.label} earlier", { change { it.copy(picks = PrefsCodec.move(picks, i, -1)) } }, enabled = i > 0)
                IconButton48(R.drawable.ic_chevron_right, "Move ${app.label} later", { change { it.copy(picks = PrefsCodec.move(picks, i, 1)) } }, enabled = i < picks.lastIndex)
                IconButton48(R.drawable.ic_close, "Remove ${app.label}", { change { it.copy(picks = it.picks - key) } }, size = 16.dp)
            }
        }
        if (picks.size < RoutineCodec.MAX_PICKS) Box(Modifier.padding(horizontal = 20.dp, vertical = 6.dp)) { QuietButton("Add an app", { adding = true }) }

        val chosen = remember(input, m) { Routine.apps(m, input).apps.filter { it !in ms.picks } }
        if (chosen.isNotEmpty()) {
            Label("Orbithread adds")
            chosen.mapNotNull { byKey[it] }.forEach { app ->
                AppLine(app, pill = true) { QuietButton("Not here", { change { it.copy(removed = (it.removed + app.key).distinct().takeLast(RoutineCodec.MAX_REMOVED)) } },
                    Modifier.semantics { contentDescription = "Keep ${app.label} out of ${m.short}" }, color = c.muted) }
            }
        }
        val removed = ms.removed.mapNotNull { byKey[it] }
        if (removed.isNotEmpty()) {
            Label("Kept out of ${m.short}")
            removed.forEach { app -> AppLine(app, pill = true) { QuietButton("Restore", { change { it.copy(removed = it.removed - app.key) } }, Modifier.semantics { contentDescription = "Restore ${app.label}" }) } }
        }
    }
}

/** The installed apps, to add one to a moment. */
@Composable
private fun AppPicker(m: Moment, apps: List<AppEntry>, onPick: (String) -> Unit, onBack: () -> Unit) {
    Page("Add to ${m.short}", onBack) {
        apps.sortedBy { it.label.lowercase() }.forEach { app ->
            Row(
                Modifier.fillMaxWidth().defaultMinSize(minHeight = 56.dp).pressable { onPick(app.key) }.padding(horizontal = 20.dp, vertical = 6.dp)
                    .semantics(mergeDescendants = true) { role = Role.Button; contentDescription = "Add ${app.label}" },
                verticalAlignment = Alignment.CenterVertically,
            ) {
                AppIcon(app.key, 36.dp)
                Gap(w = 14.dp)
                Text(app.label, style = MaterialTheme.typography.titleMedium, color = Orbit.colors.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

@Composable
private fun Page(title: String, onBack: () -> Unit, content: @Composable () -> Unit) {
    val c = Orbit.colors
    Box(Modifier.fillMaxSize().background(c.bg).windowInsetsPadding(WindowInsets.safeDrawing), contentAlignment = Alignment.TopCenter) {
        Column(Modifier.widthIn(max = 640.dp).fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = 40.dp)) {
            Row(Modifier.fillMaxWidth().padding(start = 6.dp, top = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                IconButton48(R.drawable.ic_chevron_left, "Back", onBack, tint = c.text, size = 22.dp)
                Text(title, style = MaterialTheme.typography.titleLarge, color = c.text, modifier = Modifier.semantics { heading() })
            }
            Gap(h = 8.dp)
            content()
        }
    }
}

@Composable
private fun AppLine(app: AppEntry, pill: Boolean = false, end: @Composable () -> Unit) {
    Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = if (pill) 20.dp else 8.dp, top = 4.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        AppIcon(app.key, 36.dp)
        Gap(w = 14.dp)
        Text(app.label, style = MaterialTheme.typography.titleMedium, color = Orbit.colors.text, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
        end()
    }
}

/** An hour, one up or down at a time. */
@Composable
private fun HourRow(label: String, hour: Int, onChange: (Int) -> Unit) {
    val c = Orbit.colors
    Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(label, style = MaterialTheme.typography.titleMedium, color = c.text, modifier = Modifier.weight(1f))
        IconButton48(R.drawable.ic_chevron_left, "$label one hour earlier", { onChange((hour + 23) % 24) })
        Text("%d:00".format(hour), style = MaterialTheme.typography.titleMedium, color = c.text,
            modifier = Modifier.widthIn(min = 56.dp).semantics { stateDescription = "$hour o'clock" })
        IconButton48(R.drawable.ic_chevron_right, "$label one hour later", { onChange((hour + 1) % 24) })
    }
}

/** A switch on its own 48 dp target, inside a row that does something else when tapped. */
@Composable
private fun Toggle(on: Boolean, description: String, onClick: () -> Unit) {
    Box(
        Modifier.size(64.dp, 48.dp).pressable(onClick = onClick).semantics {
            role = Role.Switch; contentDescription = description; stateDescription = if (on) "On" else "Off"
        },
        contentAlignment = Alignment.Center,
    ) { OrbitSwitch(on) }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Chips(labels: List<String>, selected: Int?, onPick: (Int) -> Unit) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        labels.forEachIndexed { i, l -> Chip(l, i == selected) { onPick(i) } }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ChipsMulti(labels: List<String>, on: List<Boolean>, onToggle: (Int) -> Unit) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        labels.forEachIndexed { i, l -> Chip(l, on[i]) { onToggle(i) } }
    }
}

@Composable
private fun Label(text: String) {
    Gap(h = 18.dp)
    SectionLabel(text, Modifier.padding(horizontal = 20.dp, vertical = 6.dp).semantics { heading() })
}

private fun summary(m: Moment, ms: MomentSetting, hasHome: Boolean): String = when {
    !ms.on -> "Off"
    m.scheduled -> "${ms.schedule.daysText}, ${ms.schedule.hoursText}" + if (ms.picks.isNotEmpty()) ", ${ms.picks.size} picked" else ""
    m == Moment.Move -> "While you walk"
    m == Moment.Out -> if (hasHome) "Away from home: pay, call, get a ride" else "Mark your home Wi-Fi under Places to start"
    else -> "While audio goes to headphones"
}

private fun explain(m: Moment): String = when (m) {
    Moment.Study -> "Study apps in your study hours: never games, social apps or video unless you add them."
    Moment.Work -> "Work apps in your work hours, and on the networks that count for Work when you mark any."
    Moment.Freelance -> "Your freelance tools in the hours you set, and hours you often freelance."
    Moment.Out -> "When you leave home, the apps you reach for outside: paying (UPI, wallets), calls and messages, maps and rides. On when a Home Wi-Fi is marked below and the phone is on none of your marked networks; right after you leave it comes before every other moment. Mobile data at home looks like being out."
    Moment.Move -> "While you walk, the apps you use on the way. The motion sensor is read for about two seconds when the launcher comes on screen, never in the background."
    Moment.Listen -> "When audio goes to headphones (wired, USB or Bluetooth), what you listen with. A Bluetooth speaker or car can look the same to the phone."
}

/** Marks the Wi-Fi [id] as a place of [kind]; its name is the kind's, numbered when there are more of that kind. */
fun markPlace(r: RoutineSettings, id: String, kind: PlaceKind): RoutineSettings {
    if (r.places.any { it.id == id } || r.places.size >= RoutineCodec.MAX_PLACES) return r
    return r.copy(places = r.places + Place(id, kind, nameFor(kind, r.places)))
}

private fun nameFor(kind: PlaceKind, places: List<Place>): String {
    val n = places.count { it.kind == kind }
    return if (n == 0) kind.label else "${kind.label} ${n + 1}"
}

private fun rekind(p: Place, kind: PlaceKind, places: List<Place>): Place =
    if (p.kind == kind) p else p.copy(kind = kind, name = nameFor(kind, places.filter { it.id != p.id }))
