// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.Manifest
import android.app.KeyguardManager
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.view.KeyEvent
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.app.data.OrbitSettings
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
import dev.orbit.app.ui.TextBtn
import dev.orbit.shared.AgentCalls
import dev.orbit.shared.AgentSpeech
import dev.orbit.shared.LiveCallView
import dev.orbit.shared.LiveCalls
import dev.orbit.shared.LiveCalls.Phase
import dev.orbit.shared.LiveCalls.Silence
import dev.orbit.shared.LiveLine
import dev.orbit.shared.Unsent
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.map

/**
 * A live call with an agent (docs/PROTOCOL.md "Live calls"), full screen like [AgentCallActivity] and over the lock
 * screen: who calls and why with Answer, Text instead and Decline; then what both sides said, what the agent does now,
 * the words being heard, the answers it offers, a text field at any time, mute, speaker and Hang up. The call is
 * [LiveCallCenter]'s and goes on when this screen closes. On a securely locked phone it shows who calls and the topic
 * only; answering, and everything that was said, wait for the unlock.
 */
class LiveCallActivity : ComponentActivity() {
    private val ui get() = LiveCallCenter.ui.value
    /** "Answer" was tapped on the notification: answered once this screen is in front. */
    private var answerNow = false
    /** What the user wants to do once the microphone is allowed; null = nothing is asked. */
    private var askFor by mutableStateOf<(() -> Unit)?>(null)
    /** Android didn't ask: the user said no for good. */
    private var denied by mutableStateOf(false)
    private var problem by mutableStateOf<String?>(null)

    private val askMic = registerForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
        denied = !ok
        val then = askFor
        askFor = null
        then?.invoke() // without the microphone the call is joined as text, and says why
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        window.decorView.filterTouchesWhenObscured = true
        if (Build.VERSION.SDK_INT >= 27) { setShowWhenLocked(true); setTurnScreenOn(true) }
        else @Suppress("DEPRECATION") window.addFlags(WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED or WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON)
        openFrom(intent, fresh = savedInstanceState == null)
        if (ui == null) { finish(); return }
        setContent {
            OrbitTheme {
                val now by LiveCallCenter.ui.collectAsState()
                LaunchedEffect(now == null) { if (now == null) finish() }
                // The user hung up or declined here: nothing left to look at.
                LaunchedEffect(now?.over, now?.state?.end) { if (now?.over == true && now?.state?.end == "user") finish() }
                val ringing = now?.state?.phase == Phase.Ringing
                LaunchedEffect(ringing) {
                    if (ringing) window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON) else window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
                }
                // The last call keeps showing while the screen closes.
                val shown = remember { arrayOfNulls<LiveCallCenter.Ui>(1) }
                now?.let { shown[0] = it }
                shown[0]?.let { Screen(it) }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        openFrom(intent, fresh = true)
    }

    private fun openFrom(i: Intent?, fresh: Boolean) {
        val id = i?.getStringExtra(LiveCallCenter.EXTRA_ID)
        val pc = i?.getStringExtra(LiveCallCenter.EXTRA_PC)
        if (id.isNullOrBlank() || pc.isNullOrBlank()) return
        fun s(k: String) = i.getStringExtra(k).orEmpty()
        val mine = LiveCallCenter.open(this, pc, s(LiveCallCenter.EXTRA_PC_NAME), id, s(LiveCallCenter.EXTRA_MSG), s(LiveCallCenter.EXTRA_AGENT), s(LiveCallCenter.EXTRA_TOPIC))
        if (!mine) AgentInbox.toast(this, "Hang up the call you are in first")
        else if (fresh && i.getBooleanExtra(LiveCallCenter.EXTRA_ANSWERED, false)) {
            answerNow = true
            i.removeExtra(LiveCallCenter.EXTRA_ANSWERED)
        }
    }

    override fun onStart() {
        super.onStart()
        // A call that wasn't joined is let go while this screen is away: it is looked up again.
        if (ui == null) openFrom(intent, fresh = false)
        LiveCallCenter.screen(true)
    }

    override fun onResume() {
        super.onResume()
        // The microphone service may only start while this screen is in front.
        if (answerNow) { answerNow = false; if (ui?.state?.joined == false) answer() }
    }

    override fun onStop() {
        LiveCallCenter.screen(false)
        super.onStop()
    }

    override fun onDestroy() {
        if (isFinishing) LiveCallCenter.closed()
        super.onDestroy()
    }

    /** Touching the screen, or a volume key, stops the ringing, as on a phone call; the call stays. */
    override fun onUserInteraction() {
        super.onUserInteraction()
        if (ringsHere()) AgentCallCenter.silence(this)
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if ((keyCode == KeyEvent.KEYCODE_VOLUME_DOWN || keyCode == KeyEvent.KEYCODE_VOLUME_UP) && ringsHere()) {
            AgentCallCenter.silence(this)
            return true
        }
        return super.onKeyDown(keyCode, event)
    }

    private fun ringsHere(): Boolean = AgentCallCenter.active.value?.let { it.ringing && it.call.live != null } == true

    private fun lockedSecurely(): Boolean {
        val km = getSystemService(KeyguardManager::class.java) ?: return false
        return AgentCalls.needsUnlock(km.isKeyguardLocked, km.isDeviceSecure)
    }

    /** Runs [then] at once on a phone that isn't locked ([any]: with a PIN), else after Android's unlock. */
    private fun afterUnlock(any: Boolean = false, then: () -> Unit) {
        problem = null
        val km = getSystemService(KeyguardManager::class.java)
        if (km == null || !(if (any) km.isKeyguardLocked else lockedSecurely())) return then()
        val no = "Unlock the phone first"
        km.requestDismissKeyguard(this, object : KeyguardManager.KeyguardDismissCallback() {
            override fun onDismissSucceeded() = then()
            override fun onDismissCancelled() { problem = no }
            override fun onDismissError() { problem = no }
        })
    }

    /** [then] once the microphone may be used: what it is for is said before Android asks. */
    private fun withMic(then: () -> Unit) = afterUnlock {
        // Nothing to ask for when the call can't be a voice call anyway.
        val u = ui
        val never = u == null || u.state.silence != Silence.Loud || u.state.quietHours ||
            (u.view != null && LiveTalk.cant(this, u.view.speech) == LiveCalls.NoVoice.NoRecognizer)
        if (never || LiveTalk.micGranted(this)) then() else askFor = then
    }

    private fun answer() = withMic { LiveCallCenter.answer(true) }
    private fun talk() = withMic { LiveCallCenter.toVoice() }

    // ---- the screen ----

    @Composable
    private fun Screen(u: LiveCallCenter.Ui) {
        val c = Orbit.colors
        val locked by produceState(lockedSecurely()) { while (true) { delay(500); value = lockedSecurely() } }
        val readOn by remember { OrbitSettings.get(this@LiveCallActivity).data.map { it.readAgentCalls } }.collectAsState(true)
        BoxWithConstraints(Modifier.fillMaxSize().background(c.bg).systemBarsPadding().imePadding()) {
            val wide = maxWidth > maxHeight && maxWidth >= 560.dp
            when {
                !u.state.joined && !u.over -> Incoming(u, locked, wide)
                wide -> Row(Modifier.fillMaxSize()) {
                    Column(Modifier.weight(0.42f).fillMaxHeight().verticalScroll(rememberScrollState()).padding(vertical = 8.dp)) {
                        Header(u, locked)
                        Notices(u, readOn)
                        Dock(u)
                    }
                    Column(Modifier.weight(0.58f).fillMaxHeight()) {
                        if (locked) Locked(Modifier.weight(1f)) else { Transcript(u, Modifier.weight(1f)); Bottom(u) }
                    }
                }
                else -> Column(Modifier.fillMaxSize()) {
                    Header(u, locked)
                    if (locked) Locked(Modifier.weight(1f)) else Transcript(u, Modifier.weight(1f))
                    Notices(u, readOn)
                    if (!locked) Bottom(u)
                    Dock(u)
                }
            }
        }
    }

    /** Before it is joined: who calls, from where, about what, and the three ways to take it. */
    @Composable
    private fun Incoming(u: LiveCallCenter.Ui, locked: Boolean, wide: Boolean) {
        val c = Orbit.colors
        val rings = u.state.phase == Phase.Ringing
        val loud = u.state.silence == Silence.Loud
        val voice = loud && !u.state.quietHours
        val v = u.view
        val who: @Composable () -> Unit = {
            Column(Modifier.fillMaxWidth().padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                Text(
                    when { rings -> "Live call"; v != null && v.state != LiveCallView.RINGING -> "Call in progress"; else -> "Wants to talk" },
                    style = MaterialTheme.typography.labelLarge, color = c.live,
                    modifier = Modifier.clip(PillShape).background(c.live.copy(alpha = 0.14f)).padding(horizontal = 14.dp, vertical = 6.dp),
                )
                Spacer(Modifier.height(16.dp))
                Avatar(96, pulsing = rings)
                Spacer(Modifier.height(12.dp))
                Text(u.who, style = MaterialTheme.typography.headlineMedium, color = c.text, textAlign = TextAlign.Center, modifier = Modifier.semantics { heading() })
                Text("on ${u.pcName.ifBlank { "your PC" }}", style = MaterialTheme.typography.bodyLarge, color = c.muted, textAlign = TextAlign.Center)
                Spacer(Modifier.height(20.dp))
                Text(u.topic, style = MaterialTheme.typography.headlineSmall, color = c.text, textAlign = TextAlign.Center)
                if (!locked && v != null) {
                    if (v.where.isNotBlank()) Text(v.where, style = MaterialTheme.typography.labelLarge, color = c.muted, textAlign = TextAlign.Center, modifier = Modifier.padding(top = 8.dp))
                    if (v.reason.isNotBlank()) Text(v.reason, style = MaterialTheme.typography.bodyMedium, color = c.muted, textAlign = TextAlign.Center, modifier = Modifier.padding(top = 8.dp))
                    val opening = v.lines.lastOrNull { it.agent }?.text.orEmpty()
                    if (opening.isNotBlank() && opening != u.topic) Text(opening, style = MaterialTheme.typography.bodyLarge, color = c.text,
                        modifier = Modifier.padding(top = 16.dp).fillMaxWidth().clip(CardShape).background(c.surface).padding(14.dp))
                }
            }
        }
        val take: @Composable () -> Unit = {
            Column(Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, top = 8.dp, bottom = 16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                if (!loud) Note(u.state.silence.text, c.muted)
                else if (!voice) Note(LiveCalls.NoVoice.QuietHours.text, c.muted)
                u.state.notice?.let { Note(it, c.bad) }
                (problem ?: u.problem)?.let { Note(it, c.bad) }
                if (askFor != null) MicCard()
                else {
                    if (voice) PrimaryButton(if (rings) "Answer" else "Talk", ::answer, Modifier.fillMaxWidth(), icon = R.drawable.ic_phone)
                    val text = { afterUnlock { LiveCallCenter.answer(false) } }
                    if (voice) GhostButton("Text instead", text, Modifier.fillMaxWidth(), icon = R.drawable.ic_keyboard)
                    else PrimaryButton("Open the chat", text, Modifier.fillMaxWidth(), icon = R.drawable.ic_keyboard)
                    GhostButton(if (v != null && v.state != LiveCallView.RINGING && v.joined.isNotBlank()) "End the call" else "Decline",
                        { afterUnlock { LiveCallCenter.hangUp() } }, Modifier.fillMaxWidth(), icon = R.drawable.ic_close, danger = true)
                }
            }
        }
        if (wide) Row(Modifier.fillMaxSize(), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.weight(1f).verticalScroll(rememberScrollState())) { who() }
            Box(Modifier.weight(1f).verticalScroll(rememberScrollState())) { take() }
        } else Column(Modifier.fillMaxSize()) {
            Box(Modifier.weight(1f).verticalScroll(rememberScrollState())) { who() }
            Box(Modifier.heightIn(max = 420.dp).verticalScroll(rememberScrollState())) { take() }
        }
    }

    /** What the microphone is for, before Android asks. */
    @Composable
    private fun MicCard() {
        val c = Orbit.colors
        val onDevice = remember { AnswerSpeaker.onDeviceAvailable(this) }
        Column(Modifier.fillMaxWidth().clip(CardShape).background(c.surface).padding(14.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Glyph(R.drawable.ic_mic, c.text, 18.dp)
                Spacer(Modifier.width(10.dp))
                Text("Talk with the agent", style = MaterialTheme.typography.titleSmall, color = c.text)
            }
            Spacer(Modifier.height(6.dp))
            Text(
                "During the call the microphone stays on until you mute it or hang up. " +
                    (if (onDevice) "This phone writes down what you say, without the internet, and sends the text to ${pcName()}."
                    else "What you say goes to ${pcName()}, which writes it down.") +
                    " It goes out when you pause, without a tap. The sound isn’t kept.",
                style = MaterialTheme.typography.bodySmall, color = c.muted,
            )
            FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                TextBtn("Text instead", { askFor = null; if (ui?.state?.joined == false) LiveCallCenter.answer(false) }, c.muted)
                // Android's prompt doesn't show over the lock screen.
                TextBtn("Allow the microphone", { afterUnlock(any = true) { askMic.launch(Manifest.permission.RECORD_AUDIO) } })
            }
        }
    }

    private fun pcName() = ui?.pcName?.ifBlank { null } ?: "your PC"

    /** Who, how the call stands and how long it lasts; what the agent does now; an approval that waits for a tap. */
    @Composable
    private fun Header(u: LiveCallCenter.Ui, locked: Boolean) {
        val c = Orbit.colors
        val seconds by produceState(0L, u.joinedAt, u.over) {
            while (!u.over && u.joinedAt > 0) { value = (System.currentTimeMillis() - u.joinedAt).coerceAtLeast(0); delay(1000) }
        }
        val stands = when {
            u.over -> LiveCalls.endText(u.state.end, u.agent)
            u.ending -> "Ending the call…"
            !u.online -> "${pcName()} isn’t in reach. Trying again…"
            u.state.phase == Phase.Paused -> "Paused"
            u.state.phase == Phase.Voice && !u.state.settled -> "Connecting…"
            u.state.phase == Phase.Voice -> "On ${pcName()}"
            else -> "Text chat · ${pcName()}"
        }
        Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 10.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Avatar(44, pulsing = u.speaking)
                Spacer(Modifier.width(12.dp))
                Column(Modifier.weight(1f)) {
                    Text(u.who, style = MaterialTheme.typography.titleLarge, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.semantics { heading() })
                    Text(stands, style = MaterialTheme.typography.bodySmall, color = if (!u.online && !u.over) c.warn else c.muted,
                        modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
                }
                if (!u.over && u.joinedAt > 0) Text(AgentSpeech.clock(seconds), style = MaterialTheme.typography.labelLarge.merge(Tabular), color = c.muted)
            }
            Text(u.topic, style = MaterialTheme.typography.bodyMedium, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = 8.dp))
            val doing = LiveCalls.doingText(u.view?.doing)
            if (!locked && !u.over && doing != null) Row(Modifier.padding(top = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                Glyph(R.drawable.ic_terminal, c.muted, 14.dp)
                Spacer(Modifier.width(8.dp))
                Text(doing, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 2, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.semantics { contentDescription = "The agent now: $doing" })
            }
            val wait = u.view?.pending?.takeIf { it.id.isNotBlank() && !u.over }
            if (!locked && wait != null) Row(
                Modifier.fillMaxWidth().padding(top = 10.dp).clip(CardShape).background(c.surface)
                    .clickable(role = Role.Button, onClickLabel = "Open the approval") { afterUnlock(any = true) { runCatching { AgentInbox.openIntent(this@LiveCallActivity, "${u.pc}/${wait.id}").send() } } }
                    .heightIn(min = 48.dp).padding(horizontal = 14.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Glyph(R.drawable.ic_alert, c.warn, 18.dp)
                Spacer(Modifier.width(12.dp))
                Column(Modifier.weight(1f)) {
                    Text("Needs your tap", style = MaterialTheme.typography.labelLarge, color = c.warn)
                    Text(wait.title, style = MaterialTheme.typography.bodyMedium, color = c.text, maxLines = 3, overflow = TextOverflow.Ellipsis)
                }
                Glyph(R.drawable.ic_chevron_right, c.muted, 18.dp)
            }
        }
    }

    @Composable
    private fun Locked(modifier: Modifier) {
        Column(modifier.fillMaxWidth().padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center) {
            Text("Unlock the phone to see and write in the call.", style = MaterialTheme.typography.bodyMedium, color = Orbit.colors.muted, textAlign = TextAlign.Center)
            TextBtn("Unlock", { afterUnlock {} })
        }
    }

    /** Both sides' lines, following the newest one unless the user scrolled up. */
    @Composable
    private fun Transcript(u: LiveCallCenter.Ui, modifier: Modifier) {
        val c = Orbit.colors
        val lines = u.view?.lines.orEmpty()
        val list = rememberLazyListState()
        val count = lines.size + u.unsent.size + if (u.hearing.isNotEmpty()) 1 else 0
        val atEnd by remember { derivedStateOf { !list.canScrollForward } }
        var follow by remember { mutableStateOf(true) }
        LaunchedEffect(list.isScrollInProgress) { if (!list.isScrollInProgress) follow = atEnd }
        LaunchedEffect(count, u.hearing) { if (follow && count > 0) list.scrollToItem(count - 1, Int.MAX_VALUE / 2) }
        if (count == 0) {
            Box(modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                Text(if (u.over) "Nothing was said" else "Say or write something", style = MaterialTheme.typography.bodyMedium, color = c.muted)
            }
            return
        }
        LazyColumn(modifier.fillMaxWidth(), list, contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            items(lines, key = { "l${it.seq}" }) { l -> Line(l, u, newest = l === lines.last()) }
            items(u.unsent, key = { "u${it.cid}" }) { UnsentLine(it) }
            if (u.hearing.isNotEmpty()) item("hearing") {
                Bubble(mine = true, u.hearing, "Listening", "You are saying: ${u.hearing}", faint = true)
            }
        }
    }

    @Composable
    private fun Line(l: LiveLine, u: LiveCallCenter.Ui, newest: Boolean) {
        val note = when {
            l.agent -> ""
            l.heard -> listOf(l.by.takeIf { it.isNotBlank() }, "heard").filterNotNull().joinToString(" · ")
            else -> listOf(l.by.takeIf { it.isNotBlank() }, "sent").filterNotNull().joinToString(" · ")
        }
        Bubble(mine = !l.agent, l.text, note, "${if (l.agent) u.who else "You"}: ${l.text}", announce = newest && l.agent && !u.talking)
    }

    /** A line on its way; one that was refused can be taken back into the text field. */
    @Composable
    private fun UnsentLine(l: Unsent) {
        val problem = l.problem
        Bubble(mine = true, l.text, if (problem != null) "$problem. Tap to edit it" else if (l.seq > 0) "sent" else "Sending…", "You: ${l.text}", faint = problem == null && l.seq == 0,
            bad = problem != null, onClick = if (problem == null) null else ({ draft = l.text; typing = true; LiveCallCenter.drop(l.cid) }))
    }

    @Composable
    private fun Bubble(mine: Boolean, text: String, note: String, said: String, faint: Boolean = false, bad: Boolean = false, announce: Boolean = false, onClick: (() -> Unit)? = null) {
        val c = Orbit.colors
        Column(
            Modifier.fillMaxWidth().then(if (onClick != null) Modifier.clickable(role = Role.Button, onClick = onClick) else Modifier)
                .semantics(mergeDescendants = true) { contentDescription = if (note.isEmpty()) said else "$said, $note"; if (announce) liveRegion = LiveRegionMode.Polite },
            horizontalAlignment = if (mine) Alignment.End else Alignment.Start,
        ) {
            Text(text, style = MaterialTheme.typography.bodyLarge, color = if (faint) c.muted else c.text,
                modifier = Modifier.padding(start = if (mine) 32.dp else 0.dp, end = if (mine) 0.dp else 32.dp).widthIn(max = 520.dp).clip(CardShape)
                    .background(if (mine) c.raised else c.surface).padding(horizontal = 14.dp, vertical = 10.dp))
            if (note.isNotEmpty()) Text(note, style = MaterialTheme.typography.labelSmall, color = if (bad) c.bad else c.faint, modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp))
        }
    }

    @Composable
    private fun Note(text: String, color: Color) = Text(text, style = MaterialTheme.typography.bodySmall, color = color, textAlign = TextAlign.Center,
        modifier = Modifier.fillMaxWidth().padding(horizontal = 20.dp).semantics { liveRegion = LiveRegionMode.Polite })

    /** Why the call is as it is now, and who speaks. */
    @Composable
    private fun Notices(u: LiveCallCenter.Ui, readOn: Boolean) {
        val c = Orbit.colors
        Column(Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            if (!u.over) u.state.notice?.let { Note(it, c.warn) }
            (problem ?: u.problem)?.takeIf { it != u.state.notice }?.let { Note(it, c.bad) }
            if (askFor != null) Box(Modifier.padding(horizontal = 16.dp)) { MicCard() }
            if (denied && !LiveTalk.micGranted(this@LiveCallActivity) && !u.over) Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center) {
                TextBtn("Allow it in Android settings", {
                    afterUnlock(any = true) {
                        runCatching { startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", packageName, null))) }
                    }
                })
            }
            if (u.state.phase == Phase.Voice && !u.ending) {
                val t = when {
                    u.speaking -> if (u.muted) "${u.who} is speaking · you are muted" else "${u.who} is speaking · talk to interrupt"
                    u.muted -> "You are muted"
                    u.hearing.isNotEmpty() -> "Listening to you…"
                    u.listening -> if (readOn) "Listening" else "Listening · the agent’s lines aren’t read aloud (Settings)"
                    else -> "Getting ready to listen…"
                }
                Row(Modifier.fillMaxWidth().padding(horizontal = 20.dp), horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) {
                    Glyph(if (u.speaking) R.drawable.ic_speaker else if (u.muted) R.drawable.ic_mute else R.drawable.ic_mic, if (u.listening || u.speaking) c.live else c.muted, 16.dp)
                    Spacer(Modifier.width(8.dp))
                    Text(t, style = MaterialTheme.typography.labelLarge, color = c.muted)
                }
            }
        }
    }

    private var draft by mutableStateOf("")
    private var typing by mutableStateOf(false)

    /** The answers the agent offers, and the text field. */
    @Composable
    private fun Bottom(u: LiveCallCenter.Ui) {
        val c = Orbit.colors
        if (u.over || u.ending) return
        // After a tap the answers go at once, before the PC shows the line.
        val options = if (u.unsent.any { it.problem == null }) emptyList() else LiveCalls.options(u.view)
        Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            if (options.isNotEmpty()) FlowRow(
                Modifier.fillMaxWidth().heightIn(max = 180.dp).verticalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(4.dp),
            ) { options.forEach { o -> GhostButton(o, { afterUnlock { LiveCallCenter.say(o) } }) } }
            if (typing || !u.talking) {
                fun send() { val t = draft; if (t.isNotBlank()) afterUnlock { LiveCallCenter.say(t); draft = "" } }
                NotesInput(draft, { draft = it }, "Write to ${u.who}", R.drawable.ic_edit, single = false, action = ImeAction.Default,
                    trailing = { IconBtn(R.drawable.ic_send, "Send", ::send, tint = c.text, enabled = draft.isNotBlank()) })
            }
        }
    }

    @Composable
    private fun Dock(u: LiveCallCenter.Ui) {
        val c = Orbit.colors
        FlowRow(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, top = 8.dp, bottom = 14.dp), horizontalArrangement = Arrangement.SpaceEvenly,
            verticalArrangement = Arrangement.spacedBy(8.dp)) {
            if (u.over) { DockButton(R.drawable.ic_close, "Close", c.surface, c.text) { finish() }; return@FlowRow }
            if (u.talking) {
                DockButton(if (u.muted) R.drawable.ic_mute else R.drawable.ic_mic, if (u.muted) "Unmute" else "Mute", c.surface, c.text, selected = u.muted,
                    state = if (u.muted) "Microphone off" else "Microphone on") { LiveCallCenter.mute(!u.muted) }
                DockButton(R.drawable.ic_speaker, "Speaker", c.surface, c.text, selected = u.speaker, state = if (u.speaker) "On" else "Off") { LiveCallCenter.speaker(!u.speaker) }
                DockButton(R.drawable.ic_keyboard, if (typing) "Hide" else "Type", c.surface, c.text, selected = typing) { afterUnlock { typing = !typing } }
                DockButton(R.drawable.ic_notes, "Text only", c.surface, c.text) { LiveCallCenter.toText() }
            } else DockButton(R.drawable.ic_mic, "Talk", if (u.state.canTalk) c.live else c.surface, if (u.state.canTalk) c.bg else c.muted,
                state = if (u.state.canTalk) null else u.state.silence.text.ifEmpty { LiveCalls.NoVoice.QuietHours.text }, onClick = ::talk)
            DockButton(R.drawable.ic_phone, if (u.talking) "Hang up" else "End", c.danger, Color.White, enabled = !u.ending) { LiveCallCenter.hangUp() }
        }
    }

    /** One of the dock's round buttons, with its label under it (like a phone call's). */
    @Composable
    private fun DockButton(
        icon: Int, label: String, bg: Color, fg: Color, enabled: Boolean = true, selected: Boolean = false, state: String? = null, onClick: () -> Unit,
    ) {
        val c = Orbit.colors
        Column(
            Modifier.width(68.dp).clickable(enabled = enabled, role = Role.Button, onClickLabel = label, onClick = onClick)
                .semantics(mergeDescendants = true) { state?.let { stateDescription = it } },
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Box(Modifier.size(56.dp).clip(CircleShape).background(if (selected) c.text else bg).graphicsLayer { alpha = if (enabled) 1f else 0.5f },
                contentAlignment = Alignment.Center) { Glyph(icon, if (selected) c.bg else fg, 24.dp) }
            Spacer(Modifier.height(6.dp))
            Text(label, style = MaterialTheme.typography.labelMedium, color = c.text, textAlign = TextAlign.Center, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
    }

    /** The agent: a glyph in a circle, with a slow ring around it while it rings or speaks (not with reduced motion). */
    @Composable
    private fun Avatar(size: Int, pulsing: Boolean) {
        val c = Orbit.colors
        Box(Modifier.size((size * 1.35f).dp), contentAlignment = Alignment.Center) {
            if (pulsing && !Orbit.reducedMotion) {
                val t = rememberInfiniteTransition(label = "live")
                val p by t.animateFloat(0f, 1f, infiniteRepeatable(tween(1600), RepeatMode.Restart), label = "pulse")
                Box(Modifier.size(size.dp).graphicsLayer { scaleX = 1f + p * 0.35f; scaleY = 1f + p * 0.35f; alpha = (1f - p) * 0.45f }.clip(CircleShape).background(c.live))
            }
            Box(Modifier.size(size.dp).clip(CircleShape).background(c.surface), contentAlignment = Alignment.Center) { Glyph(R.drawable.ic_sparkles, c.live, (size * 0.42f).dp) }
        }
    }
}
