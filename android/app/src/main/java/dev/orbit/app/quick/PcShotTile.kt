// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.quick

import android.app.KeyguardManager
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.lock.AppLock
import dev.orbit.app.lock.AuthActivity
import dev.orbit.app.medialink.PcShotSaver
import dev.orbit.app.ui.Divider
import dev.orbit.app.ui.Hint
import dev.orbit.app.ui.Orbit
import dev.orbit.app.ui.OrbitTheme
import dev.orbit.app.ui.Panel
import dev.orbit.app.ui.SectionLabel
import dev.orbit.app.ui.SettingRow
import dev.orbit.shared.Actions
import dev.orbit.shared.PcShots
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** PROTOCOL 31.2 grabs started outside the app UI: they outlive the tile / picker window; outcome as a toast. */
object PcShotRunner {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    /** The paired PCs as tile / picker candidates, and the one the tile grabs. */
    suspend fun candidates(ctx: Context): Pair<List<PcShots.Pc>, PcShots.Pc?> {
        val repo = OrbitRepository.get(ctx)
        val s = repo.settings.snapshot()
        val st = repo.state.value
        val pcs = s.agents.map { PcShots.Pc(it.id, it.name, st.device(it.id)?.online == true) }
        return pcs to PcShots.pick(s.lastShotPc, pcs)
    }

    /**
     * "Lock Orbit → also for power actions & screen control": a grab shows the PC's screen like the viewer does, so
     * it asks first, outside the app UI through [AuthActivity] (not exported).
     */
    suspend fun needsAuth(ctx: Context): Boolean =
        AppLock.needsActionAuth(ctx, OrbitRepository.get(ctx).settings.snapshot(), Actions.SCREEN)

    fun authIntent(ctx: Context, pc: PcShots.Pc): Intent = AuthActivity.intent(ctx, pc.id, AuthActivity.PC_SHOT)

    fun confirmText(pcName: String) = "Take a screenshot of $pcName?"

    fun grab(ctx: Context, pc: PcShots.Pc) {
        val app = ctx.applicationContext
        Toast.makeText(app, "Taking a screenshot of ${pc.name}…", Toast.LENGTH_SHORT).show()
        scope.launch {
            val r = PcShotSaver.grab(app, pc.id)
            withContext(Dispatchers.Main) { Toast.makeText(app, r.message, if (r.ok) Toast.LENGTH_SHORT else Toast.LENGTH_LONG).show() }
        }
    }
}

/**
 * Quick Settings tile "Screenshot PC" (PROTOCOL 31.2): grabs the last-used paired PC's screen (after unlocking when
 * the phone is locked); long-press opens [PcShotActivity] to pick another PC. No PC paired → the picker says so.
 */
class PcShotTileService : TileService() {
    override fun onStartListening() {
        CoroutineScope(Dispatchers.Main.immediate).launch {
            val pc = runCatching { PcShotRunner.candidates(this@PcShotTileService).second }.getOrNull()
            // A locked phone never shows which PC it last grabbed (31.2 tile, reviewer item): generic text only.
            val locked = getSystemService(KeyguardManager::class.java)?.isDeviceLocked == true
            val off = dev.orbit.app.service.OrbitPower.isOff(this@PcShotTileService)
            val featureOff = !dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.SCREENSHOTS) // Features: Screenshots and photos off
            qsTile?.apply {
                state = if (off || featureOff) Tile.STATE_UNAVAILABLE else Tile.STATE_INACTIVE // Turn Orbit off: the tile can't be used
                label = "Screenshot PC"
                if (Build.VERSION.SDK_INT >= 29) subtitle = when {
                    off -> "Orbithread is off"
                    featureOff -> "Turned off in Features"
                    locked -> "Screenshot PC"
                    else -> pc?.name ?: "No PC paired"
                }
                updateTile()
            }
        }
    }

    override fun onClick() {
        if (dev.orbit.app.service.OrbitPower.isOff(this) || !dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.SCREENSHOTS)) return
        val run = {
            CoroutineScope(Dispatchers.Main.immediate).launch {
                val pc = PcShotRunner.candidates(this@PcShotTileService).second
                val ctx = this@PcShotTileService
                when {
                    pc == null -> launchCollapsed(PcShotActivity.intent(ctx))
                    PcShotRunner.needsAuth(ctx) -> launchCollapsed(PcShotRunner.authIntent(ctx, pc))
                    else -> PcShotRunner.grab(ctx, pc)
                }
            }
            Unit
        }
        if (isLocked) unlockAndRun(run) else run()
    }
}

/**
 * The PC picker of "Screenshot PC" (PROTOCOL 31.2): the tile's long-press (QS_TILE_PREFERENCES) and the tile with
 * no PC paired. Picking a PC grabs it at once and makes it the tile's PC. Nothing runs without a tap here.
 */
class PcShotActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.decorView.filterTouchesWhenObscured = true // no taps through another app's overlay (tapjacking)
        setContent { OrbitTheme { Picker() } }
    }

    @Composable
    private fun Picker() {
        val c = Orbit.colors
        val repo = remember { OrbitRepository.get(this) }
        val st by repo.state.collectAsState()
        val settings by repo.settings.data.collectAsState(initial = null)
        val s = settings
        val pcs = s?.agents.orEmpty().map { PcShots.Pc(it.id, it.name, st.device(it.id)?.online == true) }
        val current = s?.let { PcShots.pick(it.lastShotPc, pcs) }
        Box(
            Modifier.fillMaxSize().background(Color.Black.copy(alpha = if (c.isDark) 0.5f else 0.25f))
                .clickable(remember { MutableInteractionSource() }, null) { finish() },
            contentAlignment = Alignment.BottomCenter,
        ) {
            Panel(Modifier.navigationBarsPadding().padding(12.dp).clickable(remember { MutableInteractionSource() }, null) { }) {
                Column(Modifier.fillMaxWidth().padding(vertical = 8.dp)) {
                    SectionLabel("Screenshot a PC", Modifier.padding(horizontal = 12.dp))
                    if (s != null && pcs.isEmpty()) Hint("Pair a PC in Orbithread first.")
                    pcs.forEachIndexed { i, pc ->
                        if (i > 0) Divider()
                        SettingRow(pc.name, listOfNotNull(if (pc.online) "Online" else "Offline", "Used by the tile".takeIf { pc.id == current?.id }).joinToString(" · "),
                            onClick = {
                                // Exported (QS_TILE_PREFERENCES): nothing runs without this tap, and Lock Orbit still asks.
                                if (AppLock.needsActionAuth(this@PcShotActivity, s, Actions.SCREEN)) startActivity(PcShotRunner.authIntent(this@PcShotActivity, pc))
                                else PcShotRunner.grab(this@PcShotActivity, pc)
                                finish()
                            }, icon = R.drawable.ic_pc)
                    }
                }
            }
        }
    }

    companion object {
        fun intent(context: Context): Intent = Intent(context, PcShotActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
}
