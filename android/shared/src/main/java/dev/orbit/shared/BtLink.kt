// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

// PROTOCOL 20.2 on the phone: what Settings → Connections says about each paired PC's Bluetooth, and when the
// background service keeps one RFCOMM link open. Pure, so the rules are unit-tested.

/** Bluetooth state of one paired PC as Settings → Connections shows it. */
object BtStatus {
    enum class Kind { SWITCH_OFF, NO_PERMISSION, PHONE_BT_OFF, PC_NO_RADIO, PC_OFF, PC_ERROR, NO_ADDRESS, NOT_BONDED, READY, IN_USE }

    /** What the row's button does: turn the switch on, ask for Nearby devices, open Android's Bluetooth settings. */
    enum class Fix { NONE, TURN_ON, ALLOW, BLUETOOTH_SETTINGS }

    data class Result(val kind: Kind, val text: String, val fix: Fix = Fix.NONE) {
        /** Bluetooth can carry requests to this PC now. */
        val ok: Boolean get() = kind == Kind.READY || kind == Kind.IN_USE
    }

    /**
     * [switchOn] = this phone's "Bluetooth" switch; [permission] = BLUETOOTH_CONNECT (or Android < 12);
     * [adapterOn] = this phone's radio; [addr] = the PC's stored address; [bonded] = that address is among this
     * phone's bonded devices; [btOff] / [btState] = what the PC last reported; [inUse] = a link to it is open now.
     */
    data class Input(
        val pcName: String,
        val switchOn: Boolean,
        val permission: Boolean,
        val adapterOn: Boolean,
        val addr: String?,
        val bonded: Boolean,
        val btOff: Boolean,
        val btState: String?,
        val inUse: Boolean,
    )

    /** Phone-side problems first, then a link in use, then what the PC reported, then address / bonding. */
    fun classify(i: Input): Result {
        val pc = i.pcName.ifBlank { "the PC" }
        return when {
            !i.switchOn -> Result(Kind.SWITCH_OFF, "Off on this phone", Fix.TURN_ON)
            !i.permission -> Result(Kind.NO_PERMISSION, "Allow Nearby devices for Orbithread", Fix.ALLOW)
            !i.adapterOn -> Result(Kind.PHONE_BT_OFF, "Bluetooth is off on this phone", Fix.BLUETOOTH_SETTINGS)
            i.inUse && i.addr != null -> Result(Kind.IN_USE, "In use (paired, ${i.addr})")
            i.btOff && i.btState == Bt.STATE_NO_RADIO -> Result(Kind.PC_NO_RADIO, "$pc has no Bluetooth")
            i.btOff && i.btState == Bt.STATE_ERROR -> Result(Kind.PC_ERROR, "Bluetooth on $pc isn't working right now (Orbithread keeps trying)")
            i.btOff -> Result(Kind.PC_OFF, "Bluetooth is off on $pc")
            i.addr == null -> Result(Kind.NO_ADDRESS, "Waiting for $pc to share its Bluetooth address — open Orbithread on the PC once while on Tailscale")
            !i.bonded -> Result(Kind.NOT_BONDED, "Not paired over Bluetooth — pair this phone with $pc in Bluetooth settings", Fix.BLUETOOTH_SETTINGS)
            else -> Result(Kind.READY, "Ready (paired, ${i.addr})")
        }
    }
}

/**
 * The warm Bluetooth link (PROTOCOL 20.2): once a PC couldn't be reached over Tailscale or the home network, the
 * foreground service keeps one RFCOMM connection to it open (a light request every [KEEPALIVE_MS]; the PC closes
 * idle links after 2 min), so the switch-over is instant and Windows shows the phone as Connected. Only for PCs,
 * at most [MAX_PCS] of them (most recently used first).
 */
object WarmLink {
    /**
     * The PC answered this request on the transport (2xx, or any HTTP status): the transport works and is remembered.
     * A network error (code 0: dropped, timed out after connecting) says nothing good about the route.
     */
    fun answered(r: ApiResult<*>): Boolean = r is ApiResult.Ok || (r is ApiResult.Err && r.code > 0)

    /** Keep-alive request interval (below the PC's 2 min idle close). */
    const val KEEPALIVE_MS = 75_000L

    /** PCs held at once (battery; the PC allows 4 links per phone, 8 in total). */
    const val MAX_PCS = 2

    /** While the PC reports Bluetooth off, RFCOMM is still tried, at most once per this per PC. */
    const val BT_OFF_RETRY_MS = 60_000L

    /** Longest wait between attempts after failures. */
    const val MAX_RETRY_MS = 5 * 60_000L

    /**
     * One paired agent: [isPc] (never other phones), [addrKnown] + [bonded] (the bonded device at its stored
     * address), [via] = transport of its last successful request (null: unreachable / not tried), [lastUsedAt] =
     * epoch ms of the user's last use, [order] = position in settings (home PC first), [directDown] = Tailscale
     * and the home network actually failed for it on the last try and none answered since (or it has neither) —
     * "not tried yet" is not down.
     */
    data class Candidate(
        val agentId: String,
        val isPc: Boolean,
        val addrKnown: Boolean,
        val bonded: Boolean,
        val via: Transport?,
        val lastUsedAt: Long = 0,
        val order: Int = 0,
        val directDown: Boolean = false,
    )

    /**
     * Agent ids to hold a warm link to, most recently used first: only when the switch is on, the permission
     * granted and the phone's radio on; only for bonded PCs with a known address for which Tailscale and the home
     * network failed ([Candidate.directDown]; a PC nothing was sent to yet gets no link).
     */
    fun decide(switchOn: Boolean, permission: Boolean, adapterOn: Boolean, candidates: List<Candidate>): List<String> {
        if (!switchOn || !permission || !adapterOn) return emptyList()
        return candidates
            .filter { it.isPc && it.addrKnown && it.bonded && it.directDown && it.via != Transport.TAILSCALE && it.via != Transport.LAN }
            .sortedWith(compareByDescending<Candidate> { it.lastUsedAt }.thenBy { it.order })
            .take(MAX_PCS)
            .map { it.agentId }
    }

    /**
     * May a request try RFCOMM to a PC now? Always unless the PC reported Bluetooth off ([btOff]); then only when a
     * link is in use ([inUse]) or the last try is [BT_OFF_RETRY_MS] old (the PC may have turned its radio on).
     */
    fun btAllowed(btOff: Boolean, inUse: Boolean, lastTryAt: Long?, now: Long): Boolean =
        !btOff || inUse || lastTryAt == null || now - lastTryAt >= BT_OFF_RETRY_MS || now < lastTryAt

    /** Is a keep-alive / retry due: every [KEEPALIVE_MS], doubling after each failure up to [MAX_RETRY_MS]. */
    fun due(lastAt: Long?, failures: Int, now: Long): Boolean {
        if (lastAt == null || now < lastAt) return true
        val wait = if (failures <= 0) KEEPALIVE_MS else (KEEPALIVE_MS shl (failures - 1).coerceAtMost(4)).coerceAtMost(MAX_RETRY_MS)
        return now - lastAt >= wait
    }
}
