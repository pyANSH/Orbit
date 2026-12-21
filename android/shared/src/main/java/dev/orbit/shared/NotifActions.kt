// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

/**
 * Replies and buttons for this phone's notifications from a paired PC (PROTOCOL 47), the parts without Android: which
 * buttons a notification offers, the bounded store of their handles, and the checks a request must pass.
 */
object NotifActions {
    /** Buttons offered per notification. */
    const val MAX = 6
    /** Characters of a button's label. */
    const val MAX_TITLE = 40
    /** Characters of a reply. */
    const val MAX_REPLY = 4000
    /** Notifications whose buttons are kept (the oldest go first). */
    const val MAX_ENTRIES = 200
    /** A notification's buttons are forgotten after this even if it stays (like `notification_dismiss`'s window). */
    const val TTL_MS = 24 * 3600_000L
    /** A request older than this is answered "expired", never pressed (PCs keep it 2 min in the inbox; clocks drift). */
    const val MAX_AGE_MS = 3 * 60_000L

    const val ERR_OFF = "Replies from PCs are off on this phone"
    const val ERR_SYNC_OFF = "This phone doesn't send its notifications any more"
    const val ERR_GONE = "That notification is gone from the phone"
    const val ERR_BUTTON = "That button is gone"
    const val ERR_CHANGED = "The notification changed. Try again"
    const val ERR_EMPTY = "Type a reply first"
    const val ERR_LONG = "That reply is too long"
    const val ERR_DEAD = "That button doesn't work any more"
    const val ERR_FAILED = "The phone couldn't do that"
    const val ERR_DECLINED = "Declined on the phone"
    const val ERR_NO_ACCESS = "Orbithread can't see this phone's notifications right now"
    const val ERR_EXPIRED = "The request expired"

    /** A request sent at [sentAtMs] is too old at [nowMs]; one without a readable time counts as expired. */
    fun expired(sentAtMs: Long?, nowMs: Long): Boolean = sentAtMs == null || nowMs - sentAtMs > MAX_AGE_MS

    private val CODE_RUN = Regex("(?<!\\d)\\d{4,8}(?!\\d)")

    /**
     * A button label could carry a one-time code ("Copy 482913"): one has a lone 4–8 digit number, or the code check
     * finds a code in the notification's [title] and [text] read together with the labels ("Copy code" over a bare code). Then the notification counts as
     * having a hidden code (no buttons go to PCs) unless the user forwards codes.
     */
    fun labelsLeakCode(title: String, text: String, labels: List<String>): Boolean {
        if (labels.isEmpty()) return false
        if (labels.any { CODE_RUN.containsMatchIn(it) }) return true
        val all = text + "\n" + labels.joinToString("\n")
        return Otp.redact(title, all) != (title to all)
    }

    /** Android's `Notification.Action.SEMANTIC_ACTION_*` as the protocol's hint; null for none / unknown. */
    fun hint(semantic: Int): String? = when (semantic) {
        1 -> "reply"
        2 -> "mark_read"
        3 -> "mark_unread"
        4 -> "delete"
        5 -> "archive"
        6 -> "mute"
        7 -> "unmute"
        8 -> "thumbs_up"
        9 -> "thumbs_down"
        10 -> "call"
        else -> null
    }

    /**
     * One `Notification.Action` as plain data. [freeForm]: it has a RemoteInput that takes typed text; [otherInput]:
     * it has inputs but none takes text (choices or data only); [contextual]: added by the system (smart actions);
     * [authRequired]: the app wants the phone unlocked first; [opensActivity]: pressing it opens an app screen.
     * [activityKnown]: [opensActivity] could be checked (`PendingIntent.isActivity`, Android 12+).
     */
    data class Candidate(
        val title: String,
        val hasIntent: Boolean = true,
        val freeForm: Boolean = false,
        val otherInput: Boolean = false,
        val contextual: Boolean = false,
        val authRequired: Boolean = false,
        val opensActivity: Boolean = false,
        val semantic: Int = 0,
        val activityKnown: Boolean = true,
    )

    /**
     * Whether a notification offers its buttons at all: replies from PCs on, not an app that looks like banking or
     * security ([protectedApp]), and no one-time code hidden from it ([codeHidden]: a code's notification keeps its
     * buttons — "Copy code" and the like — on the phone).
     */
    fun offered(enabled: Boolean, protectedApp: Boolean, codeHidden: Boolean): Boolean = enabled && !protectedApp && !codeHidden

    /**
     * The buttons a PC may press, by their index among [actions]: only ones with an intent and a label, never one the
     * system added, one that wants the phone unlocked, opens a screen on the phone, or takes input other than text.
     * Where Android can't tell whether a button opens a screen (before 12), only replies and buttons the app gave a
     * meaning ([hint]: mark as read, archive, like…; Android 9+) are offered. At most [MAX]; labels cut to [MAX_TITLE]
     * without control characters.
     */
    fun choose(actions: List<Candidate>): List<NotifActionInfo> = actions.withIndex().mapNotNull { (i, a) ->
        val title = cleanTitle(a.title)
        val usable = a.hasIntent && title.isNotEmpty() && !a.contextual && !a.authRequired && !a.opensActivity &&
            !(a.otherInput && !a.freeForm) && (a.activityKnown || a.freeForm || hint(a.semantic) != null)
        if (!usable) null else NotifActionInfo(i, title, reply = a.freeForm, hint = hint(a.semantic) ?: if (a.freeForm) "reply" else null)
    }.take(MAX)

    fun cleanTitle(s: String): String =
        s.filterNot { it.isISOControl() || Character.getType(it) == Character.FORMAT.toInt() }.trim().replace(Regex("\\s+"), " ").take(MAX_TITLE)

    /** Why [req] can't be pressed on [offered] (the buttons this phone listed for its key; null = none any more); null = it can. */
    fun check(offered: List<NotifActionInfo>?, req: NotificationActionBody): String? {
        if (offered == null) return ERR_GONE
        val a = offered.firstOrNull { it.index == req.index } ?: return ERR_BUTTON
        if (req.title.isNotEmpty() && req.title != a.title) return ERR_CHANGED
        if (!a.reply) return null
        val text = req.text?.trim().orEmpty()
        return when {
            text.isEmpty() -> ERR_EMPTY
            text.length > MAX_REPLY -> ERR_LONG
            else -> null
        }
    }

    /**
     * Who may press (PROTOCOL 19.6, like `sms_send`): a paired PC the user let do this without asking ([PcGrants]),
     * not relayed, delivered by that PC itself ([PcGrants.ownDelivery]) → [Decision.ALLOW]; a paired PC otherwise → [Decision.ASK] (a confirm on the phone); anyone else →
     * [Decision.DENY]. The Msg's `origin` doesn't count: the PC sets it itself.
     */
    fun decide(pairedPc: Boolean, granted: Boolean, relayed: Boolean, from: String, deliveredBy: String?): Decision = when {
        !pairedPc || relayed -> Decision.DENY
        PcGrants.withoutAsking(pairedPc, granted, relayed, from, deliveredBy) -> Decision.ALLOW
        else -> Decision.ASK
    }
}

/**
 * Notification key → its offered buttons and their handles ([H]: `Notification.Action` on the phone), bounded to
 * [max] keys (the least recently posted go first) and [ttlMs] each. Not thread-safe: callers synchronise.
 */
class NotifActionStore<H>(private val max: Int = NotifActions.MAX_ENTRIES, private val ttlMs: Long = NotifActions.TTL_MS) {
    class Entry<H>(val pkg: String, val offered: List<NotifActionInfo>, val handles: Map<Int, H>, val at: Long)

    private val map = LinkedHashMap<String, Entry<H>>()

    val size: Int get() = map.size

    /** Stores [key]'s buttons (an empty [offered] forgets it). */
    fun put(key: String, pkg: String, offered: List<NotifActionInfo>, handles: Map<Int, H>, now: Long) {
        map.remove(key)
        if (offered.isEmpty()) return
        map[key] = Entry(pkg, offered, offered.mapNotNull { a -> handles[a.index]?.let { a.index to it } }.toMap(), now)
        prune(now)
    }

    /** [key]'s entry if it is still fresh. */
    fun get(key: String, now: Long): Entry<H>? {
        val e = map[key] ?: return null
        if (now - e.at > ttlMs) { map.remove(key); return null }
        return e
    }

    fun remove(key: String) { map.remove(key) }

    private fun prune(now: Long) {
        val it = map.entries.iterator()
        while (it.hasNext()) {
            val e = it.next()
            if (map.size > max || now - e.value.at > ttlMs) it.remove() else break
        }
    }
}
