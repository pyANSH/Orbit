// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// Calendar on the PCs' island (docs/PROTOCOL.md 25.1): this iPhone's next 24 h of events as `calendar_sync`, read
// with EventKit while Orbit is open, and the pure rules for that body (limits, filtering, order, the meeting link).
// The same rules as Android's (android/shared/.../Calendar.kt).

/// One event of `calendar_sync`; `start` / `end` RFC 3339 UTC.
struct CalEvent: Codable, Hashable {
    var id: String
    var title: String
    var start: String
    var end: String
    var location: String?
    var url: String?
    var busy: Bool
}

enum CalendarSync {
    static let maxEvents = 100
    static let maxId = 64
    static let maxTitle = 200
    static let maxLocation = 200
    /// How far ahead the iPhone reads.
    static let window: TimeInterval = 24 * 3600
    /// While Orbit is open, the list is sent this often, and on every change at least `minGap` apart.
    static let period: TimeInterval = 15 * 60
    static let minGap: TimeInterval = 10

    /// One event occurrence as EventKit gives it.
    struct Row: Equatable {
        var eventId: String
        var begin: Date
        var end: Date
        var title: String?
        var location: String?
        var notes: String?
        var url: String?
        var allDay: Bool
        var busy: Bool
        var cancelled: Bool
        var declined: Bool
    }

    /// Event id + begin (ms): stable for one occurrence of a recurring event.
    static func idOf(_ r: Row) -> String {
        String("\(r.eventId):\(Int64((r.begin.timeIntervalSince1970 * 1000).rounded()))".suffix(maxId))
    }

    /// The events for `rows`: all-day, cancelled, declined, zero-length and ended ones dropped, earliest first, at
    /// most 100, each occurrence once; titles ≤ 200 (empty: "Busy"), locations ≤ 200, the meeting link found.
    static func build(_ rows: [Row], now: Date) -> [CalEvent] {
        var seen = Set<String>()
        return rows.filter { !$0.allDay && !$0.cancelled && !$0.declined && $0.end > $0.begin && $0.end > now }
            .sorted { ($0.begin, $0.end, $0.eventId) < ($1.begin, $1.end, $1.eventId) }
            .filter { seen.insert(idOf($0)).inserted }
            .prefix(maxEvents)
            .map { r in
                CalEvent(id: idOf(r), title: clean(r.title, maxTitle) ?? "Busy", start: IDs.iso(r.begin), end: IDs.iso(r.end),
                         location: clean(r.location, maxLocation),
                         url: MeetingLinks.find(r.location, [r.url, r.notes].compactMap { $0 }.joined(separator: "\n")),
                         busy: r.busy)
            }
    }

    /// The message: the whole list to every PC (an empty list: the PCs forget this iPhone's events).
    static func message(_ events: [CalEvent], from: String, now: Date) -> Msg {
        InboxState.outgoing(type: "calendar_sync", to: "*", body: MsgBody(at: IDs.iso(now), events: events), from: from, now: now)
    }

    /// Whether to send now: the list changed (at least `minGap` after the last send), or `period` passed.
    static func due(_ events: [CalEvent], last: [CalEvent]?, lastAt: Date?, now: Date) -> Bool {
        guard let lastAt, let last else { return true }
        if now.timeIntervalSince(lastAt) >= period { return true }
        return events != last && now.timeIntervalSince(lastAt) >= minGap
    }

    /// One line, no control characters, cut to `max`; nil when nothing is left.
    static func clean(_ s: String?, _ max: Int) -> String? {
        guard let s else { return nil }
        let one = String(s.unicodeScalars.map { CharacterSet.controlCharacters.contains($0) ? " " : Character($0) })
        let t = String(one.trimmingCharacters(in: .whitespaces).prefix(max)).trimmingCharacters(in: .whitespaces)
        return t.isEmpty ? nil : t
    }
}

/// An event's meeting link (PROTOCOL 25.1): Meet, Zoom, Teams, Webex; else any https link.
enum MeetingLinks {
    static let maxURL = 500
    private static let trim = Set(".,;:)>]\"'")
    private static let stop = Set(" \t\r\n<>\"'`{}|\\^[]")

    /// The first meeting service link in `location`, then in `description`; else the first other https link.
    static func find(_ location: String?, _ description: String?) -> String? {
        let all = links(location) + links(description)
        return all.first { service($0) != nil } ?? all.first
    }

    /// "Google Meet", "Zoom", "Microsoft Teams", "Webex"; nil for other links.
    static func service(_ url: String) -> String? {
        guard let host = URL(string: url)?.host?.lowercased() else { return nil }
        if host == "meet.google.com" { return "Google Meet" }
        if host == "zoom.us" || host.hasSuffix(".zoom.us") { return "Zoom" }
        if host == "teams.microsoft.com" || host == "teams.live.com" { return "Microsoft Teams" }
        if host.hasSuffix(".webex.com") { return "Webex" }
        return nil
    }

    static func links(_ text: String?) -> [String] {
        guard let text, !text.isEmpty else { return [] }
        var out: [String] = []
        var rest = Substring(text)
        while let r = rest.range(of: "https://", options: .caseInsensitive) {
            var end = r.upperBound
            while end < rest.endIndex, !stop.contains(rest[end]), !rest[end].isWhitespace { end = rest.index(after: end) }
            var link = String(rest[r.lowerBound..<end])
            while let c = link.last, trim.contains(c) { link.removeLast() }
            if link.count <= maxURL, link.count > 8, let u = URL(string: link), u.host?.isEmpty == false { out.append(link) }
            rest = rest[end...]
        }
        return out
    }
}
