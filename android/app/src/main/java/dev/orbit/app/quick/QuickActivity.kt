// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.quick

import android.content.Context
import android.content.Intent
import android.os.Bundle
import androidx.activity.compose.setContent
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.lifecycleScope
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.QuickOutcome
import dev.orbit.app.lock.AppLock
import dev.orbit.app.share.ClipboardActivity
import dev.orbit.app.ui.Glyph
import dev.orbit.app.ui.HoldSurface
import dev.orbit.app.ui.MainActivity
import dev.orbit.app.ui.Orbit
import dev.orbit.app.ui.OrbitTheme
import dev.orbit.app.ui.Panel
import dev.orbit.app.ui.PrimaryButton
import dev.orbit.app.ui.ScreenActivity
import dev.orbit.app.ui.TextBtn
import dev.orbit.shared.Actions
import dev.orbit.shared.Quick
import dev.orbit.shared.QuickAction
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * Runs one quick action from outside the app UI (app shortcuts, Quick Settings tiles, Quick widget pins): app-lock
 * auth when "Also for power actions" covers it, hold-to-confirm where it can't be undone, Undo for shutdown/restart,
 * and the result in a small card. Not exported: only Orbit's own shortcuts, tiles and widgets start it.
 */
class QuickActivity : FragmentActivity() {
    private sealed interface Phase {
        data object Resolving : Phase
        data object Ready : Phase
        data object Running : Phase
        data class Done(val r: QuickOutcome) : Phase
        data class Missing(val why: String) : Phase
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val raw = intent.getStringExtra(EXTRA_QUICK)
        if (raw.isNullOrBlank()) return finish()
        setContent { OrbitTheme { Card(raw) } }
    }

    @Composable
    private fun Card(raw: String) {
        val c = Orbit.colors
        val repo = remember { OrbitRepository.get(this) }
        var q by remember { mutableStateOf<QuickAction?>(null) }
        var phase by remember { mutableStateOf<Phase>(Phase.Resolving) }
        val st by repo.state.collectAsState()
        val info = q?.let { Quick.describe(it, st.devices, st.scenes) }

        fun start(action: QuickAction) {
            if (phase == Phase.Running) return
            val run = {
                phase = Phase.Running
                // The send outlives this window (closing it doesn't cancel).
                scope.launch {
                    val r = repo.runQuick(action)
                    withContext(Dispatchers.Main) { phase = Phase.Done(r) }
                }
            }
            lifecycleScope.launch {
                val s = repo.settings.snapshot()
                if (AppLock.needsQuickAuth(this@QuickActivity, s, action, repo.state.value.scenes)) {
                    val name = Quick.describe(action, repo.state.value.devices, repo.state.value.scenes).name
                    AppLock.authenticate(this@QuickActivity, "$name?", "Confirm it's you") { ok -> if (ok) run() else finish() }
                } else run()
            }
        }

        LaunchedEffect(raw) {
            // Turn Orbit off: a shortcut, tile or widget pin says so instead of acting.
            if (dev.orbit.shared.OrbitOff.off) { phase = Phase.Missing("${dev.orbit.shared.OrbitOff.MESSAGE}."); return@LaunchedEffect }
            val a = repo.resolveQuick(raw)
            q = a
            when {
                a == null -> phase = Phase.Missing(missingText(raw))
                a is QuickAction.SendClipboard -> { startActivity(ClipboardActivity.intent(this@QuickActivity)); finish() }
                a is QuickAction.OnDevice && Actions.isScreen(a.action) -> {
                    // Screen control: auth (when covered) then the viewer.
                    val s = repo.settings.snapshot()
                    val open = {
                        startActivity(ScreenActivity.intent(this@QuickActivity, a.deviceId, a.action == Actions.TOUCHPAD))
                        finish()
                    }
                    if (AppLock.needsActionAuth(this@QuickActivity, s, a.action)) {
                        AppLock.authenticate(this@QuickActivity, Actions.confirmText(a.action, repo.state.value.device(a.deviceId)?.name ?: "PC"), "Confirm it's you") { ok ->
                            if (ok) open() else finish()
                        }
                    } else open()
                }
                else -> {
                    phase = Phase.Ready
                    if (!Quick.describe(a, repo.state.value.devices, repo.state.value.scenes).hold) start(a)
                }
            }
        }
        LaunchedEffect(phase) {
            val p = phase
            if (p is Phase.Done) {
                delay(if (p.r.undo.isNotEmpty()) Actions.UNDO_WINDOW_MS else if (p.r.ok) 1500 else 4000)
                finish()
            }
        }

        Box(
            Modifier.fillMaxSize().background(Color.Black.copy(alpha = if (c.isDark) 0.5f else 0.25f))
                .clickable(remember { MutableInteractionSource() }, null) { finish() },
            contentAlignment = Alignment.BottomCenter,
        ) {
            Panel(Modifier.navigationBarsPadding().padding(12.dp).clickable(remember { MutableInteractionSource() }, null) { }) {
                Column(Modifier.fillMaxWidth().padding(16.dp).semantics { liveRegion = LiveRegionMode.Polite }) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Glyph(info?.iconRes ?: R.drawable.ic_orbit, if (info?.destructive == true) c.danger else c.text, 20.dp)
                        Spacer(Modifier.width(12.dp))
                        Text(info?.name ?: "Orbithread", style = MaterialTheme.typography.titleMedium, color = c.text, modifier = Modifier.weight(1f))
                    }
                    Spacer(Modifier.height(12.dp))
                    when (val p = phase) {
                        Phase.Resolving, Phase.Running -> Row(verticalAlignment = Alignment.CenterVertically) {
                            CircularProgressIndicator(Modifier.size(16.dp), color = c.muted, strokeWidth = 1.5.dp)
                            Spacer(Modifier.width(10.dp))
                            Text("Sending…", style = MaterialTheme.typography.bodyMedium, color = c.muted)
                        }
                        Phase.Ready -> {
                            val a = q
                            if (a != null && info?.hold == true) {
                                HoldSurface(info.name, { start(a) }, Modifier.fillMaxWidth().heightIn(min = 56.dp)) { hint ->
                                    Row(Modifier.fillMaxWidth().padding(16.dp).background(Color.Transparent), horizontalArrangement = Arrangement.Center) {
                                        Text(if (hint) "Keep holding to confirm" else "Hold to run", style = MaterialTheme.typography.labelLarge, color = c.danger)
                                    }
                                }
                                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) { TextBtn("Cancel", { finish() }, c.muted) }
                            }
                        }
                        is Phase.Done -> Row(verticalAlignment = Alignment.CenterVertically) {
                            Glyph(if (p.r.ok) R.drawable.ic_check else R.drawable.ic_close, if (p.r.ok) c.ok else c.bad, 18.dp)
                            Spacer(Modifier.width(10.dp))
                            Text(p.r.message, style = MaterialTheme.typography.bodyMedium, color = c.text, modifier = Modifier.weight(1f))
                            if (p.r.undo.isNotEmpty()) TextBtn("Undo", {
                                val ids = p.r.undo
                                scope.launch {
                                    val r = repo.cancelPending(ids)
                                    withContext(Dispatchers.Main) { android.widget.Toast.makeText(applicationContext, r.message, android.widget.Toast.LENGTH_SHORT).show() }
                                }
                                finish()
                            })
                        }
                        is Phase.Missing -> Column {
                            Text(p.why, style = MaterialTheme.typography.bodyMedium, color = c.muted)
                            Spacer(Modifier.height(12.dp))
                            PrimaryButton("Open Orbithread", {
                                startActivity(Intent(this@QuickActivity, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                                finish()
                            }, Modifier.fillMaxWidth())
                        }
                    }
                }
            }
        }
    }

    private fun missingText(raw: String) = when (raw) {
        Quick.ALIAS_GOODNIGHT -> "No “Goodnight” shortcut yet. Create one in Orbithread on your PC."
        Quick.ALIAS_FAVOURITE_SCENE -> "No multi-step shortcuts yet. Create one in Orbithread on your PC."
        Quick.ALIAS_LOCK_PC, Quick.ALIAS_RING_PC -> "Pair a PC first."
        else -> "This button’s device or shortcut is gone. Edit your shortcuts in Orbithread."
    }

    companion object {
        const val EXTRA_QUICK = "quick"
        private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

        /** [quick]: a Quick id or an alias ([Quick.ALIAS_LOCK_PC] …). */
        fun intent(context: Context, quick: String): Intent = Intent(context, QuickActivity::class.java)
            .putExtra(EXTRA_QUICK, quick)
            .setData("orbit-quick://run/${quick.hashCode()}".toUri()) // distinct PendingIntents per pin
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_NO_ANIMATION)
    }
}
