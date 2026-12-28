// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

@MainActor
final class FormDrafts {
    private let file = URL.applicationSupportDirectory.appendingPathComponent("agent-form-drafts.json")
    private lazy var values = (try? JSONDecoder().decode([String: FormDraft].self, from: Data(contentsOf: file))) ?? [:]

    subscript(id: String) -> FormDraft {
        get { values[id] ?? FormDraft() }
        set {
            values[id] = newValue
            save()
        }
    }

    func keepOpen(_ items: [AgentItem]) {
        guard !values.isEmpty else { return }
        let now = Date()
        let open = Set(items.filter { $0.msg.isForm && $0.msg.canAnswer(now) }.map(\.id))
        let kept = values.filter { open.contains($0.key) }
        if kept.count != values.count { values = kept; save() }
    }

    private func save() { InboxFile.write(try? JSONEncoder().encode(values), to: file) }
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
                    Text("\(i + 1). \(q.question)").font(.headline).accessibilityAddTraits(.isHeader)
                    if let details = q.details { Text(AgentMessageView.markdown(details)).textSelection(.enabled) }
                    if editable {
                        ForEach(q.options ?? [], id: \.self) { option in
                            let selected = draft.picked[i] == option
                            Button { draft.pick(option, at: i) } label: {
                                Label(option, systemImage: selected ? "checkmark.circle.fill" : "circle")
                                    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                                    .contentShape(.rect)
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(selected ? .isSelected : [])
                        }
                        if q.takesText {
                            TextField(q.options?.isEmpty == false ? "Or write your own answer" : "Your answer",
                                      text: Binding(get: { draft.typed[i] ?? "" }, set: { draft.write($0, at: i) }), axis: .vertical)
                                .lineLimit(1...6).textFieldStyle(.roundedBorder)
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
        .onAppear { if editable { draft = store.formDrafts[item.id] } }
        .onChange(of: draft) { _, value in
            if editable && item.msg.canAnswer(Date()) { store.formDrafts[item.id] = value }
        }
        if editable {
            AnswerButton(left > 0 ? "\(left) of \(questions.count) still to answer" :
                            (questions.count == 1 ? "Send answer" : "Send \(questions.count) answers"), tone: .main) {
                send(values)
            }
            .disabled(left > 0)
        }
    }
}
