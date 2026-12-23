// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.medialink

import android.Manifest
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ProcessLifecycleOwner
import dev.orbit.app.R
import dev.orbit.app.data.AgentEntry
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.notify.Notifier
import dev.orbit.app.sync.granted
import dev.orbit.app.tel.TelConsent
import dev.orbit.shared.MediaLinkBody
import dev.orbit.shared.MediaLinks
import dev.orbit.shared.Msg
import dev.orbit.shared.bodyAs
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * Phone ↔ PC media on the phone (PROTOCOL 29.5): which links run ([running]), starting them from this phone (the PC
 * card: the user tapped it, no extra confirmation) or for a paired PC's Msg `media_link` (listen at once; mic / camera
 * after a full-screen confirm unless "Always allow <PC>" and Orbit is in front; speakers after the system's
 * screen-capture consent), and stopping them (the notification's Stop, the PC's `stop`, unpair). Each link is its own
 * foreground service ([LinkService]); only paired PCs are ever talked to.
 */
object PcMedia {
    /** One running link. [status]: what the notification says now. */
    data class Running(
        val kind: String, val pcId: String, val pcName: String, val low: Boolean = false,
        val status: String = "Connecting…", val on: Boolean = false, val facing: String? = null, val torch: Boolean = false,
        /** Echo guard (EchoGuard): listen = the PC's speakers are muted, speakers = this phone is; null = not known yet. */
        val muted: Boolean? = null,
        /** Camera: started as the PC's webcam (29.8). The PC may turn a running camera into it without a word. */
        val webcam: Boolean = false,
    )

    private val _running = MutableStateFlow<Map<String, Running>>(emptyMap())
    /** kind → running link (at most one per kind). */
    val running: StateFlow<Map<String, Running>> = _running.asStateFlow()

    internal val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    internal fun publish(r: Running) = _running.update { it + (r.kind to r) }
    internal fun clear(kind: String, pcId: String) = _running.update { m -> if (m[kind]?.pcId == pcId) m - kind else m }

    fun serviceClass(kind: String): Class<out LinkService> = when (kind) {
        MediaLinks.MIC -> MicLinkService::class.java
        MediaLinks.LISTEN -> ListenLinkService::class.java
        MediaLinks.SPEAKERS -> SpeakersLinkService::class.java
        else -> CameraLinkService::class.java
    }

    /** The runtime permission a kind needs (asked when first needed). */
    fun permissionFor(kind: String): String? = when (kind) {
        MediaLinks.MIC, MediaLinks.SPEAKERS -> Manifest.permission.RECORD_AUDIO
        MediaLinks.CAMERA -> Manifest.permission.CAMERA
        else -> null
    }

    fun hasPermission(ctx: Context, kind: String): Boolean = permissionFor(kind)?.let { granted(ctx, it) } ?: true

    /** Speakers need AudioPlaybackCapture (Android 10+). */
    val speakersSupported: Boolean get() = Build.VERSION.SDK_INT >= 29

    /**
     * Starts [kind] to paired PC [pcId] (the mic and camera only from the foreground: an activity of ours is in
     * front). [webcam]: the camera as the PC's webcam (29.8), without a [ticket] when this phone starts it. False when
     * Android refused the start.
     */
    fun start(
        ctx: Context, pcId: String, pcName: String, kind: String, ticket: String? = null, low: Boolean = false, facing: String? = null,
        webcam: Boolean = false,
    ): Boolean =
        // Features: Phone mic and camera off (and Turn Orbit off) start nothing.
        if (!allowed(kind)) false else startIntent(ctx, kind, pcId, pcName, ticket, low, facing, webcam).let { i ->
            runCatching { ContextCompat.startForegroundService(ctx, i) }.isSuccess
        }

    /** "Play on <PC> speakers" after the screen-capture consent ([resultCode] / [data] of that activity result). */
    fun startSpeakers(ctx: Context, pcId: String, pcName: String, ticket: String?, resultCode: Int, data: Intent): Boolean {
        if (!allowed(MediaLinks.SPEAKERS)) return false
        val i = startIntent(ctx, MediaLinks.SPEAKERS, pcId, pcName, ticket, false, null)
            .putExtra(LinkService.EXTRA_PROJ_CODE, resultCode).putExtra(LinkService.EXTRA_PROJ_DATA, data)
        return runCatching { ContextCompat.startForegroundService(ctx, i) }.isSuccess
    }

    /** Turn Orbit off and Features (Phone mic and camera, Media) gate every start of a link here, before its service starts. */
    fun allowed(kind: String): Boolean = !dev.orbit.shared.OrbitOff.off && dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.ofMediaLink(kind))

    internal fun startIntent(
        ctx: Context, kind: String, pcId: String, pcName: String, ticket: String?, low: Boolean, facing: String?, webcam: Boolean = false,
    ): Intent =
        Intent(ctx, serviceClass(kind)).setAction(LinkService.ACTION_START)
            .putExtra(LinkService.EXTRA_PC, pcId).putExtra(LinkService.EXTRA_PC_NAME, pcName)
            .putExtra(LinkService.EXTRA_TICKET, ticket).putExtra(LinkService.EXTRA_LOW, low).putExtra(LinkService.EXTRA_FACING, facing)
            .putExtra(LinkService.EXTRA_WEBCAM, webcam)

    /** "Play on this phone" (player, widget): [pcId]'s audio here — through the earphones when they are connected — or, when it already plays here, back on the PC. True = started. */
    fun toggleListen(ctx: Context, pcId: String, pcName: String): Boolean {
        val cur = running.value[MediaLinks.LISTEN]
        if (cur != null) stop(MediaLinks.LISTEN)
        if (cur?.pcId == pcId) return false
        return start(ctx, pcId, pcName, MediaLinks.LISTEN)
    }

    /** The widget's "Play on this phone" (a foreground-service start from a widget tap is allowed). */
    fun toggleListenIntent(ctx: Context, pcId: String, pcName: String): Intent =
        startIntent(ctx, MediaLinks.LISTEN, pcId, pcName, null, false, null).setAction(LinkService.ACTION_TOGGLE)

    /** A PC whose audio can play here (Windows: loopback; macOS has none). */
    fun canListen(d: dev.orbit.shared.Device): Boolean = d.agent && d.os != "darwin" && d.os != "macos"

    /** The phone's own Stop of [kind]: ends it here and tells the PC (`DELETE /api/phone/link/{kind}`). */
    fun stop(kind: String) { LinkService.live[kind]?.stopLink(tellPc = true) }

    /** Mutes / unmutes the other end of a running [kind] link (listen: the PC, speakers: this phone). */
    fun setMute(kind: String, on: Boolean) { LinkService.live[kind]?.setMute(on, byUser = true) }

    /** The running camera link goes on with the [to] camera ([MediaLinks.FRONT] / [MediaLinks.BACK]). */
    fun switchCamera(to: String) { (LinkService.live[MediaLinks.CAMERA] as? CameraLinkService)?.switchCamera(to) }

    /** Unpair: every link to [pcId] stops at once. */
    fun stopAllFor(ctx: Context, pcId: String) {
        LinkService.live.values.filter { it.pcId == pcId }.forEach { it.stopLink(tellPc = true) }
        Notifier.cancel(ctx, "listen-offer:$pcId", Notifier.ID_ITEM)
    }

    /** Msg `media_link` (29.4) from paired PC [pc] (the caller checked `from`). */
    suspend fun onMessage(ctx: Context, m: Msg, pc: AgentEntry) {
        val b = m.bodyAs<MediaLinkBody>()?.takeIf { MediaLinks.valid(it) } ?: return
        if (b.op == MediaLinks.START && !allowed(b.kind)) return // Features: dropped unread, like a message while off
        val cur = LinkService.live[b.kind]?.takeIf { it.pcId == pc.id }
        when (b.op) {
            MediaLinks.STOP -> {
                cur?.stopLink(tellPc = false)
                if (b.kind == MediaLinks.LISTEN) Notifier.cancel(ctx, "listen-offer:${pc.id}", Notifier.ID_ITEM)
            }
            MediaLinks.SWITCH -> (cur as? CameraLinkService)?.switchCamera(b.facing)
            MediaLinks.TORCH -> (cur as? CameraLinkService)?.let { it.setTorch(b.on ?: !it.torchOn) }
            MediaLinks.START -> startFromPc(ctx, m, b, pc)
        }
    }

    private suspend fun startFromPc(ctx: Context, m: Msg, b: MediaLinkBody, pc: AgentEntry) {
        val low = b.low == true
        if (b.kind == MediaLinks.SPEAKERS && !speakersSupported) return refuse(ctx, pc.id, pc.name, b.kind, "Needs Android 10 or newer")
        val s = OrbitRepository.get(ctx).settings.snapshot()
        val always = MediaLinks.allowKey(pc.id, b.kind) in s.mediaAllow
        val front = withContext(Dispatchers.Main) { ProcessLifecycleOwner.get().lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED) }
        var policy = MediaLinks.startPolicy(b.kind, always, front)
        // The confirm screen asks for a missing permission.
        if (policy == MediaLinks.Start.NOW && !hasPermission(ctx, b.kind)) policy = MediaLinks.Start.CONFIRM
        when (policy) {
            MediaLinks.Start.NOW -> if (!start(ctx, pc.id, pc.name, b.kind, b.ticket, low, b.facing, b.webcam == true)) {
                if (b.kind == MediaLinks.LISTEN) offerListen(ctx, pc, b) else confirm(ctx, m, b, pc)
            }
            MediaLinks.Start.CONFIRM, MediaLinks.Start.PROJECTION -> confirm(ctx, m, b, pc)
        }
    }

    /** Full-screen confirm (the telephony consent's notification, 19.6) → [MediaConsentActivity]. */
    private fun confirm(ctx: Context, m: Msg, b: MediaLinkBody, pc: AgentEntry) {
        val text = when (b.kind) {
            MediaLinks.MIC -> "${pc.name} wants to use your microphone"
            MediaLinks.CAMERA -> "${pc.name} wants to use your camera" + if (b.webcam == true) " as its webcam" else ""
            else -> "${pc.name} wants to play this phone's audio on its speakers"
        }
        val i = Intent(ctx, MediaConsentActivity::class.java)
            .putExtra(MediaConsentActivity.EXTRA_KIND, b.kind).putExtra(MediaConsentActivity.EXTRA_PC, pc.id)
            .putExtra(MediaConsentActivity.EXTRA_PC_NAME, pc.name).putExtra(MediaConsentActivity.EXTRA_TICKET, b.ticket)
            .putExtra(MediaConsentActivity.EXTRA_LOW, b.low == true).putExtra(MediaConsentActivity.EXTRA_FACING, b.facing)
            .putExtra(MediaConsentActivity.EXTRA_WEBCAM, b.webcam == true)
        TelConsent.ask(ctx, i, m.id, text, noHistory = false)
    }

    /** Android refused a background start of the listening service: "<PC> wants to play its audio here · Listen". */
    private fun offerListen(ctx: Context, pc: AgentEntry, b: MediaLinkBody) {
        val start = startIntent(ctx, MediaLinks.LISTEN, pc.id, pc.name, b.ticket, b.low == true, null)
        val pi = PendingIntent.getForegroundService(ctx, "listen:${pc.id}".hashCode(), start,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val n = Notifier.builder(ctx, Notifier.CH_CONFIRM)
            .setContentTitle("${pc.name} wants to play its audio here")
            .setContentText("Tap Listen to hear it on this phone")
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setAutoCancel(true)
            .setTimeoutAfter(2 * 60_000L)
            .setContentIntent(pi)
            .addAction(R.drawable.ic_volume_up, "Listen", pi)
            .build()
        Notifier.post(ctx, "listen-offer:${pc.id}", Notifier.ID_ITEM, n)
    }

    /**
     * The phone refuses (or can't run) [kind] for [pcId]: it says so in a notification and tells the PC with
     * `DELETE /api/phone/link/{kind}`, so the PC shows it.
     */
    fun refuse(ctx: Context, pcId: String, pcName: String, kind: String, why: String, webcam: Boolean = false) {
        val app = ctx.applicationContext
        notifyFailure(app, pcId, kind, "${title(kind, webcam)} · $pcName", why)
        scope.launch { runCatching { OrbitRepository.get(app).callAgentById(pcId, TIMEOUT) { phoneLinkStop(kind) } } }
    }

    internal fun notifyFailure(ctx: Context, pcId: String, kind: String, title: String, text: String) {
        val n = Notifier.builder(ctx, Notifier.CH_ALERTS)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setAutoCancel(true)
            .setTimeoutAfter(10 * 60_000L)
            .setContentIntent(Notifier.openApp(ctx, pcId))
            .build()
        Notifier.post(ctx, "link-failed:$kind", Notifier.ID_ITEM, n)
    }

    fun title(kind: String, webcam: Boolean = false): String = when (kind) {
        MediaLinks.MIC -> "PC microphone"
        MediaLinks.LISTEN -> "Listening"
        MediaLinks.SPEAKERS -> "Play on PC speakers"
        else -> if (webcam) "PC webcam" else "Camera"
    }

    internal const val TIMEOUT = 5000
}
