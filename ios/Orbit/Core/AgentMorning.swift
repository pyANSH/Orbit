// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

struct MorningLines: Codable, Hashable {
    struct Line: Codable, Hashable {
        let kind: String
        let id, session, agent, title: String?

        var label: String {
            let status: String
            switch kind {
            case "waiting": status = "Waits for you"
            case "failed": status = "Failed"
            case "missed": status = "Not answered in time"
            default: status = "Finished"
            }
            let text = (title ?? "").split(whereSeparator: \.isWhitespace).joined(separator: " ")
            return "\(status): \(text.isEmpty ? agent ?? "An agent" : String(text.prefix(120)))"
        }
    }

    let items: [Line]
    init(from decoder: Decoder) throws { items = try Lenient<Line>(from: decoder).items }
    func encode(to encoder: Encoder) throws { try items.encode(to: encoder) }
}

/// Only the sending PC can post or withdraw its own card. The dashboard's GET
/// also returns cards seen on other devices, so it cannot tell us what is new.
struct MorningCard: Codable, Equatable, Identifiable {
    let id: String
    let title: String
    let lines: [MorningLines.Line]
    let more: Int
    let expires: Date
}

struct MorningBook: Codable, Equatable {
    private(set) var cards = [String: MorningCard]()
    private var seen = [String: String]()

    mutating func receive(_ messages: [Msg], from pc: String, now: Date) {
        for m in messages where m.from == pc && m.body?.pc == pc && m.relayedBy == nil {
            if m.type == "agent_morning_end" {
                cards[pc] = nil
                continue
            }
            guard m.type == "agent_morning", seen[pc] != m.id, let b = m.body,
                  let title = b.title, !title.isEmpty, let lines = b.lines?.items, !lines.isEmpty else { continue }
            let day = now.addingTimeInterval(86400)
            let expires = min(IDs.parseDate(b.until) ?? day, day)
            guard expires > now else { continue }
            let shown = Array(lines.prefix(6))
            let more = max(shown.count, Int(b.total ?? 0)) - shown.count
            cards[pc] = MorningCard(id: m.id, title: title, lines: shown, more: more, expires: expires)
            seen[pc] = m.id
        }
    }

    mutating func remove(_ pc: String, id: String) {
        if cards[pc]?.id == id { cards[pc] = nil }
    }

    mutating func prune(paired: Set<String>, now: Date) {
        cards = cards.filter { paired.contains($0.key) && $0.value.expires > now }
        seen = seen.filter { paired.contains($0.key) }
    }
}

extension AgentClient {
    func morningSeen() async throws {
        let _: ActionResponse = try await send("POST", "/api/agent/morning/seen", body: [String: String]())
    }
}
