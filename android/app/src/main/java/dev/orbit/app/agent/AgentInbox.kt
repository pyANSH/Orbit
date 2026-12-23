// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import androidx.core.app.NotificationCompat
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.notify.ActionReceiver
import dev.orbit.app.notify.Notifier
import dev.orbit.app.ui.MainActivity
import dev.orbit.shared.AgentItem
import dev.orbit.shared.AgentMsg
import dev.orbit.shared.AgentMsgs
import dev.orbit.shared.AgentOpenResult
import dev.orbit.shared.ApiResult
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.concurrent.ConcurrentHashMap

/**
 * Agent messages on the phone (docs/NOTES.md 6): the inbox of every paired PC as one list, and answering. Nothing
 * runs in the background for it: the list is fetched while its screen is open (every ~10 s), when Orbit comes to the
 * front, and when a PC's `alert` arrives — which gets an "Answer" / "Open" action when an agent is behind it.
 */
class AgentInbox private constructor(private val app: Context) {
    data class State(
        val items: List<AgentItem> = emptyList(),
        /** At least one PC answered since the app started. */
        val loaded: Boolean = false,
        val loading: Boolean = false,
        /** No PC answered the last fetch: why (not in reach, notifications not allowed, old Orbit). */
        val error: String? = null,
        /** PCs that refused although others answered ("Desk doesn't share notifications…"). */
        val refused: List<String> = emptyList(),
        val at: Long = 0,
    ) {
        val unread: Int get() = AgentMsgs.unread(items)
        fun item(key: String?): AgentItem? = items.firstOrNull { it.key == key }
    }

    private val repo get() = OrbitRepository.get(app)
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    /** What each PC said last: PCs out of reach keep showing what is known of them. */
    private val perPc = ConcurrentHashMap<String, Pair<String, List<AgentMsg>>>()
    private val _state = MutableStateFlow(State())
    val state: StateFlow<State> = _state

    fun requestRefresh() { scope.launch { runCatching { refresh() } } }

    /** Fetches the inbox of every paired PC ([only]: just that one) and merges what answered. */
    suspend fun refresh(only: String? = null) = withContext(Dispatchers.IO) {
        val s = repo.settings.snapshot()
        val paired = s.agents.associate { it.id to it.name }
        perPc.keys.filter { it !in paired }.forEach { perPc.remove(it) }
        val ids = if (only != null) listOfNotNull(only.takeIf { it in paired }) else paired.keys.toList()
        if (ids.isEmpty()) {
            _state.value = State(merged(), loaded = true, error = if (paired.isEmpty()) "Pair a PC to hear from its AI agents" else null, at = System.currentTimeMillis())
            return@withContext
        }
        _state.update { it.copy(loading = true) }
        val results = coroutineScope {
            ids.map { id -> async { id to repo.callAgentById(id, TIMEOUT) { agentMessages() } } }.awaitAll()
        }
        var answered = 0
        val refused = mutableListOf<String>()
        var unreachable = 0
        for ((id, r) in results) {
            val name = pcName(id, paired[id])
            when (r) {
                is ApiResult.Ok -> { answered++; perPc[id] = name to r.value.messages }
                is ApiResult.Err -> if (r.code == 0) unreachable++ else refused += AgentMsgs.errorText(r.code, r.message, name)
            }
        }
        _state.update { old ->
            if (only != null) old.copy(items = merged(), loaded = old.loaded || answered > 0, loading = false)
            else State(
                merged(), loaded = old.loaded || answered > 0, loading = false,
                error = if (answered > 0) null else refused.firstOrNull() ?: if (unreachable == 1 && ids.size == 1) "${pcName(ids[0], paired[ids[0]])} isn't in reach" else "None of your PCs is in reach",
                refused = if (answered > 0) refused else emptyList(), at = if (answered > 0) System.currentTimeMillis() else old.at,
            )
        }
    }

    private fun merged(): List<AgentItem> = AgentMsgs.merge(HashMap(perPc))

    /** Debug DemoMode only (src/debug): what a demo PC "said", kept like the messages of a PC out of reach. */
    internal fun demoSeed(pcId: String, pcName: String, messages: List<AgentMsg>) {
        perPc[pcId] = pcName to messages
        _state.update { it.copy(items = merged(), loaded = true) }
    }

    private fun pcName(id: String, stored: String?): String =
        repo.state.value.device(id)?.name?.takeIf { it.isNotBlank() } ?: stored?.takeIf { it.isNotBlank() } ?: "PC"

    private fun put(pcId: String, m: AgentMsg) {
        val (name, list) = perPc[pcId] ?: return
        perPc[pcId] = name to list.map { if (it.id == m.id) m else it }
        _state.update { it.copy(items = merged()) }
    }

    /** Answers an open question on the PC that owns it. Null = done, else why not. */
    suspend fun answer(item: AgentItem, answer: String): String? {
        AgentMsgs.answerProblem(item.msg, answer)?.let { return it }
        if (dev.orbit.app.BuildConfig.DEBUG && repo.demo != null) { // src/debug DemoMode: the demo PC "takes" the answer
            put(item.pcId, item.msg.copy(state = AgentMsg.ANSWERED, answer = answer.trim(), answeredBy = "this phone"))
            return null
        }
        return when (val r = repo.callAgentById(item.pcId, TIMEOUT) { agentAnswer(item.msg.id, answer.trim()) }) {
            is ApiResult.Ok -> { put(item.pcId, r.value); cancelNotification(item); null }
            is ApiResult.Err -> {
                if (r.code == 409 || r.code == 404) runCatching { refresh(item.pcId) } // answered elsewhere meanwhile: show how it stands
                AgentMsgs.errorText(r.code, r.message, item.pcName)
            }
        }
    }

    /** Answers a form on its PC (PROTOCOL 67): every answer together. Null = sent, else what to tell the user. */
    suspend fun answerForm(item: AgentItem, answers: List<String>): String? {
        AgentMsgs.formProblem(item.msg, answers)?.let { return it }
        val clean = answers.map { it.trim() }
        if (dev.orbit.app.BuildConfig.DEBUG && repo.demo != null) {
            put(item.pcId, item.msg.copy(state = AgentMsg.ANSWERED, answers = clean, answeredBy = "this phone"))
            return null
        }
        return when (val r = repo.callAgentById(item.pcId, TIMEOUT) { agentAnswers(item.msg.id, clean) }) {
            is ApiResult.Ok -> { put(item.pcId, r.value); cancelNotification(item); null }
            is ApiResult.Err -> {
                if (r.code == 409 || r.code == 404) runCatching { refresh(item.pcId) }
                AgentMsgs.errorText(r.code, r.message, item.pcName)
            }
        }
    }

    /** Dismisses a message on its PC (an open question ends unanswered; an urgent one stops ringing everywhere). */
    suspend fun dismiss(item: AgentItem): String? = when (val r = repo.callAgentById(item.pcId, TIMEOUT) { agentDismiss(item.msg.id) }) {
        is ApiResult.Ok -> { put(item.pcId, r.value); cancelNotification(item); null }
        is ApiResult.Err -> AgentMsgs.errorText(r.code, r.message, item.pcName)
    }

    /** "Delete all" on every PC that answered: open questions stay. Null = done, else why not. */
    suspend fun deleteAll(): String? {
        val gone = AgentMsgs.deletable(_state.value.items).groupBy { it.pcId }
        if (dev.orbit.app.BuildConfig.DEBUG && repo.demo != null) {
            gone.keys.forEach(::dropDeleted)
            return null
        }
        val results = coroutineScope { gone.map { (pc, items) -> async(Dispatchers.IO) { items to deleteAll(pc, items) } }.awaitAll() }
        var why: String? = null
        for ((items, r) in results) when (r) {
            is ApiResult.Ok -> { items.forEach(::cancelNotification); dropDeleted(items[0].pcId) }
            is ApiResult.Err -> why = why ?: if (r.code == 0) "${items[0].pcName} isn't in reach. Its messages are still there." else AgentMsgs.errorText(r.code, r.message, items[0].pcName)
        }
        runCatching { refresh() }
        return why
    }

    private suspend fun deleteAll(pc: String, items: List<AgentItem>): ApiResult<Unit> {
        val r = repo.callAgentById(pc, TIMEOUT) { agentDeleteAll() }
        if (r !is ApiResult.Err || !AgentMsgs.noDeleteAll(r.code)) return r
        for (item in items) { // a PC from before "Delete all": one by one; one that is gone already is fine
            val one = repo.callAgentById(pc, TIMEOUT) { agentDelete(item.msg.id) }
            if (one is ApiResult.Err && one.code != 404) return one
        }
        return ApiResult.Ok(Unit, 0)
    }

    private fun dropDeleted(pc: String) {
        perPc[pc]?.let { (name, list) -> perPc[pc] = name to list.filter { it.state == AgentMsg.OPEN } }
        _state.update { it.copy(items = merged()) }
    }

    /** What asking a PC to open the agent's app came to: [text] to show, [ok] = it opened (or will after sign-in). */
    data class Opened(val ok: Boolean, val text: String)

    /**
     * Asks the PC that owns [item] to open the agent's app on its chat (PROTOCOL 42.6). A message that is gone
     * refreshes the list; one with no app to open (409) loses its button.
     */
    suspend fun openOnPc(item: AgentItem): Opened {
        val app = item.msg.openApp ?: return Opened(false, "There's no app to open for this message")
        if (dev.orbit.app.BuildConfig.DEBUG && repo.demo != null) return Opened(true, AgentMsgs.openedText(AgentOpenResult(ok = true), item.pcName, app.label))
        return when (val r = repo.callAgentById(item.pcId, TIMEOUT) { agentOpen(item.msg.id) }) {
            is ApiResult.Ok -> Opened(true, AgentMsgs.openedText(r.value, item.pcName, app.label))
            is ApiResult.Err -> {
                when (r.code) {
                    404 -> runCatching { refresh(item.pcId) }
                    409 -> perPc[item.pcId]?.second?.firstOrNull { it.id == item.msg.id }?.let { put(item.pcId, it.copy(open = null)) }
                }
                Opened(false, AgentMsgs.openErrorText(r.code, r.message, item.pcName))
            }
        }
    }

    /** [openOnPc] for message [id] of PC [pcId] (a notification's button), fetching that PC's list when it isn't known yet. */
    suspend fun openOnPc(pcId: String, id: String): Opened {
        val key = "$pcId/$id"
        val item = _state.value.item(key) ?: run { runCatching { refresh(pcId) }; _state.value.item(key) }
            ?: return Opened(false, "That message is gone")
        return openOnPc(item)
    }

    /** Marks messages read on their PCs ([items] null = everything shown). */
    suspend fun markRead(items: List<AgentItem>? = null) {
        val unread = (items ?: _state.value.items).filter { !it.msg.read }
        if (unread.isEmpty()) return
        // Shown as read at once; the PCs are told after.
        for ((pc, list) in unread.groupBy { it.pcId }) {
            val ids = list.mapTo(HashSet()) { it.msg.id }
            perPc[pc]?.let { (name, all) -> perPc[pc] = name to all.map { if (it.id in ids) it.copy(read = true) else it } }
        }
        _state.update { it.copy(items = merged()) }
        withContext(Dispatchers.IO) {
            for ((pc, list) in unread.groupBy { it.pcId }) repo.callAgentById(pc, TIMEOUT) { agentRead(list.map { it.msg.id }) }
        }
    }

    // ---- an alert from a PC: is an agent behind it? ----

    /**
     * A PC's `alert` was just shown as notification [tag]. When it is about an agent message, the notification now
     * opens that message, and offers "Answer" while it is an open question.
     */
    fun onAlert(pcId: String, from: String, title: String, text: String, tag: String) {
        scope.launch {
            runCatching { refresh(pcId) }
            val m = AgentMsgs.forAlert(perPc[pcId]?.second.orEmpty(), title) ?: return@launch
            val key = "$pcId/${m.id}"
            val open = openIntent(app, key)
            val b = Notifier.builder(app, Notifier.CH_ALERTS)
                .setContentTitle("$from: ${title.take(200)}")
                .setContentText(text)
                .setStyle(NotificationCompat.BigTextStyle().bigText(text))
                .setAutoCancel(true)
                .setOnlyAlertOnce(true) // the same notification, now with somewhere to go
                .setContentIntent(open)
            if (AgentMsgs.isOpen(m)) {
                b.addAction(R.drawable.ic_send, "Answer", open)
                m.expiresAt?.let { b.setTimeoutAfter((it.toEpochMilli() - System.currentTimeMillis()).coerceAtLeast(1000)) }
            } else b.addAction(R.drawable.ic_external, "Open", open)
            // Back to the agent's chat on the PC (PROTOCOL 42.6); only once the phone is unlocked (it acts on the PC).
            m.openApp?.let { o ->
                b.addAction(NotificationCompat.Action.Builder(R.drawable.ic_external, o.label, Notifier.broadcast(app, ActionReceiver.AGENT_OPEN,
                    mapOf(ActionReceiver.EXTRA_FROM to pcId, ActionReceiver.EXTRA_ID to m.id))).setAuthenticationRequired(true).build())
            }
            Notifier.post(app, tag, Notifier.ID_ITEM, b.build())
            tags[key] = tag
        }
    }

    private val tags = ConcurrentHashMap<String, String>()

    private fun cancelNotification(item: AgentItem) { tags.remove(item.key)?.let { Notifier.cancel(app, it, Notifier.ID_ITEM) } }

    companion object {
        private const val TIMEOUT = 6000

        @Volatile private var instance: AgentInbox? = null

        fun get(context: Context): AgentInbox = instance ?: synchronized(this) {
            instance ?: AgentInbox(context.applicationContext).also { instance = it }
        }

        /** Opens an agent's hosted app ([dev.orbit.shared.AgentOpen.web], always `https://`) in the browser. False = nothing could. */
        fun openWeb(context: Context, url: String): Boolean {
            if (!url.startsWith("https://", ignoreCase = true)) return false
            val i = Intent(Intent.ACTION_VIEW, android.net.Uri.parse(url)).addCategory(Intent.CATEGORY_BROWSABLE)
            if (context !is android.app.Activity) i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            return runCatching { context.startActivity(i) }.isSuccess
        }

        /** Shows [text] briefly (the agent screens and notification buttons say how opening went this way). */
        fun toast(context: Context, text: String, long: Boolean = false) =
            android.widget.Toast.makeText(context.applicationContext, text, if (long) android.widget.Toast.LENGTH_LONG else android.widget.Toast.LENGTH_SHORT).show()

        /** Opens Orbit on the agent inbox, on message [key] (`pcId/msgId`) when given. [morning]: from that PC's Morning card. */
        fun openIntent(context: Context, key: String?, morning: String? = null): PendingIntent {
            val i = Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
                .putExtra(MainActivity.EXTRA_AGENT, key.orEmpty())
            morning?.let { i.putExtra(MainActivity.EXTRA_MORNING, it) }
            return PendingIntent.getActivity(context, "agent:$key${morning?.let { "|morning:$it" }.orEmpty()}".hashCode(), i, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        }
    }
}
