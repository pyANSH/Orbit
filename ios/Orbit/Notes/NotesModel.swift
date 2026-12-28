// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import Observation

/// Notes and Search share one offline copy. Paired PCs sync the same vault.
@MainActor
@Observable
final class NotesModel {
    /// What is typed in Notes' own search field.
    var query = ""
    /// The thought being written at the top of Notes. Here, so it stays whatever else opens.
    var thought = ""
    /// The notes and files changed last.
    var recent: [VaultHit] = []
    var hits: [VaultHit] = []
    var entries: [VaultEntry] = []
    var error: String?
    var searchError: String?
    var loading = false
    /// The vault was read at least once.
    var loaded = false
    var searching = false
    var pcId: String?
    private var allMeetings: [Meetings.Meeting] = []
    @ObservationIgnored var meetingFiles: [VaultEntry] = []
    @ObservationIgnored var meetingProps: [String: Meetings.Props] = [:]
    @ObservationIgnored var loads = LatestRequest()
    @ObservationIgnored var searches = LatestRequest()
    @ObservationIgnored weak var store: Store?

    @ObservationIgnored let disk = VaultDisk.shared
    @ObservationIgnored var tree = [VaultEntry]()
    @ObservationIgnored var syncTask: Task<Void, Never>?
    @ObservationIgnored var restoreTask: Task<VaultDisk.Index, Error>?
    @ObservationIgnored var restored = false
    @ObservationIgnored var again = false
    @ObservationIgnored var mutating = Set<String>()
    @ObservationIgnored private var attached = Set<String>()
    var slots = [String: VaultSlot]()
    var detached = [VaultSlot]()
    var recovery = [VaultDisk.Recovery]()
    var drafts = [NoteDraft]()
    var checklists = [VaultEntry]()
    var pending = 0

    func attach(_ store: Store) {
        self.store = store
        if paired != attached {
            attached = paired
            resetCopy()
        }
        if pcId == nil { pcId = UserDefaults.standard.string(forKey: "notesPC") }
        if pcId.flatMap({ store.agent($0) }) == nil {
            pcId = store.agents.first { !store.health.needsPair.contains($0.id) }?.id ?? store.agents.first?.id
        }
    }

    func choose(_ id: String) {
        resetCopy()
        pcId = id
        UserDefaults.standard.set(id, forKey: "notesPC")
        Task { await load() }
    }

    var pc: PairedAgent? { pcId.flatMap { store?.agent($0) } }

    func client() throws -> AgentClient {
        try Vault.requireNotes()
        guard let store, let pc else { throw APIError(message: "Pair a PC first.", kind: .badAddress) }
        return store.client(pc)
    }

    /// The text for a failed request, in Notes' words.
    func text(_ error: Error) -> String {
        guard let e = error as? APIError else { return error.localizedDescription }
        if let s = e.status { return Vault.errorText(s, e.message, pc: pc?.name ?? "Your PC") }
        return e.message
    }

    /// The meetings, newest first; none while Meetings is off.
    var meetings: [Meetings.Meeting] {
        Meetings.canOpen(meetingsOn: Features.isOn("meetings"), notesOn: Features.isOn("notes")) ? allMeetings : []
    }

    /// A paired iPhone can record its first meeting even before the PC has answered.
    var offersMeetings: Bool {
        Meetings.offered(meetingsOn: Features.isOn("meetings"), notesOn: Features.isOn("notes"),
                         hasMeetings: !allMeetings.isEmpty || (!loaded && UserDefaults.standard.integer(forKey: Meetings.seenKey) > 0),
                         pcRecords: store?.agents.isEmpty == false || Meetings.records(store?.devices ?? []))
    }

    func ensureLoaded() async {
        if !loaded, !loading { await load() }
    }

    func listMeetings() {
        allMeetings = Meetings.list(entries, props: meetingProps, now: Int64(Date().timeIntervalSince1970 * 1000))
    }

    /// The meetings' dates, people and summaries, in one more request when their files changed. Without them the list
    /// still shows every meeting, from its names.
    func readMeetings(_ c: AgentClient, _ request: Int) async {
        guard Meetings.canOpen(meetingsOn: Features.isOn("meetings"), notesOn: Features.isOn("notes")) else { return }
        UserDefaults.standard.set(allMeetings.count, forKey: Meetings.seenKey)
        let files = entries.filter { $0.path.hasPrefix(Meetings.folder + "/") }
        guard files != meetingFiles, !files.isEmpty, let rows = try? await c.vaultQuery(Meetings.folder), loads.isLatest(request) else { return }
        meetingFiles = files
        meetingProps = Dictionary(rows.map { ($0.path, Meetings.props($0.props ?? [:])) }, uniquingKeysWith: { a, _ in a })
        listMeetings()
    }

    /// Searches for `query` once typing pauses.
    func search() async {
        let request = searches.start()
        let q = query.trimmingCharacters(in: .whitespaces)
        searchError = nil
        searching = !q.isEmpty
        guard !q.isEmpty else {
            hits = []
            return
        }
        try? await Task.sleep(for: .milliseconds(300))
        guard searches.isLatest(request), !Task.isCancelled else { return }
        do {
            let found = try await find(q)
            guard searches.isLatest(request) else { return }
            hits = found
        } catch {
            guard searches.isLatest(request), !Task.isCancelled else { return }
            hits = []
            searchError = text(error)
        }
        searching = false
    }

    func find(_ query: String, limit: Int = 40) async throws -> [VaultHit] {
        try await restore()
        let scope = paired
        let local = try await VaultSearch(query).search(entries, slots: slots, disk: disk, limit: limit)
        try Vault.requireNotes()
        guard scope == paired else { throw CancellationError() }
        if !entries.isEmpty && !entries.contains(where: { $0.isNote && slots[$0.path] == nil }) { return local }
        do {
            let more = try await client().vaultSearch(query, limit: limit)
            try Vault.requireNotes()
            guard scope == paired else { throw CancellationError() }
            return Array((local + more.filter { slots[$0.path] == nil }).prefix(limit))
        } catch {
            if !entries.isEmpty && scope == paired { return local }
            throw error
        }
    }

    func capture() async {
        let typed = thought
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "HH:mm"
        let now = Date()
        let path = Vault.inboxPath(now)
        do {
            try await restore()
            let line = Vault.captureLine(typed, time: f.string(from: now))
            let old = try local(path)?.note
            _ = try await save(path, content: Vault.appended(line, to: old?.text ?? ""),
                               ifHash: old?.hash ?? Vault.ifNew, edit: .append(line))
            store?.toast = "Added to \(String(path.dropLast(3)))"
            if thought == typed { thought = "" }
        } catch { store?.toast = text(error) }
    }

    func create(_ name: String, in folder: String) async -> String? {
        guard let path = Vault.notePath(name, in: folder) else {
            store?.toast = "Give the note a name without / \\ : * ? \" < > |"
            return nil
        }
        do {
            _ = try await save(path, content: "", ifHash: Vault.ifNew)
            return path
        } catch let e as APIError where e.status == 409 {
            store?.toast = "There's already a note with that name here"
        } catch { store?.toast = text(error) }
        return nil
    }

    func note(_ path: String, refresh: Bool = false) async throws -> VaultNote {
        try await restore()
        let old = try local(path)
        if let old, old.pending || !refresh { return old.note }
        guard let id = pcId else { throw VaultSync.changed }
        let peer = VaultDisk.peer(id)
        do {
            let answer = try await client().vaultNote(path)
            try check(peer)
            guard slots[path]?.version == old?.note.hash, !mutating.contains(path) else {
                if let current = try local(path) { return current.note }
                throw VaultSync.changed
            }
            try cache(answer, at: path, peer: peer)
            return answer
        } catch {
            try check(peer)
            if let old, (error as? APIError)?.status == nil { return old.note }
            throw error
        }
    }

    func save(_ path: String, content: String, ifHash: String, edit: VaultOperation? = nil) async throws -> VaultNote {
        try await restore()
        guard !mutating.contains(path) else { throw VaultSync.changed }
        let old: VaultRecord
        if ifHash == Vault.ifNew {
            guard slots[path] == nil else { throw VaultSync.changed }
            // The day note may be listed but not downloaded yet. A conditional create gets
            // a conflict in that case, and the append is replayed against its actual text.
            if edit == nil, entries.contains(where: { $0.path.lowercased() == path.lowercased() }) { throw VaultSync.changed }
            old = VaultRecord(note: VaultNote(path: path, hash: Vault.ifNew), peers: paired)
        } else {
            guard let cached = try local(path), cached.note.hash == ifHash else { throw VaultSync.changed }
            old = cached
        }
        let next = try old.editing(content, operation: edit, now: Date(), paired: paired)
        try put(next)
        publish()
        requestSync()
        return next.note
    }

    func saveCopy(_ path: String, content: String) async throws -> String {
        try await restore()
        let to = VaultSync.copyPath(path, occupied: Set(entries.map(\.path)).union(slots.keys))
        _ = try await save(to, content: content, ifHash: Vault.ifNew)
        return to
    }

    private func checkedClient(_ note: VaultNote) async throws -> AgentClient {
        guard NoteDrafts.shared.draft(note.path) == nil else {
            throw APIError(message: "Finish editing the draft first.", kind: .badAnswer)
        }
        guard let slot = slots[note.path] else { throw VaultSync.changed }
        if slot.pending {
            let queuedBehindCurrentSync = again
            await load()
            if queuedBehindCurrentSync, slots[note.path]?.pending == true { await load() }
        }
        guard let current = slots[note.path], current.id == slot.id else { throw VaultSync.changed }
        if current.pending {
            throw APIError(message: error ?? "Couldn't sync this note. Try again when a PC is available.", kind: .unreachable)
        }
        guard let id = pcId, let hash = current.version, !hash.isEmpty else { throw VaultSync.changed }
        let peer = VaultDisk.peer(id)
        let c = try client()
        let fresh = try await c.vaultNote(note.path)
        try check(peer)
        // A successful sync changes the local version to a PC hash. Still refuse to
        // delete or rename if the PC gained other text the person hasn't seen.
        guard fresh.hash == hash, slots[note.path]?.version == hash,
              fresh.content?.utf8.elementsEqual(note.text.utf8) == true else { throw VaultSync.changed }
        return c
    }

    func delete(_ note: VaultNote) async -> Bool {
        guard mutating.insert(note.path).inserted else { return false }
        defer { mutating.remove(note.path) }
        do {
            let client = try await checkedClient(note)
            try await client.vaultDelete(note.path)
            try forget(note.path)
            publish()
            store?.toast = "Moved to the vault's trash."
            requestSync()
            return true
        } catch { store?.toast = text(error); return false }
    }

    func rename(_ note: VaultNote, to name: String) async -> String? {
        let path = note.path
        let folder = VaultEntry(path: path).parent
        guard let to = Vault.notePath(name, in: folder), slots[to] == nil, NoteDrafts.shared.draft(to) == nil else {
            store?.toast = "That name can't be used"
            return nil
        }
        guard mutating.insert(path).inserted else { return nil }
        defer { mutating.remove(path) }
        do {
            let client = try await checkedClient(note)
            try await client.vaultMove(from: path, to: to)
            try forget(path)
            publish()
            requestSync()
            return to
        } catch { store?.toast = text(error); return nil }
    }

    /// Fetches a vault file into a temporary file to open it (QuickLook).
    func download(_ entry: VaultEntry, progress: @escaping @MainActor (Int64, Int64) -> Void) async throws -> URL {
        let c = try client()
        // Search hits don't carry the size: the folder list does.
        guard let size = entry.size ?? entries.first(where: { $0.path == entry.path })?.size else {
            throw APIError(message: "Pull down to refresh, then try again.", kind: .badAnswer)
        }
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("notes-files", isDirectory: true)
        try? FileManager.default.removeItem(at: dir) // one file at a time; nothing kept
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let part = dir.appendingPathComponent("download.part")
        try await Ranged.fetch(into: part, size: size, fetch: { from, n in
            try await c.vaultFileRange(entry.path, from: from, length: n)
        }, progress: { n in progress(n, size) })
        let dest = dir.appendingPathComponent(Transfers.safeFileName(entry.name))
        try FileManager.default.moveItem(at: part, to: dest)
        return dest
    }
}
