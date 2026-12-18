// SPDX-License-Identifier: GPL-3.0-or-later
import QuickLook
import SwiftUI

/// Meetings (MEET; docs/PROTOCOL.md 49.9): every meeting a PC recorded, newest first by day, searchable; a meeting's
/// notes, transcript and pictures with Notes' own reader. Read-only. It reads the vault the way Notes does on the
/// iPhone (from a paired PC: the tree, and the Meetings database's rows for date, with and summary), so it works
/// wherever Notes works. Starting, stopping, writing notes and reading again stay on the PC. Push it inside a
/// NavigationStack (it has none of its own).
struct MeetingsView: View {
    @EnvironmentObject var store: Store
    @StateObject private var model = NotesModel()
    @State private var all: [Meetings.Meeting] = []
    @State private var query = ""
    @State private var loaded = false
    @AppStorage(Meetings.seenKey) private var seen = 0

    var body: some View {
        let shown = Meetings.search(all, query)
        let q = query.trimmingCharacters(in: .whitespaces)
        List {
            if store.agents.isEmpty {
                Text("Pair a PC first: your meetings are notes on your PCs.").foregroundStyle(.secondary)
            } else {
                if let err = model.error {
                    Section {
                        Label(err, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.orange)
                    }
                }
                if all.isEmpty {
                    Section {
                        if !loaded || model.loading {
                            HStack { ProgressView(); Text("Getting your meetings…").foregroundStyle(.secondary) }
                        } else {
                            VStack(alignment: .leading, spacing: 4) {
                                Text("No meetings yet").font(.headline)
                                Text("Meetings recorded on your Windows PC or Mac show here with their notes.")
                                    .font(.subheadline).foregroundStyle(.secondary)
                            }
                            .padding(.vertical, 4)
                        }
                    }
                } else if shown.isEmpty {
                    Text("No meetings match “\(q)”").foregroundStyle(.secondary)
                }
                ForEach(Meetings.byDay(shown, today: Meetings.dayString(Date()))) { day in
                    Section(day.label) {
                        ForEach(day.meetings) { m in
                            NavigationLink { MeetingView(model: model, meeting: m) } label: { MeetingRow(meeting: m) }
                        }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("Meetings")
        .searchable(text: $query, prompt: "Search meetings and people")
        .refreshable { await load() }
        .task {
            model.attach(store)
            await load()
        }
    }

    private func load() async {
        await model.load()
        // The rows' properties in one request; without them the list still shows every meeting, from its names.
        var props: [String: Meetings.Props] = [:]
        if let rows = try? await model.client().vaultQuery(Meetings.folder) {
            for r in rows { props[r.path] = Meetings.props(r.props ?? [:]) }
        }
        all = Meetings.list(model.entries, props: props, now: Int64(Date().timeIntervalSince1970 * 1000))
        loaded = true
        // Home can't read the vault without asking a PC: it offers Meetings when one was seen here before.
        if model.error == nil { seen = all.count }
    }
}

/// One meeting in the list: its time, title, the summary's first line (or who it was with), and its state when it
/// has no notes.
struct MeetingRow: View {
    let meeting: Meetings.Meeting

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(meeting.time.flatMap { $0 == "00:00" ? nil : $0 } ?? "")
                .font(.subheadline.monospacedDigit()).foregroundStyle(.secondary)
                .frame(width: 48, alignment: .leading)
            VStack(alignment: .leading, spacing: 2) {
                Text(meeting.title).font(.subheadline.weight(.medium)).lineLimit(2)
                let first = Meetings.firstLine(meeting.summary)
                let sub = first.isEmpty ? (meeting.with.isEmpty ? "" : "With " + meeting.with.joined(separator: ", ")) : first
                if !sub.isEmpty { Text(sub).font(.caption).foregroundStyle(.secondary).lineLimit(2) }
                if let s = Meetings.stateText(meeting.state) {
                    Text(s).font(.caption).foregroundStyle(meeting.state == .writing ? Color.accentColor : Color.secondary)
                }
            }
        }
        .accessibilityElement(children: .combine)
    }
}

/// One meeting: title, when, who; Notes, Transcript and Pictures; "Open in Notes" opens the note to edit it there.
struct MeetingView: View {
    @EnvironmentObject var store: Store
    @ObservedObject var model: NotesModel
    let meeting: Meetings.Meeting

    enum Tab: Hashable { case notes, transcript, pictures }

    @State private var tab: Tab?
    @State private var note: VaultNote?
    @State private var error: String?
    @State private var linked: String?
    @State private var preview: URL?

    private var tabs: [Tab] {
        var out: [Tab] = [.notes]
        if meeting.transcript != nil { out.append(.transcript) }
        if !meeting.pictures.isEmpty { out.append(.pictures) }
        return out
    }
    private var shown: Tab { tab ?? (meeting.notes == nil && meeting.transcript != nil ? .transcript : .notes) }
    private var path: String? {
        switch shown {
        case .notes: return meeting.notes
        case .transcript: return meeting.transcript
        case .pictures: return nil
        }
    }

    var body: some View {
        List {
            Section {
                VStack(alignment: .leading, spacing: 4) {
                    Text(meeting.title).font(.title3.weight(.semibold))
                    let meta = [when, meeting.with.isEmpty ? nil : "With " + meeting.with.joined(separator: ", ")].compactMap { $0 }
                    if !meta.isEmpty { Text(meta.joined(separator: " · ")).font(.footnote).foregroundStyle(.secondary) }
                }
                .padding(.vertical, 2)
                if tabs.count > 1 {
                    Picker("Show", selection: Binding(get: { shown }, set: { tab = $0 })) {
                        ForEach(tabs, id: \.self) { t in Text(label(t)).tag(t) }
                    }
                    .pickerStyle(.segmented)
                }
            }
            switch shown {
            case .pictures:
                Section {
                    ForEach(meeting.pictures, id: \.self) { p in NotePictureView(model: model, path: p, alt: "") }
                }
            default:
                Section {
                    if path == nil {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(Meetings.stateText(meeting.state) ?? "No notes yet").font(.headline)
                            Text(meeting.state == .writing ? "Your PC is writing them. They show here once it has."
                                 : "Your PC writes them when a meeting ends. Write them from Meetings on your PC.")
                                .font(.subheadline).foregroundStyle(.secondary)
                        }
                    } else if let note {
                        MarkdownView(blocks: blocks(of: note), toggle: { _ in }, image: { t, alt, wiki in
                            AnyView(NotePictureView(model: model, path: picturePath(t, wiki: wiki), alt: alt))
                        })
                        .environment(\.openURL, OpenURLAction { url in open(url) })
                    } else if let error {
                        Label(error, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.orange)
                    } else {
                        HStack { ProgressView(); Text("Getting it…").foregroundStyle(.secondary) }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("Meeting")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task(id: path) { await load() }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if let p = meeting.notes ?? meeting.transcript {
                    Button { linked = p } label: { Image(systemName: "note.text") }
                        .accessibilityLabel("Open in Notes")
                }
            }
        }
        .navigationDestination(item: $linked) { p in NoteView(model: model, path: p) }
        .quickLookPreview($preview)
    }

    private func label(_ t: Tab) -> String {
        switch t {
        case .notes: return "Notes"
        case .transcript: return "Transcript"
        case .pictures: return "Pictures \(meeting.pictures.count)"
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
        if shown == .notes, case .heading(1, _)? = blocks.first { return Array(blocks.dropFirst()) }
        return blocks
    }

    private func load() async {
        note = nil
        error = nil
        guard let path else { return }
        do {
            note = try await model.note(path)
        } catch {
            self.error = model.text(error)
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
            if p == meeting.transcript { tab = .transcript } else if p.lowercased().hasSuffix(".md") { linked = p } else { show(p) }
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
