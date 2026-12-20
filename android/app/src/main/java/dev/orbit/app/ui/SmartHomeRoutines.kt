// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.shared.ApiResult
import dev.orbit.shared.HomeView
import dev.orbit.shared.Routines
import dev.orbit.shared.SmartHome
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonObject

// Routines on the Home screen: the PC's rules (GET / PUT /api/rules) listed in words, switched on and off, and edited
// with the Home kinds. A rule is edited as the JSON object the PC sent, so what the phone doesn't show is kept.

/** Names of the PC's Home devices, cameras and scenes for the rules' labels. */
internal fun homeNames(v: HomeView?) = Routines.Names { id ->
    v?.devices?.firstOrNull { it.id == id }?.name ?: v?.cameras?.firstOrNull { it.id == id }?.name
        ?: v?.scenes?.firstOrNull { it.id == id }?.name
}

/**
 * [open]: a rule id to show at once (from the app's Home screen): the list loads and that routine opens. [title] and
 * [one] name the list: "Routines" on the Home screen; a PC's name and "trigger" in Settings → Automations.
 */
@Composable
internal fun SmartHomeRoutines(m: SmartHomeModel, open: String? = null, title: String = "Routines", one: String = "routine") {
    val c = Orbit.colors
    val context = LocalContext.current
    val repo = remember { OrbitRepository.get(context) }
    val scope = rememberCoroutineScope()
    var rules by remember { mutableStateOf<List<JsonObject>?>(null) }
    var problem by remember { mutableStateOf<String?>(null) }
    var editing by remember { mutableStateOf<JsonObject?>(null) }
    var saving by remember { mutableStateOf(false) }
    val names = homeNames(m.view)

    // Asked for only when wanted: a PC may ask its user before it shows its rules (the scenes permission). A routine
    // tapped on the app's Home screen is wanted: that PC answered for Home already.
    var asked by remember { mutableStateOf(if (open != null) 1 else 0) }
    var pending by remember { mutableStateOf(open) }
    LaunchedEffect(m.pcId, asked) {
        if (asked == 0) return@LaunchedEffect
        if (m.view == null) m.refresh(withClips = false) // the devices' names, when the Home screen hasn't read them
        val r = repo.agentClient(m.pcId, 8000)?.rulesJson()
        if (r is ApiResult.Ok) rules = Routines.parse(r.value) else if (r is ApiResult.Err) problem = r.message
    }
    LaunchedEffect(rules, pending) {
        val id = pending ?: return@LaunchedEffect
        val list = rules ?: return@LaunchedEffect
        pending = null
        list.firstOrNull { Routines.id(it) == id }?.let { editing = it }
    }

    /** Saves the whole list; the PC's answer (the list as saved, with new ids) replaces it. */
    fun save(next: List<JsonObject>, done: () -> Unit = {}) {
        saving = true
        scope.launch {
            val r = repo.agentClient(m.pcId, 8000)?.putRulesJson(Routines.encode(next))
            saving = false
            when (r) {
                is ApiResult.Ok -> { rules = Routines.parse(r.value); problem = null; done() }
                is ApiResult.Err -> problem = Routines.saveError(r.code, r.message)
                null -> problem = "Not paired with this PC"
            }
        }
    }

    val list = rules ?: run {
        SectionLabel(title) { if (asked == 0 || problem != null) TextBtn("Show", { problem = null; asked++ }, c.accent) }
        problem?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad, modifier = Modifier.padding(4.dp)) }
        return
    }
    SectionLabel(title) { TextBtn("New", { editing = Routines.newRule("", Routines.trigger(Routines.LEAVE_HOME)) }, c.accent) }
    problem?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad, modifier = Modifier.padding(4.dp)) }
    val named = one.replaceFirstChar { it.uppercase() }
    if (list.isEmpty()) {
        Text("No ${one}s yet. For example: when you leave home, arm the cameras.", style = MaterialTheme.typography.bodySmall,
            color = c.muted, modifier = Modifier.padding(4.dp))
    } else Panel {
        list.forEachIndexed { i, r ->
            if (i > 0) Divider()
            SettingRow(Routines.name(r).ifEmpty { named }, Routines.summary(r, names), { editing = r }) {
                NamedSwitch(Routines.enabled(r), Routines.name(r).ifEmpty { named }) { on ->
                    save(Routines.put(list, Routines.id(r), Routines.withEnabled(r, on)))
                }
            }
        }
    }
    editing?.let { r ->
        RoutineEditor(r, m.view, one, saving, problem,
            onSave = { edited -> save(Routines.put(list, Routines.id(r), edited)) { editing = null } },
            onDelete = if (Routines.id(r).isEmpty()) null else { { save(Routines.remove(list, Routines.id(r))) { editing = null } } },
            onDismiss = { editing = null })
    }
}

/** One routine's editor: name, trigger, conditions and actions. Parts it can't make are listed and kept. */
@Composable
private fun RoutineEditor(
    start: JsonObject, v: HomeView?, one: String, saving: Boolean, problem: String?,
    onSave: (JsonObject) -> Unit, onDelete: (() -> Unit)?, onDismiss: () -> Unit,
) {
    val c = Orbit.colors
    val names = homeNames(v)
    var rule by remember(start) { mutableStateOf(start) }
    var name by remember(start) { mutableStateOf(Routines.name(start)) }
    val t = Routines.trigger(rule)
    val cameras = listOf("" to "Any") + v?.cameras.orEmpty().map { it.id to it.name }
    val sensors = listOf("" to "Any") + v?.devices.orEmpty().filter { it.kind == SmartHome.SENSOR }.map { it.id to it.name }
    val switches = listOf("" to "Any") + v?.devices.orEmpty().filter { SmartHome.switchable(it) }.map { it.id to it.name }
    val inverters = listOf("" to "Any") + v?.devices.orEmpty().filter { it.kind == SmartHome.INVERTER }.map { it.id to it.name }
    fun setTrigger(type: String, device: String = "", kind: String = "", percent: Int? = null) {
        rule = Routines.withTrigger(rule, Routines.trigger(type, device, kind, percent))
    }
    val tType = Routines.type(t)
    val tDevice = (t["device"] as? kotlinx.serialization.json.JsonPrimitive)?.content.orEmpty()
    val tKind = (t["kind"] as? kotlinx.serialization.json.JsonPrimitive)?.content.orEmpty()

    val savedName = name.trim().ifEmpty { Routines.triggerLabel(t, names) }.take(Routines.MAX_NAME)
    val invalid = Routines.problem(rule, savedName)
    AlertDialog(
        onDismissRequest = onDismiss,
        confirmButton = {
            PrimaryButton("Save", { onSave(Routines.withName(rule, savedName)) }, busy = saving, enabled = invalid == null)
        },
        dismissButton = {
            Row {
                onDelete?.let { TextBtn("Delete", it, c.danger) }
                TextBtn("Cancel", onDismiss, c.muted)
            }
        },
        title = { Text(if (Routines.id(start).isEmpty()) "New $one" else one.replaceFirstChar { it.uppercase() }, style = MaterialTheme.typography.titleLarge) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Field(name, { name = it.take(60) }, "Name", placeholder = Routines.triggerLabel(t, names))
                Heading("When")
                if (tType !in Routines.NEW_TRIGGERS) Text(Routines.triggerLabel(t, names), color = c.text) // kept as the PC has it
                Chips(Routines.NEW_TRIGGERS.map { it to Routines.typeName(it) }, tType) { setTrigger(it) }
                when (tType) {
                    Routines.CAMERA_MOTION -> Chips(cameras, tDevice) { setTrigger(tType, it) }
                    Routines.SENSOR -> {
                        Chips(sensors, tDevice) { setTrigger(tType, it, tKind) }
                        Chips(Routines.SENSOR_KINDS.map { it to if (it.isEmpty()) "Any change" else SmartHome.sensorLabel(it).let { l -> if (it == "clear") "Clear" else l } }, tKind) {
                            setTrigger(tType, tDevice, it)
                        }
                    }
                    Routines.DEVICE_STATE -> {
                        Chips(switches, tDevice) { setTrigger(tType, it, tKind) }
                        Chips(listOf("" to "On or off", "on" to "Turns on", "off" to "Turns off"), tKind) { setTrigger(tType, tDevice, it) }
                    }
                    Routines.INVERTER -> {
                        val pct = (t["percent"] as? kotlinx.serialization.json.JsonPrimitive)?.content?.toIntOrNull()
                        Chips(inverters, tDevice) { setTrigger(tType, it, tKind, pct) }
                        Chips(Routines.INVERTER_KINDS, tKind) { setTrigger(tType, tDevice, it, pct) }
                        if (tKind == "battery_below") Chips(Routines.INVERTER_LEVELS.map { "$it" to "Below $it%" }, (pct ?: 30).toString()) {
                            setTrigger(tType, tDevice, tKind, it.toInt())
                        }
                    }
                }

                Heading("Only if")
                val conds = Routines.conditions(rule)
                conds.forEachIndexed { i, cond ->
                    Removable(Routines.conditionLabel(cond).replaceFirstChar { it.uppercase() }) {
                        rule = Routines.withConditions(rule, conds.filterIndexed { j, _ -> j != i })
                    }
                }
                val have = conds.map(Routines::type).toSet()
                Chips(Routines.NEW_CONDITIONS.filter { it !in have }.map { it to "+ ${Routines.typeName(it)}" }, null) {
                    rule = Routines.withConditions(rule, conds + Routines.condition(it))
                }

                Heading("Do")
                val acts = Routines.actions(rule)
                acts.forEachIndexed { i, a ->
                    Removable(Routines.actionLabel(a, names), onUp = if (i > 0) { { rule = Routines.moveAction(rule, i, i - 1) } } else null) {
                        rule = Routines.withActions(rule, acts.filterIndexed { j, _ -> j != i })
                    }
                }
                if (acts.size < Routines.MAX_ACTIONS) ActionAdder(v) { rule = Routines.withActions(rule, acts + it) }
                (problem ?: invalid?.takeIf { acts.isNotEmpty() })?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad) }
            }
        },
        containerColor = c.surface, titleContentColor = c.text, textContentColor = c.text,
    )
}

/** Picks a new action's kind, then what it needs, then adds it. */
@Composable
private fun ActionAdder(v: HomeView?, onAdd: (JsonObject) -> Unit) {
    var kind by remember { mutableStateOf<String?>(null) }
    var target by remember { mutableStateOf("") }
    var on by remember { mutableStateOf(true) }
    var text by remember { mutableStateOf("") }
    val cams = v?.cameras.orEmpty().map { it.id to it.name }
    val sensors = v?.devices.orEmpty().filter { it.kind == SmartHome.SENSOR }.map { it.id to it.name }
    val devices = v?.devices.orEmpty().filter { SmartHome.switchable(it) }.map { it.id to it.name }
    val scenes = v?.scenes.orEmpty().map { it.id to it.name }
    val offered = Routines.NEW_ACTIONS.filter { it != Routines.HOME_DEVICE || devices.isNotEmpty() }.filter { it != Routines.HOME_SCENE || scenes.isNotEmpty() }
        .filter { it != Routines.SENSOR_ARM || sensors.isNotEmpty() }
    Chips(offered.map { it to "+ ${Routines.typeName(it)}" }, kind) { kind = it; target = ""; on = true; text = "" }
    val k = kind ?: return
    val made: JsonObject? = when (k) {
        Routines.CAMERA_ARM -> {
            Chips(listOf("" to "Every camera") + cams, target) { target = it }
            Chips(listOf("on" to "Arm", "off" to "Disarm"), if (on) "on" else "off") { on = it == "on" }
            Routines.cameraArm(target, on)
        }
        Routines.SENSOR_ARM -> {
            Chips(listOf("" to "Every sensor") + sensors, target) { target = it }
            Chips(listOf("on" to "Arm", "off" to "Disarm"), if (on) "on" else "off") { on = it == "on" }
            Routines.sensorArm(target, on)
        }
        Routines.HOME_DEVICE -> {
            Chips(devices, target) { target = it }
            Chips(listOf("on" to "Turn on", "off" to "Turn off"), if (on) "on" else "off") { on = it == "on" }
            target.takeIf { it.isNotEmpty() }?.let { Routines.homeDevice(it, on) }
        }
        Routines.HOME_SCENE -> {
            Chips(scenes, target) { target = it }
            target.takeIf { it.isNotEmpty() }?.let { Routines.homeScene(it) }
        }
        Routines.WAIT -> {
            Field(text, { s -> text = s.filter { it.isDigit() }.take(4) }, "Seconds", keyboard = KeyboardOptions(keyboardType = KeyboardType.Number))
            text.toIntOrNull()?.takeIf { it in 1..Routines.MAX_WAIT_SEC }?.let { Routines.wait(it) }
        }
        Routines.NOTIFY_PHONE -> {
            Field(text, { text = it.take(Routines.MAX_NOTIFY) }, "Text", placeholder = "Motion at {device}")
            if (cams.isNotEmpty()) Chips(listOf("" to "Opens nothing") + cams.map { (id, n) -> id to "Opens $n" }, target) { target = it }
            text.trim().takeIf { it.isNotEmpty() }?.let { Routines.notifyPhone(it, target) }
        }
        else -> null
    }
    GhostButton("Add", { made?.let { onAdd(it); kind = null } }, enabled = made != null, icon = R.drawable.ic_plus)
}

@Composable
private fun Heading(text: String) =
    Text(text, style = MaterialTheme.typography.titleSmall, color = Orbit.colors.muted, modifier = Modifier.padding(top = 8.dp))

/** A row of choices, [selected] highlighted (null = none). */
@Composable
private fun Chips(options: List<Pair<String, String>>, selected: String?, onPick: (String) -> Unit) {
    if (options.isEmpty()) return
    Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        options.forEach { (id, label) -> TextChip(label.ifEmpty { id }, selected = id == selected) { onPick(id) } }
    }
}

@Composable
private fun Removable(label: String, onUp: (() -> Unit)? = null, onRemove: () -> Unit) {
    Row(Modifier.fillMaxWidth().heightIn(min = 40.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(label, style = MaterialTheme.typography.bodyMedium, color = Orbit.colors.text, modifier = Modifier.weight(1f))
        onUp?.let { TextBtn("Up", it, Orbit.colors.muted) }
        IconBtn(R.drawable.ic_close, "Remove $label", onRemove)
    }
}
