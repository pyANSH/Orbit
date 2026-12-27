// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Search results for a query set from a note (a tag).
struct NotesSearchView: View {
    @Environment(NotesModel.self) private var model
    let query: String
    @State private var hits: [VaultHit]?
    @State private var error: String?

    var body: some View {
        List {
            Section {
                let found = NotesList.entries(hits ?? [], meetings: model.meetings)
                if let error { NoticeRow(error).panelRow() } else if hits == nil { WaitingRow("Searching…").panelRow() } else if found.isEmpty {
                    ContentUnavailableView.search(text: query).listRowBackground(Color.clear)
                }
                ForEach(found) { NotesEntryRow(entry: $0).panelRow() }
            }
        }
        .panelList()
        .navigationTitle(query)
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
    }

    private func load() async {
        do {
            hits = try await model.client().vaultSearch(query)
            error = nil
        } catch {
            if !Task.isCancelled { self.error = model.text(error) }
        }
    }
}
