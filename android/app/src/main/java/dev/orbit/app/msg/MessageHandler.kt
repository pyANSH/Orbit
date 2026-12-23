// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.msg

import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.os.Build
import android.os.PersistableBundle
import androidx.core.app.NotificationCompat
import androidx.core.content.edit
import androidx.core.net.toUri
import dev.orbit.app.data.AgentEntry
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.find.AccessoryRinger
import dev.orbit.app.find.Ringer
import dev.orbit.app.media.PhoneMedia
import dev.orbit.app.notify.Notifier
import dev.orbit.app.notify.OrbitNotificationListener
import dev.orbit.app.share.ClipSync
import dev.orbit.app.tel.PhoneContacts
import dev.orbit.app.tel.RemoteCalls
import dev.orbit.app.tel.Sms
import dev.orbit.app.tel.Tel
import dev.orbit.app.tel.TelConsent
import dev.orbit.shared.AlertBody
import dev.orbit.shared.CallActionBody
import dev.orbit.shared.CallBody
import dev.orbit.shared.ClipboardBody
import dev.orbit.shared.DndSetBody
import dev.orbit.shared.MediaControl
import dev.orbit.shared.MediaControlBody
import dev.orbit.shared.Msg
import dev.orbit.shared.Msgs
import dev.orbit.shared.NotificationBody
import dev.orbit.shared.NotificationKeyBody
import dev.orbit.shared.Otp
import dev.orbit.shared.OtherDevicePopups
import dev.orbit.shared.RingBody
import dev.orbit.shared.SeenIds
import dev.orbit.shared.ShareBody
import dev.orbit.shared.SyncMsgs
import dev.orbit.app.sync.DeviceSync
import dev.orbit.shared.SmsSendBody
import dev.orbit.shared.Times
import dev.orbit.shared.bodyAs
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** Receiving side of PROTOCOL 10, 14 + 17 on the phone (the table's "phone" column). Dedupes by Msg id. */
object MessageHandler {
    private val scope = kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.SupervisorJob() + Dispatchers.IO)

    /**
     * A plain `share` file. Relayed by a PC from a linked phone, it gets this phone's own trust for that phone, like one
     * over the phone link (control → refused, ask → Allow / Deny prompt that needs an unlock, asked in the background so
     * the inbox loop never waits on it; full → received).
     */
    private suspend fun receiveFile(ctx: Context, m: Msg, b: ShareBody, from: String, paired: AgentEntry?, direct: Boolean) {
        val linked = if (direct || paired != null) null else dev.orbit.app.phonelink.PhoneStore.get(ctx).value.phone(m.from)
        when (dev.orbit.shared.PhoneTrust.relayedShare(direct, paired != null, linked?.trust)) {
            null, dev.orbit.shared.Decision.ALLOW -> FileSaver.receive(ctx, m, b, from)
            dev.orbit.shared.Decision.DENY -> Unit
            dev.orbit.shared.Decision.ASK -> {
                val app = ctx.applicationContext
                val what = "send you ${Msgs.safeFileName(b.name) ?: "a file"}"
                scope.launch { if (dev.orbit.app.phonelink.PhoneConsent.ask(app, linked!!.name, what)) runCatching { FileSaver.receive(app, m, b, from) } }
            }
        }
    }

    private const val PREFS = "orbit_msgs"
    private const val SEEN = "seen"
    private const val MAX_SEEN = 400

    private var seen: SeenIds? = null

    /** Handles new messages in order; already-seen ids are skipped (a phone may get one twice after switching agent). */
    /**
     * [direct]: posted by a paired phone over the phone link (PHONE-LINK 1) — `from` is that phone's pairing id, never a
     * PC, even when it equals a paired PC's id (a phone may pick any id at pairing).
     */
    suspend fun handle(context: Context, msgs: List<Msg>, via: AgentEntry? = null, direct: Boolean = false) {
        // Turn Orbit off, and a feature turned off in Features: their messages are dropped unread.
        val kept = dev.orbit.shared.Features.received(dev.orbit.shared.OrbitOff.received(msgs))
        if (kept.isEmpty()) return
        val app = context.applicationContext
        val selfId = OrbitRepository.get(app).settings.phoneId()
        // Calls first (V3-API 4: answer is never delayed — not even by a file in the same batch); then `pc_shot`
        // announcements, so their `share` file is recognised whatever the order (PROTOCOL 31.1); order kept otherwise.
        for (m in Msgs.withinCaps(kept).sortedBy { if (it.type == Msgs.CALL_ACTION || it.type == Msgs.CALL) 0 else if (it.type == Msgs.PC_SHOT || it.type == Msgs.PHONE_SHOT) 1 else 2 }) {
            if (!markSeen(app, m.id) || m.from == selfId) continue
            runCatching { handleOne(app, m, selfId, via, direct) }
        }
    }

    /**
     * [allowed]: the user already allowed this relayed text / link / clipboard Msg (its "ask" prompt), so the phone
     * trust gate below is skipped the second time.
     */
    private suspend fun handleOne(ctx: Context, m: Msg, selfId: String, via: AgentEntry?, direct: Boolean, allowed: Boolean = false) {
        if (dev.orbit.shared.OrbitOff.off) return
        val s = OrbitRepository.get(ctx).settings.snapshot()
        // PROTOCOL 19: `from` is set by the agents. Only paired PCs are trusted for the sensitive types below;
        // names shown to the user come from this phone's pairing list when the sender is a paired PC.
        // A message another PC relayed (relayedBy, set by the agent) never gets the trust of the PC named in `from`.
        val paired = if (direct || m.isRelayed) null else s.agent(m.from)
        val from = senderName(ctx, m, paired, via)
        // Text, links and clipboard a PC relayed from a linked phone: this phone's own trust for it, like over the phone
        // link (control → dropped; ask → Allow / Deny in the background, nothing on the clipboard before Allow). Files
        // are gated in receiveFile, after an announced screenshot (its own prompt) is claimed.
        val textual = m.type == Msgs.CLIPBOARD || m.type == Msgs.SHARE && m.bodyAs<ShareBody>()?.kind != Msgs.SHARE_FILE
        if (textual && !allowed) {
            val linked = if (direct || paired != null) null else dev.orbit.app.phonelink.PhoneStore.get(ctx).value.phone(m.from)
            when (dev.orbit.shared.PhoneTrust.relayedShare(direct, paired != null, linked?.trust)) {
                dev.orbit.shared.Decision.DENY -> return
                dev.orbit.shared.Decision.ASK -> {
                    if (m.type == Msgs.CLIPBOARD && m.bodyAs<ClipboardBody>()?.auto == true) return // background sync never asks
                    val what = when {
                        m.type == Msgs.CLIPBOARD && m.bodyAs<ClipboardBody>()?.image != null -> "put an image on your clipboard"
                        m.type == Msgs.CLIPBOARD -> "put text on your clipboard"
                        m.bodyAs<ShareBody>()?.kind == Msgs.SHARE_URL -> "send you a link"
                        else -> "send you text"
                    }
                    val app = ctx.applicationContext
                    scope.launch {
                        if (dev.orbit.app.phonelink.PhoneConsent.ask(app, linked!!.name, what)) runCatching { handleOne(app, m, selfId, via, direct, allowed = true) }
                    }
                    return
                }
                dev.orbit.shared.Decision.ALLOW, null -> Unit
            }
        }
        when (m.type) {
            Msgs.NOTIFICATION -> {
                if (!s.showOtherNotifications) return
                val b = m.bodyAs<NotificationBody>() ?: return
                if (b.live) return // an older phone's order tracking (PROTOCOL 38, removed): not a notification per update
                // PROTOCOL 33: "In Orbit only" keeps it in the Notifications list unless it's a text, a call, a code or allowed
                mirror(ctx, m, b, from, post = OtherDevicePopups.notificationPopsUp(s.otherNotificationsInOrbit, s.popupApps, b))
            }
            Msgs.NOTIFICATION_REMOVED -> m.bodyAs<NotificationKeyBody>()?.let {
                Notifier.cancel(ctx, mirrorTag(m.from, it.key), Notifier.ID_ITEM)
                Inbox.remove(ctx, mirrorTag(m.from, it.key)) // gone on its phone: gone from the list too, like a PC's feed
            }
            Msgs.NOTIFICATION_DISMISS -> m.bodyAs<NotificationKeyBody>()?.let { OrbitNotificationListener.dismiss(it.key) }
            // PROTOCOL 47: a paired PC replies to / presses a button of one of this phone's notifications (NotifReplies gates it).
            Msgs.NOTIFICATION_ACTION -> if (!direct && m.to == selfId) m.bodyAs<dev.orbit.shared.NotificationActionBody>()?.let {
                dev.orbit.app.notify.NotifReplies.onRequest(ctx, m, it, paired != null, from, via?.id)
            }
            // Only a PC rings this phone (or its accessories): never another phone, directly or relayed (PhoneScope).
            // PROTOCOL 50: once the sound really plays, the paired PC that rang hears so (AckSender).
            Msgs.RING, Msgs.RING_STOP -> if (fromPc(ctx, m, paired, direct)) ring(ctx, m.type == Msgs.RING, m.bodyAs<RingBody>()?.target, selfId, from) { rang ->
                if (rang) AckSender.send(ctx, m, fromPairedPc = paired != null)
            }
            // docs/NOTES.md 6 "calls": an agent's unanswered question, escalated into a call by a paired PC. The answer
            // goes back to that PC, so only a PC paired with this phone can call.
            dev.orbit.shared.AgentCalls.CALL -> if (paired != null) m.bodyAs<dev.orbit.shared.AgentCallBody>()?.let {
                dev.orbit.app.agent.AgentCallCenter.onCall(ctx, paired.id, paired.name, it)
            }
            // docs/PRESENCE.md: a paired PC asks where this phone is (calibration, or an agent deciding whether to call).
            dev.orbit.shared.PresenceProbeBody.TYPE -> if (paired != null) m.bodyAs<dev.orbit.shared.PresenceProbeBody>()?.let {
                dev.orbit.app.sync.PresenceProbe.answer(ctx, paired.id, it)
            }
            dev.orbit.shared.AgentCalls.CALL_END -> if (paired != null) m.bodyAs<dev.orbit.shared.AgentCallEndBody>()?.let {
                dev.orbit.app.agent.AgentCallCenter.onEnd(ctx, paired.id, it)
            }
            // PROTOCOL 63: a paired PC's Morning card, and its end once it was seen on another device.
            dev.orbit.shared.AgentMorning.CARD -> if (paired != null) m.bodyAs<dev.orbit.shared.AgentMorningBody>()?.let {
                dev.orbit.app.agent.AgentMorningCard.show(ctx, paired.id, from, it)
            }
            dev.orbit.shared.AgentMorning.END -> if (paired != null) dev.orbit.app.agent.AgentMorningCard.end(ctx, paired.id)
            // PROTOCOL 22.2: media controls only from paired PCs (like ring); output_picker → tap-to-open notification.
            Msgs.MEDIA_CONTROL -> if (paired != null) m.bodyAs<MediaControlBody>()?.let { b ->
                if (b.action == MediaControl.OUTPUT_PICKER) PhoneMedia.notifyOutputPicker(ctx, from)
                else {
                    DeviceSync.markRemoteMedia() // SYNC §3: a start a PC caused is not a local play-start
                    PhoneMedia.control(ctx, b.action, b.positionMs, b.value)
                }
            }
            // PROTOCOL 29.4: phone ↔ PC media, only from a paired PC and addressed to this phone.
            Msgs.MEDIA_LINK -> if (paired != null && m.to == selfId) dev.orbit.app.medialink.PcMedia.onMessage(ctx, m, paired)
            // CTRL-CONTRACT 4: a paired PC wants to control (or see) this phone through the app: only a PC paired with this
            // phone, addressed to it; the phone then opens the stream to that PC itself.
            Msgs.CONTROL -> if (paired != null && m.to == selfId) dev.orbit.app.control.ControlLink.onMessage(ctx, m, paired)
            // PROTOCOL 45: a paired PC's dashboard browses this phone's photos (PhonePhotos checks the setting and origin).
            Msgs.PHOTOS_REQ -> if (paired != null && m.to == selfId) dev.orbit.app.medialink.PhonePhotos.onMessage(ctx, m, paired)
            // PROTOCOL 31.1: a paired PC's screenshot announcement (its bytes follow as a `share` file).
            Msgs.PC_SHOT -> if (paired != null && m.to == selfId) dev.orbit.app.medialink.PcShotSaver.onAnnounce(ctx, m, paired)
            // PROTOCOL 31.4: a linked phone's screenshot announcement (direct, or relayed by a PC); this phone's trust applies.
            Msgs.PHONE_SHOT -> if (paired == null && m.to == selfId) dev.orbit.app.medialink.PcShotSaver.onPhoneAnnounce(ctx, m, direct)
            // SYNC §3: from a paired PC, a paired phone, or relayed by a paired PC (which checked the sender).
            SyncMsgs.SYNC_SETTINGS, SyncMsgs.MEDIA_SYNC, SyncMsgs.DND_SYNC -> {
                val trusted = paired != null || via != null ||
                    dev.orbit.app.phonelink.PhoneStore.get(ctx).value.phone(m.from) != null
                if (trusted) DeviceSync.onMessage(ctx, m, selfId)
            }
            // SYNC §3 extra: a PC dashboard's DND switch for this phone (from a paired PC, or relayed by one).
            SyncMsgs.DND_SET -> if (fromPc(ctx, m, paired, direct) && (m.to == selfId)) {
                m.bodyAs<DndSetBody>()?.let { DeviceSync.onDndSet(ctx, it.on, from) }
            }
            // An older device's timers and focus sessions (Focus and timers, removed): dropped quietly.
            in Msgs.RETIRED -> Unit
            // PROTOCOL 32: left-behind alerts on every device — from a paired PC, a paired phone, or relayed by a PC.
            dev.orbit.shared.LeftBehindAlerts.TYPE -> {
                val trusted = paired != null || via != null ||
                    dev.orbit.app.phonelink.PhoneStore.get(ctx).value.phone(m.from) != null
                if (trusted) dev.orbit.app.find.LeftBehindAlert.onMessage(ctx, m)
            }
            // ---- Smart triggers (PROTOCOL 26) ---- a paired PC's rule switches left-behind alerts (silently, logged)
            Msgs.LEFT_BEHIND_ALERTS -> if (paired != null) {
                m.bodyAs<dev.orbit.shared.LeftBehindAlertsBody>()?.let { dev.orbit.app.rules.AccessoryEvents.setLeftBehindAll(ctx, it.on, from) }
            }
            // ---- end Smart triggers ----
            Msgs.CLIPBOARD -> {
                val b = m.bodyAs<ClipboardBody>() ?: return
                // PROTOCOL 41: an image clip, fetched from its PC in the background (same rules as text below).
                if (b.image != null && b.text.isEmpty()) return dev.orbit.app.share.ClipImageSync.receive(ctx, m, b, from, paired)
                if (b.text.isEmpty() || b.text.length > Msgs.MAX_CLIPBOARD) return
                val secret = Otp.sensitiveClip(b.text, b.sensitive)
                if (b.auto == true) {
                    // PROTOCOL 15/19: automatic sync → set silently, only from paired PCs and while sync is on.
                    if (s.clipboardSync && paired != null) setClipboard(ctx, b.text, secret)
                    return
                }
                // PROTOCOL 50: the paired PC that sent it hears it's on the clipboard, only when it really is.
                if (setClipboard(ctx, b.text, secret)) AckSender.send(ctx, m, fromPairedPc = paired != null)
                quiet(ctx, "clip", "Clipboard from $from", b.text, secret = secret)
                Inbox.add(ctx, Inbox.Item(m.id, Inbox.CLIP, from, "Clipboard", b.text, fromId = m.from))
            }
            Msgs.SHARE -> {
                val b = m.bodyAs<ShareBody>() ?: return
                // Features: links and text need Files; a file goes to Screenshots when a PC's screenshot claims it.
                if (b.kind != Msgs.SHARE_FILE && !dev.orbit.shared.Features.shareKept(shot = false)) return
                when (b.kind) {
                    Msgs.SHARE_URL -> b.url?.trim()?.takeIf { Msgs.isWebUrl(it) }?.let { url ->
                        // Never opened automatically: the notification names the host; tapping opens a browser.
                        val n = Notifier.builder(ctx, Notifier.CH_RECEIVED)
                            .setContentTitle("Link from $from")
                            .setContentText(Msgs.webHost(url))
                            .setStyle(NotificationCompat.BigTextStyle().bigText("${Msgs.webHost(url)}\n${url.take(500)}"))
                            .setAutoCancel(true)
                            .setContentIntent(Notifier.view(ctx, url.toUri()))
                            .build()
                        Notifier.post(ctx, "share:${m.id}", Notifier.ID_ITEM, n)
                        Inbox.add(ctx, Inbox.Item(m.id, Inbox.LINK, from, Msgs.webHost(url) ?: "Link", url.take(500), url = url, fromId = m.from))
                    }
                    Msgs.SHARE_TEXT -> b.text?.takeIf { it.isNotEmpty() && it.length <= Msgs.MAX_CLIPBOARD }?.let { t ->
                        val secret = Otp.sensitiveClip(t, null)
                        setClipboard(ctx, t, secret)
                        quiet(ctx, "share:${m.id}", "Text from $from", t, channel = Notifier.CH_RECEIVED, secret = secret)
                        Inbox.add(ctx, Inbox.Item(m.id, Inbox.TEXT, from, "Text", t, fromId = m.from))
                    }
                    Msgs.SHARE_FILE -> if (!dev.orbit.app.medialink.PcShotSaver.claim(ctx, m, b, paired) && dev.orbit.shared.Features.shareKept(shot = false)) receiveFile(ctx, m, b, from, paired, direct)
                }
            }
            // PROTOCOL 14/19: SMS and calls of this phone, calls of the other phone.
            // PROTOCOL 19.6: only a PC allowed to read texts, contacts and call log on this phone (per PC). Asked in its
            // name out of another PC's inbox: the answer goes only straight to it, never back through that other PC.
            Msgs.SMS_REQUEST -> if (paired != null && s.telReadable(paired.id)) {
                val answer = Messenger.create(ctx, Msgs.SMS_SYNC, m.from, Sms.sync(ctx, redact = !s.forwardOtp))
                if (dev.orbit.shared.PcGrants.answerStraightOnly(m.from, via?.id, m.isRelayed)) Messenger.sendStraight(ctx, answer)
                else Messenger.send(ctx, answer)
            }
            Msgs.SMS_SEND -> {
                val b = m.bodyAs<SmsSendBody>() ?: return
                if (!s.shareTelephony) Tel.alert(ctx, m.from, "SMS not sent", "Calls & SMS sharing is off on this phone")
                else TelConsent.smsSend(ctx, m, b, from, via?.id)
            }
            Msgs.CALL_ACTION -> {
                val b = m.bodyAs<CallActionBody>() ?: return
                if (s.shareTelephony) TelConsent.callAction(ctx, m, b, from, via?.id)
                else Tel.alert(ctx, m.from, "Call: ${b.action} failed", "Calls & SMS sharing is off on this phone")
            }
            Msgs.CALL -> m.bodyAs<CallBody>()?.let { RemoteCalls.show(ctx, m, it) }
            // PROTOCOL 17/19: contacts + recent calls only for a paired PC that asked.
            Msgs.CONTACTS_REQUEST -> if (paired != null && s.telReadable(paired.id)) {
                PhoneContacts.reply(ctx, m.from, straightOnly = dev.orbit.shared.PcGrants.answerStraightOnly(m.from, via?.id, m.isRelayed))
            }
            // `phone_action` / `phone_action_result` (another phone's control relayed by a PC): dropped, PhoneScope.
            Msgs.ALERT -> {
                val b = m.bodyAs<AlertBody>() ?: return
                val text = b.text.take(2000)
                val note = b.note?.trim()?.takeIf { it.isNotEmpty() }
                val camera = b.camera?.trim()?.takeIf { it.isNotEmpty() && it.length <= 64 && paired != null }
                val appKey = OtherDevicePopups.key(null, b.app).takeIf { b.kind == Msgs.ALERT_APP && it.isNotEmpty() }
                val item = Inbox.Item(m.id, Inbox.ALERT, from, b.title.take(200), text, fromId = m.from, app = appKey, appKey = appKey)
                // PROTOCOL 33: an app-like alert (an AI agent's, a job's) stays in the list in "In Orbit only"
                if (!OtherDevicePopups.alertPopsUp(s.otherNotificationsInOrbit, s.popupApps, b)) {
                    Inbox.add(ctx, item)
                    return
                }
                val n = Notifier.builder(ctx, Notifier.CH_ALERTS)
                    .setContentTitle("$from: ${b.title.take(200)}")
                    .setContentText(text)
                    .setStyle(NotificationCompat.BigTextStyle().bigText(text))
                    .setAutoCancel(true)
                    // An alert about a note (an agent's new checklist) opens that note; one about a Home camera of the
                    // paired PC that sent it (PROTOCOL 54) opens that camera's live view.
                    .setContentIntent(note?.let { Notifier.openNote(ctx, it) } ?: paired?.let { p -> camera?.let { Notifier.openCamera(ctx, p.id, it) } }
                        ?: Notifier.openApp(ctx, b.deviceId))
                    .build()
                // PROTOCOL 66.7: the PC that read this phone's recording says how it ended; it takes the place of the
                // send queue's own notification about that recording
                val meeting = paired?.let { p -> runCatching { dev.orbit.app.meeting.MeetingQueue.get(ctx).toldBy(p.id, b.title, text) }.getOrNull() }
                if (meeting != null) Notifier.post(ctx, meeting, Notifier.ID_MEETING_SEND, n)
                else Notifier.post(ctx, "alert:${m.id}", Notifier.ID_ITEM, n)
                Inbox.add(ctx, item)
                // docs/NOTES.md 6: an agent's message announced by its PC gets "Answer" / "Open" (the agent inbox).
                if (paired != null && note == null && meeting == null) dev.orbit.app.agent.AgentInbox.get(ctx).onAlert(paired.id, from, b.title, text, "alert:${m.id}")
            }
        }
    }

    /**
     * Who sent [m] (PROTOCOL 19.6): the stored name of a paired PC; anything else (another phone, relayed) is named
     * through the paired PC that delivered it ("Pixel 7 via Desk PC"), never by `fromName` alone.
     */
    private fun senderName(ctx: Context, m: Msg, paired: AgentEntry?, via: AgentEntry?): String {
        if (paired != null) return paired.name
        // A phone paired with this one (PHONE-LINK 2): its name as stored at pairing.
        dev.orbit.app.phonelink.PhoneStore.get(ctx).value.phone(m.from)?.let { return if (via != null) "${it.name} via ${via.name}" else it.name }
        val other = m.fromName.ifBlank { "Another device" }.take(64)
        return if (via != null) "$other via ${via.name}" else other
    }

    /**
     * [m] comes from a PC: a paired one, or one a paired PC delivered as itself (not relayed, not a phone this phone
     * knows). Over the phone link ([direct]) it's always a phone.
     */
    private fun fromPc(ctx: Context, m: Msg, paired: AgentEntry?, direct: Boolean): Boolean {
        if (paired != null) return true
        if (direct || m.isRelayed) return false
        if (dev.orbit.app.phonelink.PhoneStore.get(ctx).value.phone(m.from) != null) return false
        return OrbitRepository.get(ctx).state.value.device(m.from)?.agent == true
    }

    /** Mirrored notifications are tagged by sender + original key so `notification_removed` can cancel them. */
    fun mirrorTag(from: String, key: String) = "n:$from|$key"

    /** Lists [b] in the Inbox and, when [post], also as an Android notification. */
    private fun mirror(ctx: Context, m: Msg, b: NotificationBody, from: String, post: Boolean) {
        val text = b.text.take(4000)
        Inbox.add(ctx, Inbox.Item(mirrorTag(m.from, b.key), Inbox.NOTIFICATION, from, b.title.ifBlank { b.app }.take(300), text,
            time = Times.parse(m.time)?.toEpochMilli() ?: System.currentTimeMillis(), fromId = m.from,
            app = b.app.take(100).ifBlank { null }, appKey = OtherDevicePopups.key(b.pkg, b.app).ifBlank { null }))
        if (!post) {
            Notifier.cancel(ctx, mirrorTag(m.from, b.key), Notifier.ID_ITEM) // an update of one posted before the switch
            return
        }
        val title = "$from: " + b.title.ifBlank { b.app }.take(500)
        val n = Notifier.builder(ctx, Notifier.CH_OTHER)
            .setContentTitle(title)
            .setContentText(text)
            .setSubText(b.app.take(100).takeIf { it.isNotBlank() })
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setWhen(Times.parse(m.time)?.toEpochMilli() ?: System.currentTimeMillis())
            .setShowWhen(true)
            .setGroup("from:${m.from}")
            .setAutoCancel(true)
            .setContentIntent(Notifier.openApp(ctx, m.from))
            .build()
        Notifier.post(ctx, mirrorTag(m.from, b.key), Notifier.ID_ITEM, n)
    }

    /**
     * `ring` / `ring_stop`: this phone, or one of its accessories (`target` = "acc:bt:…"). [onRang]: this phone's own
     * ring started (true: a sound plays) or couldn't (false); never called for an accessory or a stop.
     */
    private suspend fun ring(ctx: Context, start: Boolean, target: String?, selfId: String, from: String, onRang: (Boolean) -> Unit = {}) {
        if (target == null || target == selfId) {
            if (start) Ringer.start(ctx, from, onRang) else Ringer.stop(ctx)
            return
        }
        val acc = target.removePrefix("acc:")
        if (start) {
            val name = OrbitRepository.get(ctx).state.value.device(target)?.name
            AccessoryRinger.start(ctx, acc, name)
        } else AccessoryRinger.stop(ctx, acc)
    }

    /** [secret]: Android 13+ marks it sensitive (no clipboard preview, keyboards don't suggest it). True when it's set. */
    private suspend fun setClipboard(ctx: Context, text: String, secret: Boolean = false): Boolean = withContext(Dispatchers.Main) {
        val cm = ctx.getSystemService(ClipboardManager::class.java) ?: return@withContext false
        ClipSync.remember(text) // never echoed back
        ClipSync.markOwnWrite()
        val clip = ClipData.newPlainText("Orbithread", text)
        if (Build.VERSION.SDK_INT >= 33) {
            clip.description.extras = PersistableBundle().apply {
                if (secret) putBoolean(ClipDescription.EXTRA_IS_SENSITIVE, true)
                if (Build.VERSION.SDK_INT >= 34) putBoolean(ClipDescription.EXTRA_IS_REMOTE_DEVICE, true)
            }
        }
        runCatching { cm.setPrimaryClip(clip) }.isSuccess
    }

    /**
     * Received clipboard / text: its content never shows on the lock screen (private, with a redacted public version);
     * a [secret] (a code) isn't previewed at all.
     */
    private fun quiet(ctx: Context, tag: String, title: String, text: String, channel: String = Notifier.CH_CLIPBOARD, secret: Boolean = false) {
        val preview = if (secret) "Copied to the clipboard (hidden: looks like a code)" else text.take(500)
        val public = Notifier.builder(ctx, channel).setContentTitle(title).setContentText("Copied to the clipboard").build()
        val n = Notifier.builder(ctx, channel)
            .setContentTitle(title)
            .setContentText(preview)
            .setStyle(NotificationCompat.BigTextStyle().bigText(preview))
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setPublicVersion(public)
            .setAutoCancel(true)
        if (channel == Notifier.CH_CLIPBOARD) n.setTimeoutAfter(60_000)
        Notifier.post(ctx, tag, Notifier.ID_ITEM, n.build())
    }

    /** True when [id] is new; persists the last [MAX_SEEN] ids so a restart doesn't replay a message. */
    @Synchronized
    private fun markSeen(ctx: Context, id: String): Boolean {
        val prefs = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val set = seen ?: SeenIds(MAX_SEEN, prefs.getString(SEEN, "").orEmpty().split(',')).also { seen = it }
        if (!set.add(id)) return false
        prefs.edit { putString(SEEN, set.ids().joinToString(",")) }
        return true
    }
}
