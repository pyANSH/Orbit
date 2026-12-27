// SPDX-License-Identifier: GPL-3.0-or-later
import QuickLook
import SwiftUI
import UIKit

/// One note: its properties, its text as formatted Markdown (tick a to-do right here), links to other notes and
/// back, and Edit, Rename, Delete. An edit is saved with the version it started from: if the note changed on another
/// device meanwhile, nothing is overwritten and the text stays in the editor.
struct NoteView: View {
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    @ObservedObject var model: NotesModel
    /// Where the note was when it was opened; `path` follows a rename.
    private let opened: String
    @State private var renamedTo: String?
    @State private var note: VaultNote?
    /// A text written here that isn't on a PC yet (NoteDrafts).
    @State private var draft: NoteDraft?
    @State private var savingTicks = false
    @State private var error: String?
    @State private var editing = false
    @State private var renaming = false
    @State private var newName = ""
    @State private var confirmDelete = false
    @State private var linked: String?
    @State private var tagSearch: String?
    @State private var preview: URL?

    init(model: NotesModel, path: String) {
        self.model = model
        opened = path
    }

    private var path: String { renamedTo ?? opened }

    var body: some View {
        List {
            if let note {
                if draft != nil {
                    Section {
                        Label("Your last changes to this note aren’t saved yet.", systemImage: "exclamationmark.triangle")
                            .font(.footnote).foregroundStyle(.orange)
                        Button("Go on editing") { editing = true }
                    }
                }
                let props = note.orderedProps
                if !props.isEmpty {
                    Section {
                        ForEach(props.indices, id: \.self) { i in
                            LabeledContent(props[i].0, value: Vault.propText(props[i].1))
                        }
                    }
                }
                Section {
                    if Markdown.body(note.text).trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Text("This note is empty. Tap the pencil to write.").foregroundStyle(.secondary)
                    } else {
                        MarkdownView(blocks: Markdown.parse(note.text), toggle: { i in toggle(i) }, image: { t, alt, wiki in
                            AnyView(NotePictureView(model: model, path: picturePath(t, wiki: wiki), alt: alt))
                        })
                            .environment(\.openURL, OpenURLAction { url in open(url) })
                    }
                }
                let backlinks = note.backlinks ?? []
                if !backlinks.isEmpty {
                    Section("Linked from") {
                        ForEach(backlinks, id: \.path) { b in
                            NavigationLink { NoteView(model: model, path: b.path) } label: {
                                Text(b.title?.isEmpty == false ? b.title! : b.path)
                            }
                        }
                    }
                }
                if let ms = note.mtime {
                    Section {
                        Text("Changed \(Date(timeIntervalSince1970: Double(ms) / 1000).formatted(.relative(presentation: .named)))")
                            .font(.caption).foregroundStyle(.secondary)
                    }
                }
            } else if let error {
                Label(error, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.orange)
            } else {
                HStack { ProgressView(); Text("Getting the note…").foregroundStyle(.secondary) }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle(note?.displayTitle ?? "Note")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                if note != nil {
                    Button { editing = true } label: { Image(systemName: "pencil") }
                        .accessibilityLabel("Edit")
                        .disabled(savingTicks)
                    Menu {
                        Button { UIPasteboard.general.string = note?.text; store.toast = "Copied" } label: {
                            Label("Copy the note's text", systemImage: "doc.on.doc")
                        }
                        Button { download() } label: { Label("Download", systemImage: "arrow.down.circle") }
                        Button { newName = note?.displayTitle ?? ""; renaming = true } label: {
                            Label("Rename", systemImage: "character.cursor.ibeam")
                        }
                        Button(role: .destructive) { confirmDelete = true } label: {
                            Label("Delete", systemImage: "trash")
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                    }
                    .accessibilityLabel("More: rename or delete")
                }
            }
        }
        .sheet(isPresented: $editing, onDismiss: { Task { await load() } }) {
            if let note {
                NoteEditor(model: model, note: note) { saved in self.note = saved }
            }
        }
        .alert("Rename", isPresented: $renaming) {
            TextField("Name", text: $newName)
            Button("Rename") {
                Task {
                    if let to = await model.rename(path, to: newName) {
                        store.toast = "Renamed"
                        renamedTo = to
                        await load()
                    }
                }
            }
            Button("Cancel", role: .cancel) {}
        }
        .confirmationDialog("Delete “\(note?.displayTitle ?? "")”?", isPresented: $confirmDelete, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
                Task { if await model.delete(path) { dismiss() } }
            }
        } message: {
            Text("To the vault's trash on your PCs")
        }
        .navigationDestination(item: $linked) { p in NoteView(model: model, path: p) }
        .navigationDestination(item: $tagSearch) { q in NotesSearchView(model: model, query: q) }
        .quickLookPreview($preview)
    }

    private func picturePath(_ target: String, wiki: Bool) -> String? {
        Vault.picturePath(target, wiki: wiki, from: path, paths: model.entries.map(\.path), links: note?.links ?? [])
    }

    /// A picture or another file of the vault, full screen (Quick Look: pinch to zoom).
    private func show(_ p: String) {
        Task {
            if Vault.isImage(p) {
                if let u = await NotePictures.openable(p, model: model) { preview = u } else { store.toast = "Couldn't load this picture" }
            } else if let e = model.entries.first(where: { $0.path == p }) {
                do { preview = try await model.download(e) { _, _ in } } catch { store.toast = model.text(error) }
            } else {
                store.toast = "There's no file called “\(p)” yet"
            }
        }
    }

    /// The note as a file in Files › On My iPhone › Orbit.
    @MainActor private func download() {
        guard let text = note?.text else { return }
        let name = Transfers.safeFileName(path.split(separator: "/").last.map(String.init) ?? "Note.md")
        let tmp = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmp) }
        do {
            try FileManager.default.createDirectory(at: tmp, withIntermediateDirectories: true)
            let file = tmp.appendingPathComponent(name)
            try Data(text.utf8).write(to: file)
            try TransferCenter.keep(file)
            store.toast = "Saved in Files › Orbithread"
        } catch {
            store.toast = "Couldn’t save the note"
        }
    }

    private func load() async {
        draft = NoteDrafts.shared.draft(path)
        guard !savingTicks else { return }
        do {
            let n = try await model.note(path)
            guard !savingTicks else { return } // ticked meanwhile: this is the text before it
            note = n
            error = nil
        } catch {
            if Task.isCancelled { return }
            self.error = model.text(error)
            if note != nil { store.toast = model.text(error) }
        }
    }

    /// Ticks or unticks the `index`-th to-do and saves it with the version read. Ticks made while one is on its way
    /// go after it, with the version that save made.
    private func toggle(_ index: Int) {
        guard let n = note, let changed = Markdown.toggleTask(n.text, index: index) else { return }
        note?.content = changed // at once; put back if the PC refuses
        guard !savingTicks else { return }
        savingTicks = true
        Task {
            var saved = n
            do {
                while let text = note?.text, text != saved.text {
                    saved = try await model.save(n.path, content: text, ifHash: saved.hash ?? "")
                }
                note = saved
                savingTicks = false
            } catch {
                note = saved
                savingTicks = false
                store.toast = model.text(error)
                if (error as? APIError)?.status == 409 { await load() } // changed elsewhere: show that version
            }
        }
    }

    /// Links in the note: other notes and tags open here, web and mail links in their apps.
    private func open(_ url: URL) -> OpenURLAction.Result {
        switch MarkdownView.target(of: url) {
        case .note(let t)?:
            if let p = Vault.linkPath(t, from: path, paths: model.entries.map(\.path), links: note?.links ?? []) {
                if p.lowercased().hasSuffix(".md") { linked = p } else { show(p) }
            } else {
                store.toast = "There's no note called “\(t)” yet"
            }
            return .handled
        case .tag(let t)?:
            tagSearch = "tag:" + t
            return .handled
        case .picture(let t, _, let wiki)?:
            if let p = picturePath(t, wiki: wiki) { show(p) } else { store.toast = "Couldn't load this picture" }
            return .handled
        case .url?:
            return .systemAction
        case nil:
            return .discarded
        }
    }
}

/// Search results for a query set from a note (a tag).
struct NotesSearchView: View {
    @ObservedObject var model: NotesModel
    let query: String
    @State private var hits: [VaultHit]?
    @State private var error: String?

    var body: some View {
        List {
            if let error {
                Label(error, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.orange)
            }
            NotesHits(model: model, hits: hits ?? [], empty: hits == nil ? "Searching…" : "Nothing matches “\(query)”")
        }
        .listStyle(.insetGrouped)
        .navigationTitle(query)
        .task {
            do {
                hits = try await model.client().vaultSearch(query)
            } catch {
                hits = []
                self.error = model.text(error)
            }
        }
    }
}

/// Edits a note's whole text (Markdown, front matter included) and saves it with the version it started from. What is
/// written is kept on this iPhone until it is saved or discarded (NoteDrafts).
struct NoteEditor: View {
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @ObservedObject var model: NotesModel
    let note: VaultNote
    let saved: (VaultNote) -> Void
    private let drafts = NoteDrafts.shared
    @State private var text: String
    /// The version the text started from: the note's, or an earlier one when a draft goes on.
    @State private var base: String
    @State private var saving = false
    @State private var error: String?
    @State private var conflict = false
    @State private var confirmDiscard = false

    init(model: NotesModel, note: VaultNote, saved: @escaping (VaultNote) -> Void) {
        self.model = model
        self.note = note
        self.saved = saved
        let d = NoteDrafts.shared.draft(note.path)
        _text = State(initialValue: d?.text ?? note.text)
        _base = State(initialValue: d?.base ?? note.hash ?? "")
    }

    private var dirty: Bool { text != note.text }

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 8) {
                if let error {
                    Label(error, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.orange)
                }
                if conflict {
                    Button("Save as a separate note") { save(copy: true) }.disabled(saving)
                }
                TextEditor(text: $text)
                    .font(.body)
                    .disabled(saving) // what is typed now wouldn't be in what is saved
                Text("Write in Markdown: # heading, - list, [[link]], #tag")
                    .font(.caption).foregroundStyle(.secondary)
            }
            .padding(.horizontal)
            .navigationTitle(note.displayTitle)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { if dirty { confirmDiscard = true } else { discard() } }
                        .disabled(saving)
                        .confirmationDialog("Discard your changes?", isPresented: $confirmDiscard, titleVisibility: .visible) {
                            Button("Discard changes", role: .destructive) { discard() }
                            Button("Keep editing", role: .cancel) {}
                        }
                }
                ToolbarItem(placement: .confirmationAction) {
                    if saving {
                        ProgressView()
                    } else {
                        Button("Save") { save(copy: false) }.disabled(!dirty)
                    }
                }
            }
            .task(id: text) {
                try? await Task.sleep(nanoseconds: 500_000_000) // typing: keep it once it pauses
                if !Task.isCancelled { keep() }
            }
            .onChange(of: scenePhase) { _, p in if p != .active { keep() } }
            .interactiveDismissDisabled(dirty || saving)
        }
    }

    private func keep() {
        guard !saving else { return }
        guard dirty else { return drafts.remove(note.path) }
        do {
            try drafts.put(NoteDraft(path: note.path, base: base, text: text, at: Date()))
        } catch {
            self.error = "This iPhone couldn’t keep a copy of your changes. Save before you leave Orbithread."
        }
    }

    private func discard() {
        saving = true // the pending keep() must not bring it back
        drafts.remove(note.path)
        dismiss()
    }

    private func save(copy: Bool) {
        keep()
        saving = true
        Task {
            do {
                if copy {
                    let to = try await model.saveCopy(note.path, content: text)
                    store.toast = "Saved as \(to.split(separator: "/").last.map { String($0.dropLast(3)) } ?? to)"
                } else {
                    saved(try await model.save(note.path, content: text, ifHash: base))
                    store.toast = "Saved · on your PCs"
                }
                drafts.remove(note.path)
                dismiss() // still `saving`: nothing is kept again on the way out
            } catch {
                conflict = (error as? APIError)?.status == 409
                self.error = conflict ? "This note changed on another device since you opened it. Your text is kept on this iPhone."
                    : model.text(error)
                saving = false
            }
        }
    }
}

/// A note's Markdown blocks as SwiftUI text. Links carry an orbit-note: / orbit-tag: URL for notes and tags; the
/// view around it decides what a tap does (OpenURLAction). To-dos call `toggle` with their index.
struct MarkdownView: View {
    let blocks: [MdBlock]
    let toggle: (Int) -> Void
    /// A picture of the vault in the text (target as written, caption, Obsidian embed); nil shows it as a link.
    var image: ((String, String, Bool) -> AnyView)?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            let taskIndex = Self.taskIndexes(blocks)
            ForEach(Array(blocks.enumerated()), id: \.offset) { i, b in
                block(b, task: taskIndex[i])
            }
        }
        .textSelection(.enabled)
        .padding(.vertical, 4)
    }

    @ViewBuilder
    private func block(_ b: MdBlock, task: Int?) -> some View {
        switch b {
        case .heading(let level, let spans):
            Text(Self.text(spans)).font(level == 1 ? .title2.bold() : level == 2 ? .title3.bold() : level == 3 ? .headline : .subheadline.bold())
                .padding(.top, 4)
        case .paragraph(let spans):
            Text(Self.text(spans))
        case .item(let depth, let marker, let checked, let spans):
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                if let checked, let task {
                    Button { toggle(task) } label: {
                        Image(systemName: checked ? "checkmark.square.fill" : "square")
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel(checked ? "Done" : "To do")
                } else {
                    Text(marker).foregroundStyle(.secondary)
                }
                Text(Self.text(spans)).strikethrough(checked == true).foregroundStyle(checked == true ? .secondary : .primary)
            }
            .padding(.leading, CGFloat(depth) * 16)
        case .quote(let spans):
            HStack(spacing: 8) {
                RoundedRectangle(cornerRadius: 1).fill(.secondary).frame(width: 3)
                Text(Self.text(spans)).foregroundStyle(.secondary)
            }
        case .code(let code):
            ScrollView(.horizontal, showsIndicators: false) {
                Text(code).font(.system(.footnote, design: .monospaced)).padding(8)
            }
            .background(Color.secondary.opacity(0.12), in: RoundedRectangle(cornerRadius: 8))
        case .table(let rows):
            ScrollView(.horizontal, showsIndicators: false) {
                Grid(alignment: .leading, horizontalSpacing: 12, verticalSpacing: 6) {
                    ForEach(Array(rows.enumerated()), id: \.offset) { r, cells in
                        GridRow {
                            ForEach(Array(cells.enumerated()), id: \.offset) { _, c in
                                Text(Self.text(c)).fontWeight(r == 0 ? .semibold : .regular)
                            }
                        }
                        if r == 0 { Divider() }
                    }
                }
            }
        case .rule:
            Divider()
        case .image(let target, let alt, let wiki):
            if let image {
                image(target, alt, wiki)
            } else {
                Text(Self.text([MdSpan(text: "🖼 " + (alt.isEmpty ? target : alt), link: .picture(target: target, alt: alt, wiki: wiki))]))
            }
        }
    }

    /// For each to-do block, its number among the to-dos (what `Markdown.toggleTask` counts).
    static func taskIndexes(_ blocks: [MdBlock]) -> [Int: Int] {
        var out: [Int: Int] = [:]
        var n = 0
        for (i, b) in blocks.enumerated() {
            if case .item(_, _, let checked, _) = b, checked != nil {
                out[i] = n
                n += 1
            }
        }
        return out
    }

    static func text(_ spans: [MdSpan]) -> AttributedString {
        var out = AttributedString()
        for s in spans {
            var a = AttributedString(s.text)
            var intent: InlinePresentationIntent = []
            if s.bold { intent.insert(.stronglyEmphasized) }
            if s.italic { intent.insert(.emphasized) }
            if s.strike { intent.insert(.strikethrough) }
            if s.code { intent.insert(.code) }
            if !intent.isEmpty { a.inlinePresentationIntent = intent }
            if let l = s.link, let u = url(l) { a.link = u }
            out += a
        }
        return out
    }

    private static let notePrefix = "orbit-note:"
    private static let tagPrefix = "orbit-tag:"
    private static let picturePrefix = "orbit-picture:"
    private static let embedPrefix = "orbit-embed:" // ![[name.png]]: found by name too

    static func url(_ t: MdTarget) -> URL? {
        let any = CharacterSet.alphanumerics
        switch t {
        case .url(let s): return URL(string: s)
        case .note(let n): return n.addingPercentEncoding(withAllowedCharacters: any).flatMap { URL(string: notePrefix + $0) }
        case .tag(let n): return n.addingPercentEncoding(withAllowedCharacters: any).flatMap { URL(string: tagPrefix + $0) }
        case .picture(let n, _, let wiki):
            return n.addingPercentEncoding(withAllowedCharacters: any).flatMap { URL(string: (wiki ? embedPrefix : picturePrefix) + $0) }
        }
    }

    /// What a tapped link points at: a note, a picture, a tag, or a web or mail link (only those).
    static func target(of url: URL) -> MdTarget? {
        let s = url.absoluteString
        if s.hasPrefix(notePrefix) { return String(s.dropFirst(notePrefix.count)).removingPercentEncoding.map { .note($0) } }
        if s.hasPrefix(tagPrefix) { return String(s.dropFirst(tagPrefix.count)).removingPercentEncoding.map { .tag($0) } }
        for (prefix, wiki) in [(picturePrefix, false), (embedPrefix, true)] where s.hasPrefix(prefix) {
            return String(s.dropFirst(prefix.count)).removingPercentEncoding.map { .picture(target: $0, alt: "", wiki: wiki) }
        }
        if let scheme = url.scheme?.lowercased(), ["http", "https", "mailto"].contains(scheme) { return .url(s) }
        return nil
    }
}
