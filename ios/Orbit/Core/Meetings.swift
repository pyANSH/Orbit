// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Meetings on the iPhone (MEET; docs/PROTOCOL.md 49.9): the meetings a PC recorded, read-only, from the same vault
/// Notes reads (the PC's tree, and the Meetings database's rows for date, with and summary). Nothing here adds to the
/// protocol: a meeting is what its files say.
///
///     Meetings/2026-12-09 — Pricing review.md     the notes: a row of the Meetings database
///     Meetings/2026-12-09 — Pricing review/       transcript.md, audio-me.wav, audio-them.wav, shots/0001.jpg…
///     Meetings/2026-12-09 14-05 Zoom call/        a meeting without notes yet (its first name), or notes.md inside
///
/// The marker and the sound being written have hidden names the vault never lists, so a running pass can't be seen: a
/// meeting without notes whose files changed lately "is being written", else has none yet. Android has the same rules
/// (android/shared/…/Meetings.kt); MeetingsTests and MeetingsTest keep them alike.
enum Meetings {
    static let folder = "Meetings"
    static let transcript = "transcript.md"
    static let notesName = "notes.md"
    static let shots = "shots"
    static let sounds = ["audio-me.wav", "audio-them.wav"]
    /// A meeting without notes whose files changed less than this ago (ms) may still be getting them.
    static let writingMs: Int64 = 3 * 60 * 60 * 1000
    private static let recordingOS: Set<String> = ["windows", "darwin", "macos", "mac"]

    enum State: Equatable { case notes, writing, noNotes }

    /// What a row's properties say: `date` (`2026-12-09` or `2026-12-09T10:30`), `with` (a list), `summary`.
    struct Props: Equatable {
        var date: String?
        var with: [String] = []
        var summary = ""
    }

    struct Meeting: Equatable, Identifiable, Hashable {
        /// Its key: the folder's path, else the row's.
        let id: String
        let title: String
        /// The notes' vault path (the row, or the folder's notes.md); nil = none yet.
        let notes: String?
        let folder: String?
        let transcript: String?
        let pictures: [String]
        let sounds: [String]
        /// Wall-clock parts as written (the PC's own time): no time zone is applied.
        let start: DateComponents?
        let with: [String]
        let summary: String
        let state: State
        let mtime: Int64

        static func == (a: Meeting, b: Meeting) -> Bool { a.id == b.id && a.title == b.title && a.notes == b.notes && a.state == b.state && a.mtime == b.mtime }
        func hash(into h: inout Hasher) { h.combine(id) }

        /// The day, for grouping ("2026-12-09"), or nil.
        var day: String? {
            guard let y = start?.year, let m = start?.month, let d = start?.day else { return nil }
            return String(format: "%04d-%02d-%02d", y, m, d)
        }
        /// The time, "14:05", when the start has one.
        var time: String? {
            guard let h = start?.hour, let m = start?.minute else { return nil }
            return String(format: "%02d:%02d", h, m)
        }
    }

    /// A row's properties as the PC's query answers them.
    static func props(_ p: [String: JSONValue]) -> Props {
        func text(_ k: String) -> String { Vault.propText(p[k]).trimmingCharacters(in: .whitespaces) }
        var with: [String] = []
        if case .array(let a)? = p["with"] { with = a.map { Vault.propText($0) } } else { with = text("with").split(separator: ",").map(String.init) }
        let date = text("date").isEmpty ? text("meeting") : text("date")
        return Props(date: date.isEmpty ? nil : date, with: with.map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty },
                     summary: text("summary"))
    }

    /// `2026-12-09`, `2026-12-09T10:30`, `2026-12-09 10:30:00`; nil otherwise.
    static func parseDate(_ s: String?) -> DateComponents? {
        guard var t = s?.trimmingCharacters(in: .whitespaces) else { return nil }
        if t.hasPrefix("\""), t.hasSuffix("\""), t.count >= 2 { t = String(t.dropFirst().dropLast()) }
        let c = Array(t)
        guard c.count >= 10, let day = ymd(String(c[0..<10])) else { return nil }
        var out = day
        if c.count >= 16, c[10] == "T" || c[10] == " ", c[13] == ":", let h = Int(String(c[11..<13])), let m = Int(String(c[14..<16])),
           h < 24, m < 60 {
            out.hour = h
            out.minute = m
        }
        return out
    }

    private static func ymd(_ s: String) -> DateComponents? {
        let p = s.split(separator: "-", omittingEmptySubsequences: false)
        guard p.count == 3, p[0].count == 4, p[1].count == 2, p[2].count == 2,
              let y = Int(p[0]), let m = Int(p[1]), let d = Int(p[2]), (1...12).contains(m), (1...31).contains(d) else { return nil }
        return DateComponents(year: y, month: m, day: d)
    }

    /// A name's date, time and title: "2026-12-09 14-05 Zoom call", "2026-12-09 — Pricing review", "… — Meeting 14-05".
    static func parseName(_ name: String) -> (DateComponents?, String) {
        let c = Array(name)
        guard c.count >= 10, var at = ymd(String(c[0..<10])) else { return (nil, name) }
        var rest = String(c[10...])
        var timed = false
        let r = Array(rest)
        if r.count >= 6, r[0] == " ", r[3] == "-", let h = Int(String(r[1..<3])), let m = Int(String(r[4..<6])), h < 24, m < 60,
           r.count == 6 || r[6] == " " {
            at.hour = h
            at.minute = m
            timed = true
            rest = String(r[6...])
        }
        if rest.hasPrefix(" — ") { rest = String(rest.dropFirst(3)) } else if rest.hasPrefix(" ") { rest = String(rest.dropFirst()) }
        var title = rest.trimmingCharacters(in: .whitespaces)
        if !timed {
            // Orbit's names without Claude's title end in the time: "Zoom call 14-05", "Meeting 14-05".
            let t = Array(title)
            if t.count > 6, t[t.count - 6] == " ", t[t.count - 3] == "-", let h = Int(String(t[(t.count - 5)..<(t.count - 3)])),
               let m = Int(String(t[(t.count - 2)...])), h < 24, m < 60 {
                at.hour = h
                at.minute = m
                title = String(t[..<(t.count - 6)])
            }
        }
        if at.hour == nil { at.hour = 0; at.minute = 0; at.second = nil }
        return (at, title.isEmpty ? name : title)
    }

    private static func isPicture(_ p: String) -> Bool {
        ["jpg", "jpeg", "png", "webp", "gif"].contains((p as NSString).pathExtension.lowercased())
    }

    private static let oldTitle = try! NSRegularExpression(pattern: #"^.+, \d{1,2} \p{L}+ \d{4} \d{1,2}:\d{2}$"#)

    /// Every meeting in `entries` (the vault's tree), newest first. `props`: the rows' properties by path. `now` (ms)
    /// decides "being written".
    static func list(_ entries: [VaultEntry], props: [String: Props], now: Int64) -> [Meeting] {
        let prefix = folder + "/"
        let inside = entries.filter { $0.path.hasPrefix(prefix) }
        if inside.isEmpty { return [] }
        let byPath = Dictionary(inside.map { ($0.path, $0) }, uniquingKeysWith: { a, _ in a })
        var folders: [String: Int64] = [:]
        var order: [String] = []
        for e in inside {
            let rest = String(e.path.dropFirst(prefix.count))
            let top = rest.split(separator: "/", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? rest
            if top.hasPrefix(".") || top.hasPrefix("_") { continue }
            if (e.isFolder && !rest.contains("/")) || rest.contains("/") {
                if folders[top] == nil { order.append(top) }
                folders[top] = max(folders[top] ?? 0, e.mtime ?? 0)
            }
        }
        // Each folder's files, found once (hundreds of meetings, thousands of screenshots).
        var under: [String: [VaultEntry]] = [:]
        for e in inside {
            let rest = e.path.dropFirst(prefix.count)
            if let slash = rest.firstIndex(of: "/") { under[String(rest[..<slash]), default: []].append(e) }
        }
        func meeting(_ row: VaultEntry?, _ name: String?) -> Meeting {
            let dir = name.map { prefix + $0 }
            let files = name.flatMap { under[$0] } ?? []
            let notes = row?.path ?? dir.map { $0 + "/" + notesName }.flatMap { byPath[$0]?.isNote == true ? $0 : nil }
            let p = notes.flatMap { props[$0] } ?? Props()
            let rowName = row.map { String($0.name.dropLast($0.name.hasSuffix(".md") ? 3 : 0)) }
            let (named, nameTitle) = parseName(name ?? rowName ?? "")
            let noteTitle = notes.flatMap { byPath[$0]?.title }?.trimmingCharacters(in: .whitespaces) ?? ""
            let title: String
            if let rowName {
                if !noteTitle.isEmpty, noteTitle != rowName {
                    let (d, rest) = parseName(noteTitle)
                    title = d != nil ? rest : noteTitle
                } else {
                    title = nameTitle
                }
            } else if !noteTitle.isEmpty, noteTitle.lowercased() != "notes",
                      oldTitle.firstMatch(in: noteTitle, range: NSRange(noteTitle.startIndex..., in: noteTitle)) == nil {
                title = noteTitle
            } else {
                title = nameTitle
            }
            let mtime = (files.map { $0.mtime ?? 0 } + [row?.mtime ?? 0, name.flatMap { folders[$0] } ?? 0]).max() ?? 0
            let state: State = notes != nil ? .notes : (now - mtime >= 0 && now - mtime < writingMs ? .writing : .noNotes)
            var start = parseDate(p.date) ?? named
            if start == nil, mtime > 0 {
                start = Calendar.current.dateComponents([.year, .month, .day, .hour, .minute], from: Date(timeIntervalSince1970: Double(mtime) / 1000))
            }
            return Meeting(
                id: dir ?? row!.path, title: title, notes: notes, folder: dir,
                transcript: dir.map { $0 + "/" + transcript }.flatMap { byPath[$0] != nil ? $0 : nil },
                pictures: dir.map { d in files.filter { !$0.isFolder && $0.path.hasPrefix(d + "/" + shots + "/") && isPicture($0.path) }.map(\.path).sorted() } ?? [],
                sounds: sounds.compactMap { s in dir.map { $0 + "/" + s }.flatMap { byPath[$0] != nil ? $0 : nil } },
                start: start, with: p.with, summary: p.summary, state: state, mtime: mtime)
        }
        var out: [Meeting] = []
        var taken = Set<String>()
        for row in inside where row.isNote && row.parent == folder && !row.name.hasPrefix("_") {
            let base = String(row.name.dropLast(row.name.hasSuffix(".md") ? 3 : 0))
            let name = folders[base] != nil ? base : nil
            if let name { taken.insert(name) }
            out.append(meeting(row, name))
        }
        for name in order where !taken.contains(name) { out.append(meeting(nil, name)) }
        return out.sorted { a, b in
            let ka = sortKey(a.start), kb = sortKey(b.start)
            if ka != kb { return ka > kb }
            if a.mtime != b.mtime { return a.mtime > b.mtime }
            return a.title.lowercased() < b.title.lowercased()
        }
    }

    /// Orders starts as written (wall clock): later is larger; none is smallest.
    private static func sortKey(_ c: DateComponents?) -> Int {
        guard let c, let y = c.year, let m = c.month, let d = c.day else { return -1 }
        return ((((y * 100 + m) * 100 + d) * 100 + (c.hour ?? 0)) * 100) + (c.minute ?? 0)
    }

    /// The meetings matching every word of `query` in their title, who they were with or their summary.
    static func search(_ list: [Meeting], _ query: String) -> [Meeting] {
        let words = query.lowercased().split(whereSeparator: { $0.isWhitespace }).map(String.init)
        if words.isEmpty { return list }
        return list.filter { m in
            let hay = ([m.title, m.summary] + m.with).joined(separator: " ").lowercased()
            return words.allSatisfy { hay.contains($0) }
        }
    }

    /// One day of the list: its heading and its meetings.
    struct Day: Identifiable, Equatable {
        let label: String
        var meetings: [Meeting]
        var id: String { label }
    }

    /// The list by day, newest first: "Today", "Yesterday", then "Monday, 7 December" (the year when it isn't this one).
    /// `today` is "yyyy-mm-dd".
    static func byDay(_ list: [Meeting], today: String) -> [Day] {
        var out: [Day] = []
        for m in list {
            let label = dayLabel(m.day, today: today)
            if let i = out.firstIndex(where: { $0.label == label }) { out[i].meetings.append(m) } else { out.append(Day(label: label, meetings: [m])) }
        }
        return out
    }

    static func dayLabel(_ day: String?, today: String) -> String {
        guard let day, let d = ymd(day), let t = ymd(today) else { return "Undated" }
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(identifier: "UTC")!
        guard let dd = cal.date(from: d), let td = cal.date(from: t) else { return "Undated" }
        let diff = cal.dateComponents([.day], from: dd, to: td).day ?? 99
        if diff == 0 { return "Today" }
        if diff == 1 { return "Yesterday" }
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_GB")
        f.timeZone = cal.timeZone
        f.dateFormat = d.year == t.year ? "EEEE, d MMMM" : "d MMMM yyyy"
        return f.string(from: dd)
    }

    /// "yyyy-mm-dd" of a date on this iPhone's calendar.
    static func dayString(_ date: Date, calendar: Calendar = .current) -> String {
        let c = calendar.dateComponents([.year, .month, .day], from: date)
        return String(format: "%04d-%02d-%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0)
    }

    /// What a row says under its title when there are no notes: from the files, never a live progress.
    static func stateText(_ s: State) -> String? {
        switch s {
        case .notes: return nil
        case .writing: return "Notes are being written"
        case .noNotes: return "No notes yet"
        }
    }

    static func firstLine(_ summary: String) -> String {
        summary.split(separator: "\n").map { $0.trimmingCharacters(in: .whitespaces) }.first { !$0.isEmpty } ?? ""
    }

    /// A paired PC that records meetings (Windows or a Mac running Orbit).
    static func records(_ devices: [Device]) -> Bool {
        devices.contains { ($0.agent ?? false) && recordingOS.contains(($0.os ?? "").lowercased()) }
    }

    /// Whether Home offers Meetings: its switch on, Orbit Notes on, and something to show (a meeting seen before, or a
    /// paired PC that records them). Off means gone: no entry anywhere.
    static func offered(meetingsOn: Bool, notesOn: Bool, hasMeetings: Bool, pcRecords: Bool) -> Bool {
        meetingsOn && notesOn && (hasMeetings || pcRecords)
    }

    /// Whether the screen may show at all: with either switch off a route into it shows nothing and goes back.
    static func canOpen(meetingsOn: Bool, notesOn: Bool) -> Bool { meetingsOn && notesOn }

    /// The count of meetings last seen (Home can't read the vault without asking a PC): kept by the Meetings screen.
    static let seenKey = "meetings.seen"
}
