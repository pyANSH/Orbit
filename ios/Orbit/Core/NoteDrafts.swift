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
    let file: URL

    static let shared = NoteDrafts(file: FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("note-drafts.json"))

    func all() throws -> [NoteDraft] {
        do { return try JSONDecoder().decode([NoteDraft].self, from: Data(contentsOf: file)) }
        catch let error as CocoaError where error.code == .fileReadNoSuchFile { return [] }
    }

    private func write(_ list: [NoteDraft]) throws {
        try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
        try JSONEncoder().encode(list).write(to: file, options: VaultDisk.protection)
    }

    func draft(_ path: String) -> NoteDraft? { try? all().first { $0.path == path } }

    func put(_ d: NoteDraft) throws { try write([d] + all().filter { $0.path != d.path }) }

    func remove(_ path: String) {
        guard let list = try? all() else { return }
        guard list.contains(where: { $0.path == path }) else { return }
        try? write(list.filter { $0.path != path })
    }

    func move(from: String, to: String) {
        guard var d = draft(from), draft(to) == nil else { return }
        d.path = to
        try? write([d] + all().filter { $0.path != from && $0.path != to })
    }
}
