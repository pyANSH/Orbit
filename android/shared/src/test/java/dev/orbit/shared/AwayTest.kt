// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.net.InetAddress
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** HOMEFIRST: the home network is the default, Tailscale only adds "Away from home". */
class AwayTest {
    @Test
    fun hasTailscaleIsThePhonesOwnTailnetCheck() {
        assertTrue(Away.available(tailnetUp = true))
        assertFalse(Away.available(tailnetUp = false))
    }

    @Test
    fun aPcIsNotAtHomeOnlyWithoutTailscaleAndAwayFromHome() {
        assertTrue(Away.notHome(available = false, atHome = false))
        // At home it may just be off: "Offline", not "Not at home".
        assertFalse(Away.notHome(available = false, atHome = true))
        // With Tailscale the PC is reachable from anywhere: a failure is a real one.
        assertFalse(Away.notHome(available = true, atHome = false))
        assertFalse(Away.notHome(available = true, atHome = true))
    }

    @Test
    fun leftBehindBetweenPhonesNeedsTailscaleAndKeepsTheChoice() {
        assertFalse(Away.leftBehind(choice = true, available = false))
        assertTrue(Away.leftBehind(choice = true, available = true)) // back by itself with Tailscale
        assertFalse(Away.leftBehind(choice = false, available = true))
    }

    @Test
    fun awayRowSaysWhatTailscaleAddsAndNeverThatItIsMissing() {
        assertEquals("On · through Tailscale", Away.rowText(available = true, installed = true))
        assertEquals("Off · Add Tailscale to use Orbithread anywhere", Away.rowText(available = false, installed = false))
        assertEquals("Off · Turn on Tailscale to use Orbithread anywhere", Away.rowText(available = false, installed = true))
        listOf(Away.rowText(false, false), Away.NOT_HOME, Away.NOT_HOME_NOTE, Away.NEEDS).forEach {
            assertFalse(it.contains("required", ignoreCase = true) || it.contains("missing", ignoreCase = true) || it.contains("recommended", ignoreCase = true), it)
        }
    }

    @Test
    fun homeNetworkSwitchIsOnForFreshAndUpdatedInstallsAndAnOffIsKept() {
        assertTrue(HomeNet.on(null)) // fresh install, or an update that never touched it
        assertTrue(HomeNet.on(true))
        assertFalse(HomeNet.on(false)) // the person turned it off
    }

    @Test
    fun sameSubnetComparesThePrefixOnly() {
        val me = InetAddress.getByName("192.168.1.33")
        assertTrue(HomeNet.sameSubnet(me, 24, "192.168.1.20"))
        assertFalse(HomeNet.sameSubnet(me, 24, "192.168.2.20"))
        assertTrue(HomeNet.sameSubnet(me, 16, "192.168.2.20"))
        assertTrue(HomeNet.sameSubnet(InetAddress.getByName("10.0.0.7"), 22, "10.0.3.250"))
        assertFalse(HomeNet.sameSubnet(InetAddress.getByName("10.0.0.7"), 22, "10.0.4.1"))
        // Only private literals: a host name or a public address never counts.
        assertFalse(HomeNet.sameSubnet(me, 24, "desk-pc"))
        assertFalse(HomeNet.sameSubnet(InetAddress.getByName("8.8.8.1"), 24, "8.8.8.8"))
        assertFalse(HomeNet.sameSubnet(me, 24, "fd00::1")) // another family
    }

    private val pinA = "a".repeat(43)
    private val pinB = "Zx9_-" + "Q".repeat(38)

    @Test
    fun theCheckMatchesThePcs() {
        // Values from the agent's lanCheck (agent/internal/server/lanpeers.go), computed with Go.
        assertEquals("6TJC49JB", LanPairCode.check("ABCDEFGH", pinA))
        assertEquals("1E8R7HHK", LanPairCode.check("7K3M9P2X", pinB))
        assertEquals("YDBE9GSW", LanPairCode.check("ABCDEFGJ", pinA))
    }

    @Test
    fun aTypedCodeIsSixteenCodeCharacters() {
        assertEquals(LanPairCode.Typed("ABCDEFGH", "6TJC49JB"), LanPairCode.parse("abcd-efgh-6tjc-49jb"))
        assertEquals(LanPairCode.Typed("ABCDEFGH", "6TJC49JB"), LanPairCode.parse(" ABCD EFGH 6TJC 49JB "))
        assertEquals("1", LanPairCode.parse("ABCDEFGH6TJC49JI")?.check?.takeLast(1)) // look-alike I → 1
        assertNull(LanPairCode.parse("ABCD-EFGH")) // the 8-character code alone: no key check, never sent on the Wi-Fi
        assertNull(LanPairCode.parse("ABCD-EFGH-6TJC-49JBX"))
        assertNull(LanPairCode.parse("ABCD-EFGH-6TJC-49JU")) // U is not a code character
    }

    private fun answer(id: String, ip: String, pin: String) = LanDiscovery.Answer(id, ip, 17801, pin)

    @Test
    fun typedCodePairingWithoutATailscaleAddress() {
        val typed = LanPairCode.parse("ABCD-EFGH-6TJC-49JB")!!
        val pc = answer("pc-desk", "192.168.1.20", pinA)
        val other = answer("pc-attic", "192.168.1.21", pinB)
        val found = LanPairCode.pick(listOf(other, pc), typed)
        assertIs<LanPairCode.Found.One>(found)
        assertEquals(pc, found.answer)
        val info = LanPairCode.info(found.answer, typed)
        // No Tailscale address: pairing goes over the home network to that address, checked against that key.
        assertEquals("", info.host)
        assertTrue(info.overLan)
        assertEquals("ABCDEFGH", info.code)
        assertEquals(listOf("192.168.1.20"), info.lanIps)
        assertEquals(17801, info.lanPort)
        assertEquals(pinA, info.pin)
        assertEquals("pc-desk", info.id)
        assertEquals("192.168.1.20", info.address)
    }

    @Test
    fun theCodeIsNeverSentToAKeyThatWasNotChecked() {
        val typed = LanPairCode.parse("ABCD-EFGH-6TJC-49JB")!!
        // Someone else on the Wi-Fi answering with their own key, or a bad pin: nothing to pair with.
        assertEquals(LanPairCode.Found.None, LanPairCode.pick(listOf(answer("pc-desk", "192.168.1.66", pinB)), typed))
        assertEquals(LanPairCode.Found.None, LanPairCode.pick(listOf(answer("pc-desk", "192.168.1.66", "short")), typed))
        assertEquals(LanPairCode.Found.None, LanPairCode.pick(emptyList(), typed))
        // The same PC answering twice (two adapters) is one PC; two PCs with a matching key are refused.
        val twice = LanPairCode.pick(listOf(answer("pc-desk", "192.168.1.20", pinA), answer("pc-desk", "10.0.0.5", pinA)), typed)
        assertIs<LanPairCode.Found.One>(twice)
        assertEquals(LanPairCode.Found.Several, LanPairCode.pick(listOf(answer("pc-desk", "192.168.1.20", pinA), answer("pc-evil", "192.168.1.66", pinA)), typed))
    }

    @Test
    fun discoveryAnswersAreCheckedBeforeUse() {
        val from = InetAddress.getByName("192.168.1.20")
        val ok = """{"orbit":"here","v":1,"id":"pc-desk","port":17801,"pin":"$pinA"}""".encodeToByteArray()
        assertEquals(LanDiscovery.Answer("pc-desk", "192.168.1.20", 17801, pinA), LanDiscovery.parse(ok, from))
        assertNull(LanDiscovery.parse(ok, InetAddress.getByName("8.8.8.8"))) // not from a private address
        assertNull(LanDiscovery.parse("""{"orbit":"here","v":1,"id":"pc-desk","port":0,"pin":"$pinA"}""".encodeToByteArray(), from))
        assertNull(LanDiscovery.parse("""{"orbit":"here","v":1,"id":"","port":17801,"pin":"$pinA"}""".encodeToByteArray(), from))
        assertNull(LanDiscovery.parse("""{"orbit":"here","v":1,"id":"pc-desk","port":17801,"pin":"x"}""".encodeToByteArray(), from))
        assertNull(LanDiscovery.parse("""{"orbit":"discover","v":1}""".encodeToByteArray(), from))
    }
}
