// SPDX-License-Identifier: GPL-3.0-or-later
import QuickLook
import SwiftUI

/// The newest things one PC sent this iPhone, for that PC's page: the same rows as the Inbox, with a heading. Nothing
/// at all when there are none. It works on a page and inside a glass sheet (panelGround).
struct SentByPC: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    @ObservedObject private var transfers = TransferCenter.shared
    let pc: String
    var limit = 5
    @State private var preview: URL?
    @State private var deleting: AgentItem?

    var body: some View {
        let list = InboxList(received: store.inbox.received, files: transfers.arriving, agents: store.inboxAgents, pc: pc, now: Date())
        let all = list.questions.map(InboxEntry.agent) + list.entries
        if !all.isEmpty {
            VStack(alignment: .leading, spacing: Metrics.gap) {
                SectionHeading("From this PC") {
                    if all.count > limit { Button("Show in Inbox") { router.showInbox() }.font(.subheadline) }
                }
                Panel {
                    PanelRows(items: Array(all.prefix(limit))) { InboxEntryRow(entry: $0, preview: $preview, delete: { deleting = $0 }) }
                }
            }
            .quickLookPreview($preview)
            .pageSheet(preview != nil) { preview = nil }
            .confirmationDialog("Delete this message?", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }),
                                titleVisibility: .visible, presenting: deleting) { item in
                Button("Delete message", role: .destructive) { Task { await store.delete(item) } }
            } message: { _ in
                Text("It goes from all your devices.")
            }
        }
    }
}
