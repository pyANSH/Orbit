// SPDX-License-Identifier: GPL-3.0-or-later
import CryptoKit
import ImageIO
import QuickLook
import SwiftUI
import UIKit

/// Pictures written in a note (docs/NOTES.md 1 and 4). The bytes come from the PC with the vault's file route
/// (GET /api/vault/file, the same as opening a file) and stay in a small cache (Caches/vault-pictures, 64 MB), so a
/// picture read once shows at once next time. Decoded off the main thread at the size shown.
@MainActor
enum NotePictures {
    enum Result {
        case ok(UIImage)
        /// The PC isn't in reach and the picture isn't on this iPhone.
        case away
        case failed
    }

    /// Bigger pictures aren't fetched (one is a file to open, not a picture in a note).
    static let maxBytes = 40 << 20
    private static let budget: Int64 = 64 << 20
    /// The longest side a picture in the text column is decoded at; full screen opens the file itself.
    static let tallest: CGFloat = 480
    private static let memory: NSCache<NSString, UIImage> = {
        let c = NSCache<NSString, UIImage>()
        c.totalCostLimit = 32 << 20
        return c
    }()
    private static var running: [String: Task<URL, Error>] = [:]
    /// Width ÷ height of the pictures seen, so the placeholder has the right shape on the way back.
    private(set) static var ratios: [String: CGFloat] = [:]

    private static var dir: URL {
        FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("vault-pictures", isDirectory: true)
    }

    /// The cache file of a vault path: its hash, then its version (time and size) when known, then its extension.
    private static func key(_ path: String) -> String {
        String(SHA256.hash(data: Data(path.utf8)).map { String(format: "%02x", $0) }.joined().prefix(32))
    }

    private static func cached(_ path: String, entry: VaultEntry?) -> URL? {
        let k = key(path) + "-"
        let names = (try? FileManager.default.contentsOfDirectory(atPath: dir.path)) ?? []
        let mine = names.filter { $0.hasPrefix(k) && !$0.hasSuffix(".part") }
        if let entry {
            let exact = name(path, entry: entry)
            return mine.contains(exact) ? dir.appendingPathComponent(exact) : nil
        }
        return mine.first.map { dir.appendingPathComponent($0) } // the PC's list isn't here: what was seen last
    }

    private static func name(_ path: String, entry: VaultEntry?) -> String {
        let ext = path.split(separator: ".").last.map { $0.lowercased() } ?? "img"
        return "\(key(path))-\(entry?.mtime ?? 0)-\(entry?.size ?? 0).\(ext)"
    }

    /// The picture at `path`, at most `width` points wide (and `tallest` tall), for a screen of `scale`.
    static func load(_ path: String, model: NotesModel, width: CGFloat, scale: CGFloat) async -> Result {
        let entry = model.entries.first { $0.path == path }
        let file: URL
        do {
            file = try await self.file(path, entry: entry, model: model)
        } catch let e as APIError {
            switch e.kind {
            case .unreachable, .tailscaleOff, .dropped, .badAddress: return .away
            default: return .failed
            }
        } catch {
            return .failed
        }
        let mkey = "\(file.lastPathComponent)|\(Int(width))|\(scale)" as NSString
        if let img = memory.object(forKey: mkey) { return .ok(img) }
        let tallest = self.tallest
        guard let decoded = await Task.detached(priority: .userInitiated, operation: {
            decode(file, width: width, tallest: tallest, scale: scale)
        }).value else {
            try? FileManager.default.removeItem(at: file) // not a picture after all: fetch it again next time
            return .failed
        }
        let img = decoded.image
        ratios[path] = decoded.ratio
        memory.setObject(img, forKey: mkey, cost: Int(img.size.width * img.size.height * scale * scale * 4))
        return .ok(img)
    }

    /// A copy of the picture's file to open full screen, under its own name (Quick Look shows it).
    static func openable(_ path: String, model: NotesModel) async -> URL? {
        let entry = model.entries.first { $0.path == path }
        guard let file = try? await self.file(path, entry: entry, model: model) else { return nil }
        let out = FileManager.default.temporaryDirectory.appendingPathComponent("notes-pictures", isDirectory: true)
        try? FileManager.default.removeItem(at: out) // one at a time; nothing kept
        try? FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
        let dest = out.appendingPathComponent(Transfers.safeFileName(path.split(separator: "/").last.map(String.init) ?? path))
        return (try? FileManager.default.copyItem(at: file, to: dest)) != nil ? dest : nil
    }

    /// The picture's file on this iPhone: the cached copy, else fetched from the PC (once, however many ask).
    private static func file(_ path: String, entry: VaultEntry?, model: NotesModel) async throws -> URL {
        if let f = cached(path, entry: entry) { return f }
        let k = name(path, entry: entry)
        if let t = running[k] { return try await t.value }
        let t = Task { try await fetch(path, entry: entry, model: model) }
        running[k] = t
        defer { running[k] = nil }
        return try await t.value
    }

    private static func fetch(_ path: String, entry: VaultEntry?, model: NotesModel) async throws -> URL {
        let c = try model.client()
        let fm = FileManager.default
        try fm.createDirectory(at: dir, withIntermediateDirectories: true)
        let dest = dir.appendingPathComponent(name(path, entry: entry))
        let part = dest.appendingPathExtension("part")
        try? fm.removeItem(at: part)
        if let size = entry?.size {
            guard size <= maxBytes else { throw APIError(message: "Too big to show", kind: .badAnswer) }
            try await Ranged.fetch(into: part, size: size, fetch: { from, n in
                try await c.vaultFileRange(path, from: from, length: n)
            }, progress: { _ in })
        } else {
            // Not in the PC's list (yet): one request, as much as a picture may be.
            let d = try await c.vaultFileRange(path, from: 0, length: maxBytes)
            guard d.count < maxBytes else { throw APIError(message: "Too big to show", kind: .badAnswer) }
            try d.write(to: part)
        }
        // Older versions of this picture go; then the oldest pictures, until the cache fits its budget.
        let k = key(path) + "-"
        for n in (try? fm.contentsOfDirectory(atPath: dir.path)) ?? [] where n.hasPrefix(k) && n != part.lastPathComponent {
            try? fm.removeItem(at: dir.appendingPathComponent(n))
        }
        try fm.moveItem(at: part, to: dest)
        trim(keeping: dest)
        return dest
    }

    private static func trim(keeping: URL) {
        let fm = FileManager.default
        let keys: [URLResourceKey] = [.fileSizeKey, .contentAccessDateKey]
        guard var files = try? fm.contentsOfDirectory(at: dir, includingPropertiesForKeys: keys) else { return }
        func info(_ u: URL) -> (Int64, Date) {
            let v = try? u.resourceValues(forKeys: Set(keys))
            return (Int64(v?.fileSize ?? 0), v?.contentAccessDate ?? .distantPast)
        }
        var total = files.reduce(Int64(0)) { $0 + info($1).0 }
        files.sort { info($0).1 < info($1).1 }
        for f in files where total > budget && f != keeping {
            total -= info(f).0
            try? fm.removeItem(at: f)
        }
    }

    struct Decoded: @unchecked Sendable {
        let image: UIImage
        /// Width ÷ height.
        let ratio: CGFloat
    }

    /// Decodes `file` at the size it is shown: no wider than `width` points, no taller than `tallest`.
    nonisolated static func decode(_ file: URL, width: CGFloat, tallest: CGFloat, scale: CGFloat) -> Decoded? {
        guard let src = CGImageSourceCreateWithURL(file as CFURL, [kCGImageSourceShouldCache: false] as CFDictionary),
              let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any],
              var w = (props[kCGImagePropertyPixelWidth] as? NSNumber)?.doubleValue,
              var h = (props[kCGImagePropertyPixelHeight] as? NSNumber)?.doubleValue, w > 0, h > 0 else { return nil }
        if let o = (props[kCGImagePropertyOrientation] as? NSNumber)?.intValue, (5...8).contains(o) { swap(&w, &h) }
        let k = min(1, Double(width * scale) / w, Double(tallest * scale) / h)
        let opts: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceThumbnailMaxPixelSize: max(1, Int((max(w, h) * k).rounded(.up))),
        ]
        guard let cg = CGImageSourceCreateThumbnailAtIndex(src, 0, opts as CFDictionary) else { return nil }
        return Decoded(image: UIImage(cgImage: cg, scale: scale, orientation: .up), ratio: CGFloat(w / h))
    }
}

/// A picture in a note's text: a quiet placeholder while it loads, then the picture (no wider than the text
/// column, its caption under it); tap it to see it full screen. When it can't load, its caption and why, with a
/// tap to try again. `path` is nil when the picture points out of the vault.
struct NotePictureView: View {
    @Environment(NotesModel.self) private var model
    let path: String?
    let alt: String
    @Environment(\.displayScale) private var scale
    @State private var width: CGFloat = 0
    @State private var result: NotePictures.Result?
    @State private var tries = 0
    @State private var preview: URL?

    /// What the picture shown depends on: another file here, or a new version of it on the PC, loads again.
    private struct Load: Equatable {
        var width: Int
        var tries: Int
        var file: File
    }

    private struct File: Equatable {
        var path: String?
        var mtime: Int64?
        var size: Int64?
    }

    @State private var shown: File?

    private var file: File {
        let e = path.flatMap { p in model.entries.first { $0.path == p } }
        return File(path: path, mtime: e?.mtime, size: e?.size)
    }

    private var caption: String {
        alt.isEmpty ? (path?.split(separator: "/").last.map(String.init) ?? "Picture") : alt
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            switch result {
            case .ok(let img)?:
                Button {
                    Task { if let path { preview = await NotePictures.openable(path, model: model) } }
                } label: {
                    Image(uiImage: img)
                        .resizable()
                        .scaledToFit()
                        .frame(maxWidth: img.size.width, maxHeight: NotePictures.tallest)
                        .clipShape(RoundedRectangle(cornerRadius: 8))
                        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Color.secondary.opacity(0.25), lineWidth: 1))
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(caption)
                .accessibilityHint("Open full screen")
                .accessibilityAddTraits(.isImage)
                if !alt.isEmpty {
                    Text(alt).font(.caption).foregroundStyle(.secondary).accessibilityHidden(true)
                }
            case .away?, .failed?:
                let away: Bool = { if case .away? = result { return true } else { return false } }()
                Button { tries += 1 } label: {
                    HStack(spacing: 12) {
                        Image(systemName: away ? "icloud.slash" : "exclamationmark.triangle")
                            .foregroundStyle(.secondary)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(caption)
                            Text(away ? "Not on this phone yet" : "Couldn't load this picture")
                                .font(.footnote).foregroundStyle(.secondary)
                        }
                        Spacer(minLength: 0)
                        if path != nil {
                            Image(systemName: "arrow.clockwise").foregroundStyle(.secondary)
                        }
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color.secondary.opacity(0.12), in: RoundedRectangle(cornerRadius: 8))
                }
                .buttonStyle(.borderless)
                .foregroundStyle(.primary)
                .disabled(path == nil)
                .accessibilityElement(children: .combine)
                .accessibilityHint(path == nil ? "" : "Try again")
            case nil:
                RoundedRectangle(cornerRadius: 8)
                    .fill(Color.secondary.opacity(0.12))
                    .aspectRatio(path.flatMap { NotePictures.ratios[$0] } ?? 1.6, contentMode: .fit)
                    .frame(maxHeight: NotePictures.tallest)
                    .accessibilityLabel("Loading picture: \(caption)")
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(GeometryReader { g in Color.clear.preference(key: WidthKey.self, value: g.size.width) })
        .onPreferenceChange(WidthKey.self) { width = $0 }
        .task(id: Load(width: Int(width), tries: tries, file: file)) {
            guard width > 0 else { return }
            let file = file
            if shown?.path != file.path { result = nil }
            shown = file
            guard let path else {
                result = .failed
                return
            }
            if tries > 0 { result = nil }
            let r = await NotePictures.load(path, model: model, width: width, scale: scale)
            if !Task.isCancelled { result = r } // else another load is on its way
        }
        .quickLookPreview($preview)
        .pageSheet(preview != nil) { preview = nil }
    }

    private struct WidthKey: PreferenceKey {
        static let defaultValue: CGFloat = 0
        static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) { value = max(value, nextValue()) }
    }
}
