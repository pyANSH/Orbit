// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.share

import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.os.Build
import android.os.SystemClock
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.ProcessLifecycleOwner
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.msg.Messenger
import dev.orbit.shared.ApiResult
import dev.orbit.shared.ClipboardBody
import dev.orbit.shared.Msgs
import dev.orbit.shared.sha256Hex
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Clipboard sync, phone side (PROTOCOL 15). Outgoing: a process-wide primary-clip listener sends changes only while an
 * Orbit window is in the foreground (debounced 300 ms; "Clipboard sync" setting) — Android denies the read anywhere
 * else, and Orbit 3 doesn't work around that. In the background the clipboard is sent only when the user asks (share
 * sheet, Quick Settings tile, the notification button). Echo suppression: a clip whose hash equals the last one
 * received or sent is never sent; clips Orbit itself just wrote are ignored. Images (PROTOCOL 41): never sent
 * automatically; the manual paths send one when the clip holds an image and no text ([ClipImageSync]).
 */
object ClipSync {
    private const val DEBOUNCE_MS = 300L
    private const val OWN_WRITE_MS = 2_000L

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    @Volatile private var lastHash: String? = null
    @Volatile private var ownWriteAt = 0L
    @Volatile private var foreground = false
    private var pending: Job? = null
    private var registered = false

    /** A clip received from (or sent to) the other devices: never sent back. */
    fun remember(text: String) { lastHash = sha256Hex(text) }

    /** An image clip's "px:" key (PROTOCOL 41), received or sent. */
    fun rememberHash(hash: String) { lastHash = hash }

    /** [hash] is the last clip received or sent. */
    fun isLast(hash: String) = lastHash == hash

    /** Call right before Orbit writes the clipboard itself. */
    fun markOwnWrite() { ownWriteAt = SystemClock.elapsedRealtime() }

    private fun ownWriteRecent() = SystemClock.elapsedRealtime() - ownWriteAt < OWN_WRITE_MS

    /** Main thread, once per process (OrbitApp). */
    fun register(context: Context) {
        if (registered) return
        registered = true
        val app = context.applicationContext
        ProcessLifecycleOwner.get().lifecycle.addObserver(LifecycleEventObserver { _, e ->
            if (e == Lifecycle.Event.ON_START) foreground = true
            if (e == Lifecycle.Event.ON_STOP) foreground = false
        })
        val cm = app.getSystemService(ClipboardManager::class.java) ?: return
        cm.addPrimaryClipChangedListener {
            if (ownWriteRecent() || dev.orbit.shared.OrbitOff.off) return@addPrimaryClipChangedListener
            // Android 10+: readable only while Orbit has focus; in the background the read is denied (and logged).
            if (Build.VERSION.SDK_INT >= 29 && !foreground) return@addPrimaryClipChangedListener
            val text = textOf(app, runCatching { cm.primaryClip }.getOrNull()) ?: return@addPrimaryClipChangedListener
            pending?.cancel()
            pending = scope.launch {
                delay(DEBOUNCE_MS)
                sendAuto(app, text)
            }
        }
    }

    /** Plain text of [clip]; null when empty or marked sensitive (passwords). */
    @SuppressLint("InlinedApi") // the extra is just a string key; older Androids never set it
    fun textOf(context: Context, clip: ClipData?): String? {
        if (clip == null || clip.itemCount == 0) return null
        if (clip.description?.extras?.getBoolean(ClipDescription.EXTRA_IS_SENSITIVE, false) == true) return null
        if (ClipImageSync.imageUri(clip) != null) return null // an image: its content:// URI isn't text to sync
        return runCatching { clip.getItemAt(0).coerceToText(context)?.toString() }.getOrNull()?.takeIf { it.isNotBlank() }
    }

    /** Sends [text] as an automatic `clipboard` Msg to every device unless sync is off or it is an echo. */
    suspend fun sendAuto(context: Context, text: String) {
        if (!OrbitSettings.get(context).snapshot().clipboardSync) return
        val clipped = Msgs.clip(text)
        val hash = sha256Hex(clipped)
        val before = lastHash
        if (hash == before) return
        lastHash = hash
        val r = Messenger.send(context, Messenger.create(context, Msgs.CLIPBOARD, Msgs.ALL, ClipboardBody(clipped, auto = true, hash = hash)))
        if (r is ApiResult.Err && lastHash == hash) lastHash = before
    }

    /**
     * "Send clipboard" pressed by the user (Quick button, tile, notification): the current clip to every device,
     * with a visible result. Reading needs a focused Orbit window, so callers read [ClipData] themselves.
     */
    @SuppressLint("InlinedApi") // the extra is just a string key; older Androids never set it
    suspend fun sendManual(context: Context, clip: ClipData?): dev.orbit.app.data.ActionOutcome {
        if (dev.orbit.shared.OrbitOff.off) return dev.orbit.app.data.ActionOutcome(false, dev.orbit.shared.OrbitOff.MESSAGE)
        // PROTOCOL 41: an image (and no text) goes as an image clip. Never one a password manager marked sensitive.
        val image = ClipImageSync.imageUri(clip)
        if (image != null && clip?.description?.extras?.getBoolean(ClipDescription.EXTRA_IS_SENSITIVE, false) != true) {
            return ClipImageSync.send(context, image, okText = "Image sent")
        }
        val text = clip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(context)?.toString().orEmpty()
        if (text.isBlank()) return dev.orbit.app.data.ActionOutcome(false, "Clipboard is empty")
        val clipped = Msgs.clip(text)
        remember(clipped)
        // A clip the copying app marked sensitive (a password) goes out flagged: receivers keep it out of history and previews.
        val secret = clip?.description?.extras?.getBoolean(ClipDescription.EXTRA_IS_SENSITIVE, false) == true
        return Messenger.send(context, Msgs.CLIPBOARD, Msgs.ALL, ClipboardBody(clipped, hash = sha256Hex(clipped), sensitive = true.takeIf { secret }), "Clipboard sent")
    }

    // v3 transparency: the "automatic in background" reader (READ_LOGS granted over adb + a transparent window that
    // popped up to read the clipboard) is removed. These stay only so older settings screens compile.
    @Deprecated("Background clipboard reading was removed in Orbithread 3")
    @Suppress("UNUSED_PARAMETER")
    fun canReadLogs(context: Context) = false

    @Deprecated("Background clipboard reading was removed in Orbithread 3")
    @Suppress("UNUSED_PARAMETER")
    fun canOverlay(context: Context) = false

    @Deprecated("Background clipboard reading was removed in Orbithread 3")
    @Suppress("UNUSED_PARAMETER")
    fun adbCommand(pkg: String) = ""
}
