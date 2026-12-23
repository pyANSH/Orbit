// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.shared.ApiResult
import dev.orbit.shared.HomeCamera
import dev.orbit.shared.HomeClip
import dev.orbit.shared.HomeCommand
import dev.orbit.shared.HomeDevice
import dev.orbit.shared.HomeView
import dev.orbit.shared.OrbitApi
import dev.orbit.shared.SmartHome
import dev.orbit.shared.Times
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.launch
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import kotlin.math.roundToInt

// Home (PROTOCOL 54) of one PC: devices grouped by kind, scenes, cameras, clips and routines. Everything goes through
// the PC; the screen refetches on the PC's "home" event and, while no event stream is up, every few seconds.

/** What the Home screen shows and does for the PC [pcId]. Its calls run in [scope] (the screen's). */
@Stable
internal class SmartHomeModel(private val repo: OrbitRepository, val pcId: String, private val scope: CoroutineScope) {
    var view by mutableStateOf<HomeView?>(null); private set
    var clips by mutableStateOf<List<HomeClip>>(emptyList()); private set
    /** Why the last fetch failed (the PC's own words: Home off, permission refused, not running). */
    var problem by mutableStateOf<String?>(null); private set
    /** A failed control or scene, shown under the header until the next success. */
    var note by mutableStateOf<String?>(null)
    var loading by mutableStateOf(true); private set
    /** A protected device the user is turning off, and the command: the warning shows until they answer (PROTOCOL 54.13). */
    var askOff by mutableStateOf<Pair<HomeDevice, HomeCommand>?>(null)
    private var fetching: Job? = null

    private val calls = dev.orbit.app.data.HomeCalls(repo, pcId)
    private suspend fun api(timeout: Int = 8000): OrbitApi? = calls.api(timeout)

    fun refresh(withClips: Boolean = true) {
        if (fetching?.isActive == true) return
        fetching = scope.launch {
            when (val r = calls.state() ?: run { problem = "Not paired with this PC"; loading = false; return@launch }) {
                is ApiResult.Ok -> { view = r.value; problem = r.value.error?.takeIf { it.isNotBlank() } }
                is ApiResult.Err -> problem = dev.orbit.app.data.HomeCalls.explain(r, view?.pc)
            }
            if (withClips && view != null) (api()?.homeClips() as? ApiResult.Ok)?.let { clips = it.value.clips }
            loading = false
        }
    }

    fun control(d: HomeDevice, cmd: HomeCommand) {
        if (SmartHome.needsConfirm(d, cmd)) { askOff = d to cmd; return } // the warning first; Turn off sends confirm
        // Shown at once; the PC's answer (or the next refresh) puts the real state back.
        view = view?.let { v -> v.copy(devices = v.devices.map { if (it.id == d.id) dev.orbit.app.data.HomeCalls.optimistic(it, cmd) else it }) }
        scope.launch {
            val r = calls.control(d.id, cmd) ?: return@launch
            when (r) {
                is ApiResult.Ok -> {
                    note = null
                    view = view?.let { v -> v.copy(devices = v.devices.map { if (it.id == d.id) it.copy(state = r.value) else it }) }
                }
                is ApiResult.Err -> {
                    // protected on the PC since this screen last looked: ask now
                    if (SmartHome.protectedRefusal(r.code, r.message) && cmd.confirm != true) askOff = d.copy(protected = true) to cmd
                    else note = "${d.name}: ${r.message}"
                    refresh(withClips = false)
                }
            }
        }
    }

    fun runScene(id: String, name: String) = scope.launch {
        note = dev.orbit.app.data.HomeCalls.sceneProblem(calls.scene(id) ?: return@launch)?.let { "$name: $it" }
    }

    fun arm(c: HomeCamera, on: Boolean) {
        view = view?.let { v -> v.copy(cameras = v.cameras.map { if (it.id == c.id) it.copy(armed = on) else it }) }
        scope.launch {
            val r = api()?.homeArm(c.id, on) ?: return@launch
            if (r is ApiResult.Err) { note = "${c.name}: ${r.message}"; refresh(withClips = false) }
        }
    }

    fun delete(clip: HomeClip) {
        val path = SmartHome.clipPath(clip) ?: return
        clips = clips - clip
        scope.launch {
            val r = api()?.homeClipDelete(path) ?: return@launch
            if (r is ApiResult.Err) { note = "Couldn't delete the clip: ${r.message}"; refresh() }
        }
    }

    fun cameraName(id: String): String = view?.cameras?.firstOrNull { it.id == id }?.name ?: "Camera"
}

/**
 * The Home screen of the PC [pcId]; [openCamera] opens that camera's live view once the state has it (an alert),
 * [openRoutine] that routine (a rule id, from the app's Home screen).
 */
@Composable
internal fun SmartHomeScreen(pcId: String, openCamera: String?, onBack: () -> Unit, openRoutine: String? = null) {
    val c = Orbit.colors
    val context = LocalContext.current
    val repo = remember { OrbitRepository.get(context) }
    val scope = rememberCoroutineScope()
    val m = remember(pcId) { SmartHomeModel(repo, pcId, scope) }
    val state by repo.state.collectAsStateWithLifecycle()
    val liveAgents by repo.liveAgents.collectAsStateWithLifecycle()
    val pcName = state.device(pcId)?.name ?: m.view?.pc ?: "PC"
    var live by remember { mutableStateOf<HomeCamera?>(null) }
    var pendingCamera by remember { mutableStateOf(openCamera) }
    var playing by remember { mutableStateOf<HomeClip?>(null) }
    var deleting by remember { mutableStateOf<HomeClip?>(null) }

    // Fresh on every return to the screen; then the PC's "home" events (throttled), or a poll without a stream.
    LifecycleResumeEffect(pcId) {
        m.refresh()
        val events = scope.launch {
            repo.homeChanged.filter { it == pcId }.collect { delay(400); m.refresh() }
        }
        onPauseOrDispose { events.cancel() }
    }
    LaunchedEffect(pcId, pcId in liveAgents) {
        if (pcId in liveAgents) return@LaunchedEffect
        while (true) { delay(SmartHome.POLL_MS); m.refresh() }
    }
    LaunchedEffect(m.view, pendingCamera) {
        val id = pendingCamera ?: return@LaunchedEffect
        m.view?.cameras?.firstOrNull { it.id == id }?.let { live = it; pendingCamera = null }
    }

    Box(Modifier.fillMaxSize().background(c.bg)) {
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).navigationBarsPadding()) {
            ScreenHeader("Home", pcName, onBack = onBack) { IconBtn(R.drawable.ic_refresh, "Refresh", { m.refresh() }, tint = c.text) }
            ProgressLine(m.loading)
            Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                (m.note ?: m.problem)?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad, modifier = Modifier.padding(4.dp)) }
                val v = m.view
                if (v != null) {
                    if (v.scenes.isNotEmpty()) {
                        SectionLabel("Scenes")
                        Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            v.scenes.forEach { s -> TextChip(s.name.ifEmpty { "Scene" }, icon = R.drawable.ic_sparkles) { m.runScene(s.id, s.name) } }
                        }
                    }
                    SmartHome.groups(v.devices).forEach { (label, list) ->
                        SectionLabel(label)
                        Panel { list.forEachIndexed { i, d -> if (i > 0) Divider(); DeviceRow(d, m) } }
                    }
                    if (v.cameras.isNotEmpty()) {
                        SectionLabel("Cameras")
                        Panel {
                            v.cameras.forEachIndexed { i, cam ->
                                if (i > 0) Divider()
                                SettingRow(cam.name.ifEmpty { "Camera" }, SmartHome.motionLine(cam), { live = cam }, icon = R.drawable.ic_camera,
                                    subtitleColor = if (cam.motion.motion || !cam.motion.error.isNullOrBlank()) c.warn else c.muted) {
                                    NamedSwitch(cam.armed, "Armed: ${cam.name}") { on -> m.arm(cam, on) }
                                }
                            }
                        }
                    }
                    if (m.clips.isNotEmpty()) {
                        SectionLabel("Clips")
                        Panel {
                            m.clips.take(MAX_CLIPS).forEachIndexed { i, clip ->
                                if (i > 0) Divider()
                                SettingRow(m.cameraName(clip.camera), SmartHome.clipLine(clip, clipTime(clip.start)), { playing = clip }, icon = R.drawable.ic_play) {
                                    IconBtn(R.drawable.ic_trash, "Delete clip", { deleting = clip })
                                }
                            }
                        }
                    }
                    SmartHomeRoutines(m, openRoutine)
                    if (v.devices.isEmpty() && v.cameras.isEmpty() && m.problem == null) {
                        Text("Nothing in Home yet: add devices and cameras in Orbithread on $pcName.", style = MaterialTheme.typography.bodyMedium,
                            color = c.muted, modifier = Modifier.padding(4.dp))
                    }
                }
                Spacer(Modifier.height(24.dp))
            }
        }
    }
    live?.let { cam -> CameraLiveView(pcId, m.view?.cameras?.firstOrNull { it.id == cam.id } ?: cam) { live = null } }
    playing?.let { clip ->
        ClipPlayer(pcId, pcName, clip, "${m.cameraName(clip.camera)} · ${clipTime(clip.start)}") { playing = null }
    }
    m.askOff?.let { (d, cmd) ->
        ConfirmDialog(SmartHome.protectedTitle(d), "Turn off", { m.askOff = null; m.control(d, cmd.copy(confirm = true)) }, { m.askOff = null },
            text = SmartHome.PROTECTED_TEXT)
    }
    deleting?.let { clip ->
        ConfirmDialog("Delete this clip?", "Delete", { m.delete(clip); deleting = null }, { deleting = null },
            text = "${m.cameraName(clip.camera)}, ${clipTime(clip.start)}. It is deleted on $pcName.")
    }
}

/**
 * One device: its switch, and what its kind needs: a light's brightness (and colour temperature when it reports one), a
 * cover's position, a thermostat's target, a lock's button, a scene's Run, an inverter's readouts. Read-only devices
 * only show their state.
 */
@Composable
private fun DeviceRow(d: HomeDevice, m: SmartHomeModel) {
    val c = Orbit.colors
    val s = d.state
    val bad = s != null && (!s.online || !s.error.isNullOrBlank())
    val live = s != null && s.online && d.readOnly != true
    val icon = when (d.kind) {
        SmartHome.SENSOR -> R.drawable.ic_radar
        SmartHome.INVERTER -> if (s?.inverter?.onBattery == true) R.drawable.ic_battery_low else R.drawable.ic_battery_charging
        SmartHome.LOCK -> R.drawable.ic_lock
        SmartHome.SCENE -> R.drawable.ic_sparkles
        SmartHome.AC -> R.drawable.ic_leaf
        SmartHome.READING, SmartHome.OTHER -> R.drawable.ic_other
        else -> R.drawable.ic_plug
    }
    Column {
        SettingRow(d.name.ifEmpty { "Device" }, SmartHome.line(d), icon = icon, subtitleColor = if (bad) c.bad else c.muted) {
            when {
                !live -> Unit
                d.kind == SmartHome.SCENE -> TextBtn("Run", { m.control(d, HomeCommand(on = true)) }, c.accent)
                d.kind == SmartHome.LOCK && s?.locked != null ->
                    TextBtn(if (s.locked == true) "Unlock" else "Lock", { m.control(d, HomeCommand(locked = s.locked != true)) }, c.accent)
                SmartHome.switchable(d) && s?.on != null -> NamedSwitch(s.on == true, d.name) { on -> m.control(d, HomeCommand(on = on)) }
            }
        }
        if (d.kind == SmartHome.INVERTER) {
            SmartHome.inverterLines(s?.inverter).forEach { (k, v) ->
                Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 1.dp)) {
                    Text(k, style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.weight(0.4f))
                    Text(v, style = MaterialTheme.typography.bodySmall,
                        color = if (k == "Power" && s?.inverter?.onBattery == true) c.bad else c.text, modifier = Modifier.weight(0.6f))
                }
            }
        }
        if (!live || s == null) return@Column
        if (d.kind == SmartHome.LIGHT && s.on == true) {
            s.brightness?.let { b -> LevelSlider("Brightness: ${d.name}", b) { m.control(d, HomeCommand(brightness = it)) } }
            s.temp?.let { t -> LevelSlider("Colour temperature: ${d.name}", t) { m.control(d, HomeCommand(temp = it)) } }
        }
        if (d.kind == SmartHome.COVER) s.position?.let { p -> LevelSlider("Position: ${d.name}", p) { m.control(d, HomeCommand(position = it)) } }
        if (d.kind == SmartHome.AC && s.on == true) s.target?.let { t ->
            Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                TextBtn("−", { m.control(d, HomeCommand(target = SmartHome.nudge(t, false))) }, c.accent)
                Text("Set to ${SmartHome.words(t.toString().removeSuffix(".0"))}°", style = MaterialTheme.typography.bodyMedium, color = c.text,
                    modifier = Modifier.padding(top = 10.dp))
                TextBtn("+", { m.control(d, HomeCommand(target = SmartHome.nudge(t, true))) }, c.accent)
            }
        }
    }
}

/** 0–100 slider that sends once the finger lifts. */
@Composable
private fun LevelSlider(label: String, value: Int, onSet: (Int) -> Unit) {
    val c = Orbit.colors
    var drag by remember(value) { mutableFloatStateOf(value.toFloat()) }
    Slider(
        drag, { drag = it }, valueRange = 0f..100f,
        onValueChangeFinished = { onSet(drag.roundToInt()) },
        colors = SliderDefaults.colors(thumbColor = c.accent, activeTrackColor = c.accent, inactiveTrackColor = c.line),
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp).semantics { contentDescription = label },
    )
}

private const val MAX_CLIPS = 50

private val CLIP_TIME = DateTimeFormatter.ofPattern("d MMM HH:mm")

/** A clip's start in this phone's time: "13 Dec 10:15". */
internal fun clipTime(rfc3339: String): String =
    Times.parse(rfc3339)?.atZone(ZoneId.systemDefault())?.format(CLIP_TIME) ?: ""
