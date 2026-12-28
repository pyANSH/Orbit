// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The page of the agent's message `id`. The message may go while the page is open, or before it opened (answered on
/// another device, deleted, its PC removed): the page then shows what it had, or says that it is gone.
struct AgentMessagePage: View {
    @EnvironmentObject private var store: Store
    let id: String
    /// The message as it was last seen.
    @State private var last: AgentItem?

    var body: some View {
        let live = store.agentItems.first { $0.id == id }
        Group {
            if let item = live ?? last {
                AgentMessageView(item: item, gone: live == nil)
            } else {
                ContentUnavailableView("This message is gone", systemImage: "tray",
                                       description: Text("It was deleted, or its PC isn’t paired with this iPhone any more."))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(Palette.page)
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: live, initial: true) { _, item in
            guard let item else { return }
            last = item
            store.markRead([item])
        }
    }
}

/// One message in full, and for an open question its answers: the agent's buttons, a text box when it takes free
/// text, and Dismiss. The answer goes to the PC that owns the question.
struct AgentMessageView: View {
    @EnvironmentObject private var store: Store
    @Environment(\.dismiss) private var dismiss
    let item: AgentItem
    /// Its PC doesn't have it any more.
    let gone: Bool
    @State private var text = ""
    @State private var sending = false
    @State private var failure: AnswerFailure?

    private var msg: AgentMsg { item.msg }

    var body: some View {
        // Once a question runs out its buttons go, also while the PC can't be asked.
        let deadline = msg.isOpen && !gone ? msg.expiresAt : nil
        TimelineView(.explicit([Date.distantPast, deadline].compactMap { $0 })) { _ in
            PanelPage {
                about
                if !gone { AgentMessageLinks(item: item) }
                if let c = msg.command, !c.isEmpty {
                    SectionHeading("Requested command")
                    Panel { Text(c).font(.callout.monospaced()).textSelection(.enabled).padding(Metrics.margin) }
                }
                if let details = msg.isForm ? msg.details : msg.body, !details.isEmpty {
                    SectionHeading("Details")
                    Panel { Text(Self.markdown(details)).textSelection(.enabled).padding(Metrics.margin) }
                }
                if let failure {
                    Panel { NoticeRow(failure.text(pc: item.agentName)) }
                } else if gone {
                    Panel { NoticeRow("\(item.agentName) doesn’t have this message any more.", icon: "tray") }
                }
                let editable = !gone && msg.canAnswer(Date())
                if msg.isForm, let questions = msg.questions {
                    AgentForm(item: item, questions: questions, editable: editable) { send("", form: $0) }
                        .disabled(sending)
                    if editable { deadlineText; dismissButton } else if msg.state != "answered" { outcome }
                } else if editable { answers } else { outcome }
            }
        }
        .scrollDismissesKeyboard(.interactively)
        .navigationTitle(msg.isQuestion ? "Question" : "Message")
    }

    private var about: some View {
        Panel {
            VStack(alignment: .leading, spacing: 8) {
                Text(msg.heading).font(.title3.weight(.semibold)).accessibilityAddTraits(.isHeader)
                VStack(alignment: .leading, spacing: 2) {
                    Text([msg.agent, msg.device ?? item.agentName].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " on "))
                    if !msg.place.isEmpty { Text(msg.place) }
                    if let d = IDs.parseDate(msg.created) { Text(d.formatted(date: .abbreviated, time: .shortened)) }
                }
                .font(.subheadline)
                .foregroundStyle(Palette.muted)
                if let s = msg.summary, !s.isEmpty { Text(s) }
                if let why = msg.callReason, !why.isEmpty { Text("Why it called: \(why)") }
            }
            .padding(Metrics.margin)
        }
    }

    @ViewBuilder private var answers: some View {
        SectionHeading("Your answer")
        Panel {
            VStack(alignment: .leading, spacing: 12) {
                if msg.review ?? false {
                    Label("The title leaves part of this out. Read the details before you answer.", systemImage: "eye")
                        .font(.subheadline).foregroundStyle(Palette.warn)
                }
                ForEach(msg.options ?? [], id: \.self) { o in AnswerButton(o, tone: msg.tone(o)) { send(o) } }
                if msg.takesText {
                    TextField((msg.options ?? []).isEmpty ? "Write your answer" : "Or write your own answer", text: $text, axis: .vertical)
                        .lineLimit(1...6)
                        .padding(12)
                        .background(Palette.raised, in: .rect(cornerRadius: Metrics.tileRadius))
                    // The one button that stands out, unless one of the agent's own does.
                    AnswerButton("Send answer", tone: (msg.options ?? []).contains { msg.tone($0) == .main } ? .plain : .main) { send(text) }
                        .disabled(text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
                deadlineText
            }
            .padding(Metrics.margin)
        }
        .disabled(sending)
        dismissButton
    }

    @ViewBuilder private var deadlineText: some View {
        if let e = msg.expiresAt {
            Label("Open until \(e.formatted(date: Calendar.current.isDateInToday(e) ? .omitted : .abbreviated, time: .shortened)).\(fallback)", systemImage: "clock")
                .font(.subheadline).foregroundStyle(Palette.muted)
        }
    }

    private var dismissButton: some View {
        Button(role: .destructive) {
            Task {
                sending = true
                failure = await store.dismiss(item)
                sending = false
                if failure == nil { dismiss() }
            }
        } label: {
            Text("Dismiss without answering")
                .foregroundStyle(Palette.danger)
                .frame(maxWidth: .infinity, minHeight: 44)
                .contentShape(.rect)
        }
        .disabled(sending)
    }

    @ViewBuilder private var outcome: some View {
        if msg.isQuestion, let a = msg.answer, !a.isEmpty {
            SectionHeading("The answer")
            Panel {
                VStack(alignment: .leading, spacing: 4) {
                    Text(a)
                    if let by = msg.answeredBy, !by.isEmpty { Text("By \(by)").font(.subheadline).foregroundStyle(Palette.muted) }
                }
                .padding(Metrics.margin)
            }
        } else if !gone, msg.isQuestion {
            Panel {
                Text(msg.state == "dismissed" ? "Dismissed without an answer." : "Expired without an answer.")
                    .foregroundStyle(Palette.muted)
                    .padding(Metrics.margin)
            }
        }
    }

    private var fallback: String {
        guard let f = msg.fallback, !f.isEmpty else { return "" }
        return " Without an answer: \(f)"
    }

    private func send(_ answer: String, form: [String]? = nil) {
        let a = answer.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !sending, form != nil || !a.isEmpty else { return }
        sending = true
        Task {
            failure = await store.answer(item, a, form: form)
            sending = false
            if failure == nil { dismiss() }
        }
    }

    /// Inline Markdown (bold, code, links), line breaks kept; shown as text, nothing in it ever runs.
    static func markdown(_ s: String) -> AttributedString {
        (try? AttributedString(markdown: s, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(s)
    }
}
