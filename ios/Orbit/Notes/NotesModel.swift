// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import Observation

/// Notes on the PCs (docs/NOTES.md): which PC serves them, what was read from it, and the requests. Every paired PC
/// holds the same vault (they sync), so one PC serves it; the PC must allow Files for this iPhone. Notes are read from
/// the PC each time: without a PC in reach there is nothing to show (no offline copy on iPhone yet). One for the Notes
/// tab and Search, so a page opened from either knows the vault already.
@MainActor
@Observable
final class NotesModel {
    /// What is typed in Notes' own search field.
    var query = ""
    /// The thought being written at the top of Notes. Here, so it stays whatever else opens.
    var thought = ""
    /// The notes and files changed last.
    private(set) var recent: [VaultHit] = []
    private(set) var hits: [VaultHit] = []
    private(set) var entries: [VaultEntry] = []
    private(set) var error: String?
    private(set) var searchError: String?
    private(set) var loading = false
    /// The vault was read at least once.
    private(set) var loaded = false
    private(set) var searching = false
    private(set) var pcId: String?
    private var allMeetings: [Meetings.Meeting] = []
    @ObservationIgnored private var meetingFiles: [VaultEntry] = []
    @ObservationIgnored private var meetingProps: [String: Meetings.Props] = [:]
    @ObservationIgnored private var loads = LatestRequest()
    @ObservationIgnored private var searches = LatestRequest()
    @ObservationIgnored private weak var store: Store?

    func attach(_ store: Store) {
        self.store = store
        if pcId == nil { pcId = UserDefaults.standard.string(forKey: "notesPC") }
        if pcId.flatMap({ store.agent($0) }) == nil {
            pcId = store.agents.first { !store.health.needsPair.contains($0.id) }?.id ?? store.agents.first?.id
        }
    }

    func choose(_ id: String) {
        pcId = id
        UserDefaults.standard.set(id, forKey: "notesPC")
        Task { await load() }
    }

    var pc: PairedAgent? { pcId.flatMap { store?.agent($0) } }

    func client() throws -> AgentClient {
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

    /// Reads the vault. Pages share the answer, so it isn't cancelled with the page that asked.
    func load() async {
        await Task { await read() }.value
    }

    private func read() async {
        let request = loads.start()
        loading = true
        defer { if loads.isLatest(request) { loading = false } }
        do {
            let c = try client()
            async let r = c.vaultRecent(limit: 20)
            async let t = c.vaultTree()
            let (newRecent, tree) = (try await r, try await t)
            guard loads.isLatest(request) else { return }
            recent = newRecent
            entries = tree.entries
            listMeetings()
            loaded = true
            error = nil
            await readMeetings(c, request)
        } catch {
            if loads.isLatest(request) { self.error = text(error) }
        }
    }

    private func listMeetings() {
        allMeetings = Meetings.list(entries, props: meetingProps, now: Int64(Date().timeIntervalSince1970 * 1000))
    }

    /// The meetings' dates, people and summaries, in one more request when their files changed. Without them the list
    /// still shows every meeting, from its names.
    private func readMeetings(_ c: AgentClient, _ request: Int) async {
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
            let found = try await client().vaultSearch(q)
            guard searches.isLatest(request) else { return }
            hits = found
        } catch {
            guard searches.isLatest(request), !Task.isCancelled else { return }
            hits = []
            searchError = text(error)
        }
        searching = false
    }

    /// Adds the thought as a line to today's note in Inbox. It stays in its field until it got there.
    func capture() async {
        let text = thought
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "HH:mm"
        let now = Date()
        let path = Vault.inboxPath(now)
        do {
            _ = try await client().vaultAppend(path, text: Vault.captureLine(text, time: f.string(from: now)))
            store?.toast = "Added to \(String(path.dropLast(3)))"
            if thought == text { thought = "" }
            await load()
        } catch {
            store?.toast = self.text(error)
        }
    }

    /// Creates an empty note `name` in `folder`; its path, or nil (and why, as a toast).
    func create(_ name: String, in folder: String) async -> String? {
        guard let path = Vault.notePath(name, in: folder) else {
            store?.toast = "Give the note a name without / \\ : * ? \" < > |"
            return nil
        }
        do {
            _ = try await client().vaultWrite(path, content: "", ifHash: Vault.ifNew)
            await load()
            return path
        } catch let e as APIError where e.status == 409 {
            store?.toast = "There's already a note with that name here"
        } catch {
            store?.toast = text(error)
        }
        return nil
    }

    func note(_ path: String) async throws -> VaultNote {
        try await client().vaultNote(path)
    }

    func save(_ path: String, content: String, ifHash: String) async throws -> VaultNote {
        let c = try client()
        let n: VaultNote
        do {
            n = try await c.vaultWrite(path, content: content, ifHash: ifHash)
        } catch let e as APIError where e.status == 409 {
            // The PC has this very text: an earlier try got there and its answer was lost.
            guard let there = try? await c.vaultNote(path), there.text == content else { throw e }
            n = there
        }
        Task { await load() } // the list; the note itself is saved
        return n
    }

    /// Saves `content` as a new note next to the one at `path`; its path.
    func saveCopy(_ path: String, content: String) async throws -> String {
        let c = try client()
        for i in 1...20 {
            let to = Vault.copyPath(path, i)
            do {
                _ = try await c.vaultWrite(to, content: content, ifHash: Vault.ifNew)
                Task { await load() }
                return to
            } catch let e as APIError where e.status == 409 {
                continue
            }
        }
        throw APIError(message: "There are too many copies of this note.", kind: .badAnswer)
    }

    func delete(_ path: String) async -> Bool {
        do {
            try await client().vaultDelete(path)
            NoteDrafts.shared.remove(path)
            store?.toast = "Deleted. It is in the vault's trash on your PCs."
            await load()
            return true
        } catch {
            store?.toast = text(error)
            return false
        }
    }

    /// Renames a note in its folder; the new path, or nil.
    func rename(_ path: String, to name: String) async -> String? {
        let folder = path.lastIndex(of: "/").map { String(path[..<$0]) } ?? ""
        guard let to = Vault.notePath(name, in: folder) else {
            store?.toast = "That name can't be used"
            return nil
        }
        do {
            try await client().vaultMove(from: path, to: to)
            NoteDrafts.shared.move(from: path, to: to)
            await load()
            return to
        } catch let e as APIError where e.status == 409 {
            store?.toast = "That name is taken here"
        } catch {
            store?.toast = text(error)
        }
        return nil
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
