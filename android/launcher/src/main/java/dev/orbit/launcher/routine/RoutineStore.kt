// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.routine

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.MutablePreferences
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.emptyPreferences
import androidx.datastore.preferences.core.longPreferencesKey
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.catch
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import java.time.LocalDateTime

/** Its own file, so reading the settings stays cheap however much the log holds. */
private val Context.activityStore: DataStore<Preferences> by preferencesDataStore("activity")

/** The activity log, the "Not now" memory and how far app use was imported (ms), as read from storage. */
data class ActivityState(
    val log: ActivityLog = ActivityLog(), val quiet: Quiet = Quiet(), val importedTo: Long = 0,
    /** When the launcher last saw the phone on a Wi-Fi marked Home (local minutes; 0 never): "just left home" goes by it. */
    val homeSeen: Long = 0,
    val loaded: Boolean = false,
)

/**
 * Where Routines keep what they learn: in this app's own storage on this device, in a file of its own. Nothing here is
 * synced, backed up or sent anywhere (the launcher has no internet permission). What is older than 60 days is left
 * out on every read and dropped on every write.
 */
class RoutineStore private constructor(private val app: Context) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    val state: StateFlow<ActivityState> = app.activityStore.data
        .catch { emit(emptyPreferences()) } // an unreadable file starts over empty
        .map { p ->
            val now = LocalDateTime.now()
            ActivityState(
                ActivityCodec.decode(p[LOG], Routine.today(now)), ActivityCodec.decodeQuiet(p[QUIET], localMinutes(now)),
                p[IMPORTED] ?: 0L, homeSeen = p[HOME_SEEN] ?: 0L, loaded = true,
            )
        }
        .stateIn(scope, SharingStarted.Eagerly, ActivityState())

    private fun write(change: (MutablePreferences) -> Unit) {
        scope.launch { runCatching { app.activityStore.edit(change) } }
    }

    private fun log(change: (ActivityLog, LocalDateTime) -> ActivityLog) = write { p ->
        val now = LocalDateTime.now()
        val old = ActivityCodec.decode(p[LOG], Routine.today(now))
        val next = Activity.recent(change(old, now), Routine.today(now))
        p[LOG] = ActivityCodec.encode(next)
    }

    /** [key] was opened from the launcher now. The caller checks that suggestions are on. */
    fun record(key: String, moving: Boolean, headphones: Boolean, away: Boolean = false) = log { l, now -> Activity.record(l, key, now, moving, headphones, away = away) }

    /** The phone is on a Home Wi-Fi now. Written at most every few minutes, not on every look. */
    fun sawHome() {
        val now = localMinutes(LocalDateTime.now())
        if (now - state.value.homeSeen < 5) return
        write { it[HOME_SEEN] = now }
    }

    /** App use imported from Android, up to [until] (ms). */
    fun imported(opens: List<Pair<LocalDateTime, String>>, until: Long) = write { p ->
        val now = LocalDateTime.now()
        val old = ActivityCodec.decode(p[LOG], Routine.today(now))
        val began = if (old.began == 0L && opens.isNotEmpty()) localMinutes(now) else old.began
        p[LOG] = ActivityCodec.encode(Activity.recordAll(old.copy(began = began), opens, Routine.today(now)))
        p[IMPORTED] = until
    }

    /** Forgets the apps of the [gone] packages (uninstalled). */
    fun prune(gone: Set<String>) = log { l, _ -> Activity.prune(l, l.cells.keys.map { it.key }.filterNot { dev.orbit.launcher.apps.AppKeys.pkg(it) in gone }.toSet()) }

    fun quiet(change: (Quiet) -> Quiet) = write { p ->
        val now = localMinutes(LocalDateTime.now())
        p[QUIET] = ActivityCodec.encode(Activity.recent(change(ActivityCodec.decodeQuiet(p[QUIET], now)), now))
    }

    /** "Clear suggestion history": the log and every "Not now". Import starts again from now, so what was cleared doesn't come back. */
    fun clear() = write { it.remove(LOG); it.remove(QUIET); it[IMPORTED] = System.currentTimeMillis() }

    companion object {
        private val LOG = stringPreferencesKey("log")
        private val QUIET = stringPreferencesKey("quiet")
        private val IMPORTED = longPreferencesKey("imported_to")
        private val HOME_SEEN = longPreferencesKey("home_seen")

        @Volatile private var instance: RoutineStore? = null
        fun get(context: Context): RoutineStore = instance ?: synchronized(this) {
            instance ?: RoutineStore(context.applicationContext).also { instance = it }
        }
    }
}
