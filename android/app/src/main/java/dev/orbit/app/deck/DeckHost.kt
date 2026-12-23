// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.deck

import android.content.Context
import android.net.Uri
import android.os.SystemClock
import dev.orbit.app.BuildConfig
import dev.orbit.app.agent.AgentInbox
import dev.orbit.app.data.FeatureSwitches
import dev.orbit.app.data.HomeCalls
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.PcCommands
import dev.orbit.app.lock.AppLock
import dev.orbit.app.service.OrbitPower
import dev.orbit.app.ui.HomeAccent
import dev.orbit.app.ui.HomeGlance
import dev.orbit.shared.AgentMsgs
import dev.orbit.shared.DeckGlance
import dev.orbit.app.ui.UiPrefs
import dev.orbit.shared.Actions
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Deck
import dev.orbit.shared.DeckAction
import dev.orbit.shared.DeckBuild
import dev.orbit.shared.DeckInput
import dev.orbit.shared.DeckResult
import dev.orbit.shared.DeckSnapshot
import dev.orbit.shared.Features
import dev.orbit.shared.HomeCommand
import dev.orbit.shared.HomeView
import dev.orbit.shared.MediaControl
import dev.orbit.shared.OrbitOff
import dev.orbit.shared.PcDeck
import dev.orbit.shared.Quick
import dev.orbit.shared.QuickAction
import dev.orbit.shared.RunCommands
import dev.orbit.shared.SmartHome
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull

/**
 * The Orbit app's side of the deck link (PROTOCOL 56), behind [DeckProvider]: builds the snapshot Orbit Launcher draws
 * from what the app already holds, runs the launcher's presses through the same repository, inbox and Home calls the
 * app's own screens use, and keeps all of it live only while a launcher says its deck is on screen ([watch]).
 * Nothing here opens a connection of its own, and nothing is fetched while nobody watches.
 */
internal object DeckHost {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val lock = Any()
    private var watchJob: Job? = null
    @Volatile private var watchUntil = 0L
    /** A protected device the deck warned about, and until when the same tap again turns it off (PROTOCOL 54.13). */
    @Volatile private var protectedAsk: Pair<String, Long>? = null
    private const val PROTECTED_AGAIN_MS = 8_000L
    /** Each PC's Home as last fetched while watched (PC id → view). */
    private val homes = MutableStateFlow<List<Pair<String, HomeView>>>(emptyList())
    /** Each online PC's agent limits and work as last fetched while watched (PC id → its answer). */
    internal val decks = MutableStateFlow<Map<String, PcDeck>>(emptyMap())
    private val poke = MutableSharedFlow<Unit>(extraBufferCapacity = 1)
    @Volatile private var lastJson: String? = null

    private class Now(val input: DeckInput, val pins: List<QuickAction>)

    /** What the app holds now, as the builder's input. Reads only; no request goes out. */
    private suspend fun now(ctx: Context): Now {
        FeatureSwitches.init(ctx)
        if (OrbitPower.isOff(ctx)) return Now(DeckInput(off = true), emptyList())
        val repo = OrbitRepository.get(ctx)
        val s = repo.settings.snapshot()
        val st = repo.state.value
        // The app lock covers the deck whenever it is on: a launcher can't tell whether Orbit was unlocked lately.
        val locked = s.appLock && AppLock.available(ctx)
        // The Quick row first, then the PC's multi-step shortcuts that aren't pinned.
        val pinned = repo.quickPins()
        // Then the commands saved on the PCs (PROTOCOL 57), as last heard while something watched.
        val commands = if (OrbitOff.off) emptyMap() else PcCommands.get(ctx).state.value.mapValues { it.value.commands }
        val saved = s.agents.flatMap { a -> commands[a.id].orEmpty().map { QuickAction.SavedCommand(a.id, it.id) } }
        val pins = (pinned + st.scenes.map { QuickAction.RunScene(it.id) } + saved).distinctBy { it.id }
        val accent = UiPrefs.get(ctx).homeLayout.value.accent.takeIf { it != HomeAccent.Mint }?.let { it.dark to it.light }
        // "At a glance" and "Needs you" by Home's own rules, so the launcher and Orbit never disagree.
        val inbox = if (Features.isOn(Features.AGENTS)) AgentInbox.get(ctx).state.value.items else emptyList()
        val waiting = dev.orbit.shared.AgentMsgs.waiting(inbox)
        val leftBehind = st.visible.filter { HomeGlance.isLeftBehind(it, st.selfId, s) }.map { it.id }.toSet()
        val attention = HomeGlance.attention(st.visible, st.selfId, waiting, leftBehind)
        val g = HomeGlance.glance(st.visible, st.selfId, attention.size, AgentMsgs.unread(inbox))
        val glance = DeckGlance(g.online, g.count, g.lowest?.name.orEmpty(), g.lowestLevel, g.needs, g.unread)
        val input = DeckInput(
            off = false, paired = s.agents.isNotEmpty(), locked = locked,
            devices = if (Features.isOn(Features.MEDIA)) st.devices else st.devices.map { it.copy(media = null) },
            scenes = st.scenes, pins = pins,
            needsAuth = { AppLock.needsQuickAuth(ctx, s, it, st.scenes) },
            iconName = { res -> runCatching { ctx.resources.getResourceEntryName(res) }.getOrDefault("") },
            agents = if (Features.isOn(Features.AGENTS)) AgentInbox.get(ctx).state.value.items else null,
            homes = if (Features.isOn(Features.HOME)) homes.value else emptyList(),
            commands = commands,
            accent = accent,
            glance = glance,
            needs = HomeGlance.deckNeeds(attention) { dev.orbit.shared.Format.clock(it) },
            decks = if (Features.isOn(Features.AGENTS)) decks.value else emptyMap(),
        )
        return Now(input, pins)
    }

    suspend fun snapshot(ctx: Context): DeckSnapshot = DeckBuild.snapshot(now(ctx).input)

    // ---- live only while watched ----

    /** A launcher's deck is on screen: live for [Deck.WATCH_MS] from now. Does nothing while Orbit is off. */
    fun watch(ctx: Context) {
        val app = ctx.applicationContext
        if (OrbitPower.isOff(app)) return
        synchronized(lock) {
            watchUntil = SystemClock.elapsedRealtime() + Deck.WATCH_MS
            if (watchJob?.isActive == true) return
            watchJob = scope.launch { live(app) }
        }
    }

    fun unwatch() {
        synchronized(lock) {
            watchUntil = 0
            watchJob?.cancel()
            watchJob = null
        }
    }

    private suspend fun live(ctx: Context) {
        val repo = OrbitRepository.get(ctx)
        val inbox = AgentInbox.get(ctx)
        repo.startLive()
        try {
            coroutineScope {
                val work = launch {
                    launch { repo.refreshLoop() }
                    launch {
                        while (true) {
                            if (!OrbitOff.off && Features.isOn(Features.AGENTS)) runCatching { inbox.refresh() }
                            delay(POLL_MS)
                        }
                    }
                    launch {
                        while (true) {
                            refreshHomes(ctx)
                            delay(POLL_MS)
                        }
                    }
                    launch { repo.homeChanged.collect { delay(400); refreshHomes(ctx) } }
                    // Saved commands: the lists, and how a run is going while one runs.
                    launch { PcCommands.get(ctx).follow() }
                    launch { PcCommands.get(ctx).state.collect { poke.tryEmit(Unit) } }
                    launch { repo.pcFeaturesOff.collect { refreshHomes(ctx) } }
                    launch { repo.state.collect { poke.tryEmit(Unit) } }
                    launch { inbox.state.collect { poke.tryEmit(Unit) } }
                    launch { homes.collect { poke.tryEmit(Unit) } }
                    // Limits and work: at once when a PC comes into reach, then every so often.
                    launch {
                        repo.state.map { st -> st.devices.filter { it.agent && it.online }.map { it.id }.toSet() }.distinctUntilChanged().collectLatest {
                            while (true) {
                                refreshDecks(ctx)
                                delay(DECK_POLL_MS)
                            }
                        }
                    }
                    launch { decks.collect { poke.tryEmit(Unit) } }
                    launch { OrbitPower.off.collect { poke.tryEmit(Unit) } }
                    // Settings (pins, the app lock, the accent) have no single flow: looked at every few seconds.
                    while (true) {
                        publish(ctx)
                        withTimeoutOrNull(SETTLE_MS) { poke.first() }
                        delay(120) // a burst of changes is one notification
                    }
                }
                while (SystemClock.elapsedRealtime() < watchUntil) delay(1000)
                work.cancel()
            }
        } finally {
            repo.stopLive()
        }
    }

    /** Tells the launcher's observer when the snapshot is not the one it has. */
    private suspend fun publish(ctx: Context) {
        val json = Deck.encode(snapshot(ctx))
        if (json == lastJson) return
        lastJson = json
        runCatching { ctx.contentResolver.notifyChange(Uri.parse(Deck.URI), null) }
    }

    /** Home of every paired PC in reach that offers it (its live config says so). */
    private suspend fun refreshHomes(ctx: Context) {
        val repo = OrbitRepository.get(ctx)
        if (OrbitOff.off || !Features.isOn(Features.HOME)) { homes.value = emptyList(); return }
        val st = repo.state.value
        val off = repo.pcFeaturesOff.value
        val pcs = repo.settings.snapshot().agents.map { it.id }.filter { id ->
            st.device(id)?.online == true && (SmartHome.offered(off[id]) || (BuildConfig.DEBUG && repo.demo?.home(id) != null))
        }
        val got = coroutineScope {
            pcs.map { id -> async { (HomeCalls(repo, id).state() as? ApiResult.Ok)?.value?.let { id to it } } }.awaitAll().filterNotNull()
        }
        // A PC that didn't answer this once keeps what it said; one that is gone or offers no Home is dropped.
        val kept = homes.value.filter { (id, _) -> id in pcs && got.none { it.first == id } }
        homes.value = (got + kept).sortedBy { pcs.indexOf(it.first) }
    }

    /** `GET /api/deck` of every paired PC in reach. One that doesn't know it (404: an older Orbit) has nothing to show. */
    private suspend fun refreshDecks(ctx: Context) {
        val repo = OrbitRepository.get(ctx)
        if (OrbitOff.off) { decks.value = emptyMap(); return }
        val st = repo.state.value
        val pcs = repo.settings.snapshot().agents.map { it.id }.filter { st.device(it)?.online == true }
        val demo = if (BuildConfig.DEBUG) repo.demo else null
        val got = coroutineScope {
            pcs.map { id -> async { id to (demo?.deck(id)?.let { ApiResult.Ok(it, 0) } ?: repo.agentClient(id, DECK_TIMEOUT_MS)?.deck()) } }.awaitAll()
        }
        decks.value = got.mapNotNull { (id, r) ->
            when {
                r is ApiResult.Ok -> id to r.value
                r is ApiResult.Err && r.code in 400..499 -> null
                else -> decks.value[id]?.let { id to it } // didn't answer this once: what it said still stands
            }
        }.toMap()
    }

    // ---- presses ----

    private fun no(message: String) = DeckResult(ok = false, message = message)
    private val inOrbit = DeckResult(ok = false, message = "Open Orbithread to finish this.", needsOrbit = true)

    /** Runs one press. Whatever it names is looked up among what the snapshot offered; anything else is refused. */
    suspend fun run(ctx: Context, a: DeckAction): DeckResult {
        if (!Deck.readable(a.v)) return no("Update Orbithread to use this deck.")
        val n = now(ctx)
        if (n.input.off) return no("${OrbitOff.MESSAGE}.")
        val repo = OrbitRepository.get(ctx)
        val st = repo.state.value
        val result = when (a.type) {
            Deck.QUICK -> {
                val q = DeckBuild.pin(a.id, n.pins) ?: return no("This shortcut is gone.")
                val info = Quick.describe(q, st.devices, st.scenes)
                when {
                    // A command that runs: its key opens it in Orbit, where its output is and it can be stopped.
                    q is QuickAction.SavedCommand && PcCommands.get(ctx).command(q.pcId, q.commandId)?.let(RunCommands::running) == true -> inOrbit
                    info.needsUi || n.input.needsAuth(q) -> inOrbit
                    !info.available -> no(info.subtitle.ifBlank { "Not available right now." })
                    else -> repo.runQuick(q).let { r ->
                        DeckResult(ok = r.ok, message = Deck.clip(r.message, 120), undo = r.undo.map { Deck.handle(DeckBuild.K_DEVICE, it) },
                            undoMs = if (r.undo.isEmpty()) 0 else Actions.UNDO_WINDOW_MS)
                    }
                }
            }
            Deck.UNDO -> {
                val ids = a.ids.mapNotNull { DeckBuild.device(it, st.devices)?.id }
                if (ids.isEmpty()) no("Nothing to undo.") else repo.cancelPending(ids).let { DeckResult(ok = it.ok, message = Deck.clip(it.message, 120)) }
            }
            Deck.MEDIA -> {
                val d = DeckBuild.device(a.id, DeckBuild.mediaDevices(n.input.devices)) ?: return no("Nothing is playing there now.")
                if (a.arg !in MEDIA_ACTIONS) return no("Not a media control.")
                repo.mediaControl(d.id, a.arg).let { DeckResult(ok = it.ok, message = if (it.ok) "" else Deck.clip(it.message, 120)) }
            }
            Deck.VOLUME -> {
                val d = DeckBuild.device(a.id, DeckBuild.volumeDevices(st.devices)) ?: return no("That PC isn't in reach.")
                val level = a.value ?: return no("No volume given.")
                repo.runAction(d.id, Actions.VOLUME_SET, 0, level).let { DeckResult(ok = it.ok, message = if (it.ok) "" else Deck.clip(it.message, 120)) }
            }
            Deck.HOME_DEVICE -> {
                if (n.input.locked) return inOrbit
                val (pc, d) = DeckBuild.homeDevice(a.id, n.input.homes) ?: return no("That device is gone.")
                if (a.on == null && a.value == null) return no("Nothing to change.")
                // A protected device warns first: the same off tap again within PROTECTED_AGAIN_MS turns it off anyway.
                val again = protectedAsk?.let { (id, until) -> id == a.id && SystemClock.elapsedRealtime() < until } == true
                val cmd = HomeCommand(on = a.on, brightness = a.value?.coerceIn(1, 100), confirm = if (again && a.on == false) true else null)
                val warn = { protectedAsk = a.id to SystemClock.elapsedRealtime() + PROTECTED_AGAIN_MS
                    no(Deck.clip("${SmartHome.protectedTitle(d)}. Tap again to turn it off anyway.", 120)) }
                if (SmartHome.needsConfirm(d, cmd)) return warn()
                protectedAsk = null
                putHome(pc, d.id) { HomeCalls.optimistic(it, cmd) }
                when (val r = HomeCalls(repo, pc).control(d.id, cmd)) {
                    null -> no("${d.name}: its PC isn't paired any more.")
                    is ApiResult.Ok -> { putHome(pc, d.id) { it.copy(state = r.value) }; DeckResult(ok = true) }
                    is ApiResult.Err -> {
                        scope.launch { refreshHomes(ctx) }
                        if (SmartHome.protectedRefusal(r.code, r.message) && cmd.confirm != true) warn()
                        else no(Deck.clip("${d.name}: ${HomeCalls.explain(r, null)}", 120))
                    }
                }
            }
            Deck.HOME_SCENE -> {
                if (n.input.locked) return inOrbit
                val (pc, s) = DeckBuild.homeScene(a.id, n.input.homes) ?: return no("That scene is gone.")
                val r = HomeCalls(repo, pc).scene(s.id) ?: return no("${s.name}: its PC isn't paired any more.")
                scope.launch { delay(800); refreshHomes(ctx) }
                HomeCalls.sceneProblem(r)?.let { no(Deck.clip("${s.name}: $it", 120)) } ?: DeckResult(ok = true, message = "${Deck.clip(s.name, 40)}: done")
            }
            Deck.AGENT_ANSWER, Deck.AGENT_DISMISS -> {
                if (n.input.locked) return inOrbit
                val inbox = AgentInbox.get(ctx)
                val item = DeckBuild.agent(a.id, n.input.agents.orEmpty()) ?: return no("This question is closed.")
                if (a.type == Deck.AGENT_DISMISS) inbox.dismiss(item)?.let { no(Deck.clip(it, 160)) } ?: DeckResult(ok = true, message = "Dismissed")
                else {
                    val answer = DeckBuild.answer(item, a.value) ?: return no("Choose one of the answers.")
                    inbox.answer(item, answer)?.let { no(Deck.clip(it, 160)) } ?: DeckResult(ok = true, message = "Answered “${Deck.clip(answer, 40)}”")
                }
            }
            Deck.REFRESH -> {
                coroutineScope {
                    launch { repo.refresh(manual = true) }
                    launch { if (Features.isOn(Features.AGENTS)) runCatching { AgentInbox.get(ctx).refresh() } }
                }
                refreshHomes(ctx)
                DeckResult(ok = true)
            }
            else -> no("Not a deck action.")
        }
        poke.tryEmit(Unit)
        if (synchronized(lock) { watchJob?.isActive != true }) publish(ctx)
        return result
    }

    private fun putHome(pc: String, deviceId: String, change: (dev.orbit.shared.HomeDevice) -> dev.orbit.shared.HomeDevice) {
        homes.value = homes.value.map { (id, v) ->
            if (id != pc) id to v else id to v.copy(devices = v.devices.map { if (it.id == deviceId) change(it) else it })
        }
    }

    /** The shortcut or open question behind [handle], for [DeckFinishActivity]: a Quick id, or an agent message key. */
    suspend fun finish(ctx: Context, handle: String): Pair<String?, String?> {
        val n = now(ctx)
        val quick = DeckBuild.pin(handle, n.pins)?.id
        val items = AgentInbox.get(ctx).state.value.items
        val agent = if (quick == null) (DeckBuild.agent(handle, items) ?: DeckBuild.report(handle, items))?.key else null
        return quick to agent
    }

    private val MEDIA_ACTIONS = setOf(MediaControl.PLAY_PAUSE, MediaControl.NEXT, MediaControl.PREVIOUS)
    private const val POLL_MS = 10_000L
    private const val SETTLE_MS = 5_000L
    private const val DECK_POLL_MS = 15_000L
    private const val DECK_TIMEOUT_MS = 6000
}
