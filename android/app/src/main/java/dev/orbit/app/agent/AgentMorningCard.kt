// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.agent

import android.content.Context
import android.view.View
import android.widget.RemoteViews
import androidx.core.app.NotificationCompat
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.notify.ActionReceiver
import dev.orbit.app.notify.Notifier
import dev.orbit.shared.AgentMorning
import dev.orbit.shared.AgentMorningBody
import java.time.Instant

/**
 * The Morning card of a paired PC (docs/PROTOCOL.md 63) as a quiet notification: opened out, each line opens its
 * message in Orbithread. The PC hears when it was opened or swiped away, so no other device shows it.
 */
object AgentMorningCard {
    private val ROWS = intArrayOf(R.id.am_line1, R.id.am_line2, R.id.am_line3, R.id.am_line4, R.id.am_line5, R.id.am_line6)

    private fun tag(pc: String) = "agent-morning:$pc"

    fun show(context: Context, pcId: String, pcName: String, b: AgentMorningBody) {
        val stays = AgentMorning.stays(b, Instant.now()) ?: return
        val app = context.applicationContext
        val lines = b.lines.take(AgentMorning.LINES)
        val big = RemoteViews(app.packageName, R.layout.agent_morning).apply {
            setTextViewText(R.id.am_title, b.title)
            ROWS.forEachIndexed { i, row ->
                val l = lines.getOrNull(i)
                setViewVisibility(row, if (l == null) View.GONE else View.VISIBLE)
                if (l != null) {
                    setTextViewText(row, AgentMorning.line(l))
                    setOnClickPendingIntent(row, AgentInbox.openIntent(app, if (l.id.isEmpty()) "" else "$pcId/${l.id}", morning = pcId))
                }
            }
            val more = AgentMorning.more(b)
            setViewVisibility(R.id.am_more, if (more == null) View.GONE else View.VISIBLE)
            setTextViewText(R.id.am_more, more.orEmpty())
        }
        val n = Notifier.builder(app, Notifier.CH_MORNING)
            .setContentTitle(b.title.take(200))
            .setContentText(pcName)
            .setSubText(pcName)
            .setCustomBigContentView(big)
            .setStyle(NotificationCompat.DecoratedCustomViewStyle())
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .setAutoCancel(true)
            .setTimeoutAfter(stays)
            .setContentIntent(AgentInbox.openIntent(app, "", morning = pcId))
            .setDeleteIntent(Notifier.broadcast(app, ActionReceiver.AGENT_MORNING_SEEN, mapOf(ActionReceiver.EXTRA_FROM to pcId)))
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setPublicVersion(Notifier.builder(app, Notifier.CH_MORNING).setContentTitle("Morning card").setContentText("Unlock to see what your agents did").build())
            .build()
        Notifier.post(app, tag(pcId), Notifier.ID_ITEM, n)
    }

    fun end(context: Context, pcId: String) = Notifier.cancel(context.applicationContext, tag(pcId), Notifier.ID_ITEM)

    /** Tells the PC the card was seen here: [msgId] was opened from it, or (null) the whole card opened or swiped away. */
    suspend fun seen(context: Context, pcId: String, msgId: String? = null) {
        val app = context.applicationContext
        if (msgId == null) end(app, pcId)
        OrbitRepository.get(app).callAgentById(pcId, 6000) { agentMorningSeen(listOfNotNull(msgId)) }
    }
}
