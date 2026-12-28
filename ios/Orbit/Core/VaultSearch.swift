// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

struct VaultSearch {
    private var terms = [String]()
    private var tags = [String]()
    private var exclude = [String]()
    private var folders = [String]()

    init(_ text: String) {
        for (i, part) in text.lowercased().components(separatedBy: "\"").enumerated() {
            if !i.isMultiple(of: 2) {
                if !part.isEmpty { terms.append(part) }
                continue
            }
            for token in part.split(whereSeparator: \.isWhitespace) {
                if token.hasPrefix("tag:") || token.hasPrefix("#") {
                    tags.append(token.dropFirst(token.hasPrefix("#") ? 1 : 4).trimmingCharacters(in: CharacterSet(charactersIn: "#/")))
                } else if token.hasPrefix("in:") || token.hasPrefix("path:") {
                    folders.append(token.dropFirst(token.hasPrefix("in:") ? 3 : 5).trimmingCharacters(in: CharacterSet(charactersIn: "/")))
                } else if token.hasPrefix("-") {
                    exclude.append(String(token.dropFirst()))
                } else {
                    terms.append(String(token))
                }
            }
        }
    }

    func hit(_ entry: VaultEntry, text: String) -> VaultHit? {
        let parent = "/" + entry.parent.lowercased() + "/"
        let keys = (entry.tags ?? []).map { $0.lowercased() }
        guard folders.allSatisfy({ parent.contains("/" + $0 + "/") }),
              tags.allSatisfy({ tag in keys.contains { $0 == tag || $0.hasPrefix(tag + "/") } }) else { return nil }
        let name = (entry.label + " " + entry.name).lowercased()
        let body = text.lowercased()
        guard !exclude.contains(where: { name.contains($0) || body.contains($0) }) else { return nil }
        var score = 0.0
        for term in terms {
            if name.contains(term) { score += 10 }
            else if keys.contains(where: { $0.hasPrefix(term) }) { score += 5 }
            else if body.contains(term) { score += 1 }
            else { return nil }
        }
        let match = terms.first.flatMap { text.range(of: $0, options: .caseInsensitive)?.lowerBound }
        let start = match.flatMap { text.index($0, offsetBy: -50, limitedBy: text.startIndex) } ?? text.startIndex
        return VaultHit(path: entry.path, kind: entry.kind, title: entry.label, score: score,
                        snippet: String(text[start...].prefix(140)), tags: entry.tags, mtime: entry.mtime)
    }

    func search(_ entries: [VaultEntry], slots: [String: VaultSlot], disk: VaultDisk, limit: Int) async throws -> [VaultHit] {
        var hits = [VaultHit]()
        for entry in entries where !entry.isFolder {
            try Task.checkCancellation()
            let text = try slots[entry.path].map { try disk.read($0.id).note.text } ?? ""
            if let hit = hit(entry, text: text) { hits.append(hit) }
        }
        return Array(hits.sorted { a, b in
            if a.score != b.score { return (a.score ?? 0) > (b.score ?? 0) }
            return (a.mtime ?? 0) > (b.mtime ?? 0)
        }.prefix(limit))
    }
}

extension VaultSync {
    static func entries(_ tree: [VaultEntry], slots: [String: VaultSlot], now: Date) -> [VaultEntry] {
        var entries = Dictionary(tree.map { ($0.path, $0) }, uniquingKeysWith: { a, _ in a })
        for (path, slot) in slots where slot.pending || entries[path] == nil {
            entries[path] = slot.entry
            var folder = slot.entry.parent
            while !folder.isEmpty && entries[folder] == nil {
                let entry = VaultEntry(path: folder, kind: "folder")
                entries[folder] = entry
                folder = entry.parent
            }
        }
        return entries.values.filter { $0.checklist?.expired(now) != true || slots[$0.path]?.pending == true }
    }

    static func recent(_ entries: [VaultEntry]) -> [VaultHit] {
        entries.filter { !$0.isFolder && $0.checklist == nil }.sorted { ($0.mtime ?? 0) > ($1.mtime ?? 0) }
            .prefix(20).map { VaultHit(path: $0.path, kind: $0.kind, title: $0.label, tags: $0.tags, mtime: $0.mtime) }
    }
}

extension Vault {
    static func notesMatching(_ query: String, in notes: [VaultEntry]) -> [VaultEntry] {
        let text = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return notes }
        return notes.filter { $0.label.localizedStandardContains(text) || $0.path.localizedStandardContains(text) }
    }
}
