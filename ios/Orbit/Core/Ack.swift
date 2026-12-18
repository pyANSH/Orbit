// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// PROTOCOL 50: this iPhone confirms it really rang, or really put text on its clipboard, for the PC that sent the
/// `ring` or `clipboard`. Once per message, straight to that PC (never "*", never through another PC), only after the
/// sound started or the clipboard was written, and dropped after `ttl`: by then the person has answered on the PC.
/// Mirrors the agent's checks (agent internal/server/msg.go, case model.MsgAck), so an ack it would drop never goes.
enum Ack {
    static let ttl: TimeInterval = 30
    static let maxBody = 256
    static let maxId = 64

    /// A message id the agent accepts in an ack: not empty, at most 64 characters, no blanks.
    static func idOK(_ id: String) -> Bool {
        !id.isEmpty && id.count <= maxId && !id.contains(where: { $0 == " " || $0 == "\t" || $0 == "\r" || $0 == "\n" })
    }

    /// The ack for `m`, a `ring` or `clipboard` this iPhone acted on; nil when none may go: another type, not from a
    /// PC this iPhone is paired with, relayed by another PC, from this iPhone, or with an id the agent would refuse.
    static func make(answering m: Msg, phoneId: String, pairedPCs: Set<String>, now: Date) -> Msg? {
        guard m.type == "ring" || m.type == "clipboard" else { return nil }
        guard let from = m.from, !from.isEmpty, from != "*", from != phoneId, pairedPCs.contains(from) else { return nil }
        if let r = m.relayedBy, !r.isEmpty, r != from { return nil }
        guard idOK(m.id) else { return nil }
        let a = InboxState.outgoing(type: "ack", to: from, body: MsgBody(of: m.type, id: m.id), from: phoneId, now: now)
        guard let body = try? JSONEncoder().encode(a.body), body.count <= maxBody else { return nil }
        return a
    }

    /// Still worth sending at `now` for something that happened at `at`.
    static func fresh(_ at: Date, now: Date) -> Bool {
        now >= at && now.timeIntervalSince(at) <= ttl
    }

    /// Posts `ack` until it arrives, the PC answers (`answered` says so for an error with an HTTP status: the agent
    /// answers {"ok":true} even to an ack it drops, so nothing is retried then), or `ttl` after `at` has passed. Only
    /// "couldn't reach it" is tried again, after `gap` seconds. True when the PC took it.
    static func deliver(_ ack: Msg, at: Date, gap: TimeInterval = 3, post: (Msg) async throws -> Void,
                        answered: (Error) -> Bool, now: () -> Date, sleep: (TimeInterval) async -> Void) async -> Bool {
        guard ack.type == "ack", !ack.to.isEmpty, ack.to != "*" else { return false }
        while fresh(at, now: now()) {
            do {
                try await post(ack)
                return true
            } catch {
                if answered(error) { return false }
            }
            guard fresh(at, now: now().addingTimeInterval(gap)) else { return false }
            await sleep(gap)
        }
        return false
    }
}

/// The messages already answered, so each gets a single ack (a ring two PCs delivered, a second Copy).
struct AckLog {
    private var ids: [String] = []
    static let keep = 200

    mutating func first(_ type: String, _ id: String) -> Bool {
        let k = type + ":" + id
        if ids.contains(k) { return false }
        ids.append(k)
        if ids.count > Self.keep { ids.removeFirst(ids.count - Self.keep) }
        return true
    }
}
