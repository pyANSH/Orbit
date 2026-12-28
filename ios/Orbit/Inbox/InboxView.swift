// SPDX-License-Identifier: GPL-3.0-or-later
import QuickLook
import SwiftUI

/// Everything that came to this iPhone from the PCs: text, links, alerts, files and agents' messages. Open questions
/// first, then the rest by day (Core/InboxList.swift).
struct InboxView: View {
    @EnvironmentObject private var store: Store
    @ObservedObject private var transfers = TransferCenter.shared
    @State private var filter = InboxFilter.everything
    @State private var preview: URL?
    @State private var deleting: AgentItem?
    @State private var askDeleteAll = false

    var body: some View {
        let list = InboxList(received: store.inbox.received, files: transfers.arriving, agents: store.inboxAgents, filter: filter, now: Date())
        let showAgents = Features.isOn("agents") && (filter == .everything || filter == .agents)
        List {
            if filter != .everything {
                Button { filter = .everything } label: {
                    HStack(spacing: 8) {
                        Text(filter.label)
                        Image(systemName: "xmark.circle.fill").foregroundStyle(Palette.muted)
                    }
                }
                .accessibilityLabel("Clear filter, \(filter.label)")
                .buttonStyle(PillButtonStyle())
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            }
            if showAgents { MorningSections() }
            ForEach(list.questions) { q in
                Section { QuestionCard(item: q).panelRow() }
            }
            if showAgents {
                Section {
                    NavigationLink { AgentSessionsView() } label: { RowLabel("Agent sessions", icon: "terminal") }.panelRow()
                }
            }
            gaps
            if list.isEmpty && !(showAgents && store.mornings.hasCards(store.agents)) { empty }
            ForEach(list.days) { day in
                Section {
                    ForEach(day.entries) { e in
                        InboxEntryRow(entry: e, preview: $preview, delete: { deleting = $0 }).panelRow()
                    }
                } header: {
                    ListHeading(day.label)
                }
            }
        }
        .panelList()
        .navigationTitle("Inbox")
        .toolbar { bar(list) }
        .refreshable { await store.refresh(force: true) }
        .task { await store.loadAgentMessages() }
        .quickLookPreview($preview)
        .pageSheet(preview != nil) { preview = nil }
        .confirmationDialog("Delete this message?", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }),
                            titleVisibility: .visible, presenting: deleting) { item in
            Button("Delete message", role: .destructive) { Task { await store.delete(item) } }
        } message: { _ in
            Text("This deletes the message on all your devices.")
        }
        .confirmationDialog("Delete all agents’ messages?", isPresented: $askDeleteAll, titleVisibility: .visible) {
            Button("Delete all", role: .destructive) { Task { await store.clearAgentMessages() } }
        } message: {
            Text("This deletes messages on all your devices. Unanswered questions stay in your inbox.")
        }
    }

    @ToolbarContentBuilder private func bar(_ list: InboxList) -> some ToolbarContent {
        ToolbarItem(placement: .topBarTrailing) {
            Menu {
                Picker("Show", selection: $filter) {
                    ForEach(filters) { Text($0.label).tag($0) }
                }
            } label: {
                Image(systemName: filter == .everything ? "line.3.horizontal.decrease" : "line.3.horizontal.decrease.circle.fill")
            }
            .accessibilityLabel("Filter")
            .accessibilityValue(filter.label)
        }
        ToolbarItem(placement: .topBarTrailing) {
            Menu("More", systemImage: "ellipsis") {
                Button("Mark all as read", systemImage: "envelope.open") { store.markAllRead() }
                if Features.isOn("agents") {
                    Button("Delete all agents’ messages", systemImage: "trash", role: .destructive) { askDeleteAll = true }
                        .disabled(!store.agentItems.contains { !$0.msg.isOpen })
                }
            }
        }
    }

    private var filters: [InboxFilter] { InboxFilter.allCases.filter { $0 != .agents || Features.isOn("agents") } }

    /// The PCs whose agents' questions may be missing here.
    @ViewBuilder private var gaps: some View {
        if Features.isOn("agents"), filter == .everything || filter == .agents {
            let gaps = AgentGaps.list(store.agents, refused: store.agentsRefused, unreached: Set(store.unreached.keys))
            if !gaps.isEmpty {
                Section { ForEach(gaps) { NoticeRow($0.text).foregroundStyle(Palette.muted).panelRow() } }
            }
        }
    }

    private var empty: some View {
        Section {
            if !store.checked && store.refreshing {
                WaitingRow("Checking your PCs…").panelRow()
            } else if filter == .everything {
                ContentUnavailableView("Nothing here yet", systemImage: "tray",
                                       description: Text("What your PCs send to this iPhone stays here for 30 days."))
                    .listRowBackground(Color.clear)
            } else {
                ContentUnavailableView("No matching messages", systemImage: "tray").listRowBackground(Color.clear)
            }
        }
    }
}
