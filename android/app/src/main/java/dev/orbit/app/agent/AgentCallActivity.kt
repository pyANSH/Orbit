// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.app.KeyguardManager
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.view.KeyEvent
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.shared.AgentItem
import dev.orbit.app.ui.CardShape
import dev.orbit.app.ui.GhostButton
import dev.orbit.app.ui.Glyph
import dev.orbit.app.ui.IconBtn
import dev.orbit.app.ui.NotesInput
import dev.orbit.app.ui.Orbit
import dev.orbit.app.ui.OrbitTheme
import dev.orbit.app.ui.PillShape
import dev.orbit.app.ui.PrimaryButton
import dev.orbit.app.ui.Tabular
import dev.orbit.app.ui.markdownItems
import dev.orbit.app.ui.readingStyle
import dev.orbit.app.data.OrbitSettings
import dev.orbit.shared.AgentCallBody
import dev.orbit.shared.AgentCallVoice
import dev.orbit.shared.AgentCalls
import dev.orbit.shared.AgentSpeech
import dev.orbit.shared.AgentMsgs
import dev.orbit.shared.Markdown
import dev.orbit.shared.MdBlock
import dev.orbit.shared.MdTarget
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.time.Duration
import java.time.Instant

/**
 * An agent's call, full screen like a phone call (docs/NOTES.md 6, "calls"): over the lock screen, screen on. Who
 * calls and from which PC, why, the question with its details (Markdown shown as plain styled text: nothing of it is
 * ever run), the answers (tapped, typed or spoken: [SpeakAnswer]; a typed answer is offered even next to the buttons),
 * the time left, and a dock that never scrolls away: Decline (red), Type, Speak and the leading answer. It closes by itself when the
 * call ends anywhere, rings out unanswered (a quiet "missed call" stays) or expires. On a securely locked phone it shows
 * who calls and the one-line question only ([AgentCalls.onLockScreen]), and an answer or Decline goes out only after
 * the phone is unlocked. Answered ("Answer" on the notification, "Answer and listen" here; never while it only rings), the
 * question is read aloud ([AgentCallReader]) unless Settings turned that off.
 */
class AgentCallActivity : ComponentActivity() {
    /** The call ([AgentCallCenter.key]) answered from its notification or with "Answer and listen"; touching or silencing isn't answering. */
    private var answered by mutableStateOf<String?>(null)
    private val reader by lazy { AgentCallReader(applicationContext) }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        window.decorView.filterTouchesWhenObscured = true
        if (Build.VERSION.SDK_INT >= 27) { setShowWhenLocked(true); setTurnScreenOn(true) }
        else @Suppress("DEPRECATION") window.addFlags(WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED or WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        if (AgentCallCenter.active.value == null) { finish(); return }
        if (savedInstanceState == null) answerFrom(intent) else answered = savedInstanceState.getString(AgentCallCenter.EXTRA_ANSWERED)
        setContent {
            OrbitTheme {
                val active by AgentCallCenter.active.collectAsState()
                LaunchedEffect(active == null) { if (active == null) finish() }
                // The screen is held on only while it rings or is read aloud: a call picked up and then left alone lets the phone sleep.
                val reading by reader.state.collectAsState()
                val awake = active?.ringing == true || reading.reading
                LaunchedEffect(awake) {
                    if (awake) window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
                    else window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
                }
                // The last call keeps showing while the screen closes.
                val shown = remember { arrayOfNulls<AgentCalls.Active>(1) }
                active?.let { shown[0] = it }
                shown[0]?.let { CallScreen(it) }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        answerFrom(intent)
    }

    /** "Answer" on the notification: this call, if it is still the one that shows. */
    private fun answerFrom(intent: Intent?) {
        val call = AgentCallCenter.active.value?.call ?: return
        if (intent?.getStringExtra(AgentCallCenter.EXTRA_ANSWERED) != AgentCallCenter.key(call)) return
        AgentCallCenter.silence(this)
        answered = AgentCallCenter.key(call)
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        outState.putString(AgentCallCenter.EXTRA_ANSWERED, answered)
    }

    /** Leaving the screen ends the reading. */
    override fun onStop() {
        reader.stop()
        super.onStop()
    }

    override fun onDestroy() {
        reader.close()
        super.onDestroy()
    }

    /**
     * Touching the call screen picks the call up, as on a phone call: the ringing stops and the call stays, so the
     * screen doesn't close at the end of the ring while the user is reading the question.
     */
    override fun onUserInteraction() {
        super.onUserInteraction()
        if (AgentCallCenter.active.value?.ringing == true) AgentCallCenter.silence(this)
    }

    /** A volume key silences the ringing, as on a phone call; the call stays. */
    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if ((keyCode == KeyEvent.KEYCODE_VOLUME_DOWN || keyCode == KeyEvent.KEYCODE_VOLUME_UP) && AgentCallCenter.active.value?.ringing == true) {
            AgentCallCenter.silence(this)
            return true
        }
        return super.onKeyDown(keyCode, event)
    }

    private fun lockedSecurely(): Boolean {
        val km = getSystemService(KeyguardManager::class.java) ?: return false
        return AgentCalls.needsUnlock(km.isKeyguardLocked, km.isDeviceSecure)
    }

    /** Runs [then] at once on a phone that isn't securely locked, else after Android's unlock succeeds; [cancelled] if not. */
    private fun afterUnlock(cancelled: () -> Unit, then: () -> Unit) {
        val km = getSystemService(KeyguardManager::class.java)
        if (km == null || !AgentCalls.needsUnlock(km.isKeyguardLocked, km.isDeviceSecure)) return then()
        km.requestDismissKeyguard(this, object : KeyguardManager.KeyguardDismissCallback() {
            override fun onDismissSucceeded() = then()
            override fun onDismissCancelled() = cancelled()
            override fun onDismissError() = cancelled()
        })
    }

    @Composable
    private fun CallScreen(a: AgentCalls.Active) {
        val c = Orbit.colors
        val call = a.call
        val scope = rememberCoroutineScope()
        val now by produceState(Instant.now()) { while (true) { delay(500); value = Instant.now() } }
        var sending by remember(call.id) { mutableStateOf<String?>(null) } // the answer on its way; "" = dismissing
        var problem by remember(call.id) { mutableStateOf<String?>(null) }
        var text by rememberSaveable(call.id) { mutableStateOf("") }
        var pick by remember(call.id) { mutableStateOf<String?>(null) } // the answer Speak heard: highlighted until sent
        // Securely locked: who calls and the question only; the reason and the details show once it is unlocked.
        val locked = remember(now) { lockedSecurely() }
        val shown = if (locked) AgentCalls.onLockScreen(call) else call
        val hidden = locked && (call.reason.isNotBlank() || call.body.isNotBlank())
        val blocks by produceState<List<MdBlock>>(emptyList(), shown.body) { value = withContext(Dispatchers.Default) { Markdown.parse(shown.body) } }
        val tint = if (call.priority) c.danger else c.live
        val notUnlocked = "Unlock the phone to answer"
        // PROTOCOL 42.6: the agent's app to go back to; the call carries it, or the inbox knows it.
        val inboxState by AgentInbox.get(this@AgentCallActivity).state.collectAsStateWithLifecycle()
        val openItem = remember(call, inboxState) {
            val known = inboxState.item("${call.pc}/${call.id}")
            val msg = if (call.open?.usable() != null) call.question() else known?.msg
            msg?.takeIf { it.openApp != null }?.let { AgentItem(call.pc, call.pcName.ifBlank { known?.pcName ?: "your PC" }, it) }
        }
        var opening by remember(call.id) { mutableStateOf(false) }
        fun openOnPc(item: AgentItem) {
            if (opening) return
            opening = true
            afterUnlock({ opening = false; problem = "Unlock the phone to open it" }) {
                scope.launch {
                    val r = AgentInbox.get(this@AgentCallActivity).openOnPc(item)
                    opening = false
                    AgentInbox.toast(this@AgentCallActivity, r.text, long = !r.ok)
                }
            }
        }

        // Read aloud once answered (PROTOCOL 40.1), exactly what the screen shows; a spoken answer may go by "yes, send".
        val settings by remember { OrbitSettings.get(this@AgentCallActivity).data }.collectAsStateWithLifecycle(null)
        val readOn = settings?.readAgentCalls == true
        val key = AgentCallCenter.key(call)
        val voice by reader.state.collectAsState()
        var spoken by remember(call.id) { mutableStateOf(false) } // the answer that shows was just spoken, and not edited since
        val tapOnly = remember(call) { AgentCallVoice.tapOnly(call) }
        fun read() = reader.read(AgentCallVoice.script(shown, more = hidden), "${shown.title} ${shown.body}")
        var begun by rememberSaveable(call.id) { mutableStateOf(false) }
        LaunchedEffect(answered == key, readOn, a.over) {
            if (a.over) reader.stop()
            else if (answered == key && readOn && !begun) { begun = true; read() }
        }
        DisposableEffect(key) { onDispose { reader.stop() } }

        fun send(answer: String) {
            if (sending != null || answer.isBlank()) return
            reader.stop()
            spoken = false
            sending = answer
            problem = null
            afterUnlock({ sending = null; problem = notUnlocked }) {
                scope.launch {
                    val why = AgentCallCenter.answer(this@AgentCallActivity, answer)
                    sending = null
                    problem = why
                    if (why == null) android.widget.Toast.makeText(this@AgentCallActivity, "Answer sent to ${call.pcName}", android.widget.Toast.LENGTH_SHORT).show()
                }
            }
        }
        fun dismiss() {
            if (sending != null) return
            reader.stop()
            sending = ""
            problem = null
            afterUnlock({ sending = null; problem = "Unlock the phone to dismiss" }) {
                scope.launch {
                    val why = AgentCallCenter.dismiss(this@AgentCallActivity)
                    sending = null
                    problem = why
                }
            }
        }

        val canType = call.allowText || call.options.isEmpty()
        var typing by rememberSaveable(call.id) { mutableStateOf(call.options.isEmpty()) } // the answer field is open
        var speakTap by remember(call.id) { mutableIntStateOf(0) }
        var canSpeak by remember(call.id) { mutableStateOf(false) }
        val speakOn = call.speech && !call.id.startsWith("test:") // the PC writes it down; else this phone, if it can
        val primary = pick ?: call.options.firstOrNull()

        // The layout of the /agents page's call: everything above the dock scrolls (who, why, the question, its
        // details, every answer); the dock stays: Decline (red, always there), Type, Speak and the leading answer.
        Column(Modifier.fillMaxSize().background(c.bg).systemBarsPadding().imePadding()) {
            LazyColumn(Modifier.fillMaxWidth().weight(1f), contentPadding = PaddingValues(start = 24.dp, end = 24.dp, top = 24.dp, bottom = 16.dp)) {
                item("who") {
                    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally) {
                        Text(
                            AgentCalls.label(call), style = MaterialTheme.typography.labelLarge, color = tint,
                            modifier = Modifier.clip(PillShape).background(tint.copy(alpha = 0.14f)).padding(horizontal = 14.dp, vertical = 6.dp),
                        )
                        Spacer(Modifier.height(16.dp))
                        Avatar(tint, pulsing = a.ringing)
                        Spacer(Modifier.height(12.dp))
                        Text(call.agent.ifBlank { "An agent" }, style = MaterialTheme.typography.headlineMedium, color = c.text, textAlign = TextAlign.Center,
                            modifier = Modifier.semantics { heading() })
                        Text("on ${call.pcName.ifBlank { "your PC" }}", style = MaterialTheme.typography.bodyLarge, color = c.muted, textAlign = TextAlign.Center)
                        if (call.waiting > 0) { // one ring for the batch: the others follow once this one is answered
                            Spacer(Modifier.height(10.dp))
                            Text(
                                if (call.waiting == 1) "1 more agent is waiting" else "${call.waiting} more agents are waiting",
                                style = MaterialTheme.typography.labelLarge, color = c.text,
                                modifier = Modifier.clip(PillShape).background(c.surface).padding(horizontal = 12.dp, vertical = 6.dp),
                            )
                        }
                        Spacer(Modifier.height(20.dp))
                    }
                }
                if (shown.reason.isNotBlank()) item("reason") {
                    Row(Modifier.fillMaxWidth().padding(bottom = 16.dp).clip(CardShape).background(c.surface).padding(14.dp), verticalAlignment = Alignment.Top) {
                        Glyph(R.drawable.ic_alert, if (call.priority) c.danger else c.warn, 18.dp, Modifier.padding(top = 2.dp))
                        Spacer(Modifier.width(12.dp))
                        Text(shown.reason, style = MaterialTheme.typography.bodyMedium, color = c.text)
                    }
                }
                if (shown.where.isNotBlank() || shown.summary.isNotBlank() || shown.command.isNotBlank()) item("context") {
                    // The context card: where the agent works and what it wants to run (the folder's name, never its path).
                    Column(Modifier.fillMaxWidth().padding(bottom = 16.dp).clip(CardShape).background(c.surface).padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        if (shown.where.isNotBlank()) Text(shown.where, style = MaterialTheme.typography.labelLarge, color = c.muted)
                        if (shown.summary.isNotBlank()) Text(shown.summary, style = MaterialTheme.typography.bodyMedium, color = c.text)
                        if (shown.command.isNotBlank()) Text(shown.command, style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                            color = c.text, modifier = Modifier.fillMaxWidth().clip(CardShape).background(c.bg).padding(horizontal = 10.dp, vertical = 8.dp))
                    }
                }
                item("title") {
                    // Orbit keeps titles short (the rest leads the body); an older PC may still send a long one: smaller then.
                    Text(call.title, style = if (call.title.length > 70) MaterialTheme.typography.titleMedium else MaterialTheme.typography.headlineSmall,
                        color = c.text, modifier = Modifier.padding(bottom = 12.dp).semantics { heading() })
                }
                if (hidden) item("locked") {
                    Text("Unlock the phone to see the details.", style = MaterialTheme.typography.bodyMedium, color = c.muted)
                }
                markdownItems(blocks, emptyList()) { t ->
                    if (t is MdTarget.Url) runCatching { startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(t.href))) }
                }
                // Every answer, in the scroll: as many as the agent gave, at any font size.
                if (call.options.isNotEmpty()) item("answers") {
                    Column(Modifier.fillMaxWidth().padding(top = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text("Answers", style = MaterialTheme.typography.labelLarge, color = c.muted)
                        call.options.forEach { o ->
                            if (o == primary) PrimaryButton(o, { send(o) }, Modifier.fillMaxWidth(), enabled = sending == null, busy = sending == o)
                            else GhostButton(o, { send(o) }, Modifier.fillMaxWidth(), enabled = sending == null)
                        }
                    }
                }
                // Back to the agent's chat (not on a securely locked phone: it shows once unlocked, like the details).
                val back = openItem?.takeIf { !locked }
                if (back != null) item("open") {
                        Column(Modifier.fillMaxWidth().padding(top = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            back.msg.openApp?.let { o -> dev.orbit.app.ui.OpenAppButtons(o, back.pcName, opening) { openOnPc(back) } }
                        }
                }
            }
            // The dock: always on screen, above the keyboard.
            Column(
                Modifier.fillMaxWidth().background(c.bg).padding(start = 20.dp, end = 20.dp, top = 8.dp, bottom = 16.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Countdown(call, a.since, now)
                if (shown.fallback.isNotBlank()) Text( // the agent's safe default when nobody answers in time
                    "If there's no answer: ${shown.fallback}", style = MaterialTheme.typography.bodySmall, color = c.muted,
                    textAlign = TextAlign.Center, modifier = Modifier.fillMaxWidth(),
                )
                problem?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad, modifier = Modifier.semantics { liveRegion = LiveRegionMode.Assertive }) }
                if (canType && typing) NotesInput(
                    // Starting to type picks the call up: it stops ringing, so it isn't "missed" under the user's fingers.
                    text, { text = it; spoken = false; reader.stop(); if (a.ringing) AgentCallCenter.silence(this@AgentCallActivity) },
                    if (call.options.isEmpty()) "Type an answer" else "Type an answer instead", R.drawable.ic_edit, single = false, action = ImeAction.Default,
                    trailing = { IconBtn(R.drawable.ic_send, "Send the answer", { send(text) }, tint = c.text, enabled = text.isNotBlank() && sending == null) },
                )
                // Speak: listening, then what was heard goes in the answer field to check and edit before it's sent
                // (or, when it names an answer, that answer is highlighted). Its button is the dock's.
                SpeakAnswer(
                    call.pc, call.pcName.ifBlank { "your PC" }, call.id, speakOn, call.options, canType, enabled = sending == null,
                    onPickUp = { AgentCallCenter.silence(this@AgentCallActivity) },
                    onHeard = { o ->
                        pick = (o as? AgentSpeech.Outcome.Pick)?.option
                        val heard = when (o) { is AgentSpeech.Outcome.Text -> o.text; is AgentSpeech.Outcome.Pick -> o.heard; else -> null }
                        if (heard != null && canType) { text = heard; typing = true }
                        spoken = heard != null
                    },
                    start = speakTap, button = false, onAvailable = { canSpeak = it },
                    onYesSend = if (readOn && !tapOnly) ({ send(pick ?: text) }) else null, awaiting = spoken && sending == null,
                )
                if (spoken && readOn && tapOnly) Text("Approving this needs a tap.", style = MaterialTheme.typography.bodySmall, color = c.muted)
                if (readOn) {
                    voice.problem?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite }) }
                    if (answered != key) GhostButton("Answer and listen", { AgentCallCenter.silence(this@AgentCallActivity); answered = key },
                        Modifier.fillMaxWidth(), icon = R.drawable.ic_headphones, enabled = sending == null)
                    else Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (voice.reading) GhostButton("Stop reading", { reader.stop() }, Modifier.weight(1f), icon = R.drawable.ic_pause)
                        else GhostButton("Read again", { read() }, Modifier.weight(1f), icon = R.drawable.ic_play, enabled = sending == null)
                        GhostButton(if (voice.speaker) "Speaker off" else "Speaker", {
                            val waited = voice.problem == AgentCallVoice.NO_EARPIECE
                            reader.setSpeaker(!voice.speaker)
                            if (waited) read()
                        }, Modifier.weight(1f), icon = R.drawable.ic_speaker)
                    }
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly, verticalAlignment = Alignment.Top) {
                    DockButton(R.drawable.ic_close, if (sending == "") "Declining…" else "Decline", c.danger, androidx.compose.ui.graphics.Color.White,
                        enabled = sending == null, onClick = ::dismiss)
                    if (canType && call.options.isNotEmpty()) DockButton(R.drawable.ic_keyboard, if (typing) "Hide" else "Type", c.surface, c.text,
                        enabled = sending == null, selected = typing) { typing = !typing; if (a.ringing) AgentCallCenter.silence(this@AgentCallActivity) }
                    if (canSpeak) DockButton(R.drawable.ic_mic, "Speak", c.surface, c.text, enabled = sending == null) { reader.stop(); speakTap++ }
                    if (a.ringing) DockButton(R.drawable.ic_bell_off, "Mute", c.surface, c.text) { AgentCallCenter.silence(this@AgentCallActivity) }
                    if (primary != null) DockButton(R.drawable.ic_check, primary, c.live, c.bg, enabled = sending == null) { send(primary) }
                }
            }
        }
    }

    /** One of the dock's round buttons, with its label under it (like a phone call's). */
    @Composable
    private fun DockButton(
        icon: Int, label: String, bg: androidx.compose.ui.graphics.Color, fg: androidx.compose.ui.graphics.Color,
        enabled: Boolean = true, selected: Boolean = false, onClick: () -> Unit,
    ) {
        val c = Orbit.colors
        Column(Modifier.width(76.dp), horizontalAlignment = Alignment.CenterHorizontally) {
            Box(
                Modifier.size(60.dp).clip(CircleShape).background(if (selected) c.text else bg)
                    .clickable(enabled = enabled, role = Role.Button, onClickLabel = label, onClick = onClick)
                    .graphicsLayer { alpha = if (enabled) 1f else 0.5f },
                contentAlignment = Alignment.Center,
            ) { Glyph(icon, if (selected) c.bg else fg, 26.dp) }
            Spacer(Modifier.height(6.dp))
            Text(label, style = MaterialTheme.typography.labelMedium, color = c.text, textAlign = TextAlign.Center, maxLines = 2,
                overflow = TextOverflow.Ellipsis)
        }
    }

    @Composable
    private fun Countdown(call: AgentCallBody, since: Instant, now: Instant) {
        val c = Orbit.colors
        val until = call.expiresAt ?: return
        val left = AgentMsgs.countdown(until, now) ?: return
        val all = Duration.between(since, until).toMillis().coerceAtLeast(1)
        val share = (Duration.between(now, until).toMillis().toFloat() / all).coerceIn(0f, 1f)
        Column(Modifier.fillMaxWidth().semantics(mergeDescendants = true) { contentDescription = "Time to answer: $left" }, horizontalAlignment = Alignment.CenterHorizontally) {
            Text(left, style = MaterialTheme.typography.labelLarge.merge(Tabular), color = if (share < 0.15f) c.bad else c.muted)
            Spacer(Modifier.height(6.dp))
            LinearProgressIndicator({ share }, Modifier.fillMaxWidth().height(3.dp), color = if (share < 0.15f) c.bad else c.muted, trackColor = c.line,
                strokeCap = StrokeCap.Round, gapSize = 0.dp, drawStopIndicator = {})
        }
    }

    /** The caller: a glyph in a circle, with a slow ring breathing around it while the call rings (not with reduced motion). */
    @Composable
    private fun Avatar(tint: androidx.compose.ui.graphics.Color, pulsing: Boolean) {
        val c = Orbit.colors
        Box(Modifier.size(132.dp), contentAlignment = Alignment.Center) {
            if (pulsing && !Orbit.reducedMotion) {
                val t = rememberInfiniteTransition(label = "call")
                val p by t.animateFloat(0f, 1f, infiniteRepeatable(tween(1600), RepeatMode.Restart), label = "pulse")
                Box(Modifier.size(96.dp).graphicsLayer { scaleX = 1f + p * 0.38f; scaleY = 1f + p * 0.38f; alpha = (1f - p) * 0.45f }.clip(CircleShape).background(tint))
            }
            Box(Modifier.size(96.dp).clip(CircleShape).background(c.surface), contentAlignment = Alignment.Center) { Glyph(R.drawable.ic_sparkles, tint, 40.dp) }
        }
    }
}
