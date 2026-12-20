// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.deck

import android.content.Context
import android.os.SystemClock
import dev.orbit.app.BuildConfig
import dev.orbit.app.data.OrbitRepository
import dev.orbit.shared.ApiResult
import dev.orbit.shared.DeckBands
import dev.orbit.shared.DeckBuild
import dev.orbit.shared.Device
import dev.orbit.shared.Features
import dev.orbit.shared.OrbitOff
import dev.orbit.shared.PcDeck
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * The sound levels behind the deck's equalizer (PROTOCOL 56 and 59). The launcher asks for the last frame many times a
 * second while it draws one; only then, and only while the deck's first player is a PC that plays and says it can, one
 * stream to that PC is open. [DeckBands.ASK_MS] after the last question it is closed. Levels only, never sound.
 */
internal object DeckSound {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val lock = Any()
    private var job: Job? = null
    @Volatile private var askedAt = 0L
    @Volatile private var frame = ""
    @Volatile private var frameAt = 0L
    /** Not before this: a PC that just refused or dropped the stream isn't asked again at once. */
    @Volatile private var waitUntil = 0L

    /** The frame heard now, or "" for none. Keeps the stream open for a moment longer. */
    fun ask(ctx: Context): String {
        val now = SystemClock.elapsedRealtime()
        askedAt = now
        synchronized(lock) { if (job?.isActive != true) job = scope.launch { run(ctx.applicationContext) } }
        return if (now - frameAt <= DeckBands.STALE_MS) frame else ""
    }

    /** The PC whose levels the deck wants: its first player's, when that is a PC, plays, and offers them. */
    fun source(devices: List<Device>, decks: Map<String, PcDeck>): String? =
        DeckBuild.mediaDevices(devices).firstOrNull()?.takeIf { it.agent && it.media?.playing == true && decks[it.id]?.bands == true }?.id

    private fun source(repo: OrbitRepository): String? =
        if (OrbitOff.off || !Features.isOn(Features.MEDIA)) null else source(repo.state.value.devices, DeckHost.decks.value)

    private fun asked() = SystemClock.elapsedRealtime() - askedAt < DeckBands.ASK_MS

    private suspend fun run(ctx: Context) {
        val repo = OrbitRepository.get(ctx)
        while (asked()) {
            val pc = source(repo)
            if (pc == null || SystemClock.elapsedRealtime() < waitUntil) { delay(LOOK_MS); continue }
            coroutineScope {
                val reading = launch { read(repo, pc) }
                while (reading.isActive && asked() && source(repo) == pc) delay(LOOK_MS)
                reading.cancelAndJoin()
            }
            frame = ""
        }
    }

    private suspend fun read(repo: OrbitRepository, pc: String) {
        val demo = if (BuildConfig.DEBUG) repo.demo else null
        while (demo != null) {
            heard(demo.bands(pc) ?: break)
            delay(70)
        }
        val r = repo.agentClient(pc, TIMEOUT_MS)?.deckBands(::heard)
        // 404 and 503: not there, or not now (power saver). Anything else is a hiccup.
        val refused = r is ApiResult.Err && r.code in 400..599
        waitUntil = SystemClock.elapsedRealtime() + if (refused) REFUSED_MS else AGAIN_MS
    }

    private fun heard(hex: String) {
        frame = hex
        frameAt = SystemClock.elapsedRealtime()
    }

    private const val LOOK_MS = 250L
    private const val TIMEOUT_MS = 6000
    private const val AGAIN_MS = 3_000L
    private const val REFUSED_MS = 60_000L
}
