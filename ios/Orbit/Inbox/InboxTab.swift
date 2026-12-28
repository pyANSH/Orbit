// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The Inbox tab.
struct InboxTab: View {
    @Environment(AppRouter.self) private var router

    /// Unread items and open questions; `files`: the rows of files that wait for the user.
    static func unread(_ store: Store, files: Int) -> Int {
        // The tab bar needs a count, not the Inbox page's sorted groups and formatted day labels.
        let now = Date()
        let received = store.inbox.received.count { !$0.read }
        let agents = store.inboxAgents.count { $0.msg.isUnread || $0.msg.canAnswer(now) }
        return received + agents + files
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
