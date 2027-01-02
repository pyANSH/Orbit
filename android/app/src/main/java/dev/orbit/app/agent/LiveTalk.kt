// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.AudioAttributes
import android.media.AudioDeviceCallback
import android.media.AudioDeviceInfo
import android.media.AudioFormat
import android.media.AudioManager
import android.media.AudioRecord
import android.media.MediaRecorder
import android.media.audiofx.AcousticEchoCanceler
import android.media.audiofx.NoiseSuppressor
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import androidx.annotation.RequiresApi
import androidx.core.content.ContextCompat
import dev.orbit.shared.AgentCallVoice
import dev.orbit.shared.AgentCallVoice.Route
import dev.orbit.shared.AgentSpeech
import dev.orbit.shared.AgentSpeechText
import dev.orbit.shared.ApiResult
import dev.orbit.shared.LiveCalls
import dev.orbit.shared.LiveCalls.NoVoice
import dev.orbit.shared.LiveEcho
import dev.orbit.shared.LiveListen
import dev.orbit.shared.LiveSplitter
import dev.orbit.shared.LiveTurns
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.joinAll
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull

/**
 * The voice part of a live call on this phone: reads the agent's lines aloud, each once and in order, and keeps the
 * microphone open the whole time ([LiveCallCenter] says when). What the user says ends at a pause and goes to
 * [Host.onWords] without the phone's own voice in it ([LiveEcho]); talking over the voice stops it. It is written down
 * by this phone's on-device recognizer, else by the PC of the call; never by a recognizer in the cloud. Main thread only.
 */
class LiveTalk(private val app: Context, private val host: Host) {
    interface Host {
        /** The user said [text]; [interrupted]: over the agent's voice. */
        fun onWords(text: String, interrupted: Boolean)
        /** What is heard of the user so far; "" = nothing. */
        fun onHearing(text: String)
        fun onSpeaking(on: Boolean)
        fun onListening(on: Boolean)
        /** Something the user should know while the call goes on; null = it is fine again. */
        fun onProblem(text: String?)
        fun onCantTalk(why: NoVoice)
        /** The phone's sound belongs to another call now ([on]), or is free again. */
        fun onPhoneCall(on: Boolean)
        suspend fun writeDown(pcm: ByteArray): ApiResult<AgentSpeechText>
    }

    private class Say(val pieces: List<String>, val text: String)

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val audio = CallAudio(app, NEAR_MS) { scope.launch { onFocus(it) } }
    private val voice = CallVoice(app, "live-call-voice")
    private val echo = LiveEcho()

    private val lines = ArrayDeque<Say>()
    private val more = Channel<Unit>(Channel.CONFLATED)
    private var saying: Say? = null
    private var sayJob: Job? = null
    private var loops: List<Job> = emptyList()
    private var ears: Ears? = null
    private var pcSpeech = false
    private var on = false
    private var lost = false
    private var lostShort = false
    private var playing = false
    /** The voice was stopped by the user's words, which aren't sent yet. */
    private var talkedOver = false
    /** The user is saying something now: the next line waits. */
    private var userTalks = false

    var speaker = false
        private set
    var muted = false
        private set
    /** "Read questions aloud" is on. */
    var reads = true
        set(v) { field = v; if (!v) { lines.clear(); sayJob?.cancel() } }

    private fun now() = SystemClock.elapsedRealtime()

    // ---- on and off ----

    /** Takes the sound and the microphone. [pcSpeech]: the PC can write down speech. */
    fun start(pcSpeech: Boolean) {
        this.pcSpeech = pcSpeech
        if (on) return
        cant(app, pcSpeech)?.let { host.onCantTalk(it); return }
        begin()
    }

    private fun begin() {
        lost = false
        lostShort = false
        if (!audio.open()) { host.onCantTalk(NoVoice.InCall); return }
        on = true
        route()
        audio.manager?.registerAudioDeviceCallback(devices, Handler(Looper.getMainLooper()))
        loops = listOf(
            scope.launch { if (audio.route == Route.Headset) audio.awaitHeadset(); if (!muted) listen(); sayLoop() },
            scope.launch { watchPhone() },
        )
    }

    /** Another call takes the phone: silent and deaf until [resume]. The line that was being read is read again then. */
    fun hold() {
        if (!on) return
        saying?.let { lines.addFirst(it) }
        saying = null
        end()
        loops = listOf(scope.launch { awaitFree() })
    }

    fun resume() { if (!on) { loops.forEach { it.cancel() }; begin() } }

    private fun end() {
        on = false
        loops.forEach { it.cancel() }
        loops = emptyList()
        sayJob?.cancel()
        deaf()
        audio.manager?.unregisterAudioDeviceCallback(devices)
        audio.close()
    }

    /** Ends it at once; what was being said is dropped. */
    fun stop() {
        end()
        lines.clear()
        saying = null
        talkedOver = false
        echo.clear()
    }

    /** The user hangs up: the microphone goes off now, and what they were just saying is still written down. */
    suspend fun finish() {
        lines.clear()
        sayJob?.cancel()
        val e = ears
        ears = null
        e?.finish()
        host.onListening(false)
        hearing("")
    }

    fun close() {
        stop()
        scope.cancel()
        voice.shutdown()
    }

    // ---- the agent's voice ----

    fun say(text: String, options: List<String>) {
        if (!reads) return
        val pieces = AgentCallVoice.line(text, options)
        if (pieces.isEmpty()) return
        lines += Say(pieces, text)
        more.trySend(Unit)
    }

    private suspend fun sayLoop() {
        while (true) {
            if (lines.isEmpty()) { more.receive(); continue }
            // The user finishes first; a noisy room can't hold the agent's words back for good.
            withTimeoutOrNull(WAIT_FOR_USER_MS) { while (userTalks) delay(100) }
            if (audio.route == null) { host.onProblem(NO_WAY_OUT); delay(300); continue }
            val s = lines.removeFirstOrNull() ?: continue
            saying = s
            val j = scope.launch { speak(s) }
            sayJob = j
            j.join()
            saying = null
        }
    }

    private suspend fun speak(s: Say) {
        try {
            val why = voice.prepare(s.text)
            host.onProblem(why)
            if (why != null) return
            var next = scope.async { voice.make(s.pieces[0]) }
            try {
                for (i in s.pieces.indices) {
                    val file = next.await() ?: run { host.onProblem(AgentCallVoice.FAILED); return }
                    if (i + 1 < s.pieces.size) next = scope.async { voice.make(s.pieces[i + 1]) }
                    val ok = voice.play(file, audio) { ms ->
                        echo.speaking(s.pieces[i], now(), ms)
                        if (!playing) { playing = true; host.onSpeaking(true) }
                    }
                    file.delete()
                    if (!ok) { host.onProblem(AgentCallVoice.FAILED); return }
                }
            } finally {
                next.cancel()
                voice.stopMaking()
            }
        } finally {
            echo.stopped(now())
            if (playing) { playing = false; host.onSpeaking(false) }
        }
    }

    /** The user talks over the voice. */
    private fun interrupt() {
        if (!playing) return
        talkedOver = true
        sayJob?.cancel()
    }

    // ---- where it sounds ----

    fun setSpeaker(v: Boolean) { speaker = v; if (on) route() }

    private fun route() {
        val was = audio.route
        val r = audio.applyRoute(speaker)
        voice.repin(audio)
        if (r == null) host.onProblem(NO_WAY_OUT) else if (was == null) host.onProblem(null)
    }

    private val devices = object : AudioDeviceCallback() {
        override fun onAudioDevicesAdded(added: Array<out AudioDeviceInfo>?) { if (on) route() }
        override fun onAudioDevicesRemoved(removed: Array<out AudioDeviceInfo>?) { if (on) route() }
    }

    // ---- another call on the phone ----

    private fun onFocus(change: Int) {
        when (change) {
            AudioManager.AUDIOFOCUS_LOSS -> lost = true
            AudioManager.AUDIOFOCUS_LOSS_TRANSIENT -> lostShort = true
            AudioManager.AUDIOFOCUS_GAIN -> { lost = false; lostShort = false }
        }
        if (on && busy()) host.onPhoneCall(true)
    }

    private fun busy(): Boolean {
        val am = audio.manager ?: return false
        // Its own player is one of these while it speaks.
        val voices = runCatching { am.activePlaybackConfigurations.count { it.audioAttributes.usage in CALL_USAGES } }.getOrDefault(0)
        return LiveCalls.phoneBusy(am.mode != AudioManager.MODE_NORMAL && am.mode != AudioManager.MODE_IN_COMMUNICATION, lost, lostShort,
            otherVoice = voices > if (playing) 1 else 0)
    }

    private suspend fun watchPhone() {
        while (true) {
            delay(500)
            if (busy()) { host.onPhoneCall(true); return }
        }
    }

    /** Waits until the other call is over (and no other app plays over it). */
    private suspend fun awaitFree() {
        var free = 0
        while (free < 3) {
            delay(500)
            val am = audio.manager ?: return
            free = if (am.mode == AudioManager.MODE_NORMAL && !(lost && am.isMusicActive)) free + 1 else 0
        }
        host.onPhoneCall(false)
    }

    // ---- listening ----

    /** Muted, the microphone is really off; what was said before still counts. */
    fun mute(v: Boolean) {
        if (muted == v) return
        muted = v
        if (!on) return
        if (v) { ears?.let { e -> ears = null; scope.launch { e.finish() } }; deaf() } else listen()
    }

    private fun listen() {
        deaf()
        val e = if (AnswerSpeaker.onDeviceAvailable(app) && !phoneGaveUp && Build.VERSION.SDK_INT >= 31) PhoneEars() else if (pcSpeech) PcEars() else null
        if (e == null) { host.onCantTalk(if (phoneGaveUp) NoVoice.Recognizer else NoVoice.NoRecognizer); return }
        ears = e
        e.open()
    }

    private fun deaf() {
        ears?.close()
        ears = null
        host.onListening(false)
        hearing("")
    }

    private var phoneGaveUp = false

    /** This phone's recognizer can't go on: the PC writes it down if it can, else the call is text. */
    private fun phoneFailed() {
        phoneGaveUp = true
        if (on) listen()
    }

    private fun hearing(text: String) {
        userTalks = text.isNotEmpty()
        host.onHearing(text)
    }

    /** The user's own words in [heard]; a headset doesn't let the microphone hear the voice. */
    private fun own(heard: String, sinceMs: Long, untilMs: Long): String =
        if (audio.route == Route.Headset) heard.trim() else echo.user(heard, sinceMs, untilMs)

    private fun said(heard: String, sinceMs: Long, untilMs: Long) {
        val words = own(heard, sinceMs, untilMs)
        if (!LiveTurns.worthSending(words)) { talkedOver = false; return }
        if (playing) interrupt()
        val over = talkedOver
        talkedOver = false
        host.onWords(words, over)
    }

    private abstract class Ears {
        abstract fun open()
        /** Off at once; what was being said is dropped. */
        abstract fun close()
        /** Off at once; what was being said still counts. Returns when it was written down. */
        abstract suspend fun finish()
    }

    /** Android's on-device recognizer, started again after each utterance and each pause. */
    @RequiresApi(31)
    private inner class PhoneEars : Ears() {
        private var r: SpeechRecognizer? = null
        private var turn = 0
        private var heard = LiveTurns.Heard()
        private var failures = 0
        private var startedMs = 0L
        private var finishing = 0L
        private var open = false
        private var clock: Job? = null
        private var again: Job? = null

        override fun open() {
            open = true
            begin()
            clock = scope.launch {
                while (isActive) {
                    delay(100)
                    val t = now()
                    if (finishing == 0L && heard.over(t)) {
                        finishing = t
                        runCatching { r?.stopListening() }
                    } else if (finishing > 0 && t - finishing >= LiveTurns.FINISH_MS) {
                        drop() // it never answered
                        commit(heard.text)
                        begin()
                    }
                }
            }
        }

        private fun drop() {
            turn++
            r?.let { x -> runCatching { x.cancel() }; runCatching { x.destroy() } }
            r = null
        }

        private fun begin() {
            if (!open) return
            val mine = ++turn
            heard = LiveTurns.Heard()
            finishing = 0
            startedMs = now()
            val x = r ?: runCatching { SpeechRecognizer.createOnDeviceSpeechRecognizer(app) }.getOrNull() ?: run { failed(SpeechRecognizer.ERROR_CLIENT); return }
            r = x
            x.setRecognitionListener(Listener(mine))
            val ok = runCatching {
                x.startListening(Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
                    .putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                    .putExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE, true)
                    .putExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, true)
                    .putExtra(RecognizerIntent.EXTRA_MAX_RESULTS, 1))
            }.isSuccess
            if (!ok) failed(SpeechRecognizer.ERROR_CLIENT)
        }

        private fun commit(text: String) {
            val h = heard
            heard = LiveTurns.Heard()
            finishing = 0
            hearing("")
            val t = text.ifBlank { h.text }
            if (t.isNotBlank()) said(t, if (h.sinceMs > 0) h.sinceMs else startedMs, now())
        }

        private fun failed(error: Int) {
            val quick = now() - startedMs < 300
            if (heard.text.isNotBlank()) commit(heard.text)
            when (LiveListen.kind(error)) {
                LiveListen.Kind.Permission -> { close(); host.onCantTalk(NoVoice.Permission) }
                LiveListen.Kind.Never -> { close(); phoneFailed() }
                LiveListen.Kind.Silence -> { if (!quick) failures = 0 else failures++; restart(false) }
                LiveListen.Kind.Retry -> { failures++; restart(true) }
            }
        }

        private fun restart(fresh: Boolean) {
            if (fresh) drop()
            val wait = LiveListen.waitMs(failures) ?: run { close(); phoneFailed(); return }
            again?.cancel()
            if (wait > 0) host.onListening(false)
            again = scope.launch { delay(wait); begin() }
        }

        private inner class Listener(private val mine: Int) : RecognitionListener {
            private fun old() = mine != turn || !open
            override fun onReadyForSpeech(params: Bundle?) { if (!old()) host.onListening(true) }
            override fun onBeginningOfSpeech() { if (!old() && heard.sinceMs == 0L) heard = heard.copy(sinceMs = now()) }
            override fun onRmsChanged(rmsdB: Float) {}
            override fun onBufferReceived(buffer: ByteArray?) {}
            override fun onEndOfSpeech() {}
            override fun onPartialResults(partialResults: Bundle?) {
                if (old()) return
                val t = now()
                heard = heard.partial(partialResults?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)?.firstOrNull().orEmpty(), t)
                if (heard.text.isEmpty()) return
                failures = 0
                val words = own(heard.text, heard.sinceMs, t)
                hearing(words)
                if (playing && LiveTurns.bargesIn(words)) interrupt()
            }
            override fun onResults(results: Bundle?) {
                if (old()) return
                failures = 0
                commit(results?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)?.firstOrNull().orEmpty())
                begin()
            }
            override fun onError(error: Int) { if (!old()) failed(error) }
            override fun onEvent(eventType: Int, params: Bundle?) {}
        }

        override fun close() {
            open = false
            clock?.cancel()
            again?.cancel()
            drop()
        }

        override suspend fun finish() {
            close()
            commit(heard.text)
        }
    }

    /** Records with the phone's echo cancelling, and the call's PC writes each utterance down. Nothing is stored. */
    private inner class PcEars : Ears() {
        @Volatile private var open = false
        private val out = Channel<LiveSplitter.Utterance>(Channel.UNLIMITED)
        private var rec: Job? = null
        private var write: Job? = null
        private var startedMs = 0L

        override fun open() {
            open = true
            startedMs = now()
            write = scope.launch { for (u in out) writeDown(u) }
            rec = scope.launch {
                val why = withContext(Dispatchers.IO) { record() }
                out.close()
                if (why != null && open) { open = false; host.onCantTalk(why) }
            }
        }

        @SuppressLint("MissingPermission") // start() checked RECORD_AUDIO
        private fun record(): NoVoice? {
            val min = AudioRecord.getMinBufferSize(AgentSpeech.RATE, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT)
            if (min <= 0) return NoVoice.Service
            val r = runCatching {
                AudioRecord(MediaRecorder.AudioSource.VOICE_COMMUNICATION, AgentSpeech.RATE, AudioFormat.CHANNEL_IN_MONO,
                    AudioFormat.ENCODING_PCM_16BIT, maxOf(min, AgentSpeech.RATE / 5 * 2))
            }.getOrNull() ?: return NoVoice.Service
            if (r.state != AudioRecord.STATE_INITIALIZED) { r.release(); return NoVoice.Service }
            val effects = listOfNotNull(
                runCatching { if (AcousticEchoCanceler.isAvailable()) AcousticEchoCanceler.create(r.audioSessionId)?.apply { enabled = true } else null }.getOrNull(),
                runCatching { if (NoiseSuppressor.isAvailable()) NoiseSuppressor.create(r.audioSessionId)?.apply { enabled = true } else null }.getOrNull(),
            )
            val split = LiveSplitter()
            val buf = ByteArray(AgentSpeech.RATE / 10 * 2) // 100 ms
            var talks = false
            try {
                r.startRecording()
                if (r.recordingState != AudioRecord.RECORDSTATE_RECORDING) return NoVoice.Service
                scope.launch { if (open) host.onListening(true) }
                while (open) {
                    val n = r.read(buf, 0, buf.size)
                    if (n < 0) return NoVoice.Service
                    split.feed(buf, n).forEach { out.trySend(it) }
                    if (split.speaking != talks) {
                        talks = split.speaking
                        val t = talks
                        scope.launch { if (open && !playing) hearing(if (t) "…" else "") }
                    }
                }
                split.finish()?.let { out.trySend(it) }
                return null
            } catch (e: Exception) {
                return NoVoice.Service
            } finally {
                effects.forEach { runCatching { it.release() } }
                runCatching { r.stop() }
                r.release()
            }
        }

        private suspend fun writeDown(u: LiveSplitter.Utterance) {
            val since = startedMs + u.startMs
            val until = since + u.pcm.size / (AgentSpeech.RATE * 2 / 1000)
            for (i in 1..3) {
                when (val r = host.writeDown(u.pcm)) {
                    is ApiResult.Ok -> { host.onProblem(null); said(r.value.text, since, until); return }
                    is ApiResult.Err -> when {
                        r.code == 422 -> return // nothing was said in it
                        r.code == 503 -> { open = false; host.onCantTalk(NoVoice.NoRecognizer); return }
                        r.code in 400..499 && r.code != 408 && r.code != 429 -> return // the call itself says why
                        i < 3 -> delay(800L * i)
                        else -> host.onProblem(NOT_WRITTEN)
                    }
                }
            }
        }

        override fun close() {
            open = false
            write?.cancel()
        }

        override suspend fun finish() {
            open = false
            listOfNotNull(rec, write).joinAll()
        }
    }

    companion object {
        /** As long as the PC lets a call last. */
        private const val NEAR_MS = 4 * 3600_000L
        private const val WAIT_FOR_USER_MS = 30_000L
        private const val NO_WAY_OUT = "This device has no earpiece. Tap Speaker to hear the agent."
        private const val NOT_WRITTEN = "The PC couldn’t write down the last thing you said. Say it again."
        private val CALL_USAGES = setOf(AudioAttributes.USAGE_VOICE_COMMUNICATION, AudioAttributes.USAGE_VOICE_COMMUNICATION_SIGNALLING,
            AudioAttributes.USAGE_NOTIFICATION_RINGTONE)

        fun micGranted(context: Context): Boolean =
            ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED

        /** Why this phone can't hear the user; null = it can. */
        fun cant(context: Context, pcSpeech: Boolean): NoVoice? = when {
            !AnswerSpeaker.onDeviceAvailable(context) && !pcSpeech -> NoVoice.NoRecognizer
            !micGranted(context) -> NoVoice.Permission
            else -> null
        }
    }
}
