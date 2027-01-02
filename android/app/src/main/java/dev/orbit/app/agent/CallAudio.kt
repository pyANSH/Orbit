// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.content.Context
import android.media.AudioAttributes
import android.media.AudioDeviceInfo
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.media.MediaPlayer
import android.os.Build
import android.os.PowerManager
import android.speech.tts.TextToSpeech
import android.speech.tts.UtteranceProgressListener
import dev.orbit.shared.AgentCallVoice
import dev.orbit.shared.AgentCallVoice.Route
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.delay
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withTimeoutOrNull
import java.io.File
import java.util.Locale
import java.util.UUID
import kotlin.coroutines.resume

/**
 * The phone's sound as a call has it, for an agent's call read aloud ([AgentCallReader]) and for a live call
 * ([LiveTalk]): the call sound mode, the sound focus, and the way to the earpiece, a headset or the speaker. [open]
 * takes them, [close] puts everything back as it was. Main thread only.
 *
 * @param nearMs the longest the screen may stay dark at the ear.
 * @param onFocus the focus changed (`AudioManager.AUDIOFOCUS_*`); called on the main thread.
 */
class CallAudio(private val app: Context, private val nearMs: Long, private val onFocus: (Int) -> Unit) {
    val manager: AudioManager? = app.getSystemService(AudioManager::class.java)
    private var focus: AudioFocusRequest? = null
    private var savedMode: Int? = null
    private var near: PowerManager.WakeLock? = null

    var route: Route? = null
        private set
    val isOpen: Boolean get() = savedMode != null

    /** Takes the sound; false = another call has it. The way out is chosen with [applyRoute] next. */
    fun open(): Boolean {
        val am = manager ?: return false
        if (isOpen) return true
        if (am.mode != AudioManager.MODE_NORMAL || !takeFocus(am)) return false
        savedMode = am.mode
        am.mode = AudioManager.MODE_IN_COMMUNICATION
        return true
    }

    private fun takeFocus(am: AudioManager): Boolean {
        val f = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT).setAudioAttributes(ATTRS)
            .setOnAudioFocusChangeListener { onFocus(it) }.build()
        if (am.requestAudioFocus(f) != AudioManager.AUDIOFOCUS_REQUEST_GRANTED) return false
        focus = f
        return true
    }

    private fun outputs(am: AudioManager): List<AudioDeviceInfo> =
        if (Build.VERSION.SDK_INT >= 31) am.availableCommunicationDevices else am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).toList()

    private fun headset(am: AudioManager) = outputs(am).firstOrNull { it.type in HEADSETS }
    private fun builtIn(am: AudioManager, type: Int) = outputs(am).firstOrNull { it.type == type }

    /** Sends the sound to the speaker, the headset or the earpiece; null = none of them may be used. */
    fun applyRoute(speaker: Boolean): Route? {
        val am = manager ?: return null
        val set = headset(am)
        val ear = builtIn(am, AudioDeviceInfo.TYPE_BUILTIN_EARPIECE)
        val r = AgentCallVoice.route(speaker, set != null, ear != null)
        route = r
        if (r != null) runCatching {
            if (Build.VERSION.SDK_INT >= 31) {
                when (r) {
                    Route.Speaker -> builtIn(am, AudioDeviceInfo.TYPE_BUILTIN_SPEAKER)
                    Route.Headset -> set
                    Route.Earpiece -> ear
                }?.let { am.setCommunicationDevice(it) }
            } else @Suppress("DEPRECATION") {
                val sco = r == Route.Headset && set?.type == AudioDeviceInfo.TYPE_BLUETOOTH_SCO
                am.isSpeakerphoneOn = r == Route.Speaker
                if (sco) am.startBluetoothSco() else if (am.isBluetoothScoOn) am.stopBluetoothSco()
                am.isBluetoothScoOn = sco
            }
        }
        holdNear(r == Route.Earpiece)
        return r
    }

    /** Holds the sound to the built-in speaker or earpiece that was chosen, whatever else Android would pick. */
    fun pin(p: MediaPlayer) {
        val am = manager ?: return
        if (Build.VERSION.SDK_INT < 28) return
        val type = when (route) {
            Route.Earpiece -> AudioDeviceInfo.TYPE_BUILTIN_EARPIECE
            Route.Speaker -> AudioDeviceInfo.TYPE_BUILTIN_SPEAKER
            else -> null
        }
        runCatching { p.preferredDevice = type?.let { t -> am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).firstOrNull { it.type == t } } }
    }

    /** A Bluetooth headset's call link takes a moment; without it in time the sound is on the earpiece. */
    suspend fun awaitHeadset() {
        val am = manager ?: return
        if (Build.VERSION.SDK_INT >= 31) {
            withTimeoutOrNull(3000) { while (am.communicationDevice?.type !in HEADSETS) delay(100) }
        } else if (headset(am)?.type == AudioDeviceInfo.TYPE_BLUETOOTH_SCO) delay(1500)
    }

    /** The screen goes dark at the ear while the sound is on the earpiece, as in a phone call: a cheek can't tap an answer. */
    private fun holdNear(on: Boolean) {
        if (!on) { near?.let { if (it.isHeld) it.release(PowerManager.RELEASE_FLAG_WAIT_FOR_NO_PROXIMITY) }; near = null; return }
        if (near != null) return
        val pm = app.getSystemService(PowerManager::class.java) ?: return
        if (!pm.isWakeLockLevelSupported(PowerManager.PROXIMITY_SCREEN_OFF_WAKE_LOCK)) return
        near = pm.newWakeLock(PowerManager.PROXIMITY_SCREEN_OFF_WAKE_LOCK, "orbit:agent-call-near").apply { runCatching { acquire(nearMs) } }
    }

    /** Everything as it was: the sound's mode and device, other apps' sound, the screen. */
    fun close() {
        val am = manager ?: return
        holdNear(false)
        savedMode?.let { mode ->
            runCatching {
                if (Build.VERSION.SDK_INT >= 31) am.clearCommunicationDevice()
                else @Suppress("DEPRECATION") {
                    if (am.isBluetoothScoOn) { am.isBluetoothScoOn = false; am.stopBluetoothSco() }
                    am.isSpeakerphoneOn = false
                }
            }
            runCatching { am.mode = mode }
        }
        savedMode = null
        focus?.let { am.abandonAudioFocusRequest(it) }
        focus = null
    }

    companion object {
        val ATTRS: AudioAttributes = AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION)
            .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build()
        private val HEADSETS = setOf(AudioDeviceInfo.TYPE_BLUETOOTH_SCO, AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES,
            AudioDeviceInfo.TYPE_USB_HEADSET, 26 /* TYPE_BLE_HEADSET, API 31 */, 23 /* TYPE_HEARING_AID, API 28 */)
    }
}

/**
 * Android's own text-to-speech with a voice that works offline. The speech is made into a file in the app's cache
 * ([folder]) and played by Orbit itself, so it is Orbit's sound that Android routes to the earpiece (the text-to-speech
 * app's own playback could come out of the speaker); each file is deleted once it was played. Main thread only.
 */
class CallVoice(private val app: Context, folder: String) {
    private var tts: TextToSpeech? = null
    private var player: MediaPlayer? = null
    private val dir = File(app.cacheDir, folder)

    /** Picks the voice for [text]; null = ready to [make], else why it can't be read. */
    suspend fun prepare(text: String): String? {
        val engine = engine() ?: return AgentCallVoice.NO_VOICE
        val voices = runCatching { engine.voices }.getOrNull().orEmpty().filterNotNull()
        val phone = Locale.getDefault()
        val choice = AgentCallVoice.choose(voices.map {
            AgentCallVoice.Voice(it.name, it.locale.language, it.locale.country, it.quality, it.isNetworkConnectionRequired,
                TextToSpeech.Engine.KEY_FEATURE_NOT_INSTALLED !in it.features.orEmpty())
        }, text, phone.language, phone.country)
        return when (choice) {
            AgentCallVoice.Choice.OnlineOnly -> AgentCallVoice.ONLINE_ONLY
            AgentCallVoice.Choice.None -> AgentCallVoice.NO_VOICE
            is AgentCallVoice.Choice.Use ->
                if (engine.setVoice(voices.first { it.name == choice.voice.name }) != TextToSpeech.SUCCESS) AgentCallVoice.FAILED else null
        }
    }

    private suspend fun engine(): TextToSpeech? {
        tts?.let { return it }
        val ready = CompletableDeferred<Boolean>()
        val t = TextToSpeech(app) { ready.complete(it == TextToSpeech.SUCCESS) }
        tts = t // kept from the start, so shutdown() ends it even when it is still starting
        if (withTimeoutOrNull(8000) { ready.await() } == true) return t
        runCatching { t.shutdown() }
        tts = null
        return null
    }

    /** [text] as a sound file; null when the text-to-speech couldn't. */
    suspend fun make(text: String): File? {
        val engine = tts ?: return null
        dir.mkdirs()
        val id = UUID.randomUUID().toString()
        val file = File(dir, "$id.wav")
        val done = CompletableDeferred<Boolean>()
        engine.setOnUtteranceProgressListener(object : UtteranceProgressListener() {
            override fun onStart(utteranceId: String?) {}
            override fun onDone(utteranceId: String?) { if (utteranceId == id) done.complete(true) }
            @Deprecated("Deprecated in Java") override fun onError(utteranceId: String?) { if (utteranceId == id) done.complete(false) }
            override fun onError(utteranceId: String?, errorCode: Int) { if (utteranceId == id) done.complete(false) }
            override fun onStop(utteranceId: String?, interrupted: Boolean) { if (utteranceId == id) done.complete(false) }
        })
        if (engine.synthesizeToFile(text, null, file, id) != TextToSpeech.SUCCESS) return null
        return if (withTimeoutOrNull(20_000) { done.await() } == true && file.length() > 0) file else null
    }

    /** Plays [file] to its end (false = it couldn't); [onStart] gets its length in ms as it starts. */
    suspend fun play(file: File, audio: CallAudio, onStart: (Long) -> Unit = {}): Boolean {
        val p = MediaPlayer()
        try {
            return suspendCancellableCoroutine { c ->
                p.setOnCompletionListener { if (c.isActive) c.resume(true) }
                p.setOnErrorListener { _, _, _ -> if (c.isActive) c.resume(false); true }
                val ok = runCatching {
                    p.setAudioAttributes(CallAudio.ATTRS)
                    p.setDataSource(file.path)
                    audio.pin(p)
                    p.prepare()
                    player = p
                    p.start()
                    onStart(p.duration.toLong().coerceAtLeast(0))
                }.isSuccess
                if (!ok && c.isActive) c.resume(false)
            }
        } finally {
            player = null
            runCatching { p.stop() }
            p.release()
        }
    }

    /** What plays now follows the sound's new way. */
    fun repin(audio: CallAudio) { player?.let { audio.pin(it) } }

    /** What is being made is dropped. */
    fun stopMaking() { runCatching { tts?.stop() } }

    /** Deletes every sound file. */
    fun clean() { runCatching { dir.deleteRecursively() } }

    fun shutdown() {
        tts?.let { runCatching { it.shutdown() } }
        tts = null
        clean()
    }
}
