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
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withTimeoutOrNull
import java.io.File
import java.util.Locale
import java.util.UUID
import kotlin.coroutines.resume

/**
 * Reads an agent's call aloud once it is answered (docs/PROTOCOL.md 40.1, [AgentCallVoice]): Android's own
 * text-to-speech with a voice that works offline, on the earpiece or a connected headset like a phone call, or the
 * speaker when asked. The speech is made into a file in the app's cache and played by Orbit itself, so it is Orbit's
 * sound that Android routes to the earpiece (the text-to-speech app's own playback could come out of the speaker);
 * each file is deleted once it was played. Main thread only.
 */
class AgentCallReader(private val app: Context) {
    data class State(val reading: Boolean = false, val problem: String? = null, val speaker: Boolean = false, val route: Route? = null)

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val audio = app.getSystemService(AudioManager::class.java)
    private val _state = MutableStateFlow(State())
    val state: StateFlow<State> = _state

    private var job: Job? = null
    private var tts: TextToSpeech? = null
    private var player: MediaPlayer? = null
    private var focus: AudioFocusRequest? = null
    private var savedMode: Int? = null
    private var near: PowerManager.WakeLock? = null
    private val dir = File(app.cacheDir, "agent-call-voice")
    private val attrs = AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION).setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build()

    /** Reads [pieces] from the start; [text] (the question itself) decides the language. */
    fun read(pieces: List<String>, text: String) {
        if (pieces.isEmpty() || _state.value.reading) return
        _state.update { it.copy(reading = true, problem = null) }
        job = scope.launch {
            var why: String? = null
            try {
                why = run(pieces, text)
            } catch (e: CancellationException) {
                why = null // stopped
                throw e
            } catch (e: Exception) {
                why = AgentCallVoice.FAILED
            } finally {
                release()
                _state.update { it.copy(reading = false, problem = why) }
            }
        }
    }

    fun stop() { job?.cancel() }

    fun close() {
        stop()
        scope.cancel()
        tts?.let { runCatching { it.shutdown() } }
        tts = null
        runCatching { dir.deleteRecursively() }
    }

    /** The speaker on or off, also while it reads. */
    fun setSpeaker(on: Boolean) {
        _state.update { it.copy(speaker = on, problem = if (on && it.problem == AgentCallVoice.NO_EARPIECE) null else it.problem) }
        if (savedMode != null) {
            if (applyRoute() == null) stop() else player?.let { pin(it) }
        }
    }

    /** Null = read to the end, else why not. */
    private suspend fun run(pieces: List<String>, text: String): String? {
        val am = audio ?: return AgentCallVoice.FAILED
        if (am.mode != AudioManager.MODE_NORMAL) return AgentCallVoice.IN_CALL
        val engine = engine() ?: return AgentCallVoice.NO_VOICE
        val voices = runCatching { engine.voices }.getOrNull().orEmpty().filterNotNull()
        val phone = Locale.getDefault()
        val choice = AgentCallVoice.choose(voices.map {
            AgentCallVoice.Voice(it.name, it.locale.language, it.locale.country, it.quality, it.isNetworkConnectionRequired,
                TextToSpeech.Engine.KEY_FEATURE_NOT_INSTALLED !in it.features.orEmpty())
        }, text, phone.language, phone.country)
        when (choice) {
            AgentCallVoice.Choice.OnlineOnly -> return AgentCallVoice.ONLINE_ONLY
            AgentCallVoice.Choice.None -> return AgentCallVoice.NO_VOICE
            is AgentCallVoice.Choice.Use ->
                if (engine.setVoice(voices.first { it.name == choice.voice.name }) != TextToSpeech.SUCCESS) return AgentCallVoice.FAILED
        }
        if (!takeFocus(am)) return AgentCallVoice.IN_CALL
        savedMode = am.mode
        am.mode = AudioManager.MODE_IN_COMMUNICATION
        if (applyRoute() == null) return AgentCallVoice.NO_EARPIECE
        if (_state.value.route == Route.Headset) awaitHeadset(am)
        runCatching { dir.deleteRecursively() }
        dir.mkdirs()
        // The next piece is made while this one plays, so there is no gap between them.
        var next = scope.async { make(engine, pieces[0]) }
        try {
            for (i in pieces.indices) {
                val file = next.await() ?: return AgentCallVoice.FAILED
                if (i + 1 < pieces.size) next = scope.async { make(engine, pieces[i + 1]) }
                val ok = play(file)
                file.delete()
                if (!ok) return AgentCallVoice.FAILED
            }
        } finally {
            next.cancel()
            runCatching { engine.stop() }
        }
        return null
    }

    private suspend fun engine(): TextToSpeech? {
        tts?.let { return it }
        val ready = CompletableDeferred<Boolean>()
        val t = TextToSpeech(app) { ready.complete(it == TextToSpeech.SUCCESS) }
        tts = t // kept from the start, so close() ends it even when it is still starting
        if (withTimeoutOrNull(8000) { ready.await() } == true) return t
        runCatching { t.shutdown() }
        tts = null
        return null
    }

    /** [text] as a sound file; null when the text-to-speech couldn't. */
    private suspend fun make(engine: TextToSpeech, text: String): File? {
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

    private suspend fun play(file: File): Boolean {
        val p = MediaPlayer()
        try {
            return suspendCancellableCoroutine { c ->
                p.setOnCompletionListener { if (c.isActive) c.resume(true) }
                p.setOnErrorListener { _, _, _ -> if (c.isActive) c.resume(false); true }
                val ok = runCatching {
                    p.setAudioAttributes(attrs)
                    p.setDataSource(file.path)
                    pin(p)
                    p.prepare()
                    player = p
                    p.start()
                }.isSuccess
                if (!ok && c.isActive) c.resume(false)
            }
        } finally {
            player = null
            runCatching { p.stop() }
            p.release()
        }
    }

    // ---- where it sounds ----

    private fun outputs(am: AudioManager): List<AudioDeviceInfo> =
        if (Build.VERSION.SDK_INT >= 31) am.availableCommunicationDevices else am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).toList()

    private fun headset(am: AudioManager) = outputs(am).firstOrNull { it.type in HEADSETS }
    private fun builtIn(am: AudioManager, type: Int) = outputs(am).firstOrNull { it.type == type }

    /** Sends the sound to the speaker, the headset or the earpiece; null = none of them may be used. */
    private fun applyRoute(): Route? {
        val am = audio ?: return null
        val set = headset(am)
        val ear = builtIn(am, AudioDeviceInfo.TYPE_BUILTIN_EARPIECE)
        val r = AgentCallVoice.route(_state.value.speaker, set != null, ear != null)
        _state.update { it.copy(route = r) }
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
    private fun pin(p: MediaPlayer) {
        val am = audio ?: return
        if (Build.VERSION.SDK_INT < 28) return
        val type = when (_state.value.route) {
            Route.Earpiece -> AudioDeviceInfo.TYPE_BUILTIN_EARPIECE
            Route.Speaker -> AudioDeviceInfo.TYPE_BUILTIN_SPEAKER
            else -> null
        }
        runCatching { p.preferredDevice = type?.let { t -> am.getDevices(AudioManager.GET_DEVICES_OUTPUTS).firstOrNull { it.type == t } } }
    }

    /** A Bluetooth headset's call link takes a moment; without it in time the sound is on the earpiece. */
    private suspend fun awaitHeadset(am: AudioManager) {
        if (Build.VERSION.SDK_INT >= 31) {
            withTimeoutOrNull(3000) { while (am.communicationDevice?.type !in HEADSETS) delay(100) }
        } else if (headset(am)?.type == AudioDeviceInfo.TYPE_BLUETOOTH_SCO) delay(1500)
    }

    /** The screen goes dark at the ear while it reads on the earpiece, as in a phone call: a cheek can't tap an answer. */
    private fun holdNear(on: Boolean) {
        if (!on) { near?.let { if (it.isHeld) it.release(PowerManager.RELEASE_FLAG_WAIT_FOR_NO_PROXIMITY) }; near = null; return }
        if (near != null) return
        val pm = app.getSystemService(PowerManager::class.java) ?: return
        if (!pm.isWakeLockLevelSupported(PowerManager.PROXIMITY_SCREEN_OFF_WAKE_LOCK)) return
        near = pm.newWakeLock(PowerManager.PROXIMITY_SCREEN_OFF_WAKE_LOCK, "orbit:agent-call-near").apply { runCatching { acquire(5 * 60_000L) } }
    }

    private fun takeFocus(am: AudioManager): Boolean {
        val f = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT).setAudioAttributes(attrs)
            .setOnAudioFocusChangeListener { if (it == AudioManager.AUDIOFOCUS_LOSS || it == AudioManager.AUDIOFOCUS_LOSS_TRANSIENT) scope.launch { stop() } }.build()
        if (am.requestAudioFocus(f) != AudioManager.AUDIOFOCUS_REQUEST_GRANTED) return false
        focus = f
        return true
    }

    /** Everything as it was: the sound's mode and device, other apps' sound, the screen. */
    private fun release() {
        val am = audio ?: return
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
        runCatching { dir.deleteRecursively() }
    }

    private companion object {
        val HEADSETS = setOf(AudioDeviceInfo.TYPE_BLUETOOTH_SCO, AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES,
            AudioDeviceInfo.TYPE_USB_HEADSET, 26 /* TYPE_BLE_HEADSET, API 31 */, 23 /* TYPE_HEARING_AID, API 28 */)
    }
}
