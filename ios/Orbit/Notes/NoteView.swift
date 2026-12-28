// SPDX-License-Identifier: GPL-3.0-or-later
import QuickLook
import SwiftUI
import UIKit

/// One note: its properties, its text as formatted Markdown (tick a to-do right here), links to other notes and
/// back, and Edit, Rename, Delete. An edit is saved with the version it started from: if the note changed on another
/// device meanwhile, nothing is overwritten and the text stays in the editor.
struct NoteView: View {
    @EnvironmentObject private var store: Store
    @Environment(NotesModel.self) private var model
    @Environment(AppRouter.self) private var router
    @Environment(\.notesTab) private var tab
    @Environment(\.dismiss) private var dismiss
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
    @State private var preview: URL?

    init(path: String) { opened = path }

    private var path: String { renamedTo ?? opened }

    var body: some View {
        List {
            Group { content }.listRowBackground(Palette.surface)
        }
        .panelList()
        .navigationTitle(note?.displayTitle ?? "Note")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load(refresh: true) }
        .onChange(of: model.slots[path]?.version) { old, version in
            guard !editing, !savingTicks else { return }
            if version != nil { note = try? model.local(path)?.note }
            else if old != nil { note = nil; error = "This note moved or was deleted." }
        }
        .task { await load() }
        .task { await model.ensureLoaded() } // its pictures and links are found in the list of files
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
                        Image(systemName: "ellipsis")
                    }
                    .accessibilityLabel("More")
                }
            }
        }
        .sheet(isPresented: $editing, onDismiss: { Task { await load() } }) {
            if let note {
                NoteEditor(note: note) { saved in self.note = saved }
            }
        }
        .alert("Rename", isPresented: $renaming) {
            TextField("Name", text: $newName)
            Button("Rename") {
                Task {
                    if let note, let to = await model.rename(note, to: newName) {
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
                Task { if let note, await model.delete(note) { dismiss() } }
            }
        } message: {
            Text("To the vault's trash on your PCs")
        }
        .quickLookPreview($preview)
        .pageSheet(editing || preview != nil) {
            editing = false // what was typed stays as a draft
            preview = nil
        }
    }

    @ViewBuilder private var content: some View {
        if let note {
            if model.slots[path]?.pending == true {
                Text("Saved on this iPhone. Waiting to sync.").font(.subheadline).foregroundStyle(.secondary)
            }
            if draft != nil {
                Section {
                    Label("Your last changes to this note aren’t saved yet.", systemImage: "exclamationmark.triangle")
                        .font(.subheadline).foregroundStyle(Palette.warn)
                    Button("Go on editing") { editing = true }
                }
            }
            if let list = Checklist(note.text) {
                ChecklistPage(list: list, busy: savingTicks, change: change, remove: {
                    Task { if await model.delete(note) { dismiss() } }
                }, picture: { t, alt, wiki in
                    AnyView(NotePictureView(path: picturePath(t, wiki: wiki), alt: alt))
                })
                .environment(\.openURL, OpenURLAction { url in open(url) })
            } else {
                ordinary(note)
            }
            backlinks(note)
        } else if let error {
            NoticeRow(error).panelRow()
            Button("Try again") { Task { await load() } }
        } else {
            WaitingRow("Getting the note…").panelRow()
        }
    }

    @ViewBuilder private func ordinary(_ note: VaultNote) -> some View {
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
                    AnyView(NotePictureView(path: picturePath(t, wiki: wiki), alt: alt))
                })
                    .environment(\.openURL, OpenURLAction { url in open(url) })
            }
        } footer: {
            if let ms = note.mtime {
                Text("Changed \(Date(timeIntervalSince1970: Double(ms) / 1000).formatted(.relative(presentation: .named)))")
            }
        }
    }

    @ViewBuilder private func backlinks(_ note: VaultNote) -> some View {
        let backlinks = note.backlinks ?? []
        if !backlinks.isEmpty {
            Section {
                ForEach(backlinks, id: \.path) { b in
                    NotesLink(route: .note(b.path)) {
                        HStack {
                            Text(b.title?.isEmpty == false ? b.title! : b.path)
                            Spacer(minLength: 8)
                            RowChevron()
                        }
                        .contentShape(.rect)
                    }
                }
            } header: {
                ListHeading("Linked from")
            }
        }
    }

    private func change(_ edit: Checklist.Edit) async -> Bool {
        guard let note, !savingTicks, let text = Checklist(note.text)?.applying(edit) else { return false }
        savingTicks = true
        defer { savingTicks = false }
        do {
            self.note = try await model.save(path, content: text, ifHash: note.hash ?? "", edit: edit)
            return true
        } catch {
            store.toast = model.text(error)
            return false
        }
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
    private func download() {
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

    private func load(refresh: Bool = false) async {
        draft = NoteDrafts.shared.draft(path)
        model.drafts = (try? NoteDrafts.shared.all()) ?? []
        guard !savingTicks else { return }
        do {
            let n = try await model.note(path, refresh: refresh)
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
                if p.lowercased().hasSuffix(".md") { router.push(.note(p), in: tab) } else { show(p) }
            } else {
                store.toast = "There's no note called “\(t)” yet"
            }
            return .handled
        case .tag(let t)?:
            router.push(.search("tag:" + t), in: tab)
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
