// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.app.Application
import android.content.ClipData
import android.net.Uri
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import dev.orbit.app.data.ActionOutcome
import dev.orbit.app.data.AgentEntry
import dev.orbit.app.data.LiveEvents
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.data.OrbitState
import dev.orbit.app.data.SettingsData
import dev.orbit.app.find.LastSeen
import dev.orbit.app.find.Ringer
import dev.orbit.app.msg.Inbox
import dev.orbit.app.msg.Messenger
import dev.orbit.app.service.OrbitService
import dev.orbit.app.share.ClipSync
import dev.orbit.app.share.ShareActivity
import dev.orbit.app.sync.BluetoothCollector
import dev.orbit.app.tel.PhoneContacts
import dev.orbit.app.widget.Widgets
import dev.orbit.shared.Accessory
import dev.orbit.shared.ActionEvent
import dev.orbit.shared.Actions
import dev.orbit.shared.ApiResult
import dev.orbit.shared.AudioOutput
import dev.orbit.shared.AudioOutputs
import dev.orbit.shared.CallActionBody
import dev.orbit.shared.CallInfo
import dev.orbit.shared.ContactsSyncBody
import dev.orbit.shared.Device
import dev.orbit.shared.MediaControl
import dev.orbit.shared.Msgs
import dev.orbit.shared.PairCode
import dev.orbit.shared.PairInfo
import dev.orbit.shared.PairUri
import dev.orbit.shared.PhoneNumbers
import dev.orbit.shared.Quick
import dev.orbit.shared.QuickAction
import dev.orbit.shared.Scene
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import java.util.concurrent.ConcurrentHashMap
import kotlin.random.Random

/** [ok] null = neutral info. */
data class Toast(val text: String, val ok: Boolean?, val seq: Long)

/** Inline result on a shortcut chip: ✓ or the error text. */
data class Feedback(val ok: Boolean, val text: String, val seq: Long)

/**
 * "Shutting down Desk PC · Undo" until [until] (epoch ms): Undo sends `cancel` to [deviceIds]. [relabel]: the text
 * for fewer devices (an "all PCs" offer that a newer per-device offer took some PCs from).
 */
data class UndoOffer(
    val text: String, val deviceIds: List<String>, val seq: Long, val start: Long, val until: Long,
    val relabel: ((Int) -> String)? = null,
)

/** A call the island shows ([OrbitRepository.calls]); [demo]: a debug screen-recording call (UiOverrides). */
data class IslandCall(val info: CallInfo, val demo: Boolean = false)

enum class HapticKind { Confirm, Reject }

/**
 * UI glue over the engine: state, settings, optimistic actions reconciled with the live action events (ring
 * signals), toasts, undo, calls for the island.
 */
class MainViewModel(app: Application) : AndroidViewModel(app) {
    val repo = OrbitRepository.get(app)
    private val store = OrbitSettings.get(app)

    val state: StateFlow<OrbitState> = repo.state
    /** null until DataStore has loaded (avoids flashing the onboarding). */
    val settings: StateFlow<SettingsData?> = store.data.stateIn(viewModelScope, SharingStarted.Eagerly, null)
    val labsScreen: StateFlow<Boolean> = repo.labsScreen
    val modules: StateFlow<Set<String>> = repo.modules

    private val _toast = MutableStateFlow<Toast?>(null)
    val toast: StateFlow<Toast?> = _toast.asStateFlow()
    private var toastJob: Job? = null
    private var seq = 0L

    private val _refreshing = MutableStateFlow(false)
    val refreshing: StateFlow<Boolean> = _refreshing.asStateFlow()

    private val _busy = MutableStateFlow<Set<String>>(emptySet())
    /** Keys of controls whose request is running ("deviceId/action", "quick/<id>", "scene/<id>"). */
    val busy: StateFlow<Set<String>> = _busy.asStateFlow()
    private val busyCount = HashMap<String, Int>()

    private val _feedback = MutableStateFlow<Map<String, Feedback>>(emptyMap())
    val feedback: StateFlow<Map<String, Feedback>> = _feedback.asStateFlow()

    private val _signals = MutableStateFlow<Map<String, RingSignal>>(emptyMap())
    /** Per device id: the ring pulse to play (pending sweep, done flash, error shake, wake ignite, drain). */
    val signals: StateFlow<Map<String, RingSignal>> = _signals.asStateFlow()

    private val _haptic = MutableSharedFlow<HapticKind>(extraBufferCapacity = 8)
    val haptic: SharedFlow<HapticKind> = _haptic.asSharedFlow()

    /** Live Undo offers, oldest first; a newer offer for the same device replaces the older. */
    private val _undos = MutableStateFlow<List<UndoOffer>>(emptyList())
    val undo: StateFlow<UndoOffer?> = _undos.map { it.lastOrNull() }.stateIn(viewModelScope, SharingStarted.Eagerly, null)

    /** actionId → (deviceId, action) of optimistic actions waiting for their event. */
    private val inflight = ConcurrentHashMap<String, Pair<String, String>>()
    /** actionIds already resolved: `done` can arrive twice (HTTP reply + stream), the ring plays once. */
    private val finished = java.util.Collections.synchronizedSet(LinkedHashSet<String>())

    private val _pairing = MutableStateFlow(false)
    val pairing: StateFlow<Boolean> = _pairing.asStateFlow()

    /** Files waiting for "Send over Bluetooth?" (PROTOCOL 20.2, > 5 MB). */
    class SlowShare(val to: String, val toName: String, val uris: List<Uri>, val text: String)
    private val _slowShare = MutableStateFlow<SlowShare?>(null)
    val slowShare: StateFlow<SlowShare?> = _slowShare.asStateFlow()
    fun cancelSlowShare() { _slowShare.value = null }

    /** A pairing waiting for confirmation; [old] = this phone's existing pairing with the same PC id. */
    /** [fromLink]: an orbit://pair link from outside the app; it only fills in the "Pair a device" screen. */
    class PendingPair(val info: PairInfo, val old: AgentEntry?, val fromLink: Boolean = false)
    private val _pendingPair = MutableStateFlow<PendingPair?>(null)
    val pendingPair: StateFlow<PendingPair?> = _pendingPair.asStateFlow()

    /** Device to open (widget / notification tap). */
    val openDevice = MutableStateFlow<String?>(null)

    val consents = LiveEvents.consents
    val ringing: StateFlow<Boolean> = LiveEvents.ringing

    /** Calls for the island: v3 live calls, else v2 relayed ones (older PCs), plus demo calls in debug recordings. */
    val calls: StateFlow<List<IslandCall>> = combine(repo.calls, UiOverrides.calls) { live, demo ->
        demo?.map { IslandCall(it, demo = true) } ?: live.map { IslandCall(it) }
    }.stateIn(viewModelScope, SharingStarted.Eagerly, emptyList())

    private val _contacts = MutableStateFlow<ContactsSyncBody?>(null)
    /** This phone's contacts (palette "call mom"); null until loaded. */
    val contacts: StateFlow<ContactsSyncBody?> = _contacts.asStateFlow()

    init {
        viewModelScope.launch(Dispatchers.IO) { Inbox.load(app) }
        viewModelScope.launch { repo.actionEvents.collect(::onEvent) }
    }

    fun toast(text: String, ok: Boolean? = true) {
        toastJob?.cancel()
        _toast.value = Toast(text, ok, ++seq)
        toastJob = viewModelScope.launch {
            delay(if (ok == false) 4000 else 2500)
            _toast.value = null
        }
    }

    private fun show(o: ActionOutcome) = toast(o.message, o.ok)

    private fun feedback(key: String, ok: Boolean, text: String, alsoToast: Boolean = false) {
        val f = Feedback(ok, text, ++seq)
        _feedback.update { it + (key to f) }
        if (alsoToast || !ok) toast(text, ok)
        viewModelScope.launch {
            delay(if (ok) 1500 else 4000)
            _feedback.update { m -> if (m[key]?.seq == f.seq) m - key else m }
        }
    }

    fun refresh() {
        if (_refreshing.value) return
        viewModelScope.launch {
            _refreshing.value = true
            try { repo.refresh(manual = true) } finally { _refreshing.value = false }
        }
    }

    /**
     * Retry on Home's "Can't reach your PCs" card: a fresh try on every transport, and an answer either way (the
     * card going away, or why it is still there), so the button never looks dead.
     */
    fun retryConnection() {
        if (_refreshing.value) return
        viewModelScope.launch {
            _refreshing.value = true
            val st = try { repo.refresh(manual = true) } finally { _refreshing.value = false }
            val agents = repo.settings.snapshot().agents
            if (agents.isEmpty() || agents.any { st.device(it.id)?.online == true }) return@launch
            val why = agents.firstNotNullOfOrNull { a -> st.agentErrors[a.id]?.let { "${a.name}: $it" } }
            toast(why?.let { "Still can't reach $it" } ?: "Still can't reach your PCs", false)
        }
    }

    private fun launchBusy(key: String, allowRepeat: Boolean = false, block: suspend () -> Unit) {
        synchronized(busyCount) {
            if (key in busyCount && !allowRepeat) return
            busyCount[key] = (busyCount[key] ?: 0) + 1
            _busy.value = busyCount.keys.toSet()
        }
        viewModelScope.launch {
            try {
                block()
            } finally {
                synchronized(busyCount) {
                    val n = (busyCount[key] ?: 1) - 1
                    if (n <= 0) busyCount.remove(key) else busyCount[key] = n
                    _busy.value = busyCount.keys.toSet()
                }
            }
        }
    }

    // --- ring signals ---

    private fun signal(deviceId: String, pulse: RingPulse) {
        val s = RingSignal(pulse, ++seq)
        _signals.update { it + (deviceId to s) }
        if (pulse != RingPulse.Pending) viewModelScope.launch {
            delay(SIGNAL_MS)
            _signals.update { m -> if (m[deviceId]?.seq == s.seq) m - deviceId else m }
        }
    }

    private fun clearSignal(deviceId: String) = _signals.update { m -> if (m[deviceId]?.pulse == RingPulse.Pending) m - deviceId else m }

    private fun resolved(deviceId: String, action: String, ok: Boolean, message: String?) {
        if (ok) {
            signal(deviceId, when (action) {
                Actions.WAKE -> RingPulse.Wake
                else -> RingPulse.Done
            })
            _haptic.tryEmit(HapticKind.Confirm)
        } else {
            signal(deviceId, RingPulse.Failed)
            _haptic.tryEmit(HapticKind.Reject)
            toast(message?.takeIf { it.isNotBlank() } ?: "${Actions.info(action).label} failed", false)
        }
    }

    /** V3-API 2: our own actions resolve here; actions started elsewhere animate the ring too. */
    private fun onEvent(e: ActionEvent) {
        val mine = inflight[e.actionId]
        val device = e.device.ifBlank { mine?.first.orEmpty() }
        if (device.isBlank()) return
        val action = e.action.ifBlank { mine?.second.orEmpty() }
        if (action.startsWith("call_")) {
            if (e.failed) toast(e.error ?: e.message ?: "Call action failed", false)
            return
        }
        if (!e.pending) {
            if (!finished.add(e.actionId)) return
            synchronized(finished) { while (finished.size > 64) finished.remove(finished.first()) }
        } else if (e.actionId in finished) return
        when {
            e.pending -> signal(device, RingPulse.Pending)
            e.done -> {
                inflight.remove(e.actionId)
                resolved(device, action, true, e.message)
            }
            e.failed -> {
                inflight.remove(e.actionId)
                _undos.update { list -> list.filterNot { device in it.deviceIds && it.deviceIds.size == 1 } }
                if (mine != null) resolved(device, action, false, e.error ?: e.message)
                else signal(device, RingPulse.Failed)
            }
        }
        val until = e.undoUntil
        if (until != null && until > System.currentTimeMillis() && !e.failed && (mine != null || e.pending)) {
            val name = state.value.device(device)?.name ?: "device"
            offerUndo(listOf(device), "${Actions.pendingVerb(action)} $name", until)
        }
    }

    // --- actions ---

    /**
     * Runs [action] on [d] optimistically: the ring sweeps at once, the live event (or the request's result) then
     * flashes or shakes it. Shutdown / restart go out with the Undo delay and show the Undo snackbar; [delaySec]
     * timers and [value] (volume) use the request path. Auth / hold happen before (the caller).
     */
    /** PROTOCOL 53: Coding mode back to its schedule (ends a hand choice). */
    fun codingAuto(d: Device) {
        launchBusy(actionKey(d, Actions.CODING_OFF)) {
            val r = repo.runAction(d.id, Actions.CODING_OFF, until = "auto", actionId = newActionId())
            if (!r.ok) toast(r.message, false) else toast("Coding mode follows its schedule again")
            repo.refresh()
        }
    }

    fun act(d: Device, action: String, delaySec: Int = 0, value: Int? = null) {
        if (action == Actions.PLAY_PAUSE && d.media != null) return mediaControl(d, MediaControl.PLAY_PAUSE)
        if (delaySec == 0 && value == null && !Actions.isToggle(action)) {
            // Live path: the repository emits pending → done | failed (with undoUntil for shutdown / restart).
            val id = newActionId()
            inflight[id] = d.id to action
            signal(d.id, RingPulse.Pending)
            repo.runAction(d.id, action, id)
            viewModelScope.launch {
                // a saved command may wait for the PC's own "Allow?" first: its answer still shows here
                delay(if (action.startsWith(Actions.CUSTOM_PREFIX)) OrbitRepository.ASK_TIMEOUT + 10_000L else ACTION_TIMEOUT_MS)
                if (inflight.remove(id) != null) clearSignal(d.id)
            }
            return
        }
        launchBusy(actionKey(d, action), allowRepeat = action == Actions.VOLUME_SET) {
            if (value != null) {
                // An actionId makes a retry after a dropped connection safe (V3-API 2).
                val r = repo.runAction(d.id, action, delaySec, value, newActionId())
                if (!r.ok) toast(r.message, false)
                else if (action == Actions.CODING_ON) { toast(r.message); repo.refresh() } // Coding mode for N minutes
                return@launchBusy
            }
            signal(d.id, RingPulse.Pending)
            if (Actions.isToggle(action) || Actions.isUndoable(action)) {
                val r = repo.runQuick(QuickAction.OnDevice(d.id, action), delaySec)
                resolved(d.id, action, r.ok, r.message)
                if (r.ok) toast(r.message)
            } else {
                val r = repo.runAction(d.id, action, delaySec, null)
                resolved(d.id, action, r.ok, r.message)
                if (r.ok) toast(r.message)
            }
            repo.refresh()
        }
    }

    /** Shortcuts / palette: any quick action except the clipboard (see [sendClipboard]); feedback on its chip. */
    fun runQuick(q: QuickAction, delaySec: Int = 0, alsoToast: Boolean = false) {
        if (q is QuickAction.OnDevice) {
            val d = state.value.device(q.deviceId) ?: return feedback(quickKey(q), false, "Device not found", true)
            if (alsoToast && !Actions.isUndoable(q.action) && delaySec == 0) toast("${Actions.info(q.action, d.customActions).label} · ${d.name}", null)
            return act(d, q.action, delaySec)
        }
        val key = quickKey(q)
        launchBusy(key) {
            val r = repo.runQuick(q, delaySec)
            feedback(key, r.ok, r.message, alsoToast)
            _haptic.tryEmit(if (r.ok) HapticKind.Confirm else HapticKind.Reject)
            if (q is QuickAction.AllPcs && r.ok && r.undo.isNotEmpty()) {
                offerUndo(r.undo, "${Actions.pendingVerb(q.action)} ${pcs(r.undo.size)}", System.currentTimeMillis() + Actions.UNDO_WINDOW_MS * 2, relabel = { n ->
                    "${Actions.pendingVerb(q.action)} ${pcs(n)}"
                })
            }
            if (r.ok) repo.refresh()
        }
    }

    private fun pcs(n: Int) = if (n == 1) "1 PC" else "$n PCs"

    private fun offerUndo(ids: List<String>, text: String, until: Long, relabel: ((Int) -> String)? = null) {
        if (ids.isEmpty()) return
        val now = System.currentTimeMillis()
        val offer = UndoOffer(text, ids, ++seq, now, until, relabel)
        _undos.update { list ->
            val older = list.mapNotNull { o ->
                val rest = o.deviceIds.filterNot { it in ids }
                when {
                    rest.size == o.deviceIds.size -> o
                    rest.isEmpty() -> null
                    else -> o.copy(text = o.relabel?.invoke(rest.size) ?: o.text, deviceIds = rest)
                }
            }
            (older + offer).takeLast(MAX_UNDOS)
        }
        viewModelScope.launch {
            delay((until - now).coerceAtLeast(1000L))
            _undos.update { list -> list.filterNot { it.seq == offer.seq } }
        }
    }

    fun undoNow() {
        val offer = undo.value ?: return
        _undos.update { list -> list.filterNot { it.seq == offer.seq } }
        offer.deviceIds.forEach { signal(it, RingPulse.Pending) }
        viewModelScope.launch {
            val r = repo.cancelPending(offer.deviceIds)
            offer.deviceIds.forEach { resolved(it, Actions.CANCEL, r.ok, r.message) }
            show(r)
            repo.refresh()
        }
    }

    fun runScene(scene: Scene, alsoToast: Boolean = false) = launchBusy(sceneKey(scene.id)) {
        val r = repo.runScene(scene.id)
        feedback(sceneKey(scene.id), r.ok, r.message, alsoToast)
        _haptic.tryEmit(if (r.ok) HapticKind.Confirm else HapticKind.Reject)
    }

    /** "Send clipboard" with Orbit focused (Android only lets the focused app read it). */
    fun sendClipboard(clip: ClipData?, alsoToast: Boolean = true) = launchBusy(quickKey(QuickAction.SendClipboard)) {
        val r = ClipSync.sendManual(getApplication(), clip)
        feedback(quickKey(QuickAction.SendClipboard), r.ok, r.message, alsoToast)
    }

    // --- media (PROTOCOL 22) ---

    fun mediaControl(d: Device, action: String, positionMs: Long? = null) = launchBusy(mediaKey(d), allowRepeat = true) {
        _haptic.tryEmit(HapticKind.Confirm)
        // Debug screen recordings: the demo backend answers device actions, not the media endpoint.
        val demo = dev.orbit.app.BuildConfig.DEBUG && repo.demo != null && action in DEMO_MEDIA
        val r = if (demo) repo.runAction(d.id, action) else repo.mediaControl(d.id, action, positionMs)
        if (demo) { repo.refresh(); return@launchBusy }
        when {
            !r.ok -> toast(r.message, false)
            action == MediaControl.OUTPUT_PICKER -> toast("Asked ${d.name} · tap the notification there")
            d.id != state.value.selfId -> { delay(800); repo.refresh() }
        }
    }

    suspend fun audioOutputs(d: Device): ApiResult<AudioOutputs> = repo.audioOutputs(d.id)

    fun setAudioOutput(d: Device, o: AudioOutput) = launchBusy(mediaKey(d) + "/output") {
        val r = repo.setAudioOutput(d.id, o.id)
        toast(if (r.ok) "${d.name}: ${o.name}" else r.message, r.ok)
        if (r.ok) repo.refresh()
    }

    // --- shortcuts (Quick pins + scenes) ---

    fun pins(s: SettingsData?, st: OrbitState): List<QuickAction> =
        Quick.effective(s?.quickPins, st.scenes, s?.let { repo.mainPc(it, st) })

    fun setQuickPins(ids: List<String>?) = viewModelScope.launch {
        store.setQuickPins(ids?.take(Quick.MAX_PINS))
        val app = getApplication<Application>()
        runCatching { Widgets.updateAll(app) }
        runCatching { ShortcutSync.push(app, pins(store.snapshot(), state.value), state.value) }
    }

    fun toggleQuick(q: QuickAction) {
        val cur = pins(settings.value, state.value).map { it.id }
        if (q.id in cur) {
            setQuickPins(cur - q.id)
            toast("Removed from Shortcuts")
        } else if (cur.size >= Quick.MAX_PINS) {
            toast("Shortcuts are full (${Quick.MAX_PINS}). Remove one first", false)
        } else {
            setQuickPins(cur + q.id)
            toast("Added to Shortcuts")
        }
    }

    fun moveQuick(q: QuickAction, by: Int) {
        val cur = pins(settings.value, state.value).map { it.id }
        val i = cur.indexOf(q.id)
        if (i >= 0) setQuickPins(cur.move(i, by))
    }

    fun setOnboarding(done: Boolean) = viewModelScope.launch { store.setOnboardingDone(done) }
    fun stopRinging() = Ringer.stop(getApplication())

    // --- send ---

    fun shareText(to: String, toName: String, text: String) = launchBusy("share") {
        store.setLastShareTarget(to)
        show(Messenger.shareText(getApplication(), to, toName, text))
    }

    /** [confirmed]: the user accepted the slow-Bluetooth warning. */
    fun shareFiles(to: String, toName: String, uris: List<Uri>, confirmed: Boolean = false) = launchBusy("share") {
        _slowShare.value = null
        store.setLastShareTarget(to)
        val app = getApplication<Application>()
        val ok = uris.filter { ShareActivity.isForeignContent(app, it) }
        if (ok.isEmpty()) return@launchBusy toast("Orbithread can't send that file", false)
        val files = ok.map { ShareActivity.outFile(app, it) }
        val bytes = files.sumOf { it.size.coerceAtLeast(0) }
        if (!confirmed && Messenger.slowOverBluetooth(app, to, bytes)) {
            _slowShare.value = SlowShare(to, toName, uris, Messenger.slowText(bytes))
            return@launchBusy
        }
        toast("Sending to $toName…", null)
        show(Messenger.shareFiles(app, to, toName, files))
    }

    // --- calls ---

    fun loadContacts() = viewModelScope.launch {
        _contacts.value = runCatching { PhoneContacts.sync(getApplication()) }.getOrDefault(ContactsSyncBody())
    }

    /** Asks another phone ([phoneId]) to call [number]; it confirms on that phone (PROTOCOL 19.6). */
    fun callVia(phoneId: String, phoneName: String, number: String, who: String) = launchBusy("call/$number") {
        store.setLastCallFrom(phoneId)
        val n = PhoneNumbers.sanitize(number) ?: return@launchBusy toast("Only digits and a leading + can be dialled", false)
        show(Messenger.send(getApplication(), Msgs.CALL_ACTION, phoneId, CallActionBody(action = Msgs.CALL_DIAL, number = n),
            "Asked $phoneName to call $who · confirm there"))
    }

    /** Island buttons: answer | decline | hangup. */
    fun callAction(call: IslandCall, action: String) {
        _haptic.tryEmit(HapticKind.Confirm)
        val c = call.info
        when {
            call.demo -> UiOverrides.act(viewModelScope, c, action)
            else -> repo.callAction(c.phoneId, action)
        }
    }

    // --- pairing ---

    /**
     * orbit://pair?v=2… from the in-app QR scanner, or a VIEW intent ([external]): never pairs by itself, only asks.
     * An already-paired PC id is replaced only after an explicit dialog, and never from an external link (PROTOCOL 19.2).
     * An external link only fills in the "Pair a device" screen ([PendingPair.fromLink]); its own button pairs.
     */
    fun pair(uri: String, external: Boolean = false) {
        if (dev.orbit.shared.PhonePairUri.isPhone(uri)) return offerPhonePair(uri, external)
        val info = PairUri.parse(uri) ?: return toast("Not an Orbithread pairing code (update Orbithread on the PC?)", false)
        if (_pairing.value) return
        viewModelScope.launch { offerPair(info, external) }
    }

    private suspend fun offerPair(info: PairInfo, external: Boolean) {
        if (external && _pendingPair.value != null) return
        val old = store.snapshot().agent(info.id)
        if (old != null && external) {
            return toast("${old.name} is already paired. To replace that pairing, scan its code in Orbithread (Settings → Pair a device)", false)
        }
        _pendingPair.value = PendingPair(info, old, fromLink = external)
    }

    fun cancelPair() { _pendingPair.value = null }

    /** [shareReads]: the user left "Let <PC> read texts, contacts and call log" on (PROTOCOL 19.6). */
    fun confirmPair(pp: PendingPair, shareReads: Boolean = false) {
        val info = pp.info
        _pendingPair.value = null
        if (_pairing.value) return
        _pairing.value = true
        toast("Pairing with ${info.name}…", null)
        viewModelScope.launch {
            try {
                show(repo.pair(info, confirmedReplace = pp.old != null, shareReads = shareReads))
            } finally {
                _pairing.value = false
            }
        }
    }

    private fun submit(block: suspend () -> ActionOutcome, done: (ActionOutcome) -> Unit) {
        viewModelScope.launch {
            val r = try {
                block()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                ActionOutcome(false, e.message ?: "Failed")
            }
            if (r.ok) show(r)
            done(r)
        }
    }

    fun addAgent(host: String, port: Int, code: String, done: (ActionOutcome) -> Unit) = viewModelScope.launch {
        val (info, err) = try {
            repo.probe(host, port, PairCode.normalize(code))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            null to (e.message ?: "Failed")
        }
        if (info != null) offerPair(info, external = false)
        done(ActionOutcome(info != null, err ?: ""))
    }

    /** Typed-code pairing on the home network (HOMEFIRST): finds the PC, then asks like a scanned QR. */
    fun addByCode(typed: String, done: (ActionOutcome) -> Unit) = viewModelScope.launch {
        val (info, err) = try {
            repo.findByCode(typed)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            null to (e.message ?: "Failed")
        }
        if (info != null) offerPair(info, external = false)
        done(ActionOutcome(info != null, err ?: ""))
    }

    fun addExtraDevice(name: String, host: String, kind: String, done: (ActionOutcome) -> Unit) =
        submit({ repo.addExtraDevice(name, host, kind) }, done)

    fun removeAgent(id: String, name: String) = viewModelScope.launch {
        repo.removeAgent(id)
        toast("Removed $name")
    }

    fun removeExtraDevice(d: Device) = viewModelScope.launch {
        // PHONE-LINK 5: one of this phone's tags (association + links + stored state), then a fresh report
        if (dev.orbit.app.tags.OwnTags.isTag(getApplication(), d)) dev.orbit.app.tags.OwnTags.remove(getApplication(), d.id).also { repo.refresh() }
        else repo.removeExtraDevice(d.id)
        Widgets.updateAll(getApplication())
        toast("Removed ${d.name}")
    }

    fun setHidden(d: Device, hidden: Boolean) = viewModelScope.launch {
        repo.setHidden(d.id, hidden)
        toast(if (hidden) "${d.name} hidden · Settings → Paired devices → Hidden devices" else "${d.name} shown")
    }

    fun rename(d: Device, name: String) = viewModelScope.launch {
        when {
            d.id == state.value.selfId -> store.setPhoneName(name)
            isExtra(d) -> store.snapshot().extraDevices.firstOrNull { it.id == d.id }?.let { store.updateExtraDevice(it.copy(name = name)) }
            else -> return@launch
        }
        repo.refresh(manual = true)
    }

    fun canRename(d: Device) = d.id == state.value.selfId || isExtra(d)
    fun isExtra(d: Device) = d.id.startsWith("x:") && d.source == "manual" || dev.orbit.app.tags.OwnTags.isTag(getApplication(), d)

    // --- settings ---

    fun setForwardOtp(on: Boolean) = viewModelScope.launch { store.setForwardOtp(on) }
    fun setLanEnabled(on: Boolean) = viewModelScope.launch { repo.setLanEnabled(on) }

    fun setPhoneName(name: String?) = viewModelScope.launch {
        store.setPhoneName(name)
        repo.refresh(manual = true)
    }

    fun setReportEnabled(on: Boolean) = viewModelScope.launch { store.setReportEnabled(on) }

    fun setWidgetDeviceIds(ids: List<String>) = viewModelScope.launch {
        store.setWidgetDeviceIds(ids)
        val app = getApplication<Application>()
        runCatching { Widgets.updateAll(app) }
    }

    fun setBluetoothShown(id: String, shown: Boolean) = viewModelScope.launch {
        store.setBluetoothShown(id, shown)
        repo.refresh()
    }

    suspend fun bonded(): List<Accessory> = BluetoothCollector.bonded(getApplication())

    // ---- Turn Orbit off (service/OrbitPower.kt) ----
    /** True while Orbit is off on this phone. */
    val orbitOff: StateFlow<Boolean> = dev.orbit.app.service.OrbitPower.off
    private val _powerBusy = MutableStateFlow(false)
    /** Turning Orbit off or on is under way (the off side tells the PCs first, up to 2 s). */
    val powerBusy: StateFlow<Boolean> = _powerBusy.asStateFlow()

    /** Turns Orbit off or on; runs to its end even when the screen goes away. */
    fun setOrbitOff(off: Boolean) {
        if (_powerBusy.value) return
        _powerBusy.value = true
        val app = getApplication<Application>()
        powerScope.launch {
            try { if (off) dev.orbit.app.service.OrbitPower.turnOff(app) else dev.orbit.app.service.OrbitPower.turnOn(app) } finally { _powerBusy.value = false }
        }
    }

    fun setRunInBackground(on: Boolean) = viewModelScope.launch {
        store.setRunInBackground(on)
        val app = getApplication<Application>()
        if (on) OrbitService.ensureRunningNow(app) else OrbitService.stop(app)
    }

    fun setShowOtherNotifications(on: Boolean) = viewModelScope.launch { store.setShowOtherNotifications(on) }
    fun setPopupApp(key: String, allowed: Boolean) = viewModelScope.launch { store.setPopupApp(key, allowed) }
    /** PROTOCOL 19.6: "Send texts and make calls without asking" for one paired PC. */
    fun setTelGrant(pcId: String, on: Boolean) = viewModelScope.launch { store.setTelGrant(pcId, on) }
    /** PROTOCOL 19.6: "Read texts, contacts and call log" for one paired PC. */
    fun setTelRead(pcId: String, on: Boolean) = viewModelScope.launch { store.setTelRead(pcId, on) }

    fun setClipboardSync(on: Boolean) = viewModelScope.launch { store.setClipboardSync(on) }
    // docs/SYNC.md §1: the two sync flags are shared by every device (broadcast as sync_settings).
    fun setSyncMedia(on: Boolean) = viewModelScope.launch {
        val s = store.snapshot()
        dev.orbit.app.sync.DeviceSync.setFlags(getApplication(), on, s.syncDnd)
    }
    fun setSyncDnd(on: Boolean) = viewModelScope.launch {
        val s = store.snapshot()
        dev.orbit.app.sync.DeviceSync.setFlags(getApplication(), s.syncMedia, on)
    }
    fun setAppLock(on: Boolean) = viewModelScope.launch { store.setAppLock(on) }
    fun setLockActions(on: Boolean) = viewModelScope.launch { store.setLockActions(on) }
    fun setLowBatteryAlerts(on: Boolean) = viewModelScope.launch { store.setLowBatteryAlerts(on) }
    fun setFullChargeAlerts(on: Boolean) = viewModelScope.launch { store.setFullChargeAlerts(on) }

    /** Modules (REDESIGN 3): Calls and Notifications map onto their v2 switches; the repository owns the module set. */
    fun setModule(id: String, on: Boolean) = viewModelScope.launch {
        when (id) {
            ModuleIds.CALLS -> store.setShareTelephony(on)
            ModuleIds.NOTIFICATIONS -> store.setSendNotifications(on)
        }
        repo.setModule(id, on)
    }

    /** [accessoryId] without "acc:". */
    fun setLeftBehind(accessoryId: String, on: Boolean) = viewModelScope.launch {
        store.setLeftBehind(accessoryId, on)
        if (!on) LastSeen.stopWatching(getApplication(), accessoryId)
    }

    /** "They're with me": mute the left-behind alert until the accessory reconnects. */
    fun withMe(d: Device) = viewModelScope.launch {
        LastSeen.mute(getApplication(), d.id.removePrefix("acc:"))
        toast("Alert muted until ${d.name} reconnects")
    }

    // --- phone ↔ phone link (docs/PHONE-LINK.md) ---

    val phoneStore = dev.orbit.app.phonelink.PhoneStore.get(app)
    val phoneHost = dev.orbit.app.phonelink.PhoneHost.get(app)
    val phoneLink = repo.phoneLink

    private val _pendingPhone = MutableStateFlow<dev.orbit.shared.PhonePairInfo?>(null)
    /** A scanned phone code waiting for "Pair with Pixel 8?". */
    val pendingPhone: StateFlow<dev.orbit.shared.PhonePairInfo?> = _pendingPhone.asStateFlow()

    init {
        viewModelScope.launch { phoneHost.paired.collect { name -> toast("$name paired"); _haptic.tryEmit(HapticKind.Confirm) } }
    }

    /** A phone's pairing QR: only from the in-app scanner (a link from another app never pairs, PROTOCOL 19.2). */
    private fun offerPhonePair(uri: String, external: Boolean) {
        if (external) return toast("Scan the other phone's code in Orbithread (Settings → Paired devices → Paired phones)", false)
        val info = dev.orbit.shared.PhonePairUri.parse(uri) ?: return toast("Not an Orbithread phone code (update Orbithread on that phone?)", false)
        _pendingPhone.value = info
    }

    fun cancelPhonePair() { _pendingPhone.value = null }

    fun confirmPhonePair(info: dev.orbit.shared.PhonePairInfo) {
        _pendingPhone.value = null
        if (_pairing.value) return
        _pairing.value = true
        toast("Pairing with ${info.name}…", null)
        viewModelScope.launch {
            try {
                val r = phoneLink.pair(info)
                show(r)
                _haptic.tryEmit(if (r.ok) HapticKind.Confirm else HapticKind.Reject)
                if (r.ok) repo.refresh(manual = true)
            } finally { _pairing.value = false }
        }
    }

    /** "Pair a phone": shows this phone's code. The service must run (it hosts the server). */
    suspend fun startPhonePairing(): Pair<dev.orbit.shared.PhonePairInfo?, String?> {
        val app = getApplication<Application>()
        if (store.snapshot().runInBackground) OrbitService.ensureRunningNow(app)
        repeat(20) { if (phoneHost.isRunning) return@repeat; delay(100) }
        return phoneHost.startPairing()
    }

    fun stopPhonePairing() = phoneHost.stopPairing()

    fun setPhoneTrust(id: String, trust: String) { phoneStore.editPhone(id) { it.copy(trust = dev.orbit.shared.PhoneTrust.clean(trust)) }; phoneHost.api.publishDevices() }
    fun setPhoneLeftBehind(id: String, on: Boolean) {
        phoneStore.editPhone(id) { it.copy(leftBehind = on) }
        if (!on) dev.orbit.app.notify.Notifier.cancel(getApplication(), dev.orbit.app.phonelink.PhoneLeftBehind.tag(id), dev.orbit.app.notify.Notifier.ID_ITEM)
    }
    fun setShareLocation(on: Boolean) { phoneStore.setShareLocation(on); phoneHost.api.publishDevices() }

    fun unpairPhone(id: String, name: String) = viewModelScope.launch {
        phoneLink.unpair(id)
        repo.refresh(manual = true)
        toast("Unpaired $name")
    }


    companion object {
        /** Outlives the screen: turning Orbit off or on always finishes. */
        private val powerScope = kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.SupervisorJob() + Dispatchers.IO)

        fun actionKey(d: Device, action: String) = "${d.id}/$action"
        fun sceneKey(id: String) = "scene/$id"
        fun quickKey(q: QuickAction) = "quick/${q.id}"
        fun mediaKey(d: Device) = "${d.id}/media"
        private const val MAX_UNDOS = 4
        private const val SIGNAL_MS = 1_600L
        private const val ACTION_TIMEOUT_MS = 20_000L
        /** How long a phone setting waits for the next tap before it is sent. */
        private val DEMO_MEDIA = setOf(MediaControl.PLAY_PAUSE, MediaControl.NEXT, MediaControl.PREVIOUS)
        private const val ID_CHARS = "abcdefghijklmnopqrstuvwxyz0123456789"

        fun newActionId(): String = "p" + (1..15).map { ID_CHARS[Random.nextInt(ID_CHARS.length)] }.joinToString("")
    }
}

/** V3-API 5 module ids. */
object ModuleIds {
    const val CALLS = "calls"
    const val NOTIFICATIONS = "notifications"
    const val REMOTE = "remote"
}
