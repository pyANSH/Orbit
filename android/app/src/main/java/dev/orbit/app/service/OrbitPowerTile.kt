// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.service

import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch

/**
 * Quick Settings tile "Orbit": on while Orbit is on; a tap turns Orbit off or on ([OrbitPower]), after unlocking when
 * the phone is locked (a locked phone shouldn't switch Orbit back on for whoever holds it).
 */
class OrbitPowerTileService : TileService() {
    override fun onStartListening() = show()

    override fun onClick() {
        val run = {
            val app = applicationContext
            val turnOn = OrbitPower.isOff(app)
            scope.launch {
                if (turnOn) OrbitPower.turnOn(app) else OrbitPower.turnOff(app)
                launch(Dispatchers.Main) { show() }
            }
            Unit
        }
        if (isLocked) unlockAndRun(run) else run()
    }

    private fun show() {
        val off = OrbitPower.isOff(applicationContext)
        qsTile?.apply {
            state = if (off) Tile.STATE_INACTIVE else Tile.STATE_ACTIVE
            label = "Orbithread"
            if (Build.VERSION.SDK_INT >= 29) subtitle = if (off) "Off" else "On"
            contentDescription = if (off) "Orbithread is off. Turn Orbithread on" else "Orbithread is on. Turn Orbithread off"
            updateTile()
        }
    }

    private companion object {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    }
}
