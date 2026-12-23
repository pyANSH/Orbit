// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.meeting

import android.content.Context
import dev.orbit.shared.OrbitJson
import dev.orbit.shared.PhoneMeetings
import dev.orbit.shared.PhoneMeetings.Job
import dev.orbit.shared.WavWriter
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
    suspend fun load() {
        if (loadOnce()) MeetingSendWorker.kick(app) // a recording finished from its files goes out now
    }

    /** True when it finished a recording the app lost. */
    private suspend fun loadOnce(): Boolean = lock.withLock {
        if (loaded) return@withLock false
        var recovered = false
        withContext(Dispatchers.IO) {
            val out = mutableListOf<Job>()
            root.listFiles()?.filter { it.isDirectory }?.forEach { d ->
                val f = File(d, JOB)
                val j = runCatching { OrbitJson.decodeFromString(Job.serializer(), f.readText()) }.getOrNull()
                if (j == null) { d.deleteRecursively(); return@forEach }
                if (j.recording && MeetingRecordService.recordingClient() != j.client) {
                    val r = finishLost(d, j)
                    if (r == null) { d.deleteRecursively(); return@forEach }
                    out += r
                    recovered = true
                } else out += j
            }
            _jobs.value = out.sortedByDescending { it.created }
            loaded = true
        }
        recovered
    }

    /**
     * The recording PC [pc]'s alert [title] / [text] is about (PROTOCOL 66.7: "Notes ready", "Recording read" or
     * "Couldn't read a recording"), marked told so the queue doesn't notify about it again: the client id, or null
     * when it is about none of them. Matched by its title in the text, else the only one that PC is reading.
     */
    suspend fun toldBy(pc: String, title: String, text: String): String? {
        if (title !in PC_TITLES) return null
        load()
        val open = _jobs.value.filter { it.pc == pc && !it.local && !it.told }
        val j = open.firstOrNull { it.title.isNotBlank() && text.contains("‘${it.title}’") } ?: open.singleOrNull() ?: return null
        update(j.client) { it.copy(told = true) }
        return j.client
    }

    fun job(client: String): Job? = _jobs.value.firstOrNull { it.client == client }

    /**
     * A recording cut off ([j], still recording) made sendable from its files in [d]: the WAV's header repaired to
     * what is on disk (it was last written a few seconds before), the video (no index) dropped. Null: no sound.
     */
    private fun finishLost(d: File, j: Job): Job? {
        val wav = File(d, j.audio)
        val bytes = runCatching { WavWriter.repair(wav) }.getOrDefault(0L)
        if (bytes <= 0) return null
        j.video?.let { runCatching { File(d, it).delete() } }
        val r = PhoneMeetings.Queue.recovered(j, WavWriter.HEADER + bytes)
        write(r)
        return r
    }

    /** The recording service ended without Stop: [j] (its latest state) is finished from its files and sent. */
    suspend fun recover(j: Job) {
        load()
        val r = lock.withLock { withContext(Dispatchers.IO) { finishLost(dir(j.client), j) } }
        if (r == null) { delete(j.client); return }
        _jobs.update { list -> (list.filterNot { it.client == r.client } + r).sortedByDescending { it.created } }
        MeetingSendWorker.kick(app)
    }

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
        private val PC_TITLES = setOf("Notes ready", "Recording read", "Couldn't read a recording")
        @Volatile private var instance: MeetingQueue? = null
        fun get(context: Context): MeetingQueue =
            instance ?: synchronized(this) { instance ?: MeetingQueue(context.applicationContext).also { instance = it } }
    }
}
