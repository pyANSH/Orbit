// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.app.Activity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.IntentSenderRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.foundation.selection.selectable
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.app.data.ActionOutcome
import dev.orbit.app.data.SettingsData
import dev.orbit.app.tags.FindHub
import dev.orbit.app.tags.OwnTags
import dev.orbit.app.tags.TagIcon
import dev.orbit.app.tags.TagPairing
import dev.orbit.app.tags.TagSetup
import dev.orbit.app.tags.TagStore
import dev.orbit.shared.Accessory
import dev.orbit.shared.DEFAULT_PORT
import dev.orbit.shared.Format
import dev.orbit.shared.Kinds
import dev.orbit.shared.PairCode
import dev.orbit.shared.TagGatt
import dev.orbit.shared.Tailnet
import kotlinx.coroutines.launch

enum class AddMode { Menu, Code, Address, Bluetooth, Other, Tag, FindHubTag, BluetoothTag }

@Composable
fun AddSheet(
    vm: MainViewModel, settings: SettingsData?, start: AddMode, toast: Toast?, btGranted: Boolean,
    onRequestBluetooth: () -> Unit, onScan: () -> Unit, onDismiss: () -> Unit,
) {
    var mode by rememberSaveable { mutableStateOf(start) }
    val back = { if (start == AddMode.Menu) mode = AddMode.Menu else onDismiss() }
    OrbitSheet(onDismiss, toast) {
        Column(Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 20.dp)) {
            when (mode) {
                AddMode.Menu -> AddMenu(onScan = { onDismiss(); onScan() }, onPick = { mode = it })
                AddMode.Code -> CodeForm(vm, back) { mode = AddMode.Address }
                AddMode.Address -> AddressForm(vm, settings, { mode = AddMode.Code }, onDismiss)
                AddMode.Bluetooth -> BluetoothChooser(vm, settings, btGranted, onRequestBluetooth, back)
                AddMode.Other -> OtherForm(vm, back, onDismiss)
                AddMode.Tag -> TagChooser(back) { mode = it }
                AddMode.FindHubTag -> FindHubTagForm(vm, { mode = AddMode.Tag }, onDismiss)
                AddMode.BluetoothTag -> BluetoothTagFlow(vm, btGranted, onRequestBluetooth, { mode = AddMode.Tag }, onDismiss)
            }
        }
    }
}

@Composable
private fun SheetTitle(title: String, onBack: (() -> Unit)? = null) {
    Row(Modifier.fillMaxWidth().padding(bottom = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        onBack?.let { IconBtn(R.drawable.ic_chevron_left, "Back", it, Modifier.padding(end = 4.dp)) }
        Text(title, style = MaterialTheme.typography.titleLarge, color = Orbit.colors.text)
    }
}

@Composable
private fun AddMenu(onScan: () -> Unit, onPick: (AddMode) -> Unit) {
    SheetTitle("Add")
    Panel {
        SettingRow("Scan QR from PC", "On your PC: open Orbithread, then Add a phone", onScan, R.drawable.ic_qr)
        Divider()
        SettingRow("Type a code", "The code under the QR on your PC, on the same Wi-Fi", { onPick(AddMode.Code) }, R.drawable.ic_link)
        Divider()
        SettingRow("Bluetooth device", "Earbuds, watch, mouse… with battery", { onPick(AddMode.Bluetooth) }, R.drawable.ic_bluetooth)
        Divider()
        SettingRow("Other device", "Anything with an address, checked by ping", { onPick(AddMode.Other) }, R.drawable.ic_globe)
        Divider()
        SettingRow("Tag", "Find Hub tags and Bluetooth tags", { onPick(AddMode.Tag) }, R.drawable.ic_tag)
    }
}

@Composable
private fun FormError(error: String?) {
    error?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = Orbit.colors.bad, modifier = Modifier.padding(top = 8.dp)) }
}

/**
 * Pair by typed code on the home network (HOMEFIRST, [dev.orbit.shared.LanPairCode]): the 16-character code the PC
 * shows; the phone finds that PC on the Wi-Fi and asks to confirm, like a scanned QR. [onAddress]: the older way, a
 * Tailscale address and the 8-character code.
 */
@Composable
private fun CodeForm(vm: MainViewModel, onBack: () -> Unit, onAddress: () -> Unit) {
    val c = Orbit.colors
    var code by rememberSaveable { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }

    fun submit() {
        if (dev.orbit.shared.LanPairCode.parse(code) == null) {
            error = "Type all 16 characters your PC shows"
            return
        }
        busy = true
        // Finds the PC for the confirm dialog; the code is sent only after that, to the PC whose key it names.
        vm.addByCode(code) { r: ActionOutcome ->
            busy = false
            if (!r.ok) error = r.message
        }
    }

    SheetTitle("Type a code", onBack)
    Text("On your PC: open Orbithread, then Add a phone, and type the code shown under the QR. Keep this phone on the same Wi-Fi as the PC.",
        style = MaterialTheme.typography.bodySmall, color = c.muted)
    Spacer(Modifier.height(12.dp))
    Field(
        code, { code = it.take(24); error = null }, "Code",
        placeholder = "XXXX-XXXX-XXXX-XXXX", mono = true,
        keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Characters, autoCorrectEnabled = false, imeAction = ImeAction.Done),
        onDone = { if (!busy) submit() },
    )
    FormError(error)
    Spacer(Modifier.height(16.dp))
    PrimaryButton("Find my PC", ::submit, Modifier.fillMaxWidth(), busy = busy)
    Spacer(Modifier.height(8.dp))
    TextBtn("Use a Tailscale address instead", onAddress, c.muted)
    Spacer(Modifier.height(32.dp))
}

@Composable
private fun AddressForm(vm: MainViewModel, settings: SettingsData?, onBack: () -> Unit, onDone: () -> Unit) {
    val c = Orbit.colors
    var host by rememberSaveable { mutableStateOf("") }
    var port by rememberSaveable { mutableStateOf(DEFAULT_PORT.toString()) }
    var code by rememberSaveable { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }

    fun submit() {
        val p = port.trim().toIntOrNull()?.takeIf { it in 1..65535 }
        error = when {
            host.isBlank() -> "Enter an address"
            !Tailnet.isAcceptableHost(host.trim()) -> "Use the PC's Tailscale address (100.x.y.z) or its Tailscale name"
            p == null -> "Port must be 1–65535"
            !PairCode.isValid(code) -> "Enter the 8-character code from Orbithread on your PC → Pair a device"
            else -> null
        }
        if (error != null || p == null) return
        busy = true
        // Reaches the PC for its name; pairing itself waits for the confirmation dialog.
        vm.addAgent(host.trim(), p, code) { r: ActionOutcome ->
            busy = false
            if (!r.ok) error = r.message
        }
    }

    SheetTitle("Tailscale address and code", onBack)
    Text("For a PC that is not on this Wi-Fi: its Tailscale address and the 8-character code it shows. Each PC is paired separately.", style = MaterialTheme.typography.bodySmall, color = c.muted)
    Spacer(Modifier.height(12.dp))
    Field(
        host, { host = it; error = null }, "Address", placeholder = "100.64.100.16 or desk-pc",
        keyboard = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Next, autoCorrectEnabled = false),
    )
    Spacer(Modifier.height(8.dp))
    Field(port, { port = it.filter(Char::isDigit).take(5); error = null }, "Port", mono = true,
        keyboard = KeyboardOptions(keyboardType = KeyboardType.Number, imeAction = ImeAction.Next))
    Spacer(Modifier.height(8.dp))
    Field(
        code, { code = it.take(12); error = null }, "Pairing code",
        placeholder = "XXXX-XXXX", mono = true,
        keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Characters, autoCorrectEnabled = false, imeAction = ImeAction.Done),
        onDone = { if (!busy) submit() },
    )
    FormError(error)
    Spacer(Modifier.height(16.dp))
    PrimaryButton("Pair PC", ::submit, Modifier.fillMaxWidth(), busy = busy)
    Spacer(Modifier.height(32.dp))
}

@Composable
private fun OtherForm(vm: MainViewModel, onBack: () -> Unit, onDone: () -> Unit) {
    val c = Orbit.colors
    var name by rememberSaveable { mutableStateOf("") }
    var host by rememberSaveable { mutableStateOf("") }
    var kind by rememberSaveable { mutableStateOf(Kinds.SERVER) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }

    SheetTitle("Other device", onBack)
    Text("Shown online when it answers on a common port.", style = MaterialTheme.typography.bodySmall, color = c.muted)
    Spacer(Modifier.height(12.dp))
    Field(name, { name = it; error = null }, "Name", placeholder = "NAS",
        keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Words, imeAction = ImeAction.Next))
    Spacer(Modifier.height(8.dp))
    Field(host, { host = it; error = null }, "Address", placeholder = "100.64.101.7 or nas",
        keyboard = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false, imeAction = ImeAction.Done))
    Spacer(Modifier.height(12.dp))
    Text("Type", style = MaterialTheme.typography.bodySmall, color = c.muted)
    Spacer(Modifier.height(4.dp))
    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        Kinds.labels.filter { it.first in OTHER_KINDS }.forEach { (k, label) -> Chip(label, k == kind) { kind = k } }
    }
    FormError(error)
    Spacer(Modifier.height(16.dp))
    PrimaryButton("Add device", {
        if (name.isBlank() || host.isBlank()) {
            error = "Enter a name and an address"
            return@PrimaryButton
        }
        busy = true
        vm.addExtraDevice(name.trim(), host.trim(), kind) { r ->
            busy = false
            if (r.ok) onDone() else error = r.message
        }
    }, Modifier.fillMaxWidth(), busy = busy)
    Spacer(Modifier.height(32.dp))
}

private val OTHER_KINDS = setOf(Kinds.PC, Kinds.LAPTOP, Kinds.SERVER, Kinds.PHONE, Kinds.TABLET, Kinds.OTHER)

@Composable
private fun Chip(label: String, selected: Boolean, onClick: () -> Unit) {
    val c = Orbit.colors
    val shape = MaterialTheme.shapes.small
    Box(
        Modifier.heightIn(min = 48.dp).clip(shape).background(if (selected) c.accent else c.bg).border(1.dp, if (selected) c.accent else c.line, shape)
            .selectable(selected, role = Role.RadioButton, onClick = onClick).padding(horizontal = 14.dp),
        contentAlignment = Alignment.Center,
    ) { Text(label, style = MaterialTheme.typography.labelMedium, color = if (selected) c.accentText else c.text) }
}

@Composable
private fun BluetoothChooser(
    vm: MainViewModel, settings: SettingsData?, granted: Boolean, onRequest: () -> Unit, onBack: () -> Unit,
) {
    val c = Orbit.colors
    val shown = settings?.shownBluetooth.orEmpty()
    var list by remember { mutableStateOf<List<Accessory>?>(null) }
    LaunchedEffect(granted) { list = if (granted) vm.bonded() else emptyList() }

    SheetTitle("Bluetooth devices", onBack)
    Text(
        "Choose what to show in Orbithread and the widget. None chosen: every connected device that reports its battery.",
        style = MaterialTheme.typography.bodySmall, color = c.muted,
    )
    Spacer(Modifier.height(12.dp))
    val items = list
    when {
        !granted -> {
            Text("Allow Nearby devices so Orbithread can see your Bluetooth devices.", style = MaterialTheme.typography.bodyMedium, color = c.text)
            Spacer(Modifier.height(12.dp))
            PrimaryButton("Allow", onRequest, Modifier.fillMaxWidth())
        }
        items == null -> ProgressLine(true)
        items.isEmpty() -> {
            val context = androidx.compose.ui.platform.LocalContext.current
            Text("No paired devices. Check that Bluetooth is on.", style = MaterialTheme.typography.bodyMedium, color = c.muted)
            Spacer(Modifier.height(12.dp))
            GhostButton("Bluetooth settings", {
                runCatching {
                    context.startActivity(android.content.Intent(android.provider.Settings.ACTION_BLUETOOTH_SETTINGS)
                        .addFlags(android.content.Intent.FLAG_ACTIVITY_NEW_TASK))
                }
            }, Modifier.fillMaxWidth(), icon = R.drawable.ic_bluetooth)
        }
        else -> Panel {
            LazyColumn(Modifier.heightIn(max = 380.dp)) {
                items(items, key = { it.id }) { a ->
                    val on = a.id in shown
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 56.dp)
                            .selectable(on, role = Role.Checkbox) { vm.setBluetoothShown(a.id, !on) }
                            .padding(start = 4.dp, end = 14.dp, top = 2.dp, bottom = 2.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Box(Modifier.width(44.dp), contentAlignment = Alignment.Center) { OrbitCheckbox(on, null) }
                        Glyph(Kinds.icon(a.kind), if (a.connected) c.text else c.faint, 18.dp)
                        Spacer(Modifier.width(12.dp))
                        Column(Modifier.weight(1f)) {
                            Text(a.name, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Text(
                                if (a.connected) listOf("Connected", Format.batteryText(a.battery)).filter { it.isNotEmpty() }.joinToString(" · ") else "Not connected",
                                style = MaterialTheme.typography.bodySmall.merge(Tabular), color = c.muted,
                            )
                        }
                    }
                }
            }
        }
    }
    Spacer(Modifier.height(32.dp))
}


// --- tags (docs/PHONE-LINK.md 5) ---

@Composable
private fun TagChooser(onBack: () -> Unit, onPick: (AddMode) -> Unit) {
    SheetTitle("Add a tag", onBack)
    Panel {
        SettingRow("Find Hub tag", "JioTag Go, or a Chipolo / Pebblebee in Find Hub", { onPick(AddMode.FindHubTag) }, R.drawable.ic_radar)
        Divider()
        SettingRow("Bluetooth tag", "A tag that beeps from any phone", { onPick(AddMode.BluetoothTag) }, R.drawable.ic_bluetooth)
    }
    Spacer(Modifier.height(32.dp))
}

@Composable
private fun TagIconPicker(selected: TagIcon, onPick: (TagIcon) -> Unit) {
    val c = Orbit.colors
    Text("Icon", style = MaterialTheme.typography.bodySmall, color = c.muted)
    Spacer(Modifier.height(4.dp))
    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        TagIcon.entries.forEach { i ->
            val on = i == selected
            val shape = MaterialTheme.shapes.small
            Row(
                Modifier.heightIn(min = 48.dp).clip(shape).background(if (on) c.accent else c.bg).border(1.dp, if (on) c.accent else c.line, shape)
                    .selectable(on, role = Role.RadioButton) { onPick(i) }.padding(horizontal = 12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Glyph(i.res, if (on) c.accentText else c.text, 16.dp)
                Spacer(Modifier.width(6.dp))
                Text(i.label, style = MaterialTheme.typography.labelMedium, color = if (on) c.accentText else c.text)
            }
        }
    }
}

@Composable
private fun FindHubTagForm(vm: MainViewModel, onBack: () -> Unit, onDone: () -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    var name by rememberSaveable { mutableStateOf("") }
    var icon by rememberSaveable { mutableStateOf(TagIcon.TAG.key) }
    var error by remember { mutableStateOf<String?>(null) }

    fun add() {
        if (name.isBlank()) {
            error = "Enter a name"
            return
        }
        val tag = OwnTags.addFindHub(context, name, TagIcon.of(icon))
        vm.refresh()
        vm.toast("Added ${tag.name}")
        onDone()
    }

    SheetTitle("Find Hub tag", onBack)
    Text(
        "Orbithread can't ring or locate a Find Hub tag itself, because Google keeps its ring key encrypted in your account, " +
            "so its tile opens Find Hub instead.",
        style = MaterialTheme.typography.bodySmall, color = c.muted,
    )
    Spacer(Modifier.height(12.dp))
    Field(name, { name = it.take(40); error = null }, "Name", placeholder = "Keys",
        keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Words, imeAction = ImeAction.Done), onDone = ::add)
    Spacer(Modifier.height(12.dp))
    TagIconPicker(TagIcon.of(icon)) { icon = it.key }
    FormError(error)
    if (!FindHub.installed(context)) {
        Text("Find Hub isn't installed: Find will open it in the Play Store.", style = MaterialTheme.typography.bodySmall,
            color = c.muted, modifier = Modifier.padding(top = 8.dp))
    }
    Spacer(Modifier.height(16.dp))
    PrimaryButton("Add tag", ::add, Modifier.fillMaxWidth())
    Spacer(Modifier.height(32.dp))
}

private sealed interface TagStep {
    data object Pick : TagStep
    data class Checking(val name: String?) : TagStep
    data class Ready(val checked: TagSetup.Checked) : TagStep
    data object Unsupported : TagStep
}

/**
 * Plain Bluetooth tag: the system companion-device dialog picks it (no scan by Orbit, no location), then one
 * connection checks for Immediate Alert before anything is saved.
 */
@Composable
private fun BluetoothTagFlow(vm: MainViewModel, granted: Boolean, onRequest: () -> Unit, onBack: () -> Unit, onDone: () -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var step by remember { mutableStateOf<TagStep>(TagStep.Pick) }
    var error by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    var name by remember { mutableStateOf("") }
    var icon by remember { mutableStateOf(TagIcon.TAG) }
    var linkLoss by remember { mutableStateOf(false) }
    var leftBehind by remember { mutableStateOf(true) }
    val saved = remember { booleanArrayOf(false) }
    val current by rememberUpdatedState(step)
    // leaving the sheet before "Add tag" drops the association the dialog made
    DisposableEffect(Unit) {
        onDispose { (current as? TagStep.Ready)?.takeIf { !saved[0] }?.let { TagSetup.cancel(context, it.checked) } }
    }

    val chooser = rememberLauncherForActivityResult(ActivityResultContracts.StartIntentSenderForResult()) { r ->
        busy = false
        val picked = (if (r.resultCode == Activity.RESULT_OK) TagPairing.picked(r.data) else null) ?: return@rememberLauncherForActivityResult
        if (TagGatt.accessoryId(picked.mac)?.let { TagStore.get(context, it) } != null) {
            error = "That tag is already in Orbithread"
            return@rememberLauncherForActivityResult
        }
        step = TagStep.Checking(picked.name)
        scope.launch {
            when (val res = TagSetup.check(context, picked)) {
                is TagSetup.Result.Ok -> {
                    name = picked.name.orEmpty().take(40)
                    linkLoss = false
                    step = TagStep.Ready(res.checked)
                }
                TagSetup.Result.Unsupported -> step = TagStep.Unsupported
                is TagSetup.Result.Failed -> {
                    error = res.message
                    step = TagStep.Pick
                }
            }
        }
    }

    fun find(all: Boolean) {
        error = null
        busy = true
        TagPairing.request(context, all, { s -> chooser.launch(IntentSenderRequest.Builder(s).build()) }) { e ->
            busy = false
            error = e
        }
    }

    SheetTitle("Bluetooth tag", onBack)
    val st = step
    when {
        !granted -> {
            Text("Allow Nearby devices so Orbithread can connect to the tag.", style = MaterialTheme.typography.bodyMedium, color = c.text)
            Spacer(Modifier.height(12.dp))
            PrimaryButton("Allow", onRequest, Modifier.fillMaxWidth())
        }
        !TagPairing.available(context) ->
            Text("This phone can't add Bluetooth tags.", style = MaterialTheme.typography.bodyMedium, color = c.muted)
        st == TagStep.Pick -> {
            Text(
                "Press the tag's button so it shows up. Orbithread rings tags that use the standard Bluetooth alert; " +
                    "tags made for their own app can't be controlled by Orbithread.",
                style = MaterialTheme.typography.bodySmall, color = c.muted,
            )
            FormError(error)
            Spacer(Modifier.height(16.dp))
            PrimaryButton("Find my tag", { find(all = false) }, Modifier.fillMaxWidth(), icon = R.drawable.ic_search, busy = busy)
            Spacer(Modifier.height(8.dp))
            GhostButton("My tag isn't listed", { find(all = true) }, Modifier.fillMaxWidth(), enabled = !busy)
            Text("Shows every Bluetooth device nearby; Orbithread checks the one you pick.", style = MaterialTheme.typography.bodySmall,
                color = c.faint, modifier = Modifier.padding(top = 6.dp))
        }
        st is TagStep.Checking -> {
            Text("Connecting to ${st.name ?: "the tag"}…", style = MaterialTheme.typography.bodyMedium, color = c.text)
            Spacer(Modifier.height(12.dp))
            ProgressLine(true)
        }
        st == TagStep.Unsupported -> {
            Text("This tag uses its own app and can't be controlled by Orbithread.", style = MaterialTheme.typography.bodyMedium, color = c.text)
            Text("If it is in Google's Find Hub, add it as a Find Hub tag instead.", style = MaterialTheme.typography.bodySmall,
                color = c.muted, modifier = Modifier.padding(top = 4.dp))
            Spacer(Modifier.height(16.dp))
            GhostButton("Try another tag", { step = TagStep.Pick }, Modifier.fillMaxWidth())
        }
        st is TagStep.Ready -> {
            val f = st.checked.features
            Text(
                listOfNotNull("Rings from Orbithread", st.checked.battery?.let { "battery $it%" }).joinToString(" · "),
                style = MaterialTheme.typography.bodySmall.merge(Tabular), color = c.muted,
            )
            Spacer(Modifier.height(12.dp))
            Field(name, { name = it.take(40); error = null }, "Name", placeholder = "Keys",
                keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Words, imeAction = ImeAction.Done))
            Spacer(Modifier.height(12.dp))
            TagIconPicker(icon) { icon = it }
            Spacer(Modifier.height(12.dp))
            Panel {
                SettingRow("Alert me if I leave it", "A notification on this phone when you walk away from it", { leftBehind = !leftBehind },
                    trailing = { OrbitSwitch(leftBehind) { leftBehind = it } })
                if (f.linkLoss) {
                    Divider()
                    SettingRow("Tag beeps when out of range", "The tag itself beeps when it loses this phone", { linkLoss = !linkLoss },
                        trailing = { OrbitSwitch(linkLoss) { linkLoss = it } })
                }
            }
            FormError(error)
            Spacer(Modifier.height(16.dp))
            PrimaryButton("Add tag", {
                busy = true
                scope.launch {
                    val tag = OwnTags.addPlain(context, st.checked, name, icon, linkLoss, leftBehind)
                    saved[0] = true
                    busy = false
                    vm.refresh()
                    vm.toast("Added ${tag.name}")
                    onDone()
                }
            }, Modifier.fillMaxWidth(), busy = busy)
        }
    }
    Spacer(Modifier.height(32.dp))
}
