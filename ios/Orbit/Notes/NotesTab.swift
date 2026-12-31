// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The Notes tab.
struct NotesTab: View {
    @Environment(AppRouter.self) private var router

    var body: some View {
        @Bindable var router = router
        NavigationStack(path: $router.notesPath) {
            NotesHome().notesPages()
        }
        .environment(\.notesTab, .notes)
    }
}

extension View {
    /// The pages AppRouter.NotesRoute names, for the stack this view is the first page of.
    func notesPages() -> some View {
        navigationDestination(for: AppRouter.NotesRoute.self) { route in
            switch route {
            case .folder(let path): NotesFolderView(folder: path)
            case .note(let path): NoteView(path: path)
            case .search(let query): NotesSearchView(query: query)
            case .collections(let kind): CollectionsPage(kind: kind)
            case .collection(let kind, let item): CollectionPage(kind: kind, item: item)
            case .meetings: MeetingsView()
            case .meeting(let id): MeetingPage(id: id)
            }
        }
    }
}
