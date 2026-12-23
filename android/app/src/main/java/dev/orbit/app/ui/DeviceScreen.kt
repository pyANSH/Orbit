// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import dev.orbit.shared.Away
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.app.data.OrbitState
import dev.orbit.app.data.SettingsData
import dev.orbit.app.find.CompanionApp
import dev.orbit.app.find.MapLink
import dev.orbit.shared.Actions
import dev.orbit.shared.Coding
import dev.orbit.shared.Device
import dev.orbit.shared.Format
import dev.orbit.shared.Kinds
import dev.orbit.shared.Times
import kotlin.math.roundToInt

class DeviceCallbacks(
    val back: () -> Unit,
    /** Auth-wrapped, optimistic (ring sweep → flash / shake). */
    val run: (Device, String) -> Unit,
    /** Sleep timers (PROTOCOL 16 delaySec). */
    val runIn: (Device, String, Int) -> Unit,
    val volume: (Device, Int) -> Unit,
    val open: (Device) -> Unit,
    val media: MediaCallbacks,
    val sendClipboard: (Device) -> Unit,
    val sendFiles: (Device, List<Uri>) -> Unit,
    val sendText: (Device, String) -> Unit,
    /** Remote (trackpad + keyboard) when [touchpad], else the screen viewer (labs). */
    val screen: (Device, Boolean) -> Unit,
    val rename: ((Device) -> Unit)?,
    val hide: (Device) -> Unit,
    val remove: ((Device) -> Unit)?,
    val leftBehind: (String, Boolean) -> Unit,
    val withMe: (Device) -> Unit,
    val undo: () -> Unit,
    /** PHONE-LINK 3: a control on another phone (sound mode, DND, torch, locate); null = no phone link here. */
    /** [Device] is a phone paired with this one directly. */
    val pairedPhone: (Device) -> Boolean = { false },
    /** PROTOCOL 31.2 grab; auth-wrapped like [screen] (a screenshot shows the PC's screen). */
    val shot: (Device) -> Unit,
    /** A tool shown but not usable right now: say why (e.g. Screen with Labs off on the PC). */
    val unavailable: (String) -> Unit = {},
    /** Orbit Notes of a paired PC (docs/NOTES.md); null = not offered. */
    val notes: ((Device) -> Unit)? = null,
    /** Find my devices (PROTOCOL 12), opened on this device when it has a position; null = not offered. */
    val find: ((Device) -> Unit)? = null,
    /** Home of a paired PC (PROTOCOL 54); null = turned off in Features. */
    val home: ((Device) -> Unit)? = null,
    /** The PC has Home on (its live config); only then is [home] offered. */
    val homeOffered: (Device) -> Boolean = { false },
    /** PROTOCOL 53: Coding mode on for [Int] minutes (null = until turned off). */
    val codingOn: (Device, Int?) -> Unit = { d, _ -> run(d, Actions.CODING_ON) },
    /** PROTOCOL 53: end a hand choice, Coding mode follows its schedule again. */
    val codingAuto: (Device) -> Unit = {},
)

/** Device screen (REDESIGN 4.2): the tile expanded into a control deck. Shared ring + name with the tile. */
@Composable
fun DeviceScreen(
    d: Device, state: OrbitState, settings: SettingsData?, signal: RingSignal?, busy: Set<String>, labsScreen: Boolean,
    toast: Toast?, undo: UndoOffer?, cb: DeviceCallbacks,
) {
    val c = Orbit.colors
    var more by rememberSaveable { mutableStateOf(false) }
    var linkOpen by rememberSaveable { mutableStateOf(false) }
    val isSelf = d.id == state.selfId
    val children = state.children(d.id).filter { !it.hidden }

    Box(Modifier.fillMaxSize().background(c.bg)) {
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).statusBarsPadding().navigationBarsPadding()) {
            Row(Modifier.fillMaxWidth().padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                IconBtn(R.drawable.ic_chevron_left, "Back", cb.back, tint = c.text)
                Spacer(Modifier.weight(1f))
                IconBtn(R.drawable.ic_more, "More for ${d.name}", { more = true }, tint = c.text)
            }
            Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                OrbitRing(d, 168.dp, Modifier.shared("ring-${d.id}"), signal, hero = true)
                Spacer(Modifier.height(16.dp))
                Text(
                    d.name, style = MaterialTheme.typography.headlineMedium, color = c.text, textAlign = TextAlign.Center,
                    maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.shared("name-${d.id}").semantics { heading() },
                )
                Text(
                    listOf(meta(d, state), Format.chargeStatus(d.battery, settings?.chargeLimits?.get(d.id)).takeIf { d.battery != null })
                        .filterNotNull().filter { it.isNotBlank() }.joinToString(" · "),
                    style = MaterialTheme.typography.bodyMedium.merge(Tabular), color = c.muted, textAlign = TextAlign.Center,
                    modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
                )
                UpcomingLine(d, center = true)
                d.note?.takeIf { it.isNotBlank() }?.let {
                    Spacer(Modifier.height(4.dp))
                    // "Not at home" is where the PC is, not an error (HOMEFIRST).
                    Text(it, style = MaterialTheme.typography.bodySmall, color = if (it == Away.NOT_HOME_NOTE) c.muted else c.bad, textAlign = TextAlign.Center)
                }
            }
            Spacer(Modifier.height(24.dp))
            Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                PendingRow(d, cb)
                // PHONE-LINK 5: Orbit can't ring or locate a Find Hub tag; its one action opens Google's Find Hub.
                if (dev.orbit.shared.Tags.isFindHub(d)) {
                    val ctx = LocalContext.current
                    PrimaryButton("Find in Find Hub", { dev.orbit.app.tags.FindHub.open(ctx) }, Modifier.fillMaxWidth().height(56.dp), icon = R.drawable.ic_radar)
                }
                if (!d.online && d.canWake) PrimaryButton("Wake ${d.name}", { cb.run(d, Actions.WAKE) }, Modifier.fillMaxWidth().height(56.dp), icon = R.drawable.ic_wake)
                PowerChips(d, cb, toast)
                if (d.online && DeviceUi.hasCap(d, Caps.VOLUME) && (d.volume != null || Actions.VOLUME_SET in d.actions)) VolumeRow(d, cb)
                if (d.media != null && (d.online || isSelf)) MediaCard(d, isSelf, busy, cb.media)
                // PROTOCOL 29.5: this phone's mic / listening / speakers with a paired PC.
                if (!isSelf && d.agent && settings?.isPaired(d.id) == true) PcMediaCard(d)
                ToolChips(d, isSelf, labsScreen, cb, onLink = { linkOpen = true },
                    shot = d.agent && settings?.isPaired(d.id) == true)
                if (cb.notes != null && !isSelf && d.agent && settings?.isPaired(d.id) == true) NotesRow { cb.notes.invoke(d) }
                if (cb.home != null && !isSelf && d.agent && settings?.isPaired(d.id) == true && cb.homeOffered(d)) {
                    LinkRow(R.drawable.ic_plug, "Home", "Lights, plugs and cameras through ${d.name}") { cb.home.invoke(d) }
                }
                if (children.isNotEmpty()) Accessories(children, state, cb.open)
                FindSection(d, state, settings, cb)
                // Developer: only on this phone's page, and only while it is in use.
                if (isSelf) WirelessDebugging(state)
                if (d.online && Actions.SHUTDOWN in d.actions) {
                    Spacer(Modifier.height(8.dp))
                    SlideToConfirm("Slide to shut down", { cb.run(d, Actions.SHUTDOWN) })
                    Text("Undo for a few seconds after · restart and more in ⋯", style = MaterialTheme.typography.bodySmall, color = c.faint,
                        modifier = Modifier.fillMaxWidth(), textAlign = TextAlign.Center)
                }
                if (!d.online && !d.canWake && !d.isAccessory && d.note != Away.NOT_HOME_NOTE) Text(hint(d, isSelf), style = MaterialTheme.typography.bodySmall, color = c.faint)
                Spacer(Modifier.height(96.dp))
            }
        }
        Column(Modifier.align(Alignment.BottomCenter).fillMaxWidth().navigationBarsPadding()) {
            UndoSnackbar(undo, cb.undo)
            ToastHost(toast, Modifier.align(Alignment.CenterHorizontally))
        }
    }
    if (more) MoreSheet(d, toast, cb, onDismiss = { more = false })
    if (linkOpen) TextDialog(
        "Send to ${d.name}", "Link or text", "", "Send",
        onConfirm = { cb.sendText(d, it); linkOpen = false }, onDismiss = { linkOpen = false },
        validate = { if (it.isBlank()) "Type something to send" else null },
    )
}

/** Orbit Notes: the PC's notes, files and databases. */
@Composable
private fun NotesRow(onClick: () -> Unit) =
    LinkRow(R.drawable.ic_notes, "Notes & files", "Your notes and shared files, also offline", onClick)

/** A row that opens a page of this PC: icon, title, one line, chevron. */
@Composable
private fun LinkRow(icon: Int, title: String, line: String, onClick: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().clip(TileShape).background(c.surface).clickable(onClick = onClick)
            .padding(horizontal = 16.dp).heightIn(min = 64.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Glyph(icon, c.text, 22.dp)
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleSmall, color = c.text)
            Text(line, style = MaterialTheme.typography.bodySmall,
                color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Glyph(R.drawable.ic_chevron_right, c.muted, 18.dp)
    }
}

@Composable
private fun PendingRow(d: Device, cb: DeviceCallbacks) {
    val p = d.pending?.takeIf { d.online && it.action.isNotBlank() } ?: return
    val c = Orbit.colors
    val at = p.atInstant?.let { " at " + Format.clock(it) } ?: ""
    Row(
        Modifier.fillMaxWidth().clip(TileShape).background(c.warn.copy(alpha = 0.14f)).padding(start = 16.dp, end = 4.dp)
            .heightIn(min = 56.dp).semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Glyph(Actions.info(p.action).iconRes, c.warn, 20.dp)
        Spacer(Modifier.width(12.dp))
        Text("${Actions.pendingVerb(p.action)}$at", style = MaterialTheme.typography.titleSmall, color = c.text, modifier = Modifier.weight(1f))
        TextBtn("Cancel", { cb.run(d, Actions.CANCEL) }, c.text)
    }
}

/** Lock / Sleep / Screen off / Keep awake / Coding mode: big equal chips (five go in two rows). */
@Composable
private fun PowerChips(d: Device, cb: DeviceCallbacks, toast: Toast?) {
    if (!d.online) return
    val actions = listOf(Actions.LOCK, Actions.SLEEP, Actions.SCREEN_OFF).filter { DeviceUi.canRun(d, it) }
    val awake = d.keepAwake != null || Actions.KEEP_AWAKE_ON in d.actions
    // PROTOCOL 53: only while the PC's Coding mode feature is on (it reports codingMode then).
    val coding = Coding.offered(d)
    if (actions.isEmpty() && !awake && !coding) return
    var awakeOn by remember(d.keepAwake) { mutableStateOf(d.keepAwake == true) }
    var codingOn by remember(d.codingMode?.on) { mutableStateOf(d.codingMode?.on == true) }
    var codingSheet by rememberSaveable { mutableStateOf(false) }
    // a live countdown under the chip while auto is about to turn it on
    val codingNow by produceState(java.time.Instant.now(), d.codingMode?.autoAt, d.codingMode?.idleSince) {
        while (true) {
            val counting = d.codingMode?.autoAtInstant?.isAfter(java.time.Instant.now()) == true
            if (!counting && d.codingMode?.idleSince == null) break
            kotlinx.coroutines.delay(if (counting) 1000 else 15_000)
            value = java.time.Instant.now()
        }
        value = java.time.Instant.now()
    }
    val chips = actions + listOfNotNull(Actions.KEEP_AWAKE_ON.takeIf { awake }, Actions.CODING.takeIf { coding })
    chips.chunked(if (chips.size > 4) (chips.size + 1) / 2 else 4).forEach { row ->
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            row.forEach { a ->
                when (a) {
                    Actions.KEEP_AWAKE_ON -> DeckChip("Keep awake", R.drawable.ic_wake, selected = awakeOn, toggle = true) {
                        awakeOn = !awakeOn
                        cb.run(d, if (awakeOn) Actions.KEEP_AWAKE_ON else Actions.KEEP_AWAKE_OFF)
                    }
                    Actions.CODING -> DeckChip("Coding mode", R.drawable.ic_leaf, selected = codingOn, toggle = true, sub = Coding.chip(d.codingMode, codingNow)) {
                        if (codingOn && !Coding.canGoAuto(d.codingMode)) { codingOn = false; cb.run(d, Actions.CODING_OFF) } else codingSheet = true
                    }
                    else -> DeckChip(DeviceUi.label(d, a), DeviceUi.icon(d, a)) { cb.run(d, a) }
                }
            }
        }
    }
    if (coding) Coding.presence(d.codingMode, codingNow).takeIf { it.isNotEmpty() }?.let {
        Text(it, style = MaterialTheme.typography.labelSmall, color = Orbit.colors.muted, modifier = Modifier.padding(start = 4.dp))
    }
    if (codingSheet) CodingSheet(d, toast, onDismiss = { codingSheet = false },
        onAuto = { codingSheet = false; cb.codingAuto(d) },
        onOff = { codingSheet = false; codingOn = false; cb.run(d, Actions.CODING_OFF) }) { minutes ->
        codingSheet = false
        codingOn = true
        cb.codingOn(d, minutes)
    }
}

/** Coding mode on: for how long (30 min · 1 hour · 2 hours · until 09:00 · until turned off). */
@Composable
private fun CodingSheet(d: Device, toast: Toast?, onDismiss: () -> Unit, onAuto: () -> Unit, onOff: () -> Unit, onPick: (Int?) -> Unit) {
    val c = Orbit.colors
    OrbitSheet(onDismiss, toast) {
        Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, bottom = 24.dp)) {
            Text("Coding mode on ${d.name}", style = MaterialTheme.typography.titleLarge, color = c.text, modifier = Modifier.padding(start = 4.dp, bottom = 4.dp))
            Text("Saves power while agents work. For how long?", style = MaterialTheme.typography.bodyMedium, color = c.muted,
                modifier = Modifier.padding(start = 4.dp, bottom = 12.dp))
            if (Coding.canGoAuto(d.codingMode)) {
                Panel {
                    SettingRow("Back to auto", "Turned ${d.codingMode?.hand} by hand: the schedule decides again", onAuto, icon = R.drawable.ic_leaf)
                    if (d.codingMode?.on == true) { Divider(); SettingRow("Turn off now", null, onOff, icon = R.drawable.ic_leaf) }
                }
                Spacer(Modifier.height(12.dp))
            }
            if (d.codingMode?.on != true) Panel {
                Coding.CHOICES.forEachIndexed { i, ch ->
                    if (i > 0) Divider()
                    SettingRow(ch.label, null, { onPick(Coding.minutes(ch)) }, icon = R.drawable.ic_leaf)
                }
            }
        }
    }
}

/** Send · Ring · Remote (caps) · Screen (labs) · Screenshot (a paired PC, PROTOCOL 31.2). */
@Composable
private fun ToolChips(
    d: Device, isSelf: Boolean, labsScreen: Boolean, cb: DeviceCallbacks, onLink: () -> Unit, ringInDeck: Boolean = false, shot: Boolean = false,
) {
    if (isSelf) return
    val canShot = shot && d.online
    val canSend = d.online && DeviceUi.hasCap(d, Caps.SEND)
    val canRing = !ringInDeck && DeviceUi.canRun(d, Actions.RING)
    val remote = d.online && DeviceUi.hasCap(d, Caps.REMOTE)
    // Screen view is always shown for a PC (it used to vanish whenever Labs, the cap or the connection blinked);
    // when it can't open, the chip is dimmed and says why instead.
    val showScreen = d.agent
    val screenWhy: String? = when {
        !d.online -> "${d.name} is offline: screen view needs it online"
        !DeviceUi.hasCap(d, Caps.SCREEN) -> "${d.name} isn't offering screen view: turn on Screen (and Labs → Screen view) in Orbithread on that PC"
        !labsScreen -> "Screen view is off: turn on Labs → Screen view in Orbithread on ${d.name}"
        else -> null
    }
    if (!canSend && !canRing && !remote && !showScreen && !canShot) return
    var sendMenu by remember { mutableStateOf(false) }
    val files = rememberLauncherForActivityResult(ActivityResultContracts.GetMultipleContents()) { uris -> if (uris.isNotEmpty()) cb.sendFiles(d, uris) }
    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        if (canSend) Box(Modifier.weight(1f)) {
            DeckChipBox("Send", R.drawable.ic_send, Modifier.fillMaxWidth(), selected = false, toggle = false) { sendMenu = true }
            OrbitMenu(sendMenu, { sendMenu = false }) {
                MenuItem("Clipboard", R.drawable.ic_clipboard) { sendMenu = false; cb.sendClipboard(d) }
                MenuItem("File", R.drawable.ic_file) { sendMenu = false; files.launch("*/*") }
                MenuItem("Link or text", R.drawable.ic_link) { sendMenu = false; onLink() }
            }
        }
        if (canRing) DeckChip("Ring", R.drawable.ic_ring) { cb.run(d, Actions.RING) }
        if (remote) DeckChip("Remote", R.drawable.ic_mouse) { cb.screen(d, true) }
        if (showScreen) DeckChip("Screen", R.drawable.ic_pc, if (screenWhy == null) Modifier.weight(1f) else Modifier.weight(1f).alpha(0.45f)) {
            if (screenWhy == null) cb.screen(d, false) else cb.unavailable(screenWhy)
        }
        if (canShot) DeckChip("Screenshot", R.drawable.ic_camera) { cb.shot(d) }
    }
}

@Composable
private fun RowScope.DeckChip(
    label: String, icon: Int, modifier: Modifier = Modifier.weight(1f), selected: Boolean = false, toggle: Boolean = false, sub: String = "",
    onClick: () -> Unit,
) = DeckChipBox(label, icon, modifier, selected, toggle, sub, onClick)

@android.annotation.SuppressLint("ModifierParameter") // callers always pass a weight
@Composable
internal fun DeckChipBox(label: String, icon: Int, modifier: Modifier, selected: Boolean, toggle: Boolean, sub: String = "", onClick: () -> Unit) {
    val c = Orbit.colors
    val haptics = rememberHaptics()
    val interaction = remember { MutableInteractionSource() }
    val bg by animateColorAsState(if (selected) c.live.copy(alpha = 0.18f) else c.surface, motion(MotionKind.Snappy), label = "chipBg")
    Column(
        modifier.heightIn(min = 80.dp).pressScale(interaction).clip(TileShape).background(bg)
            .clickable(interaction, null, role = if (toggle) Role.Switch else Role.Button) { haptics.press(); onClick() }
            .semantics { if (toggle) stateDescription = sub.ifEmpty { if (selected) "On" else "Off" } }
            .padding(vertical = 12.dp, horizontal = 6.dp),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center,
    ) {
        Glyph(icon, if (selected) c.live else c.text, 22.dp)
        Spacer(Modifier.height(8.dp))
        Text(label, style = MaterialTheme.typography.labelMedium, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis, textAlign = TextAlign.Center)
        // the state in words when it is more than on/off (Coding mode: "On · auto", "Off · auto", "Paused")
        if (sub.isNotEmpty()) Text(sub, style = MaterialTheme.typography.labelSmall, color = if (selected) c.live else c.muted, maxLines = 1,
            overflow = TextOverflow.Ellipsis, textAlign = TextAlign.Center)
    }
}

@Composable
private fun VolumeRow(d: Device, cb: DeviceCallbacks) {
    val c = Orbit.colors
    var level by remember(d.volume?.level) { mutableFloatStateOf((d.volume?.level ?: 50).toFloat()) }
    var muted by remember(d.volume?.muted) { mutableStateOf(d.volume?.muted == true) }
    Row(
        Modifier.fillMaxWidth().clip(TileShape).background(c.surface).padding(start = 4.dp, end = 16.dp, top = 4.dp, bottom = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        IconBtn(if (muted) R.drawable.ic_mute else R.drawable.ic_volume_up, if (muted) "Unmute ${d.name}" else "Mute ${d.name}", {
            muted = !muted
            cb.run(d, if (muted) Actions.MUTE_ON else Actions.MUTE_OFF)
        }, tint = if (muted) c.danger else c.text)
        Slider(
            value = level, onValueChange = { level = it }, valueRange = 0f..100f,
            onValueChangeFinished = { cb.volume(d, level.roundToInt()) },
            colors = SliderDefaults.colors(thumbColor = c.text, activeTrackColor = if (muted) c.faint else c.text, inactiveTrackColor = c.line),
            modifier = Modifier.weight(1f).semantics { stateDescription = "Volume ${level.roundToInt()} percent" },
        )
        Spacer(Modifier.width(10.dp))
        Text("${level.roundToInt()}%", style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.muted, modifier = Modifier.width(40.dp))
    }
}

@Composable
private fun Accessories(children: List<Device>, state: OrbitState, open: (Device) -> Unit) {
    val c = Orbit.colors
    SectionLabel("Connected")
    Column(Modifier.fillMaxWidth().clip(TileShape).background(c.surface)) {
        children.forEachIndexed { i, ch ->
            if (i > 0) Divider()
            Row(
                Modifier.fillMaxWidth().heightIn(min = 64.dp).clickable(onClickLabel = "Open ${ch.name}") { open(ch) }
                    .padding(horizontal = 12.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                OrbitRing(ch, 44.dp)
                Spacer(Modifier.width(12.dp))
                Column(Modifier.weight(1f)) {
                    Text(ch.name, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Text(meta(ch, state), style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1)
                }
                Text(Format.batteryText(ch.battery), style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.muted)
            }
        }
    }
}

/** Last seen + map (PROTOCOL 12); for this phone's accessories the left-behind switch and "They're with me". */
@Composable
private fun FindSection(d: Device, state: OrbitState, settings: SettingsData?, cb: DeviceCallbacks) {
    val c = Orbit.colors
    val context = LocalContext.current
    val loc = d.location
    val label = when {
        d.id == state.selfId -> null
        Format.lastSeen(d).isNotEmpty() -> Format.lastSeen(d)
        loc != null -> "Location" + (Times.parse(loc.time)?.let { " " + Format.clock(it) } ?: "")
        else -> null
    }
    // Find Hub tags are never connected to this phone: no left-behind from Orbit (PHONE-LINK 5).
    val own = d.parentId != null && d.parentId == state.selfId && !dev.orbit.shared.Tags.isFindHub(d)
    // Companion apps live on this phone: only for its own accessories (a PC's headset is set up on the PC).
    val companion = own && (d.kind == Kinds.EARBUDS || d.kind == Kinds.HEADPHONES || d.kind == Kinds.WATCH)
    // Find my devices: from a device with a position (opened on it), and from a paired PC's page.
    val find = cb.find?.takeIf { d.id != state.selfId && (loc != null || (d.agent && settings?.isPaired(d.id) == true)) }
    if (label == null && !(own && settings != null) && !companion && find == null) return
    Column(Modifier.fillMaxWidth().clip(TileShape).background(c.surface)) {
        if (label != null) SettingRow(
            if (loc != null) "$label · Map" else label, onClick = loc?.let { l -> { MapLink.open(context, l) } }, icon = R.drawable.ic_map_pin,
        ) { if (loc != null) Glyph(R.drawable.ic_chevron_right, c.faint, 16.dp) }
        if (find != null) {
            if (label != null) Divider()
            SettingRow("Find my devices", if (loc != null) "How far away it is and which way" else "How far away your devices are and which way",
                { find(d) }, icon = R.drawable.ic_locate) { Glyph(R.drawable.ic_chevron_right, c.faint, 16.dp) }
        }
        if (own && settings != null) {
            val accId = d.id.removePrefix("acc:")
            val on = settings.leftBehindOn(accId, d.kind)
            val memo = settings.memos[accId]
            if (label != null || find != null) Divider()
            SettingRow("Left-behind alert", "Notify when you walk away without it", { cb.leftBehind(accId, !on) }, icon = R.drawable.ic_radar) {
                OrbitSwitch(on) { cb.leftBehind(accId, it) }
            }
            if (on && memo?.disconnectedAt != null && !memo.muted && d.connected != true) {
                Divider()
                SettingRow("Not connected", "Mute the alert until it reconnects") { TextBtn("They're with me", { cb.withMe(d) }) }
            }
        }
        if (companion) {
            Divider()
            SettingRow("Open companion app", "Noise cancelling and EQ live there", { CompanionApp.open(context, d.name) }, icon = R.drawable.ic_external)
        }
    }
}

/** ⋯: restart, sign out / hibernate (hold), timers, rename / hide / trust / remove. */
@Composable
private fun MoreSheet(d: Device, toast: Toast?, cb: DeviceCallbacks, onDismiss: () -> Unit) {
    val c = Orbit.colors
    OrbitSheet(onDismiss, toast) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(start = 16.dp, end = 16.dp, bottom = 24.dp)) {
            Text(d.name, style = MaterialTheme.typography.titleLarge, color = c.text, modifier = Modifier.padding(start = 4.dp, bottom = 8.dp))
            val power = listOf(Actions.RESTART, Actions.LOGOFF, Actions.HIBERNATE).filter { d.online && it in d.actions }
            val timers = buildList {
                if (d.online && Actions.SHUTDOWN in d.actions) listOf(30, 60).forEach { add(Actions.SHUTDOWN to it) }
                if (d.online && Actions.SLEEP in d.actions) add(Actions.SLEEP to 30)
            }
            if (power.isNotEmpty() || timers.isNotEmpty()) Panel {
                power.forEachIndexed { i, a ->
                    if (i > 0) Divider()
                    val info = Actions.info(a)
                    if (Actions.needsHold(a)) HoldSurface(info.label, { onDismiss(); cb.run(d, a) }, Modifier.fillMaxWidth(), shape = CardShape) { hint ->
                        SettingRow(info.label, if (hint) "Keep holding…" else "Hold to ${info.label.lowercase()}", icon = info.iconRes,
                            subtitleColor = if (hint) c.danger else c.muted)
                    } else SettingRow(info.label, "Undo for a few seconds", { onDismiss(); cb.run(d, a) }, icon = info.iconRes)
                }
                timers.forEach { (a, min) ->
                    Divider()
                    SettingRow("${Actions.info(a).label} in $min min", null, { onDismiss(); cb.runIn(d, a, min * 60) }, icon = R.drawable.ic_sleep)
                }
            }
            Spacer(Modifier.height(12.dp))
            Panel {
                cb.rename?.let { r -> SettingRow("Rename", null, { onDismiss(); r(d) }, icon = R.drawable.ic_edit); Divider() }
                SettingRow("Hide from Home", "Settings → Paired devices → Hidden devices shows it again", { onDismiss(); cb.hide(d) }, icon = R.drawable.ic_hide)
                d.trust?.let { t ->
                    Divider()
                    SettingRow("Trust", trustLabel(t) + " · change it in Orbithread on ${d.name}", icon = R.drawable.ic_key)
                }
                cb.remove?.let { r -> Divider(); SettingRow("Remove", null, { onDismiss(); r(d) }, icon = R.drawable.ic_trash, subtitleColor = c.danger) }
            }
        }
    }
}

fun trustLabel(t: String?): String = when (t) {
    "full" -> "Full"
    "control" -> "Control only"
    "ask" -> "Ask every time"
    null, "" -> "—"
    else -> "Custom"
}

private fun hint(d: Device, isSelf: Boolean): String = when {
    isSelf -> "This phone. Its battery and network are shared with your PCs."
    !d.agent -> "Offline. Add a Wake-on-LAN address on your PC's dashboard to wake it."
    else -> "Offline. No Wake-on-LAN address known for it."
}
