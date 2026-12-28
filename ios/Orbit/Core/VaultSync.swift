// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// A saved edit and its base travel together, even if the app closes partway through a sync.
struct VaultRecord: Codable {
    var id = UUID()
    var note: VaultNote
    var peers: Set<String>
    var source: String?
    var base: String?
    var ticks: [Checklist.Step] = []

    var pending: Bool { base != nil }

    var entry: VaultEntry {
        VaultEntry(path: note.path, kind: "note", checklist: Checklist(note.text)?.info, size: note.size,
                   mtime: note.mtime, title: note.displayTitle, tags: note.tags)
    }

    func editing(_ text: String, tick: Checklist.Step? = nil, now: Date, paired: Set<String>) throws -> Self {
        guard let hash = base ?? note.hash, !hash.isEmpty, !paired.isEmpty else { throw VaultSync.changed }
        guard text.utf8.count <= Vault.maxNote else {
            throw APIError(message: "Notes can be up to 4 MB. Shorten this note before saving.", kind: .badAnswer)
        }
        var next = self
        if !pending { next.peers = paired }
        next.base = hash
        if let tick, !pending || !ticks.isEmpty {
            next.ticks.append(tick)
        } else {
            next.ticks = []
        }
        next.note.content = text
        next.note.hash = "local-" + UUID().uuidString
        next.note.mtime = Int64(now.timeIntervalSince1970 * 1000)
        next.note.size = Int64(text.utf8.count)
        next.note.props = nil
        next.note.propOrder = nil
        let body = Markdown.body(text)
        next.note.title = body.split(separator: "\n").first(where: { $0.hasPrefix("# ") }).map { String($0.dropFirst(2)) }
        next.note.tags = text.split(whereSeparator: \.isWhitespace).compactMap {
            $0.hasPrefix("#") && $0.count > 1 ? String($0.dropFirst()) : nil
        }
        return next
    }

    func copy(to path: String) -> Self {
        var copy = self
        copy.note.path = path
        copy.note.hash = "local-" + UUID().uuidString
        copy.note.backlinks = nil
        if let checklist = Checklist(note.text), let kept = checklist.applying(.keep(0)) {
            copy.note.content = kept
            copy.note.size = Int64(kept.utf8.count)
        }
        copy.base = Vault.ifNew
        copy.ticks = []
        return copy
    }
}

enum VaultSync {
    static let changed = APIError(message: "The note changed. Open it again or save a separate copy.", kind: .http(409))

    enum Resolution {
        case accepted(VaultNote)
        case reapply(VaultRecord)
        case copy
    }

    /// A 409 may be the answer to an edit whose first acknowledgement was lost.
    static func conflict(_ edit: VaultRecord, remote: VaultNote?, now: Date) -> Resolution {
        guard let remote, let text = remote.content, let hash = remote.hash, !hash.isEmpty,
              remote.path == edit.note.path else { return .copy }
        if text.utf8.elementsEqual(edit.note.text.utf8) { return .accepted(remote) }
        guard !edit.ticks.isEmpty else { return .copy }
        var merged = text
        for step in edit.ticks {
            guard let checklist = Checklist(merged), !checklist.info.expired(now),
                  let result = checklist.applying(.tick(step), rebasing: true) else { return .copy }
            merged = result
        }
        if merged == text { return .accepted(remote) }
        var next = edit
        next.base = hash
        next.note = remote
        next.note.content = merged
        next.note.size = Int64(merged.utf8.count)
        next.note.hash = "local-" + UUID().uuidString
        return .reapply(next)
    }

    /// Only a confirmed write can advance the base of a second edit made while the first was in flight.
    static func settled(_ sent: VaultRecord, latest: VaultRecord, answer: VaultNote, peer: String) -> VaultRecord? {
        guard sent.id == latest.id, sent.base == latest.base, sent.note.path == latest.note.path,
              latest.pending, answer.path == sent.note.path, let hash = answer.hash, !hash.isEmpty,
              let text = answer.content, text.utf8.elementsEqual(sent.note.text.utf8) else { return nil }
        var out = latest
        out.source = peer
        if latest.note.hash == sent.note.hash {
            out.note = answer
            out.base = nil
            out.ticks = []
        } else {
            out.base = hash
            if out.ticks.starts(with: sent.ticks) { out.ticks.removeFirst(sent.ticks.count) }
        }
        return out
    }

    struct Plan: Equatable {
        var fetch: [String] = []
        var drop: [String] = []
    }

    static func plan(local: [String: VaultSlot], remote: [VaultEntry], peer: String, complete: Bool) -> Plan {
        var result = Plan()
        var paths = Set<String>()
        for item in remote where item.isNote && paths.insert(item.path).inserted {
            let cached = local[item.path]
            if cached?.pending == true { continue }
            if cached == nil || cached?.source != peer || item.mtime == nil ||
                cached?.entry.mtime != item.mtime || cached?.entry.size != (item.size ?? 0) {
                result.fetch.append(item.path)
            }
        }
        // An old PC, a partial decode or a lagging second PC must not evict the only known copy.
        if complete {
            result.drop = local.compactMap { path, item in
                !item.pending && item.source == peer && !paths.contains(path) ? path : nil
            }.sorted()
        }
        return result
    }

    static func order(_ ids: [String], selected: String?, pending: [Set<String>]) -> [String] {
        let preferred = ids.filter { $0 == selected } + ids.filter { $0 != selected }
        let eligible = Set(pending.flatMap { $0 })
        return preferred.filter(eligible.contains) + preferred.filter { !eligible.contains($0) }
    }

    static func copyPath(_ path: String, occupied: Set<String>) -> String {
        var n = 1
        while occupied.contains(Vault.copyPath(path, n)) { n += 1 }
        return Vault.copyPath(path, n)
    }
}

/// Keep only metadata in memory between searches.
struct VaultSlot {
    let id: UUID
    let entry: VaultEntry
    let peers: Set<String>
    let source: String?
    let version: String?
    let pending: Bool

    init(_ record: VaultRecord) {
        id = record.id
        entry = record.entry
        peers = record.peers
        source = record.source
        version = record.note.hash
        pending = record.pending
    }
}

struct VaultDisk {
    static let shared = VaultDisk(root: NoteDrafts.shared.file.deletingLastPathComponent()
        .appendingPathComponent("Notes", isDirectory: true))
    let root: URL

    /// Pairing the same device again does not authorize an earlier queue.
    static func peer(_ id: String) -> String {
        id + "/" + (UserDefaults.standard.string(forKey: "notes.pair." + id) ?? "")
    }

    static func retire(_ id: String) {
        UserDefaults.standard.set(UUID().uuidString, forKey: "notes.pair." + id)
    }

    struct Snapshot: Codable {
        let peer: String
        let entries: [VaultEntry]
    }

    struct Index {
        var slots = [String: VaultSlot]()
        var detached = [VaultSlot]()
        var entries = [VaultEntry]()
    }

    func index(paired: Set<String>) async throws -> Index {
        var index = Index()
        guard FileManager.default.fileExists(atPath: root.path) else { return index }
        for file in try FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: nil) {
            try Task.checkCancellation()
            if file.lastPathComponent == "tree.json" {
                let tree = try JSONDecoder().decode(Snapshot.self, from: Data(contentsOf: file))
                if paired.contains(tree.peer) { index.entries = tree.entries }
                else { try? FileManager.default.removeItem(at: file) }
                continue
            }
            guard let id = UUID(uuidString: file.lastPathComponent) else { continue }
            let slot = VaultSlot(try read(id))
            if slot.peers.isDisjoint(with: paired) {
                if slot.pending { index.detached.append(slot) }
                else { try? remove(id) }
                continue
            }
            guard index.slots[slot.entry.path] == nil else { throw CocoaError(.fileReadCorruptFile) }
            index.slots[slot.entry.path] = slot
        }
        return index
    }

    func read(_ id: UUID) throws -> VaultRecord {
        let data = try Data(contentsOf: root.appendingPathComponent(id.uuidString))
        let record = try JSONDecoder().decode(VaultRecord.self, from: data)
        guard record.id == id, record.note.content != nil else { throw CocoaError(.fileReadCorruptFile) }
        return record
    }

    func save(_ record: VaultRecord) throws {
        try write(record, name: record.id.uuidString)
    }

    func save(_ snapshot: Snapshot) throws {
        try write(snapshot, name: "tree.json")
    }

    private func write<T: Encodable>(_ value: T, name: String) throws {
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        #if os(iOS)
        var url = root
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try url.setResourceValues(values)
        #endif
        try JSONEncoder().encode(value).write(to: root.appendingPathComponent(name), options: Self.protection)
    }

    static var protection: Data.WritingOptions {
        #if os(iOS)
        [.atomic, .completeFileProtection]
        #else
        .atomic
        #endif
    }

    func remove(_ id: UUID) throws {
        try FileManager.default.removeItem(at: root.appendingPathComponent(id.uuidString))
    }
}
