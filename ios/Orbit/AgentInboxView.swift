// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// AI agents' messages from every paired PC (docs/NOTES.md 6): questions to answer, alerts, reports. Needs the
/// "notify" permission for this iPhone on the PC, like on Android; a PC that denies it, or doesn't answer, is named
/// here, so an empty list never hides a question. While Orbithread is closed, new ones come only with
/// Notifications while closed (Push/PushSettingsView.swift).
struct AgentInboxView: View {
    @EnvironmentObject var store: Store
    @State private var askDelete = false

    var body: some View {
        List {
            let open = store.agentItems.filter { $0.msg.isOpen }
            let rest = store.agentItems.filter { !$0.msg.isOpen }
            let silent = notes
            if !silent.isEmpty {
                Section {
                    ForEach(silent, id: \.self) { n in
                        Label(n, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.orange)
                    }
                }
            }
            if !open.isEmpty {
                Section("Waiting for you") {
                    ForEach(open) { row($0) }
                }
            }
            Section {
                if rest.isEmpty {
                    Text(!store.checked && store.refreshing ? "Checking your PCs…" : "No messages").foregroundStyle(.secondary)
                }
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

    /// The PCs whose questions may be missing here, and why.
    @MainActor private var notes: [String] {
        store.agents.compactMap { a in
            if let why = store.agentsRefused[a.id] { return "\(a.name) doesn’t show its agents’ messages to this iPhone: \(why)" }
            if store.unreached[a.id] != nil { return "\(a.name) can’t be reached. New questions from its agents don’t show here until it answers." }
            return nil
        }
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
        case "open" where item.msg.isQuestion && !item.msg.canAnswer(Date()): parts.append("Expired")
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
    @State private var failure: AnswerFailure?

    @MainActor private var live: AgentMsg? { store.agentItems.first { $0.id == item.id }?.msg }
    @MainActor private var msg: AgentMsg { live ?? item.msg }

    var body: some View {
        // Once a question runs out its buttons go, also while the PC can't be asked.
        TimelineView(.periodic(from: .now, by: 5)) { t in form(now: t.date) }
            .navigationTitle(msg.isQuestion ? "Question" : "Message")
            .navigationBarTitleDisplayMode(.inline)
    }

    private func form(now: Date) -> some View {
        Form {
            Section {
                Text(msg.title ?? "Message").font(.headline)
                Text([msg.agent, msg.device ?? item.agentName].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " on "))
                    .font(.caption).foregroundStyle(.secondary)
                if !msg.place.isEmpty { Text(msg.place).font(.caption).foregroundStyle(.secondary) }
                if let s = msg.summary, !s.isEmpty { Text(s).font(.callout) }
                if let why = msg.callReason, !why.isEmpty { Text("Why it called: \(why)").font(.callout) }
            }
            if let c = msg.command, !c.isEmpty {
                Section("It wants to run") {
                    Text(c).font(.callout.monospaced()).textSelection(.enabled)
                }
            }
            if let details = msg.body, !details.isEmpty {
                Section("Details") {
                    Text(Self.markdown(details)).font(.callout).textSelection(.enabled)
                }
            }
            if let failure {
                Section {
                    Label(failure.text(pc: item.agentName), systemImage: "exclamationmark.triangle")
                        .font(.footnote).foregroundStyle(.orange)
                }
            } else if live == nil {
                Section {
                    Text("\(item.agentName) doesn’t have this message any more.").font(.footnote).foregroundStyle(.secondary)
                }
            }
            if live != nil, msg.canAnswer(now) {
                Section {
                    if msg.review ?? false {
                        Label("The title leaves part of this out. Read the details before you answer.", systemImage: "eye")
                            .font(.footnote).foregroundStyle(.orange)
                    }
                    ForEach(msg.options ?? [], id: \.self) { option($0) }
                    if msg.takesText {
                        TextField((msg.options ?? []).isEmpty ? "Your answer" : "Or write your own answer", text: $text, axis: .vertical)
                            .lineLimit(1...6)
                        Button("Send answer") { send(text) }
                            .disabled(sending || text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                } header: {
                    Text("Your answer")
                } footer: {
                    if let e = msg.expiresAt {
                        Text("Open until \(e.formatted(date: Calendar.current.isDateInToday(e) ? .omitted : .abbreviated, time: .shortened)).\(fallback)")
                    }
                }
                Section {
                    Button("Dismiss without answering", role: .destructive) {
                        Task {
                            sending = true
                            failure = await store.dismiss(item)
                            sending = false
                            if failure == nil { dismiss() }
                        }
                    }
                    .disabled(sending)
                }
            } else if msg.isQuestion, let a = msg.answer, !a.isEmpty {
                Section("The answer") {
                    Text(a)
                    if let by = msg.answeredBy, !by.isEmpty { Text("By \(by)").font(.caption).foregroundStyle(.secondary) }
                }
            } else if live != nil, msg.isQuestion {
                Section {
                    Text(msg.state == "dismissed" ? "Dismissed without an answer." : "Expired without an answer.")
                        .foregroundStyle(.secondary)
                }
            }
        }
    }

    /// Allow is the filled button and Deny is red (AgentMsg.tone); an ordinary question's answers all look alike.
    @ViewBuilder private func option(_ o: String) -> some View {
        switch msg.tone(o) {
        case .main:
            Button { send(o) } label: { Text(o).frame(maxWidth: .infinity) }
                .buttonStyle(.borderedProminent)
                .disabled(sending)
        case .refuse: Button(o, role: .destructive) { send(o) }.disabled(sending)
        case .plain: Button(o) { send(o) }.disabled(sending)
        }
    }

    @MainActor private var fallback: String {
        guard let f = msg.fallback, !f.isEmpty else { return "" }
        return " Without an answer: \(f)"
    }

    private func send(_ answer: String) {
        let a = answer.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !a.isEmpty else { return }
        Task {
            sending = true
            failure = await store.answer(item, a)
            sending = false
            if failure == nil { dismiss() }
        }
    }

    /// Inline Markdown (bold, code, links), line breaks kept; shown as text, nothing in it ever runs.
    static func markdown(_ s: String) -> AttributedString {
        (try? AttributedString(markdown: s, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(s)
    }
}
