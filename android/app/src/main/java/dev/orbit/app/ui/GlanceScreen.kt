// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.AnimationVector1D
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsTopHeight
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyItemScope
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.Velocity
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.agent.AgentInbox
import dev.orbit.app.notes.NotesVault
import dev.orbit.app.tags.FindHub
import dev.orbit.app.tags.OwnTags
import dev.orbit.shared.Actions
import dev.orbit.shared.AgentItem
import dev.orbit.shared.AgentMsgs
import dev.orbit.shared.Device
import dev.orbit.shared.Format
import dev.orbit.shared.Kinds
import dev.orbit.shared.PcRun
import dev.orbit.shared.RoutineRuns
import dev.orbit.shared.QuickAction
import dev.orbit.shared.Tags
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.launch
import java.time.Instant
import java.time.LocalDate
import java.time.LocalTime
import java.time.format.DateTimeFormatter
import kotlin.math.roundToInt

/** What Home works out from [HomeData] (and the agent inbox), shared by every section. */
@Stable
internal class GlanceState(
    val noPcs: Boolean,
    val loading: Boolean,
    val problem: Problem?,
    val unread: Int,
    val inbox: List<AgentItem>,
    val waiting: List<AgentItem>,
    val hero: Device?,
    val others: List<Device>,
    val leftBehind: Set<String>,
    val attention: List<HomeGlance.Attention>,
    val status: HomeGlance.Status,
    val greeting: String,
    val date: String,
)

@Composable
internal fun rememberGlanceState(data: HomeData): GlanceState {
    val state = data.state
    val settings = data.settings
    val context = LocalContext.current
    val noPcs = settings?.agents?.isEmpty() == true
    val loading = !noPcs && state.lastSyncAt == null && state.visible.none { it.agent }
    val appContext = context.applicationContext
    val problem = remember(state.lastSyncAt, state.agentErrors, settings?.lanEnabled, settings?.agents) {
        connectionProblem(appContext, state, settings)
    }
    val inbox by AgentInbox.get(context).state.collectAsStateWithLifecycle()
    val waiting = remember(inbox.items) { AgentMsgs.waiting(inbox.items) }
    val visible = state.visible
    val hero = remember(visible) { HomeGlance.hero(visible) }
    val others = remember(visible, hero?.id) { HomeGlance.others(visible, hero?.id) }
    val leftBehind = remember(visible, settings) { visible.filter { HomeGlance.isLeftBehind(it, state.selfId, settings) }.map { it.id }.toSet() }
    val attention = remember(visible, waiting, leftBehind) { HomeGlance.attention(visible, state.selfId, waiting, leftBehind) }
    val status = HomeGlance.status(visible, state.selfId, noPcs, loading)
    // Read once per sync: the greeting and the date follow the day without a ticking clock.
    val greeting = remember(state.lastSyncAt) { HomeGlance.greeting(LocalTime.now().hour) }
    val date = remember(state.lastSyncAt) { LocalDate.now().format(DateTimeFormatter.ofPattern("EEEE, d MMMM")) }
    return GlanceState(noPcs, loading, problem, inbox.unread, inbox.items, waiting, hero, others, leftBehind, attention, status, greeting, date)
}

/**
 * What Home keeps while another screen is open (MainActivity holds it): the scroll position, so Back from a device
 * lands where the user left, and whether the opening motion already played (once per app start, not on every return).
 */
@Stable
class HomeMemory(val list: LazyListState) {
    var settled by mutableStateOf(false)
}

@Composable
fun rememberHomeMemory(): HomeMemory {
    val list = rememberLazyListState()
    return remember { HomeMemory(list) }
}

/** Keys of the sections the status line and "N things need you" scroll to. */
private const val KEY_NEEDS = "needs"
private const val KEY_PC = "pc"
private const val KEY_DEVICES = "devices"

/**
 * Home (REDESIGN 4.2), what Orbit opens on: one scrolling page of sections in the order, styles and look the user
 * chose (HomeLayout; Customise from the bar or Settings → Appearance → Home). Calls, consent, banners, pairing and a
 * connection problem always come right under the greeting. The player floats at the bottom while any device has a
 * media session. Pull down past the top opens the palette.
 */
@Composable
fun GlanceScreen(data: HomeData, cb: HomeCallbacks, radial: RadialState, banner: (@Composable () -> Unit)?, memory: HomeMemory) {
    val c = Orbit.colors
    val reduced = Orbit.reducedMotion
    val context = LocalContext.current
    val prefs = remember { UiPrefs.get(context) }
    val layout by prefs.homeLayout.collectAsStateWithLifecycle()
    val skin = remember(layout.look) { HomeSkin(layout.look) }
    val g = rememberGlanceState(data)
    val vault = remember { NotesVault.get(context) }
    val notes by vault.state.collectAsStateWithLifecycle()
    val checklists by vault.checklists.collectAsStateWithLifecycle()
    // Notes already on this phone only: Home never fetches them.
    LaunchedEffect(Unit) { if (vault.used) runCatching { vault.load() } }
    val list = memory.list
    val scope = rememberCoroutineScope()
    val players = remember(data.state) { mediaDevices(data.state) }
    // The opening stagger plays once; read at the first composition so it is not cut off when [settled] flips.
    val play = remember { !memory.settled && !reduced }
    LaunchedEffect(Unit) { memory.settled = true }
    val pull = rememberPullToSearch(cb.palette)
    // A tip under the devices until the first long-press (or ✕): what a tap and a hold do.
    var holdHint by remember { mutableStateOf(!prefs.flag(HOLD_HINT)) }
    val hideHint = {
        if (holdHint) {
            holdHint = false
            prefs.setFlag(HOLD_HINT)
        }
    }
    val tiles = remember(cb.tiles) {
        TileCallbacks(
            open = cb.tiles.open, run = cb.tiles.run,
            radialOpen = { d, at -> hideHint(); cb.tiles.radialOpen(d, at) },
            radialDrag = cb.tiles.radialDrag, radialRelease = cb.tiles.radialRelease,
        )
    }
    // Meetings (MEET): offered with its switch and Notes' on, when the copy holds a meeting or a paired PC records them.
    val featuresOff by dev.orbit.app.data.FeatureSwitches.off.collectAsStateWithLifecycle()
    val meetings = remember(notes.others, notes.notes, data.state.devices, featuresOff) {
        val on = dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.MEETINGS)
        val notesOn = dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.NOTES)
        if (!on || !notesOn) null
        else if (!dev.orbit.shared.Meetings.offered(on, notesOn, dev.orbit.shared.Meetings.any(notes.entries), dev.orbit.shared.Meetings.records(data.state.devices))) null
        else MeetingsHome(dev.orbit.shared.Meetings.list(notes.entries, emptyMap(), System.currentTimeMillis()).firstOrNull()?.title)
    }
    // Set up Orbit (SetupBar.kt) and the features-on counts: this phone's under the header, each PC's on its card.
    val featureGroups = remember { loadFeatureGroups(context) }
    val setupSteps = remember(featureGroups) { SetupSteps.steps(featureGroups) }
    val partsOff = rememberFeaturesOff(data.settings)
    val setup = rememberSetupBar(setupSteps)
    val phoneCount = remember(setupSteps, partsOff) { SetupSteps.count(setupSteps, partsOff) }
    val repoF = remember { dev.orbit.app.data.OrbitRepository.get(context) }
    val pcOnF by repoF.pcFeaturesOn.collectAsStateWithLifecycle()
    val pcOffF by repoF.pcFeaturesOff.collectAsStateWithLifecycle()
    val pcCounts = remember(pcOnF, pcOffF) {
        val json = featuresJson(context)
        pcOnF.keys.mapNotNull { id ->
            dev.orbit.shared.Features.pcCount(json, pcOnF[id], pcOffF[id])?.let { (on, total) -> id to SetupSteps.countLabel(on, total) }
        }.toMap()
    }
    val routines = rememberHomeRoutines(data, g, layout, featuresOff)
    val commands = rememberHomeCommands(data, g, layout)
    val home = HomeParts(g, data, cb, tiles, notes, layout, meetings, checklists.gone, routines, commands, pcCounts)
    val shown = home.shown()
    val rows = HomeLayout.rows(shown, skin.board)
    val scrollTo: (String) -> Unit = { key -> scope.launch { list.scrollToKey(key, reduced) } }
    val toDevices: () -> Unit = { scrollTo(KEY_DEVICES) }
    // The status line leads to the devices it talks about (the main PC first); with no PC the pairing card is right below.
    val onStatus: (() -> Unit)? = when {
        g.noPcs || g.loading -> null
        g.hero != null && HomeBlock.Pc in shown -> { { scrollTo(KEY_PC) } }
        HomeBlock.Devices in shown -> toDevices
        else -> null
    }

    CompositionLocalProvider(LocalHomeSkin provides skin) {
        Box(Modifier.fillMaxSize().background(c.bg)) {
            PullHint(pull.offset.value, pull.threshold)
            LazyColumn(
                Modifier.fillMaxSize().nestedScroll(pull.connection).graphicsLayer { translationY = pull.offset.value * 0.6f },
                list,
            ) {
                item("bar") { HomeBar(g.unread, showPlaces = !g.noPcs, onCustomise = { cb.features(SettingsCats.LOOK) }, cb, meetings = meetings != null) }
                item("header") { HomeHeader(layout.style(HomeBlock.Header), g, play, needsBelow = shown.firstOrNull() == HomeBlock.Needs, onStatus) { scrollTo(KEY_NEEDS) } }
                if (data.calls.isNotEmpty() || data.ringing || data.consents.isNotEmpty() || banner != null || g.noPcs || g.problem != null) item("urgent") {
                    Column(Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        IslandStack(data.calls, data.ringing, data.consents, cb.island)
                        banner?.invoke()
                        if (g.noPcs) PairCard(cb.scan, cb.address)
                        g.problem?.let { ProblemCard(it, data.retrying, cb.refresh, cb.connections) }
                    }
                }
                if (setupSteps.isNotEmpty() && cb.featureSet != null) item("setup") {
                    Column(Modifier.padding(start = 16.dp, end = 16.dp, top = 12.dp)) {
                        if (setup.shown) SetupBar(setup, setupSteps, partsOff, cb.featureSet, Modifier.padding(bottom = 4.dp))
                        FeaturesCount(SetupSteps.countLabel(phoneCount.first, phoneCount.second), onClick = {
                            if (!setup.reopen(setupSteps)) cb.features(null)
                            else scrollTo("setup")
                        })
                    }
                }
                rows.forEachIndexed { i, row ->
                    val order = 2 + i
                    item(row.joinToString("+") { it.id }, contentType = row.first().id) {
                        Box(motion(reduced).padding(top = skin.gap).settleIn(play, order)) {
                            if (row.size == 2) home.HalfRow(row, Modifier.padding(horizontal = 16.dp))
                            else home.Section(row.first(), play, order, toDevices, { scrollTo(KEY_NEEDS) }, holdHint, hideHint)
                        }
                    }
                }
                // Room so the pinned player never covers the last row.
                item("end") { Spacer(Modifier.navigationBarsPadding().height(if (players.isNotEmpty()) PLAYER_ROOM + 16.dp else 24.dp)) }
            }
            // Scrolled content goes under the status bar, not through its icons.
            Box(Modifier.fillMaxWidth().windowInsetsTopHeight(WindowInsets.statusBars).background(c.bg))
            Column(Modifier.align(Alignment.BottomCenter).fillMaxWidth().navigationBarsPadding().padding(bottom = 8.dp)) {
                UndoSnackbar(data.undo, cb.undo)
                ToastHost(data.toast, Modifier.align(Alignment.CenterHorizontally))
                if (players.isNotEmpty() && dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.MEDIA)) FloatingPlayer(players, data.state.selfId, data.busy, cb.media)
            }
            RadialMenuOverlay(radial, radial.device?.let { data.signals[it.id] }, cb.radialPick)
        }
        commands?.sheet?.let { CommandSheet(it, data.state.devices, data.settings, commands.store) }
    }
}

/** Commands on Home: the rows, the open sheet and where both come from. */
private class HomeCommands(val rows: List<CommandRow>, val several: Boolean, val sheet: dev.orbit.app.data.PcCommands.Open?, val store: dev.orbit.app.data.PcCommands)

/**
 * Home's Commands block (PROTOCOL 57), null while there is nothing to it: the block is off, no PC is paired, or Orbit
 * is off. The PCs are asked for their lists only while Home is on screen, and at once when a PC comes online or says
 * its features changed. A sheet opened from a shortcut or the launcher shows even when the block is hidden.
 */
@Composable
private fun rememberHomeCommands(data: HomeData, g: GlanceState, layout: HomeLayout): HomeCommands? {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val store = remember { dev.orbit.app.data.PcCommands.get(context) }
    val repo = remember { dev.orbit.app.data.OrbitRepository.get(context) }
    val all by store.state.collectAsStateWithLifecycle()
    val sheet by store.open.collectAsStateWithLifecycle()
    val pcOff by repo.pcFeaturesOff.collectAsStateWithLifecycle()
    val on = !g.noPcs && !dev.orbit.shared.OrbitOff.off && (layout.on(HomeBlock.Commands) || data.pins.any { it is QuickAction.SavedCommand } || sheet != null)
    LifecycleResumeEffect(on) {
        val job = if (on) scope.launch { store.follow() } else null
        onPauseOrDispose { job?.cancel() }
    }
    val cue = remember(data.state.devices, pcOff) {
        data.state.devices.filter { it.agent && it.online }.map { it.id to dev.orbit.shared.RunCommands.offered(pcOff[it.id]) }
    }
    LaunchedEffect(on, cue) { if (on) { delay(300); runCatching { store.refresh() } } }
    if (g.noPcs) return null
    val rows = if (layout.on(HomeBlock.Commands)) commandRows(all, data.state.visible) else emptyList()
    return HomeCommands(rows, rows.map { it.pc.id }.distinct().size > 1, sheet, store)
}

/** Routines on Home: what the block shows and what tapping a run does. */
private class HomeRoutines(val view: RoutinesView, val open: (PcRun) -> (() -> Unit)?)

/**
 * Home's Routines block (RoutineLog), null while it shows nothing: the block is off, Sync and automation is off, no PC
 * is paired, or no PC has routines that are on, ran one in the last day or has one coming up. The PCs are asked when
 * Home is shown or comes back, and again a few seconds after something that runs routines: this phone's home / away
 * changed (the PCs' leave / arrive routines), or a PC's coming-up list names other routines (a timer started), or a
 * PC came online.
 */
@Composable
private fun rememberHomeRoutines(data: HomeData, g: GlanceState, layout: HomeLayout, featuresOff: Set<String>): HomeRoutines? {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val log = remember { dev.orbit.app.data.RoutineLog.get(context) }
    val repo = remember { dev.orbit.app.data.OrbitRepository.get(context) }
    val state by log.state.collectAsStateWithLifecycle()
    val pcOff by repo.pcFeaturesOff.collectAsStateWithLifecycle()
    val on = layout.on(HomeBlock.Routines) && !g.noPcs && dev.orbit.shared.Features.SYNC !in featuresOff &&
        dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.SYNC)
    LifecycleResumeEffect(on) {
        if (on) scope.launch { log.refresh() }
        onPauseOrDispose { }
    }
    val settings = data.settings
    val presence = settings?.homePresence
    val upcoming = remember(data.state.devices) {
        val agents = data.state.devices.filter { it.agent }
        agents.filter { it.online }.map { it.id }.toSet() + // a PC coming online has its log to tell
            agents.flatMap { d -> d.upcoming.map { "${d.id}|${it.rule}|${it.pending.orEmpty()}" } }
    }
    val cue by rememberUpdatedState(Triple(presence?.home, presence?.since, upcoming))
    LaunchedEffect(on) {
        if (!on) return@LaunchedEffect
        snapshotFlow { cue }.drop(1).collectLatest { delay(3_000); log.refresh(soon = true) }
    }
    if (!on) return null
    val now = Instant.now()
    val view = RoutinesView(
        settings?.let { RoutineRuns.presenceLine(it.homePresence, it.homeWifi.entries.isNotEmpty(), now) },
        RoutineRuns.recent(state.runs, now),
        RoutineRuns.soonest(data.state.visible, now),
    )
    if (!RoutineRuns.shown(true, state.routines, view.recent.size, view.next != null)) return null
    // A run opens its routine on that PC's Home screen (where routines are edited), unless Home is off here or there.
    val homeOn = dev.orbit.shared.Features.HOME !in featuresOff && dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.HOME)
    return HomeRoutines(view) { r ->
        if (!homeOn || r.run.ruleId.isBlank() || dev.orbit.shared.Features.HOME in pcOff[r.pcId].orEmpty()) null
        else { { context.startActivity(SmartHomeActivity.intent(context, r.pcId, routine = r.run.ruleId)) } }
    }
}

/** Meetings on Home (MEET): offered, with the last meeting's title; null = not offered (no entry at all). */
private class MeetingsHome(val last: String?)

/** Everything a section needs, and which sections have something to show. */
private class HomeParts(
    val g: GlanceState, val data: HomeData, val cb: HomeCallbacks, val tiles: TileCallbacks, val notes: NotesVault.State, val layout: HomeLayout,
    val meetings: MeetingsHome? = null,
    /** Expired checklists (docs/NOTES.md, Checklists): never shown. */
    val gone: Set<String> = emptySet(),
    /** Routines (PROTOCOL 26); null = not shown (turned off, or nothing to say). */
    val routines: HomeRoutines? = null,
    /** Saved commands (PROTOCOL 57); null or no rows = not shown. */
    val commands: HomeCommands? = null,
    /** Each PC's "20 of 24 features on" (its live config's feature lists); a PC that didn't say has none. */
    val pcCounts: Map<String, String> = emptyMap(),
) {
    val state = data.state

    /** A device's line on Home: how it's connected, then a PC's features-on count when it said. */
    fun line(d: Device): String = meta(d, state) + (pcCounts[d.id]?.let { " · $it" } ?: "")
    /** The cards and rings: every device but this phone, accessories last. */
    val top: List<Device> = HomeGlance.topDevices(state.visible, state.selfId)

    /** The list, batteries and one line: every device, without the main PC when its own section shows it. */
    fun listDevices(): List<Device> =
        if (layout.on(HomeBlock.Pc) && g.hero != null) g.others else state.visible.filter { !it.hidden }

    /** The sections that are on and have something to show (or are loading), in the user's order. */
    fun shown(): List<HomeBlock> = layout.blocks.filter { it.on && it.block != HomeBlock.Header }.map { it.block }.filter { b ->
        when (b) {
            HomeBlock.Header -> false
            HomeBlock.Needs -> g.attention.isNotEmpty()
            HomeBlock.Summary -> !g.noPcs
            HomeBlock.Pc -> g.hero != null || g.loading
            HomeBlock.Shortcuts -> !g.noPcs || data.pins.isNotEmpty()
            HomeBlock.Devices -> g.loading || !g.noPcs || state.visible.any { !it.hidden && it.id != state.selfId }
            // Hidden when there are none: the bar's icon is there already.
            // Features: AI agents and Orbit Notes turned off leave Home.
            HomeBlock.Agents -> !g.noPcs && g.inbox.isNotEmpty() && dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.AGENTS)
            HomeBlock.Notes -> !g.noPcs && dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.NOTES)
            HomeBlock.Routines -> routines != null
            // Shown once a PC offers some: a phone that isn't allowed, or a PC with Commands off, has nothing here.
            HomeBlock.Commands -> commands?.rows?.isNotEmpty() == true
        }
    }

    @Composable
    fun Section(block: HomeBlock, play: Boolean, order: Int, toDevices: () -> Unit, toNeeds: () -> Unit, holdHint: Boolean, hideHint: () -> Unit) {
        val style = layout.style(block)
        when (block) {
            HomeBlock.Header -> Unit
            HomeBlock.Needs -> HomeSection("Needs you", meta = g.attention.size.toString()) {
                NeedsList(g.attention, cb)
            }
            HomeBlock.Summary -> HomeSection("At a glance") {
                val glance = HomeGlance.glance(state.visible, state.selfId, g.attention.size, g.unread)
                if (style == HomeStyle.ROW) GlanceRow(glance, g.loading, toDevices, toNeeds, cb.tiles.open, cb.agents)
                else GlanceTiles(glance, g.loading, toDevices, toNeeds, cb.tiles.open, cb.agents)
            }
            HomeBlock.Pc -> HomeSection("Main PC") {
                val hero = g.hero
                when {
                    hero == null -> if (style == HomeStyle.COMPACT) SkeletonRows(1) else SkeletonTile()
                    style == HomeStyle.COMPACT -> PcRow(hero, line(hero), data, cb)
                    else -> HeroCard(hero, line(hero), data, cb)
                }
            }
            HomeBlock.Shortcuts -> {
                val form = when (style) { HomeStyle.GRID -> ShortcutForm.Tile; HomeStyle.LIST -> ShortcutForm.Row; else -> ShortcutForm.Chip }
                HomeSection("Shortcuts", action = "Add", onAction = cb.shortcuts.add, edgeToEdge = form == ShortcutForm.Chip) {
                    if (form == ShortcutForm.Chip) ShortcutsRow(data.pins, state, data.busy, data.feedback, cb.shortcuts)
                    else BoxWithConstraints {
                        val skin = LocalHomeSkin.current
                        val scale = LocalDensity.current.fontScale
                        val cols = when {
                            scale > 1.5f -> 2
                            maxWidth >= 340.dp && scale <= 1.15f -> 4
                            else -> 3
                        }
                        ShortcutsBlock(
                            form, cols, data.pins, state, data.busy, data.feedback, cb.shortcuts,
                        )
                    }
                }
            }
            HomeBlock.Devices -> DevicesSection(style, play, order, holdHint, hideHint)
            HomeBlock.Routines -> routines?.let { r ->
                HomeSection("Routines", meta = r.view.recent.size.takeIf { it > 0 }?.toString()) { RoutinesPanel(r.view, r.open) }
            }
            HomeBlock.Commands -> commands?.let { cm ->
                HomeSection("Commands", meta = cm.rows.size.toString()) { CommandsPanel(cm.rows, cm.several) { r -> cm.store.show(r.pc.id, r.cmd.id) } }
            }
            HomeBlock.Agents -> HomeSection(
                "Agents", meta = if (g.unread > 0) "${g.unread} unread" else null, action = "All", onAction = cb.agents,
            ) { AgentsPanel(g.inbox, cb.agent) }
            HomeBlock.Notes -> HomeSection("Notes", action = "Open", onAction = cb.notes) {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    meetings?.let { MeetingsPanel(it.last, cb.meetings) }
                    NotesPanel(recentNotes(notes, gone = gone), cb.note, cb.notes)
                }
            }
        }
    }

    /** Agents and Notes as two half tiles side by side (board looks). */
    @Composable
    fun HalfRow(row: List<HomeBlock>, modifier: Modifier) {
        val c = Orbit.colors
        // Meetings (MEET) sits with Notes: under the two tiles when Notes is one of them.
        Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                row.forEach { b ->
                    val m = Modifier.weight(1f)
                    if (b == HomeBlock.Agents) HalfTile(
                        R.drawable.ic_sparkles, "Agents", agentsLine(g.inbox, g.unread), g.unread.takeIf { it > 0 }?.toString(),
                        if (g.unread > 0) c.live else c.muted, cb.agents, m,
                    ) else {
                        val recent = recentNotes(notes, 1, gone).firstOrNull()
                        HalfTile(R.drawable.ic_notes, "Notes", recent?.let { "Last: ${it.label}" } ?: "Your notes, on every device", null, c.muted, cb.notes, m)
                    }
                }
            }
            if (HomeBlock.Notes in row) meetings?.let { MeetingsPanel(it.last, cb.meetings) }
        }
    }

    @Composable
    fun DevicesSection(style: String, play: Boolean, order: Int, holdHint: Boolean, hideHint: () -> Unit) {
        val listed = listDevices()
        val badges = remember(top, g.waiting, g.leftBehind) { top.associate { it.id to HomeGlance.badge(it, state.selfId, g.waiting, g.leftBehind) } }
        val summary = HomeGlance.summary(state.visible, state.selfId, g.noPcs, g.loading)
        var open by rememberSaveable { mutableStateOf(false) }
        val title = if (style == HomeStyle.LIST && listed.size != state.visible.count { !it.hidden }) "Other devices" else "Devices"
        val count = when (style) {
            HomeStyle.CARDS, HomeStyle.RINGS -> top.size
            else -> listed.size
        }
        Column {
            HomeSection(title, meta = count.takeIf { it > 0 && !g.loading }?.toString()) {
                when {
                    g.loading -> when (style) {
                        HomeStyle.CARDS, HomeStyle.RINGS -> DeviceCardsLoading()
                        HomeStyle.LINE -> SkeletonRows(1)
                        else -> SkeletonRows(3)
                    }
                    (if (style == HomeStyle.CARDS || style == HomeStyle.RINGS) top else listed).isEmpty() ->
                        NoticeCard("No devices to show yet. Pair a PC or add a device.", "Add", cb.scan, icon = R.drawable.ic_plus)
                    style == HomeStyle.CARDS -> DeviceCards(top, badges, data, tiles, play, order)
                    style == HomeStyle.RINGS -> DeviceRings(summary, top, badges, data, tiles, play, order) { rest -> DeviceList(rest) }
                    style == HomeStyle.BATTERIES -> DeviceBatteries(listed, tiles)
                    style == HomeStyle.LINE -> Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        DevicesLine(summary, HomeGlance.devicesLine(listed), open) { open = !open }
                        if (open) DeviceList(listed)
                    }
                    else -> DeviceList(listed)
                }
            }
            val tipShown = holdHint && !g.loading && top.isNotEmpty() && (style != HomeStyle.LINE || open)
            if (tipShown) HoldHint(hideHint, Modifier.padding(start = 16.dp, end = 16.dp, top = 8.dp))
        }
    }

    /** Every device in [devices] as one row, in a panel. */
    @Composable
    fun DeviceList(devices: List<Device>) {
        val skin = LocalHomeSkin.current
        Column(Modifier.fillMaxWidth().panel()) {
            devices.forEachIndexed { i, d ->
                if (i > 0) RowLine(skin.pad + skin.ring + 14.dp)
                key(d.id) {
                    DeviceRow(
                        d, line(d), data.signals[d.id],
                        tileNotice(d, d.id in g.leftBehind, onCancel = { cb.cancelPending(d) }, onWithMe = { cb.withMe(d) }),
                        isSelf = d.id == state.selfId, cb = tiles,
                    )
                }
            }
        }
    }
}

/** Pull-to-search: overscroll at the top accumulates in [offset]; past [threshold] the palette opens on release. */
private class PullToSearch(val offset: Animatable<Float, AnimationVector1D>, val threshold: Float, val connection: NestedScrollConnection)

@Composable
private fun rememberPullToSearch(onOpen: () -> Unit): PullToSearch {
    val reduced = Orbit.reducedMotion
    val threshold = with(LocalDensity.current) { 88.dp.toPx() }
    val pull = remember { Animatable(0f) }
    val scope = rememberCoroutineScope()
    val open by rememberUpdatedState(onOpen)
    val haptics = rememberHaptics()
    return remember(threshold, reduced) {
        PullToSearch(pull, threshold, object : NestedScrollConnection {
            var armed = false
            override fun onPreScroll(available: Offset, source: NestedScrollSource): Offset {
                if (pull.value > 0f && available.y < 0f) {
                    val used = maxOf(available.y, -pull.value)
                    scope.launch { pull.snapTo(pull.value + used) }
                    return Offset(0f, used)
                }
                return Offset.Zero
            }

            override fun onPostScroll(consumed: Offset, available: Offset, source: NestedScrollSource): Offset {
                if (source == NestedScrollSource.UserInput && available.y > 0f) {
                    val next = pull.value + available.y * 0.5f
                    scope.launch { pull.snapTo(next) }
                    val nowArmed = next >= threshold
                    if (nowArmed && !armed) haptics.tick()
                    armed = nowArmed
                    return Offset(0f, available.y)
                }
                return Offset.Zero
            }

            override suspend fun onPreFling(available: Velocity): Velocity {
                if (pull.value <= 0f) return Velocity.Zero
                val go = pull.value >= threshold
                armed = false
                if (go) open()
                pull.animateTo(0f, if (reduced) tween(120) else OrbitSprings.smooth())
                return available
            }
        })
    }
}

@Composable
private fun PullHint(pull: Float, threshold: Float) {
    if (pull <= 0f) return
    val c = Orbit.colors
    val frac = (pull / threshold).coerceIn(0f, 1f)
    Row(
        Modifier.fillMaxWidth().statusBarsPadding().padding(top = 8.dp).offset { IntOffset(0, (pull * 0.2f).roundToInt()) }.graphicsLayer { alpha = frac },
        horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically,
    ) {
        Row(
            Modifier.clip(PillShape).background(if (frac >= 1f) c.accent else c.surface).padding(horizontal = 14.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Glyph(R.drawable.ic_search, if (frac >= 1f) c.accentText else c.muted, 16.dp)
            Spacer(Modifier.width(8.dp))
            Text(if (frac >= 1f) "Release to search" else "Pull to search", style = MaterialTheme.typography.labelMedium,
                color = if (frac >= 1f) c.accentText else c.muted)
        }
    }
}

/** List motion (REDESIGN 4.4): placement spring + fade, none with reduced motion. */
private fun LazyItemScope.motion(reduced: Boolean): Modifier =
    if (reduced) Modifier.animateItem(fadeInSpec = null, placementSpec = null, fadeOutSpec = null)
    else Modifier.animateItem(fadeInSpec = tween(220), placementSpec = OrbitSprings.smooth(), fadeOutSpec = tween(150))

/** The main PC: ring, name, how it's connected, and its most used actions as big buttons (no long-press needed). */
@Composable
private fun HeroCard(d: Device, meta: String, data: HomeData, cb: HomeCallbacks) {
    val c = Orbit.colors
    val skin = LocalHomeSkin.current
    val haptics = rememberHaptics()
    val interaction = remember { MutableInteractionSource() }
    val actions = HomeGlance.heroActions(d)
    val pending = d.pending?.takeIf { d.online && it.action.isNotBlank() }
    Column(Modifier.fillMaxWidth().panel()) {
        Row(
            Modifier.fillMaxWidth().clickable(interaction, null, role = Role.Button, onClickLabel = "Open ${d.name}") { cb.tiles.open(d) }
                .semantics {
                    stateDescription = listOf(if (ringModel(d).online) "online" else "offline", Format.batteryLabel(d).replace("%", " percent"))
                        .filter { it.isNotBlank() }.joinToString(", ")
                }
                .padding(start = skin.pad, end = 8.dp, top = 16.dp, bottom = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            DeviceRing(ringModel(d), Kinds.icon(d.kind), 64.dp, 0, Modifier.shared("ring-${d.id}"), data.signals[d.id], hero = true)
            Spacer(Modifier.width(14.dp))
            Column(Modifier.weight(1f)) {
                Text(
                    d.name, style = MaterialTheme.typography.titleLarge, color = if (d.online) c.text else c.muted,
                    maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.shared("name-${d.id}"),
                )
                Text(
                    pending?.let { p -> Actions.pendingVerb(p.action) + (p.atInstant?.let { " " + Format.clock(it) } ?: "") } ?: meta,
                    style = MaterialTheme.typography.bodySmall.merge(Tabular), color = if (pending != null) c.warn else c.muted,
                    maxLines = 2, overflow = TextOverflow.Ellipsis,
                )
                UpcomingLine(d)
            }
            val battery = Format.batteryLabel(d)
            if (battery.isNotEmpty()) Text(
                battery, style = MaterialTheme.typography.labelMedium.merge(Tabular),
                color = if (!d.online) c.faint else if (d.battery?.charging == true) c.live else batteryColor(d.battery),
                modifier = Modifier.padding(horizontal = 4.dp),
            )
            Glyph(R.drawable.ic_chevron_right, c.faint, 18.dp)
        }
        val buttons = buildList<@Composable (Modifier) -> Unit> {
            actions.forEach { a ->
                if (a == HomeGlance.CLIPBOARD) add { m ->
                    val key = MainViewModel.quickKey(QuickAction.SendClipboard)
                    val fb = data.feedback[key]
                    HeroButton(
                        "Clipboard", "Send clipboard to your PCs",
                        when (fb?.ok) { true -> R.drawable.ic_check; false -> R.drawable.ic_close; null -> R.drawable.ic_clipboard },
                        busy = key in data.busy, m,
                    ) { haptics.press(); cb.shortcuts.runQuick(QuickAction.SendClipboard) }
                } else add { m ->
                    val label = DeviceUi.label(d, a)
                    HeroButton(label, "$label ${d.name}", DeviceUi.icon(d, a), busy = false, m) { haptics.press(); cb.tiles.run(d, a) }
                }
            }
            // Offline: Wake when it can, and always a way to look again (the card must never be a dead end).
            if (!d.online) add { m ->
                HeroButton(
                    if (data.retrying) "Trying…" else "Retry", "Check again whether ${d.name} is online", R.drawable.ic_refresh,
                    busy = data.retrying, m, onClick = cb.refresh,
                )
            }
        }
        // Very large fonts: two buttons a row, so "Screen off" and "Clipboard" never break inside a word.
        val perRow = if (LocalDensity.current.fontScale > 1.5f) 2 else buttons.size.coerceAtLeast(1)
        Column(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            buttons.chunked(perRow).forEach { row ->
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    row.forEach { it(Modifier.weight(1f)) }
                    repeat(perRow - row.size) { Spacer(Modifier.weight(1f)) }
                }
            }
        }
    }
}

/** A big square-ish action: icon over a label, full 48 dp+ target, the label wraps to two lines with large fonts. */
@Composable
private fun HeroButton(label: String, description: String, icon: Int, busy: Boolean, modifier: Modifier, onClick: () -> Unit) {
    val c = Orbit.colors
    val skin = LocalHomeSkin.current
    val interaction = remember { MutableInteractionSource() }
    Column(
        modifier.heightIn(min = 76.dp).pressScale(interaction).clip(skin.inner).background(c.raised)
            .clickable(interaction, null, enabled = !busy, role = Role.Button, onClickLabel = label, onClick = onClick)
            .semantics(mergeDescendants = true) { contentDescription = description }
            .padding(horizontal = 4.dp, vertical = 12.dp),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center,
    ) {
        Box(Modifier.size(24.dp), contentAlignment = Alignment.Center) {
            if (busy) CircularProgressIndicator(Modifier.size(18.dp), color = c.muted, strokeWidth = 2.dp)
            else Glyph(icon, c.text, 22.dp)
        }
        Spacer(Modifier.height(6.dp))
        Text(label, style = MaterialTheme.typography.labelMedium, color = c.text, maxLines = 2, textAlign = TextAlign.Center, overflow = TextOverflow.Ellipsis)
    }
}

/**
 * One line of the devices list: ring, name and line, the battery as a number over a short bar, one button. Tap opens
 * it, long-press opens the radial menu.
 */
@Composable
private fun DeviceRow(d: Device, meta: String, signal: RingSignal?, notice: TileNotice?, isSelf: Boolean, cb: TileCallbacks) {
    val c = Orbit.colors
    val skin = LocalHomeSkin.current
    val haptics = rememberHaptics()
    val context = LocalContext.current
    var ringBox by remember { mutableStateOf<LayoutCoordinates?>(null) }
    val findHub = Tags.isFindHub(d)
    val tagIcon = remember(d.id) { OwnTags.iconOf(context, d) }
    val model = ringModel(d)
    val lit = model.online || findHub
    val primary = DeviceUi.primaryAction(d)

    Row(
        Modifier.fillMaxWidth().heightIn(min = skin.rowMin + 8.dp)
            .deviceGestures(d, cb) { ringBox?.takeIf { it.isAttached }?.boundsInRoot()?.center ?: Offset.Zero }
            .semantics {
                stateDescription = listOf(if (model.online) "online" else "offline", Format.batteryLabel(d).replace("%", " percent"))
                    .filter { it.isNotBlank() }.joinToString(", ")
            }
            .padding(start = skin.pad, end = 4.dp, top = 8.dp, bottom = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        DeviceRing(
            if (findHub) FIND_HUB_RING else model,
            tagIcon ?: Kinds.icon(d.kind), skin.ring, 0, Modifier.onGloballyPositioned { ringBox = it }.shared("ring-${d.id}"), signal,
        )
        Spacer(Modifier.width(14.dp))
        Column(Modifier.weight(1f)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    d.name, style = MaterialTheme.typography.titleSmall, color = if (lit) c.text else c.muted,
                    maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false).shared("name-${d.id}"),
                )
                if (isSelf) {
                    Spacer(Modifier.width(6.dp))
                    Glyph(R.drawable.ic_phone, c.faint, 12.dp, description = "This phone")
                }
            }
            Text(
                notice?.text ?: if (findHub) "In Find Hub" else meta, style = MaterialTheme.typography.bodySmall.merge(Tabular),
                color = if (notice?.warn == true) c.warn else c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            UpcomingLine(d)
        }
        val battery = Format.batteryLabel(d)
        if (battery.isNotEmpty()) {
            val color = when {
                !model.online -> c.faint
                d.battery?.charging == true -> c.live
                d.battery == null -> c.muted
                else -> batteryColor(d.battery)
            }
            Column(Modifier.padding(start = 8.dp).widthIn(min = 40.dp), horizontalAlignment = Alignment.End) {
                Text(battery, style = MaterialTheme.typography.labelMedium.merge(Tabular), color = color, maxLines = 1)
                d.battery?.let { b ->
                    Spacer(Modifier.height(4.dp))
                    BatteryBar(b.level, if (!model.online) c.offline else if (color == c.text) c.live else color, Modifier.width(40.dp))
                }
            }
        }
        val noticeAction = notice?.action
        when {
            noticeAction != null -> TextBtn(noticeAction.first, noticeAction.second, color = c.warn)
            findHub -> IconBtn(R.drawable.ic_radar, "Find ${d.name}", { haptics.press(); FindHub.open(context) }, tint = c.text)
            primary != null -> IconBtn(
                DeviceUi.icon(d, primary), "${DeviceUi.label(d, primary)} ${d.name}", { haptics.press(); cb.run(d, primary) },
                tint = if (signal?.pulse == RingPulse.Pending) c.muted else c.text,
            )
            else -> Spacer(Modifier.width(48.dp))
        }
    }
}

/** What one "Needs you" item says and the one button that deals with it. */
private class NoticeParts(val icon: Int, val title: String, val text: String, val action: String, val onAction: () -> Unit, val tint: Color)

@Composable
private fun noticeParts(a: HomeGlance.Attention, cb: HomeCallbacks): NoticeParts? {
    val c = Orbit.colors
    return when (a) {
        is HomeGlance.Attention.Questions -> {
            val m = a.first.msg
            val what = m.title.ifBlank { m.body.lineSequence().firstOrNull().orEmpty() }.take(80)
            NoticeParts(
                R.drawable.ic_sparkles, if (a.count == 1) "An agent is asking" else "${a.count} agent questions are waiting",
                listOf(what, a.first.pcName).filter { it.isNotBlank() }.joinToString(" · "), "Answer", cb.agents, c.accent,
            )
        }
        is HomeGlance.Attention.Pending -> {
            val p = a.device.pending ?: return null
            val at = p.atInstant?.let { " at " + Format.clock(it) } ?: ""
            NoticeParts(R.drawable.ic_power, "${a.device.name}: ${Actions.pendingVerb(p.action).lowercase()}$at", "Tap Cancel to keep it on",
                "Cancel", { cb.cancelPending(a.device) }, c.warn)
        }
        is HomeGlance.Attention.LeftBehind -> NoticeParts(
            R.drawable.ic_map_pin, "${a.device.name} left behind?", Format.lastSeen(a.device).ifEmpty { "Not connected" },
            "With me", { cb.withMe(a.device) }, c.warn,
        )
        is HomeGlance.Attention.LowBattery -> NoticeParts(
            R.drawable.ic_battery_low, "${a.device.name} is at ${a.level}%", "Charge it soon", "Open", { cb.tiles.open(a.device) }, c.warn,
        )
    }
}

/** "Needs you": one card per item, or on a board look two tiles per row (big fonts: one). */
@Composable
private fun NeedsList(attention: List<HomeGlance.Attention>, cb: HomeCallbacks) {
    val board = LocalHomeSkin.current.board && LocalDensity.current.fontScale <= 1.3f
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (!board) attention.forEach { a -> key(a.key) { noticeParts(a, cb)?.let { Notice(it) } } }
        else attention.chunked(2).forEach { row ->
            Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                row.forEach { a -> key(a.key) { noticeParts(a, cb)?.let { NoticeTile(it, Modifier.weight(1f).fillMaxHeight()) } } }
                if (row.size == 1) Spacer(Modifier.weight(1f))
            }
        }
    }
}

/** A "Needs you" item as a tile: mark, what happened, the button at the bottom. */
@Composable
private fun NoticeTile(n: NoticeParts, modifier: Modifier) {
    val c = Orbit.colors
    Column(modifier.tile().padding(start = 14.dp, end = 8.dp, top = 14.dp, bottom = 6.dp)) {
        // No weight here: a Column's intrinsic height counts every weighted child at the largest one's size per weight.
        Column(Modifier.semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }) {
            Glyph(n.icon, n.tint, 20.dp)
            Spacer(Modifier.height(10.dp))
            Text(n.title, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 3, overflow = TextOverflow.Ellipsis)
            if (n.text.isNotBlank()) Text(n.text, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        Spacer(Modifier.weight(1f))
        TextBtn(n.action, n.onAction, color = if (n.tint == c.warn) c.warn else c.text)
    }
}

/** A "Needs you" item as a card: what happened in a line, one button that deals with it. */
@Composable
private fun Notice(n: NoticeParts) {
    val c = Orbit.colors
    val skin = LocalHomeSkin.current
    Row(
        Modifier.fillMaxWidth().panel().padding(start = skin.pad, end = 8.dp, top = if (skin.compact) 8.dp else 12.dp, bottom = if (skin.compact) 8.dp else 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Glyph(n.icon, n.tint, 20.dp)
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f).semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }) {
            Text(n.title, style = MaterialTheme.typography.titleSmall, color = c.text)
            if (n.text.isNotBlank()) Text(n.text, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        Spacer(Modifier.width(8.dp))
        GhostButton(n.action, n.onAction)
    }
}
