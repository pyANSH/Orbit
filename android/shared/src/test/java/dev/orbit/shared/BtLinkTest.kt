// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/** PROTOCOL 20.2 on the phone: per-PC Bluetooth status, the warm link decision, the Bluetooth-off back-off. */
class BtLinkTest {
    private val addr = "AA:BB:CC:DD:EE:FF"
    private val ready = BtStatus.Input("Desk", switchOn = true, permission = true, adapterOn = true, addr = addr, bonded = true,
        btOff = false, btState = "on", inUse = false)

    private fun kind(i: BtStatus.Input) = BtStatus.classify(i).kind

    @Test
    fun classifiesEveryBranch() {
        val r = BtStatus.classify(ready)
        assertEquals(BtStatus.Kind.READY, r.kind)
        assertEquals("Ready (paired, AA:BB:CC:DD:EE:FF)", r.text)
        assertTrue(r.ok)
        assertEquals("In use (paired, AA:BB:CC:DD:EE:FF)", BtStatus.classify(ready.copy(inUse = true)).text)
        assertTrue(BtStatus.classify(ready.copy(inUse = true)).ok)

        // Phone-side problems come first, with their fix.
        val off = BtStatus.classify(ready.copy(switchOn = false, permission = false, adapterOn = false))
        assertEquals(BtStatus.Kind.SWITCH_OFF, off.kind)
        assertEquals(BtStatus.Fix.TURN_ON, off.fix)
        assertFalse(off.ok)
        val perm = BtStatus.classify(ready.copy(permission = false, adapterOn = false))
        assertEquals(BtStatus.Kind.NO_PERMISSION, perm.kind)
        assertEquals(BtStatus.Fix.ALLOW, perm.fix)
        val radio = BtStatus.classify(ready.copy(adapterOn = false, inUse = true))
        assertEquals(BtStatus.Kind.PHONE_BT_OFF, radio.kind)
        assertEquals(BtStatus.Fix.BLUETOOTH_SETTINGS, radio.fix)

        // What the PC reported.
        assertEquals("Bluetooth is off on Desk", BtStatus.classify(ready.copy(btOff = true, btState = "off")).text)
        assertEquals(BtStatus.Kind.PC_OFF, kind(ready.copy(btOff = true, btState = "radio_off")))
        assertEquals(BtStatus.Kind.PC_OFF, kind(ready.copy(btOff = true, btState = null))) // older agent: bt omitted
        assertEquals(BtStatus.Kind.PC_OFF, kind(ready.copy(btOff = true, btState = null, addr = null, bonded = false)))
        assertEquals("Desk has no Bluetooth", BtStatus.classify(ready.copy(btOff = true, btState = "no_radio", addr = null)).text)
        assertEquals(BtStatus.Kind.PC_ERROR, kind(ready.copy(btOff = true, btState = "error")))
        // A link in use beats a stale "off".
        assertEquals(BtStatus.Kind.IN_USE, kind(ready.copy(btOff = true, btState = "radio_off", inUse = true)))

        // Address and bonding.
        val waiting = BtStatus.classify(ready.copy(addr = null, bonded = false))
        assertEquals(BtStatus.Kind.NO_ADDRESS, waiting.kind)
        assertEquals("Waiting for Desk to share its Bluetooth address — open Orbithread on the PC once while on Tailscale", waiting.text)
        assertEquals(BtStatus.Kind.NO_ADDRESS, kind(ready.copy(addr = null, bonded = false, inUse = true)))
        val unbonded = BtStatus.classify(ready.copy(bonded = false))
        assertEquals(BtStatus.Kind.NOT_BONDED, unbonded.kind)
        assertEquals("Not paired over Bluetooth — pair this phone with Desk in Bluetooth settings", unbonded.text)
        assertEquals(BtStatus.Fix.BLUETOOTH_SETTINGS, unbonded.fix)
        assertEquals("Bluetooth is off on the PC", BtStatus.classify(ready.copy(pcName = " ", btOff = true)).text)
    }

    private fun pc(
        id: String, via: Transport? = null, used: Long = 0, order: Int = 0, isPc: Boolean = true, addr: Boolean = true, bonded: Boolean = true,
        down: Boolean = via != Transport.TAILSCALE && via != Transport.LAN,
    ) = WarmLink.Candidate(id, isPc, addr, bonded, via, used, order, down)

    @Test
    fun warmLinkDecision() {
        val all = listOf(
            pc("ts", Transport.TAILSCALE, used = 900), // reachable over Tailscale: no link needed
            pc("lan", Transport.LAN, used = 800),
            pc("bt", Transport.BLUETOOTH, used = 100, order = 3),
            pc("none", null, used = 500, order = 4),
            pc("phone", null, used = 999, isPc = false),
            pc("noaddr", null, used = 999, addr = false),
            pc("unbonded", null, used = 999, bonded = false),
        )
        assertEquals(listOf("none", "bt"), WarmLink.decide(true, true, true, all))
        // Not tried yet (service start) is not unreachable: no RFCOMM link until Tailscale and home network failed.
        assertEquals(listOf("bt"), WarmLink.decide(true, true, true, all.map { if (it.agentId == "none") it.copy(directDown = false) else it }))
        assertEquals(emptyList<String>(), WarmLink.decide(true, true, true, listOf(pc("fresh", null, used = 999, down = false))))
        assertEquals(WarmLink.Candidate("x", true, true, true, null).directDown, false) // the default never warms
        assertEquals(emptyList<String>(), WarmLink.decide(false, true, true, all))
        assertEquals(emptyList<String>(), WarmLink.decide(true, false, true, all))
        assertEquals(emptyList<String>(), WarmLink.decide(true, true, false, all))
        // At most MAX_PCS, most recently used first, then settings order.
        val many = listOf(pc("a", order = 2), pc("b", order = 1), pc("c", used = 5, order = 3))
        assertEquals(listOf("c", "b"), WarmLink.decide(true, true, true, many))
        assertEquals(WarmLink.MAX_PCS, WarmLink.decide(true, true, true, many).size)
        assertEquals(emptyList<String>(), WarmLink.decide(true, true, true, emptyList()))
    }

    @Test
    fun bluetoothOffBackoff() {
        assertTrue(WarmLink.btAllowed(btOff = false, inUse = false, lastTryAt = 1000, now = 1001))
        assertTrue(WarmLink.btAllowed(btOff = true, inUse = false, lastTryAt = null, now = 1000))
        assertFalse(WarmLink.btAllowed(btOff = true, inUse = false, lastTryAt = 1000, now = 1000 + WarmLink.BT_OFF_RETRY_MS - 1))
        assertTrue(WarmLink.btAllowed(btOff = true, inUse = false, lastTryAt = 1000, now = 1000 + WarmLink.BT_OFF_RETRY_MS))
        assertTrue(WarmLink.btAllowed(btOff = true, inUse = true, lastTryAt = 1000, now = 1001))
        assertTrue(WarmLink.btAllowed(btOff = true, inUse = false, lastTryAt = 5000, now = 10)) // clock went back
    }

    @Test
    fun keepAliveSchedule() {
        val k = WarmLink.KEEPALIVE_MS
        assertTrue(WarmLink.due(null, 0, 0))
        assertFalse(WarmLink.due(0, 0, k - 1))
        assertTrue(WarmLink.due(0, 0, k))
        assertTrue(WarmLink.due(0, 1, k))
        assertFalse(WarmLink.due(0, 2, k))
        assertTrue(WarmLink.due(0, 2, 2 * k))
        assertFalse(WarmLink.due(0, 30, WarmLink.MAX_RETRY_MS - 1))
        assertTrue(WarmLink.due(0, 30, WarmLink.MAX_RETRY_MS))
        assertTrue(WarmLink.due(100, 0, 0)) // clock went back
        assertTrue(k < 120_000) // the PC closes idle RFCOMM links after 2 min
    }
}
