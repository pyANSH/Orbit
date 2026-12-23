// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.meeting

import android.content.Context
import dev.orbit.shared.OrbitJson
import dev.orbit.shared.PhoneMeetings
import dev.orbit.shared.PhoneMeetings.Job
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.File

/**
 * The phone's recordings on their way to a PC (PhoneMeetings): one folder per recording under the app's own files
 * (`phone-meetings/<client>/`), its sound, video and photos beside `job.json`, so the queue survives the app being
 * closed or the phone restarting. [MeetingSendWorker] does the sending; the files go once the PC has taken them.
 */
class MeetingQueue private constructor(private val app: Context) {
    val root: File = File(app.filesDir, "phone-meetings")
    private val lock = Mutex()
    private val _jobs = MutableStateFlow<List<Job>>(emptyList())
    /** Newest first. */
    val jobs: StateFlow<List<Job>> = _jobs.asStateFlow()
    private val _progress = MutableStateFlow<Map<String, Int>>(emptyMap())
    /** client → percent sent, while sending. */
    val progress: StateFlow<Map<String, Int>> = _progress.asStateFlow()
    @Volatile private var loaded = false

    fun dir(client: String): File = File(root, client)

    /** Reads the queue from disk once; a recording the app lost half way is finished from its files. */
    suspend fun load() = lock.withLock {
        if (loaded) return@withLock
        withContext(Dispatchers.IO) {
            val out = mutableListOf<Job>()
            root.listFiles()?.filter { it.isDirectory }?.forEach { d ->
                val f = File(d, JOB)
                val j = runCatching { OrbitJson.decodeFromString(Job.serializer(), f.readText()) }.getOrNull()
                if (j == null) { d.deleteRecursively(); return@forEach }
                if (j.recording && MeetingRecordService.recordingClient() != j.client) {
                    val wav = File(d, j.audio)
                    if (wav.length() <= dev.orbit.shared.WavWriter.HEADER) { d.deleteRecursively(); return@forEach }
                    runCatching { File(d, j.video ?: "").takeIf { j.video != null }?.delete() }
                    val r = PhoneMeetings.Queue.recovered(j, wav.length())
                    write(r)
                    out += r
                } else out += j
            }
            _jobs.value = out.sortedByDescending { it.created }
            loaded = true
        }
    }

    fun job(client: String): Job? = _jobs.value.firstOrNull { it.client == client }

    /** Adds or replaces [j] (written to disk first). */
    suspend fun put(j: Job) = lock.withLock {
        withContext(Dispatchers.IO) { write(j) }
        _jobs.update { list -> (list.filterNot { it.client == j.client } + j).sortedByDescending { it.created } }
    }

    /** Changes a job in place; null when it is gone (deleted meanwhile). */
    suspend fun update(client: String, change: (Job) -> Job): Job? = lock.withLock {
        val old = _jobs.value.firstOrNull { it.client == client } ?: return@withLock null
        val j = change(old)
        if (j == old) return@withLock j
        withContext(Dispatchers.IO) { write(j) }
        _jobs.update { list -> list.map { if (it.client == client) j else it } }
        j
    }

    /** Throws a recording away: its files and its place in the queue. */
    suspend fun delete(client: String) = lock.withLock {
        withContext(Dispatchers.IO) { dir(client).deleteRecursively() }
        _jobs.update { list -> list.filterNot { it.client == client } }
        _progress.update { it - client }
    }

    /** The PC took it: only `job.json` stays (to follow the notes being written). */
    suspend fun dropFiles(client: String) = withContext(Dispatchers.IO) {
        dir(client).listFiles()?.forEach { if (it.name != JOB) it.deleteRecursively() }
    }

    fun setProgress(client: String, percent: Int?) =
        _progress.update { if (percent == null) it - client else it + (client to percent) }

    /** Retry from the screen: queued again and sent now. */
    suspend fun retry(client: String) {
        update(client) { PhoneMeetings.Queue.retry(it) }
        MeetingSendWorker.kick(app)
    }

    /** Old ones go: never sent within 7 days, or long finished. */
    suspend fun sweep(now: Long) {
        _jobs.value.filter { PhoneMeetings.Queue.expired(it, now) && !it.recording }.forEach { delete(it.client) }
    }

    private fun write(j: Job) {
        val d = dir(j.client).apply { mkdirs() }
        val tmp = File(d, "$JOB.tmp")
        tmp.writeText(OrbitJson.encodeToString(Job.serializer(), j))
        if (!tmp.renameTo(File(d, JOB))) { File(d, JOB).delete(); tmp.renameTo(File(d, JOB)) }
    }

    companion object {
        private const val JOB = "job.json"
        @Volatile private var instance: MeetingQueue? = null
        fun get(context: Context): MeetingQueue =
            instance ?: synchronized(this) { instance ?: MeetingQueue(context.applicationContext).also { instance = it } }
    }
}
