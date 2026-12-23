// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.pointer

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log
import dev.orbit.shared.OrbitOff

/**
 * Started by a PC before it shares its mouse with this phone:
 * `adb shell am broadcast --include-stopped-packages -n <package>/dev.orbit.app.pointer.PointerWake`. Receiving it starts
 * Orbit's process when it isn't running; all it does is make sure the pointer socket ([PointerListener]) listens.
 * Only senders holding DUMP may send it (adb's shell user has it; apps can't), like the debug build's adb receivers.
 */
class PointerWake : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        // Turn Orbit off: the socket still listens, so the PC is told "Orbit is turned off on this phone" instead of
        // waiting for a pointer that never comes; nothing is drawn while OrbitOff.off.
        if (OrbitOff.off) Log.i("OrbitPointer", "woken while Orbithread is off: the pointer stays hidden")
        PointerListener.start(context)
    }
}
