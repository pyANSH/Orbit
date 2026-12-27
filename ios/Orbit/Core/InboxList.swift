// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// A file a PC sent that isn't saved on this iPhone yet.
struct ArrivingFile: Identifiable, Equatable {
    /// In the order a folder's row takes them: the first one any of its files has.
    enum State: Equatable { case waiting, running, queued, failed(String) }
    var share: IncomingShare
    var pcName: String
    var state: State
    var done: Int64 = 0
    var at: Date

    var id: String { share.id }
}

/// One row of files still coming: a file, or all of a folder send's.
struct Arriving: Identifiable, Equatable {
    let files: [ArrivingFile]
    /// The part of the folder already saved.
    let saved: Received?

    private var first: ArrivingFile { files[0] }
    var id: String { first.share.batch.map(InboxHistory.folderId) ?? first.id }
    /// The folder send, or nil for a single file.
    var batch: String? { first.share.batch }
    var isFolder: Bool { batch != nil }
    var title: String { (isFolder ? first.share.folder : nil) ?? first.share.name }
    var from: String { first.pcName }
    var at: Date { files.map(\.at).max() ?? first.at }

    var state: ArrivingFile.State {
        for s in [ArrivingFile.State.waiting, .running, .queued] where files.contains(where: { $0.state == s }) { return s }
        return first.state
    }

    /// Files of the folder: what the PC announced, or as many as are known when it didn't.
    var count: Int { max(first.share.count ?? 0, files.count + savedCount) }
    var savedCount: Int { saved?.file?.files ?? 0 }
    var failed: Int { files.filter { if case .failed = $0.state { return true } else { return false } }.count }

    var size: Int64 {
        let known = files.reduce(saved?.file?.size ?? 0) { $0 + $1.share.size }
        return isFolder ? max(first.share.total ?? 0, known) : known
    }

    var fraction: Double {
        let done = files.reduce(saved?.file?.size ?? 0) { $0 + $1.done }
        return size > 0 ? min(1, Double(done) / Double(size)) : 0
    }

    /// It stays as it is until the user does something.
    var needsUser: Bool {
        switch state {
        case .waiting, .failed: return true
        case .running, .queued: return false
        }
    }

    /// Rows for `files`, a folder send's together with what is saved of it.
    static func rows(_ files: [ArrivingFile], saved: [Received]) -> [Arriving] {
        var order: [String] = []
        var groups: [String: [ArrivingFile]] = [:]
        for f in files {
            let key = f.share.batch.map(InboxHistory.folderId) ?? f.id
            if groups[key] == nil { order.append(key) }
            groups[key, default: []].append(f)
        }
        return order.map { key in Arriving(files: groups[key]!, saved: saved.first { $0.id == key }) }
    }
}

enum InboxFilter: String, CaseIterable, Identifiable {
    case everything, files, text, agents
    var id: Self { self }

    var label: String {
        switch self {
        case .everything: return "Everything"
        case .files: return "Files"
        case .text: return "Links and text"
        case .agents: return "Agents"
        }
    }
}

/// One row of the Inbox that isn't an open question.
enum InboxEntry: Identifiable, Equatable {
    case received(Received)
    case arriving(Arriving)
    case agent(AgentItem)

    var id: String {
        switch self {
        case .received(let r): return "received/" + r.id
        // The same row before and after it is saved.
        case .arriving(let a): return "received/" + a.id
        case .agent(let i): return "agent/" + i.id
        }
    }

    var time: Date {
        switch self {
        case .received(let r): return r.time
        case .arriving(let a): return a.at
        case .agent(let i): return IDs.parseDate(i.msg.created) ?? .distantPast
        }
    }

    var isUnread: Bool {
        switch self {
        case .received(let r): return !r.read
        case .arriving(let a): return a.needsUser
        case .agent(let i): return i.msg.isUnread
        }
    }

    func matches(_ f: InboxFilter) -> Bool {
        switch self {
        case .received(let r): return f == .everything || f == (r.kind == .file ? .files : .text)
        case .arriving: return f == .everything || f == .files
        case .agent: return f == .everything || f == .agents
        }
    }

    /// It came from PC `pc`, or through it: a phone's file is fetched from the PC that holds it.
    func isFrom(_ pc: String) -> Bool {
        switch self {
        case .received(let r): return r.fromId == pc || r.file?.via == pc
        case .arriving(let a): return a.files.contains { $0.share.fromId == pc || $0.share.via == pc }
        case .agent(let i): return i.agentId == pc
        }
    }
}

/// Everything that came to this iPhone as one list: the open questions first, then the rest by day, newest first.
struct InboxList: Equatable {
    struct Day: Identifiable, Equatable {
        /// "2026-12-27".
        let id: String
        let label: String
        var entries: [InboxEntry]
    }

    var questions: [AgentItem] = []
    var days: [Day] = []
    /// Unread items and open questions.
    var unread = 0

    var isEmpty: Bool { questions.isEmpty && days.isEmpty }
    var entries: [InboxEntry] { days.flatMap(\.entries) }

    /// `pc`: only what that PC sent.
    init(received: [Received], files: [ArrivingFile], agents: [AgentItem], filter: InboxFilter = .everything, pc: String? = nil,
         now: Date, calendar: Calendar = .current) {
        let coming = Arriving.rows(files, saved: received)
        let shown = Set(coming.map(\.id))
        var rest = received.filter { !shown.contains($0.id) }.map(InboxEntry.received) + coming.map(InboxEntry.arriving)
        var open: [InboxEntry] = []
        for i in agents { if i.msg.canAnswer(now) { open.append(.agent(i)) } else { rest.append(.agent(i)) } }
        func keep(_ e: InboxEntry) -> Bool { e.matches(filter) && (pc.map(e.isFrom) ?? true) }
        // Dates are read from text for agents' messages: once each, not at every comparison.
        func sorted(_ list: [InboxEntry]) -> [(time: Date, entry: InboxEntry)] {
            list.filter(keep).map { ($0.time, $0) }.enumerated()
                .sorted { a, b in a.element.0 != b.element.0 ? a.element.0 > b.element.0 : a.offset < b.offset }
                .map { (time: $0.element.0, entry: $0.element.1) }
        }
        questions = sorted(open).compactMap { if case .agent(let i) = $0.entry { return i } else { return nil } }
        let today = Meetings.dayString(now, calendar: calendar)
        for (time, e) in sorted(rest) {
            let day = Meetings.dayString(time, calendar: calendar)
            if days.last?.id != day {
                days.append(Day(id: day, label: time == .distantPast ? "Undated" : Meetings.dayLabel(day, today: today), entries: []))
            }
            days[days.count - 1].entries.append(e)
            if e.isUnread { unread += 1 }
        }
        unread += questions.count
    }
}
