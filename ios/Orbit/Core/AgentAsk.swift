// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// How an AI agent's question reads on the iPhone, and what a failed answer means.
extension AgentMsg {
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
