// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.demo

import android.content.Context
import dev.orbit.app.agent.AgentCallCenter
import dev.orbit.app.agent.LiveCallCenter
import dev.orbit.app.agent.LiveLink
import dev.orbit.app.data.OrbitSettings
import dev.orbit.shared.AgentCallBody
import dev.orbit.shared.AgentSpeechText
import dev.orbit.shared.ApiResult
import dev.orbit.shared.LiveCallRef
import dev.orbit.shared.LiveCallView
import dev.orbit.shared.LiveCalls
import dev.orbit.shared.LiveDoing
import dev.orbit.shared.LiveLine
import dev.orbit.shared.LiveLineRequest
import dev.orbit.shared.LiveLineSent
import dev.orbit.shared.LivePending
import dev.orbit.shared.Times
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import java.time.Instant

/** DEBUG BUILDS ONLY: a live call whose agent and PC are this script, to look at the call screen without a PC. */
internal class DemoLiveCall private constructor(private val ctx: Context, private val id: String) : LiveLink {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private val call = MutableStateFlow(LiveCallView(
        id = id, agent = "Claude Code", topic = "The header fix is ready, one choice is yours", reason = "Two ways to fix it, and they look different",
        device = "Desk PC", project = "website", branch = "fix/header", app = "T3 Code", state = LiveCallView.RINGING, started = Times.now(), rev = 1, msg = "m-$id",
        doing = LiveDoing("working", "Bash", "npm run test"),
    ).with(LiveLine.AGENT, "The header works on phones again. Should it stay at the top while scrolling?", listOf("Yes, keep it", "No, let it scroll")))
    private var replies = 0
    private var acting: Job? = null

    override suspend fun view(id: String, rev: Int, waitSec: Int): ApiResult<LiveCallView> {
        if (rev > 0 && waitSec > 0) withTimeoutOrNull(waitSec * 1000L) { call.first { it.rev > rev } }
        return now()
    }

    override suspend fun join(id: String, mode: String) = mode(id, mode, null)

    override suspend fun mode(id: String, mode: String, why: String?): ApiResult<LiveCallView> {
        delay(300)
        val me = OrbitSettings.get(ctx).phoneId()
        change {
            when {
                mode == LiveCalls.VOICE -> it.copy(state = LiveCallView.LIVE, voiceBy = me, voiceName = "This phone", joined = it.joined.ifBlank { Times.now() })
                why == "silent" || why == "dnd" -> if (it.joined.isBlank()) it.copy(quiet = true) else it.copy(state = LiveCallView.TEXT, voiceBy = "")
                else -> it.copy(state = LiveCallView.TEXT, voiceBy = "", joined = it.joined.ifBlank { Times.now() })
            }
        }
        return now()
    }

    override suspend fun line(id: String, line: LiveLineRequest): ApiResult<LiveLineSent> {
        delay(400)
        change { it.with(LiveLine.USER, line.text, by = "This phone", spoken = line.spoken, interrupted = line.interrupted) }
        val seq = call.value.last
        acting?.cancel()
        acting = scope.launch { act() }
        return ApiResult.Ok(LiveLineSent(true, seq), 0)
    }

    override suspend fun end(id: String): ApiResult<LiveCallView> {
        acting?.cancel()
        change { it.copy(state = LiveCallView.ENDED, endReason = "user", ended = Times.now(), voiceBy = "") }
        return now()
    }

    override suspend fun speech(id: String, pcm: ByteArray): ApiResult<AgentSpeechText> = ApiResult.Err(503, "The demo can't write down speech")

    private fun now(): ApiResult<LiveCallView> = ApiResult.Ok(call.value, 0)
    private fun change(f: (LiveCallView) -> LiveCallView) = call.update { if (it.over) it else f(it).copy(rev = it.rev + 1) }

    /** The agent takes the user's lines, works, and says the next thing. */
    private suspend fun act() {
        delay(1500)
        change { v -> v.copy(lines = v.lines.map { if (it.agent) it else it.copy(heard = true) }, doing = LiveDoing("working", "Edit", "src/styles/layout.css")) }
        delay(3000)
        when (replies++) {
            0 -> change { it.with(LiveLine.AGENT, "Okay. I am changing that now, and then I run the tests on three screen sizes. Tell me if anything else comes to mind.") }
            1 -> change {
                it.with(LiveLine.AGENT, "Done, all tests pass. To publish the preview I need your approval on the screen.")
                    .copy(pending = LivePending("q1", "Run: npm run deploy -- --preview"), doing = LiveDoing("needs"))
            }
            else -> change { it.with(LiveLine.AGENT, "Got it. Anything else?", listOf("No, that is all")).copy(pending = null, doing = LiveDoing("idle")) }
        }
    }

    private fun LiveCallView.with(from: String, text: String, options: List<String> = emptyList(), by: String = "", spoken: Boolean = false, interrupted: Boolean = false) =
        copy(first = 1, last = last + 1, lines = lines + LiveLine(last + 1, from, text, options, by, spoken, interrupted, at = Times.now()))

    companion object {
        /** Claude Code on [pcName] calls this phone now. */
        fun ring(ctx: Context, pc: String, pcName: String) {
            val app = ctx.applicationContext
            LiveCallCenter.stop()
            val d = DemoLiveCall(app, "demo-${System.currentTimeMillis()}")
            LiveCallCenter.demo = d
            val v = d.call.value
            AgentCallCenter.onCall(app, pc, pcName, AgentCallBody(
                id = v.msg, pc = pc, pcName = pcName, agent = v.agent, title = v.topic, body = v.lines.first().text, reason = v.reason,
                expires = Times.format(Instant.now().plusSeconds(60)), live = LiveCallRef(d.id, v.topic),
            ))
        }

        fun clear() {
            LiveCallCenter.stop()
            LiveCallCenter.demo = null
        }
    }
}
