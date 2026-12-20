// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// AI agents' messages from every paired PC (docs/NOTES.md 6): questions to answer, alerts, reports. Needs the
/// "notify" permission for this iPhone on the PC, like on Android; a PC that denies it simply lists nothing here.
/// The iPhone reads them while it is open; it can't be woken for a new one (iPhone push isn't built yet).
struct AgentInboxView: View {
    @EnvironmentObject var store: Store
    @State private var askDelete = false

    var body: some View {
        List {
            let open = store.agentItems.filter { $0.msg.isOpen }
            let rest = store.agentItems.filter { !$0.msg.isOpen }
            if !open.isEmpty {
                Section("Waiting for you") {
                    ForEach(open) { row($0) }
                }
            }
            Section {
                if rest.isEmpty { Text("Nothing yet").foregroundStyle(.secondary) }
                ForEach(rest.prefix(100)) { row($0) }
            } header: {
                Text(open.isEmpty ? "Messages" : "Earlier")
            } footer: {
                if !rest.isEmpty { Text("Messages delete themselves after 30 days.") }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("AI agents")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button("Delete all") { askDelete = true }
                    .disabled(!store.agentItems.contains { !$0.msg.isOpen })
            }
        }
        .confirmationDialog("Delete all messages?", isPresented: $askDelete, titleVisibility: .visible) {
            Button("Delete all", role: .destructive) { Task { await store.clearAgentMessages() } }
        } message: {
            Text("They go from all your devices. Questions still waiting for you stay.")
        }
        .refreshable { await store.loadAgentMessages() }
        .task { await store.loadAgentMessages() }
    }

    private func row(_ item: AgentItem) -> some View {
        NavigationLink {
            AgentMessageView(item: item)
        } label: {
            VStack(alignment: .leading, spacing: 3) {
                Text(item.msg.title ?? "Message").font(.subheadline.weight(.semibold)).lineLimit(2)
                Text(meta(item)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
        }
    }

    private func meta(_ item: AgentItem) -> String {
        var parts = [item.msg.agent ?? "", item.msg.device ?? item.agentName]
        switch item.msg.state {
        case "answered": parts.append("Answered: \(item.msg.answer ?? "")")
        case "dismissed": parts.append("Dismissed")
        case "expired": parts.append("Expired")
        default: break
        }
        if let d = IDs.parseDate(item.msg.created) { parts.append(d.formatted(date: .abbreviated, time: .shortened)) }
        return parts.filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

/// One message in full, and for an open question its answers: the agent's buttons, a text box when it takes free
/// text, and Dismiss. The answer goes to the PC that owns the question.
struct AgentMessageView: View {
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    let item: AgentItem
    @State private var text = ""
    @State private var sending = false

    @MainActor private var msg: AgentMsg { store.agentItems.first { $0.id == item.id }?.msg ?? item.msg }

    var body: some View {
        Form {
            Section {
                Text(msg.title ?? "Message").font(.headline)
                Text([msg.agent, msg.device ?? item.agentName].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " on "))
                    .font(.caption).foregroundStyle(.secondary)
            }
            if let details = msg.body, !details.isEmpty {
                Section("Details") {
                    Text(Self.markdown(details)).font(.callout).textSelection(.enabled)
                }
            }
            if msg.isOpen {
                Section("Your answer") {
                    ForEach(msg.options ?? [], id: \.self) { o in
                        Button(o) { send(o) }.disabled(sending)
                    }
                    if msg.takesText {
                        TextField((msg.options ?? []).isEmpty ? "Your answer" : "Or write your own answer", text: $text, axis: .vertical)
                            .lineLimit(1...6)
                        Button("Send answer") { send(text) }
                            .disabled(sending || text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }
                Section {
                    Button("Dismiss without answering", role: .destructive) {
                        Task {
                            sending = true
                            await store.dismiss(item)
                            sending = false
                            dismiss()
                        }
                    }
                    .disabled(sending)
                }
            } else if msg.isQuestion, let a = msg.answer, !a.isEmpty {
                Section("The answer") {
                    Text(a)
                    if let by = msg.answeredBy, !by.isEmpty { Text("By \(by)").font(.caption).foregroundStyle(.secondary) }
                }
            }
        }
        .navigationTitle(msg.isQuestion ? "Question" : "Message")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func send(_ answer: String) {
        let a = answer.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !a.isEmpty else { return }
        Task {
            sending = true
            let ok = await store.answer(item, a)
            sending = false
            if ok { dismiss() }
        }
    }

    /// Inline Markdown (bold, code, links), line breaks kept; shown as text, nothing in it ever runs.
    static func markdown(_ s: String) -> AttributedString {
        (try? AttributedString(markdown: s, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(s)
    }
}
