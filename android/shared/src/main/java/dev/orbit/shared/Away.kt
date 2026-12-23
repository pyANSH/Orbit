// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.net.InetAddress
import java.security.MessageDigest

/**
 * Home first (HOMEFIRST, PROTOCOL 20.4): the home network is how Orbit works; Tailscale is the optional "Away from
 * home". Everything works at home. Without Tailscale only the away-only things are off, each saying so once, in place:
 * a PC that isn't reachable from where this phone is ("Not at home"), the left-behind alert between phones, and agent
 * machines (none on Android). The rules live here so they are tested.
 */
object Away {
    /**
     * The one "has Tailscale" rule on Android: this phone's Tailscale VPN network is up with a tailnet address of its own
     * (`NetworkCollector.tailnetNetwork`, PROTOCOL 19.3). Installed but switched off counts as off: nothing can go over it.
     */
    fun available(tailnetUp: Boolean): Boolean = tailnetUp

    /**
     * A paired PC that answered on no transport is "Not at home" (rather than offline) when this phone can't reach
     * anything away from home ([available] false) and is not on one of its home networks itself ([atHome]). At home
     * the PC may simply be off, so it stays "Offline" there.
     */
    fun notHome(available: Boolean, atHome: Boolean): Boolean = !available && !atHome

    /**
     * A left-behind alert that needs Tailscale (between phones) runs, and shows as on, only with [available]; the
     * person's own [choice] is kept and comes back by itself when Tailscale is connected.
     */
    fun leftBehind(choice: Boolean, available: Boolean): Boolean = choice && available

    /** Settings → Connections, "Away from home": the line under the title. [installed]: the Tailscale app is on this phone. */
    fun rowText(available: Boolean, installed: Boolean): String = when {
        available -> "On · through Tailscale"
        installed -> "Off · Turn on Tailscale to use Orbithread anywhere"
        else -> "Off · Add Tailscale to use Orbithread anywhere"
    }

    /** The short how, shown when the Away from home row is opened. */
    const val HOW = "Install Tailscale on this phone and on your PCs, and sign in with the same account on each. " +
        "Orbithread then uses it by itself when a device isn't at home."

    /** The in-place line of an away-only thing. */
    const val NEEDS = "Needs Tailscale"

    /** A PC this phone can't reach from where it is, without Tailscale. */
    const val NOT_HOME = "Not at home"

    /** Under a PC that is [NOT_HOME] (its page, its disabled actions). */
    const val NOT_HOME_NOTE = "Works at home. Add Tailscale to reach it from anywhere"
}

/** The phone's "Home network" switch (PROTOCOL 20.4): on unless the person turned it off (also for updates). */
object HomeNet {
    const val DEFAULT_ON = true

    /** [stored]: the switch as saved, null = never touched. */
    fun on(stored: Boolean?): Boolean = stored ?: DEFAULT_ON

    /** [ip] (a stored address of a PC) lies in the subnet [addr]/[prefix] of one of this phone's networks. */
    fun sameSubnet(addr: InetAddress, prefix: Int, ip: String): Boolean {
        if (!Lan.isPrivateLiteral(ip)) return false
        val other = runCatching { InetAddress.getByName(ip.trim().removeSurrounding("[", "]")) }.getOrNull() ?: return false
        val a = addr.address
        val b = other.address
        if (a.size != b.size || prefix < 0 || prefix > a.size * 8) return false
        var bits = prefix
        for (i in a.indices) {
            if (bits <= 0) return true
            val mask = if (bits >= 8) 0xFF else (0xFF shl (8 - bits)) and 0xFF
            if ((a[i].toInt() and mask) != (b[i].toInt() and mask)) return false
            bits -= 8
        }
        return true
    }
}

/**
 * Pairing a PC by typed code on the home network, no Tailscale (PROTOCOL 20.1b, the same code another PC types):
 * the PC shows its 8-character pairing code plus 8 check characters, `ABCD-EFGH-JKMN-PQRS`. The check is Crockford
 * base32 of the first 40 bits of SHA-256("orbit-pc-pair\0" ‖ code ‖ "\0" ‖ pin). The phone asks the Wi-Fi who is
 * there (UDP discovery), keeps only the answer whose key pin gives the typed check, and pairs with the 8-character code
 * over TLS pinned to that key. The code never goes to a key that wasn't checked.
 */
object LanPairCode {
    const val LENGTH = 16
    private const val ALPHABET = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

    /** A typed 16-character code: the pairing [code] and the key [check]. */
    data class Typed(val code: String, val check: String)

    /** [typed] normalized ([PairCode.normalize]: dashes, spaces, look-alikes) when it is 16 code characters, else null. */
    fun parse(typed: String): Typed? {
        val n = PairCode.normalize(typed)
        if (n.length != LENGTH || !n.all { it in ALPHABET }) return null
        return Typed(n.substring(0, PairCode.LENGTH), n.substring(PairCode.LENGTH))
    }

    fun check(code: String, pin: String): String {
        val sum = MessageDigest.getInstance("SHA-256").digest("orbit-pc-pair\u0000$code\u0000$pin".toByteArray())
        var v = 0L
        for (i in 0 until 5) v = (v shl 8) or (sum[i].toLong() and 0xFF)
        val out = CharArray(8)
        for (i in 7 downTo 0) {
            out[i] = ALPHABET[(v and 31).toInt()]
            v = v ushr 5
        }
        return String(out)
    }

    /** What the Wi-Fi answered for a [Typed] code. */
    sealed interface Found {
        data class One(val answer: LanDiscovery.Answer) : Found
        data object None : Found
        data object Several : Found
    }

    /** The one answer whose key gives [t]'s check; two different PCs matching (never expected) is refused. */
    fun pick(answers: List<LanDiscovery.Answer>, t: Typed): Found {
        val hits = answers.filter { a ->
            Pin.isValid(a.pin) && MessageDigest.isEqual(check(t.code, a.pin).toByteArray(), t.check.toByteArray())
        }.distinctBy { it.id }
        return when (hits.size) {
            0 -> Found.None
            1 -> Found.One(hits[0])
            else -> Found.Several
        }
    }

    /** The pairing to confirm for [a] (no Tailscale address: pairing goes over the home network, pin checked by TLS). */
    fun info(a: LanDiscovery.Answer, t: Typed): PairInfo =
        PairInfo(a.id, "your PC", "", DEFAULT_PORT, t.code, lanIps = listOf(a.ip), lanPort = a.port, pin = a.pin)
}
