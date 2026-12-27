// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// Files to and from PCs (PROTOCOL 10 `share` kind file, 43): the wire models and the rules that need no UIKit.
// The iPhone sends a file in parts into a resumable upload on the PC it goes to, then a `share` message names it;
// it receives a file by fetching it from the PC that holds it (`via`) in ranges, so a dropped connection goes on
// from the bytes it has.

/// `POST /api/uploads`.
struct UploadCreate: Codable {
    var name: String
    var size: Int64
    var to: String?
}

/// An upload's state on the PC (`POST /api/uploads`, `GET` / `PUT /api/uploads/{id}`).
struct UploadSession: Codable {
    var uploadId: String
    var offset: Int64
    var size: Int64
    var fileId: String?
}

/// `POST /api/uploads/{id}/done`.
struct UploadDone: Codable {
    var sha256: String?
}

/// A finished upload (`FileInfo`, PROTOCOL 10 and 43).
struct UploadedFile: Codable {
    var fileId: String
    var name: String
    var size: Int64
    var sha256: String?
}

struct SHA256Reply: Codable {
    var sha256: String
}

/// A file a PC sent this iPhone: a `share` message of kind file.
struct IncomingShare: Codable, Equatable, Identifiable {
    /// The message's id (several PCs may deliver the same one).
    var id: String
    var from: String
    var fromId: String?
    var name: String
    var size: Int64
    var fileId: String
    /// The paired PC that holds the file.
    var via: String
    var sha256: String?
    var folder: String?
    var rel: String?
    var batch: String?
    var count: Int?
    var total: Int64?

    /// A file message this iPhone can fetch, or nil: no or a malformed id, no PC, a size over 8 GB.
    static func parse(_ m: Msg) -> IncomingShare? {
        guard m.type == "share", let b = m.body, b.kind == "file",
              let fileId = b.fileId, Transfers.validFileId(fileId),
              let via = b.via, PairLink.validID(via),
              case let size = b.size ?? 0, // PCs leave a size of 0 out: an empty file
              size >= 0, size <= Transfers.maxFile else { return nil }
        let name = Transfers.safeFileName(b.name ?? "")
        let from = m.fromName?.isEmpty == false ? m.fromName! : "Your PC"
        return IncomingShare(id: m.id, from: from, fromId: m.from, name: name, size: size, fileId: fileId, via: via,
                             sha256: Transfers.validSHA(b.sha256) ? b.sha256 : nil,
                             folder: b.folder, rel: b.rel, batch: b.batch, count: b.count, total: b.total)
    }
}

/// A file this iPhone hasn't saved yet, kept for the next start: whether it still needs the user's Save, and when it came.
struct PendingShare: Codable, Equatable {
    var share: IncomingShare
    var approved: Bool
    var at: Date

    /// Those worth trying again: PCs and this iPhone keep a transfer's bytes for a day.
    static func current(_ list: [PendingShare], now: Date) -> [PendingShare] {
        list.filter { now.timeIntervalSince($0.at) < Transfers.keepPart }
    }
}

enum Transfers {
    /// The PCs' limit per file (PROTOCOL 43).
    static let maxFile: Int64 = 8 << 30
    /// Tries of one transfer before it gives up (a drop, Tailscale reconnecting…).
    static let maxTries = 8
    /// A file up to this size is saved without asking (larger ones wait for Save, as on Android).
    static let autoSaveBytes: Int64 = 25 << 20
    /// A folder send with more files than this, or more bytes than `folderAskBytes`, waits for one Save.
    static let folderAskFiles = 50
    static let folderAskBytes: Int64 = 200 << 20
    /// Room a download needs beyond its own bytes.
    static let spareBytes: Int64 = 256 << 20
    /// Partial downloads older than this are thrown away.
    static let keepPart: TimeInterval = 24 * 3600
    /// Part sizes: the first, the smallest and the largest. Each part is one request, which must finish within the
    /// connection's 20 s, so parts grow and shrink with the speed measured (about 5 s each).
    static let firstPart = 1 << 20
    static let minPart = 256 << 10
    static let maxPart = 16 << 20

    /// Wait before try `n` (1, 2…): 2, 4, 8 … 60 s.
    static func backoff(_ n: Int) -> TimeInterval {
        min(60, 2 * pow(2, Double(min(max(n - 1, 0), 5))))
    }

    /// The next part's size after `bytes` took `seconds`: aimed at 5 s, at most double or half the last one.
    static func nextPart(after bytes: Int, seconds: TimeInterval) -> Int {
        guard bytes > 0 else { return firstPart }
        let rate = Double(bytes) / max(seconds, 0.05)
        let want = Int(rate * 5)
        return min(maxPart, max(minPart, min(bytes * 2, max(bytes / 2, want))))
    }

    static func validSHA(_ s: String?) -> Bool {
        guard let s, s.count == 64 else { return false }
        return s.allSatisfy { ("0"..."9").contains($0) || ("a"..."f").contains($0) }
    }

    /// File ids are 16 lowercase hex (PROTOCOL 10).
    static func validFileId(_ s: String) -> Bool {
        s.count == 16 && s.allSatisfy { ("0"..."9").contains($0) || ("a"..."f").contains($0) }
    }

    /// A received file's name made safe to save: no folders, control, format (bidi) or reserved characters, no
    /// leading dots, at most 200 characters; "file" when nothing is left.
    static func safeFileName(_ name: String) -> String {
        let base = name.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? ""
        var out = ""
        for u in base.unicodeScalars {
            let cat = u.properties.generalCategory
            if cat == .control || cat == .format { continue }
            out.unicodeScalars.append(":<>\"|?*".unicodeScalars.contains(u) ? "_" : u)
        }
        out = out.trimmingCharacters(in: .whitespaces)
        while out.hasPrefix(".") { out.removeFirst() }
        out = out.trimmingCharacters(in: .whitespaces)
        if out.count > 200 {
            let (stem, ext) = splitExt(out)
            out = ext.isEmpty || ext.count > 16 ? String(out.prefix(200)) : String(stem.prefix(199 - ext.count)) + "." + ext
        }
        return out.isEmpty ? "file" : out
    }

    /// A folder name made safe: no separators, control, format or reserved characters, no leading or trailing dots.
    static func safeDir(_ name: String) -> String? {
        var out = ""
        for u in name.unicodeScalars {
            let cat = u.properties.generalCategory
            if cat == .control || cat == .format || "<>:\"|?*/\\".unicodeScalars.contains(u) { continue }
            out.unicodeScalars.append(u)
        }
        out = out.trimmingCharacters(in: .whitespaces)
        while out.hasPrefix(".") || out.hasSuffix(".") {
            if out.hasPrefix(".") { out.removeFirst() }
            if out.hasSuffix(".") { out.removeLast() }
            out = out.trimmingCharacters(in: .whitespaces)
        }
        out = String(out.prefix(120))
        return out.isEmpty ? nil : out
    }

    /// The folders a file of a folder send goes into: `folder` then `rel`'s folders, each made a safe name; nil when
    /// `rel` isn't a plain relative path (empty, ".", ".." or blank parts, backslashes, NUL, deeper than 32 levels,
    /// over 1 KB): such a file is refused, not saved anywhere else. The file's own name (rel's last part) is left out.
    static func folderParts(folder: String?, rel: String?) -> [String]? {
        guard let folder, !folder.trimmingCharacters(in: .whitespaces).isEmpty, let rel, !rel.isEmpty,
              rel.utf8.count <= 1024, !rel.contains("\\"), !rel.contains("\u{0}") else { return nil }
        let parts = rel.components(separatedBy: "/")
        guard parts.count <= 32 else { return nil }
        for p in parts {
            let t = p.trimmingCharacters(in: CharacterSet(charactersIn: " ."))
            if p.isEmpty || p == "." || p == ".." || t.isEmpty { return nil }
        }
        var out: [String] = []
        for p in [folder] + parts.dropLast() {
            guard let d = safeDir(p) else { return nil }
            out.append(d)
        }
        return out
    }

    /// A folder send this big waits for the user's Save (one for the whole folder).
    static func folderNeedsSave(count: Int?, total: Int64?) -> Bool {
        (count ?? 0) > folderAskFiles || (total ?? 0) > folderAskBytes
    }

    /// `bytes` still to arrive fit in `free` bytes, with room to spare.
    static func fits(_ bytes: Int64, free: Int64) -> Bool {
        free >= max(bytes, 0) + spareBytes
    }

    /// The private partial file of `fileId` from PC `via` (the same share again resumes it); nil for bad ids.
    static func partName(via: String, fileId: String) -> String? {
        guard PairLink.validID(via), validFileId(fileId) else { return nil }
        return "\(via)-\(fileId).part"
    }

    /// `name`, or "name (1).ext", "name (2).ext" … the first that `taken` says is free.
    static func freeName(_ name: String, taken: (String) -> Bool) -> String {
        guard taken(name) else { return name }
        let (stem, ext) = splitExt(name)
        for n in 1...9999 {
            let candidate = ext.isEmpty ? "\(stem) (\(n))" : "\(stem) (\(n)).\(ext)"
            if !taken(candidate) { return candidate }
        }
        return "\(stem) (\(IDs.hex(4)))" + (ext.isEmpty ? "" : ".\(ext)")
    }

    /// "report.final.pdf" → ("report.final", "pdf"); a name without a dot, or only a leading one, has no extension.
    static func splitExt(_ name: String) -> (stem: String, ext: String) {
        guard let dot = name.lastIndex(of: "."), dot != name.startIndex else { return (name, "") }
        return (String(name[..<dot]), String(name[name.index(after: dot)...]))
    }

    /// The `Range` header for `length` bytes from `from` on.
    static func range(from: Int64, length: Int) -> String {
        "bytes=\(from)-\(from + Int64(length) - 1)"
    }

    /// What to say when a send or a fetch stopped.
    static func explain(_ error: Error, pc: String) -> String {
        guard let e = error as? APIError else { return error.localizedDescription }
        switch e.kind {
        case .http(404), .http(405): return "Update Orbithread on \(pc) to send files with this iPhone."
        case .http(410): return "The file changed or was removed on \(pc)."
        case .http(413): return "It's too big for \(pc) (8 GB at most, and room left on its disk)."
        case .http(422): return "It arrived damaged. Send it again."
        case .http(507): return "\(pc) doesn't have room for it."
        default: return e.message
        }
    }
}
