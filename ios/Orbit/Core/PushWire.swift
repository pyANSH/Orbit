// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// iPhone push through a relay (docs/PROTOCOL.md 44, docs/spikes/IOS-PUSH.md): the parts without CryptoKit, shared by
// the app and the Notification Service Extension. A PC seals each push to this iPhone's box key; the relay and Apple
// see only ciphertext and the placeholder "Orbithread / New message". The crypto itself is in Push/PushBox.swift.

/// Optional kinds in PUT /api/push. Only the Inbox shows the details.
enum ExtraPush: String, CaseIterable {
    case alert
    case leftBehind = "left_behind"
    case notification

    var label: String {
        switch self {
        case .alert: return "Device alerts"
        case .leftBehind: return "Left-behind alerts"
        case .notification: return "Agent, job and download alerts"
        }
    }

    var content: PushContent {
        let title: String
        switch self {
        case .alert: title = "Device alert"
        case .leftBehind: title = "You may have left a device behind"
        case .notification: title = "Activity in Orbithread on your PC"
        }
        return PushContent(title: title, subtitle: "", body: "Open Orbithread to check your Inbox.", timeSensitive: self == .leftBehind)
    }

    func seenKey(_ id: String) -> String { "\(id)|\(rawValue)|0" }
}

/// The plaintext inside a box (PROTOCOL 44.5).
struct PushMessage: Codable, Equatable {
    var v: Int
    /// question | call (agent messages), ring | link | text | file (what a PC sent this iPhone).
    var k: String
    var id: String
    /// The PC that sent the push (it must be the PC of the pair the push came under).
    var pc: String
    var pn: String?
    /// question / call: the agent.
    var a: String?
    var t: String
    var b: String?
    var cut: Bool?
    var o: [String]?
    var x: Bool?
    var r: String?
    var p: Bool?
    var e: Int64?
    var s: Int64
    var n: Int?
    /// A form carries the first question's answer fields for older apps. Only the full form can answer it here.
    var f: Bool?
    var answerOptions: [String] { f == true ? [] : o ?? [] }
    var allowsReply: Bool { f != true && (x == true || answerOptions.isEmpty) }
    var questionBody: String? { f == true ? "Open Orbithread to answer the form." : b }

    /// What a repeat of the same push has in common (APNs or the relay may deliver twice; two PCs may push the
    /// same message).
    var seenKey: String { "\(id)|\(k)|\(n ?? 0)" }
}

enum PushRules {
    static let skew: Int64 = 300
    static let maxAge: Int64 = 86400
    /// Seen keys kept (the oldest go).
    static let keepSeen = 200

    /// Decodes the plaintext (trailing padding spaces are fine for the JSON decoder).
    static func decode(_ plain: Data) -> PushMessage? {
        guard let m = try? JSONDecoder().decode(PushMessage.self, from: plain), m.v == 1, !m.id.isEmpty, !m.pc.isEmpty else { return nil }
        return m
    }

    /// Whether to show m now: from the PC of its pair, not expired, sent neither in the future nor over a day ago,
    /// and not shown already.
    static func accept(_ m: PushMessage, pairPC: String?, now: Date, seen: [String]) -> Bool {
        let t = Int64(now.timeIntervalSince1970)
        guard let pairPC, m.pc == pairPC else { return false }
        if let e = m.e, e > 0, e < t { return false }
        guard m.s <= t + skew, m.s >= t - maxAge else { return false }
        return !seen.contains(m.seenKey)
    }

    /// The kinds a push can be sealed as (PROTOCOL 44.4): the relay reads the kind to choose how it delivers, so it is
    /// part of what the box is sealed with. A call without PushKit comes as an ordinary alert, still sealed as `call`.
    static let kinds = ["alert", "call"]

    /// Whether the message inside may come under that kind: a relay can't turn a text into a call, or a call into one.
    static func fits(_ m: PushMessage, kind: String) -> Bool { (m.k == "call") == (kind == "call") }

    static func remember(_ key: String, in seen: [String]) -> [String] {
        var s = seen.filter { $0 != key }
        s.append(key)
        if s.count > keepSeen { s.removeFirst(s.count - keepSeen) }
        return s
    }
}

/// What a notification says for a push.
struct PushContent: Equatable {
    var title: String
    var subtitle: String
    var body: String
    /// Answer buttons (agent questions), at most 4.
    var options: [String] = []
    var allowText = false
    /// Find my phone: the long ring sound, time-sensitive.
    var ring = false
    var timeSensitive = false

    static func of(_ m: PushMessage) -> PushContent? {
        if let kind = ExtraPush(rawValue: m.k) { return kind.content }
        let from = nonEmpty(m.a)
        let pc = nonEmpty(m.pn) ?? "Your PC"
        switch m.k {
        case "question":
            let body = [m.t, m.questionBody].compactMap(nonEmpty).joined(separator: "\n")
            return PushContent(title: from.map { "\($0) asks" } ?? "A question from your AI agent", subtitle: "on \(pc)", body: body,
                               options: Array(m.answerOptions.prefix(4)), allowText: m.allowsReply,
                               timeSensitive: true)
        case "call":
            let body = [m.t, m.r].compactMap(nonEmpty).joined(separator: "\n")
            return PushContent(title: from.map { "\($0) is calling" } ?? "Your AI agent is calling", subtitle: "on \(pc)", body: body,
                               options: Array(m.answerOptions.prefix(4)), allowText: m.allowsReply,
                               ring: m.p ?? false, timeSensitive: true)
        case "text":
            guard let b = nonEmpty(m.b) else { return nil }
            return PushContent(title: "Text from \(pc)", subtitle: "", body: b)
        case "link":
            guard let b = nonEmpty(m.b) else { return nil }
            return PushContent(title: "Link from \(pc)", subtitle: "", body: b)
        case "file":
            guard let b = nonEmpty(m.b) else { return nil }
            return PushContent(title: "File from \(pc)", subtitle: "", body: "\(b) · Open Orbithread to save it.")
        case "ring":
            return PushContent(title: "\(pc) is looking for this iPhone", subtitle: "", body: "Open Orbithread to stop it.",
                               ring: true, timeSensitive: true)
        default:
            return nil
        }
    }

    /// The notification category for a set of answers ("agent.Yes|No+text"); "" without answers.
    var category: String {
        guard !options.isEmpty || allowText else { return "" }
        // An option may hold the separators itself: two different sets must never share buttons.
        let safe = options.map { o in ["\\", "|", "+"].reduce(o) { $0.replacingOccurrences(of: $1, with: "\\" + $1) } }
        return "agent." + safe.joined(separator: "|") + (allowText ? "+text" : "")
    }

    /// The answer behind a notification's button `o:<n>` (PushNotification.optionPrefix), as the agent wrote it.
    func option(_ action: String, prefix: String) -> String? {
        guard action.hasPrefix(prefix), let i = Int(action.dropFirst(prefix.count)), options.indices.contains(i) else { return nil }
        return options[i]
    }

    private static func nonEmpty(_ s: String?) -> String? {
        guard let t = s?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty else { return nil }
        return t
    }
}

enum Base64URL {
    static func encode(_ d: Data) -> String {
        d.base64EncodedString().replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    static func decode(_ s: String) -> Data? {
        var t = s.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        t += String(repeating: "=", count: (4 - t.count % 4) % 4)
        return Data(base64Encoded: t)
    }
}

/// The relay's request signatures (PROTOCOL 44.3).
enum RelaySigning {
    static let timeHeader = "X-Orbit-Time"
    static let nonceHeader = "X-Orbit-Nonce"
    static let signatureHeader = "X-Orbit-Signature"

    /// msg = "orbit-relay v1\n" METHOD "\n" PATH "\n" TIME "\n" NONCE "\n" hex(SHA-256(body))
    static func message(method: String, path: String, time: Int64, nonce: String, bodySHA256: [UInt8]) -> Data {
        Data(("orbit-relay v1\n\(method)\n\(path)\n\(time)\n\(nonce)\n" + hex(bodySHA256)).utf8)
    }

    /// The pair's relay address: base64url of the first 16 bytes of SHA-256(public key).
    static func address(publicKeySHA256: [UInt8]) -> String { Base64URL.encode(Data(publicKeySHA256.prefix(16))) }

    static func hex(_ b: [UInt8]) -> String { b.map { String(format: "%02x", $0) }.joined() }
}

enum RelayURL {
    /// An https relay URL without user, query or fragment, trailing slashes dropped; nil otherwise. (The PC also
    /// takes plain http to itself for relay development; the iPhone never does.)
    static func check(_ raw: String) -> URL? {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        while s.hasSuffix("/") { s.removeLast() }
        guard let c = URLComponents(string: s), c.scheme?.lowercased() == "https", let h = c.host, !h.isEmpty,
              c.user == nil, c.password == nil, c.query == nil, c.fragment == nil else { return nil }
        return c.url
    }
}

/// `PUT /v1/devices` on the relay.
struct RelayRegistration: Codable {
    var key: String
    var env: String
    var token: String
    /// PushKit's token, for calls. Left out: the relay forgets one it had and sends calls as alerts.
    var voipToken: String? = nil
}

/// `PUT /api/push` on a PC (PROTOCOL 44.6): the relay, the pair's Ed25519 seed and this iPhone's X25519 public key.
struct PushRegisterRequest: Codable {
    var relay: String
    var key: String
    var box: String
    var kinds: [String] = []
}

struct PushRegisterReply: Codable {
    var to: String
    /// The PC's switch (Settings → Labs → iPhone push).
    var on: Bool?
    var extraKinds: Bool?
}

enum APNsEnvironment {
    /// "sandbox" or "production" from the app's embedded provisioning profile (its aps-environment entitlement);
    /// App Store and TestFlight builds have no profile and use production.
    static func from(provision: Data?) -> String {
        guard let d = provision,
              let start = d.range(of: Data("<?xml".utf8)), let end = d.range(of: Data("</plist>".utf8), in: start.lowerBound..<d.endIndex),
              let plist = try? PropertyListSerialization.propertyList(from: d.subdata(in: start.lowerBound..<end.upperBound), format: nil) as? [String: Any],
              let ent = plist["Entitlements"] as? [String: Any], let env = ent["aps-environment"] as? String else { return "production" }
        return env == "development" ? "sandbox" : "production"
    }
}
