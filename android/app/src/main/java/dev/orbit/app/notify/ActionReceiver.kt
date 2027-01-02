// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.notify

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import dev.orbit.app.find.AccessoryRinger
import dev.orbit.app.find.LastSeen
import dev.orbit.app.find.Ringer
import dev.orbit.app.msg.FileSaver
import dev.orbit.app.tel.RemoteCalls
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch

/**
 * Notification buttons (not exported): Stop ringing, stop the earbuds tone, "They're with me", other phone's call,
 * other devices' media controls and its Snooze 1 h.
 */
class ActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        // Turn Orbit off: a button left on an old notification only stops a sound; nothing else runs or sends.
        if (dev.orbit.shared.OrbitOff.off && intent.action !in setOf(STOP_RING, AGENT_CALL_SILENCE, AGENT_CALL_RANG_OUT, STOP_ACCESSORY_RING)) return
        when (intent.action) {
            STOP_RING -> Ringer.stop(context)
            // docs/NOTES.md 6 "calls": Dismiss on an agent's call notification (tells the PC: it ends on every device).
            AGENT_CALL_DISMISS -> {
                val app = context.applicationContext
                // Only once unlocked: Android 12+ asks before this runs; an older one opens the call screen instead,
                // which asks for the unlock before it dismisses.
                val km = app.getSystemService(android.app.KeyguardManager::class.java)
                if (km != null && dev.orbit.shared.AgentCalls.needsUnlock(km.isKeyguardLocked, km.isDeviceSecure)) {
                    if (dev.orbit.app.agent.AgentCallCenter.active.value != null) {
                        runCatching { dev.orbit.app.agent.AgentCallCenter.screenIntent(app).send() }
                    }
                    return
                }
                val pending = goAsync()
                val pc = intent.getStringExtra(EXTRA_FROM)
                val id = intent.getStringExtra(EXTRA_ID)
                scope.launch {
                    try { dev.orbit.app.agent.AgentCallCenter.dismiss(app, pc, id) } finally { pending.finish() }
                }
            }
            // PROTOCOL 42.6: "Open in T3 Code" on an agent message's notification: the PC that owns it opens the chat.
            AGENT_OPEN -> {
                val pc = intent.getStringExtra(EXTRA_FROM) ?: return
                val id = intent.getStringExtra(EXTRA_ID) ?: return
                val app = context.applicationContext
                val pending = goAsync()
                scope.launch {
                    try {
                        val r = dev.orbit.app.agent.AgentInbox.get(app).openOnPc(pc, id)
                        kotlinx.coroutines.withContext(Dispatchers.Main) { dev.orbit.app.agent.AgentInbox.toast(app, r.text, long = !r.ok) }
                    } finally { pending.finish() }
                }
            }
            // PROTOCOL 63: the Morning card was swiped away; no other device shows it either.
            AGENT_MORNING_SEEN -> {
                val pc = intent.getStringExtra(EXTRA_FROM) ?: return
                val app = context.applicationContext
                val pending = goAsync()
                scope.launch {
                    try { dev.orbit.app.agent.AgentMorningCard.seen(app, pc) } finally { pending.finish() }
                }
            }
            // Mute on an agent's ringing call: this phone stops ringing, the call stays open.
            AGENT_CALL_SILENCE -> dev.orbit.app.agent.AgentCallCenter.silence(context)
            // A live call's notification: Hang up / End / Decline, and Mute. Hanging up works on a locked phone, like a phone call.
            LIVE_CALL_END -> {
                val pc = intent.getStringExtra(EXTRA_FROM) ?: return
                val id = intent.getStringExtra(EXTRA_ID) ?: return
                val app = context.applicationContext
                val pending = goAsync()
                scope.launch(Dispatchers.Main) {
                    try { kotlinx.coroutines.withTimeoutOrNull(9000) { dev.orbit.app.agent.LiveCallCenter.hangUp(app, pc, id) } } finally { pending.finish() }
                }
            }
            LIVE_CALL_MUTE -> dev.orbit.app.agent.LiveCallCenter.ui.value?.let { dev.orbit.app.agent.LiveCallCenter.mute(!it.muted) }
            // The ringing notification went: its 30 s timeout (kept by Android even while Orbit's process is frozen) or
            // a swipe. The call rang out; a quiet "missed call" takes its place.
            AGENT_CALL_RANG_OUT -> dev.orbit.app.agent.AgentCallCenter.rangOut(context, intent.getStringExtra(EXTRA_FROM).orEmpty(),
                intent.getStringExtra(EXTRA_ID).orEmpty(), intent.getStringExtra(EXTRA_CALL))
            STOP_ACCESSORY_RING -> AccessoryRinger.stopTone(context)
            // PROTOCOL 32: answered here, cleared on every device
            LB_DISMISS -> intent.getStringExtra(EXTRA_ID)?.let { dev.orbit.app.find.LeftBehindAlert.dismiss(context, it) }
            LB_SNOOZE -> dev.orbit.app.find.LeftBehindAlert.snoozeAll(context)
            WITH_ME -> {
                val id = intent.getStringExtra(EXTRA_ID) ?: return
                val app = context.applicationContext
                val pending = goAsync()
                scope.launch {
                    try { LastSeen.mute(app, id) } finally { pending.finish() }
                }
            }
            SAVE_FILE -> {
                val id = intent.getStringExtra(EXTRA_ID) ?: return
                val via = intent.getStringExtra(EXTRA_TO) ?: return
                val size = intent.getStringExtra(EXTRA_SIZE)?.toLongOrNull() ?: return
                val name = intent.getStringExtra(EXTRA_NAME) ?: "file"
                val from = intent.getStringExtra(EXTRA_FROM).orEmpty()
                val tag = intent.getStringExtra(EXTRA_TAG) ?: "file:$id"
                val app = context.applicationContext
                val share = intent.getStringExtra(EXTRA_SHARE)?.let { runCatching { dev.orbit.shared.OrbitJson.decodeFromString(dev.orbit.shared.ShareBody.serializer(), it) }.getOrNull() }
                // Outlives the receiver: big downloads take longer than goAsync allows.
                scope.launch { runCatching { FileSaver.download(app, via, id, name, size, from, tag, share) } }
            }
            CANCEL_TRANSFER -> intent.getStringExtra(EXTRA_TAG)?.let { FileSaver.cancel(it) } // PROTOCOL 43
            SAVE_FOLDER -> { // PROTOCOL 43.3: one Save for a big folder send
                val batch = intent.getStringExtra(EXTRA_ID) ?: return
                val from = intent.getStringExtra(EXTRA_FROM).orEmpty()
                val name = intent.getStringExtra(EXTRA_NAME) ?: "folder"
                val app = context.applicationContext
                scope.launch { runCatching { FileSaver.saveFolder(app, batch, from, name) } }
            }
            COPY_IMAGE -> {
                // PROTOCOL 31.1 "Copy": only our own saved screenshot (a MediaStore image or our FileProvider file).
                val uri = intent.getStringExtra(EXTRA_ID)?.let { android.net.Uri.parse(it) } ?: return
                val own = uri.scheme == "content" && (uri.authority == android.provider.MediaStore.AUTHORITY ||
                    uri.authority == "${context.packageName}.files")
                if (own) {
                    val app = context.applicationContext
                    val tag = intent.getStringExtra(EXTRA_TAG)
                    val pending = goAsync()
                    scope.launch {
                        try {
                            val ok = dev.orbit.app.medialink.PcShotSaver.copy(app, uri, tag)
                            // Android 13+ confirms a copy itself.
                            if (!ok || android.os.Build.VERSION.SDK_INT < 33) kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Main) {
                                android.widget.Toast.makeText(app, if (ok) "Screenshot copied" else "Couldn't copy the screenshot", android.widget.Toast.LENGTH_SHORT).show()
                            }
                        } finally { pending.finish() }
                    }
                }
            }
            OTHER_MEDIA -> {
                val device = intent.getStringExtra(EXTRA_ID) ?: return
                val action = intent.getStringExtra(EXTRA_ACTION) ?: return
                val app = context.applicationContext
                val pending = goAsync()
                scope.launch {
                    try { dev.orbit.app.media.OtherMedia.control(app, device, action) } finally { pending.finish() }
                }
            }
            OTHER_MEDIA_SNOOZE -> {
                val app = context.applicationContext
                val pending = goAsync()
                scope.launch {
                    try { dev.orbit.app.media.OtherMedia.snooze(app) } finally { pending.finish() }
                }
            }
            CALL_ACTION -> {
                val to = intent.getStringExtra(EXTRA_TO) ?: return
                val action = intent.getStringExtra(EXTRA_ACTION) ?: return
                val name = intent.getStringExtra(EXTRA_NAME).orEmpty()
                val call = intent.getStringExtra(EXTRA_CALL)
                val app = context.applicationContext
                val pending = goAsync()
                scope.launch {
                    try { RemoteCalls.act(app, to, name, call, action) } finally { pending.finish() }
                }
            }
        }
    }

    companion object {
        const val STOP_RING = "dev.orbit.STOP_RING"
        const val AGENT_CALL_DISMISS = "dev.orbit.AGENT_CALL_DISMISS"
        const val LIVE_CALL_END = "dev.orbit.LIVE_CALL_END"
        const val LIVE_CALL_MUTE = "dev.orbit.LIVE_CALL_MUTE"
        const val AGENT_CALL_SILENCE = "dev.orbit.AGENT_CALL_SILENCE"
        const val AGENT_OPEN = "dev.orbit.AGENT_OPEN"
        const val AGENT_MORNING_SEEN = "dev.orbit.AGENT_MORNING_SEEN"
        const val AGENT_CALL_RANG_OUT = "dev.orbit.AGENT_CALL_RANG_OUT"
        const val STOP_ACCESSORY_RING = "dev.orbit.STOP_ACCESSORY_RING"
        const val WITH_ME = "dev.orbit.WITH_ME"
        const val LB_DISMISS = "dev.orbit.LB_DISMISS"
        const val LB_SNOOZE = "dev.orbit.LB_SNOOZE"
        const val CALL_ACTION = "dev.orbit.CALL_ACTION"
        const val SAVE_FILE = "dev.orbit.SAVE_FILE"
        const val CANCEL_TRANSFER = "dev.orbit.CANCEL_TRANSFER"
        const val SAVE_FOLDER = "dev.orbit.SAVE_FOLDER"
        const val COPY_IMAGE = "dev.orbit.COPY_IMAGE"
        const val OTHER_MEDIA = "dev.orbit.OTHER_MEDIA"
        const val OTHER_MEDIA_SNOOZE = "dev.orbit.OTHER_MEDIA_SNOOZE"
        const val EXTRA_SIZE = "size"
        const val EXTRA_FROM = "from"
        const val EXTRA_TAG = "tag"
        const val EXTRA_SHARE = "share"
        const val EXTRA_ID = "id"
        const val EXTRA_TO = "to"
        const val EXTRA_NAME = "name"
        const val EXTRA_CALL = "call"
        const val EXTRA_ACTION = "action"
        private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    }
}
