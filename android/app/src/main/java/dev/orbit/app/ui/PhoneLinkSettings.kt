// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import dev.orbit.app.sync.NetworkCollector
import dev.orbit.shared.Away
import android.Manifest
import android.content.Context
import android.content.Intent
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.animateContentSize
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.data.OrbitState
import dev.orbit.app.find.Locator
import dev.orbit.app.phonelink.PairedPhone
import dev.orbit.app.phonelink.PhoneControls
import dev.orbit.app.phonelink.PhoneTls
import dev.orbit.shared.PhonePairInfo
import dev.orbit.shared.PhonePairUri
import dev.orbit.shared.PhoneTrust
import dev.orbit.shared.QrCode
import kotlinx.coroutines.delay

/**
 * Settings → Paired phones (PHONE-LINK 2–4): the phones paired directly with their trust level and left-behind switch,
 * "Pair a phone" (this phone's QR) / "Scan a phone's code", and on the phone to be controlled the one switch "Let my
 * other phones control this phone" with its checklist. Every permission is asked only from its own Allow button.
 */
@Composable
fun PhoneLinkSection(vm: MainViewModel, state: OrbitState, onScan: () -> Unit, onAway: () -> Unit = {}) {
    val c = Orbit.colors
    val data by vm.phoneStore.data.collectAsStateWithLifecycle()
    val errors by vm.phoneLink.errors.collectAsStateWithLifecycle()
    val live by vm.phoneLink.live.collectAsStateWithLifecycle()
    var showQr by rememberSaveable { mutableStateOf(false) }
    var unpair by rememberSaveable { mutableStateOf<String?>(null) }
    Column {
        SectionLabel("Paired phones")
        Panel {
            if (data.phones.isEmpty()) SettingRow("No phones paired", "Pair your other phone to control it directly — no PC needed")
            data.phones.forEachIndexed { i, p ->
                if (i > 0) Divider()
                PhoneRow(vm, state, p, errors[p.id], p.id in live, onAway) { unpair = p.id }
            }
            Divider()
            Row(Modifier.fillMaxWidth().padding(12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                PrimaryButton("Pair a phone", { showQr = true }, Modifier.weight(1f), icon = R.drawable.ic_qr, enabled = PhoneTls.supported)
                GhostButton("Scan its code", onScan, Modifier.weight(1f), icon = R.drawable.ic_scan)
            }
            if (!PhoneTls.supported) Hint("Phone pairing needs Android 10 or newer on both phones.")
        }
        Spacer(Modifier.height(12.dp))
        LocationPanel(vm, data.shareLocation)
    }
    if (showQr) PairPhoneDialog(vm, onScan = { showQr = false; onScan() }) { showQr = false }
    unpair?.let { id -> data.phone(id) }?.let { p ->
        ConfirmDialog(
            "Unpair ${p.name}?", "Unpair", onConfirm = { vm.unpairPhone(p.id, p.name); unpair = null }, onDismiss = { unpair = null },
            text = "This phone forgets ${p.name} and its key. ${p.name} can't reach this phone any more; pair again to undo.",
        )
    }
}

@Composable
private fun PhoneRow(vm: MainViewModel, state: OrbitState, p: PairedPhone, error: String?, live: Boolean, onAway: () -> Unit, onUnpair: () -> Unit) {
    val c = Orbit.colors
    var open by rememberSaveable(p.id) { mutableStateOf(false) }
    val d = state.device(p.id)
    val via = state.via[p.id]?.label
    Column(Modifier.animateContentSize(motion(MotionKind.Smooth))) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 64.dp).clickable(onClickLabel = if (open) "Hide options" else "Options for ${p.name}") { open = !open }
                .padding(start = 12.dp, end = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (d != null) OrbitRing(d, 40.dp) else Glyph(R.drawable.ic_phone, c.muted, 20.dp)
            Spacer(Modifier.width(12.dp))
            Column(Modifier.weight(1f)) {
                Text(p.name, style = MaterialTheme.typography.titleSmall, color = c.text)
                Text(
                    listOfNotNull(
                        error ?: when { live -> "Live"; d?.online == true -> "Online"; else -> "Offline" },
                        via?.let { "via $it" }.takeIf { error == null },
                        "Trust: " + trustLabel(p.trust),
                    ).joinToString(" · "),
                    style = MaterialTheme.typography.bodySmall, color = if (error != null) c.bad else c.muted,
                )
            }
            IconBtn(R.drawable.ic_trash, "Unpair ${p.name}", onUnpair)
        }
        if (open) Column(Modifier.padding(start = 8.dp, end = 8.dp, bottom = 8.dp).clip(CardShape).background(c.raised)) {
            Text("What ${p.name} may do on this phone", style = MaterialTheme.typography.bodySmall, color = c.muted,
                modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 12.dp))
            FlowRow(Modifier.fillMaxWidth().padding(12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                PhoneTrust.LEVELS.forEach { t -> TextChip(trustLabel(t), selected = p.trust == t) { vm.setPhoneTrust(p.id, t) } }
            }
            Hint(when (p.trust) {
                PhoneTrust.FULL -> "Sync, sending you links, text and files, and seeing your location if you share it."
                PhoneTrust.CONTROL -> "Sync only (media, Do Not Disturb) — not location or sending."
                else -> "Each request shows Allow / Deny here; no answer in 30 s means no."
            })
            // HOMEFIRST: it needs Tailscale to know where the other phone is once apart; without it the row shows off and
            // disabled, and the person's choice comes back by itself with Tailscale (Away.leftBehind).
            val context = LocalContext.current
            val tick = rememberResumeTick()
            val away = remember(tick, state.lastSyncAt) { Away.available(NetworkCollector.tailnetNetwork(context) != null) }
            if (away) {
                SettingRow("Left-behind alert", "Notify when you walk away from ${p.name}", { vm.setPhoneLeftBehind(p.id, !p.leftBehind) }, icon = R.drawable.ic_radar) {
                    OrbitSwitch(p.leftBehind) { vm.setPhoneLeftBehind(p.id, it) }
                }
            } else {
                SettingRow("Left-behind alert", Away.NEEDS, onAway, icon = R.drawable.ic_radar) { OrbitSwitch(false, null) }
            }
        }
    }
}

/**
 * "Share location with my phones" and, while it's on, the location permission it needs (through its prominent
 * disclosure). There is no "Let my other phones control this phone": one phone never controls another (PhoneScope).
 */
@Composable
private fun LocationPanel(vm: MainViewModel, shareLocation: Boolean) {
    val context = LocalContext.current
    var tick by remember { mutableLongStateOf(0L) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { tick++ }
    val loc = remember(tick) { Locator.hasPermission(context) }
    val locLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { tick++ }
    val disclose = rememberDisclosureGate()
    val askLocation: () -> Unit = {
        disclose.request(arrayOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION)) {
            if (it.isNotEmpty()) locLauncher.launch(it)
        }
    }
    // Turning it on asks for location then (its disclosure first); refused or taken away later, the row below says so.
    val set: (Boolean) -> Unit = { on -> vm.setShareLocation(on); if (on && !loc) askLocation() }
    Panel {
        SettingRow("Share location with my phones", "Coarse position for left-behind alerts and Find (full trust only)",
            { set(!shareLocation) }, icon = R.drawable.ic_map_pin) { OrbitSwitch(shareLocation, set) }
        if (shareLocation && !loc) CheckRow("Location", "Needed to share where this phone is", false, askLocation)
        Hint("Your phones sync and send to each other; they can't control one another. Ring, media and Do Not Disturb for a phone come from your PCs.")
    }
}

@Composable
private fun CheckRow(title: String, subtitle: String, granted: Boolean, allow: () -> Unit) {
    val c = Orbit.colors
    SettingRow(title, subtitle, icon = if (granted) R.drawable.ic_check else R.drawable.ic_key) {
        if (granted) Tag("Allowed", c.live) else TextBtn("Allow", allow)
    }
}

private fun openSettings(context: Context, action: String) {
    runCatching { context.startActivity(Intent(action).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
        .onFailure { runCatching { context.startActivity(Intent(android.provider.Settings.ACTION_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) } }
}

/**
 * "Pair a phone" (PHONE-LINK 2): this phone's one-time code as a QR + text, valid 5 minutes. Closes by itself once the
 * other phone paired (a toast says so) or the code expired.
 */
@Composable
fun PairPhoneDialog(vm: MainViewModel, onScan: () -> Unit, onDismiss: () -> Unit) {
    val c = Orbit.colors
    var info by remember { mutableStateOf<PhonePairInfo?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var left by remember { mutableLongStateOf(0L) }
    val current by vm.phoneHost.pairing.collectAsStateWithLifecycle()
    LaunchedEffect(Unit) {
        val (i, e) = vm.startPhonePairing()
        info = i; error = e
    }
    LaunchedEffect(info) {
        while (info != null) {
            left = ((vm.phoneHost.pairingExpiresAt() ?: 0L) - System.currentTimeMillis()).coerceAtLeast(0)
            delay(1000)
        }
    }
    // Paired (or expired): the code is gone.
    LaunchedEffect(current, info) { if (info != null && current == null) onDismiss() }
    val close = { vm.stopPhonePairing(); onDismiss() }
    AlertDialog(
        onDismissRequest = close,
        confirmButton = { TextBtn("Done", close) },
        dismissButton = { TextBtn("Scan instead", { vm.stopPhonePairing(); onScan() }, c.muted) },
        title = { Text("Pair a phone", style = MaterialTheme.typography.titleLarge) },
        text = {
            Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.fillMaxWidth()) {
                val i = info
                when {
                    error != null -> Text(error!!, style = MaterialTheme.typography.bodyMedium, color = c.bad)
                    i == null -> Text("Preparing a code…", style = MaterialTheme.typography.bodyMedium, color = c.muted)
                    else -> {
                        Text("On your other phone open Orbithread → Settings → Paired devices → Paired phones → Scan its code.",
                            style = MaterialTheme.typography.bodyMedium, color = c.muted, textAlign = TextAlign.Center)
                        Spacer(Modifier.height(16.dp))
                        QrImage(PhonePairUri.build(i), Modifier.fillMaxWidth(0.8f).semantics { contentDescription = "Pairing QR code for ${i.name}" })
                        Spacer(Modifier.height(12.dp))
                        Text(i.code.chunked(4).joinToString("-"), style = MaterialTheme.typography.headlineSmall.copy(fontFamily = FontFamily.Monospace, letterSpacing = 2.sp), color = c.text)
                        Text("${i.name} · ${i.address} · key ${i.pin.take(4)} ${i.pin.drop(4).take(4)}… · ${left / 60000}:${"%02d".format(left / 1000 % 60)}",
                            style = MaterialTheme.typography.bodySmall.merge(Tabular), color = c.faint, textAlign = TextAlign.Center)
                    }
                }
            }
        },
        containerColor = c.surface, titleContentColor = c.text, textContentColor = c.muted, shape = IslandShape, tonalElevation = 0.dp,
    )
}

/** Dark modules on white with a 4-module quiet zone (scanners need light around the code, whatever the theme). */
@Composable
fun QrImage(text: String, modifier: Modifier = Modifier) {
    val qr = remember(text) { QrCode.encodeText(text, QrCode.Ecc.MEDIUM) }
    Canvas(modifier.aspectRatio(1f).clip(CardShape).background(Color.White)) {
        val n = qr.size + 8
        val cell = size.minDimension / n
        for (y in 0 until qr.size) for (x in 0 until qr.size) if (qr[x, y]) {
            drawRect(Color.Black, Offset((x + 4) * cell, (y + 4) * cell), Size(cell + 0.5f, cell + 0.5f))
        }
    }
}
