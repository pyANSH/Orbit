// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

// What the iPhone tells its PCs by itself, as far as iOS lets it: its battery (also from a Shortcuts automation while
// Orbit is closed), a low battery on any of your devices, its Focus as Do Not Disturb (docs/SYNC.md 3) and new
// screenshots (PROTOCOL 29.2).

/// Battery: this iPhone's report, and the low battery alerts for every device in the list (PROTOCOL 12).
enum PhoneBattery {
    static let low = 15

    /// This iPhone's report with a battery level (0…100, clamped) from UIDevice or a Shortcuts action.
    static func report(id: String, name: String, version: String, level: Int?, charging: Bool?, now: Date) -> Report {
        let battery = level.map { Battery(level: min(max($0, 0), 100), charging: charging ?? false, plugged: charging ?? false) }
        return Report(id: id, name: name, kind: "phone", os: "ios", version: version, battery: battery, time: IDs.iso(now))
    }
}

/// Low battery alerts while Orbit is open: once per crossing to ≤ 15 % (not charging), per device; charging or
/// climbing back above 15 % arms it again.
struct BatteryWatch: Equatable {
    private(set) var told: Set<String> = []

    /// The devices that just crossed to low (this iPhone itself left out: iOS tells you).
    mutating func check(_ devices: [Device], phoneId: String) -> [Device] {
        var out: [Device] = []
        for d in devices where d.id != phoneId {
            guard let lvl = d.battery?.level else { continue }
            let charging = d.battery?.charging == true || d.battery?.plugged == true
            if lvl <= PhoneBattery.low && !charging {
                if told.insert(d.id).inserted { out.append(d) }
            } else {
                told.remove(d.id)
            }
        }
        return out
    }

    static func text(_ d: Device) -> String { "\(d.name) is at \(d.battery?.level ?? 0)%. Charge it soon." }
}

/// Do Not Disturb sync (docs/SYNC.md 3), one way: this iPhone's Focus (through a Focus filter) as `dnd_sync`.
enum DndSync {
    static func message(on: Bool, phoneId: String, now: Date) -> Msg {
        InboxState.outgoing(type: "dnd_sync", to: "*", body: MsgBody(on: on, device: phoneId, at: IDs.iso(now)), from: phoneId, now: now)
    }
}

/// New screenshots to a PC (PROTOCOL 29.2, 29.5): each once, those taken since Orbit last looked (it reads them when
/// it comes back to the front: iOS doesn't run it in the background), and at the first look ever only those under a
/// minute old, so turning it on doesn't send old ones. At most a day back. One that didn't get there is picked again
/// at the next look. What was taken while the feature was off, or before a PC was chosen, is never sent (`skip`).
struct ScreenshotWatch: Equatable, Codable {
    static let maxAge: TimeInterval = 60
    static let maxBack: TimeInterval = 24 * 3600
    static let maxBytes = 25 << 20
    static let keep = 200
    /// The ones dealt with: sent, or refused for good.
    private(set) var sent: [String] = []
    /// Everything taken before this is dealt with.
    private(set) var since: Date?

    init(since: Date? = nil) { self.since = since }

    /// The oldest creation date to look at now.
    func from(_ now: Date) -> Date {
        max(since ?? now.addingTimeInterval(-Self.maxAge), now.addingTimeInterval(-Self.maxBack))
    }

    /// The ids among `assets` (id, created) to send now, oldest first. They stay picked until `done`.
    mutating func pick(_ assets: [(id: String, created: Date?)], now: Date) -> [String] {
        let from = from(now)
        if since == nil { since = from }
        return assets.compactMap { a in a.created.map { (id: a.id, created: $0) } }
            .filter { $0.created >= from && !sent.contains($0.id) }
            .sorted { $0.created < $1.created }
            .map(\.id)
    }

    /// `id` needs no other try: the PC has it, or won't take it.
    mutating func done(_ id: String) {
        guard !sent.contains(id) else { return }
        sent.append(id)
        if sent.count > Self.keep { sent.removeFirst(sent.count - Self.keep) }
    }

    /// Everything picked at `at` is done: the next look starts there (a little before it: Photos can list a
    /// screenshot a moment after it was taken).
    mutating func finished(_ at: Date) {
        let to = at.addingTimeInterval(-Self.maxAge)
        if to > since ?? .distantPast { since = to }
    }

    /// The feature is off or its PC changed: nothing taken until `now` is sent.
    mutating func skip(to now: Date) { since = now }

    /// The PC's answer means another try is pointless: too large, not an image, or not allowed (asking again would
    /// put its question on the PC's screen every few seconds). 409 (screenshots are off there) can be turned on.
    static func final(_ status: Int?) -> Bool {
        guard let s = status else { return false }
        return (400..<500).contains(s) && ![401, 408, 409, 429].contains(s)
    }

    /// "Screenshot 2026-12-17 10.42.05.png" in local time.
    static func name(_ created: Date, ext: String, timeZone: TimeZone = .current) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = timeZone
        f.dateFormat = "yyyy-MM-dd HH.mm.ss"
        return "Screenshot \(f.string(from: created)).\(ext)"
    }
}

struct ScreenshotReply: Codable {
    var ok: Bool?
    var saved: String?
    var clipboard: Bool?
}

extension AgentClient {
    /// POST /api/phone/screenshot (permission `files`). 409: Screenshots from phones is off on that PC.
    func phoneScreenshot(_ data: Data, name: String) async throws -> ScreenshotReply {
        let enc = ScreenPaths.q(name)
        // The PC may ask its user first, and a big picture takes a while.
        return try decode(try await forPrompt.raw("POST", "/api/phone/screenshot", body: data, headers: ["X-Orbit-Name": enc]))
    }
}
