// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.Manifest
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.medialink.MediaConsentActivity
import dev.orbit.app.medialink.PcMedia
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Device
import dev.orbit.shared.MediaLinks
import dev.orbit.shared.PhoneLinkCaps
import kotlinx.coroutines.launch

/**
 * A paired PC's media card on its device screen (PROTOCOL 29.5): "Use as PC microphone", "Listen to <PC>" (+ Low
 * data), "Play on <PC> speakers", each a switch showing whether it runs. What the PC can do comes from
 * `GET /api/phone/link` (cable, loopback, speakers, this phone's permissions there); an agent without it (404) shows
 * no card. Tapping needs no extra confirmation here — the user asked; the PC may still ask its own user.
 */
@Composable
fun PcMediaCard(d: Device) {
    val c = Orbit.colors
    val context = LocalContext.current
    val repo = remember { OrbitRepository.get(context) }
    var caps by remember(d.id) { mutableStateOf<PhoneLinkCaps?>(null) }
    var missing by remember(d.id) { mutableStateOf(false) }
    val running by PcMedia.running.collectAsStateWithLifecycle()
    LaunchedEffect(d.id, d.online, running.keys) {
        if (!d.online) return@LaunchedEffect
        when (val r = repo.callAgentById(d.id, 4000) { phoneLink() }) {
            is ApiResult.Ok -> { caps = r.value; missing = false }
            is ApiResult.Err -> if (r.code == 404) missing = true
        }
    }
    if (missing || !d.online && running.values.none { it.pcId == d.id }) return
    var low by rememberSaveable(d.id) { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val settings by remember { OrbitSettings.get(context).data }.collectAsStateWithLifecycle(null)
    val askMic = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
        if (ok) PcMedia.start(context, d.id, d.name, MediaLinks.MIC)
        // Refused (or Android stopped asking): said, not a switch that silently does nothing.
        else android.widget.Toast.makeText(context, "The PC microphone needs the microphone. Allow it in Settings → Permissions.",
            android.widget.Toast.LENGTH_LONG).show()
    }
    val toggle: (String) -> Unit = { kind ->
        if (running[kind]?.pcId == d.id) PcMedia.stop(kind)
        else when (kind) {
            MediaLinks.MIC -> if (PcMedia.hasPermission(context, kind)) PcMedia.start(context, d.id, d.name, kind) else askMic.launch(Manifest.permission.RECORD_AUDIO)
            MediaLinks.LISTEN -> PcMedia.start(context, d.id, d.name, kind, low = low)
            MediaLinks.SPEAKERS -> MediaConsentActivity.startLocal(context, d.id, d.name, kind)
        }
    }
    val k = caps
    fun perm(kind: String): String? = MediaLinks.permOf(kind)?.let { k?.perms?.get(it) }

    Column(Modifier.fillMaxWidth().clip(TileShape).background(c.surface)) {
        LinkRow(d, MediaLinks.MIC, running, "Use as PC microphone", R.drawable.ic_mic,
            idle = "Apps on ${d.name} pick “CABLE Output” as their mic",
            unavailable = if (k != null && k.cable.isEmpty()) MediaLinks.noCableHint(d.name) else null,
            perm = perm(MediaLinks.MIC), onToggle = toggle)
        Divider()
        LinkRow(d, MediaLinks.LISTEN, running, "Listen to ${d.name}", R.drawable.ic_headphones,
            idle = "Hear what ${d.name} plays on this phone",
            unavailable = if (k != null && !k.loopback) "${d.name} can't share its audio" else null,
            perm = perm(MediaLinks.LISTEN), onToggle = toggle)
        val listening = running[MediaLinks.LISTEN]?.pcId == d.id
        Row(
            Modifier.fillMaxWidth().heightIn(min = 48.dp).toggleable(low, enabled = !listening, role = Role.Checkbox, onValueChange = { low = it })
                .padding(start = 46.dp, end = 16.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.size(40.dp), contentAlignment = Alignment.Center) { OrbitCheckbox(if (listening) running[MediaLinks.LISTEN]?.low == true else low, null) }
            Text("Low data (mono, works over Bluetooth)", style = MaterialTheme.typography.bodySmall, color = if (listening) c.faint else c.muted)
        }
        // Echo guard: the PC's own speakers go quiet while this phone plays its sound (restored when listening stops).
        val muteListen = if (listening) running[MediaLinks.LISTEN]?.muted == true else settings?.let { d.id !in it.listenNoMute } ?: true
        CheckRow(muteListen, "Mute ${d.name} speakers while listening") { on ->
            scope.launch { OrbitSettings.get(context).setListenMute(d.id, on) }
            if (listening) PcMedia.setMute(MediaLinks.LISTEN, on)
        }
        Divider()
        LinkRow(d, MediaLinks.SPEAKERS, running, "Play on ${d.name} speakers", R.drawable.ic_speaker,
            idle = "What this phone plays comes out of ${d.name}",
            unavailable = when {
                !PcMedia.speakersSupported -> "Needs Android 10 or newer"
                k != null && !k.speakers -> "${d.name} has no speakers right now"
                else -> null
            },
            perm = perm(MediaLinks.SPEAKERS), onToggle = toggle)
        if (PcMedia.speakersSupported) {
            val sending = running[MediaLinks.SPEAKERS]?.pcId == d.id
            val mutePhone = if (sending) running[MediaLinks.SPEAKERS]?.muted == true else settings?.speakersKeepPhone != true
            CheckRow(mutePhone, "Mute this phone while playing on ${d.name}") { on ->
                scope.launch { OrbitSettings.get(context).setSpeakersMutePhone(on) }
                if (sending) PcMedia.setMute(MediaLinks.SPEAKERS, on)
            }
        }
    }
}

/** An indented checkbox option under a link row (Low data, the echo guard's mutes). */
@Composable
private fun CheckRow(checked: Boolean, text: String, enabled: Boolean = true, onChange: (Boolean) -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).toggleable(checked, enabled = enabled, role = Role.Checkbox, onValueChange = onChange)
            .padding(start = 46.dp, end = 16.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(40.dp), contentAlignment = Alignment.Center) { OrbitCheckbox(checked, null) }
        Text(text, style = MaterialTheme.typography.bodySmall, color = if (enabled) c.muted else c.faint)
    }
}

@Composable
private fun LinkRow(
    d: Device, kind: String, running: Map<String, PcMedia.Running>, title: String, icon: Int,
    idle: String, unavailable: String?, perm: String?, onToggle: (String) -> Unit,
) {
    val c = Orbit.colors
    val r = running[kind]
    val mine = r?.pcId == d.id
    val blocked = perm == "deny"
    val enabled = mine || (d.online && unavailable == null && !blocked)
    val sub = when {
        mine -> r!!.status
        unavailable != null -> unavailable
        blocked -> "Not allowed on ${d.name} (change it there)"
        r != null -> "In use for ${r.pcName} · tap to move it here"
        perm == "ask" -> "$idle · ${d.name} asks first"
        else -> idle
    }
    SettingRow(title, sub, onClick = if (enabled) ({ onToggle(kind) }) else null, icon = icon,
        subtitleColor = if (unavailable != null && !mine) c.warn else c.muted) {
        OrbitSwitch(mine, if (enabled) ({ _ -> onToggle(kind) }) else null)
    }
}
