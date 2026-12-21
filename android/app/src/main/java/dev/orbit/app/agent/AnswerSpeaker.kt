// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.Manifest
import android.annotation.SuppressLint
import android.app.Activity
import android.app.KeyguardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.AudioFormat
import android.media.AudioRecord
import android.media.MediaRecorder
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.ui.CardShape
import dev.orbit.app.ui.GhostButton
import dev.orbit.app.ui.Glyph
import dev.orbit.app.ui.Orbit
import dev.orbit.app.ui.PillShape
import dev.orbit.app.ui.PrimaryButton
import dev.orbit.app.ui.Tabular
import dev.orbit.app.ui.TextBtn
import dev.orbit.shared.AgentSpeech
import dev.orbit.shared.AgentSpeech.Event
import dev.orbit.shared.AgentSpeech.Outcome
import dev.orbit.shared.AgentSpeech.Phase
import dev.orbit.shared.ApiResult
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.updateAndGet
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.ByteArrayOutputStream

/**
 * Speaking an answer (docs/PROTOCOL.md 40, [AgentSpeech]) for one question shown: records what the user says and has
 * it written down, by the PC that asked (16 kHz mono PCM16 kept in memory, sent once, never stored) or, when that PC
 * can't, by this phone's on-device recognizer (never one in the cloud). [close] ends whatever runs.
 */
class AnswerSpeaker(
    private val app: Context, private val pcId: String, private val pcName: String, private val msgId: String,
    private val options: List<String>, private val allowText: Boolean,
) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val _state = MutableStateFlow(AgentSpeech.State())
    val state: StateFlow<AgentSpeech.State> = _state
    /** The PC answered 503 (no speech model after all): this phone writes it down from now on. */
    private val _pcRefused = MutableStateFlow(false)
    val pcRefused: StateFlow<Boolean> = _pcRefused

    @Volatile private var level = 0f
    @Volatile private var recording = false
    private var job: Job? = null
    private var clock: Job? = null
    private var recognizer: SpeechRecognizer? = null

    /** An answer was heard and waits to be sent: a clear "yes, send" now sends it ([Outcome.Confirm]). */
    @Volatile var awaiting = false

    private fun heard(text: String, named: String = ""): Event =
        Event.Heard(AgentSpeech.heard(text, options, allowText, named, awaiting, _state.value.confirming))

    private fun on(e: Event): AgentSpeech.State = _state.updateAndGet { AgentSpeech.next(it, e) }
    private fun now() = System.currentTimeMillis()

    /**
     * Starts recording (the microphone permission is granted). [confirming]: only for a "yes, send" after an answer,
     * a few seconds at most; with nothing said, nothing is written down.
     */
    fun start(via: AgentSpeech.Via, confirming: Boolean = false) {
        if (_state.value.busy) return
        on(Event.Start(now(), confirming))
        level = 0f
        if (via == AgentSpeech.Via.Pc) recordForPc() else if (Build.VERSION.SDK_INT >= 31) listenOnPhone() else on(Event.Failed(PHONE_FAILED))
        clock?.cancel()
        // The elapsed time and the level bar; at a minute the recording stops by itself.
        clock = scope.launch {
            while (_state.value.phase == Phase.Recording) {
                delay(100)
                when (on(Event.Level(level, now())).phase) {
                    Phase.Writing -> endCapture()
                    Phase.Idle -> { cancel(); return@launch } // listened for "yes, send" and heard nothing
                    else -> {}
                }
            }
        }
    }

    /** Tap again: what was said is written down. */
    fun stop() {
        if (_state.value.phase != Phase.Recording) return
        on(Event.Stop(now()))
        endCapture()
    }

    /** Discards what was said; nothing is sent (an answer on its way is ignored). */
    fun cancel() {
        recording = false
        recognizer?.let { r -> runCatching { r.cancel() }; runCatching { r.destroy() } }
        recognizer = null
        job?.cancel()
        clock?.cancel()
        on(Event.Cancel)
    }

    fun close() {
        cancel()
        scope.cancel()
    }

    private fun endCapture() {
        recording = false
        recognizer?.let { runCatching { it.stopListening() } }
    }

    // ---- the PC writes it down ----

    private fun recordForPc() {
        recording = true
        job = scope.launch {
            val pcm = withContext(Dispatchers.IO) { capture() } ?: return@launch
            on(Event.Stop(now())) // the minute was full before the clock noticed
            if (_state.value.phase != Phase.Writing) return@launch // cancelled
            val r = OrbitRepository.get(app).callAgentById(pcId, CONNECT_MS) { agentSpeech(msgId, pcm) }
            when (r) {
                is ApiResult.Ok -> on(heard(r.value.text, r.value.option))
                is ApiResult.Err -> if (r.code == 422 && _state.value.confirming) on(Event.Heard(Outcome.Nothing)) else {
                    val phone = r.code == 503 && onDeviceAvailable(app)
                    if (r.code == 503) _pcRefused.value = true
                    on(Event.Failed(AgentSpeech.errorText(r.code, r.message, pcName) + if (phone) ". Speak again: this phone writes it down." else ""))
                }
            }
        }
    }

    /** The microphone into memory until [recording] ends or a minute is full; null when it failed (said why). IO. */
    @SuppressLint("MissingPermission") // SpeakAnswer starts only with RECORD_AUDIO granted
    private fun capture(): ByteArray? {
        val min = AudioRecord.getMinBufferSize(AgentSpeech.RATE, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT)
        if (min <= 0) return fail(MIC_FAILED)
        val rec = runCatching {
            AudioRecord(MediaRecorder.AudioSource.VOICE_RECOGNITION, AgentSpeech.RATE, AudioFormat.CHANNEL_IN_MONO,
                AudioFormat.ENCODING_PCM_16BIT, maxOf(min, AgentSpeech.RATE / 5 * 2))
        }.getOrNull() ?: return fail(MIC_FAILED)
        if (rec.state != AudioRecord.STATE_INITIALIZED) { rec.release(); return fail(MIC_FAILED) }
        val out = ByteArrayOutputStream(AgentSpeech.RATE * 2 * 10)
        val buf = ByteArray(AgentSpeech.RATE / 10 * 2) // 100 ms
        try {
            rec.startRecording()
            if (rec.recordingState != AudioRecord.RECORDSTATE_RECORDING) return fail(MIC_BUSY)
            while (recording && out.size() < AgentSpeech.MAX_BYTES) {
                val n = rec.read(buf, 0, minOf(buf.size, AgentSpeech.MAX_BYTES - out.size()))
                if (n < 0) return fail(MIC_BUSY)
                if (n == 0) continue
                out.write(buf, 0, n)
                level = AgentSpeech.level(buf, n)
            }
        } catch (e: Exception) {
            return fail(MIC_FAILED)
        } finally {
            runCatching { rec.stop() }
            rec.release()
        }
        return out.toByteArray()
    }

    private fun fail(why: String): ByteArray? { on(Event.Failed(why)); return null }

    // ---- this phone writes it down: its on-device recognizer only ----

    @androidx.annotation.RequiresApi(31)
    private fun listenOnPhone() {
        val r = runCatching { SpeechRecognizer.createOnDeviceSpeechRecognizer(app) }.getOrNull()
            ?: run { on(Event.Failed(PHONE_FAILED)); return }
        recognizer = r
        fun done(e: Event) {
            if (recognizer === r) recognizer = null
            runCatching { r.destroy() }
            on(Event.Stop(now())) // a result may come before the end of speech was signalled
            on(e)
        }
        r.setRecognitionListener(object : RecognitionListener {
            override fun onReadyForSpeech(params: Bundle?) {}
            override fun onBeginningOfSpeech() {}
            override fun onRmsChanged(rmsdB: Float) { level = ((rmsdB + 2f) / 12f).coerceIn(0f, 1f) } // about -2..10 dB
            override fun onBufferReceived(buffer: ByteArray?) {}
            override fun onEndOfSpeech() { on(Event.Stop(now())) }
            override fun onError(error: Int) = done(when (error) {
                SpeechRecognizer.ERROR_NO_MATCH, SpeechRecognizer.ERROR_SPEECH_TIMEOUT -> Event.Heard(Outcome.Nothing)
                else -> Event.Failed(phoneError(error))
            })
            override fun onResults(results: Bundle?) = done(heard(
                results?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)?.firstOrNull().orEmpty()))
            override fun onPartialResults(partialResults: Bundle?) {}
            override fun onEvent(eventType: Int, params: Bundle?) {}
        })
        runCatching {
            r.startListening(Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
                .putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                .putExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE, true)
                .putExtra(RecognizerIntent.EXTRA_MAX_RESULTS, 1))
        }.onFailure { done(Event.Failed(PHONE_FAILED)) }
    }

    private fun phoneError(code: Int): String = when (code) {
        SpeechRecognizer.ERROR_INSUFFICIENT_PERMISSIONS -> "Orbithread can’t use the microphone"
        SpeechRecognizer.ERROR_AUDIO -> MIC_BUSY
        SpeechRecognizer.ERROR_RECOGNIZER_BUSY -> "This phone’s speech recognition is busy. Try again."
        SpeechRecognizer.ERROR_LANGUAGE_NOT_SUPPORTED, SpeechRecognizer.ERROR_LANGUAGE_UNAVAILABLE ->
            "This phone can’t write down your language without the internet"
        else -> PHONE_FAILED
    }

    companion object {
        private const val CONNECT_MS = 8000
        private const val MIC_BUSY = "The microphone isn’t free. Try again."
        private const val MIC_FAILED = "This phone couldn’t record"
        private const val PHONE_FAILED = "This phone couldn’t write it down"

        /** This phone can write speech down by itself, without the internet (Android 12+ with an on-device recognizer). */
        fun onDeviceAvailable(context: Context): Boolean =
            Build.VERSION.SDK_INT >= 31 && runCatching { SpeechRecognizer.isOnDeviceRecognitionAvailable(context) }.getOrDefault(false)
    }
}

/** The heard answer is seen for a moment before the microphone listens for "yes, send". */
private const val CONFIRM_AFTER_MS = 600L

/**
 * Speak on an open question or a call: tap, say the answer, tap again (or it stops at a minute), and the words land in
 * the answer field ([onHeard] with [Outcome.Text]) or pick one of the answers ([Outcome.Pick]) for the user to check
 * and send. Never sends anything itself, except on a call a clear "yes, send" said after the answer ([onYesSend]). Hidden when neither [pcName] ([pcSpeech]) nor this phone can write it down.
 * The microphone is asked for only on the first tap, after Orbit says what it is for. [onPickUp]: Speak was tapped
 * (a ringing call stops ringing).
 */
@Composable
fun SpeakAnswer(
    pcId: String, pcName: String, msgId: String, pcSpeech: Boolean, options: List<String>, allowText: Boolean,
    enabled: Boolean, onPickUp: () -> Unit, onHeard: (Outcome) -> Unit,
    /** Each new value starts listening, as a tap on Speak does (the call screen's own Speak button). */
    start: Int = 0,
    /** false: no Speak button of its own while idle (the caller has one); listening, writing and notes still show. */
    button: Boolean = true,
    /** Whether speaking can be offered at all (the PC writes it down, or this phone can). */
    onAvailable: (Boolean) -> Unit = {},
    /** An agent's call only: a clear spoken "yes, send" after an answer sends it. null = only a tap ever sends. */
    onYesSend: (() -> Unit)? = null,
    /** With [onYesSend]: the answer that was heard is still what would be sent (not edited, not on its way). */
    awaiting: Boolean = false,
) {
    val c = Orbit.colors
    val context = LocalContext.current
    val speaker = remember(pcId, msgId) { AnswerSpeaker(context.applicationContext, pcId, pcName, msgId, options, allowText) }
    DisposableEffect(speaker) { onDispose { speaker.close() } }
    val st by speaker.state.collectAsState()
    val refused by speaker.pcRefused.collectAsState()
    val onDevice = remember { AnswerSpeaker.onDeviceAvailable(context) }
    val via = AgentSpeech.via(pcSpeech, refused, onDevice)
    var explain by remember(msgId) { mutableStateOf(false) }
    var denied by remember(msgId) { mutableStateOf(false) }
    val byVoice = onYesSend != null
    SideEffect { speaker.awaiting = byVoice && awaiting }
    LaunchedEffect(st.outcome) {
        val o = st.outcome ?: return@LaunchedEffect
        if (o is Outcome.Confirm) { if (o.yes && speaker.awaiting) onYesSend?.invoke() } else onHeard(o)
    }
    // The answer was heard and shows: a few seconds more for "yes, send" (the user already tapped Speak for this answer).
    LaunchedEffect(st.outcome, awaiting, byVoice) {
        if (byVoice && awaiting && (st.outcome is Outcome.Text || st.outcome is Outcome.Pick)) {
            delay(CONFIRM_AFTER_MS)
            via?.let { speaker.start(it, confirming = true) }
        } else if (!awaiting && st.confirming && st.busy) speaker.cancel()
    }
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
        denied = !ok
        if (ok) via?.let { speaker.start(it) }
    }
    LaunchedEffect(via) { onAvailable(via != null) }
    if (via == null && !st.busy) return

    fun micGranted() = ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED
    fun tap() {
        val v = via ?: return
        onPickUp()
        if (micGranted()) { denied = false; speaker.start(v) } else explain = true
    }
    LaunchedEffect(start) { if (start > 0) tap() }
    // Android's prompt doesn't show over the lock screen (the call screen): unlock first.
    fun askMic() {
        explain = false
        val activity = context as? Activity
        val km = context.getSystemService(KeyguardManager::class.java)
        if (activity != null && km?.isKeyguardLocked == true) {
            km.requestDismissKeyguard(activity, object : KeyguardManager.KeyguardDismissCallback() {
                override fun onDismissSucceeded() { ask.launch(Manifest.permission.RECORD_AUDIO) }
            })
        } else ask.launch(Manifest.permission.RECORD_AUDIO)
    }

    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        when {
            explain -> Column(Modifier.fillMaxWidth().clip(CardShape).background(c.surface).padding(14.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Glyph(R.drawable.ic_mic, c.text, 18.dp)
                    Spacer(Modifier.width(10.dp))
                    Text("Answer by speaking", style = MaterialTheme.typography.titleSmall, color = c.text)
                }
                Spacer(Modifier.height(6.dp))
                Text(
                    if (via == AgentSpeech.Via.Pc) "Orbithread records what you say and sends it to $pcName, which writes it down. You check the text before it’s sent. The sound isn’t kept."
                    else "This phone writes down what you say, without the internet. You check the text before it’s sent. The sound isn’t kept.",
                    style = MaterialTheme.typography.bodySmall, color = c.muted,
                )
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                    TextBtn("Not now", { explain = false }, c.muted)
                    TextBtn("Allow the microphone", ::askMic)
                }
            }
            st.phase == Phase.Recording -> Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(
                    Modifier.fillMaxWidth().clip(PillShape).background(c.surface).padding(horizontal = 14.dp, vertical = 10.dp)
                        .semantics(mergeDescendants = true) { contentDescription = if (st.confirming) "Listening for “yes, send”" else "Listening, ${AgentSpeech.clock(st.elapsedMs)}" },
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Glyph(R.drawable.ic_mic, c.live, 18.dp)
                    Spacer(Modifier.width(10.dp))
                    // the level: how loud it hears you now
                    Box(Modifier.weight(1f).height(6.dp).clip(PillShape).background(c.line)) {
                        Box(Modifier.fillMaxHeight().fillMaxWidth(st.level.coerceIn(0.03f, 1f)).clip(PillShape).background(c.live))
                    }
                    Spacer(Modifier.width(10.dp))
                    Text(if (st.confirming) "Say “yes, send”" else "${AgentSpeech.clock(st.elapsedMs)} / ${AgentSpeech.clock(AgentSpeech.MAX_SECONDS * 1000L)}",
                        style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.muted)
                }
                if (!st.confirming) Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    PrimaryButton("Stop", speaker::stop, Modifier.weight(1f), icon = R.drawable.ic_mic)
                    GhostButton("Cancel", speaker::cancel, Modifier.weight(1f))
                }
            }
            st.phase == Phase.Writing -> Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                PrimaryButton("Writing it down…", {}, Modifier.weight(1f), enabled = false, busy = true)
                GhostButton("Cancel", speaker::cancel, Modifier.weight(1f))
            }
            !button -> {}
            else -> GhostButton(if (st.phase == Phase.Ready) "Speak again" else "Speak", ::tap, Modifier.fillMaxWidth(),
                icon = R.drawable.ic_mic, enabled = enabled && via != null)
        }
        val note = when {
            denied && !explain && !st.busy -> "Orbithread can’t use the microphone. Allow it in Android settings."
            st.phase == Phase.Failed -> st.problem
            else -> when (val o = st.outcome) {
                is Outcome.Pick -> "You said “${o.heard.take(80)}”. Tap “${o.option}” to send it."
                is Outcome.NoMatch -> AgentSpeech.noMatchText(o.heard, options)
                is Outcome.Text -> "Check the answer, then send it."
                is Outcome.Confirm -> if (o.yes) null else "Not sent. Tap the answer to send it, or speak again."
                else -> null
            }
        }
        note?.let {
            Text(it, style = MaterialTheme.typography.bodySmall, color = if (st.phase == Phase.Failed || denied) c.bad else c.muted,
                modifier = Modifier.padding(horizontal = 4.dp).semantics { liveRegion = LiveRegionMode.Polite })
        }
        if (denied && !explain && !st.busy) TextBtn("Open Android settings", {
            runCatching {
                context.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", context.packageName, null))
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
            }
        })
    }
}
