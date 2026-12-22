// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.medialink

import android.app.KeyguardManager
import android.content.Context
import android.content.Intent
import android.media.projection.MediaProjectionManager
import android.os.Build
import android.os.Bundle
import android.os.SystemClock
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import dev.orbit.app.data.LiveEvents
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.notify.Notifier
import dev.orbit.app.sync.granted
import dev.orbit.app.tel.TelConsent
import dev.orbit.app.ui.GhostButton
import dev.orbit.app.ui.LogoTile
import dev.orbit.app.ui.Orbit
import dev.orbit.app.ui.OrbitCheckbox
import dev.orbit.app.ui.OrbitTheme
import dev.orbit.app.ui.PrimaryButton
import dev.orbit.shared.MediaLinks
import kotlinx.coroutines.launch

/**
 * PROTOCOL 29.5 confirm, like the telephony one (19.6): "<PC> wants to use your microphone / camera" with Allow / Deny
 * and "Always allow <PC>" (per PC and kind, revocable in Settings → Features → Phone mic and camera), or for the speakers the system's
 * screen-capture consent. Allow asks for the runtime permission when it is missing, then starts the link from here
 * (Android starts the mic / camera only from the foreground). Deny, back or an expired request (2 min) tells the PC
 * with `DELETE /api/phone/link/{kind}`. [EXTRA_LOCAL]: started on this phone (the PC card's "Play on <PC> speakers"),
 * so only the permission and the system consent show. Not exported; extras come from our own intents.
 */
class MediaConsentActivity : ComponentActivity() {
    private var kind = ""
    private var pcId = ""
    private var pcName = ""
    private var ticket: String? = null
    private var low = false
    private var facing: String? = null
    private var webcam = false
    private var local = false
    private var decided = false

    private val permission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
        if (ok) afterPermission() else deny("Permission not allowed on the phone")
    }

    private val projection = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { r ->
        val data = r.data
        if (r.resultCode == RESULT_OK && data != null) {
            decided = true
            if (!PcMedia.startSpeakers(applicationContext, pcId, pcName, ticket, r.resultCode, data)) deny("Android didn't allow it")
            else finish()
        } else deny("Audio capture declined on the phone")
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.decorView.filterTouchesWhenObscured = true // no taps through another app's overlay (tapjacking)
        val i = intent
        kind = i.getStringExtra(EXTRA_KIND).orEmpty()
        pcId = i.getStringExtra(EXTRA_PC).orEmpty()
        pcName = i.getStringExtra(EXTRA_PC_NAME).orEmpty().ifBlank { "Your PC" }
        ticket = i.getStringExtra(EXTRA_TICKET)
        low = i.getBooleanExtra(EXTRA_LOW, false)
        facing = i.getStringExtra(EXTRA_FACING)
        webcam = i.getBooleanExtra(EXTRA_WEBCAM, false)
        local = i.getBooleanExtra(EXTRA_LOCAL, false)
        decided = savedInstanceState?.getBoolean(STATE_DECIDED) ?: false
        val tag = i.getStringExtra(TelConsent.EXTRA_TAG)
        tag?.let { Notifier.cancel(this, it, Notifier.ID_ITEM) }
        LiveEvents.removeConsent(tag)
        if (kind !in MediaLinks.KINDS || pcId.isEmpty()) { decided = true; return finish() }
        if (!local && TelConsent.expired(i.getLongExtra(TelConsent.EXTRA_AT, 0L))) return deny("The request expired")
        if (Build.VERSION.SDK_INT >= 27) { setShowWhenLocked(true); setTurnScreenOn(true) }
        else @Suppress("DEPRECATION") window.addFlags(WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED or WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON)
        window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        if (local) {
            setContent { OrbitTheme { Column(Modifier.fillMaxSize().background(Orbit.colors.bg)) {} } }
            if (savedInstanceState == null) proceed(always = false)
            return
        }
        val text = i.getStringExtra(TelConsent.EXTRA_TEXT).orEmpty()
        val canAlways = kind == MediaLinks.MIC || kind == MediaLinks.CAMERA
        setContent {
            OrbitTheme {
                val c = Orbit.colors
                var always by rememberSaveable { mutableStateOf(false) }
                Column(
                    Modifier.fillMaxSize().background(c.bg).padding(24.dp),
                    horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center,
                ) {
                    LogoTile(44.dp)
                    Spacer(Modifier.height(20.dp))
                    Text(text, style = MaterialTheme.typography.titleLarge, color = c.text, textAlign = TextAlign.Center)
                    Spacer(Modifier.height(8.dp))
                    Text(
                        when (kind) {
                            MediaLinks.MIC -> "Your voice goes to apps on $pcName until you tap Stop."
                            MediaLinks.CAMERA -> if (webcam) "The picture goes to apps on $pcName, as its webcam, until you tap Stop."
                            else "The picture shows in Orbithread on $pcName until you tap Stop."
                            else -> "Android asks next whether Orbithread may capture this phone's audio."
                        },
                        style = MaterialTheme.typography.bodyMedium, color = c.muted, textAlign = TextAlign.Center,
                    )
                    Spacer(Modifier.height(8.dp))
                    Text("Only allow this if you just asked for it.", style = MaterialTheme.typography.bodySmall, color = c.faint)
                    if (canAlways) {
                        Spacer(Modifier.height(16.dp))
                        Row(
                            Modifier.toggleable(always, role = Role.Checkbox, onValueChange = { always = it }).heightIn(min = 48.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            OrbitCheckbox(always, null)
                            Text("Always allow $pcName", style = MaterialTheme.typography.bodyMedium, color = c.text)
                        }
                    }
                    Spacer(Modifier.height(24.dp))
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        GhostButton("Deny", { deny("Declined on the phone") }, Modifier.weight(1f))
                        PrimaryButton("Allow", { allow(always) }, Modifier.weight(1f))
                    }
                }
            }
        }
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        outState.putBoolean(STATE_DECIDED, decided)
    }

    /** The confirm shows over the lock screen; granting from there needs an unlock first ([MediaLinks.unlockFirst]). */
    private fun allow(always: Boolean) {
        val km = getSystemService(KeyguardManager::class.java)
        if (km == null || !MediaLinks.unlockFirst(kind, km.isKeyguardLocked)) return proceed(always)
        km.requestDismissKeyguard(this, object : KeyguardManager.KeyguardDismissCallback() {
            override fun onDismissSucceeded() { if (!decided) proceed(always) }
            // Not unlocked: nothing is granted; the confirm stays (Deny / back still answer the PC).
        })
    }

    private fun proceed(always: Boolean) {
        if (always) {
            val app = applicationContext
            PcMedia.scope.launch { OrbitSettings.get(app).setMediaAllow(MediaLinks.allowKey(pcId, kind), true) }
        }
        if (kind == MediaLinks.SPEAKERS && !PcMedia.speakersSupported) return deny("Needs Android 10 or newer")
        val p = PcMedia.permissionFor(kind)
        if (p != null && !granted(this, p)) permission.launch(p) else afterPermission()
    }

    private fun afterPermission() {
        if (kind == MediaLinks.SPEAKERS) {
            val mpm = getSystemService(MediaProjectionManager::class.java) ?: return deny("Not supported on this phone")
            runCatching { projection.launch(mpm.createScreenCaptureIntent()) }.onFailure { deny("Not supported on this phone") }
            return
        }
        decided = true
        if (!PcMedia.start(applicationContext, pcId, pcName, kind, ticket, low, facing, webcam)) deny("Android didn't allow it")
        else finish()
    }

    private var refused = false

    private fun deny(why: String) {
        decided = true
        if (!refused && pcId.isNotEmpty() && kind in MediaLinks.KINDS) {
            refused = true
            PcMedia.refuse(applicationContext, pcId, pcName, kind, why, webcam)
        }
        finish()
    }

    override fun onDestroy() {
        // Back / swipe away without a choice is a "no" (the PC stops waiting).
        if (!decided && isFinishing) deny("Declined on the phone")
        super.onDestroy()
    }

    companion object {
        const val EXTRA_KIND = "mediaKind"
        const val EXTRA_PC = "pc"
        const val EXTRA_PC_NAME = "pcName"
        const val EXTRA_TICKET = "ticket"
        const val EXTRA_LOW = "low"
        const val EXTRA_FACING = "facing"
        const val EXTRA_WEBCAM = "webcam"
        const val EXTRA_LOCAL = "local"
        private const val STATE_DECIDED = "decided"

        /** "Play on <PC> speakers" from this phone: permission + the system's screen-capture consent, then the link. */
        fun startLocal(ctx: Context, pcId: String, pcName: String, kind: String) {
            ctx.startActivity(Intent(ctx, MediaConsentActivity::class.java)
                .putExtra(EXTRA_KIND, kind).putExtra(EXTRA_PC, pcId).putExtra(EXTRA_PC_NAME, pcName).putExtra(EXTRA_LOCAL, true)
                .putExtra(TelConsent.EXTRA_AT, SystemClock.elapsedRealtime())
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        }
    }
}
