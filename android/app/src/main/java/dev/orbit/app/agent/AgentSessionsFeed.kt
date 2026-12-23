// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.content.Context
import dev.orbit.app.BuildConfig
import dev.orbit.app.data.OrbitRepository
import dev.orbit.shared.AgentSessionList
import dev.orbit.shared.AgentSessions
import dev.orbit.shared.ApiResult
import dev.orbit.shared.PcSession
import dev.orbit.shared.SessionView
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.withContext
import java.util.concurrent.ConcurrentHashMap

/**
 * The coding agents' sessions of every paired PC, and one session's page (docs/PROTOCOL.md 62). Fetched only while the
 * Agents screen shows. Code changes and output stay in the page's memory: nothing of them is stored or logged.
 */
class AgentSessionsFeed private constructor(private val app: Context) {
    private val repo get() = OrbitRepository.get(app)
    private val perPc = ConcurrentHashMap<String, Pair<String, AgentSessionList>>()
    private val _list = MutableStateFlow<List<PcSession>>(emptyList())
    val list: StateFlow<List<PcSession>> = _list
    private val demo get() = BuildConfig.DEBUG && repo.demo != null
    private var demoViews = mapOf<String, SessionView>()

    /** A PC that didn't answer keeps what it said last; one that refuses or has no sessions route shows none. */
    suspend fun refresh() = withContext(Dispatchers.IO) {
        if (demo) return@withContext
        val paired = repo.settings.snapshot().agents.associate { it.id to it.name }
        perPc.keys.filter { it !in paired }.forEach { perPc.remove(it) }
        coroutineScope {
            paired.map { (id, stored) -> async {
                when (val r = repo.callAgentById(id, TIMEOUT) { agentSessions() }) {
                    is ApiResult.Ok -> perPc[id] = (repo.state.value.device(id)?.name?.ifBlank { null } ?: stored.ifBlank { "PC" }) to r.value
                    is ApiResult.Err -> if (r.code != 0) perPc.remove(id)
                }
            } }.awaitAll()
        }
        _list.value = AgentSessions.merge(HashMap(perPc))
    }

    suspend fun view(s: PcSession): ApiResult<SessionView> {
        if (demo) return demoViews[s.key]?.let { ApiResult.Ok(it, 0) } ?: ApiResult.Err(404, "that session isn't there any more")
        return repo.callAgentById(s.pcId, TIMEOUT) { agentSession(s.session.id) }
    }

    /** Null = the PC took the message (it may still wait there), else why not. */
    suspend fun send(s: PcSession, text: String, resume: Boolean): String? {
        AgentSessions.problem(text)?.let { return it }
        if (demo) return "This is a demo"
        return when (val r = repo.callAgentById(s.pcId, TIMEOUT) { agentPrompt(s.session.id, text.trim(), resume) }) {
            is ApiResult.Ok -> null
            is ApiResult.Err -> if (r.code == 0 && !r.unreachable) "${s.pcName} didn't answer. Check below whether your message arrived before you send it again."
                else AgentSessions.errorText(r.code, r.message, s.pcName)
        }
    }

    suspend fun stop(s: PcSession, prompt: String): String? = when (val r = repo.callAgentById(s.pcId, TIMEOUT) { agentPromptStop(prompt) }) {
        is ApiResult.Ok -> null
        is ApiResult.Err -> AgentSessions.errorText(r.code, r.message, s.pcName)
    }

    /** Debug DemoMode only (src/debug). */
    internal fun demoSeed(pcId: String, pcName: String, views: List<SessionView>) {
        demoViews = views.associateBy { "$pcId/${it.session.id}" }
        _list.value = AgentSessions.merge(mapOf(pcId to (pcName to AgentSessionList(views.filter { !it.ended }.map { it.session }, views.filter { it.ended }.map { it.session }))))
    }

    companion object {
        private const val TIMEOUT = 6000

        @Volatile private var instance: AgentSessionsFeed? = null

        fun get(context: Context): AgentSessionsFeed = instance ?: synchronized(this) {
            instance ?: AgentSessionsFeed(context.applicationContext).also { instance = it }
        }
    }
}
