// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.meeting

import android.content.Context
import androidx.core.app.NotificationCompat
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.msg.Messenger
import dev.orbit.app.notify.Notifier
import dev.orbit.shared.ApiResult
import dev.orbit.shared.PhoneMeetings
import dev.orbit.shared.PhoneMeetings.Job
import dev.orbit.shared.PhoneMeetings.Queue
import dev.orbit.shared.PhoneMeetings.State
import java.io.File
import java.util.concurrent.TimeUnit

/**
 * Sends the phone's recordings ([MeetingQueue]) to the PC each one chose, and follows the notes being written there.
 * Each file goes into that PC itself as a resumable upload (PROTOCOL 43.1, [Messenger.uploadTo]: after a drop or a
 * restart it goes on from what the PC has), then `POST /api/meeting/phone` hands the recording over (the same
 * `client` id each time, so a lost answer is harmless) and the phone's copy is deleted. A PC that doesn't answer is
 * tried again later with a growing wait; the run after the last one is queued by this worker itself.
 */
class MeetingSendWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    private val q = MeetingQueue.get(applicationContext)

    override suspend fun doWork(): Result {
        if (dev.orbit.shared.OrbitOff.off) return Result.success()
        q.load()
        q.sweep(System.currentTimeMillis())
        for (j in q.jobs.value) {
            if (!Queue.due(j, System.currentTimeMillis())) continue
            if (j.local) send(j) else poll(j)
        }
        scheduleNext(applicationContext, q.jobs.value)
        return Result.success()
    }

    private suspend fun send(start: Job) {
        val app = applicationContext
        var j = start
        if (j.state != State.QUEUED) j = q.update(j.client) { it.copy(state = State.QUEUED) } ?: return
        val dir = q.dir(j.client)
        // A photo that is gone (storage cleaned) is left out; the sound is the recording.
        val missing = j.photos.filter { it.name !in j.files && !File(dir, it.name).exists() }.map { it.name }.toSet()
        if (missing.isNotEmpty()) j = q.update(j.client) { it.copy(photos = it.photos.filterNot { p -> p.name in missing }) } ?: return
        if (!File(dir, j.audio).exists() && j.audio !in j.files) { q.update(j.client) { it.copy(state = State.FAILED, error = "The recording's sound is missing") }; return }
        if (j.video != null && j.video !in j.files && !File(dir, j.video!!).exists()) j = q.update(j.client) { it.copy(video = null) } ?: return

        val sizes = j.names.associateWith { File(dir, it).length() }
        val total = sizes.values.sum().coerceAtLeast(1)
        var done = j.files.keys.sumOf { sizes[it] ?: 0 }
        try {
            for (name in j.unsent) {
                val file = File(dir, name)
                val size = file.length()
                var opened = j.uploads[name] != null
                val out = Messenger.OutFile(name, size) { runCatching { file.inputStream() }.getOrNull() }
                val r = Messenger.uploadTo(app, j.pc, out, j.uploads[name],
                    onOpened = { id -> opened = true; q.update(j.client) { Queue.uploadOpened(it, name, id) } },
                    onSent = { sent -> progress(j, ((done + sent) * 100 / total).toInt()) })
                when (r) {
                    is ApiResult.Ok -> {
                        done += size
                        j = q.update(j.client) { Queue.fileSent(it, name, r.value.fileId) } ?: return
                    }
                    is ApiResult.Err -> {
                        val now = System.currentTimeMillis()
                        // The upload itself is gone on the PC, or arrived damaged: start that file again, later.
                        if (opened && r.code == 404 || r.code == 422) {
                            q.update(j.client) { Queue.failed(Queue.uploadLost(it, name), 0, r.message, now) }
                        } else q.update(j.client) { Queue.failed(it, r.code, r.message, now) }
                        return
                    }
                }
            }
            val body = PhoneMeetings.submitBody(j, j.files) ?: return
            val r = OrbitRepository.get(app).callAgentById(j.pc, 15_000) { phoneMeetingSubmit(body) }
            val now = System.currentTimeMillis()
            when (r) {
                is ApiResult.Ok -> {
                    q.update(j.client) { Queue.submitted(it, r.value.id, now).copy(nextTry = now + POLL_MS) }
                    q.dropFiles(j.client)
                }
                is ApiResult.Err -> q.update(j.client) { Queue.failed(it, r.code, r.message, now) }
            }
        } finally {
            q.setProgress(j.client, null)
            notifyState(q.job(j.client))
        }
    }

    private suspend fun poll(j: Job) {
        val id = j.meetingId ?: return
        val r = OrbitRepository.get(applicationContext).callAgentById(j.pc, 10_000) { phoneMeetingStatus(id) }
        val now = System.currentTimeMillis()
        val next = when (r) {
            is ApiResult.Ok -> q.update(j.client) { Queue.status(it, r.value).copy(nextTry = now + POLL_MS) }
            is ApiResult.Err -> if (r.code == 404) q.update(j.client) { it.copy(state = State.FAILED, error = "${it.pcName.ifBlank { "The PC" }} no longer has this recording") }
            else q.update(j.client) { it.copy(nextTry = now + POLL_MS) }
        } ?: return
        if (next.state != j.state || next.pcState != j.pcState) notifyState(next)
    }

    private fun progress(j: Job, percent: Int) {
        q.setProgress(j.client, percent)
        val n = Notifier.builder(applicationContext, Notifier.CH_TRANSFER)
            .setSmallIcon(R.drawable.ic_upload)
            .setContentTitle("Sending ${j.label} to ${j.pcName.ifBlank { "your PC" }}")
            .setContentText("Sending $percent%")
            .setProgress(100, percent, false)
            .setOngoing(true).setSilent(true).setOnlyAlertOnce(true)
            .setContentIntent(Notifier.openMeetings(applicationContext))
            .build()
        Notifier.post(applicationContext, j.client, Notifier.ID_MEETING_SEND, n)
    }

    /** The notification follows the recording: sent, notes ready, or what went wrong; nothing while it waits. */
    private fun notifyState(j: Job?) {
        val app = applicationContext
        if (j == null) return
        val pc = j.pcName.ifBlank { "your PC" }
        val (channel, title) = when (j.state) {
            State.DONE -> Notifier.CH_RECEIVED to "Notes ready for ‘${j.label}’"
            State.FAILED, State.UPDATE -> Notifier.CH_ALERTS to "Couldn't send ‘${j.label}’"
            State.SENT -> Notifier.CH_TRANSFER to "‘${j.label}’ sent to $pc"
            else -> { Notifier.cancel(app, j.client, Notifier.ID_MEETING_SEND); return }
        }
        val n = Notifier.builder(app, channel)
            .setContentTitle(title)
            .setContentText(Queue.statusText(j))
            .setSilent(j.state == State.SENT)
            .setAutoCancel(true)
            .setContentIntent(Notifier.openMeetings(app))
            .build()
        Notifier.post(app, j.client, Notifier.ID_MEETING_SEND, n)
    }

    companion object {
        private const val WORK = "orbit-phone-meetings"
        private const val POLL_MS = 60_000L
        private val connected = Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build()

        /** Send now (a recording just stopped, Retry). Replaces a run waiting for later; a running one is stopped and its upload goes on from where the PC is. */
        fun kick(context: Context) = enqueue(context, 0)

        private fun enqueue(context: Context, delayMs: Long) {
            val req = OneTimeWorkRequestBuilder<MeetingSendWorker>().setConstraints(connected)
                .setInitialDelay(delayMs.coerceAtLeast(0), TimeUnit.MILLISECONDS).build()
            WorkManager.getInstance(context).enqueueUniqueWork(WORK, ExistingWorkPolicy.REPLACE, req)
        }

        /** The next run: when the soonest waiting recording is due again (none: nothing queued). */
        internal fun scheduleNext(context: Context, jobs: List<Job>) {
            val now = System.currentTimeMillis()
            val next = jobs.filter { !it.recording && (it.state == State.WAITING || Queue.polling(it, now) || it.state == State.QUEUED) }
                .minOfOrNull { if (it.state == State.QUEUED) now + 60_000 else it.nextTry } ?: return
            enqueue(context, next - now)
        }
    }
}
