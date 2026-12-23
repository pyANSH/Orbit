// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.quick

import android.app.KeyguardManager
import android.content.Context
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import android.widget.Toast
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitState
import dev.orbit.app.service.OrbitPower
import dev.orbit.shared.Coding
import dev.orbit.shared.Device
import dev.orbit.shared.Quick
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * Quick Settings tile "Coding mode" (PROTOCOL 53): turns Coding mode on (no time limit) or off on the main PC, or the
 * first PC that offers it when the main one doesn't. On / off from the last known status. A locked phone unlocks first.
 */
class CodingTileService : TileService() {
    override fun onStartListening() = show()

    override fun onClick() {
        if (OrbitPower.isOff(this)) return
        val run = {
            val app = applicationContext
            scope.launch {
                val repo = OrbitRepository.get(app)
                val pc = pick(app, repo.state.value)
                val msg = if (pc == null) "No PC offers Coding mode" else {
                    val r = repo.runAction(pc.id, Quick.codingAction(pc))
                    if (r.ok) repo.refresh()
                    r.message
                }
                withContext(Dispatchers.Main) {
                    Toast.makeText(app, msg, Toast.LENGTH_SHORT).show()
                    show()
                }
            }
            Unit
        }
        if (isLocked) unlockAndRun(run) else run()
    }

    private fun show() {
        CoroutineScope(Dispatchers.Main.immediate).launch { draw() }
    }

    private suspend fun draw() {
        val app = applicationContext
        val off = OrbitPower.isOff(app)
        val pc = if (off) null else runCatching { pick(app, OrbitRepository.cachedState(app)) }.getOrNull()
        val on = pc != null && Coding.isOn(pc)
        // A locked phone shows no PC name, like "Screenshot PC".
        val locked = getSystemService(KeyguardManager::class.java)?.isDeviceLocked == true
        qsTile?.apply {
            state = when {
                pc == null || !pc.online -> Tile.STATE_UNAVAILABLE
                on -> Tile.STATE_ACTIVE
                else -> Tile.STATE_INACTIVE
            }
            label = "Coding mode"
            if (Build.VERSION.SDK_INT >= 29) subtitle = when {
                off -> "Orbithread is off"
                pc == null -> "No PC offers it"
                !pc.online -> if (locked) "Offline" else "${pc.name} is offline"
                locked -> if (on) "On" else "Off"
                else -> Quick.codingSubtitle(pc).let { if (on) it else "${pc.name} · off" }
            }
            contentDescription = if (on) "Coding mode is on. Turn it off" else "Coding mode is off. Turn it on"
            updateTile()
        }
    }

    private companion object {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

        /** The main PC when it offers Coding mode, else the first paired PC that does. */
        suspend fun pick(context: Context, st: OrbitState): Device? {
            val repo = OrbitRepository.get(context)
            val s = repo.settings.snapshot()
            val main = repo.mainPc(s, st)?.let(st::device)?.takeIf { it.codingMode != null }
            return main ?: s.agents.firstNotNullOfOrNull { a -> st.device(a.id)?.takeIf { it.codingMode != null } }
        }
    }
}
