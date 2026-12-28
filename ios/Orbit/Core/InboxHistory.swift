// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// A received file's place on this iPhone.
struct SavedFile: Codable, Equatable {
    /// Under Orbithread's folder in Files, because iOS moves that folder with an update of the app. A folder send: its folder.
    var path: String
    var size: Int64
    /// The PC it was fetched from.
    var via: String
    /// A folder send: how many of its files are saved. Nil for one file.
    var files: Int? = nil

    var isFolder: Bool { files != nil }
}

/// What PCs sent this iPhone in the last 30 days, newest first, and what was already dealt with. The PCs don't have
/// these any more once this iPhone read them, so this is the only list. A secret is only ever in memory.
struct InboxHistory: Equatable {
    static let keepFor: TimeInterval = 30 * 24 * 3600
    /// A code is worth nothing the next day.
    static let keepSecretFor: TimeInterval = 24 * 3600
    static let maxItems = 500
    /// Of text in all items together.
    static let maxBytes = 2 << 20
    static let maxKnown = 2000

    private(set) var items: [Received] = []
    /// Message ids that must not show again (shown, deleted, or a file being fetched), and when they came, in seconds
    /// since 1970: several PCs may deliver the same message.
    private var known: [String: Int] = [:]
    /// The PC removes messages on read. Save the reference and its handled ID in the same atomic Inbox write.
    private(set) var pendingShots: [SharedPicture] = []

    mutating func queueShot(_ shot: SharedPicture, now: Date) {
        guard shot.screenshot, !has(shot.msg.id), shot.enabled, !shot.expired(now) else { return }
        pendingShots.append(shot)
        handled(shot.msg.id, now: now)
    }

    mutating func finishShot(_ id: String) {
        pendingShots.removeAll { $0.msg.id == id }
    }

    mutating func clearShots() { pendingShots.removeAll() }

    func has(_ id: String) -> Bool { known[id] != nil || items.contains { $0.id == id } }

    mutating func add(_ r: Received, now: Date) {
        guard !has(r.id) else { return }
        items.insert(r, at: 0)
        // A secret isn't on disk, so after a restart the next PC that delivers it must be allowed to.
        if !r.sensitive { handled(r.id, now: now) }
        trim(now)
    }

    /// `id` was dealt with without an item in the list.
    mutating func handled(_ id: String, now: Date) {
        known[id] = Int(now.timeIntervalSince1970)
        if known.count > Self.maxKnown {
            // A tenth more than needed, so a big folder doesn't sort them for each of its files.
            let oldest = known.sorted { $0.value < $1.value }.prefix(known.count - Self.maxKnown * 9 / 10)
            for (id, _) in oldest { known[id] = nil }
        }
    }

    mutating func setRead(_ id: String, _ read: Bool = true) {
        if let i = items.firstIndex(where: { $0.id == id }), items[i].read != read { items[i].read = read }
    }

    mutating func markAllRead() {
        for i in items.indices where !items[i].read { items[i].read = true }
    }

    mutating func remove(_ id: String, now: Date) {
        items.removeAll { $0.id == id }
        handled(id, now: now)
    }

    /// `pc` was removed from this iPhone: what it sent goes, also what came through it (InboxEntry.isFrom).
    mutating func removeAll(from pc: String) {
        items.removeAll { InboxEntry.received($0).isFrom(pc) }
        pendingShots.removeAll { $0.file.via == pc }
    }

    // MARK: files

    /// The row of folder send `batch`.
    static func folderId(_ batch: String) -> String { "folder:" + batch }
    private static func refusedId(_ batch: String) -> String { "refused:" + batch }

    /// File `s` was saved at `path`. A folder send's files share one item.
    mutating func saved(_ s: IncomingShare, path: String, now: Date) {
        guard let batch = s.batch, s.folder != nil else {
            handled(s.id, now: now)
            guard !items.contains(where: { $0.id == s.id }) else { return }
            let name = path.split(separator: "/").last.map(String.init) ?? s.name // " (1)" when the name was taken
            items.insert(Received(id: s.id, kind: .file, from: s.from, title: name, text: "", sensitive: false, time: now,
                                  fromId: s.fromId, file: SavedFile(path: path, size: s.size, via: s.via)), at: 0)
            return trim(now)
        }
        let id = Self.folderId(batch)
        if let i = items.firstIndex(where: { $0.id == id }) {
            var r = items.remove(at: i)
            if var f = r.file {
                f.size += s.size
                f.files = (f.files ?? 0) + 1
                r.file = f
            }
            r.time = now
            items.insert(r, at: 0)
        } else if known[id] == nil { // else it was deleted from the list while its last files were still coming
            let folder = path.split(separator: "/").first.map(String.init) ?? path
            handled(id, now: now)
            items.insert(Received(id: id, kind: .file, from: s.from, title: folder, text: "", sensitive: false, time: now,
                                  fromId: s.fromId, file: SavedFile(path: folder, size: s.size, via: s.via, files: 1)), at: 0)
            trim(now)
        }
    }

    /// The user doesn't want folder send `batch`: its files still to be announced don't bring it back.
    mutating func refuse(_ batch: String, now: Date) { handled(Self.refusedId(batch), now: now) }

    func refused(_ s: IncomingShare) -> Bool { s.batch.map { known[Self.refusedId($0)] != nil } ?? false }

    // MARK: limits

    /// Drops what is too old, then the oldest until the rest fits.
    mutating func trim(_ now: Date) {
        if !pendingShots.isEmpty {
            if SharedPicture.shotsOn { pendingShots.removeAll { $0.expired(now) } } else { clearShots() }
        }
        items.removeAll { now.timeIntervalSince($0.time) >= ($0.sensitive ? Self.keepSecretFor : Self.keepFor) }
        let oldest = Int(now.addingTimeInterval(-Self.keepFor).timeIntervalSince1970)
        if known.values.contains(where: { $0 <= oldest }) { known = known.filter { $0.value > oldest } }
        if items.count > Self.maxItems { items.removeLast(items.count - Self.maxItems) }
        var bytes = items.reduce(0) { $0 + $1.text.utf8.count }
        while bytes > Self.maxBytes, items.count > 1 { bytes -= items.removeLast().text.utf8.count }
    }

    // MARK: stored

    private struct Stored: Codable {
        var version = 2
        var items: [Received]
        var known: [String: Int]
        var pendingShots: [SharedPicture]?
    }

    private struct StoredShots: Decodable {
        var pendingShots: Lenient<SharedPicture>
    }

    private struct StoredItems: Decodable {
        var items: Lenient<Received>
    }

    private struct StoredKnown: Decodable {
        var known: [String: Int]
    }

    /// What is written for the next start: nothing secret.
    func data() throws -> Data {
        try JSONEncoder().encode(Stored(items: items.filter { !$0.sensitive }, known: known,
                                        pendingShots: pendingShots.isEmpty ? nil : pendingShots))
    }

    /// The stored list, item by item: one that can't be read doesn't take the others with it. Before version 2 the file
    /// was a plain list of the items not acted on yet, so they are unread.
    init(stored: Data, now: Date) {
        let d = JSONDecoder()
        if let s = try? d.decode(StoredItems.self, from: stored) {
            items = s.items.items
            known = (try? d.decode(StoredKnown.self, from: stored))?.known ?? [:]
            pendingShots = (try? d.decode(StoredShots.self, from: stored))?.pendingShots.items ?? []
        } else {
            items = (try? d.decode(Lenient<Received>.self, from: stored))?.items ?? []
        }
        items.removeAll(where: \.sensitive)
        for i in items where known[i.id] == nil { known[i.id] = Int(i.time.timeIntervalSince1970) }
        trim(now)
    }

    init() {}

    /// Adds a list that could only be read after items had already arrived (the iPhone was still locked).
    mutating func merge(_ stored: InboxHistory, now: Date) {
        items += stored.items.filter { !has($0.id) }
        pendingShots += stored.pendingShots.filter { !has($0.msg.id) }
        known.merge(stored.known) { max($0, $1) }
        trim(now)
    }
}
