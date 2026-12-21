// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlin.coroutines.AbstractCoroutineContextElement
import kotlin.coroutines.CoroutineContext

/**
 * "Turn Orbit off" (docs/FEATURES.md, PROTOCOL 11.1): one switch on this phone. While it is off nothing leaves the
 * phone and nothing received is handled. The app keeps the switch (it survives a restart and a reboot) and sets [off]
 * before anything else starts; every request to a paired device goes through [OrbitApi], which asks [allows] first.
 */
object OrbitOff {
    /** Orbit is off on this phone. Set by the app only (from its stored switch). */
    @Volatile
    var off: Boolean = false

    /** What a refused request says. */
    const val MESSAGE = "Orbithread is off"

    /**
     * Marks the one exchange allowed while off: telling the paired PCs, as Orbit goes off, that it did ([goodbye]).
     * Use it as `withContext(OrbitOff.Bypass) { … }`.
     */
    object Bypass : AbstractCoroutineContextElement(Key) {
        object Key : CoroutineContext.Key<Bypass>
    }

    /** Whether a request may go out from a coroutine with [context]: always while on; while off only under [Bypass]. */
    fun allows(context: CoroutineContext): Boolean = !off || context[Bypass.Key] != null

    /** Messages received from paired devices (inbox, phone link): all dropped while off, never handled later. */
    fun received(msgs: List<Msg>): List<Msg> = if (off) emptyList() else msgs

    /** Whether the background service may start (on boot, from a widget, the app): never while off. */
    fun mayStart(runInBackground: Boolean): Boolean = !off && runInBackground

    /**
     * The stored switch: [load] once at start (before anything can send), [set] writes it through first and then
     * moves the gate, so a crash right after turning off still comes back off. No timer: it changes only by [set].
     */
    class Switch(private val store: Store) {
        interface Store {
            fun read(): Boolean
            fun write(off: Boolean)
        }

        fun load(): Boolean = store.read().also { off = it }

        /** True when it changed (turning off twice tells the PCs once). */
        fun set(value: Boolean): Boolean = synchronized(this) {
            if (store.read() == value && off == value) return false
            store.write(value)
            off = value
            true
        }
    }

    /** How long telling the PCs may take in all; the switch goes off either way. */
    const val GOODBYE_MS = 2_000

    /**
     * The report sent once to each paired PC as Orbit goes off: who this phone is and `off`, nothing about it
     * (no battery, network, location, media or accessories).
     */
    fun goodbye(id: String, name: String, kind: String, version: String?, time: String = Times.now()): Report =
        Report(id = id, name = name, kind = kind, os = "android", version = version, time = time, off = true)
}
