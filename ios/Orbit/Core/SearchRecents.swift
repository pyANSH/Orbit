// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// What was opened or run last, newest first: ids and paths only, no names, note text or other content. What each one is
/// called, and whether it is still there, is looked up when it shows.
struct SearchRecents: Equatable {
    static let keep = 30
    static let keepFor: TimeInterval = 30 * 24 * 3600

    private struct Entry: Codable, Equatable {
        var target: SearchTarget
        var at: Date
    }

    private var entries: [Entry] = []

    init() {}

    /// One entry that can't be read (a newer version's) doesn't take the others with it.
    init(stored: Data, now: Date) {
        entries = (try? JSONDecoder().decode(Lenient<Entry>.self, from: stored))?.items ?? []
        trim(now)
    }

    func data() throws -> Data { try JSONEncoder().encode(entries) }

    var targets: [SearchTarget] { entries.map(\.target) }

    /// The devices of those, the one used last first.
    var devices: [String] {
        var out: [String] = []
        for case let d? in targets.map(\.device) where !out.contains(d) { out.append(d) }
        return out
    }

    mutating func add(_ t: SearchTarget, now: Date) {
        entries.removeAll { $0.target == t }
        entries.insert(Entry(target: t, at: now), at: 0)
        trim(now)
    }

    mutating func clear() { entries = [] }

    private mutating func trim(_ now: Date) {
        entries.removeAll { now.timeIntervalSince($0.at) >= Self.keepFor }
        entries = Array(entries.prefix(Self.keep))
    }
}
