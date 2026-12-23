// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

/**
 * The decisions behind "Control from your PC" on the phone (CTRL-CONTRACT 2, 4, 6), pure so they run in JVM tests: is
 * the service on, what the report says, what a PC that wakes the phone hears, when a stream is replaced and how a
 * report that didn't reach any PC is retried. The Android side ([dev.orbit.app.control]) only feeds them facts.
 */
object ControlRules {
    /**
     * Android binds an enabled Accessibility service a moment after it's turned on, and rebinds it now and then (some
     * phones, e.g. ColorOS, after their settings pages were visited). Enabled but not bound for this long: wait for it;
     * longer: it isn't running.
     */
    const val BIND_GRACE_MS = 3_000L

    /** The service as one truth. */
    enum class Service {
        /** Turned on in Android's settings and connected: the phone can be controlled. */
        ON,
        /** Turned on, not connected yet (Android is binding or rebinding it): wait for it, never ask to turn it on. */
        STARTING,
        /** Turned on, but Android hasn't connected it for [BIND_GRACE_MS]: turning it off and on again helps. */
        NOT_RUNNING,
        /** Turned off in Android's settings. */
        OFF,
    }

    /**
     * [enabled]: in Android's settings; [bound]: an instance of the service is connected; [unboundForMs]: how long it
     * has been enabled without one.
     */
    fun service(enabled: Boolean, bound: Boolean, unboundForMs: Long): Service = when {
        !enabled -> Service.OFF
        bound -> Service.ON
        unboundForMs < BIND_GRACE_MS -> Service.STARTING
        else -> Service.NOT_RUNNING
    }

    /**
     * `Report.control.on`: on only when connected; while starting, what was last said holds (a rebind is not an off
     * and on, and a first bind is not "on" before it happened); Orbit turned off says off.
     */
    fun reportOn(s: Service, previous: Boolean, orbitOff: Boolean): Boolean = !orbitOff && when (s) {
        Service.ON -> true
        Service.STARTING -> previous
        Service.NOT_RUNNING, Service.OFF -> false
    }

    /** What a PC that wants to control the phone does now. */
    enum class Wake { OPEN, WAIT, NOT_RUNNING, OFF }

    fun onWake(s: Service): Wake = when (s) {
        Service.ON -> Wake.OPEN
        Service.STARTING -> Wake.WAIT
        Service.NOT_RUNNING -> Wake.NOT_RUNNING
        Service.OFF -> Wake.OFF
    }

    /** The `busy` sentence for a PC while the phone can't be controlled (null: it can, or it is starting: say nothing). */
    fun busyWhy(s: Service, orbitOff: Boolean): String? = when {
        orbitOff -> ORBIT_OFF
        s == Service.OFF -> SERVICE_OFF
        s == Service.NOT_RUNNING -> NOT_RUNNING
        else -> null
    }

    const val ORBIT_OFF = "Orbithread is turned off on the phone"
    const val SERVICE_OFF = "Control from your PC is off on the phone"
    const val NOT_RUNNING = "Control from your PC is on, but Android hasn't started it. On the phone, turn it off and on again in Accessibility."

    /** What a PC hears while the phone is securely locked: nothing it sends acts on the screen then. */
    const val LOCKED = "The phone is locked. Unlock it to use your mouse there."

    /**
     * A line the phone refuses while it is securely locked (a PIN, pattern or password on the lock screen): everything
     * that touches, types, presses or moves on the screen. Only the volume keys and locking the screen still work; the
     * pointer hiding, pings, the clipboard and stopping a screen capture don't act on the screen.
     */
    fun refusedWhenLocked(l: ControlLines.Line): Boolean = when (l) {
        is ControlLines.Pointer, is ControlLines.Wheel, is ControlLines.Key, is ControlLines.Text, is ControlLines.Touch -> true
        is ControlLines.NamedKey -> l.name !in LOCKED_KEYS
        else -> false
    }

    private val LOCKED_KEYS = setOf("power", "volume_up", "volume_down")

    /** A stream with nothing from the PC for this long is dead (the PC pings every 2 s while idle). */
    const val DEAD_MS = Control.DEAD_MS.toLong()

    /**
     * A PC's wake while a stream exists: keep it only when it goes to the same PC, is still running and heard a line
     * within [DEAD_MS]; otherwise (it is stuck on a connection the PC already closed, e.g. after a switch or a network
     * change) the new stream replaces it.
     */
    fun keepSession(samePc: Boolean, active: Boolean, sinceLineMs: Long): Boolean = samePc && active && sinceLineMs < DEAD_MS

    /** While the phone can't be controlled, a live stream's PC hears `busy` at most this often (not once per line). */
    const val BUSY_EVERY_MS = 2_000L

    fun busyDue(sinceLastBusyMs: Long?): Boolean = sinceLastBusyMs == null || sinceLastBusyMs >= BUSY_EVERY_MS

    /**
     * A report saying `on` changed that reached no PC (between networks, a PC asleep) is tried again: after 1, 2, 4,
     * 8, 15 s, then every 30 s, for [REPORT_RETRY_FOR_MS] (after that the regular reports carry it). null: stop.
     */
    fun reportRetryMs(attempt: Int, elapsedMs: Long): Long? {
        if (elapsedMs >= REPORT_RETRY_FOR_MS) return null
        return when (attempt) {
            0 -> 1_000L
            1 -> 2_000L
            2 -> 4_000L
            3 -> 8_000L
            4 -> 15_000L
            else -> 30_000L
        }
    }

    const val REPORT_RETRY_FOR_MS = 15 * 60_000L

    /** The report reached a PC: at least one paired PC took it (none paired: there's nobody to tell). */
    fun reportReached(paired: Collection<String>, failed: Collection<String>): Boolean = paired.isEmpty() || paired.any { it !in failed }
}
