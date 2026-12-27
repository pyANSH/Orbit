// SPDX-License-Identifier: GPL-3.0-or-later
import QuickLook
import SwiftUI

/// Orbit Notes (docs/NOTES.md): capture a thought, browse, search, read and edit the notes on your PCs. Every paired
/// PC holds the same vault (they sync), so one PC serves it; the PC must allow Files for this iPhone. Notes are read
/// from the PC each time: without a PC in reach there is nothing to show (no offline copy on iPhone yet).
/// Push it inside a NavigationStack (it has none of its own).
struct NotesView: View {
    @EnvironmentObject var store: Store
    @StateObject private var model = NotesModel()
    @State private var capture = ""
    @State private var adding = false
    @State private var newNote = false
    @State private var newName = ""
    @State private var opened: String?

    init() {}

    var body: some View {
        List {
            if store.agents.isEmpty {
                Text("Pair a PC first: your notes live on your PCs.").foregroundStyle(.secondary)
            } else {
                Section {
                    TextField("Capture a thought, a link, a to-do…", text: $capture, axis: .vertical)
                        .lineLimit(1...6)
                    Button {
                        Task {
                            adding = true
                            defer { adding = false }
                            if await model.capture(capture) { capture = "" }
                        }
                    } label: {
                        if adding { ProgressView() } else { Label("Add to today's Inbox note", systemImage: "tray.and.arrow.down") }
                    }
                    .disabled(adding || capture.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
                if let err = model.error {
                    Section {
                        Label(err, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.orange)
                    }
                }
                if !model.query.trimmingCharacters(in: .whitespaces).isEmpty {
                    NotesHits(model: model, hits: model.hits, empty: model.searching ? "Searching…" : "Nothing matches “\(model.query.trimmingCharacters(in: .whitespaces))”")
                } else {
                    Section("Recent") {
                        if model.recent.isEmpty {
                            Text(model.loading ? "Getting your notes…" : "No notes yet").foregroundStyle(.secondary)
                        }
                        ForEach(model.recent) { h in NotesHitRow(model: model, hit: h) }
                    }
                    Section("Browse") {
                        NavigationLink { NotesFolderView(model: model, folder: "") } label: {
                            Label("All notes and files", systemImage: "folder")
                        }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("Notes")
        .searchable(text: $model.query, prompt: "Search notes and files")
        .refreshable { await model.load() }
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                if store.agents.count > 1 {
                    Menu {
                        Picker("Notes from", selection: Binding(get: { model.pcId ?? "" }, set: { model.choose($0) })) {
                            ForEach(store.agents) { a in Text(a.name).tag(a.id) }
                        }
                    } label: {
                        Image(systemName: "desktopcomputer")
                    }
                    .accessibilityLabel("Notes from")
                }
                if !store.agents.isEmpty {
                    Button { newName = ""; newNote = true } label: { Image(systemName: "square.and.pencil") }
                        .accessibilityLabel("New note")
                }
            }
        }
        .alert("New note", isPresented: $newNote) {
            TextField("Name", text: $newName)
            Button("Create") { Task { opened = await model.create(newName, in: "") } }
            Button("Cancel", role: .cancel) {}
        }
        .navigationDestination(item: $opened) { p in NoteView(model: model, path: p) }
        .task(id: model.query) { await model.search() }
        .task {
            model.attach(store)
            await model.load()
        }
    }
}

/// Which PC serves the notes, what was read from it, and the requests (docs/NOTES.md 3).
@MainActor
final class NotesModel: ObservableObject {
    @Published var query = ""
    @Published private(set) var recent: [VaultHit] = []
    @Published private(set) var hits: [VaultHit] = []
    @Published private(set) var entries: [VaultEntry] = []
    @Published private(set) var error: String?
    @Published private(set) var loading = false
    @Published private(set) var searching = false
    @Published private(set) var pcId: String?
    private weak var store: Store?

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

    func load() async {
        loading = true
        defer { loading = false }
        do {
            let c = try client()
            async let r = c.vaultRecent(limit: 20)
            async let t = c.vaultTree()
            recent = try await r
            entries = try await t.entries
            error = nil
        } catch {
            self.error = text(error)
        }
    }

    func search() async {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else {
            hits = []
            return
        }
        try? await Task.sleep(nanoseconds: 300_000_000) // typing: ask once it pauses
        guard !Task.isCancelled else { return }
        searching = true
        defer { searching = false }
        do {
            hits = try await client().vaultSearch(q)
            error = nil
        } catch {
            if !Task.isCancelled { self.error = text(error) }
        }
    }

    /// Adds a line to today's note in Inbox; true when it got there.
    func capture(_ text: String) async -> Bool {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "HH:mm"
        let now = Date()
        let path = Vault.inboxPath(now)
        do {
            _ = try await client().vaultAppend(path, text: Vault.captureLine(text, time: f.string(from: now)))
            store?.toast = "Added to \(String(path.dropLast(3)))"
            await load()
            return true
        } catch {
            store?.toast = self.text(error)
            return false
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

/// Search results.
struct NotesHits: View {
    @ObservedObject var model: NotesModel
    let hits: [VaultHit]
    let empty: String

    var body: some View {
        Section {
            if hits.isEmpty { Text(empty).foregroundStyle(.secondary) }
            ForEach(hits) { h in NotesHitRow(model: model, hit: h) }
        }
    }
}

/// A note or file from search or Recent.
struct NotesHitRow: View {
    @ObservedObject var model: NotesModel
    let hit: VaultHit

    var body: some View {
        if hit.isNote {
            NavigationLink { NoteView(model: model, path: hit.path) } label: { label }
        } else {
            VaultFileRow(model: model, entry: VaultEntry(path: hit.path, kind: hit.kind, size: nil, mtime: hit.mtime, title: hit.title, tags: hit.tags))
        }
    }

    private var label: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(hit.label).font(.subheadline.weight(.medium)).lineLimit(1)
            if let s = hit.snippet, !s.isEmpty {
                Text(s.replacingOccurrences(of: "\n", with: " ")).font(.caption).foregroundStyle(.secondary).lineLimit(2)
            } else {
                Text(hit.path).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
        }
    }
}

/// One folder of the vault: its folders, notes and files.
struct NotesFolderView: View {
    @ObservedObject var model: NotesModel
    let folder: String
    @State private var newNote = false
    @State private var newName = ""
    @State private var opened: String?

    var body: some View {
        let items = Vault.children(model.entries, of: folder)
        List {
            if let err = model.error {
                Label(err, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.orange)
            }
            if items.isEmpty {
                Text(model.loading ? "Reading the folder…" : "Nothing here yet").foregroundStyle(.secondary)
            }
            ForEach(items) { e in
                if e.isFolder {
                    NavigationLink { NotesFolderView(model: model, folder: e.path) } label: {
                        Label(e.name, systemImage: "folder")
                    }
                } else if e.isNote {
                    NavigationLink { NoteView(model: model, path: e.path) } label: {
                        Label(e.label, systemImage: "doc.text")
                    }
                } else {
                    VaultFileRow(model: model, entry: e)
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle(folder.isEmpty ? "All notes" : (folder.split(separator: "/").last.map(String.init) ?? folder))
        .refreshable { await model.load() }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button { newName = ""; newNote = true } label: { Image(systemName: "square.and.pencil") }
                    .accessibilityLabel("New note here")
            }
        }
        .alert("New note", isPresented: $newNote) {
            TextField("Name", text: $newName)
            Button("Create") { Task { opened = await model.create(newName, in: folder) } }
            Button("Cancel", role: .cancel) {}
        }
        .navigationDestination(item: $opened) { p in NoteView(model: model, path: p) }
    }
}

/// A file in the vault (an image, a PDF…): fetched from the PC and opened in Quick Look when tapped.
struct VaultFileRow: View {
    @EnvironmentObject var store: Store
    @ObservedObject var model: NotesModel
    let entry: VaultEntry
    @State private var progress: Double?
    @State private var preview: URL?

    var body: some View {
        HStack {
            Button { fetch { preview = $0 } } label: {
                HStack {
                    Label(entry.name, systemImage: Vault.isImage(entry.path) ? "photo" : "doc")
                    Spacer()
                    if let p = progress {
                        ProgressView(value: p).frame(width: 60)
                    } else if let s = entry.size {
                        Text(TransferRow.bytes(s)).font(.caption).foregroundStyle(.secondary)
                    }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            Button {
                fetch {
                    try TransferCenter.keep($0)
                    store.toast = "Saved in Files › Orbithread"
                }
            } label: {
                Image(systemName: "arrow.down.circle").frame(minWidth: 44, minHeight: 44)
            }
            .buttonStyle(.borderless)
            .disabled(progress != nil)
            .accessibilityLabel("Download \(entry.name)")
        }
        .quickLookPreview($preview)
    }

    @MainActor private func fetch(then use: @escaping @MainActor (URL) throws -> Void) {
        guard progress == nil else { return }
        Task {
            progress = 0
            defer { progress = nil }
            do {
                try use(try await model.download(entry) { n, total in progress = Double(n) / Double(max(total, 1)) })
            } catch {
                store.toast = model.text(error)
            }
        }
    }
}
