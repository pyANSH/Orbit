// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// An agent's call (docs/NOTES.md 6, PROTOCOL 44.7): a question that rings. With Orbithread open it is the call screen
// (AgentRingView); on a closed iPhone it comes as a sealed VoIP push and rings through CallKit (Push/AgentCallCenter).
// The rules are here so they are tested.

struct AgentCall: Equatable {
    var id: String
    var pc: String
    var pcName: String
    var agent: String
    var title: String
    /// Markdown; cut short when it came in a push.
    var body: String
    var reason: String
    var options: [String]
    var expires: Date?
    /// Which ring of this question it is.
    var ring: Int

    /// The same question on the same PC, whichever way it came.
    var key: String { pc + "/" + id }
    var caller: String { agent.isEmpty ? "Your AI agent" : agent }

    /// From a sealed push of kind `call`; nil for any other.
    init?(push m: PushMessage) {
        guard m.k == "call" else { return nil }
        self.init(id: m.id, pc: m.pc, pcName: m.pn ?? "", agent: m.a ?? "", title: m.t, body: m.f == true ? "" : m.b ?? "", reason: m.r ?? "",
                  options: m.answerOptions, expires: m.e.flatMap { $0 > 0 ? Date(timeIntervalSince1970: TimeInterval($0)) : nil }, ring: m.n ?? 1)
    }

    init(id: String, pc: String, pcName: String, agent: String, title: String, body: String = "", reason: String = "",
         options: [String] = [], expires: Date? = nil, ring: Int = 1) {
        self.id = id
        self.pc = pc
        self.pcName = pcName
        self.agent = agent
        self.title = title
        self.body = body
        self.reason = reason
        self.options = options
        self.expires = expires
        self.ring = ring
    }
}

enum AgentCalls {
    /// As on Android: a call rings this long, then it is missed and the question waits in the inbox.
    static let ringSeconds: TimeInterval = 30
    /// How often a ringing or answered call asks the PC whether the question is still open.
    static let checkEvery: TimeInterval = 3
    /// An answered call hangs up by itself after this long; the question stays on the screen.
    static let longestCall: TimeInterval = 180

    /// Whether an open question should ring on an iPhone that is open: a call is on and it rang just now. One found
    /// later (Orbithread opened minutes after it rang) waits in the inbox without a sound.
    static func shouldRing(_ m: AgentMsg, now: Date) -> Bool {
        guard m.canAnswer(now), m.urgent ?? false, let at = IDs.parseDate(m.rangAt) else { return false }
        return now.timeIntervalSince(at) < ringSeconds * 2
    }

    /// The rings already heard: each count of a question rings once.
    struct Rung: Equatable {
        private var last: [String: Int] = [:]

        /// True the first time this ring of the question is seen.
        mutating func take(_ key: String, ring: Int) -> Bool {
            guard ring > (last[key] ?? 0) else { return false }
            if last.count > 200 { last = [:] }
            last[key] = ring
            return true
        }
    }

    enum End: Equatable { case answered, over, missed }

    /// How a call ends once its PC says how the question stands; nil: it goes on. `msg` nil: the PC answered and
    /// doesn't have the question any more.
    static func end(_ msg: AgentMsg?, now: Date) -> End? {
        guard let msg else { return .over }
        if msg.state == "answered" { return .answered }
        return msg.canAnswer(now) ? nil : .over
    }

    /// What the call says out loud: who, the question, why, and the choices. Markdown marks are left out and long
    /// text is cut: the whole question is on the screen.
    static func script(_ c: AgentCall) -> String {
        var out = ["\(c.caller)\(c.pcName.isEmpty ? "" : " on \(c.pcName)") asks:", sentence(plain(c.title))]
        let body = plain(c.body)
        if !body.isEmpty { out.append(sentence(clip(body, 400))) }
        let why = plain(c.reason)
        if !why.isEmpty { out.append("Why it calls: " + sentence(clip(why, 200))) }
        let options = c.options.prefix(6).map(plain).filter { !$0.isEmpty }
        if !options.isEmpty { out.append("You can answer: " + options.joined(separator: ", or ") + ".") }
        out.append("Open Orbithread to answer.")
        return out.joined(separator: " ")
    }

    /// Text without Markdown marks, code blocks named instead of read, links by their words.
    static func plain(_ s: String) -> String {
        var t = s.replacingOccurrences(of: "```[\\s\\S]*?(```|$)", with: " (code on the screen) ", options: .regularExpression)
        t = t.replacingOccurrences(of: "\\[([^\\]]*)\\]\\([^)]*\\)", with: "$1", options: .regularExpression)
        t = t.replacingOccurrences(of: "https?://\\S+", with: "a link", options: .regularExpression)
        t = t.replacingOccurrences(of: "(?m)^\\s*(#{1,6}|[-*+>])\\s+", with: "", options: .regularExpression)
        t = t.replacingOccurrences(of: "[*`~]|__", with: "", options: .regularExpression)
        return t.split(whereSeparator: \.isWhitespace).joined(separator: " ")
    }

    private static func clip(_ s: String, _ n: Int) -> String {
        guard s.count > n else { return s }
        let head = s.prefix(n)
        let cut = head.lastIndex(of: " ") ?? head.endIndex
        return String(head[..<cut]) + ". The rest is on the screen"
    }

    private static func sentence(_ s: String) -> String {
        guard let l = s.last else { return s }
        return ".?!:".contains(l) ? s : s + "."
    }

    /// CallKit isn't allowed in apps on the App Store in China: agent calls stay notifications there.
    static func callKitAllowed(region: String?) -> Bool { region?.uppercased() != "CN" }
}
