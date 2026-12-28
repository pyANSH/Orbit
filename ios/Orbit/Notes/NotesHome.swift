// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The Notes tab's first page: write a thought down, then the notes and meetings changed last, then all of them.
struct NotesHome: View {
    @EnvironmentObject private var store: Store
    @Environment(NotesModel.self) private var model
    @State private var importing = false
    @State private var naming = false

    var body: some View {
        @Bindable var model = model
        let q = model.query.trimmingCharacters(in: .whitespaces)
        List {
            if q.isEmpty { page } else { results(q) }
        }
        .panelList()
        .scrollDismissesKeyboard(.interactively)
        .navigationTitle("Notes")
        .searchable(text: $model.query, prompt: "Search notes and files")
        .refreshable { await model.load() }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) { NoteUploads(busy: $importing) }
            if store.agents.count > 1 {
                ToolbarItem(placement: .topBarTrailing) {
                    Menu("Notes from", systemImage: "desktopcomputer") {
                        Picker("Notes from", selection: Binding(get: { model.pcId ?? "" }, set: { model.choose($0) })) {
                            ForEach(store.agents) { a in Text(a.name).tag(a.id) }
                        }
                    }
                }
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button("New note", systemImage: "square.and.pencil") { naming = true }
            }
        }
        .newNote(in: "", isPresented: $naming)
        .task(id: model.query) { await model.search() }
        .task { await model.load() }
    }

    @ViewBuilder private var page: some View {
        Section { QuickCapture() }
        NoteRecovery()
        if model.pending > 0 || model.error != nil {
            Section {
                if model.pending > 0 {
                    Text(model.pending == 1 ? "1 edit waiting to sync" : "\(model.pending) edits waiting to sync")
                        .padding(Metrics.margin).panelRow()
                }
                if let err = model.error { NoticeRow(err).panelRow() }
                Button { Task { await model.load() } } label: {
                    RowLabel(model.loading ? "Syncing…" : "Sync now", icon: "arrow.triangle.2.circlepath") {
                        if model.loading { ProgressView() }
                    }
                }
                .disabled(model.loading).panelRow()
            }
        }
        if !model.checklists.isEmpty {
            Section {
                ForEach(model.checklists) { item in
                    NotesLink(route: .note(item.path)) {
                        RowLabel(item.label, icon: "checklist", detail: item.checklist?.progress) { RowChevron() }
                    }.panelRow()
                }
            } header: { ListHeading("Checklists") }
        }
        Section {
            let recent = NotesList.recent(model.recent, meetings: model.meetings)
            if recent.isEmpty, model.error == nil || model.loading {
                if model.loading || !model.loaded {
                    WaitingRow("Getting your notes…").panelRow()
                } else {
                    Text("No notes yet").foregroundStyle(Palette.muted).padding(Metrics.margin).panelRow()
                }
            }
            ForEach(recent) { NotesEntryRow(entry: $0).panelRow() }
        } header: {
            ListHeading("Recent")
        }
        Section {
            NotesLink(route: .folder("")) {
                RowLabel("All notes and files", icon: "folder", detail: model.pc.map { "On \($0.name)" }) { RowChevron() }
            }
            .panelRow()
            NotesLink(route: .collections(.databases)) { RowLabel("Databases", icon: "tablecells") { RowChevron() } }.panelRow()
            NotesLink(route: .collections(.bases)) { RowLabel("Bases", icon: "rectangle.3.group") { RowChevron() } }.panelRow()
            if model.offersMeetings {
                NotesLink(route: .meetings) { RowLabel("All meetings", icon: "person.2") { RowChevron() } }.panelRow()
            }
        }
    }

    @ViewBuilder private func results(_ q: String) -> some View {
        Section {
            let found = NotesList.entries(model.hits, meetings: model.meetings)
            if let err = model.searchError {
                NoticeRow(err).panelRow()
            } else if found.isEmpty {
                if model.searching { WaitingRow("Searching…").panelRow() } else {
                    ContentUnavailableView.search(text: q).listRowBackground(Color.clear)
                }
            }
            ForEach(found) { NotesEntryRow(entry: $0).panelRow() }
        }
    }
}

/// Keep typing independent of the recent notes and meeting lists.
private struct QuickCapture: View {
    @Environment(NotesModel.self) private var model
    @State private var adding = false

    var body: some View {
        @Bindable var model = model
        VStack(alignment: .leading, spacing: 12) {
            TextField("Add to today's note", text: $model.thought, axis: .vertical)
                .lineLimit(1...6).frame(minHeight: 44)
            if !model.thought.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Button {
                    Task {
                        adding = true
                        await model.capture()
                        adding = false
                    }
                } label: {
                    Text("Add to today’s note").fontWeight(.medium)
                        .opacity(adding ? 0 : 1)
                        .overlay { if adding { ProgressView().tint(Tokens.accentText) } }
                }
                .buttonStyle(.primary)
                .disabled(adding)
            }
        }
        .padding(Metrics.margin)
        .panelRow()
    }
}

extension View {
    /// Asks for a name, creates the note in `folder` and opens it over this page.
    func newNote(in folder: String, isPresented: Binding<Bool>) -> some View {
        modifier(NewNote(folder: folder, isPresented: isPresented))
    }
}

private struct NewNote: ViewModifier {
    @Environment(NotesModel.self) private var model
    @Environment(AppRouter.self) private var router
    @Environment(\.notesTab) private var tab
    let folder: String
    @Binding var isPresented: Bool
    @State private var name = ""

    func body(content: Content) -> some View {
        content.alert("New note", isPresented: $isPresented) {
            TextField("Name", text: $name)
            Button("Create") {
                let typed = name
                name = ""
                Task { if let path = await model.create(typed, in: folder) { router.push(.note(path), in: tab) } }
            }
            Button("Cancel", role: .cancel) { name = "" }
        }
    }
}
