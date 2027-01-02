// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.data

import android.content.Context
import androidx.core.content.edit
import dev.orbit.app.BuildConfig
import dev.orbit.app.find.AccessoryRinger
import dev.orbit.app.find.LastSeen
import dev.orbit.app.find.Locator
import dev.orbit.app.find.Ringer
import dev.orbit.app.link.Links
import dev.orbit.app.media.PhoneMedia
import dev.orbit.app.msg.Messenger
import dev.orbit.app.notify.BatteryAlerts
import dev.orbit.app.sync.BatteryCollector
import dev.orbit.app.sync.BluetoothCollector
import dev.orbit.app.sync.NetworkCollector
import dev.orbit.app.sync.TcpProbe
import dev.orbit.app.tel.CallActions
import dev.orbit.app.tel.CallSurface
import dev.orbit.app.tel.RemoteCalls
import dev.orbit.app.tel.Tel
import dev.orbit.shared.Away
import dev.orbit.shared.LanPairCode
import dev.orbit.shared.PhoneScope
import dev.orbit.app.widget.Widgets
import dev.orbit.shared.Accessory
import dev.orbit.shared.ActionEvent
import dev.orbit.shared.ActionResult
import dev.orbit.shared.CallActionBody
import dev.orbit.shared.CallBody
import dev.orbit.shared.CallBook
import dev.orbit.shared.CallInfo
import dev.orbit.shared.LiveConfig
import dev.orbit.shared.LiveMerge
import dev.orbit.shared.LiveMsg
import dev.orbit.shared.Modules
import dev.orbit.shared.Parked
import dev.orbit.shared.Actions
import dev.orbit.shared.ApiResult
import dev.orbit.shared.AudioOutputs
import dev.orbit.shared.Device
import dev.orbit.shared.Devices
import dev.orbit.shared.Kinds
import dev.orbit.shared.MediaControl
import dev.orbit.shared.Msgs
import dev.orbit.shared.OrbitApi
import dev.orbit.shared.PairInfo
import dev.orbit.shared.PairRequest
import dev.orbit.shared.PeerLinks
import dev.orbit.shared.Transport
import dev.orbit.shared.Ping
import dev.orbit.shared.Quick
import dev.orbit.shared.QuickAction
import dev.orbit.shared.Usage
import dev.orbit.shared.Tailnet
import dev.orbit.shared.Report
import dev.orbit.shared.RingBody
import dev.orbit.shared.Scene
import dev.orbit.shared.SceneRunResult
import dev.orbit.shared.Scenes
import dev.orbit.shared.Times
import dev.orbit.shared.Wol
import dev.orbit.shared.decodeJsonOrNull
import dev.orbit.shared.encodeJson
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.File

/**
 * Process-wide engine of the phone app: owns [state], runs the PROTOCOL section 8 refresh, actions and pairing.
 * Get it with [OrbitRepository.get]; widgets that must not touch the network use [cachedState].
 */
class OrbitRepository private constructor(private val app: Context) {
    val settings: OrbitSettings = OrbitSettings.get(app)
    /** Transport selection per agent (PROTOCOL 20.4): Tailscale → home network → Bluetooth. */
    val links = Links(app, settings)
    /** Direct phone ↔ phone link (docs/PHONE-LINK.md): paired phones as live devices, controls, relay fallback. */
    val phoneLink = dev.orbit.app.phonelink.PhoneLink.get(app)

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val _state = MutableStateFlow(readCache(app))
    val state: StateFlow<OrbitState> = _state.asStateFlow()

    private val lock = Any()
    private var inflight: Deferred<OrbitState>? = null
    /** [inflight] was started by the user (manual): another manual caller shares it, a background one too. */
    private var inflightManual = false
    @Volatile private var forcePublish = false
    private var lastWidgetFp: String? = null
    private var lastWidgetAt = 0L
    @Volatile private var scenesAt = 0L
    /** agentId → elapsed ms of the last `GET /api/status` (connection details, PROTOCOL 20.3). */
    private val statusAt = java.util.concurrent.ConcurrentHashMap<String, Long>()
    /** agentId → hash of the media art it last accepted (PROTOCOL 22.1: art is sent only when it changed). */
    private val artSent = java.util.concurrent.ConcurrentHashMap<String, Int>()
    /**
     * Phone-local edits (elapsed ms when made): a refresh that started before an edit re-applies it to its result,
     * so a hide / unhide / removal during an in-flight refresh is not overwritten by it.
     */
    private val hiddenEdits = java.util.concurrent.ConcurrentHashMap<String, Pair<Boolean, Long>>()
    private val removedAt = java.util.concurrent.ConcurrentHashMap<String, Long>()
    private var mediaJob: Job? = null
    private var mediaDirty = false
    @Volatile private var mediaPushedAt = 0L

    /**
     * Debug builds only: canned devices and fake action results for screen recordings, set by `src/debug` DemoMode
     * (`adb shell am broadcast -n dev.orbit/dev.orbit.app.demo.DemoReceiver --es op on`). Nothing in `src/main`
     * sets it and every read is behind [BuildConfig.DEBUG], so release builds never reach it.
     */
    interface Demo {
        suspend fun state(): OrbitState
        suspend fun action(deviceId: String, action: String, delaySec: Int, value: Int?): ActionOutcome
        suspend fun scene(sceneId: String): ActionOutcome
        /** Phone-link controls on a demo phone (PHONE-LINK 3). */
        suspend fun phoneAction(deviceId: String, req: dev.orbit.shared.ActionRequest): ActionOutcome =
            action(deviceId, req.action, 0, req.value)
        /** A demo PC's Home (PROTOCOL 54); null = it has none, ask the PC. */
        suspend fun home(pcId: String): dev.orbit.shared.HomeView? = null
        suspend fun homeControl(pcId: String, deviceId: String, cmd: dev.orbit.shared.HomeCommand): dev.orbit.shared.HomeDeviceState? = null
        /** Saved commands (PROTOCOL 57) of [pcId]; null = this PC has none in the demo. */
        suspend fun commands(pcId: String): dev.orbit.shared.PhoneCommandList? = null
        suspend fun commandRun(pcId: String, commandId: String): dev.orbit.shared.CommandRun? = null
        suspend fun commandState(pcId: String, runId: String): dev.orbit.shared.CommandRun? = null
        suspend fun commandStop(pcId: String, runId: String): Boolean = false
        /** Agent limits and work (PROTOCOL 60) of [pcId], and one frame of its sound levels; null = none in the demo. */
        suspend fun deck(pcId: String): dev.orbit.shared.PcDeck? = null
        fun bands(pcId: String): String? = null
    }

    @Volatile var demo: Demo? = null

    // --- v3 live state (docs/V3-API.md) ---

    private val _actionEvents = MutableSharedFlow<ActionEvent>(extraBufferCapacity = 64)
    /**
     * Action lifecycle events (V3-API 2): `pending → done | failed`, from the PCs' event streams (any client's actions)
     * and, for actions started here with an id, from the request's own result when no stream reported it first.
     */
    val actionEvents: SharedFlow<ActionEvent> = _actionEvents.asSharedFlow()

    private val callBook = CallBook()
    private val _calls = MutableStateFlow<List<CallInfo>>(emptyList())
    /**
     * Calls on the user's phones — this one and the others — merged from the PCs' event streams, the other phones'
     * `call` Msgs and this phone's own call state. Ringing first. `ended` stays for ~2 s, then the call disappears.
     */
    val calls: StateFlow<List<CallInfo>> = _calls.asStateFlow()

    /**
     * Each PC's last-known Labs switch, kept across restarts: a cold start (Quick tile, widget, notification) opens the
     * screen viewer before any PC's live config has arrived, which would otherwise read as "off".
     */
    private val labsPrefs = app.getSharedPreferences("orbit_labs", Context.MODE_PRIVATE)
    private val labsByAgent = java.util.concurrent.ConcurrentHashMap<String, Boolean>(
        labsPrefs.all.mapNotNull { (k, v) -> (v as? Boolean)?.let { k to it } }.toMap())
    private val _labsScreen = MutableStateFlow(labsByAgent.values.any { it })
    /** Labs: screen view/control is on on at least one paired PC (V3-API 5; off by default; last known until it answers). */
    val labsScreen: StateFlow<Boolean> = _labsScreen.asStateFlow()

    private val _pcOff = MutableStateFlow<Map<String, Set<String>>>(emptyMap())
    /** Each PC's features that are off there (its live config's `offFeatures`), once heard while the app is visible. */
    val pcFeaturesOff: StateFlow<Map<String, Set<String>>> = _pcOff.asStateFlow()

    private val _pcOn = MutableStateFlow<Map<String, Set<String>>>(emptyMap())
    /** Each PC's features that are on there (its live config's `onFeatures`), once heard; none for a PC that doesn't say. */
    val pcFeaturesOn: StateFlow<Map<String, Set<String>>> = _pcOn.asStateFlow()

    private val _homeChanged = MutableSharedFlow<String>(extraBufferCapacity = 16)
    /** A PC whose Home changed (its "home" event, PROTOCOL 54): an open Home screen of that PC refetches. */
    val homeChanged: SharedFlow<String> = _homeChanged.asSharedFlow()

    private val _modules = MutableStateFlow<Set<String>>(emptySet())
    /** Modules switched on on this phone ([Modules] ids: calls, notifications, remote). */
    val modules: StateFlow<Set<String>> = _modules.asStateFlow()

    private val _live = MutableStateFlow<Set<String>>(emptySet())
    /** Paired PCs whose event stream is connected right now (got `hello`). */
    val liveAgents: StateFlow<Set<String>> = _live.asStateFlow()

    /** Latest device list per agent: from the last refresh, then replaced by its event stream ([LiveReply.at]). */
    private class LiveReply(val reply: Devices.AgentReply, val at: Long)
    private val replies = java.util.concurrent.ConcurrentHashMap<String, LiveReply>()
    private val liveEvents = Channel<Pair<String, LiveMsg>>(Channel.BUFFERED)
    private var liveJob: Job? = null
    private var liveHolders = 0
    /** actionId → elapsed ms it finished (an event stream said done/failed): the request result isn't repeated. */
    private val finishedActions = java.util.concurrent.ConcurrentHashMap<String, Long>()
    private var callTimer: Job? = null

    init {
        scope.launch { settings.data.map { it.modules }.distinctUntilChanged().collect { _modules.value = it } }
        scope.launch {
            val selfId = settings.phoneId()
            combine(_calls, _modules) { c, m -> c to (Modules.CALLS in m) }.collect { (c, on) ->
                safely { CallSurface.sync(app, c, selfId, on) }
            }
        }
        scope.launch { for ((agentId, msg) in liveEvents) safely { onLive(agentId, msg) } }
        phoneLink.onDevices = { scope.launch { safely { remergePhones() } } }
        phoneLink.onAction = { e, fromStream -> emitActionEvent(e, fromStream) }
    }

    /**
     * Fire-and-forget [runAction]: emits `pending` on [actionEvents] at once, sends [actionId] to the PC (its stream
     * reports the outcome), and emits `done` / `failed` from the request's result if no stream did. Shutdown /
     * restart go out with the v2 Undo delay ([Actions.UNDO_DELAY_SEC]; `undoUntil` set). Confirmation and app-lock
     * auth are the caller's.
     */
    fun runAction(deviceId: String, action: String, actionId: String) {
        val delaySec = if (Actions.isUndoable(action)) Actions.UNDO_DELAY_SEC else 0
        val undoUntil = if (delaySec > 0) System.currentTimeMillis() + delaySec * 1000L else null
        _actionEvents.tryEmit(ActionEvent(actionId, deviceId, action, ActionEvent.STATE_PENDING, null, null, undoUntil))
        scope.launch {
            val r = try {
                runAction(deviceId, action, delaySec, null, actionId)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                ActionOutcome(false, e.message ?: "Failed")
            }
            if (finishedActions.remove(actionId) != null) return@launch
            _actionEvents.tryEmit(ActionEvent(actionId, deviceId, action,
                if (r.ok) ActionEvent.STATE_DONE else ActionEvent.STATE_FAILED,
                r.message.takeIf { r.ok }, r.message.takeIf { !r.ok }, undoUntil.takeIf { r.ok }))
            safely { recordUsage(deviceId, action) }
        }
    }

    /**
     * Call control (V3-API 4) on phone [phoneId] — this phone or another of the user's: answer | decline | hangup,
     * straight to the phone (calls are always answered on the phone). Failures arrive on [actionEvents] as `failed`
     * with action "call_<action>".
     */
    fun callAction(phoneId: String, action: String) {
        scope.launch {
            val r = try { callActionNow(phoneId, action) } catch (e: CancellationException) { throw e } catch (e: Exception) {
                ActionOutcome(false, e.message ?: "Failed")
            }
            if (!r.ok) _actionEvents.tryEmit(ActionEvent("call:$phoneId:$action", phoneId, "call_$action",
                ActionEvent.STATE_FAILED, null, r.message, null))
        }
    }

    suspend fun callActionNow(phoneId: String, action: String): ActionOutcome {
        val selfId = settings.phoneId()
        val call = _calls.value.firstOrNull { it.phoneId == phoneId }
        return when (action) {
            Msgs.CALL_ANSWER, Msgs.CALL_DECLINE, Msgs.CALL_HANGUP -> {
                noteCallAction(phoneId, action)
                if (phoneId == selfId) {
                    val err = CallActions.runLocal(app, CallActionBody(call?.callId?.ifBlank { null }, action))
                    if (err == null) ActionOutcome(true, "Done") else ActionOutcome(false, err)
                } else {
                    val name = call?.phoneName ?: _state.value.device(phoneId)?.name ?: "your phone"
                    RemoteCalls.act(app, phoneId, name, call?.callId, action)
                }
            }
            else -> ActionOutcome(false, "Unknown call action $action")
        }
    }

    /** Optimistic call state for a button just pressed (the phone / PCs confirm moments later). */
    fun noteCallAction(phoneId: String, action: String) {
        val cur = _calls.value.firstOrNull { it.phoneId == phoneId } ?: return
        val next = when (action) {
            Msgs.CALL_ANSWER -> if (cur.ringing) cur.copy(state = CallInfo.STATE_ANSWERING) else return
            Msgs.CALL_DECLINE, Msgs.CALL_HANGUP -> cur.copy(state = CallInfo.STATE_ENDED)
            else -> return
        }
        putCall(SRC_LOCAL, next)
    }

    /** This phone's own call state (CallWatcher), before it goes out as a `call` Msg. */
    suspend fun reportOwnCall(b: CallBody) {
        val now = System.currentTimeMillis()
        putCall(SRC_SELF, CallBook.fromMsg(settings.phoneId(), settings.snapshot().phoneName, b, now))
    }

    /** A `call` Msg from another of the user's phones (PROTOCOL 14). */
    fun reportCallMsg(phoneId: String, phoneName: String, b: CallBody) {
        putCall("msg:$phoneId", CallBook.fromMsg(phoneId, phoneName, b, System.currentTimeMillis()))
    }

    private fun putCall(source: String, c: CallInfo) {
        if (callBook.put(source, c, System.currentTimeMillis())) publishCalls()
    }

    private fun publishCalls() {
        val now = System.currentTimeMillis()
        _calls.value = callBook.list(now)
        // Wake up when the next entry expires (an ended call fading out, a ringing call nobody ended).
        val wait = callBook.nextExpiry(now) ?: return
        synchronized(lock) {
            callTimer?.cancel()
            callTimer = scope.launch { delay(wait + 50); publishCalls() }
        }
    }

    /**
     * Subscribe to `GET /api/events` of every paired PC while someone holds it (the app is visible: the process
     * lifecycle in OrbitApp holds it; a screen may hold it too). Reference-counted: each [startLive] needs a [stopLive].
     * The background service keeps the inbox long poll either way.
     */
    fun startLive() {
        synchronized(lock) {
            liveHolders++
            if (liveJob?.isActive == true || dev.orbit.shared.OrbitOff.off) return
            liveJob = scope.launch { superviseLive() }
            phoneLink.startLive()
        }
    }

    fun stopLive() {
        synchronized(lock) {
            liveHolders = (liveHolders - 1).coerceAtLeast(0)
            if (liveHolders > 0) return
            liveJob?.cancel()
            liveJob = null
            phoneLink.stopLive()
        }
    }

    /** Turn Orbit off: the streams close; the holders are kept so [resumeLive] reopens them for a visible app. */
    fun pauseLive() {
        synchronized(lock) {
            liveJob?.cancel()
            liveJob = null
            phoneLink.stopLive()
        }
    }

    /** Turn Orbit on: the streams open again while someone holds them. */
    fun resumeLive() {
        synchronized(lock) {
            if (liveHolders == 0 || liveJob?.isActive == true || dev.orbit.shared.OrbitOff.off) return
            liveJob = scope.launch { superviseLive() }
            phoneLink.startLive()
        }
    }

    /**
     * Turn Orbit off (PROTOCOL 11.1): one short report with `off` to every paired PC at once, so they show this phone
     * as off now; at most [dev.orbit.shared.OrbitOff.GOODBYE_MS] in all, not over Bluetooth, never retried. The only
     * request that passes the gate while off.
     */
    suspend fun sayOff() {
        val s = settings.snapshot()
        if (s.agents.isEmpty()) return
        val kind = if (app.resources.configuration.smallestScreenWidthDp >= 600) "tablet" else "phone"
        val bye = dev.orbit.shared.OrbitOff.goodbye(settings.phoneId(), s.phoneName, kind, appVersion)
        val ms = dev.orbit.shared.OrbitOff.GOODBYE_MS
        withContext(dev.orbit.shared.OrbitOff.Bypass) {
            kotlinx.coroutines.withTimeoutOrNull(ms.toLong()) {
                coroutineScope { s.agents.forEach { a -> launch { runCatching { callAgent(a, s, ms, noBluetooth = true) { report(bye) } } } } }
            }
        }
    }

    /** One stream per paired PC; restarted when the paired set changes. */
    private suspend fun superviseLive() {
        try {
            settings.data.map { s -> s.agents.map { it.id }.toSet() }.distinctUntilChanged().collectLatest { ids ->
                coroutineScope { for (id in ids) launch { agentStream(id) } }
            }
        } finally {
            // Calls it reported are kept: they expire on their own, and the phones' own `call` Msgs (inbox) keep them
            // current in the background. Dropping them here would cancel and re-alert the call notification.
            _live.value = emptySet()
        }
    }

    /** `GET /api/events` of [agentId] with reconnect back-off 1 → 2 → 5 → 10 s (reset after a `hello`). */
    private suspend fun agentStream(agentId: String) {
        var step = 0
        try {
            while (true) {
                val s = settings.snapshot()
                val a = s.agent(agentId) ?: return
                val token = s.tokenFor(a) ?: return
                val api = links.client(a, s, token, ACTION_TIMEOUT)
                var hello = false
                // Bluetooth (parked) is too narrow for a stream that stays open; the refresh covers that case.
                val r: ApiResult<Unit>? = if (api != null && links.current(agentId) != Transport.BLUETOOTH) {
                    api.events { ev ->
                        val msg = LiveMsg.parse(ev) ?: return@events
                        if (msg is LiveMsg.Hello) hello = true
                        liveEvents.trySend(agentId to msg)
                    }
                } else null
                if (hello) {
                    step = 0
                    _live.update { it - agentId }
                }
                val wait = if (r is ApiResult.Err && (r.code == 404 || r.code == 401 || r.code == 403)) OLD_AGENT_RETRY_MS
                else LIVE_BACKOFF_MS[step.coerceAtMost(LIVE_BACKOFF_MS.lastIndex)]
                step++
                delay(wait)
            }
        } finally {
            _live.update { it - agentId }
        }
    }

    /** Applies one event of [agentId]'s stream (single consumer: events are applied in order). */
    private suspend fun onLive(agentId: String, msg: LiveMsg) {
        val now = System.currentTimeMillis()
        when (msg) {
            is LiveMsg.Hello -> {
                _live.update { it + agentId }
                msg.devices?.let { applyLiveDevices(agentId, it) }
                if (callBook.replaceFrom(agentId, msg.calls.orEmpty(), now)) publishCalls()
                msg.config?.let { applyConfig(agentId, it) }
            }
            is LiveMsg.DeviceList -> applyLiveDevices(agentId, msg.devices)
            is LiveMsg.Action -> {
                val e = msg.event
                if (!e.pending) {
                    finishedActions[e.actionId] = android.os.SystemClock.elapsedRealtime()
                    if (finishedActions.size > 256) {
                        val cut = android.os.SystemClock.elapsedRealtime() - 10 * 60_000L
                        finishedActions.values.removeIf { it < cut }
                    }
                }
                _actionEvents.emit(e)
                if (!e.pending) scope.launch { delay(1500); refresh() } // power state (sleep, shutdown) settles
            }
            is LiveMsg.Call -> if (callBook.put(agentId, msg.call, now)) publishCalls()
            is LiveMsg.Calls -> if (callBook.replaceFrom(agentId, msg.calls, now)) publishCalls()
            is LiveMsg.Config -> applyConfig(agentId, msg.config)
            is LiveMsg.Notify -> Unit // mirrored notifications arrive through the inbox (PROTOCOL 13)
            // A note changed on that PC: the copy syncs, so an open note, checklist and the Notes list show it.
            LiveMsg.Vault -> dev.orbit.app.notes.NotesVault.get(app).onPcChanged(agentId)
            LiveMsg.Home -> _homeChanged.tryEmit(agentId)
        }
    }

    private fun applyConfig(agentId: String, c: LiveConfig) {
        c.offFeatures?.let { off -> _pcOff.update { it + (agentId to off) } }
        c.onFeatures?.let { on -> _pcOn.update { it + (agentId to on) } }
        c.labsScreen?.let { on ->
            if (labsByAgent.put(agentId, on) != on) labsPrefs.edit { putBoolean(agentId, on) }
        }
        _labsScreen.value = labsByAgent.values.any { it }
    }

    /** A live `devices` list from [agentId] merged into [state] like a refresh would (PROTOCOL 8). */
    private suspend fun applyLiveDevices(agentId: String, devices: List<Device>) {
        if (BuildConfig.DEBUG && demo != null) return
        val prev = replies[agentId]?.reply
        replies[agentId] = LiveReply(Devices.AgentReply(agentId, devices.take(MAX_DEVICES), prev?.latencyMs), android.os.SystemClock.elapsedRealtime())
        val s = settings.snapshot()
        val paired = s.agents.associate { it.id to it.name }
        var result = _state.value
        _state.update { st ->
            if (st.selfId.isEmpty()) return@update st
            st.copy(devices = phoneLink.decorate(LiveMerge.devices(st.devices, st.selfId, liveRepliesFor(s), paired, s.hiddenIds,
                phoneLink.knownPhones()), st.selfId, s.hiddenIds)).withCounts()
                .also { result = it }
        }
        writeCache(app, result)
        publish(result, false)
    }

    /**
     * Find my devices: each paired PC's own last device list (one PC that may not send this phone positions, or an
     * older reply, must not hide where another PC saw a device), and whether any paired PC answered [st]'s refresh.
     */
    suspend fun findSources(st: OrbitState): Pair<List<List<Device>>, Boolean> {
        val s = settings.snapshot()
        val reached = s.agents.isNotEmpty() && s.agents.any { it.id !in st.agentErrors }
        return liveRepliesFor(s).map { it.devices } to reached
    }

    /** Whether this phone is paired with any PC. */
    suspend fun hasPcs(): Boolean = settings.snapshot().agents.isNotEmpty()

    /** Stored replies of agents that are still paired. */
    private fun liveRepliesFor(s: SettingsData): List<Devices.AgentReply> =
        replies.filterKeys { s.isPaired(it) }.values.map { it.reply }

    /** Modules (REDESIGN §3): on / off. Ask for [permissionsFor] before turning one on. */
    suspend fun setModule(module: String, on: Boolean) {
        settings.setModule(module, on)
        if (module == Modules.CALLS) dev.orbit.app.service.OrbitService.ensureRunning(app) // starts / stops the call watcher
        scope.launch { refreshAfterChange() } // report `telephony` (or stop)
    }

    /**
     * Runtime permissions turning [module] on asks for on this Android version, in one step (PermFeatures: Calls asks
     * for calls and texts only; contact names and Bluetooth are asked by what uses them). The caller filters what is
     * granted already. Notifications also need notification access, a settings screen, not a runtime permission: see
     * [notificationAccessGranted].
     */
    fun permissionsFor(module: String): List<String> = when (module) {
        Modules.CALLS -> dev.orbit.shared.PermFeatures.enablePermissions(dev.orbit.shared.PermFeatures.CALLS, android.os.Build.VERSION.SDK_INT)
        Modules.NOTIFICATIONS ->
            dev.orbit.shared.PermFeatures.enablePermissions(dev.orbit.shared.PermFeatures.NOTIFICATION_MIRROR, android.os.Build.VERSION.SDK_INT)
        else -> emptyList()
    }

    /** [permissionsFor] minus what is granted already. */
    fun missingPermissionsFor(module: String): List<String> =
        permissionsFor(module).filterNot { dev.orbit.app.sync.granted(app, it) }

    /** Orbit has notification access (needed by the Notifications module to read this phone's notifications). */
    fun notificationAccessGranted(): Boolean =
        androidx.core.app.NotificationManagerCompat.getEnabledListenerPackages(app).contains(app.packageName)

    /** v3, once per install: modules the user had set up in v2 turn on (OrbitApp). */
    suspend fun migrateModules() {
        settings.migrateModules(
            telephonyGranted = Tel.hasFeature(app) && dev.orbit.app.sync.granted(app, android.Manifest.permission.READ_PHONE_STATE),
            listenerEnabled = notificationAccessGranted(),
        )
    }

    /**
     * Collect own status → report to every agent → fetch devices → merge → cache → widgets.
     * Single-flight: concurrent callers share one run. [manual] (refresh button) asks agents to
     * re-poll peers (`refresh=1`) and always updates widgets. Never throws.
     */
    suspend fun refresh(manual: Boolean = false): OrbitState {
        if (dev.orbit.shared.OrbitOff.off) return _state.value // Turn Orbit off: nothing is reported or fetched
        if (BuildConfig.DEBUG) demo?.let { d ->
            val st = d.state()
            _state.value = st
            writeCache(app, st)
            publish(st, manual)
            return st
        }
        if (manual) {
            // The user asked (Retry, a settings change): every transport gets a fresh try, and a background refresh
            // that started before the tap is not the answer to it. Joining that one made Retry look dead.
            links.forgetRoutes()
            while (true) {
                val running = synchronized(lock) { inflight?.takeIf { it.isActive && !inflightManual } } ?: break
                runCatching { running.await() }
            }
        }
        val job = synchronized(lock) {
            if (manual) forcePublish = true
            inflight?.takeIf { it.isActive } ?: scope.async { runRefresh(manual) }.also { inflight = it; inflightManual = manual }
        }
        return job.await()
    }

    /** Refresh every [intervalMs] while the caller is active (app in foreground: `repeatOnLifecycle(STARTED)`). */
    suspend fun refreshLoop(intervalMs: Long = 10_000): Nothing {
        while (true) {
            refresh()
            // v3: with every paired PC's event stream connected, device changes arrive live; the refresh only has to
            // report this phone's own status, so it runs less often.
            val paired = settings.snapshot().agents.map { it.id }
            val allLive = paired.isNotEmpty() && _live.value.containsAll(paired)
            // Orbit power saver (PROTOCOL 18): this phone's switch, Battery Saver, or a PC's: refresh less often
            delay(dev.orbit.shared.PhoneSaver.refreshMs(if (allLive) maxOf(intervalMs, LIVE_REFRESH_MS) else intervalMs, saverNow()))
        }
    }

    /** Works out Orbit power saver on this phone again (PhoneSaver) from its switches and the PCs' state. */
    fun saverNow(): Boolean {
        val prefs = dev.orbit.app.ui.UiPrefs.get(app)
        val pm = app.getSystemService(android.os.PowerManager::class.java)
        return dev.orbit.shared.PhoneSaver.update(prefs.saver.value, prefs.saverFollow.value, pm?.isPowerSaveMode == true, _state.value.devices)
    }

    /**
     * Something this phone reports changed (Control from your PC turned on or off, CTRL-CONTRACT 2): report again now,
     * after a refresh already running (it may have built its report before the change).
     */
    suspend fun reportSoon(): OrbitState {
        synchronized(lock) { inflight }?.let { runCatching { it.await() } }
        return refresh()
    }

    /**
     * CTRL-CONTRACT 2: [st], a refresh's result, carried this phone's report to at least one paired PC (reports off:
     * nothing to carry, nothing to retry).
     */
    suspend fun reportReachedPc(st: OrbitState): Boolean {
        val s = settings.snapshot()
        if (!s.reportEnabled) return true
        return dev.orbit.shared.ControlRules.reportReached(s.agents.map { it.id }, st.agentErrors.keys)
    }

    /** Waits for a running refresh (started before a settings change), then runs a fresh manual one. */
    private suspend fun refreshAfterChange(): OrbitState {
        synchronized(lock) { inflight }?.let { runCatching { it.await() } }
        return refresh(manual = true)
    }

    private suspend fun runRefresh(manual: Boolean): OrbitState {
        val started = android.os.SystemClock.elapsedRealtime()
        _state.update { it.copy(syncing = true) }
        safely { applyBtDefault() }
        val built = try {
            buildState(manual, started)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            _state.value.copy(syncing = false)
        }
        // Edits are recorded before they touch _state, so a concurrent one either is seen here or makes update retry.
        var before = _state.value
        var result = built
        _state.update { cur -> before = cur; withLocalEdits(built, started).also { result = it } }
        writeCache(app, result)
        if (result.lastSyncAt != before.lastSyncAt) safely { BatteryAlerts.check(app, before, result, settings.snapshot()) }
        safely { dev.orbit.app.phonelink.PhoneLeftBehind.onSync(app) } // PHONE-LINK 4
        val force = synchronized(lock) { forcePublish.also { forcePublish = false } }
        publish(result, force)
        safely { PhoneMedia.notePlaying(app, result.devices) } // "Media on PC" tile
        return result
    }

    /** [st] with the hides / unhides / removals made since [started] (see [hiddenEdits]). */
    private fun withLocalEdits(st: OrbitState, started: Long): OrbitState {
        val now = android.os.SystemClock.elapsedRealtime()
        hiddenEdits.values.removeIf { now - it.second > EDIT_TTL_MS }
        removedAt.values.removeIf { now - it > EDIT_TTL_MS }
        val gone = removedAt.filterValues { it >= started }.keys
        val hides = hiddenEdits.filterValues { it.second >= started }.mapValues { it.value.first }
        if (gone.isEmpty() && hides.isEmpty()) return st
        val devices = st.devices.filterNot { it.id in gone || it.parentId in gone }
            .map { d -> hides[d.id]?.takeIf { it != d.hidden }?.let { d.copy(hidden = it) } ?: d }
        return st.copy(devices = devices).withCounts()
    }

    private suspend fun buildState(manual: Boolean, started: Long): OrbitState = coroutineScope {
        val s = settings.snapshot()
        val phoneId = settings.phoneId()
        val prev = _state.value
        val now = Times.now()

        val net = NetworkCollector.read(app, s.showSsid)
        val battery = BatteryCollector.read(app)
        val live = BluetoothCollector.accessories(app, s.shownBluetooth)
        val accessories = live.map { withMemo(it, s.memos[it.id], now) }
        val kind = if (app.resources.configuration.smallestScreenWidthDp >= 600) "tablet" else "phone"
        val location = if (s.reportEnabled) Locator.last(app) else null
        val media = PhoneMedia.current().takeIf { dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.MEDIA) } // Features: Media off reports nothing playing
        val report = Report(id = phoneId, name = s.phoneName, kind = kind, os = "android", version = appVersion,
            battery = battery, network = net, accessories = accessories, location = location,
            btName = Tel.btName(app), telephony = (s.shareTelephony && Tel.capable(app)).takeIf { it }, time = now, media = media,
            dnd = dev.orbit.app.phonelink.PhoneControls.dnd(app), // SYNC §4: flat dnd + dndSettable
            dndSettable = dev.orbit.app.phonelink.PhoneControls.dndAccess(app),
            control = dev.orbit.app.control.ControlState.caps(app), // CTRL-CONTRACT 2
            liveCalls = true) // this app has the live call screen

        val extrasJob = async { s.extraDevices.map { x -> async { x to TcpProbe.reachable(x.host) } }.awaitAll() }
        val phonesJob = async { runCatching { phoneLink.refresh() } } // PHONE-LINK 1: paired phones, directly
        val syncs = s.agents.map { a -> async { syncAgent(a, s, report, manual) } }.awaitAll()
        phonesJob.await()

        val self = Device(id = phoneId, name = s.phoneName, kind = kind, os = "android", source = "self",
            online = true, lastSeen = now, host = net.tailscaleIp, battery = battery, network = net, updatedAt = now, media = media,
            dnd = report.dnd, dndSettable = report.dndSettable)
        val prevById = prev.devices.associateBy { it.id }
        val own = accessories.map { acc -> ownAccessory(acc, phoneId, now, prevById["acc:${acc.id}"]?.lastSeen) }
        val known = syncs.map { r ->
            Device(id = r.agent.id, name = r.agent.name, kind = "pc", source = "agent", agent = true, online = false,
                host = r.agent.host.ifBlank { null }, port = r.agent.port,
                // HOMEFIRST: unreachable without Tailscale while away: "Not at home", with what would reach it.
                note = if (r.error == Away.NOT_HOME) Away.NOT_HOME_NOTE else r.error?.takeIf { !r.networkError })
        }
        val extras = extrasJob.await().map { (x, online) ->
            Device(id = x.id, name = x.name, kind = x.kind, source = "manual", online = online, host = x.host,
                lastSeen = if (online) now else prevById[x.id]?.lastSeen, updatedAt = now)
        }
        // v3: an event stream that delivered a device list after this refresh started is newer than its reply.
        for (r in syncs) r.reply?.let { rep ->
            val cur = replies[rep.selfId]
            if (cur == null || cur.at <= started) replies[rep.selfId] = LiveReply(rep, started)
        }
        val answered = syncs.mapNotNull { r -> r.reply }
        val answeredIds = answered.mapTo(HashSet()) { it.selfId }
        val newerLive = replies.filter { (id, lr) -> lr.at > started && s.isPaired(id) }
        val replyList = answered.map { r -> newerLive[r.selfId]?.reply?.copy(latencyMs = r.latencyMs) ?: r } +
            newerLive.filterKeys { it !in answeredIds }.values.map { it.reply }
        val hidden = settings.snapshot().hiddenIds // re-read: a hide may have happened meanwhile
        val devices = phoneLink.decorate(
            Devices.mergeForPhone(self, own, replyList, known + phoneLink.knownPhones().filter { p -> known.none { it.id == p.id } }, extras, prev.devices, hidden),
            phoneId, hidden,
        )

        val scenes = fetchScenes(syncs, s, prev.scenes, manual)
        OrbitState(
            devices = devices,
            selfId = phoneId,
            syncing = false,
            lastSyncAt = now,
            agentErrors = syncs.mapNotNull { r -> r.error?.let { r.agent.id to it } }.toMap(),
            scenes = scenes,
            via = links.via.value.filterKeys { id -> s.isPaired(id) } + phoneLink.via(),
        ).withCounts()
    }

    /**
     * PROTOCOL 16: scenes from the first agent that answered (settings order = home agent first), at most once a
     * minute unless [manual]. Errors keep [prev]; 404 (agent before v1.4) means none.
     */
    private suspend fun fetchScenes(syncs: List<AgentSync>, s: SettingsData, prev: List<Scene>, manual: Boolean): List<Scene> {
        val now = System.currentTimeMillis()
        if (!manual && now - scenesAt < SCENES_EVERY_MS) return prev
        val a = syncs.firstOrNull { it.reply != null }?.agent ?: return prev
        return when (val r = callAgent(a, s, DEVICES_TIMEOUT) { scenes() }) {
            is ApiResult.Ok -> Scenes.unique(r.value.scenes).also { scenesAt = now }
            is ApiResult.Err -> if (r.code == 404) emptyList<Scene>().also { scenesAt = now } else prev
        }
    }

    /**
     * Runs scene [sceneId] on the home agent (first online one in settings order, then the others), which routes
     * every step itself. Destructive scenes must be confirmed by the caller first.
     */
    suspend fun runScene(sceneId: String): ActionOutcome {
        if (BuildConfig.DEBUG) demo?.let { return it.scene(sceneId) }
        val st = _state.value
        val name = st.scene(sceneId)?.label ?: "Shortcut"
        val online = st.devices.filter { it.agent && it.online }.mapTo(HashSet()) { it.id }
        val order = settings.snapshot().agents.map { it.id }.sortedBy { if (it in online) 0 else 1 }
        if (order.isEmpty()) return ActionOutcome(false, "No PC paired")
        var last: ApiResult<SceneRunResult> = ApiResult.Err(0, "No PC reachable")
        for (id in order) {
            last = callAgentById(id, SCENE_TIMEOUT) { runScene(sceneId) }
            if (last is ApiResult.Ok || (last is ApiResult.Err && !last.isNetwork && !last.isAuth)) break
        }
        scope.launch { refresh() } // pending power actions
        return when (val r = last) {
            is ApiResult.Ok -> ActionOutcome(r.value.ok, Scenes.summary(name, r.value) { id -> st.device(id)?.name ?: id })
            is ApiResult.Err -> ActionOutcome(false, "$name: ${r.message}")
        }
    }

    private class AgentSync(val agent: AgentEntry, val reply: Devices.AgentReply?, val error: String?, val networkError: Boolean)

    private suspend fun syncAgent(a: AgentEntry, s: SettingsData, report: Report, manual: Boolean): AgentSync {
        var latency: Int? = null
        if (s.reportEnabled) {
            val rep = withoutSentArt(a.id, report)
            when (val r = callAgent(a, s, REPORT_TIMEOUT) { report(rep) }) {
                is ApiResult.Ok -> {
                    latency = r.latencyMs
                    report.media?.art?.let { artSent[a.id] = it.hashCode() }
                }
                is ApiResult.Err -> return AgentSync(a, null, r.message, r.isNetwork)
            }
        }
        val timeout = if (manual) DEVICES_TIMEOUT + 3000 else DEVICES_TIMEOUT
        return when (val r = callAgent(a, s, timeout) { devices(refresh = manual) }) {
            is ApiResult.Ok -> {
                learnLinks(a, s, manual)
                AgentSync(
                a,
                // The reply describes the agent's view only; it never changes which agents this phone talks to.
                Devices.AgentReply(a.id, r.value.devices.take(MAX_DEVICES), latency ?: r.latencyMs.takeIf { !manual }),
                null, false,
                )
            }
            is ApiResult.Err -> AgentSync(a, null, r.message, r.isNetwork)
        }
    }

    /** PROTOCOL 22.1: `"art"` omitted (= keep) when [agentId] already has this art. */
    private fun withoutSentArt(agentId: String, r: Report): Report {
        val m = r.media ?: return r
        val art = m.art ?: return r
        return if (artSent[agentId] == art.hashCode()) r.copy(media = m.copy(art = null)) else r
    }

    /**
     * PROTOCOL 22.1: this phone's media changed (state, track, output…) → report again through the normal refresh,
     * at most every [MediaControl.REPORT_MIN_MS]; changes meanwhile are coalesced. Never on a timer of its own.
     */
    /** Something this phone reports changed outside media (Do Not Disturb): same coalesced re-report as [mediaChanged]. */
    fun selfChanged() = mediaChanged()

    fun mediaChanged() {
        synchronized(lock) {
            mediaDirty = true
            if (mediaJob != null) return
            mediaJob = scope.launch {
                while (true) {
                    val wait = mediaPushedAt + MediaControl.REPORT_MIN_MS - android.os.SystemClock.elapsedRealtime()
                    if (wait > 0) delay(wait)
                    synchronized(lock) { inflight }?.let { runCatching { it.await() } } // started before the change
                    synchronized(lock) {
                        if (!mediaDirty) { mediaJob = null; return@launch }
                        mediaDirty = false
                    }
                    mediaPushedAt = android.os.SystemClock.elapsedRealtime()
                    refresh()
                }
            }
        }
    }

    /**
     * PROTOCOL 20.3: `GET /api/status` on a refresh that reached [a] (manual, after a network change, or every
     * [STATUS_EVERY_MS]; never on its own timer) and store its home-network / Bluetooth details — also for PCs
     * paired before those existed (their first status over Tailscale stores the Bluetooth address). Only an answer
     * that came over the Tailscale VPN network or the pinned home-network TLS channel is used (never over
     * Bluetooth, [PeerLinks.mergeStatus]); a new pin counts only over Tailscale. An agent paired over the home
     * network also learns its Tailscale address here. An answer over Bluetooth is retried after [STATUS_RETRY_MS].
     */
    private suspend fun learnLinks(a: AgentEntry, s: SettingsData, manual: Boolean) {
        val now = android.os.SystemClock.elapsedRealtime()
        if (!manual && statusAt[a.id]?.let { now - it < STATUS_EVERY_MS } == true) return
        statusAt[a.id] = now
        val token = s.tokenFor(a) ?: return
        val (via, r) = links.callVia(a, s, token, REPORT_TIMEOUT) { status() }
        val st = (r as? ApiResult.Ok)?.value ?: return
        if (via != Transport.TAILSCALE && via != Transport.LAN) {
            statusAt[a.id] = now - STATUS_EVERY_MS + STATUS_RETRY_MS
            return
        }
        val tsIp = st.network?.tailscaleIp?.takeIf { Tailnet.isTailscaleIpv4(it) }
        settings.editAgent(a.id) { e ->
            e.copy(
                links = e.links.mergeStatus(st.connect, via),
                host = if (e.host.isBlank() && tsIp != null) tsIp else e.host,
            )
        }
    }

    /**
     * Bluetooth fallback on by default (PROTOCOL 20.4): once Nearby devices is allowed (always below Android 12) and
     * the user never chose the switch. Without the permission nothing changes (Home offers "Turn on").
     */
    private suspend fun applyBtDefault() {
        if (!Parked.BT_DATA_TRANSPORT) return
        val s = settings.snapshot()
        if (s.btUserSet || s.btEnabled || !BluetoothCollector.hasPermission(app)) return
        settings.enableBtByDefault()
        links.reset()
    }

    /**
     * A network came or went (Tailscale VPN, Wi-Fi; OrbitService): remembered transports are dropped, connection
     * details are fetched again, and a refresh picks the transport that works now.
     */
    fun onNetworkChanged() {
        links.forgetRoutes()
        statusAt.clear()
        scope.launch {
            synchronized(lock) { inflight }?.let { runCatching { it.await() } } // may have started on the old network
            refresh()
        }
    }

    /** The Home offer "Connect over Bluetooth when Tailscale is off" was dismissed: the switch stays off. */
    suspend fun declineBtDefault() = settings.declineBtDefault()

    /**
     * Calls paired agent [a] with its token over the transport [links] picks (Tailscale, home network, Bluetooth).
     * [OrbitApi] re-checks every address before connecting. This is the only way the app reaches an agent.
     */
    private suspend fun <T> callAgent(
        a: AgentEntry, s: SettingsData, timeoutMs: Int, noBluetooth: Boolean = false, call: suspend OrbitApi.() -> ApiResult<T>,
    ): ApiResult<T> {
        // Turn Orbit off: refused before any discovery (OrbitApi checks again before every request).
        if (!dev.orbit.shared.OrbitOff.allows(kotlin.coroutines.coroutineContext)) return ApiResult.Err(0, dev.orbit.shared.OrbitOff.MESSAGE)
        val token = s.tokenFor(a) ?: return ApiResult.Err(401, "Not paired (pair ${a.name} again)")
        return links.call(a, s, token, timeoutMs, noBluetooth, call)
    }

    /** Paired agents seen online in the last refresh, except [exceptId]. */
    private fun onlinePaired(st: OrbitState, s: SettingsData, exceptId: String? = null): List<AgentEntry> =
        s.agents.filter { it.id != exceptId && st.device(it.id)?.online == true }

    private fun ownAccessory(acc: Accessory, phoneId: String, now: String, prevSeen: String?) = Device(
        id = "acc:${acc.id}", name = acc.name, kind = acc.kind, source = "accessory", online = acc.connected,
        lastSeen = if (acc.connected) now else prevSeen, parentId = phoneId, connected = acc.connected,
        battery = acc.battery, updatedAt = now, location = acc.location, lastConnected = acc.lastConnected,
        actions = if (acc.kind in RINGABLE) listOf(Actions.RING, Actions.RING_STOP) else emptyList(),
    ).let { dev.orbit.app.tags.OwnTags.decorate(acc, it) } // PHONE-LINK 5: Find Hub "find", plain tags ring in range

    /** v1.1 fields from the stored memo: connected → lastConnected now; else where/when it last disconnected. */
    private fun withMemo(acc: Accessory, memo: AccessoryMemo?, now: String): Accessory = when {
        acc.connected -> acc.copy(lastConnected = now)
        memo == null -> acc
        else -> acc.copy(location = memo.location, lastConnected = memo.lastConnected)
    }


    // --- actions ---

    /**
     * Runs [action] on [deviceId]. Wake: local magic packet + `POST /api/wol` on every online agent (PROTOCOL 4.2).
     * Agents: direct `POST /api/action`, falling back to `POST /api/devices/{id}/action` through another online agent.
     * Destructive actions must be confirmed by the caller first.
     */
    suspend fun runAction(
        deviceId: String, action: String, delaySec: Int = 0, value: Int? = null, actionId: String? = null, until: String? = null,
    ): ActionOutcome {
        if (BuildConfig.DEBUG) demo?.let { return it.action(deviceId, action, delaySec, value) }
        val st = _state.value
        val d = st.device(deviceId) ?: return ActionOutcome(false, "Unknown device")
        val s = settings.snapshot()
        if (action == Actions.WAKE) return wake(d, st, s)
        if ((action == Actions.RING || action == Actions.RING_STOP) && !d.agent) return ring(d, st, action == Actions.RING)
        if (d.id == st.selfId) return ActionOutcome(false, "Not available on this phone")
        if (!d.agent) return ActionOutcome(false, if (isOtherPhone(d, st)) PhoneScope.NO_CONTROL else "${d.name} can't run actions")

        // Direct only to a paired agent; any other agent is reached through a paired one (it relays by id).
        val entry = s.agent(d.id)
        // A saved command (custom:<id>) may wait while the PC asks its user first (PROTOCOL 28): its answer, or its
        // refusal, comes after that, so it isn't taken for an unreachable PC.
        val asks = action.startsWith(Actions.CUSTOM_PREFIX)
        val direct: ApiResult<ActionResult> = if (entry != null) callAgent(entry, s, if (asks) ASK_TIMEOUT else ACTION_TIMEOUT) { action(action, delaySec, value, actionId, until) }
        else ApiResult.Err(0, "${d.name} is not paired with this phone")
        if (direct is ApiResult.Ok || (direct is ApiResult.Err && !direct.isNetwork && !direct.isAuth)) {
            return outcome(direct, action, d)
        }
        for (relay in onlinePaired(st, s, exceptId = d.id)) {
            val r = callAgent(relay, s, if (asks) ASK_TIMEOUT + 2000 else RELAY_TIMEOUT) { deviceAction(d.id, action, delaySec, value, actionId, until) }
            if (r is ApiResult.Ok || (r is ApiResult.Err && !r.isNetwork && !r.isAuth)) return outcome(r, action, d)
        }
        return outcome(direct, action, d)
    }

    /**
     * Ring / stop a phone or accessory (PROTOCOL 10/12). Own accessories ring locally (earbuds tone); this phone rings
     * itself; a PC's accessory goes through `POST /api/devices/{id}/action` (V3-API 8); anything else gets a `ring`
     * Msg to its host with `body.target`.
     */
    private suspend fun ring(d: Device, st: OrbitState, start: Boolean): ActionOutcome {
        if (isOtherPhone(d, st)) return ActionOutcome(false, PhoneScope.NO_CONTROL) // phones don't ring each other
        val verb = if (start) "Ringing" else "Stopped ringing"
        when {
            d.id == st.selfId -> {
                if (start) Ringer.start(app, "this phone") else Ringer.stop(app)
                return ActionOutcome(true, "$verb this phone")
            }
            d.parentId == st.selfId -> {
                val accId = d.id.removePrefix("acc:")
                if (!start) {
                    AccessoryRinger.stop(app, accId)
                    return ActionOutcome(true, "$verb ${d.name}")
                }
                return if (AccessoryRinger.start(app, accId, d.name)) ActionOutcome(true, "$verb ${d.name}")
                else ActionOutcome(false, if (d.kind == Kinds.TAG) "${d.name} isn't in range" else "${d.name} is not the connected audio output")
            }
        }
        val hostId = d.parentId
        if (hostId != null && st.device(hostId)?.agent == true) {
            // V3-API 8: any agent takes it (the host plays the tone, others relay); the host first, then the rest.
            val s = settings.snapshot()
            val action = if (start) Actions.RING else Actions.RING_STOP
            val order = listOfNotNull(s.agent(hostId)) + onlinePaired(st, s, exceptId = hostId)
            var last: ApiResult<ActionResult> = ApiResult.Err(0, "No paired PC is reachable")
            for (entry in order) {
                last = callAgent(entry, s, ACTION_TIMEOUT) { deviceAction(d.id, action) }
                if (last is ApiResult.Ok || (last is ApiResult.Err && !last.isNetwork && !last.isAuth)) break
            }
            return outcome(last, action, d)
        }
        val to = d.parentId ?: d.id
        val body = RingBody(target = d.id.takeIf { d.parentId != null })
        val r = Messenger.send(app, Messenger.create(app, if (start) Msgs.RING else Msgs.RING_STOP, to, body))
        return if (r is ApiResult.Err) ActionOutcome(false, r.message) else ActionOutcome(true, "$verb ${d.name}")
    }

    // --- v3.1 phone ↔ phone link (docs/PHONE-LINK.md) ---

    /**
     * Another phone, or an accessory of another phone (PhoneScope): this phone never controls it — no ring, media,
     * volume or settings, directly or through a PC.
     */
    private fun isOtherPhone(d: Device, st: OrbitState): Boolean {
        val host = if (d.isAccessory) d.parentId?.let { st.device(it) } else d
        return host != null && host.id != st.selfId && !host.agent && !host.isAccessory
    }

    /** An action event from a phone's stream or relayed answer ([final]: the request's own result isn't repeated). */
    private fun emitActionEvent(e: ActionEvent, final: Boolean) {
        if (final && !e.pending) finishedActions[e.actionId] = android.os.SystemClock.elapsedRealtime()
        _actionEvents.tryEmit(e)
    }

    /** A paired phone's rows changed (its event stream, a relayed location): merged again without a refresh. */
    private suspend fun remergePhones() {
        if (BuildConfig.DEBUG && demo != null) return
        val s = settings.snapshot()
        var result = _state.value
        _state.update { st ->
            if (st.selfId.isEmpty()) return@update st
            st.copy(devices = phoneLink.decorate(st.devices, st.selfId, s.hiddenIds), via = st.via + phoneLink.via()).withCounts().also { result = it }
        }
        writeCache(app, result)
        publish(result, false)
    }

    // --- v2.5 media (PROTOCOL 22) ---

    /**
     * [action] (MediaControl: transport, `seek` with [positionMs], `volume` with [value]) on what [deviceId] plays. This
     * phone: its own session. A PC: `POST /api/media` (volume = `volume_set`), through another paired agent when it is
     * not paired / reachable. Another phone: refused (PhoneScope).
     */
    suspend fun mediaControl(deviceId: String, action: String, positionMs: Long? = null, value: Int? = null): ActionOutcome {
        val st = _state.value
        val d = st.device(deviceId) ?: return ActionOutcome(false, "Unknown device")
        if (d.id == st.selfId) return PhoneMedia.control(app, action, positionMs, value)
        if (isOtherPhone(d, st)) return ActionOutcome(false, PhoneScope.NO_CONTROL) // PhoneScope: PCs' media only
        if (BuildConfig.DEBUG && action != MediaControl.VOLUME) demo?.let { return it.action(deviceId, action, 0, value) }
        if (d.agent && action == MediaControl.VOLUME) return runAction(d.id, Actions.VOLUME_SET, 0, value)
        val s = settings.snapshot()
        val entry = s.agent(d.id)?.takeIf { d.agent }
        val direct: ApiResult<ActionResult> = if (entry != null) callAgent(entry, s, ACTION_TIMEOUT) { media(action, positionMs) }
        else ApiResult.Err(0, if (d.agent) "${d.name} is not paired with this phone" else "No PC online to reach ${d.name}")
        if (direct is ApiResult.Ok || (direct is ApiResult.Err && !direct.isNetwork && !direct.isAuth)) return mediaOutcome(direct, d)
        for (relay in onlinePaired(st, s, exceptId = d.id)) {
            val r = callAgent(relay, s, RELAY_TIMEOUT) { deviceMedia(d.id, action, positionMs, value) }
            if (r is ApiResult.Ok || (r is ApiResult.Err && !r.isNetwork && !r.isAuth)) return mediaOutcome(r, d)
        }
        return mediaOutcome(direct, d)
    }

    private fun mediaOutcome(r: ApiResult<ActionResult>, d: Device): ActionOutcome = when (r) {
        is ApiResult.Ok -> ActionOutcome(r.value.ok, r.value.message?.takeIf { it.isNotBlank() } ?: if (r.value.ok) "Sent" else "${d.name}: failed")
        is ApiResult.Err -> ActionOutcome(false, if (r.code == 404) "Update Orbithread on your PC for media controls" else r.message)
    }

    /** `GET /api/audio/outputs` of paired PC [deviceId] (PROTOCOL 22.3). */
    suspend fun audioOutputs(deviceId: String): ApiResult<AudioOutputs> = callAgentById(deviceId, ACTION_TIMEOUT) { audioOutputs() }

    /** `PUT /api/audio/output`: [outputId] becomes [deviceId]'s default output. */
    suspend fun setAudioOutput(deviceId: String, outputId: String): ActionOutcome =
        when (val r = callAgentById(deviceId, ACTION_TIMEOUT) { setAudioOutput(outputId) }) {
            is ApiResult.Ok -> ActionOutcome(true, "Output changed")
            is ApiResult.Err -> ActionOutcome(false, r.message)
        }

    // --- v2 UX: quick actions, usage, undo ---

    /** The PC "Ring PC" / "Lock PC" mean (most used, then online, then pairing order). */
    fun mainPc(s: SettingsData, st: OrbitState = _state.value): String? =
        Usage.mainPc(st.devices, s.usage, s.agents.map { it.id }, System.currentTimeMillis())

    /** The Quick row: the user's pins or the defaults for the current devices. */
    suspend fun quickPins(): List<QuickAction> {
        val s = settings.snapshot()
        val st = _state.value
        return Quick.effective(s.quickPins, st.scenes, mainPc(s, st))
    }

    /** A Quick id or an app-shortcut / tile alias ("@lock_pc") → action, against the current state. */
    suspend fun resolveQuick(idOrAlias: String): QuickAction? {
        val s = settings.snapshot()
        val st = _state.value
        return Quick.alias(idOrAlias, st.scenes, mainPc(s, st), Quick.effective(s.quickPins, st.scenes, mainPc(s, st)))
    }

    suspend fun recordUsage(deviceId: String, action: String) = safely { settings.recordUsage(deviceId, action) }

    /**
     * Runs [q] in the background (not the clipboard or the screen viewer: they need a window). Undoable actions are
     * sent with at least [Actions.UNDO_DELAY_SEC]; [QuickOutcome.undo] lists the devices to send `cancel` to.
     * Confirmation (hold) and app-lock auth are the caller's. Records usage.
     */
    suspend fun runQuick(q: QuickAction, delaySec: Int = 0): QuickOutcome = when (q) {
        is QuickAction.SendClipboard -> QuickOutcome(false, "Open Orbithread to send the clipboard")
        is QuickAction.RunScene -> runScene(q.sceneId).let { QuickOutcome(it.ok, it.message) }
        // A saved command (PROTOCOL 57): started by its id; how it ends shows in its row and its sheet.
        is QuickAction.SavedCommand -> PcCommands.get(app).let { cmds ->
            val name = cmds.command(q.pcId, q.commandId)?.name?.ifBlank { null } ?: "Command"
            val (run, problem) = cmds.start(q.pcId, q.commandId)
            if (run == null) QuickOutcome(false, "$name: ${problem ?: "it didn't start."}")
            else QuickOutcome(true, "$name: started on ${_state.value.device(q.pcId)?.name ?: "the PC"}")
        }
        is QuickAction.OnDevice, is QuickAction.AllPcs -> coroutineScope {
            val st = _state.value
            val label = (q as? QuickAction.OnDevice)?.action ?: (q as QuickAction.AllPcs).action
            if (Actions.isScreen(label)) return@coroutineScope QuickOutcome(false, "Open Orbithread to view the screen")
            val targets = Quick.targets(q, st.devices)
            if (targets.isEmpty()) {
                return@coroutineScope QuickOutcome(false, if (q is QuickAction.AllPcs) "No PC online" else "Device not found")
            }
            val undoable = Actions.isUndoable(label)
            val delay = if (undoable) maxOf(delaySec, Actions.UNDO_DELAY_SEC) else delaySec
            val results = targets.map { (id, wire) ->
                async { id to runAction(id, wire, delay).also { recordUsage(id, label) } }
            }.awaitAll()
            val failed = results.filter { !it.second.ok }
            val msg = when {
                results.size == 1 -> results[0].second.message
                failed.isEmpty() -> "${Quick.describe(q, st.devices, st.scenes).title}: ${results.size} PCs"
                else -> "${failed.size} of ${results.size} failed · ${st.device(failed[0].first)?.name ?: ""} ${failed[0].second.message}".trim()
            }
            QuickOutcome(failed.size < results.size, msg, if (undoable) results.filter { it.second.ok }.map { it.first } else emptyList())
        }
    }

    /** Undo of a delayed shutdown/restart: `cancel` on each device (PROTOCOL 4.1/16). */
    suspend fun cancelPending(deviceIds: List<String>): ActionOutcome = coroutineScope {
        val r = deviceIds.map { id -> async { runAction(id, Actions.CANCEL) } }.awaitAll()
        val bad = r.firstOrNull { !it.ok }
        scope.launch { refresh() }
        bad ?: ActionOutcome(true, if (deviceIds.size == 1) r.first().message else "Cancelled on ${deviceIds.size} PCs")
    }

    /**
     * Calls paired agent [agentId] at its stored host; anything not paired is refused without a request.
     * [noBluetooth]: never over Bluetooth (update downloads, PROTOCOL 21.3).
     */
    suspend fun <T> callAgentById(
        agentId: String, timeoutMs: Int, noBluetooth: Boolean = false, call: suspend OrbitApi.() -> ApiResult<T>,
    ): ApiResult<T> {
        val s = settings.snapshot()
        val e = s.agent(agentId) ?: return ApiResult.Err(0, "Not paired with this phone")
        return callAgent(e, s, timeoutMs, noBluetooth, call)
    }

    /**
     * A client for paired agent [agentId] on the transport that answers now ([transport] tells which), or null when
     * it is not paired or unreachable.
     */
    suspend fun agentClient(agentId: String, timeoutMs: Int): OrbitApi? {
        if (dev.orbit.shared.OrbitOff.off) return null
        val s = settings.snapshot()
        val e = s.agent(agentId) ?: return null
        val token = s.tokenFor(e) ?: return null
        return links.client(e, s, token, timeoutMs)
    }

    /** Transport of the last successful request to [agentId] (null: none yet / unreachable). */
    fun transport(agentId: String): Transport? = links.current(agentId)

    /** Connections switches (PROTOCOL 20.4): remembered transports start over; Bluetooth off closes its links. */
    suspend fun setLanEnabled(on: Boolean) {
        settings.setLanEnabled(on)
        links.reset()
        scope.launch { refreshAfterChange() }
    }

    suspend fun setBtEnabled(on: Boolean) {
        settings.setBtEnabled(on)
        links.reset()
        if (!on) links.bt.closeAll()
        scope.launch { refreshAfterChange() }
    }

    private fun outcome(r: ApiResult<ActionResult>, action: String, d: Device): ActionOutcome = when (r) {
        is ApiResult.Ok -> ActionOutcome(
            r.value.ok,
            r.value.message?.takeIf { it.isNotBlank() } ?: "${Actions.info(action, d.customActions).label}: ${if (r.value.ok) "sent" else "failed"}",
        )
        is ApiResult.Err -> ActionOutcome(false, r.message)
    }

    private suspend fun wake(d: Device, st: OrbitState, s: SettingsData): ActionOutcome = coroutineScope {
        val mac = d.wake?.mac?.let { Wol.normalizeMac(it) }
            ?: return@coroutineScope ActionOutcome(false, "No Wake-on-LAN address for ${d.name}")
        val broadcast = d.wake?.broadcast
        val local = async {
            val lan = NetworkCollector.lanNetwork(app)
            val sent = Wol.send(mac, broadcast) { sock -> lan?.first?.bindSocket(sock) }
            lan?.second?.takeIf { sent.isNotEmpty() }
        }
        val remote = onlinePaired(st, s, exceptId = d.id).map { a ->
            async {
                val r = callAgent(a, s, WOL_TIMEOUT) { wol(mac, broadcast) }
                a.name.takeIf { r is ApiResult.Ok }
            }
        }
        val paths = listOfNotNull(local.await()) + remote.awaitAll().filterNotNull()
        if (paths.isEmpty()) ActionOutcome(false, "Can't wake it: no PC with Orbithread is online, and this phone isn't on the home network")
        else ActionOutcome(true, "Wake sent via " + paths.joinToString(" + "))
    }

    // --- pairing & agents ---

    /**
     * Typed-code pairing on the home network (HOMEFIRST, [LanPairCode]): finds the PC whose key gives the typed 16-character
     * code's check among the Wi-Fi's discovery answers, for the confirm dialog. Nothing is sent to any PC here: the code
     * goes out only after the user confirmed, over TLS pinned to that PC's key ([pair]).
     */
    suspend fun findByCode(typed: String): Pair<PairInfo?, String?> {
        val t = LanPairCode.parse(typed) ?: return null to "Type all 16 characters your PC shows"
        val answers = links.discoverAll() ?: return null to "Connect this phone to your home Wi-Fi first"
        return when (val f = LanPairCode.pick(answers, t)) {
            is LanPairCode.Found.One -> LanPairCode.info(f.answer, t) to null
            LanPairCode.Found.Several -> null to "Two PCs answered this code. Scan the QR code instead"
            LanPairCode.Found.None -> null to "No PC with this code on this Wi-Fi. Check that the PC is on the same Wi-Fi and its code is still shown"
        }
    }

    /**
     * Manual pairing, step 1: pings [host] (a Tailscale IP, or a MagicDNS name resolving only into the tailnet) for
     * the PC's id and name so the user can confirm before the code is redeemed.
     */
    suspend fun probe(host: String, port: Int, code: String): Pair<PairInfo?, String?> {
        val h = host.trim().removeSuffix(".")
        if (!Tailnet.isAcceptableHost(h)) return null to "Use the PC's Tailscale address (100.x.y.z) or its Tailscale name"
        val ping = links.tailnetPing(h, port, PING_TIMEOUT)
        if (ping is ApiResult.Err) return null to "Can't reach Orbithread at $h: ${ping.message}"
        val p: Ping = (ping as ApiResult.Ok).value
        // The id decides whether this replaces an existing pairing ("Replace pairing" dialog): it must be a real one.
        if (p.id.isBlank() || p.id.length > 64) return null to "$h didn't answer as Orbithread. If it runs Orbithread, update it there."
        return PairInfo(p.id, p.name.ifBlank { h }, h, port, code) to null
    }

    /**
     * Pairs with one PC (PROTOCOL 19.2, 20.3) after the user confirmed [info]: redeems the one-time code at that PC
     * only (its host must be in the tailnet; a v3 QR may instead give home-network addresses + key pin, checked by
     * TLS), stores the returned token sealed by the Keystore with the QR's connection details, refreshes.
     * [confirmedReplace]: the user confirmed replacing the existing pairing with [PairInfo.id]; an answer naming any
     * other already-paired PC id is refused (nothing stored).
     */
    suspend fun pair(info: PairInfo, confirmedReplace: Boolean = false, shareReads: Boolean = false): ActionOutcome {
        if (info.host.isNotEmpty() && !Tailnet.isAcceptableHost(info.host)) return ActionOutcome(false, "${info.host} is not a Tailscale address")
        if (info.host.isEmpty() && (info.pin == null || info.lanIps.isEmpty())) return ActionOutcome(false, "This code has no address to pair with")
        val s = settings.snapshot()
        val kind = if (app.resources.configuration.smallestScreenWidthDp >= 600) "tablet" else "phone"
        val req = PairRequest(code = info.code, id = settings.phoneId(), name = s.phoneName, kind = kind, os = "android")
        val (via, r) = links.pairCall(info, PAIR_TIMEOUT) { pair(req) }
        val resp = when (r) {
            is ApiResult.Ok -> r.value
            is ApiResult.Err -> return ActionOutcome(false, if (r.code == 401 || r.code == 403 || r.code == 400)
                "${info.name} refused the code: ${r.message}" else "Can't reach ${info.name}: ${r.message}")
        }
        if (resp.token.isBlank() || resp.agentId.isBlank() || resp.agentId.length > 64) return ActionOutcome(false, "Unexpected reply from ${info.name}")
        if (info.id.isNotBlank() && resp.agentId != info.id) return ActionOutcome(false, "${info.name} answered as a different device")
        val sealed = SecretBox.seal(resp.token) ?: return ActionOutcome(false, "This phone can't save the pairing securely")
        val name = resp.agentName.trim().filterNot { it.isISOControl() }.take(64).ifBlank { info.name }
        val old = s.agent(resp.agentId)
        if (old != null && !(confirmedReplace && resp.agentId == info.id)) {
            return ActionOutcome(false, "${old.name} is already paired. To replace that pairing, scan its code in Orbithread (Settings → Pair a device)")
        }
        val peer = (old?.links ?: PeerLinks()).merge(info)
        // A QR without a Tailscale address (home-network pairing) keeps the Tailscale address already known.
        val keptHost = old?.host?.takeIf { info.host.isEmpty() && it.isNotBlank() }
        val host = keptHost ?: info.host
        val port = if (keptHost != null) old?.port ?: info.port else info.port
        // PROTOCOL 19.6: a new PC reads texts, contacts and call log only when the user left that on; a replaced pairing
        // keeps its choice. Stored before the PC itself, so it never reads in between (no list yet = every paired PC).
        if (old == null) settings.pairedPc(resp.agentId, s.agents.map { it.id }, shareReads)
        settings.upsertAgent(AgentEntry(resp.agentId, name, host, port, sealed, Times.now(), peer))
        // Paired over the home network without a Tailscale address: that is the only way to reach it, so turn it on.
        val lanOn = via == Transport.LAN && host.isEmpty() && !s.lanEnabled
        if (lanOn) settings.setLanEnabled(true)
        val st = refreshAfterChange()
        return st.agentErrors[resp.agentId]?.let { ActionOutcome(false, "$name: $it") }
            ?: ActionOutcome(true, if (lanOn) "Paired with $name · Home network connection turned on" else "Paired with $name")
    }

    /** Forgets a paired agent and its token (pair again to use it). */
    suspend fun removeAgent(id: String) {
        // PROTOCOL 29: every media link to that PC stops, its "Always allow" and screenshot target are forgotten.
        dev.orbit.app.medialink.PcMedia.stopAllFor(app, id)
        dev.orbit.app.control.ControlLink.stopFor(app, id) // CTRL-CONTRACT: its control stream and screen capture end
        dev.orbit.app.agent.LiveCallCenter.stop(id) // a live call with one of its agents
        settings.forgetMediaFor(id)
        settings.forgetTelFor(id)
        settings.removeAgent(id)
        replies.remove(id)
        labsByAgent.remove(id)
        labsPrefs.edit { remove(id) }
        _pcOff.update { it - id }
        _pcOn.update { it - id }
        _labsScreen.value = labsByAgent.values.any { it }
        removedAt[id] = android.os.SystemClock.elapsedRealtime()
        _state.update { st -> st.copy(devices = st.devices.filterNot { it.id == id || it.parentId == id }).withCounts() }
        scope.launch { refreshAfterChange() }
    }

    /** Adds a user "other device" (online = TCP probe) and refreshes. */
    suspend fun addExtraDevice(name: String, host: String, kind: String = "other"): ActionOutcome {
        val d = settings.addExtraDevice(name, host, kind)
        val online = refreshAfterChange().device(d.id)?.online == true
        return ActionOutcome(true, if (online) "Added ${d.name}" else "Added ${d.name} (not reachable right now)")
    }

    suspend fun removeExtraDevice(id: String) {
        settings.removeExtraDevice(id)
        settings.setHidden(id, false)
        removedAt[id] = android.os.SystemClock.elapsedRealtime()
        _state.update { st -> st.copy(devices = st.devices.filterNot { it.id == id }).withCounts() }
        writeCache(app, _state.value)
    }

    /** Phone-local hide/unhide; updates state, cache and widgets immediately. */
    suspend fun setHidden(id: String, hidden: Boolean) {
        settings.setHidden(id, hidden)
        hiddenEdits[id] = hidden to android.os.SystemClock.elapsedRealtime()
        _state.update { st -> st.copy(devices = st.devices.map { if (it.id == id) it.copy(hidden = hidden) else it }).withCounts() }
        writeCache(app, _state.value)
        safely { Widgets.updateAll(app) }
    }

    // --- outputs & cache ---

    private suspend fun publish(st: OrbitState, force: Boolean) {
        val fp = st.devices.joinToString("|") { "${it.id},${it.online},${it.battery},${it.network?.type},${it.connected},${it.hidden}," +
            // the widget pack also shows media, volume, keep-awake and pending power actions
            "${it.media?.state},${it.media?.title},${it.volume},${it.keepAwake},${it.pending?.at}" } +
            "|${st.onlineCount}/${st.totalCount}|" + st.scenes.joinToString(",") { "${it.id}:${it.name}:${it.destructive}" }
        val now = System.currentTimeMillis()
        if (force || fp != lastWidgetFp || now - lastWidgetAt > 60_000) {
            lastWidgetFp = fp; lastWidgetAt = now
            safely { Widgets.updateAll(app) }
        }
    }

    private suspend fun safely(block: suspend () -> Unit) {
        try {
            block()
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
        }
    }

    private val appVersion: String? by lazy {
        @Suppress("DEPRECATION")
        runCatching { app.packageManager.getPackageInfo(app.packageName, 0).versionName }.getOrNull()
    }

    companion object {
        private const val REPORT_TIMEOUT = 3000
        private const val DEVICES_TIMEOUT = 5000
        private const val ACTION_TIMEOUT = 5000
        /** A saved command: the PC's "Allow?" answers within 30 s, then the command starts. */
        const val ASK_TIMEOUT = 50_000
        private const val RELAY_TIMEOUT = 7000 // the relaying agent itself waits up to 5 s
        private const val WOL_TIMEOUT = 3000
        private const val PING_TIMEOUT = 3000
        private const val PAIR_TIMEOUT = 8000
        /** Device lists longer than this are cut (PROTOCOL 19 caps). */
        private const val MAX_DEVICES = 500
        private const val SCENE_TIMEOUT = 20_000 // the agent runs every step (wake included) before answering
        private const val SCENES_EVERY_MS = 60_000L
        private const val STATUS_EVERY_MS = 10 * 60_000L
        private const val STATUS_RETRY_MS = 60_000L
        /** Longer than any refresh (timeouts are ≤ 20 s); older edits are in the settings every refresh reads. */
        private const val EDIT_TTL_MS = 2 * 60_000L
        private const val CACHE = "state.json"
        /** Refresh interval while every PC's event stream is connected. */
        private const val LIVE_REFRESH_MS = 30_000L
        /** Event stream reconnect back-off (V3-API 1). */
        private val LIVE_BACKOFF_MS = longArrayOf(1_000, 2_000, 5_000, 10_000)
        /** An agent without `/api/events` (v2) or refusing it: try again rarely. */
        private const val OLD_AGENT_RETRY_MS = 5 * 60_000L
        private const val SRC_SELF = "self"
        private const val SRC_LOCAL = "local"
        /** Own accessories this phone can ring: a tone on their audio output (a watch is a plain accessory, no ring). */
        private val RINGABLE = setOf(Kinds.EARBUDS, Kinds.HEADPHONES)

        @Volatile private var instance: OrbitRepository? = null

        fun get(context: Context): OrbitRepository = instance ?: synchronized(this) {
            instance ?: OrbitRepository(context.applicationContext).also { instance = it }
        }

        /** Last known state without network: in-memory if the repository exists, else filesDir/state.json. */
        fun cachedState(context: Context): OrbitState = instance?.state?.value ?: readCache(context)

        private fun readCache(context: Context): OrbitState =
            decodeJsonOrNull<OrbitState>(runCatching { File(context.filesDir, CACHE).readText() }.getOrNull())
                ?.let { it.copy(syncing = false, scenes = Scenes.unique(it.scenes)) } ?: OrbitState()

        @Synchronized
        private fun writeCache(context: Context, st: OrbitState) {
            runCatching {
                val tmp = File(context.filesDir, "$CACHE.tmp")
                tmp.writeText(encodeJson(st.copy(syncing = false)))
                tmp.renameTo(File(context.filesDir, CACHE))
            }
        }
    }
}
