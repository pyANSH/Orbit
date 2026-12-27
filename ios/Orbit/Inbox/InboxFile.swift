// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Where the Inbox is kept on this iPhone: what the PCs sent (Core/InboxHistory.swift says what of it), and the newest
/// agents' messages. Readable only after the first unlock since a restart, like the pairings, and in no backup.
enum InboxFile {
    private static let folder = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
    private static let received = folder.appendingPathComponent("received.json")
    private static let messages = folder.appendingPathComponent("agent-messages.json")

    /// Nil: there is a history, but it can't be read now.
    static func load() -> InboxHistory? {
        do {
            return InboxHistory(stored: try Data(contentsOf: received), now: Date())
        } catch {
            return FileManager.default.fileExists(atPath: received.path) ? nil : InboxHistory()
        }
    }

    static func save(_ history: InboxHistory) { write(try? history.data(), to: received) }

    /// For the next start, until the first PC answers. Empty also when they can't be read: the PCs have them.
    static func loadMessages() -> [AgentItem] {
        (try? JSONDecoder().decode([AgentItem].self, from: Data(contentsOf: messages))) ?? []
    }

    static func save(messages items: [AgentItem]) { write(try? JSONEncoder().encode(items), to: messages) }

    private static func write(_ data: Data?, to file: URL) {
        try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        try? data?.write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
        // After every write: an atomic one puts a new file in its place.
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        var url = file
        try? url.setResourceValues(values)
    }
}
