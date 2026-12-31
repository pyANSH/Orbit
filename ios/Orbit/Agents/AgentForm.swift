// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

@MainActor @Observable
final class AgentDrafts {
    private let file = URL.applicationSupportDirectory.appendingPathComponent("agent-drafts.json")
    private var book: AgentDraftBook {
        didSet {
            if book != oldValue { InboxFile.write(try? JSONEncoder().encode(book), to: file) }
        }
    }

    init() {
        book = (try? JSONDecoder().decode(AgentDraftBook.self, from: Data(contentsOf: file))) ?? AgentDraftBook()
    }

    subscript(id: String) -> FormDraft {
        get { book.forms[id] ?? FormDraft() }
        set { book.forms[id] = newValue }
    }

    subscript(pc: String, session: String) -> SessionDraft {
        get { book.sessions[pc]?[session] ?? SessionDraft(text: "") }
        set {
            if newValue.text.isEmpty { book.sessions[pc]?[session] = nil }
            else { book.sessions[pc, default: [:]][session] = newValue }
        }
    }

    func keepOpen(_ items: [AgentItem]) { book.keepOpen(items, now: Date()) }
    func keepSessions(_ ids: Set<String>, on pc: String) { book.keepSessions(ids, on: pc) }
}

struct AgentForm: View {
    @EnvironmentObject private var store: Store
    let item: AgentItem
    let questions: [AgentQuestion]
    let editable: Bool
    let send: ([String]) -> Void
    @State private var draft = FormDraft()

    var body: some View {
        let values = draft.values(for: questions)
        let left = questions.indices.filter { !questions[$0].accepts(values[$0]) }.count
        ForEach(questions.indices, id: \.self) { i in
            let q = questions[i]
            Panel {
                VStack(alignment: .leading, spacing: 12) {
                    Text(questions.count > 1 ? "\(i + 1). \(q.question)" : q.question)
                        .font(.headline).accessibilityAddTraits(.isHeader)
                    if let details = q.details { Text(AgentMessageView.markdown(details)).textSelection(.enabled) }
                    if editable {
                        ForEach(q.options ?? [], id: \.self) { option in
                            let selected = draft.picked[i] == option
                            Button { draft.pick(option, at: i) } label: {
                                HStack(alignment: .firstTextBaseline, spacing: 12) {
                                    Image(systemName: selected ? "checkmark.circle.fill" : "circle")
                                        .foregroundStyle(selected ? Palette.text : Palette.muted).accessibilityHidden(true)
                                    Text(option).multilineTextAlignment(.leading)
                                }
                                .padding(.horizontal, 12)
                                .padding(.vertical, 8)
                                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                                .background(selected ? Palette.raised : Color.clear, in: .rect(cornerRadius: Metrics.tileRadius))
                                .contentShape(.rect)
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(selected ? .isSelected : [])
                        }
                        if q.takesText {
                            TextField(q.options?.isEmpty == false ? "Or write your own answer" : "Your answer",
                                      text: Binding(get: { draft.typed[i] ?? "" }, set: { draft.write($0, at: i) }), axis: .vertical)
                                .lineLimit(1...6)
                                .padding(12)
                                .background(Palette.raised, in: .rect(cornerRadius: Metrics.tileRadius))
                                .accessibilityLabel("Answer to question \(i + 1)")
                            if values[i].utf8.count > 4096 { Text("Shorten this answer.").foregroundStyle(Palette.warn) }
                        }
                    } else if item.msg.state == "answered" {
                        let answer = (item.msg.answers ?? []).dropFirst(i).first ?? ""
                        Text(answer.isEmpty ? "Not answered" : answer)
                    }
                }
                .padding(Metrics.margin)
            }
        }
        .onAppear { if editable { draft = store.agentDrafts[item.id] } }
        .onChange(of: draft) { _, value in
            if editable && item.msg.canAnswer(Date()) { store.agentDrafts[item.id] = value }
        }
        if editable {
            if questions.count > 1 {
                ProgressView(value: Double(questions.count - left), total: Double(questions.count)) {
                    Text("\(questions.count - left) of \(questions.count) answered")
                        .font(.subheadline.monospacedDigit()).foregroundStyle(Palette.muted)
                }
                .padding(.vertical, 4)
            }
            AnswerButton(questions.count == 1 ? "Send answer" : "Send \(questions.count) answers", tone: .main) {
                send(values)
            }
            .disabled(left > 0)
        }
    }
}
