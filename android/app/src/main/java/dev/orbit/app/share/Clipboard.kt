// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.share

import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.os.Bundle
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.lifecycle.lifecycleScope
import dev.orbit.app.quick.launchCollapsed
import kotlinx.coroutines.launch

/** Quick Settings tile "Send clipboard" (PROTOCOL 12). Android only lets a focused activity read the clipboard. */
class ClipboardTileService : TileService() {
    override fun onStartListening() {
        val off = dev.orbit.app.service.OrbitPower.isOff(this)
        qsTile?.apply {
            state = if (off) Tile.STATE_UNAVAILABLE else Tile.STATE_INACTIVE // Turn Orbit off: the tile can't be used
            label = "Send clipboard"
            if (android.os.Build.VERSION.SDK_INT >= 29) subtitle = if (off) "Orbithread is off" else null
            updateTile()
        }
    }

    override fun onClick() {
        if (dev.orbit.app.service.OrbitPower.isOff(this)) return
        launchCollapsed(ClipboardActivity.intent(this))
    }
}

/**
 * Transparent: waits for window focus, reads the clipboard, sends a `clipboard` Msg to every device, finishes with a
 * toast. Only ever opened by a user action: the Quick Settings tile, the service notification's "Send clipboard"
 * button, a Quick action / shortcut.
 */
class ClipboardActivity : ComponentActivity() {
    private var sent = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        sent = savedInstanceState?.getBoolean("sent") == true
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        outState.putBoolean("sent", sent)
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (!hasFocus || sent) return
        sent = true
        val clip = getSystemService(ClipboardManager::class.java)?.primaryClip
        lifecycleScope.launch { done(ClipSync.sendManual(this@ClipboardActivity, clip).message) }
    }

    private fun done(message: String) {
        Toast.makeText(applicationContext, message, Toast.LENGTH_SHORT).show()
        finish()
    }

    companion object {
        fun intent(context: Context): Intent = Intent(context, ClipboardActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
}
