// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Note edits that aren't on a PC yet, kept on this iPhone so they outlive a failed save, a conflict and iOS closing
/// Orbit. One per note: the text and the version (hash) it started from, so saving it later still notices that the
/// note changed elsewhere. Gone once it is saved or discarded.
struct NoteDraft: Codable, Equatable {
    var path: String
    var base: String
    var text: String
    var at: Date
}

struct NoteDrafts {
    static let keep = 50
    let file: URL

    static let shared = NoteDrafts(file: FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("note-drafts.json"))

    private func all() -> [NoteDraft] {
        (try? Data(contentsOf: file)).flatMap { try? JSONDecoder().decode([NoteDraft].self, from: $0) } ?? []
    }

    private func write(_ list: [NoteDraft]) throws {
        try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
        try JSONEncoder().encode(Array(list.prefix(Self.keep))).write(to: file, options: .atomic)
    }

    func draft(_ path: String) -> NoteDraft? { all().first { $0.path == path } }

    /// Newest first; the oldest go over `keep`.
    func put(_ d: NoteDraft) throws { try write([d] + all().filter { $0.path != d.path }) }

    func remove(_ path: String) {
        let list = all()
        guard list.contains(where: { $0.path == path }) else { return }
        try? write(list.filter { $0.path != path })
    }

    func move(from: String, to: String) {
        guard var d = draft(from) else { return }
        d.path = to
        try? write([d] + all().filter { $0.path != from && $0.path != to })
    }
}
