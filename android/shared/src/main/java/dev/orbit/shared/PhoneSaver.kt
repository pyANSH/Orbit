// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/**
 * Orbit power saver on this phone (PROTOCOL 18). The app goes easy while it is on: it refreshes [SLOW] times less
 * often and its screens fade instead of moving. It is on when the phone's own switch is on, when Android's Battery
 * Saver is on and the phone follows it, or while a paired PC has its Orbit power saver on.
 */
object PhoneSaver {
    /** How much longer the app waits between refreshes while on. */
    const val SLOW = 4L

    /** Why it is on. */
    enum class Why { OWN, BATTERY_SAVER, PC }

    private val _on = MutableStateFlow(false)
    /** On now (set by the app only, see [update]). */
    val on: StateFlow<Boolean> = _on.asStateFlow()

    /** Why it is on, or null when off. [own]: the phone's switch; [follow]: follows Android's Battery Saver. */
    fun why(own: Boolean, follow: Boolean, batterySaver: Boolean, devices: List<Device>): Why? = when {
        own -> Why.OWN
        follow && batterySaver -> Why.BATTERY_SAVER
        pcOn(devices) -> Why.PC
        else -> null
    }

    /** A paired PC online with its Orbit power saver on. */
    fun pcOn(devices: List<Device>): Boolean =
        devices.any { it.agent && it.online && !it.isAccessory && !it.hidden && Quick.saverOn(it) }

    /** Works out [on] again; returns it. */
    fun update(own: Boolean, follow: Boolean, batterySaver: Boolean, devices: List<Device>): Boolean =
        (why(own, follow, batterySaver, devices) != null).also { _on.value = it }

    /** The wait between refreshes: [base], or [SLOW] times longer while on. */
    fun refreshMs(base: Long, on: Boolean = this.on.value): Long = if (on) base * SLOW else base

    /** The line under the phone's switch. */
    fun text(why: Why?): String = when (why) {
        Why.OWN -> "On. Orbithread refreshes less often and doesn't animate"
        Why.BATTERY_SAVER -> "On with Android's Battery Saver"
        Why.PC -> "On while a PC has Orbithread power saver on"
        null -> "Refresh less often and skip animations"
    }
}
