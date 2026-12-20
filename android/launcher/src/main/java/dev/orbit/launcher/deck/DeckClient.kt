// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import android.content.ContentProviderClient
import android.content.Context
import android.content.Intent
import android.database.ContentObserver
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import dev.orbit.launcher.home.OrbitLink
import dev.orbit.shared.Deck
import dev.orbit.shared.DeckAction
import dev.orbit.shared.DeckBands
import dev.orbit.shared.DeckResult
import dev.orbit.shared.DeckSnapshot
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull

/** What the launcher knows of Orbit: whether it can be asked ([link]) and the last snapshot it gave. */
data class DeckState(val link: OrbitLink = OrbitLink.Unknown, val snapshot: DeckSnapshot? = null)

/**
 * The launcher's end of the deck link (PROTOCOL 56). Everything it knows about your PCs it asks the Orbit app for, on
 * this phone, through Orbit's content provider; it never opens a network connection (it has no permission to) and
 * holds no token. While the launcher is on screen ([start]) it tells Orbit to keep the deck live, listens for
 * "the snapshot changed" and reads it again; off screen ([stop]) it says so and does nothing at all.
 */
class DeckClient private constructor(private val app: Context) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val uri: Uri = Uri.parse(Deck.URI)
    private val _state = MutableStateFlow(DeckState())
    val state: StateFlow<DeckState> = _state.asStateFlow()

    private var job: Job? = null
    private var provider: ContentProviderClient? = null
    private val changed = Channel<Unit>(Channel.CONFLATED)
    private val observer = object : ContentObserver(Handler(Looper.getMainLooper())) {
        override fun onChange(selfChange: Boolean) { changed.trySend(Unit) }
    }

    /** The launcher came on screen. */
    fun start() {
        if (job?.isActive == true) return
        job = scope.launch {
            var observing = false
            try {
                while (true) {
                    val link = read(watch = true)
                    if (link == OrbitLink.Ready && !observing) {
                        observing = runCatching { app.contentResolver.registerContentObserver(uri, true, observer) }.isSuccess
                    }
                    // Wake on Orbit's "changed", or to renew the watch; while Orbit can't be asked, look again now and then
                    // (it may just have been installed or updated).
                    withTimeoutOrNull(if (link == OrbitLink.Ready) Deck.WATCH_RENEW_MS else RETRY_MS) { changed.receive() }
                    delay(60)
                }
            } finally {
                if (observing) runCatching { app.contentResolver.unregisterContentObserver(observer) }
                withContext(kotlinx.coroutines.NonCancellable) { call(Deck.UNWATCH, null) }
                release()
            }
        }
    }

    /** The launcher left the screen. */
    fun stop() {
        job?.cancel()
        job = null
    }

    /** Reads the snapshot now (after a press, without waiting for Orbit's notice). */
    fun refreshSoon() { changed.trySend(Unit) }

    private var renewedAt = 0L

    /** Orbit's process may have gone since the last round (an update, the system needing memory): one more try starts it again. */
    private fun read(watch: Boolean): OrbitLink = readOnce(watch) ?: readOnce(watch) ?: _state.value.link

    private fun readOnce(watch: Boolean): OrbitLink? {
        if (!installed()) return set(OrbitLink.Missing, null)
        return try {
            val client = client() ?: return set(OrbitLink.Old, null)
            val now = android.os.SystemClock.elapsedRealtime()
            if (watch && now - renewedAt >= Deck.WATCH_RENEW_MS - 5_000) { client.call(Deck.WATCH, null, null); renewedAt = now }
            val s = Deck.snapshot(client.call(Deck.STATE, null, null)?.getString(Deck.KEY_JSON))
            when {
                s == null -> set(OrbitLink.Old, null)
                !Deck.readable(s.v) -> set(OrbitLink.Newer, null)
                else -> set(OrbitLink.Ready, s)
            }
        } catch (_: SecurityException) {
            set(OrbitLink.Stranger, null)
        } catch (_: Exception) { // Orbit's process went away mid-call
            release()
            null
        }
    }

    private fun set(link: OrbitLink, s: DeckSnapshot?): OrbitLink {
        if (link != OrbitLink.Ready) renewedAt = 0
        _state.value = DeckState(link, s)
        return link
    }

    private fun installed(): Boolean = runCatching { app.packageManager.getPackageInfo(Deck.ORBIT_PACKAGE, 0) }.isSuccess

    /**
     * Held while the launcher is on screen: Android then counts Orbit's process as in use by a visible app, so it is
     * not frozen and the deck stays live. Unstable: if Orbit's process dies (an update), the launcher must not.
     */
    @Synchronized
    private fun client(): ContentProviderClient? =
        provider ?: app.contentResolver.acquireUnstableContentProviderClient(Deck.AUTHORITY)?.also { provider = it }

    @Synchronized
    private fun release() {
        runCatching { provider?.close() }
        provider = null
        renewedAt = 0
    }

    private fun call(method: String, extras: Bundle?): Bundle? =
        try { client()?.call(method, null, extras) } catch (_: Exception) { release(); null }

    /** Sends one press; null when Orbit couldn't be asked. The snapshot is read again right after. */
    suspend fun run(action: DeckAction): DeckResult? = withContext(Dispatchers.IO) {
        val out = call(Deck.RUN, Bundle().apply { putString(Deck.KEY_JSON, Deck.encode(action)) })
        refreshSoon()
        Deck.result(out?.getString(Deck.KEY_JSON))?.takeIf { Deck.readable(it.v) }
    }

    /**
     * The sound levels of the player on top as one frame ([dev.orbit.shared.DeckBands]), or null when there are none.
     * Orbit reads them from the PC only while this is asked every few seconds.
     */
    suspend fun bands(): FloatArray? = withContext(Dispatchers.IO) { DeckBands.parse(call(Deck.BANDS, null)?.getString(Deck.KEY_JSON)) }

    /** Shown at once, until Orbit's next snapshot says how it really is. */
    fun optimistic(change: (DeckSnapshot) -> DeckSnapshot) {
        _state.update { st -> st.snapshot?.let { st.copy(snapshot = change(it)) } ?: st }
    }

    /** Orbit finishes [handle] (a shortcut, an agent's question) in its own window; null just opens Orbit. */
    fun openOrbit(context: Context, handle: String? = null) {
        val finish = Intent(Deck.ACTION_FINISH).setPackage(Deck.ORBIT_PACKAGE).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            .apply { if (handle != null) putExtra(Deck.EXTRA_ID, handle) }
        if (runCatching { context.startActivity(finish) }.isSuccess) return
        // An Orbit without the deck link, or signed differently: its ordinary front door.
        context.packageManager.getLaunchIntentForPackage(Deck.ORBIT_PACKAGE)?.let { runCatching { context.startActivity(it.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) } }
    }

    /** Where Orbit comes from, in the browser. The launcher itself can't go online. */
    fun getOrbit(context: Context) {
        runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(ORBIT_URL)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
    }

    companion object {
        private const val RETRY_MS = 8_000L
        const val ORBIT_URL = "https://github.com/pyANSH/Orbit/releases/latest"

        @Volatile private var instance: DeckClient? = null
        fun get(context: Context): DeckClient = instance ?: synchronized(this) {
            instance ?: DeckClient(context.applicationContext).also { instance = it }
        }
    }
}
