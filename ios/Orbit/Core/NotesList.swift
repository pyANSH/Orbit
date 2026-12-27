// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Notes and meetings in one list.
enum NotesList {
    enum Entry: Identifiable, Equatable {
        case note(VaultHit)
        case meeting(Meetings.Meeting)

        var id: String {
            switch self {
            case .note(let h): return h.path
            case .meeting(let m): return m.id
            }
        }

        /// Milliseconds since 1970.
        var changed: Int64 {
            switch self {
            case .note(let h): return h.mtime ?? 0
            case .meeting(let m): return m.mtime
            }
        }
    }

    /// Search hits as rows, in their order. A meeting's own files (its notes, its transcript) show as the meeting, once.
    static func entries(_ hits: [VaultHit], meetings: [Meetings.Meeting]) -> [Entry] {
        var out: [Entry] = []
        for h in hits {
            let e = Meetings.owner(of: h.path, in: meetings).map(Entry.meeting) ?? .note(h)
            if !out.contains(where: { $0.id == e.id }) { out.append(e) }
        }
        return out
    }

    /// The newest `limit` by last change, of the notes last changed and all meetings.
    static func recent(_ hits: [VaultHit], meetings: [Meetings.Meeting], limit: Int = 20) -> [Entry] {
        let notes = entries(hits, meetings: meetings).filter { if case .note = $0 { return true } else { return false } }
        return Array((notes + meetings.map(Entry.meeting)).enumerated().sorted { a, b in
            a.element.changed != b.element.changed ? a.element.changed > b.element.changed : a.offset < b.offset
        }.map(\.element).prefix(limit))
    }
}

extension Meetings {
    /// The meeting a file of the vault belongs to: its notes, or anything in its folder.
    static func owner(of path: String, in list: [Meeting]) -> Meeting? {
        guard path.hasPrefix(folder + "/") else { return nil }
        return list.first { m in m.notes == path || m.folder.map { path.hasPrefix($0 + "/") } ?? false }
    }
}
