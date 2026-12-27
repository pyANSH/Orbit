// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The Search tab. The field is its own: on the tab view, iOS 27.4 also puts it under the title of the other tabs.
struct SearchTab: View {
    @Environment(AppRouter.self) private var router

    var body: some View {
        @Bindable var router = router
        NavigationStack(path: $router.searchPath) {
            SearchView().notesPages()
        }
        .searchable(text: $router.query, prompt: "Devices, actions and notes")
        .environment(\.notesTab, .search)
    }
}
