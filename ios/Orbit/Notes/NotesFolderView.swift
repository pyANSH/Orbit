// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// One folder of the vault: its folders, notes and files.
struct NotesFolderView: View {
    @Environment(NotesModel.self) private var model
    let folder: String
    @State private var naming = false

    var body: some View {
        let items = Vault.children(model.entries, of: folder)
        List {
            Section {
                if let err = model.error { NoticeRow(err).panelRow() }
                if items.isEmpty {
                    if model.loading { WaitingRow("Reading the folder…").panelRow() } else if model.error == nil {
                        Text("Nothing here yet").foregroundStyle(Palette.muted).padding(Metrics.margin).panelRow()
                    }
                }
                ForEach(items) { row($0).panelRow() }
            }
        }
        .panelList()
        .navigationTitle(folder.isEmpty ? "All notes and files" : VaultEntry(path: folder).name)
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .task { await model.ensureLoaded() }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button("New note here", systemImage: "square.and.pencil") { naming = true }
            }
        }
        .newNote(in: folder, isPresented: $naming)
    }

    @ViewBuilder private func row(_ e: VaultEntry) -> some View {
        if e.isFolder {
            NotesLink(route: .folder(e.path)) { RowLabel(e.name, icon: "folder") { RowChevron() } }
        } else if e.isNote {
            NotesLink(route: .note(e.path)) { RowLabel(e.label, icon: "note.text") { RowChevron() } }
        } else {
            VaultFileRow(entry: e)
        }
    }
}
