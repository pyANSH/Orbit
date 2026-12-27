// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The Notes tab.
struct NotesTab: View {
    @Environment(AppRouter.self) private var router

    var body: some View {
        @Bindable var router = router
        NavigationStack(path: $router.notesPath) {
            NotesView()
                .navigationDestination(for: AppRouter.NotesRoute.self) { _ in MeetingsView() }
        }
    }
}
