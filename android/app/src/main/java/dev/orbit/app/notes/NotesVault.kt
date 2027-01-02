// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.notes

import android.content.Context
import dev.orbit.app.data.OrbitRepository
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Checklist
import dev.orbit.shared.Checklists
import dev.orbit.shared.Crm
import dev.orbit.shared.CrmInputError
import dev.orbit.shared.CrmKind
import dev.orbit.shared.CrmNote
import dev.orbit.shared.CrmOptions
import dev.orbit.shared.CrmRecord
import dev.orbit.shared.CrmValue
import dev.orbit.shared.OrbitApi
import dev.orbit.shared.OrbitJson
import dev.orbit.shared.Vault
import dev.orbit.shared.VaultEdit
import dev.orbit.shared.VaultEntry
import dev.orbit.shared.VaultImport
import dev.orbit.shared.VaultImportResult
import dev.orbit.shared.VaultIndex
import dev.orbit.shared.VaultLinks
import dev.orbit.shared.VaultLocal
import dev.orbit.shared.VaultLocalHit
import dev.orbit.shared.VaultLocalNote
import dev.orbit.shared.VaultNote
import dev.orbit.shared.VaultSearch
import dev.orbit.shared.VaultSkipped
import dev.orbit.shared.VaultStatus
import dev.orbit.shared.VaultSync
import dev.orbit.shared.VaultTree
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.channelFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.firstOrNull
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import java.io.File
import java.io.InputStream
import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.LocalTime
import java.time.format.DateTimeFormatter
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Orbit Notes on the phone (docs/NOTES.md 4, last paragraph): a copy of every note in app-private storage, kept in
 * step with whichever paired PC answers (every PC holds the same vault). Reading, searching and editing work on the
 * copy, so they work with no PC in reach; edits wait in a queue and go out with the hash they started from. When the
 * PC's note changed meanwhile, the phone's text is saved next to it as a conflict copy — never lost, never
 * overwriting. Other files are only listed; they are fetched when opened.
 *
 * Files: `files/vault/notes/<hash of the path>.md`, `index.json`, `queue.json`, `recent.json`, `crm.json`.
 */
class NotesVault private constructor(private val app: Context) {
    data class State(
        val loaded: Boolean = false,
        val notes: Map<String, VaultLocalNote> = emptyMap(),
        /** Folders and files of the PC's tree (not fetched). */
        val others: List<VaultEntry> = emptyList(),
        val queue: List<VaultEdit> = emptyList(),
        val status: VaultStatus = VaultStatus(),
        /** Bumps whenever a note's text changed on disk (a sync or an edit): open pages look again. */
        val revision: Int = 0,
    ) {
        /** Everything, as the PC's tree lists it. */
        val entries: List<VaultEntry> by lazy { others + notes.values.map { it.entry() } }
        val links: VaultLinks by lazy { VaultLinks(entries.filter { !it.isFolder }.map { it.path }) }
        fun pending(path: String): VaultEdit? = queue.firstOrNull { it.path == path }
    }

    /** The phone's text of [path] was kept as [copy] because the PC's note had changed too. */
    data class Conflict(val path: String, val copy: String)

    /** A bulk import or upload under way (or just finished). */
    data class Import(
        val title: String,
        val total: Int,
        val done: Int = 0,
        val current: String = "",
        val sent: Long = 0,
        val size: Long = -1,
        val failed: List<Pair<String, String>> = emptyList(),
        val skipped: List<VaultSkipped> = emptyList(),
        val finished: Boolean = false,
        val cancelled: Boolean = false,
        /** The one-line outcome once [finished]. */
        val result: String = "",
        val ok: Boolean = true,
    )

    class ImportItem(val path: String, val size: Long, val open: () -> InputStream?)

    @Serializable
    data class RecentFile(val key: String, val uri: String, val mime: String, val name: String)

    private val repo get() = OrbitRepository.get(app)
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val dir = File(app.filesDir, "vault")
    private val notesDir = File(dir, "notes")
    private val indexFile = File(dir, "index.json")
    private val queueFile = File(dir, "queue.json")
    private val recentFile = File(dir, "recent.json")
    private val crmFile = File(dir, "crm.json")

    /** Guards the index, the queue and the note files. Never held across a network call. */
    private val lock = Mutex()
    private val syncLock = Mutex()
    private var lastGood: String? = null
    /** Note texts for search and backlinks, read once and kept in step. */
    private var texts: HashMap<String, String>? = null

    private val _state = MutableStateFlow(State())
    val state: StateFlow<State> = _state
    private val _conflicts = MutableSharedFlow<Conflict>(extraBufferCapacity = 16)
    val conflicts: SharedFlow<Conflict> = _conflicts
    private val _notices = MutableSharedFlow<String>(extraBufferCapacity = 16)
    /** One-line news for whoever is looking ("Your version is kept as …"). */
    val notices: SharedFlow<String> = _notices
    private val _importing = MutableStateFlow<Import?>(null)
    val importing: StateFlow<Import?> = _importing
    private var importJob: Job? = null

    /** Notes were opened on this phone at least once: only then does the background refresh sync them. */
    val used: Boolean get() = indexFile.isFile || queueFile.isFile

    // ---- loading and saving ----

    suspend fun load() {
        watchChecklists()
        if (_state.value.loaded) return
        withContext(Dispatchers.IO) {
            lock.withLock {
                if (_state.value.loaded) return@withLock
                val index = read(indexFile)?.let { runCatching { OrbitJson.decodeFromString(VaultIndex.serializer(), it) }.getOrNull() } ?: VaultIndex()
                val queue = read(queueFile)?.let { runCatching { OrbitJson.decodeFromString(ListSerializer(VaultEdit.serializer()), it) }.getOrNull() }.orEmpty()
                lastGood = index.via.takeIf { it.isNotEmpty() }
                _state.value = State(
                    loaded = true, notes = index.notes.associateBy { it.path }, others = index.others, queue = queue,
                    status = VaultStatus(syncedAt = index.syncedAt, viaName = index.viaName, pending = queue.count { it.error == null }, failed = queue.count { it.error != null }),
                )
            }
        }
    }

    private fun read(f: File): String? = runCatching { if (f.isFile) f.readText() else null }.getOrNull()

    private fun write(f: File, text: String) {
        f.parentFile?.mkdirs()
        val tmp = File(f.parentFile, f.name + ".tmp")
        tmp.writeText(text)
        if (!tmp.renameTo(f)) { f.delete(); tmp.renameTo(f) }
    }

    /** Call with [lock] held. */
    private fun persistIndex(syncedAt: Long? = null, viaName: String? = null) {
        val s = _state.value
        val at = syncedAt ?: s.status.syncedAt
        val name = viaName ?: s.status.viaName
        runCatching { write(indexFile, OrbitJson.encodeToString(VaultIndex.serializer(), VaultIndex(s.notes.values.toList(), s.others, at, lastGood.orEmpty(), name))) }
    }

    /** Call with [lock] held. The queue is what must never be lost: written before anything else happens. */
    private fun setQueue(queue: List<VaultEdit>) {
        write(queueFile, OrbitJson.encodeToString(ListSerializer(VaultEdit.serializer()), queue))
        _state.update { it.copy(queue = queue, status = it.status.copy(pending = queue.count { e -> e.error == null }, failed = queue.count { e -> e.error != null })) }
    }

    private fun noteFile(path: String): File = File(notesDir, VaultSync.sha256(path).take(40) + ".md")

    private fun status(change: VaultStatus.() -> VaultStatus) = _state.update { it.copy(status = it.status.change()) }

    // ---- reading ----

    /** The phone's text of a note; null when it has none. */
    suspend fun text(path: String): String? = withContext(Dispatchers.IO) {
        load()
        if (path !in _state.value.notes) return@withContext null
        lock.withLock { read(noteFile(path)) }
    }

    /**
     * The start of each of [paths] that the phone holds (at most [max] bytes: where a note's properties are), never
     * the whole note: Meetings reads its rows' date, with and summary so, also with hundreds of meetings.
     */
    suspend fun heads(paths: Collection<String>, max: Int = HEAD_MAX): Map<String, String> = withContext(Dispatchers.IO) {
        load()
        lock.withLock {
            val notes = _state.value.notes
            paths.filter { it in notes }.mapNotNull { p -> readHead(noteFile(p), max)?.let { p to it } }.toMap()
        }
    }

    private fun readHead(f: File, max: Int): String? = runCatching {
        if (!f.isFile) return@runCatching null
        f.inputStream().use { s ->
            val buf = ByteArray(max)
            var n = 0
            while (n < max) { val r = s.read(buf, n, max - n); if (r < 0) break; n += r }
            String(buf, 0, n, Charsets.UTF_8)
        }
    }.getOrNull()

    private suspend fun allTexts(): Map<String, String> = withContext(Dispatchers.IO) {
        load()
        lock.withLock {
            val all = texts ?: HashMap<String, String>().also { m ->
                for (p in _state.value.notes.keys) read(noteFile(p))?.let { m[p] = it }
                texts = m
            }
            HashMap(all) // a snapshot: the search runs outside the lock
        }
    }

    /** Full-text search of the copy (the PC's query syntax); files and folders match by name. */
    suspend fun search(query: String, limit: Int = 60): List<VaultLocalHit> {
        val q = VaultSearch.parse(query)
        if (q.isEmpty) return emptyList()
        val all = allTexts()
        val s = _state.value
        return withContext(Dispatchers.Default) {
            val docs = s.notes.values.map { n -> VaultSearch.Doc(n.path, "note", n.label, n.tags, n.mtime, all[n.path].orEmpty()) } +
                s.others.filter { !it.isFolder }.map { e -> VaultSearch.Doc(e.path, "file", e.name, emptyList(), e.mtime, "") }
            VaultSearch.search(docs, q, limit)
        }
    }

    /** The notes that link to [path]. */
    suspend fun backlinks(path: String): List<VaultLocalNote> {
        val all = allTexts()
        val s = _state.value
        return withContext(Dispatchers.Default) { s.links.backlinks(path, all).mapNotNull { s.notes[it] } }
    }

    // ---- checklists (docs/NOTES.md, Checklists; shared/Checklist.kt) ----

    /** A checklist note of the copy, read. */
    data class ChecklistNote(val note: VaultLocalNote, val list: Checklist)

    /** The copy's checklists: [live] newest first; [gone] = the paths of expired ones (never shown; being removed). */
    data class ChecklistState(val live: List<ChecklistNote> = emptyList(), val gone: Set<String> = emptySet())

    private val _checklists = MutableStateFlow(ChecklistState())
    /** Kept in step with the copy by itself (any change of its notes looks again). */
    val checklists: StateFlow<ChecklistState> = _checklists

    /** Per note: what it was when last looked at (the note, its file's size and time) and its checklist, if one. */
    private val kinds = HashMap<String, Pair<Triple<VaultLocalNote, Long, Long>, Checklist?>>()
    /** Expired checklists a removal was tried for, and when (a PC must be in reach: tried again later). */
    private val removing = ConcurrentHashMap<String, Long>()

    private val watching = AtomicBoolean(false)

    /** Started by the first [load]: every change of the copy's notes looks at its checklists again. */
    private fun watchChecklists() {
        if (!watching.compareAndSet(false, true)) return
        scope.launch {
            _state.map { if (it.loaded) it.notes else null }.distinctUntilChanged().collectLatest { notes ->
                if (notes == null) return@collectLatest
                delay(150) // a sync stores notes one by one: look once it settles
                checkChecklists()
            }
        }
    }

    /**
     * Finds the checklists of the copy (only a note's start is read, and only notes that changed since the last look)
     * and removes the expired ones through [delete] — to the vault's trash on a PC — so they go with no PC needed
     * here to decide. Until a PC takes the removal, an expired checklist is still never shown ([ChecklistState.gone]).
     */
    suspend fun checkChecklists(now: Instant = Instant.now()) {
        load()
        val found = withContext(Dispatchers.IO) {
            lock.withLock {
                val notes = _state.value.notes
                kinds.keys.retainAll(notes.keys)
                notes.values.mapNotNull { n ->
                    val f = noteFile(n.path)
                    val seen = Triple(n, f.length(), f.lastModified())
                    val list = kinds[n.path]?.takeIf { it.first == seen }?.second ?: run {
                        val head = readHead(f, CHECKLIST_HEAD)
                        val l = if (head != null && Checklists.isChecklist(head)) read(f)?.let(Checklists::parse) else null
                        kinds[n.path] = seen to l
                        l
                    }
                    list?.let { ChecklistNote(n, it) }
                }
            }
        }
        val (gone, live) = found.partition { it.list.expired(now) }
        _checklists.value = ChecklistState(live.sortedByDescending { it.list.made?.toEpochMilli() ?: it.note.mtime }, gone.mapTo(HashSet()) { it.note.path })
        val at = System.currentTimeMillis()
        for (g in gone) {
            val tried = removing[g.note.path]
            if (tried != null && at - tried < REMOVE_RETRY_MS) continue
            removing[g.note.path] = at
            scope.launch { if (delete(g.note.entry()) == null) removing.remove(g.note.path) }
        }
    }

    // ---- the CRM (docs/NOTES.md 11; shared/Crm.kt): worked out from the copy, so it needs no PC ----

    private val _crm = MutableStateFlow<List<CrmRecord>?>(null)
    /** The copy's records, by path; null = not read yet. Kept in step with the copy once [startCrm] ran. */
    val crm: StateFlow<List<CrmRecord>?> = _crm
    private val _crmOptions = MutableStateFlow(CrmOptions())
    /** The stages and statuses a PC last told (`crm.json`); empty = the usual ones. */
    val crmOptions: StateFlow<CrmOptions> = _crmOptions

    /** Per note: what it was when last looked at, and what the CRM needs of it: null when it is no record and names nobody in `with`. */
    private val crmSeen = HashMap<String, Pair<Triple<VaultLocalNote, Long, Long>, CrmNote?>>()
    private val crmStarted = AtomicBoolean(false)
    /** One change of a record at a time: each starts from the text the one before it left. */
    private val crmLock = Mutex()

    /** The first use of the CRM: reads the records, and again whenever the copy's notes change. */
    fun startCrm() {
        if (!crmStarted.compareAndSet(false, true)) return
        scope.launch {
            lock.withLock { read(crmFile) }?.let { t -> runCatching { OrbitJson.decodeFromString(CrmOptions.serializer(), t) }.getOrNull() }?.let { _crmOptions.value = it }
        }
        scope.launch {
            // A sync stores notes one by one: what changes while this looks or waits is seen by the next look.
            _state.map { if (it.loaded) it.notes else null }.distinctUntilChanged { a, b -> a === b }.collect { if (it != null) { checkCrm(); delay(CRM_SETTLE_MS) } }
        }
        scope.launch { load() }
    }

    /** Only a note's start is read, and only of notes that changed since the last look. */
    private suspend fun checkCrm() = withContext(Dispatchers.IO) {
        lock.withLock {
            val notes = _state.value.notes
            crmSeen.keys.retainAll(notes.keys)
            for (n in notes.values) {
                val f = noteFile(n.path)
                val seen = Triple(n, f.length(), f.lastModified())
                if (crmSeen[n.path]?.first == seen) continue
                val props = readHead(f, HEAD_MAX)?.let(Crm::props).orEmpty()
                val wanted = Crm.recordKind(n.path, props) != null || Crm.prop(props, "with") != CrmValue.None
                crmSeen[n.path] = seen to if (wanted) CrmNote(n.path, n.label, props, n.mtime) else null
            }
            _crm.value = Crm.recordsOf(crmSeen.values.mapNotNull { it.second })
        }
    }

    /** The other notes of a record: those that link to it, and those (meetings) that name it in `with`. */
    suspend fun crmNotes(r: CrmRecord): List<CrmNote> {
        val linking = backlinks(r.path)
        val all = allTexts()
        val named = lock.withLock { crmSeen.values.mapNotNull { it.second } }
        val links = _state.value.links
        return withContext(Dispatchers.Default) {
            val first = linking.mapNotNull { n -> all[n.path]?.let { CrmNote(n.path, n.label, Crm.props(it), n.mtime, VaultLocal.linkTargets(it)) } }
            val have = first.mapTo(HashSet()) { it.path }
            Crm.notesOf(r, first + named.filter { it.path !in have }) { t, from -> links.resolve(t, from) }
        }
    }

    /** Asks a PC for the stages and statuses its databases have; the last answer stays when none is in reach. */
    suspend fun refreshCrmOptions() {
        val r = online { vaultDbs() }.first as? ApiResult.Ok ?: return
        val o = Crm.optionsOf(r.value.dbs)
        if (o == _crmOptions.value) return
        _crmOptions.value = o
        withContext(Dispatchers.IO) { lock.withLock { runCatching { write(crmFile, OrbitJson.encodeToString(CrmOptions.serializer(), o)) } } }
    }

    /** Adds the CRM's folders and bases on a PC. Null = done, else why not. */
    suspend fun setUpCrm(): String? {
        val (r, pc) = online { vaultCrmSetup() }
        return when {
            r is ApiResult.Ok -> { sync(); null }
            r is ApiResult.Err && r.code == 0 -> "Setting up the CRM needs one of your PCs in reach."
            r is ApiResult.Err && (r.code == 404 || r.code == 405) -> "Update Orbithread on ${pc.ifBlank { "your PC" }} to use the CRM."
            else -> errorText(r as ApiResult.Err, pc)
        }
    }

    /** Changes a note of the CRM: [edit] gets its text and answers the new one (null = leave it). False: nothing was changed or it isn't here. */
    suspend fun editCrm(path: String, edit: (String) -> String?): Boolean = crmLock.withLock { editLocked(path, edit) }

    private suspend fun editLocked(path: String, edit: (String) -> String?): Boolean {
        val cur = text(path) ?: return false
        val next = edit(cur) ?: return false
        if (next != cur) {
            save(path, next, cur)
            checkCrm()
            requestSync()
        }
        return true
    }

    private fun crmPaths(): List<String> = _state.value.let { s -> s.entries.filter { !it.isFolder }.map { it.path } + s.queue.map { it.path } }

    /** Call with [crmLock] held. A new record's note under a free name; its path. */
    private suspend fun createLocked(kind: CrmKind, title: String, props: Map<String, CrmValue>, body: String): String {
        val taken = _state.value.entries.map { it.path } + _state.value.queue.map { it.path }
        val path = Crm.freePath(kind, title, taken) ?: throw CrmInputError("Give it a name")
        // from "": should a sync bring a note of that name right now, the PC keeps it and this one goes next to it.
        val text = Crm.newRecord(kind, props, body)
        val keep = Crm.keptTitle(kind, title, taken)
        save(path, if (keep.isEmpty()) text else Crm.setProp(text, "title", CrmValue.Text(keep)), "")
        return path
    }

    /**
     * Saves a record's form: a new record ([r] null, its path is returned) or the fields of [r] that differ from [start].
     * Companies and people that are new are added first. Throws [CrmInputError] when it can't be saved as it is.
     */
    suspend fun saveCrm(kind: CrmKind, r: CrmRecord?, values: Map<String, String>, start: Map<String, String> = emptyMap(), title: String = "", body: String = ""): String = crmLock.withLock {
        load()
        if (_crm.value == null) checkCrm() // a name typed for a link must be looked up before a new record is made for it
        val change = Crm.changeOf(kind, values, start, _crm.value.orEmpty(), crmPaths())
        val changed = change.props.keys + change.make.map { it.first }
        // A newer value of a field (from a PC, since the form opened) is never written over unseen.
        fun moved(text: String) = Crm.props(text).let { now -> changed.any { Crm.prop(now, it) != Crm.prop(r!!, it) } }
        if (r == null && Crm.cleanName(title).isEmpty()) throw CrmInputError(if (kind == CrmKind.FOLLOW_UP) "Say what to do" else "Give it a name")
        if (r != null) {
            val cur = text(r.path) ?: throw CrmInputError("This record isn't on this phone any more")
            if (moved(cur)) throw CrmInputError(CRM_MOVED)
        }
        val props = LinkedHashMap(change.props)
        for ((field, k, name) in change.make) {
            val path = createLocked(k, name, emptyMap(), "")
            props[field] = CrmValue.Text(Crm.linkTo(path, crmPaths()))
        }
        val path = if (r == null) createLocked(kind, title, props, body.trim()) else r.path.also {
            if (!editLocked(it) { cur -> if (moved(cur)) null else Crm.setProps(cur, props) }) throw CrmInputError(CRM_MOVED)
        }
        checkCrm()
        requestSync()
        path
    }

    // ---- editing (always on the copy; a PC gets it when one is in reach) ----

    /**
     * Saves [content] as the phone's text of [path] and queues it for the PCs. [from] is the text the edit started
     * from: when the copy changed underneath meanwhile (a sync brought the PC's newer note), the edit is sent with
     * the hash of what it was really based on, so the PC's version isn't silently replaced.
     */
    suspend fun save(path: String, content: String, from: String? = null): Boolean = withContext(Dispatchers.IO) {
        load()
        lock.withLock {
            val old = _state.value.notes[path]
            val file = noteFile(path)
            val disk = read(file)
            if (old != null && disk == content) return@withLock false
            val base = when {
                old == null || old.hash.isEmpty() -> Vault.IF_NEW
                from != null && disk != null && disk != from -> VaultSync.sha256(from)
                else -> old.hash
            }
            val now = System.currentTimeMillis()
            // The queue first: once it is on disk the text can't be lost any more.
            setQueue(VaultSync.enqueue(_state.value.queue, path, VaultEdit.WRITE, content, base, now))
            write(file, content)
            texts?.put(path, content)
            val note = (old ?: VaultLocalNote(path)).copy(mtime = now, title = VaultLocal.title(path, content), tags = VaultLocal.tags(content))
            _state.update { it.copy(notes = it.notes + (path to note), revision = it.revision + 1) }
            persistIndex()
            true
        }
    }

    /** Adds a line to today's Inbox note (`- 09:41 text`); works offline. Returns the note's path. */
    suspend fun capture(text: String): String = withContext(Dispatchers.IO) {
        load()
        val path = Vault.inboxPath(LocalDate.now())
        val line = Vault.captureLine(text, LocalTime.now().format(DateTimeFormatter.ofPattern("HH:mm")))
        lock.withLock {
            val old = _state.value.notes[path]
            val file = noteFile(path)
            val content = VaultSync.appended(read(file).orEmpty(), line)
            val now = System.currentTimeMillis()
            setQueue(VaultSync.enqueue(_state.value.queue, path, VaultEdit.APPEND, line, "", now))
            write(file, content)
            texts?.put(path, content)
            val note = (old ?: VaultLocalNote(path)).copy(mtime = now, title = VaultLocal.title(path, content), tags = VaultLocal.tags(content))
            _state.update { it.copy(notes = it.notes + (path to note), revision = it.revision + 1) }
            persistIndex()
        }
        path
    }

    /** A new, empty note called [name] in [folder]. The path, or why not. */
    suspend fun create(folder: String, name: String): Result<String> {
        load()
        val path = VaultSync.newNotePath(folder, name) ?: return Result.failure(IllegalArgumentException("Give the note a name"))
        if (_state.value.entries.any { it.path.equals(path, ignoreCase = true) }) return Result.failure(IllegalArgumentException("“${path.substringAfterLast('/').removeSuffix(".md")}” is already there"))
        save(path, "# ${path.substringAfterLast('/').removeSuffix(".md")}\n\n")
        return Result.success(path)
    }

    /** For an editor being left: save, then send, on the vault's own scope (the screen's is going away). */
    fun saveAndSync(path: String, content: String, from: String?) { scope.launch { save(path, content, from); sync() } }

    /**
     * Deletes a note, file or folder: on a PC (it goes to the vault's `.trash` there, and from every PC through their
     * sync), then from the copy here. A note that never left this phone is simply dropped. Null = done, else why not.
     */
    suspend fun delete(e: VaultEntry): String? = withContext(Dispatchers.IO) {
        load()
        val neverSent = e.isNote && _state.value.notes[e.path]?.hash?.isEmpty() == true
        if (!neverSent) {
            val (r, pc) = online { vaultDelete(e.path) }
            if (r is ApiResult.Err && r.code != 404) return@withContext if (r.code == 0) "Deleting needs one of your PCs in reach." else errorText(r, pc)
        }
        lock.withLock {
            fun inside(p: String) = p == e.path || p.startsWith(e.path + "/")
            val gone = _state.value.notes.keys.filter(::inside)
            gone.forEach { noteFile(it).delete(); texts?.remove(it) }
            setQueue(_state.value.queue.filter { !inside(it.path) })
            _state.update { it.copy(notes = it.notes - gone.toSet(), others = it.others.filter { o -> !inside(o.path) }, revision = it.revision + 1) }
            persistIndex()
        }
        requestSync()
        null
    }

    /**
     * Renames a note, file or folder on a PC (links to a moved note are rewritten there), then brings the copy up to
     * date. Edits of it that are still waiting go out first, so none is left behind under the old name.
     */
    suspend fun rename(e: VaultEntry, newName: String): Result<String> = withContext(Dispatchers.IO) {
        load()
        fun inside(p: String) = p == e.path || p.startsWith(e.path + "/")
        fun fail(why: String) = Result.failure<String>(IllegalStateException(why))
        val to = (if (e.isNote) VaultSync.newNotePath(e.parent, newName) else VaultSync.safeName(newName).takeIf { it.isNotEmpty() }?.let { (if (e.parent.isEmpty()) "" else e.parent + "/") + it })
            ?: return@withContext fail("Give it a name")
        if (to == e.path) return@withContext Result.success(to)
        if (_state.value.entries.any { it.path.equals(to, ignoreCase = true) && !it.path.equals(e.path, ignoreCase = true) }) return@withContext fail("That name is taken here")
        if (_state.value.queue.any { inside(it.path) }) {
            sync()
            if (_state.value.queue.any { inside(it.path) }) return@withContext fail("It has changes that haven't reached a PC yet. Rename it when one is in reach.")
        }
        val (r, pc) = online { vaultMove(e.path, to) }
        if (r is ApiResult.Err) return@withContext fail(when (r.code) {
            0 -> "Renaming needs one of your PCs in reach."
            409 -> "That name is taken"
            400 -> "That name can't be used: ${r.message}"
            else -> errorText(r, pc)
        })
        sync()
        Result.success(to)
    }

    /** Sends an edit a PC refused once more (after the user looked at why). */
    suspend fun retryFailed() {
        load()
        lock.withLock { setQueue(_state.value.queue.map { it.copy(error = null) }) }
        requestSync()
    }

    // ---- sync ----

    fun requestSync(preferred: String? = null) { scope.launch { sync(preferred) } }

    private var pcChange: Job? = null

    /**
     * A paired PC said its vault changed (its live events, while Orbit is visible): sync from it, once a burst of
     * changes settles. Only once Notes is in use on this phone.
     */
    fun onPcChanged(pcId: String) {
        if (!used || !dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.NOTES)) return
        synchronized(this) {
            pcChange?.cancel()
            pcChange = scope.launch { delay(PC_CHANGE_SETTLE_MS); sync(pcId) }
        }
    }

    /** The 15-minute background refresh: only once Notes is in use on this phone. */
    suspend fun background() {
        if (!used || !dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.NOTES)) return // Features: Orbit Notes off syncs nothing
        runCatching { sync() }
    }

    /** Sends waiting edits, then fetches what changed. True when a PC was reached and everything went through. */
    suspend fun sync(preferred: String? = null): Boolean = withContext(Dispatchers.IO) {
        load()
        syncLock.withLock {
            status { copy(syncing = true, done = 0, total = 0) }
            try {
                runSync(preferred)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                status { copy(error = "Sync stopped: ${e.message ?: e.javaClass.simpleName}") }
                false
            } finally {
                status { copy(syncing = false) }
            }
        }
    }

    private suspend fun runSync(preferred: String?): Boolean {
        val (pc, tree0, problem) = reach(preferred)
        if (pc == null || tree0 == null) {
            status { copy(online = if (problem == null) false else online, error = problem) }
            return false
        }
        lastGood = pc
        val name = pcName(pc)
        status { copy(online = true, error = null, viaName = name) }

        var tree: VaultTree = tree0
        var sentAny = false
        for (e in VaultSync.sendOrder(_state.value.queue)) {
            val cur = _state.value.queue.firstOrNull { it.id == e.id && it.error == null } ?: continue
            when (send(pc, name, cur)) {
                Sent.DONE -> sentAny = true
                Sent.KEPT -> {}
                Sent.STOP -> { status { copy(online = false) }; return false }
            }
        }
        if (sentAny) tree = (repo.callAgentById(pc, TIMEOUT) { vaultTree() } as? ApiResult.Ok)?.value ?: tree

        val plan = VaultSync.plan(_state.value.notes.values, tree.entries, _state.value.queue.mapTo(HashSet()) { it.path })
        status { copy(total = plan.fetch.size, done = 0) }
        val stop = AtomicBoolean(false)
        val done = AtomicInteger(0)
        val gate = Semaphore(PARALLEL)
        coroutineScope {
            for (entry in plan.fetch) launch {
                gate.withPermit {
                    if (stop.get()) return@withPermit
                    when (val r = fetch(pc, entry.path)) {
                        is ApiResult.Ok -> store(r.value, entry)
                        // Out of reach: stop here, the rest waits for the next sync. Anything else (deleted since the
                        // tree was read, one note the PC can't hand out) only skips this note.
                        is ApiResult.Err -> if (r.code == 0) stop.set(true)
                    }
                    val n = done.incrementAndGet()
                    status { copy(done = n) }
                    if (n % 40 == 0) lock.withLock { persistIndex() }
                }
            }
        }
        val complete = !stop.get()
        lock.withLock {
            val waiting = _state.value.queue.mapTo(HashSet()) { it.path }
            val gone = if (complete) plan.drop.filter { it !in waiting } else emptyList()
            gone.forEach { noteFile(it).delete(); texts?.remove(it) }
            _state.update {
                it.copy(notes = it.notes - gone.toSet(), others = tree.entries.filter { e -> !e.isNote }, revision = it.revision + if (gone.isNotEmpty() || plan.fetch.isNotEmpty()) 1 else 0)
            }
            val at = if (complete) System.currentTimeMillis() else _state.value.status.syncedAt
            persistIndex(at, name)
            status { copy(syncedAt = at, online = complete) }
        }
        return complete
    }

    /** The first PC that answers with its tree: the best guess alone first, then the others at once. */
    private suspend fun reach(preferred: String?): Triple<String?, VaultTree?, String?> {
        val s = repo.settings.snapshot()
        val paired = s.agents.map { it.id }
        if (paired.isEmpty()) return Triple(null, null, "Pair a PC to keep your notes in sync")
        val st = repo.state.value
        val order = VaultSync.pcOrder(paired, lastGood, paired.filterTo(HashSet()) { st.device(it)?.online == true }, preferred)
        var problem: String? = null
        suspend fun note(id: String, e: ApiResult.Err) { if (e.code != 0 && problem == null) problem = Vault.errorText(e.code, e.message, pcName(id)) }
        when (val r = repo.callAgentById(order.first(), TIMEOUT) { vaultTree() }) {
            is ApiResult.Ok -> return Triple(order.first(), r.value, null)
            is ApiResult.Err -> note(order.first(), r)
        }
        val rest = order.drop(1)
        if (rest.isEmpty()) return Triple(null, null, problem)
        val hit = channelFlow {
            for (id in rest) launch {
                when (val r = repo.callAgentById(id, TIMEOUT) { vaultTree() }) {
                    is ApiResult.Ok -> send(id to r.value)
                    is ApiResult.Err -> note(id, r)
                }
            }
        }.firstOrNull()
        return if (hit != null) Triple(hit.first, hit.second, null) else Triple(null, null, problem)
    }

    private suspend fun pcName(id: String): String =
        repo.state.value.device(id)?.name?.takeIf { it.isNotBlank() } ?: repo.settings.snapshot().agent(id)?.name?.takeIf { it.isNotBlank() } ?: "PC"

    /** A note from the PC, checked against its hash (one more try when the text doesn't match it). */
    private suspend fun fetch(pc: String, path: String): ApiResult<VaultNote> {
        var r = repo.callAgentById(pc, TIMEOUT) { vaultNote(path) }
        if (r is ApiResult.Ok && r.value.hash.isNotEmpty() && VaultSync.sha256(r.value.content) != r.value.hash) {
            val again = repo.callAgentById(pc, TIMEOUT) { vaultNote(path) }
            if (again is ApiResult.Ok) r = again
        }
        return r
    }

    /** Puts the PC's version of a note into the copy, unless an edit of it is waiting (sending that settles it). */
    private suspend fun store(n: VaultNote, tree: VaultEntry? = null, evenIfWaiting: Boolean = false) = lock.withLock {
        if (!evenIfWaiting && _state.value.pending(n.path) != null) return@withLock
        write(noteFile(n.path), n.content)
        texts?.put(n.path, n.content)
        val note = VaultLocalNote(n.path, n.hash, tree?.mtime ?: n.mtime, tree?.size ?: n.size, n.mtime, n.title, n.tags)
        _state.update { it.copy(notes = it.notes + (n.path to note), revision = it.revision + 1) }
    }

    private enum class Sent { DONE, KEPT, STOP }

    /** Sends one waiting edit. STOP: the PC is out of reach, everything stays queued. KEPT: this one stays, go on. */
    private suspend fun send(pc: String, pcName: String, e: VaultEdit): Sent {
        if (e.kind == VaultEdit.APPEND) {
            if (e.tried) {
                // The last try got no answer: it may have arrived. Don't add the same line twice.
                when (val seen = fetch(pc, e.path)) {
                    is ApiResult.Ok -> if (e.text.trim() in seen.value.content) return settle(e, seen.value)
                    is ApiResult.Err -> if (seen.code != 404) return failure(e, seen, pcName)
                }
            }
            lock.withLock { setQueue(_state.value.queue.map { if (it.id == e.id && it.rev == e.rev) it.copy(tried = true) else it }) }
            return when (val r = repo.callAgentById(pc, TIMEOUT) { vaultAppend(e.path, e.text) }) {
                is ApiResult.Ok -> settle(e, r.value)
                is ApiResult.Err -> failure(e, r, pcName)
            }
        }
        return when (val r = repo.callAgentById(pc, TIMEOUT) { vaultWrite(e.path, e.text, e.baseHash) }) {
            is ApiResult.Ok -> settle(e, r.value)
            is ApiResult.Err -> if (r.code == 409) conflict(pc, pcName, e) else failure(e, r, pcName)
        }
    }

    /** The PC took the edit: its answer becomes the copy, unless the note was edited again meanwhile. */
    private suspend fun settle(e: VaultEdit, n: VaultNote): Sent {
        lock.withLock {
            val now = _state.value.queue.firstOrNull { it.id == e.id }
            setQueue(VaultSync.settled(_state.value.queue, e, n.hash))
            val old = _state.value.notes[e.path]
            if (now == null || now.rev == e.rev) {
                if (n.path != e.path) { noteFile(e.path).delete(); texts?.remove(e.path) } // the PC kept its own spelling of the name
                write(noteFile(n.path), n.content)
                texts?.put(n.path, n.content)
                val note = VaultLocalNote(n.path, n.hash, n.mtime, n.size, n.mtime, n.title, n.tags)
                _state.update { it.copy(notes = it.notes - e.path + (n.path to note), revision = it.revision + 1) }
            } else if (old != null) {
                // Newer text is still waiting here: only remember what the PC has now.
                _state.update { it.copy(notes = it.notes + (e.path to old.copy(hash = n.hash, remoteMtime = n.mtime, remoteSize = n.size))) }
            }
            persistIndex()
        }
        return Sent.DONE
    }

    private suspend fun failure(e: VaultEdit, r: ApiResult.Err, pcName: String): Sent {
        // Out of reach or not allowed: everything waits.
        if (r.code == 0 || r.code == 401 || r.code == 403) {
            if (r.code != 0) status { copy(error = Vault.errorText(r.code, r.message, pcName)) }
            return Sent.STOP
        }
        // Only a "this can never work" answer (bad name, too big) marks the edit; anything else is tried again next time.
        if (r.code != 400 && r.code != 413) return Sent.KEPT
        val why = if (r.code == 413) "It is too big for a note" else r.message
        lock.withLock { setQueue(_state.value.queue.map { if (it.id == e.id) it.copy(error = why) else it }) }
        _notices.tryEmit("Couldn't send “${e.path.substringAfterLast('/').removeSuffix(".md")}”: $why. Your text is still on this phone.")
        return Sent.KEPT
    }

    /**
     * The PC's note isn't the one this edit started from. The phone's text goes next to it as
     * `name (conflict <date> <phone>).md`; the PC's version stays and becomes the copy here. Nothing is overwritten.
     */
    private suspend fun conflict(pc: String, pcName: String, e: VaultEdit): Sent {
        val theirs = when (val r = fetch(pc, e.path)) {
            is ApiResult.Ok -> r.value
            is ApiResult.Err -> {
                if (r.code != 404) return failure(e, r, pcName)
                // Deleted on the PC meanwhile: an edit beats a delete, the note comes back.
                return when (val w = repo.callAgentById(pc, TIMEOUT) { vaultWrite(e.path, e.text, Vault.IF_NEW) }) {
                    is ApiResult.Ok -> settle(e, w.value)
                    is ApiResult.Err -> failure(e, w, pcName)
                }
            }
        }
        // The edit did arrive earlier (its answer got lost): nothing to do.
        if (theirs.hash == VaultSync.sha256(e.text)) return settle(e, theirs)
        val who = repo.settings.snapshot().phoneName.ifBlank { "phone" }
        val at = LocalDateTime.now()
        var copy: VaultNote? = null
        for (n in 1..6) {
            val path = VaultSync.conflictPath(e.path, at, who, n)
            when (val w = repo.callAgentById(pc, TIMEOUT) { vaultWrite(path, e.text, Vault.IF_NEW) }) {
                is ApiResult.Ok -> copy = w.value
                is ApiResult.Err -> if (w.code != 409) return failure(e, w, pcName)
            }
            if (copy != null) break
        }
        val kept = copy ?: return Sent.STOP
        store(kept, evenIfWaiting = true)
        val same = lock.withLock {
            val now = _state.value.queue.firstOrNull { it.id == e.id }
            val unchanged = now == null || now.rev == e.rev
            // Edited again while this was sent: that newer text stays queued with its old base and gets its own copy.
            if (unchanged) setQueue(_state.value.queue.filter { it.id != e.id })
            unchanged
        }
        if (same) store(theirs, evenIfWaiting = true)
        lock.withLock { persistIndex() }
        _conflicts.tryEmit(Conflict(e.path, kept.path))
        _notices.tryEmit("“${theirs.title.ifBlank { e.path.substringAfterLast('/') }}” changed on a PC too. Your version is kept as “${kept.path.substringAfterLast('/').removeSuffix(".md")}”.")
        return Sent.DONE
    }

    /** A quick look whether the PC has a newer version of the note being opened. */
    suspend fun freshen(path: String) {
        load()
        val pc = lastGood ?: return
        val s = _state.value
        if (s.pending(path) != null || s.status.syncing) return
        val r = repo.callAgentById(pc, QUICK_TIMEOUT) { vaultNote(path) }
        if (r is ApiResult.Ok && r.value.hash != _state.value.notes[path]?.hash && VaultSync.sha256(r.value.content) == r.value.hash) {
            store(r.value)
            lock.withLock { persistIndex() }
        }
    }

    // ---- things that need a PC now: databases, files, imports ----

    /** Runs [call] on the PC that works (the last good one first). */
    suspend fun <T> online(timeoutMs: Int = TIMEOUT, call: suspend OrbitApi.() -> ApiResult<T>): Pair<ApiResult<T>, String> {
        load()
        val s = repo.settings.snapshot()
        val paired = s.agents.map { it.id }
        if (paired.isEmpty()) return ApiResult.Err(0, "Pair a PC first") to ""
        val st = repo.state.value
        var last: ApiResult<T> = ApiResult.Err(0, "No PC in reach")
        var lastName = ""
        for (id in VaultSync.pcOrder(paired, lastGood, paired.filterTo(HashSet()) { st.device(it)?.online == true })) {
            val r = repo.callAgentById(id, timeoutMs, call = call)
            lastName = pcName(id)
            if (r is ApiResult.Ok) { lastGood = id; return r to lastName }
            last = r
            // A PC that isn't in reach, doesn't allow Files for this phone or has no Notes yet: another one may do.
            if ((r as ApiResult.Err).code !in setOf(0, 401, 403, 404, 405, 503)) break
        }
        return last to lastName
    }

    /** What went wrong with an [online] call, in words. */
    fun errorText(e: ApiResult.Err, pcName: String): String =
        if (e.code == 0) "No PC in reach. This needs one of your PCs online." else Vault.errorText(e.code, e.message, pcName.ifBlank { "The PC" })

    class Download(val uri: android.net.Uri?, val mime: String, val canOpen: Boolean, val error: String?)

    /** Fetches a file of the vault to the Download folder from the PC that works, and remembers where it went. */
    suspend fun download(e: VaultEntry): Download {
        load()
        val order = order()
        if (order.isEmpty()) return Download(null, "", false, "Pair a PC first")
        var got: Download? = null
        var why: String? = null
        for (id in order) {
            why = dev.orbit.app.msg.FileSaver.downloadVault(app, id, pcName(id), e.path) { uri, mime, open -> got = Download(uri, mime, open, null) }
            val d = got
            if (why == null && d != null) {
                lastGood = id
                if (d.canOpen) remember(e, d.uri.toString(), d.mime)
                return d
            }
        }
        return Download(null, "", false, why ?: "No PC in reach")
    }

    private suspend fun order(preferred: String? = null): List<String> {
        val paired = repo.settings.snapshot().agents.map { it.id }
        val st = repo.state.value
        return VaultSync.pcOrder(paired, lastGood, paired.filterTo(HashSet()) { st.device(it)?.online == true }, preferred)
    }

    /** A file opened lately: where its download is, so it opens again without a PC. */
    suspend fun recent(e: VaultEntry): RecentFile? = withContext(Dispatchers.IO) {
        lock.withLock { recents().firstOrNull { it.key == key(e) } }
    }

    suspend fun remember(e: VaultEntry, uri: String, mime: String) = withContext(Dispatchers.IO) {
        lock.withLock {
            val list = (listOf(RecentFile(key(e), uri, mime, e.name)) + recents().filter { it.key != key(e) }).take(RECENT)
            runCatching { write(recentFile, OrbitJson.encodeToString(ListSerializer(RecentFile.serializer()), list)) }
        }
    }

    suspend fun forget(e: VaultEntry) = withContext(Dispatchers.IO) {
        lock.withLock {
            runCatching { write(recentFile, OrbitJson.encodeToString(ListSerializer(RecentFile.serializer()), recents().filter { it.key != key(e) })) }
        }
    }

    private fun recents(): List<RecentFile> =
        read(recentFile)?.let { runCatching { OrbitJson.decodeFromString(ListSerializer(RecentFile.serializer()), it) }.getOrNull() }.orEmpty()

    private fun key(e: VaultEntry) = "${e.path}|${e.mtime}|${e.size}"

    /** Uploads [items] into [folder], one by one, keeping their relative paths. Progress in [importing]. */
    fun importFiles(items: List<ImportItem>, folder: String, title: String = if (items.size == 1) "Uploading 1 file" else "Uploading ${items.size} files") {
        if (items.isEmpty() || importJob?.isActive == true) return
        _importing.value = Import(title, items.size)
        importJob = scope.launch {
            val failed = mutableListOf<Pair<String, String>>()
            var pcName = ""
            try {
                for ((i, item) in items.withIndex()) {
                    _importing.update { it?.copy(done = i, current = item.path, sent = 0, size = item.size) }
                    val (r, name) = online {
                        val input = item.open() ?: return@online ApiResult.Err(-1, "Can't read it")
                        vaultUpload(item.path, item.size, input, folder) { n -> _importing.update { it?.copy(sent = n) } }
                    }
                    pcName = name
                    if (r is ApiResult.Err) {
                        failed += item.path to if (r.code == -1) r.message else errorText(r, name)
                        _importing.update { it?.copy(failed = failed.toList()) }
                        // Nothing in reach or not allowed: the rest would fail the same way.
                        if (r.code == 0 || r.code == 401 || r.code == 403) {
                            _importing.update { it?.copy(finished = true, ok = false, result = if (i == 0) errorText(r, name) else "Stopped after $i of ${items.size}: ${errorText(r, name)}") }
                            return@launch
                        }
                    }
                }
                val ok = items.size - failed.size
                _importing.update {
                    it?.copy(done = items.size, finished = true, ok = failed.isEmpty(), result = when {
                        failed.isEmpty() -> (if (ok == 1) "1 file is" else "$ok files are") + " in ${folder.ifEmpty { Vault.FILES }} on $pcName and your other PCs"
                        ok == 0 -> "Nothing could be uploaded"
                        else -> "$ok uploaded, ${failed.size} couldn't be"
                    })
                }
            } catch (e: CancellationException) {
                val n = _importing.value?.done ?: 0
                _importing.update { it?.copy(finished = true, cancelled = true, ok = false, result = "Stopped. $n of ${items.size} were uploaded.") }
                throw e
            } finally {
                requestSync()
            }
        }
    }

    /** Sends a .zip (a Notion or Obsidian export) to be unpacked as notes under [folder] ("" = `Imported/<time>`). */
    fun importZip(item: ImportItem, folder: String = "") {
        if (importJob?.isActive == true) return
        _importing.value = Import("Importing ${item.path}", 1, current = item.path, size = item.size)
        importJob = scope.launch {
            try {
                val (r, name) = online {
                    val input = item.open() ?: return@online ApiResult.Err(-1, "Can't read it")
                    vaultImport(item.size, input, folder) { n -> _importing.update { it?.copy(sent = n) } }
                }
                _importing.update {
                    when (r) {
                        is ApiResult.Ok -> it?.copy(done = 1, finished = true, ok = r.value.imported > 0, result = result(r.value), skipped = r.value.skipped)
                        is ApiResult.Err -> it?.copy(finished = true, ok = false, result = if (r.code == -1) r.message else if (r.code == 400) "That isn't a .zip Orbithread can read: ${r.message}" else errorText(r, name))
                    }
                }
            } catch (e: CancellationException) {
                _importing.update { it?.copy(finished = true, cancelled = true, ok = false, result = "Stopped. Nothing was imported.") }
                throw e
            } finally {
                requestSync()
            }
        }
    }

    private fun result(r: VaultImportResult): String = if (r.imported == 0) "Nothing in the .zip could be imported" else VaultImport.resultText(r)

    fun cancelImport() { importJob?.cancel() }

    fun clearImport() { if (importJob?.isActive != true) _importing.value = null }

    companion object {
        private const val TIMEOUT = 8000
        private const val QUICK_TIMEOUT = 4000
        /** A PC's "vault changed" waits this long for more before the copy syncs. */
        private const val PC_CHANGE_SETTLE_MS = 600L
        private const val PARALLEL = 4
        private const val RECENT = 40
        /** A note's start that [heads] reads: its properties fit (a meeting's summary is at most 1000 characters). */
        const val HEAD_MAX = 16 * 1024
        /** An expired checklist whose removal failed (no PC in reach) is tried again after this long. */
        private const val REMOVE_RETRY_MS = 10 * 60_000L
        /** What is read of a note to tell whether it is a checklist: its front matter is short. */
        private const val CHECKLIST_HEAD = 4 * 1024
        /** Between two looks for records while the copy keeps changing. */
        private const val CRM_SETTLE_MS = 250L
        private const val CRM_MOVED = "It changed on another device meanwhile. Nothing was overwritten: check the fields and save again."

        @Volatile private var instance: NotesVault? = null

        fun get(context: Context): NotesVault = instance ?: synchronized(this) {
            instance ?: NotesVault(context.applicationContext).also { instance = it }
        }
    }
}
