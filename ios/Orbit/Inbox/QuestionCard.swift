// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// An open question in the Inbox. Its answers are right here when the title says it all (AgentMsg.answersInList); else
/// the card opens the question's page, where everything it asks for can be read first.
struct QuestionCard: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let item: AgentItem
    @State private var sending = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Button { router.showAgentMessage(item.id) } label: {
                VStack(alignment: .leading, spacing: 4) {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(item.msg.heading).font(.headline)
                        Spacer(minLength: 8)
                        if let t = IDs.parseDate(item.msg.created) {
                            Text(t, format: .dateTime.hour().minute()).font(.subheadline).foregroundStyle(Palette.muted).fixedSize()
                        }
                    }
                    if let text { Text(text).lineLimit(4).foregroundStyle(Palette.muted) }
                    Text(from).font(.subheadline).foregroundStyle(Palette.muted)
                }
                .multilineTextAlignment(.leading)
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityHint("Opens the question")
            if item.msg.answersInList(Date()) {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) { answers }
                    VStack(spacing: 8) { answers }
                }
                .disabled(sending)
            } else {
                AnswerButton(!item.msg.isForm && item.msg.takesText && (item.msg.options ?? []).isEmpty ? "Write an answer" : "Read and answer") {
                    router.showAgentMessage(item.id)
                }
            }
        }
        .padding(Metrics.margin)
    }

    private var answers: some View {
        ForEach(item.msg.options ?? [], id: \.self) { o in
            AnswerButton(o, tone: item.msg.tone(o)) { send(o) }
        }
    }

    private var text: String? {
        if item.msg.isForm { return item.msg.details ?? item.msg.questions?.first?.question }
        for s in [item.msg.summary, item.msg.body] { if let s, !s.isEmpty, s != item.msg.heading { return s } }
        return nil
    }

    private var from: String {
        [item.msg.agent, item.msg.device ?? item.agentName].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " on ")
    }

    private func send(_ answer: String) {
        Task {
            sending = true
            let failure = await store.answer(item, answer)
            sending = false
            // Not sent: Store says so, and the question is still here to try again.
            if let failure, failure.closed { store.toast = failure.text(pc: item.agentName) }
            if case .refused(let why)? = failure { store.toast = why }
        }
    }
}

/// One answer to an agent's question: the first way to allow stands out, a refusal is red (AgentMsg.tone).
struct AnswerButton: View {
    @Environment(\.panelGround) private var ground
    @Environment(\.isEnabled) private var enabled
    let label: String
    var tone = AgentMsg.OptionTone.plain
    let tap: () -> Void

    init(_ label: String, tone: AgentMsg.OptionTone = .plain, tap: @escaping () -> Void) {
        self.label = label
        self.tone = tone
        self.tap = tap
    }

    var body: some View {
        Button(action: tap) {
            Text(label)
                .fontWeight(.medium)
                .multilineTextAlignment(.center)
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
                .frame(maxWidth: .infinity, minHeight: 44)
                .foregroundStyle(!enabled ? Palette.muted : tone == .main ? Tokens.accentText : tone == .refuse ? Palette.danger : Palette.text)
                .background(enabled && tone == .main ? Tokens.accent : ground.tile, in: .rect(cornerRadius: 22))
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }
}
