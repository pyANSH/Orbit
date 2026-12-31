// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// Wire models: the subset of docs/PROTOCOL.md 3, 10, 16, 22 and docs/V3-API.md 3 the iPhone app reads. Every field the
// app doesn't strictly need is optional, so newer agents with more fields still decode. Foundation only: this folder
// (Orbit/Core) also builds and runs its tests on Linux (ios/Package.swift).

struct Battery: Codable, Hashable {
    var level: Int?
    var charging: Bool?
    var plugged: Bool?
}

struct Network: Codable, Hashable {
    var type: String?
    var ssid: String?
    var tailscaleIp: String?
    var latencyMs: Int?
}

/// What a device is playing (PROTOCOL 22.1).
struct Media: Codable, Hashable {
    var app: String?
    var title: String?
    var artist: String?
    var album: String?
    var state: String?
    var positionMs: Int?
    var durationMs: Int?
    var at: String?
    var canPrev: Bool?
    var canNext: Bool?
    var canSeek: Bool?
    var output: String?
    /// The cover as a small picture in a data URL.
    var art: String?
    /// The id of the cover in full, which the PC gives on its own (PROTOCOL 22.1).
    var cover: String?

    /// The small cover's bytes, when the player gave the PC one.
    var artData: Data? {
        guard let art, art.hasPrefix("data:image/"), let comma = art.firstIndex(of: ","), art[..<comma].hasSuffix(";base64") else { return nil }
        return Data(base64Encoded: String(art[art.index(after: comma)...]))
    }

    var isPlaying: Bool { state == "playing" }
    /// "Song · Artist", or the app's name when the track has no title.
    var line: String {
        let parts = [title, artist].compactMap { $0?.isEmpty == false ? $0 : nil }
        return parts.isEmpty ? (app ?? "") : parts.joined(separator: " · ")
    }
}

struct Volume: Codable, Hashable {
    var level: Int
    var muted: Bool?
}

struct Pending: Codable, Hashable {
    var action: String
    var at: String?
}

/// Coding mode of a PC (PROTOCOL 53), only while its Coding mode feature is on. `source` auto | manual | test | pause;
/// `until` / `pausedUntil` RFC3339; `schedule` auto | manual | off; `watts` / `costToday` only with a power meter.
struct CodingMode: Codable, Hashable {
    var on: Bool?
    var source: String?
    var until: String?
    var schedule: String?
    var pausedUntil: String?
    var pausedBy: String?
    var watts: Double?
    var costToday: Double?
    var currency: String?
    var needsAdmin: Bool?
    var hand: String?
    var handUntil: String?
    var autoAt: String?

    var isOn: Bool { on ?? false }

    /// "Coding mode · auto", "Coding mode · until 09:00", "Coding mode · paused", plus "96 W · ₹11 today" with a
    /// meter; "" while off (and not paused).
    func line(now: Date = Date(), timeZone: TimeZone = .current) -> String {
        let paused = source == "pause" || (IDs.parseDate(pausedUntil).map { $0 > now } ?? false)
        if !isOn && !paused { return "" }
        var parts = ["Coding mode"]
        if paused {
            parts.append("paused")
        } else if source == "auto" {
            parts.append("auto")
        } else if source == "test" {
            parts.append("test")
        } else if let u = IDs.parseDate(until), u > now {
            let f = DateFormatter()
            f.locale = Locale(identifier: "en_US_POSIX")
            f.timeZone = timeZone
            var cal = Calendar(identifier: .gregorian)
            cal.timeZone = timeZone
            f.dateFormat = cal.isDate(u, inSameDayAs: now) ? "HH:mm" : "EEE HH:mm"
            parts.append("until " + f.string(from: u))
        }
        if let w = watts { parts.append("\(Int(w.rounded())) W") }
        if let c = costToday {
            let n = c >= 10 ? String(Int(c.rounded())) : String(format: "%.1f", c).replacingOccurrences(of: ".0", with: "")
            let sign: String
            switch (currency ?? "INR").uppercased() {
            case "", "INR": sign = "₹"
            case "USD": sign = "$"
            case "EUR": sign = "€"
            case "GBP": sign = "£"
            default: sign = (currency ?? "") + " "
            }
            parts.append(sign + n + " today")
        }
        return parts.joined(separator: " · ")
    }
}

struct CustomAction: Codable, Hashable {
    var id: String
    var label: String
}

struct Device: Codable, Hashable, Identifiable {
    var id: String
    var name: String
    var kind: String?
    var os: String?
    var source: String?
    var agent: Bool?
    var online: Bool?
    var host: String?
    var port: Int?
    var battery: Battery?
    var network: Network?
    var parentId: String?
    var connected: Bool?
    var lastConnected: String? // accessories only, when they were last seen connected
    var actions: [String]?
    var customActions: [CustomAction]?
    var caps: [String]?
    var primary: String?
    var note: String?
    var hidden: Bool?
    var pending: Pending?
    var keepAwake: Bool?
    var orbitSaver: Bool?
    var powerSaver: Bool?
    var gaming: Bool? // gaming mode is on (PROTOCOL 18.1)
    var volume: Volume?
    var media: Media?
    var codingMode: CodingMode? // PROTOCOL 53: agents only, while their Coding mode feature is on
    var features: PCFeatures? // PROTOCOL 48.5: agents only, the PC's switches on and off (absent from older PCs)
    var look: DeviceLook? // PROTOCOL 69: agents only (absent from older PCs)

    var isOnline: Bool { online ?? false }
    var isAccessory: Bool { parentId != nil || source == "accessory" }
    var isAgent: Bool { agent ?? false }
}

/// A list from a PC, item by item: one this version can't read (a newer PC's) is left out instead of taking the whole
/// list with it, and Go's null for an empty list is an empty list.
struct Lenient<T: Decodable>: Decodable {
    let items: [T]

    private struct Item: Decodable {
        let value: T?
        init(from d: Decoder) throws { value = try? T(from: d) }
    }

    init(from d: Decoder) throws {
        items = try d.singleValueContainer().decode([Item].self).compactMap(\.value)
    }
}

extension KeyedDecodingContainer {
    func list<T: Decodable>(_ type: T.Type, _ key: Key) throws -> [T] {
        try decodeIfPresent(Lenient<T>.self, forKey: key)?.items ?? []
    }
}

struct DevicesResponse: Codable {
    var `self`: String?
    var devices: [Device]
}

extension DevicesResponse {
    init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        guard c.contains(.devices) else {
            throw DecodingError.keyNotFound(CodingKeys.devices, .init(codingPath: d.codingPath, debugDescription: "no devices"))
        }
        self.init(self: try c.decodeIfPresent(String.self, forKey: .`self`), devices: try c.list(Device.self, .devices))
    }
}

struct Ping: Codable {
    var app: String
    var id: String
    var name: String?
    var kind: String?
    var os: String?
    var version: String?
}

struct PairRequest: Codable {
    var code: String
    var id: String
    var name: String
    var kind: String
    var os: String
}

struct PairResponse: Codable {
    var token: String
    var agentId: String
    var agentName: String
}

struct ActionRequest: Codable {
    var action: String
    var value: Int?
    var actionId: String
    /// Runs it this many seconds from now (0 to 3600); `cancel` stops it until then.
    var delaySec: Int? = nil
    /// coding_on: "HH:MM", the PC's local time.
    var until: String? = nil
}

struct ActionResponse: Codable {
    var ok: Bool?
    var action: String?
    var message: String?
}

/// `POST /api/media` (PROTOCOL 22.2).
struct MediaRequest: Codable {
    var action: String
}

/// iPhone controls and permissions. The receiving PC derives foreground activity from inbox reads.
struct IOSStatus: Codable {
    enum Access: String, Codable { case ask, allowed, denied }
    enum Push: String, Codable { case unavailable, off, on }
    var find: Bool
    var cameraEnabled: Bool
    var camera: Access
    var microphone: Access
    var notifications: Access
    var push: Push
}

struct Report: Codable {
    var id: String
    var name: String
    var kind: String
    var os: String
    var version: String
    var battery: Battery?
    var time: String
    /// Turn Orbit off (PROTOCOL 11.1): true only in the one goodbye report sent while going off; never sent otherwise.
    var off: Bool? = nil
    var network: Network? = nil
    var clipImages: Bool? = SharedPicture.clipsOn ? true : nil
    var pcShots: Bool? = SharedPicture.shotsOn ? true : nil
    var ios: IOSStatus? = nil
}

/// Scenes (PROTOCOL 16): named lists of actions, merged from every online agent.
struct SceneStep: Codable, Hashable {
    var deviceId: String
    var action: String
    var delaySec: Int?
}

struct SceneInfo: Codable, Hashable, Identifiable {
    var id: String
    var name: String
    var icon: String?
    var steps: [SceneStep]

    /// A scene with a power-off step needs a confirmation as a whole (PROTOCOL 16).
    var isDestructive: Bool { steps.contains { Actions.destructive.contains($0.action) } }
}

/// A scene with the paired PC that listed it (the one asked to run it).
struct SceneItem: Identifiable, Hashable, Codable {
    var scene: SceneInfo
    var agentId: String
    var id: String { scene.id }
}

struct ScenesResponse: Codable {
    var scenes: [SceneInfo]

    init(from d: Decoder) throws {
        scenes = try d.container(keyedBy: CodingKeys.self).list(SceneInfo.self, .scenes)
    }
}

/// AI agents' messages (docs/NOTES.md 6): alerts, questions the agent waits on, reports.
struct AgentMsg: Codable, Hashable, Identifiable {
    var id: String
    var kind: String?
    var agent: String?
    var title: String?
    var body: String?
    var options: [String]?
    var allowText: Bool?
    var urgent: Bool?
    var state: String?
    var answer: String?
    var answeredBy: String?
    var expires: String?
    var device: String?
    var created: String?
    var read: Bool?
    var level: String?
    // A call: "" | call | priority, why, how many times it rang and when last, and whether it is only news.
    var call: String?
    var callReason: String?
    var rings: Int?
    var rangAt: String?
    var news: Bool?
    // A permission request: the tool, and whether the title leaves part of its input out (`body` has all of it).
    var tool: String?
    var review: Bool?
    // The context card: what it wants to run, one line about it, where the agent works, what it does without an answer.
    var command: String?
    var summary: String?
    var project: String?
    var branch: String?
    var app: String?
    var fallback: String?

    var questions: [AgentQuestion]?
    var details: String?
    var answers: [String]?
    var session: String?
    var note: String?
    var open: AgentOpen?

    var isQuestion: Bool { kind == "question" }
    var isOpen: Bool { isQuestion && state == "open" }
    /// A text box is offered when the agent allows it, and always for a question without answer buttons.
    var takesText: Bool { (allowText ?? false) || (options ?? []).isEmpty }
}

struct AgentMsgList: Codable {
    var messages: [AgentMsg]
    var unread: Int?

    init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        messages = try c.list(AgentMsg.self, .messages)
        unread = try? c.decodeIfPresent(Int.self, forKey: .unread)
    }
}

struct AnswerRequest: Codable {
    var answer: String
}

/// The body of a message (PROTOCOL 10). One flat struct: each type uses some of these fields.
struct MsgBody: Codable, Hashable {
    var text: String?
    var sensitive: Bool?
    var kind: String?
    var url: String?
    var title: String?
    var target: String?
    // A file (`share` kind file, PROTOCOL 10 and 43): its name and size, the file's id on agent `via`, and for a
    // folder send the folder, the path inside it, the send's id, how many files and bytes it has.
    var name: String?
    var size: Int64?
    var fileId: String?
    var via: String?
    var sha256: String?
    var folder: String?
    var rel: String?
    var batch: String?
    var count: Int?
    var total: Int64?
    // `ack` (PROTOCOL 50): what it confirms ("ring" or "clipboard") and the id of that message.
    var of: String?
    var id: String?
    // Automatic clipboard sync (PROTOCOL 15): sent without a tap, and the hex SHA-256 of the text (echo suppression).
    var auto: Bool?
    var hash: String?
    var image: ClipImage?
    var mime: String?
    var item: String?
    var live: Bool?
    // `dnd_sync` (docs/SYNC.md 3) and `calendar_sync` (PROTOCOL 25.1): the switch, the device and when.
    var on: Bool?
    var device: String?
    var at: String?
    var events: [CalEvent]?
    // `media_link` (PROTOCOL 29.4): what a PC asks of this iPhone.
    var op: String?
    var ticket: String?
    var facing: String?
    // Morning summary (PROTOCOL 63).
    var pc: String?
    var until: String?
    var lines: MorningLines?
    // home_state (PROTOCOL 26.2)
    var home: Bool?
    var since: String?
}

/// A message envelope (PROTOCOL 10). The agent sets `from`/`fromName` itself for messages a device posts.
struct Msg: Codable, Hashable {
    var id: String
    var type: String
    var from: String?
    var fromName: String?
    var to: String
    var time: String?
    var body: MsgBody?
    /// The paired PC that relayed another device's message (set by the agent, PROTOCOL 19.3).
    var relayedBy: String?
}

struct InboxResponse: Codable {
    var msgs: [Msg]

    /// Reading takes the messages off the PC, so one that can't be read must not cost the others.
    init(from d: Decoder) throws {
        msgs = try d.container(keyedBy: CodingKeys.self).list(Msg.self, .msgs)
    }
}

/// A PC or Mac this iPhone is paired with (its token lives in the Keychain, not here).
struct PairedAgent: Codable, Hashable, Identifiable {
    var id: String
    var name: String
    var host: String
    var port: Int
}

enum IDs {
    /// `n` random bytes as lowercase hex (message ids are 16 hex, PROTOCOL 10).
    static func hex(_ n: Int) -> String {
        (0..<n).map { _ in String(format: "%02x", UInt8.random(in: 0...255)) }.joined()
    }

    static func iso(_ d: Date) -> String {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f.string(from: d)
    }

    static func parseDate(_ s: String?) -> Date? {
        guard let s, !s.isEmpty else { return nil }
        return fractional.date(from: s) ?? whole.date(from: s)
    }

    // Kept: the Inbox reads the dates of all its messages each time it is drawn.
    private static let fractional = reader([.withInternetDateTime, .withFractionalSeconds])
    private static let whole = reader([.withInternetDateTime])

    private static func reader(_ options: ISO8601DateFormatter.Options) -> ISO8601DateFormatter {
        let f = ISO8601DateFormatter()
        f.formatOptions = options
        return f
    }
}
