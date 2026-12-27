// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// An AI agent's message with the paired PC that owns it (ids are only unique per PC).
struct AgentItem: Identifiable, Hashable, Codable {
    var msg: AgentMsg
    var agentId: String
    var agentName: String
    var id: String { agentId + "/" + msg.id }
}

/// How an AI agent's question reads on the iPhone, and what a failed answer means.
extension AgentMsg {
    /// The title, else the text's first line, else what kind of message it is.
    var heading: String {
        if let t = title?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty { return t }
        if let b = body?.split(separator: "\n").first(where: { !$0.allSatisfy(\.isWhitespace) }) { return String(b) }
        switch kind {
        case "question": return "Question"
        case "report": return "Report"
        default: return "Message"
        }
    }

    /// A message the PC hasn't marked as read (older PCs say nothing: read).
    var isUnread: Bool { read == false }

    /// Its answers may stand in a list. Not when the title leaves something out (`review`) or it asks to run a command:
    /// those are read on the message's own page before anything can be tapped.
    func answersInList(_ now: Date) -> Bool {
        canAnswer(now) && !(review ?? false) && (command ?? "").isEmpty && !(options ?? []).isEmpty
    }

    /// How a question ended; nil while it can be answered, and for a message that asks nothing.
    func outcome(_ now: Date) -> String? {
        guard isQuestion, !canAnswer(now) else { return nil }
        switch state {
        case "answered": return (answer ?? "").isEmpty ? "Answered" : "Answered: \(answer!)"
        case "dismissed": return "Dismissed"
        default: return "Expired"
        }
    }

    /// A permission request (Allow / Deny), not an ordinary question.
    var asksPermission: Bool { !(tool ?? "").isEmpty }

    var expiresAt: Date? { IDs.parseDate(expires) }

    /// Open and not run out: the PC marks a question expired on its own time, this iPhone may read that later.
    func canAnswer(_ now: Date) -> Bool { isOpen && (expiresAt.map { $0 > now } ?? true) }

    /// "api · feat/billing · T3 Code", "" when there is no context.
    var place: String { [project, branch, app].compactMap { $0?.isEmpty == false ? $0 : nil }.joined(separator: " · ") }

    enum OptionTone: Equatable { case main, plain, refuse }

    /// Deny is red wherever it stands; the first way to allow is the main button; an ordinary question's answers
    /// are all alike, because Orbithread doesn't know which one is safe.
    func tone(_ option: String) -> OptionTone {
        guard asksPermission else { return .plain }
        if option == "Deny" { return .refuse }
        return option == options?.first(where: { $0.hasPrefix("Allow") }) ? .main : .plain
    }
}

/// What an answer that didn't go through means.
enum AnswerFailure: Equatable {
    /// Answered, dismissed or expired already: read the question again.
    case over
    /// The PC doesn't have it any more.
    case gone
    /// The PC refuses this iPhone.
    case refused(String)
    /// It didn't get there: it can be tried again.
    case notSent(String)

    static func of(_ error: Error, pc: String) -> AnswerFailure {
        switch (error as? APIError)?.status {
        case 409?: return .over
        case 404?: return .gone
        case 403?: return .refused(error.localizedDescription)
        default: return .notSent(error.localizedDescription)
        }
    }

    func text(pc: String) -> String {
        switch self {
        case .over: return "That question is closed already. Your answer wasn’t used."
        case .gone: return "\(pc) doesn’t have that question any more."
        case .refused(let s): return s
        case .notSent(let s): return "Not sent. \(s)"
        }
    }

    /// The question can't take an answer from here any more.
    var closed: Bool { self == .over || self == .gone }
}

/// The paired PCs whose agents' messages may be missing on this iPhone, and why, so an empty list never hides a question.
enum AgentGaps {
    struct Gap: Identifiable, Equatable {
        /// The PC's.
        var id: String
        var text: String
    }

    static func list(_ pcs: [PairedAgent], refused: [String: String], unreached: Set<String>) -> [Gap] {
        pcs.compactMap { a in
            if let why = refused[a.id] { return Gap(id: a.id, text: "\(a.name) doesn’t show its agents’ messages to this iPhone: \(why)") }
            if unreached.contains(a.id) {
                return Gap(id: a.id, text: "\(a.name) can’t be reached. New questions from its agents don’t show here until it answers.")
            }
            return nil
        }
    }
}
