// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The Inbox tab.
struct InboxTab: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router

    static func unread(_ store: Store) -> Int { store.agentItems.filter { $0.msg.read == false }.count }

    var body: some View {
        @Bindable var router = router
        NavigationStack(path: $router.inboxPath) {
            AgentInboxView()
                .safeAreaInset(edge: .bottom, spacing: 0) { IncomingFilesBar() }
                .navigationDestination(for: AppRouter.AgentMessageRoute.self) { r in
                    if let item = store.agentItems.first(where: { $0.id == r.id }) { AgentMessageView(item: item) }
                }
        }
    }
}
