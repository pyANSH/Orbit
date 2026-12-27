// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The Inbox tab.
struct InboxTab: View {
    @Environment(AppRouter.self) private var router

    /// Unread items and open questions; `files`: the rows of files that wait for the user.
    static func unread(_ store: Store, files: Int) -> Int {
        InboxList(received: store.inbox.received, files: [], agents: store.inboxAgents, now: Date()).unread + files
    }

    var body: some View {
        @Bindable var router = router
        NavigationStack(path: $router.inboxPath) {
            InboxView()
                .navigationDestination(for: AppRouter.AgentMessageRoute.self) { AgentMessagePage(id: $0.id) }
        }
    }
}

extension Store {
    /// The agents' messages the Inbox shows: none while the feature is off.
    var inboxAgents: [AgentItem] { Features.isOn("agents") ? agentItems : [] }
}
