// SPDX-License-Identifier: GPL-3.0-or-later
import QuickLook
import SwiftUI

/// The page of the meeting `id` (its folder's path in the vault), once the vault was read.
struct MeetingPage: View {
    @Environment(NotesModel.self) private var model
    let id: String
    /// The meeting as it was last listed: a refresh that fails or no longer lists it leaves the page as it was.
    @State private var last: Meetings.Meeting?

    var body: some View {
        let live = model.meetings.first { $0.id == id }
        Group {
            if let m = live ?? last {
                MeetingView(meeting: m)
            } else {
                List {
                    if model.loading || (!model.loaded && model.error == nil) {
                        WaitingRow("Getting the meeting…").panelRow()
                    } else if let err = model.error {
                        NoticeRow(err).panelRow()
                    } else {
                        ContentUnavailableView("This meeting is gone", systemImage: "person.2",
                                               description: Text("It was deleted or renamed on your PCs."))
                            .listRowBackground(Color.clear)
                    }
                }
                .panelList()
                .refreshable { await model.load() }
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .task { await model.ensureLoaded() }
        .onChange(of: live, initial: true) { _, m in if let m { last = m } }
    }
}

/// One meeting: title, when, who; Notes, Transcript and Pictures; "Open in Notes" opens the note to edit it there.
struct MeetingView: View {
    @EnvironmentObject private var store: Store
    @Environment(NotesModel.self) private var model
    @Environment(AppRouter.self) private var router
    @Environment(\.notesTab) private var notesTab
    let meeting: Meetings.Meeting

    enum Tab: Hashable { case notes, transcript, pictures }

    @State private var tab: Tab?
    @State private var note: VaultNote?
    @State private var blocks = [MdBlock]()
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var error: String?
    @State private var preview: URL?

    private var tabs: [Tab] {
        var out: [Tab] = [.notes]
        if meeting.transcript != nil { out.append(.transcript) }
        if !meeting.pictures.isEmpty { out.append(.pictures) }
        return out
    }
    private var shown: Tab {
        if let tab, tabs.contains(tab) { return tab }
        return meeting.notes == nil && meeting.transcript != nil ? .transcript : .notes
    }
    private var path: String? {
        switch shown {
        case .notes: return meeting.notes
        case .transcript: return meeting.transcript
        case .pictures: return nil
        }
    }

    var body: some View {
        List {
            Group { content }.listRowBackground(Palette.surface)
        }
        .panelList()
        .navigationTitle("Meeting")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task(id: path) { await load() }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if let p = path ?? meeting.notes ?? meeting.transcript {
                    Button("Open in Notes", systemImage: "note.text") { router.push(.note(p), in: notesTab) }
                }
            }
        }
        .quickLookPreview($preview)
        .pageSheet(preview != nil) { preview = nil }
    }

    @ViewBuilder private var content: some View {
        Section {
            VStack(alignment: .leading, spacing: 4) {
                Text(meeting.title).font(.title3.weight(.semibold))
                if let when { Text(when).font(.subheadline).foregroundStyle(Palette.muted) }
                if !meeting.with.isEmpty {
                    Text("With " + meeting.with.joined(separator: ", ")).font(.subheadline).foregroundStyle(Palette.muted)
                }
            }
            .padding(.vertical, 2)
            if tabs.count > 1 {
                let picker = Picker("Show", selection: Binding(get: { shown }, set: { tab = $0 })) {
                    ForEach(tabs, id: \.self) { t in Text(label(t)).tag(t) }
                }
                if typeSize >= .xxLarge { picker.pickerStyle(.menu) }
                else { picker.pickerStyle(.segmented) }
            }
        }
        switch shown {
        case .pictures:
            Section {
                ForEach(meeting.pictures, id: \.self) { p in NotePictureView(path: p, alt: "") }
            }
        default:
            Section {
                if path == nil {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(Meetings.stateText(meeting.state) ?? "No notes yet").font(.headline)
                        if meeting.state != .writing {
                            Text("Open Meetings on your PC to generate notes.")
                                .font(.subheadline).foregroundStyle(Palette.muted)
                        }
                    }
                } else if note?.path == path {
                    MarkdownView(blocks: blocks, image: { t, alt, wiki in
                        AnyView(NotePictureView(path: picturePath(t, wiki: wiki), alt: alt))
                    })
                    .environment(\.openURL, OpenURLAction { url in open(url) })
                } else if let error {
                    Label(error, systemImage: "exclamationmark.triangle").font(.subheadline).foregroundStyle(Palette.warn)
                } else {
                    WaitingRow(shown == .notes ? "Loading notes…" : "Loading transcript…").panelRow()
                }
            }
        }
    }

    private func label(_ t: Tab) -> String {
        switch t {
        case .notes: return "Notes"
        case .transcript: return "Transcript"
        case .pictures: return "Photos \(meeting.pictures.count)"
        }
    }

    /// "Today, 14:05", "Monday, 7 December, 09:30" (the year when it isn't this one).
    private var when: String? {
        guard let day = meeting.day else { return nil }
        let d = Meetings.dayLabel(day, today: Meetings.dayString(Date()))
        if let t = meeting.time, t != "00:00" { return d + ", " + t }
        return d
    }

    /// The note's text without a first "# Title" line that only repeats the title shown above.
    private func blocks(of n: VaultNote) -> [MdBlock] {
        let blocks = Markdown.parse(n.text)
        if shown == .notes, case .heading(1, let spans)? = blocks.first,
           spans.map(\.text).joined() == meeting.title { return Array(blocks.dropFirst()) }
        return blocks
    }

    private func load() async {
        error = nil
        guard let path else { return }
        do {
            let loaded = try await model.note(path)
            guard !Task.isCancelled, self.path == path else { return }
            if note?.text != loaded.text || note?.path != loaded.path {
                blocks = blocks(of: loaded)
            }
            note = loaded
        } catch {
            guard !Task.isCancelled, self.path == path else { return }
            if note?.path == path { store.toast = model.text(error) }
            else { self.error = model.text(error) }
        }
    }

    private func picturePath(_ target: String, wiki: Bool) -> String? {
        guard let path else { return nil }
        return Vault.picturePath(target, wiki: wiki, from: path, paths: model.entries.map(\.path), links: note?.links ?? [])
    }

    /// Links in the notes: the transcript turns to its tab; other notes open in Notes; pictures and files in Quick Look.
    private func open(_ url: URL) -> OpenURLAction.Result {
        guard let from = path else { return .discarded }
        switch MarkdownView.target(of: url) {
        case .note(let t)?:
            guard let p = Vault.linkPath(t, from: from, paths: model.entries.map(\.path), links: note?.links ?? []) else {
                store.toast = "That isn't in your notes yet"
                return .handled
            }
            if p == meeting.transcript { tab = .transcript } else if p.lowercased().hasSuffix(".md") { router.push(.note(p), in: notesTab) } else { show(p) }
            return .handled
        case .tag?:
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
}
