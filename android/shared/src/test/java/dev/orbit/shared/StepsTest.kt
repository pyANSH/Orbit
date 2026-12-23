// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** PROTOCOL 20.4: how long the Tailscale step may take, its second try, and the failure that is shown. */
class StepsTest {
    @Test
    fun tailscaleGetsTheFullTimeoutWhenNothingElseCanAnswer() {
        // Mobile data, away from the PC: the home network and Bluetooth are set up but can't answer now.
        assertNull(Steps.tailscaleMs(lanNow = false, btNow = false))
        assertEquals(Steps.STEP_MS, Steps.tailscaleMs(lanNow = true, btNow = false))
        assertEquals(Steps.STEP_MS, Steps.tailscaleMs(lanNow = false, btNow = true))
    }

    @Test
    fun secondChanceOnlyForACutShortTailscaleAndOnceAMinute() {
        assertFalse(Steps.secondChance(tailscaleCutShort = false, lastAt = null, now = 1_000))
        assertTrue(Steps.secondChance(tailscaleCutShort = true, lastAt = null, now = 1_000))
        assertFalse(Steps.secondChance(true, lastAt = 1_000, now = 1_000 + Steps.SECOND_CHANCE_EVERY_MS - 1))
        assertTrue(Steps.secondChance(true, lastAt = 1_000, now = 1_000 + Steps.SECOND_CHANCE_EVERY_MS))
    }

    @Test
    fun theTailscaleFailureIsShownNotTheLastFallbacks() {
        val lan = ApiResult.Err(0, "PC not found on this network", true)
        // Tailscale on, no answer: say so (the home-network text means nothing away from home).
        assertEquals(Steps.NO_ANSWER, Steps.shown(ApiResult.Err(0, OrbitApi.TIMED_OUT, true), lan).message)
        assertEquals("Orbithread isn't running", Steps.shown(ApiResult.Err(0, "Orbithread isn't running", true), lan).message)
        // Tailscale off or not used: the fallback's own reason stays.
        assertEquals(lan, Steps.shown(ApiResult.Err(0, Steps.TAILSCALE_OFF, true), lan))
        assertEquals(lan, Steps.shown(null, lan))
        assertTrue(Steps.shown(ApiResult.Err(0, OrbitApi.TIMED_OUT, true), lan).unreachable)
    }

    @Test
    fun atHomeTheHomeNetworkGoesFirstThenTailscaleThenBluetooth() {
        val L = Transport.LAN; val T = Transport.TAILSCALE; val B = Transport.BLUETOOTH
        assertEquals(listOf(L, T, B), Steps.order(tailscale = true, lan = true, bt = true, atHome = true, remembered = null))
        // Away (or on a network that isn't home): Tailscale first, as before.
        assertEquals(listOf(T, L, B), Steps.order(tailscale = true, lan = true, bt = true, atHome = false, remembered = null))
        // No Tailscale: the home network, then Bluetooth.
        assertEquals(listOf(L, B), Steps.order(tailscale = false, lan = true, bt = true, atHome = true, remembered = null))
        assertEquals(listOf(L), Steps.order(tailscale = false, lan = true, bt = false, atHome = false, remembered = null))
        // Home network switched off: Tailscale only.
        assertEquals(listOf(T), Steps.order(tailscale = true, lan = false, bt = false, atHome = true, remembered = null))
        assertEquals(emptyList(), Steps.order(tailscale = false, lan = false, bt = false, atHome = true, remembered = null))
    }

    @Test
    fun whatAnsweredLastGoesFirstSoNothingWaitsTwice() {
        val L = Transport.LAN; val T = Transport.TAILSCALE; val B = Transport.BLUETOOTH
        assertEquals(listOf(T, L, B), Steps.order(true, true, true, atHome = true, remembered = T))
        assertEquals(listOf(B, L, T), Steps.order(true, true, true, atHome = true, remembered = B))
        // A remembered transport that can't be tried now is ignored.
        assertEquals(listOf(L), Steps.order(false, true, false, atHome = true, remembered = T))
    }

    @Test
    fun atHomeMeansOnAHomeNetworkOrOneHoldingThePc() {
        assertTrue(Steps.atHome(onLan = true, homeWifi = true, pcInSubnet = false))
        assertTrue(Steps.atHome(onLan = true, homeWifi = false, pcInSubnet = true))
        assertFalse(Steps.atHome(onLan = true, homeWifi = false, pcInSubnet = false))
        assertFalse(Steps.atHome(onLan = false, homeWifi = true, pcInSubnet = true)) // mobile data
    }

    @Test
    fun withoutTailscaleAwayFromHomeThePcIsNotAtHome() {
        val lan = ApiResult.Err(0, "PC not found on this network", true)
        assertEquals(Away.NOT_HOME, Steps.shown(null, lan, notHome = true).message)
        assertEquals(Away.NOT_HOME, Steps.shown(ApiResult.Err(0, Steps.TAILSCALE_OFF, true), lan, notHome = true).message)
        assertTrue(Steps.shown(null, lan, notHome = true).unreachable)
        // At home it may just be off: the home network's own reason.
        assertEquals(lan, Steps.shown(null, lan, notHome = false))
        // "Tailscale is off on this phone" is never what a PC shows.
        val off = ApiResult.Err(0, Steps.TAILSCALE_OFF, true)
        assertEquals(Away.NOT_HOME, Steps.shown(off, off).message)
    }

    @Test
    fun aTimeoutIsNamedByTheConstantTheStepsCompareWith() {
        assertEquals(OrbitApi.TIMED_OUT, OrbitApi.networkMessage(java.net.SocketTimeoutException("failed to connect")))
    }
}
