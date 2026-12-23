// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.apps

import android.app.Notification
import android.app.NotificationManager
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.os.Build
import android.provider.Settings
import android.service.notification.NotificationListenerService
import android.service.notification.StatusBarNotification
import androidx.core.app.NotificationManagerCompat
import dev.orbit.launcher.settings.PrefsStore
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelChildren
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

/**
 * Which apps have a notification waiting, for the suggestions and the dot on an icon. It exists in memory only, as
 * one [AppNotes] per package (how many, the newest, whether any of them alerts), and is gone with the process.
 */
object NoteSignals {
    private val _notes = MutableStateFlow<Map<String, AppNotes>>(emptyMap())
    val notes: StateFlow<Map<String, AppNotes>> = _notes.asStateFlow()

    /** Counts up each time the listener has read the notifications afresh after connecting. */
    private val _connects = MutableStateFlow(0)
    val connects: StateFlow<Int> = _connects.asStateFlow()

    internal fun set(notes: Map<String, AppNotes>) { _notes.value = notes }
    internal fun connected() { _connects.value += 1 }
    internal fun clear() { _notes.value = emptyMap() }

    /** Whether the user gave Orbit Launcher Android's notification access. */
    fun granted(context: Context): Boolean = NotificationManagerCompat.getEnabledListenerPackages(context).contains(context.packageName)

    /** Asks Android to connect the listener again after it let go of it ([NotesListener] does that while the switch is off). */
    fun rebind(context: Context) {
        runCatching { NotificationListenerService.requestRebind(ComponentName(context, NotesListener::class.java)) }
    }

    /** Android's own notification-access screen, on Orbit Launcher's entry where the system can open that. */
    fun openAccess(context: Context) {
        val detail = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            Intent(Settings.ACTION_NOTIFICATION_LISTENER_DETAIL_SETTINGS)
                .putExtra(Settings.EXTRA_NOTIFICATION_LISTENER_COMPONENT_NAME, ComponentName(context, NotesListener::class.java).flattenToString())
        } else null
        val list = Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)
        for (intent in listOfNotNull(detail, list)) {
            if (runCatching { context.startActivity(intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }.isSuccess) return
        }
    }
}

/**
 * Orbit Launcher's notification listener, for "Use notifications for suggestions". Android connects it only after the
 * user turned on notification access for Orbit Launcher, and it lets go again by itself whenever that switch (or
 * suggestions as a whole) is off in the launcher's settings.
 *
 * Of a notification it looks at five things: the package that posted it, when, whether it is ongoing, whether it is
 * silent, and what kind it is marked as (its category, and whether Android counts it as a conversation). It never looks at a title, a text, a person, a picture or an action, keeps no notification, writes
 * nothing to storage and sends nothing anywhere (the launcher can't go online). The list it holds is [NoteSignals].
 * NotesListenerTest reads this file and fails when it starts to touch a notification's content or the disk.
 */
class NotesListener : NotificationListenerService() {
    private companion object {
        val PERSONAL = setOf(
            Notification.CATEGORY_MESSAGE, Notification.CATEGORY_EMAIL, Notification.CATEGORY_CALL, Notification.CATEGORY_MISSED_CALL,
            Notification.CATEGORY_REMINDER, Notification.CATEGORY_EVENT, Notification.CATEGORY_ALARM,
        )
        val OFFERS = setOf(Notification.CATEGORY_PROMO, Notification.CATEGORY_RECOMMENDATION)
    }
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private var pending: Job? = null

    override fun onListenerConnected() {
        scope.coroutineContext.cancelChildren()
        scope.launch {
            PrefsStore.get(this@NotesListener).prefs.filter { it.loaded }.map { it.suggest && it.suggestNotes }.distinctUntilChanged().collect { wanted ->
                if (wanted) { read(); NoteSignals.connected() } else { NoteSignals.clear(); runCatching { requestUnbind() } }
            }
        }
    }

    override fun onListenerDisconnected() {
        scope.coroutineContext.cancelChildren()
        NoteSignals.clear()
    }

    override fun onDestroy() {
        scope.coroutineContext.cancelChildren()
        NoteSignals.clear()
        super.onDestroy()
    }

    override fun onNotificationPosted(sbn: StatusBarNotification?) = readSoon()
    override fun onNotificationRemoved(sbn: StatusBarNotification?) = readSoon()
    override fun onNotificationRankingUpdate(rankingMap: RankingMap?) = readSoon()

    /** A burst of changes (a download's progress, a chat catching up) is read once. */
    private fun readSoon() {
        if (pending?.isActive == true) return
        pending = scope.launch { delay(300); read() }
    }

    private fun read() {
        val wanted = PrefsStore.get(this).prefs.value.let { it.loaded && it.suggest && it.suggestNotes }
        if (!wanted) { NoteSignals.clear(); return }
        val showing = runCatching { activeNotifications }.getOrNull() ?: return
        val ranking = runCatching { currentRanking }.getOrNull()
        val rank = Ranking()
        NoteSignals.set(NoteSignal.fold(showing.map { sbn ->
            val flags = sbn.notification?.flags ?: 0
            Seen(
                pkg = sbn.packageName.orEmpty(),
                at = sbn.postTime / 60_000L,
                ongoing = sbn.isOngoing || !sbn.isClearable || flags and Notification.FLAG_FOREGROUND_SERVICE != 0,
                silent = ranking != null && ranking.getRanking(sbn.key, rank) && rank.importance < NotificationManager.IMPORTANCE_DEFAULT,
                summary = flags and Notification.FLAG_GROUP_SUMMARY != 0,
                // From a person (a chat, a call, a mail, a reminder you set): an offer or a "you may like" never is.
                personal = sbn.notification?.category in PERSONAL ||
                    (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S && ranking != null && ranking.getRanking(sbn.key, rank) && rank.isConversation),
                offer = sbn.notification?.category in OFFERS,
            )
        }, self = packageName))
    }
}
