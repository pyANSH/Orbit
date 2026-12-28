// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

extension AgentClient {
    func agentSessions() async throws -> SessionList {
        try await send("GET", "/api/agent/sessions")
    }

    func agentSession(_ id: String) async throws -> SessionPage {
        try await send("GET", "/api/agent/sessions/\(Self.segment(id))")
    }

    func prompt(_ message: SessionMessage) async throws -> SessionPrompt {
        try await forPrompt.send("POST", "/api/agent/prompts", body: message, retry: false)
    }

    func stopPrompt(_ id: String) async throws {
        let _: ActionResponse = try await send("DELETE", "/api/agent/prompts/\(Self.segment(id))", retry: false)
    }
}

struct SessionMessage: Encodable {
    let session: String
    let text: String
    let resume: Bool

    static func problem(_ text: String) -> String? {
        let count = text.trimmingCharacters(in: .whitespacesAndNewlines).unicodeScalars.count
        if count == 0 { return "Write a message first." }
        return count > 8000 ? "\(count - 8000) characters too long." : nil
    }

    init?(page: SessionPage, text: String) {
        guard page.talk?.can == true, Self.problem(text) == nil else { return nil }
        session = page.session.id
        self.text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        resume = page.talk?.how == "resume"
    }
}

struct SessionList: Decodable {
    let sessions: [AgentSession]

    enum CodingKeys: CodingKey { case sessions, ended }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        var seen = Set<String>()
        let active = try c.list(AgentSession.self, .sessions)
        let ended = try c.list(AgentSession.self, .ended).map { s in
            var item = s
            item.state = "ended"
            return item
        }
        sessions = (active + ended).filter { !$0.id.isEmpty && seen.insert($0.id).inserted }
    }
}

struct SessionRow: Identifiable {
    let pc: PairedAgent
    let session: AgentSession
    var id: String { pc.id + "/" + session.id }

    static func groups(_ lists: [String: SessionList], paired: [PairedAgent]) -> [(state: AgentSession.State, rows: [SessionRow])] {
        let rows = paired.flatMap { pc in
            (lists[pc.id]?.sessions ?? []).map { SessionRow(pc: pc, session: $0) }
        }
        let byState = Dictionary(grouping: rows) { $0.session.status }
        return AgentSession.State.allCases.compactMap { state in
            guard let group = byState[state] else { return nil }
            return (state, group.sorted { $0.session.date > $1.session.date })
        }
    }
}

struct AgentSession: Decodable, Identifiable {
    enum State: String, CaseIterable {
        case needs = "Needs you", working = "Working", idle = "Ready", done = "Finished", ended = "Ended"
    }

    struct Step: Decodable {
        let kind: String
        let at, tool, text: String?
        var label: String { kind == "prompt" ? "You" : tool ?? "Tool" }
    }

    let id: String
    let agent, project, branch, detail, updated: String?
    var state: String?
    let steps: Lenient<Step>?

    var date: Date { IDs.parseDate(updated) ?? .distantPast }
    var title: String { [agent, project].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " in ") }
    var status: State {
        switch state {
        case "needs": return .needs
        case "working": return .working
        case "done": return .done
        case "ended": return .ended
        default: return .idle
        }
    }

    static func error(_ error: Error, pc: String, writing: Bool = false) -> String {
        let status = (error as? APIError)?.status
        if status == 404 && !error.localizedDescription.contains("any more") {
            return "Update Orbithread on \(pc) to use this feature."
        }
        if status == 403 {
            return writing ? permission(pc) : "On \(pc), open Orbithread Settings, then Permissions. Allow notifications for this iPhone."
        }
        if writing && status == nil {
            return "No confirmation from \(pc). Check your messages before you send again."
        }
        return error.localizedDescription
    }

    static func permission(_ pc: String) -> String {
        "Writing is off by default. On \(pc), open Orbithread Settings, then Permissions. Select this iPhone and set Write to AI agents to Ask or Allow."
    }
}

struct SessionPage: Decodable {
    struct Talk: Decodable {
        let can, ask: Bool?
        let how, text, code: String?

        func hint(pc: String) -> String? { code == "permission" ? AgentSession.permission(pc) : text }
    }

    let session: AgentSession
    let ended, content: Bool?
    let talk: Talk?
    let prompts: Lenient<SessionPrompt>?
    let items: Lenient<SessionContent>?

    struct FileChange: Identifiable {
        let id: String
        let edits: [SessionContent]
        var summary: String {
            let added = edits.reduce(0) { $0 + ($1.added ?? 0) }
            let removed = edits.reduce(0) { $0 + ($1.removed ?? 0) }
            let prefix = edits.contains { $0.created == true } ? "New file, " : ""
            return "\(prefix)+\(added) −\(removed)"
        }
    }

    var changes: [FileChange] {
        let diffs = (items?.items ?? []).filter { $0.kind == "diff" }
        let files = Dictionary(grouping: diffs) { $0.title ?? "A file" }
        var seen = Set<String>()
        return diffs.reversed().compactMap { item in
            let file = item.title ?? "A file"
            guard seen.insert(file).inserted else { return nil }
            return FileChange(id: file, edits: files[file] ?? [])
        }
    }

    var output: [SessionContent] {
        (items?.items ?? []).filter { $0.kind == "output" || $0.kind == "reply" }.reversed()
    }
}

struct SessionPrompt: Decodable, Identifiable {
    let id: String
    let text, by, state, how, reason, created: String?
    let running: Bool?

    var label: String {
        switch state {
        case "waiting": return "Waiting"
        case "sent": return how == "resume" ? "Starting" : "Handed over, not confirmed yet"
        case "delivered": return running == true ? "Delivered and running" : "Delivered"
        case "failed": return "Failed"
        case "cancelled": return "Taken back"
        default: return state?.capitalized ?? "Message"
        }
    }
    var stopLabel: String? { state == "waiting" ? "Take back" : running == true ? "Stop" : nil }
}

struct SessionContent: Decodable, Identifiable {
    let id, kind: String
    let at, tool, title, text, hidden: String?
    let created, failed: Bool?
    let added, removed, cut: Int?

    var heading: String { kind == "reply" ? "Reply" : title ?? tool ?? "Output" }
    var body: String {
        if let hidden, !hidden.isEmpty {
            return hidden == "image" ? "A picture. Not shown here." : "The PC hid this because it may contain a secret."
        }
        return text ?? ""
    }

    struct Block {
        enum Style { case plain, hunk, added, removed }
        let style: Style
        var text: String

        // The next block starts on a new row already.
        var display: String { text.last == "\n" ? String(text.dropLast()) : text }
    }

    // Keep each layout bounded even for a command with no line breaks.
    // Determine the style before splitting so long lines keep their tint.
    var blocks: [Block] {
        var remaining = body[...]
        var result = [Block]()
        while !remaining.isEmpty {
            let end = remaining.firstIndex(of: "\n").map { remaining.index(after: $0) } ?? remaining.endIndex
            var line = remaining[..<end]
            remaining = remaining[end...]
            let style: Block.Style
            if kind != "diff" { style = .plain }
            else if line.hasPrefix("+") { style = .added }
            else if line.hasPrefix("-") { style = .removed }
            else if line.hasPrefix("@@") { style = .hunk }
            else { style = .plain }

            if let last = result.indices.last, result[last].style == style, result[last].text.count + line.count <= 1024 {
                result[last].text.append(contentsOf: line)
                continue
            }
            while !line.isEmpty {
                let part = line.prefix(1024)
                result.append(Block(style: style, text: String(part)))
                line = line[part.endIndex...]
            }
        }
        return result
    }
}

extension LiveEvent {
    func changesSession(_ id: String?) -> Bool {
        switch kind {
        case .hello, .agentsessions: return true
        case .agenttalk:
            guard let id else { return true }
            return (try? JSONDecoder().decode([String: String].self, from: data))?["session"] == id
        default: return false
        }
    }
}

struct AgentOpen: Codable, Hashable {
    let kind: String?
    var supported: Bool { kind == "t3code" }
}

struct AgentOpened: Decodable {
    let ok: Bool
    let text: String?
    let locked: Bool?

    func description(pc: String) -> String {
        if let text, !text.isEmpty { return text }
        if !ok { return "Could not open the session on \(pc)." }
        return locked == true ? "Opens on \(pc) after you sign in." : "Opened on \(pc)."
    }
}

extension AgentClient {
    func openAgentMessage(_ id: String) async throws -> AgentOpened {
        try await send("POST", "/api/agent/messages/\(Self.segment(id))/open", body: [String: String]())
    }
}
