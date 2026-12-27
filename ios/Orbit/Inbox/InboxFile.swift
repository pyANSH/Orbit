// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Where the Inbox's history is kept on this iPhone (Core/InboxHistory.swift says what is in it): readable only after
/// the first unlock since a restart, like the pairings, and in no backup.
enum InboxFile {
    private static var file: URL {
        FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("received.json")
    }

    /// Nil: there is a history, but it can't be read now.
    static func load() -> InboxHistory? {
        do {
            return InboxHistory(stored: try Data(contentsOf: file), now: Date())
        } catch {
            return FileManager.default.fileExists(atPath: file.path) ? nil : InboxHistory()
        }
    }

    static func save(_ history: InboxHistory) {
        try? FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
        try? history.data().write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
        // After every write: an atomic one puts a new file in its place.
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        var url = file
        try? url.setResourceValues(values)
    }
}
