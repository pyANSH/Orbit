// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The Search tab. Its field belongs to the tab view (RootView, AppRouter.query).
struct SearchTab: View {
    static let prompt = "Devices, actions and notes"

    @Environment(AppRouter.self) private var router

    var body: some View {
        @Bindable var router = router
        NavigationStack(path: $router.searchPath) {
            SearchView().notesPages()
        }
        .environment(\.notesTab, .search)
    }
}
