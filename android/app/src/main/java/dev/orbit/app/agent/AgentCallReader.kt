// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.content.Context
import android.media.AudioManager
import dev.orbit.shared.AgentCallVoice
import dev.orbit.shared.AgentCallVoice.Route
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/**
 * Reads an agent's call aloud once it is answered (docs/PROTOCOL.md 40.1, [AgentCallVoice]): Android's own
 * text-to-speech with a voice that works offline ([CallVoice]), on the earpiece or a connected headset like a phone
 * call, or the speaker when asked ([CallAudio]). Main thread only.
 */
class AgentCallReader(app: Context) {
    data class State(val reading: Boolean = false, val problem: String? = null, val speaker: Boolean = false, val route: Route? = null)

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val _state = MutableStateFlow(State())
    val state: StateFlow<State> = _state

    private var job: Job? = null
    private val audio = CallAudio(app, nearMs = 5 * 60_000L) {
        if (it == AudioManager.AUDIOFOCUS_LOSS || it == AudioManager.AUDIOFOCUS_LOSS_TRANSIENT) scope.launch { stop() }
    }
    private val voice = CallVoice(app, "agent-call-voice")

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
                audio.close()
                voice.clean()
                _state.update { it.copy(reading = false, problem = why) }
            }
        }
    }

    fun stop() { job?.cancel() }

    fun close() {
        stop()
        scope.cancel()
        voice.shutdown()
    }

    /** The speaker on or off, also while it reads. */
    fun setSpeaker(on: Boolean) {
        _state.update { it.copy(speaker = on, problem = if (on && it.problem == AgentCallVoice.NO_EARPIECE) null else it.problem) }
        if (audio.isOpen) {
            if (applyRoute() == null) stop() else voice.repin(audio)
        }
    }

    private fun applyRoute(): Route? = audio.applyRoute(_state.value.speaker).also { r -> _state.update { it.copy(route = r) } }

    /** Null = read to the end, else why not. */
    private suspend fun run(pieces: List<String>, text: String): String? {
        val am = audio.manager ?: return AgentCallVoice.FAILED
        if (am.mode != AudioManager.MODE_NORMAL) return AgentCallVoice.IN_CALL
        voice.prepare(text)?.let { return it }
        if (!audio.open()) return AgentCallVoice.IN_CALL
        if (applyRoute() == null) return AgentCallVoice.NO_EARPIECE
        if (_state.value.route == Route.Headset) audio.awaitHeadset()
        voice.clean()
        // The next piece is made while this one plays, so there is no gap between them.
        var next = scope.async { voice.make(pieces[0]) }
        try {
            for (i in pieces.indices) {
                val file = next.await() ?: return AgentCallVoice.FAILED
                if (i + 1 < pieces.size) next = scope.async { voice.make(pieces[i + 1]) }
                val ok = voice.play(file, audio)
                file.delete()
                if (!ok) return AgentCallVoice.FAILED
            }
        } finally {
            next.cancel()
            voice.stopMaking()
        }
        return null
    }
}
