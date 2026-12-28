// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

struct SessionDraft: Codable, Equatable {
    let text: String
    // Only a new prompt can confirm this send. The user can ask the same question twice.
    var previous: Set<String>?

    func confirmed(by prompts: [SessionPrompt]) -> Bool {
        guard let previous else { return false }
        let sent = text.trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
        return prompts.contains { !previous.contains($0.id) && $0.text == sent }
    }
}

struct AgentDraftBook: Codable, Equatable {
    var forms = [String: FormDraft]()
    var sessions = [String: [String: SessionDraft]]()

    mutating func keepOpen(_ items: [AgentItem], now: Date) {
        guard !forms.isEmpty else { return }
        let open = Set(items.filter { $0.msg.isForm && $0.msg.canAnswer(now) }.map(\.id))
        forms = forms.filter { open.contains($0.key) }
    }

    mutating func keepSessions(_ ids: Set<String>, on pc: String) {
        guard let drafts = sessions[pc] else { return }
        let kept = drafts.filter { ids.contains($0.key) }
        sessions[pc] = kept.isEmpty ? nil : kept
    }
}
