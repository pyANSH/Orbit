// SPDX-License-Identifier: GPL-3.0-or-later
import ImageIO
import Observation
import UIKit
import UniformTypeIdentifiers

/// The last picture of each paired PC's screen, for its page. It comes from a screen session the person opened: the
/// page never asks for one, because the PC shows a card each time. One small JPEG per PC in Caches, unreadable while
/// this iPhone is locked, in no backup, and gone after a week (Core/ScreenPictureRules).
@MainActor
@Observable
final class ScreenPictures {
    static let shared = ScreenPictures()

    struct Picture {
        let image: UIImage
        /// It blurred, behind the page.
        let backdrop: UIImage?
        let taken: Date
    }

    /// What was read or saved since the app started.
    private var kept: [String: Picture] = [:]
    @ObservationIgnored private let folder = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("ScreenPictures", isDirectory: true)

    private init() {
        Features.changed.append { id in
            guard id == "screen", !Features.isOn("screen") else { return }
            Task { @MainActor in ScreenPictures.shared.removeAll() }
        }
    }

    /// Keeps `image` as the PC's picture, scaled down, in place of the one before.
    func save(_ image: CGImage, for deviceId: String) {
        guard Features.isOn("screen"), !OrbitOff.isOff, let small = Self.scaled(image), let jpeg = Self.jpeg(small) else { return }
        do {
            try prepareFolder()
            try jpeg.write(to: file(deviceId), options: [.atomic, .completeFileProtection])
            kept[deviceId] = Self.picture(UIImage(cgImage: small), taken: Date())
        } catch {
            remove(for: deviceId) // an old picture with a new session behind it would be a wrong one
        }
    }

    func picture(for deviceId: String) -> Picture? {
        guard Features.isOn("screen"), !OrbitOff.isOff, let p = kept[deviceId],
              ScreenPictureRules.isCurrent(p.taken, now: Date()) else { return nil }
        return p
    }

    func remove(for deviceId: String) {
        kept[deviceId] = nil
        try? FileManager.default.removeItem(at: file(deviceId))
    }

    func removeAll() {
        kept = [:]
        try? FileManager.default.removeItem(at: folder)
    }

    /// Deletes what is too old, and pictures of PCs that are gone, and reads the others. Orbithread runs only while it
    /// is open, so this happens each time it comes to the front.
    func sweep(paired: Set<String>) {
        guard Features.isOn("screen"), !OrbitOff.isOff else { return removeAll() }
        let files = (try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: [.contentModificationDateKey])) ?? []
        let dates = Dictionary(files.map { ($0.lastPathComponent, Self.date($0) ?? .distantPast) }, uniquingKeysWith: { a, _ in a })
        for name in ScreenPictureRules.stale(dates, paired: paired, now: Date()) {
            try? FileManager.default.removeItem(at: folder.appendingPathComponent(name))
        }
        kept = kept.filter { paired.contains($0.key) && ScreenPictureRules.isCurrent($0.value.taken, now: Date()) }
        for id in paired where kept[id] == nil { load(id) }
    }

    /// Away from the main thread: a page that waits for a file stutters.
    private func load(_ deviceId: String) {
        let url = file(deviceId)
        Task {
            // Saved or removed in the meantime: what was read is old.
            guard let found = await Self.read(url), kept[deviceId] == nil, FileManager.default.fileExists(atPath: url.path) else { return }
            kept[deviceId] = found
        }
    }

    // MARK: files

    private func file(_ deviceId: String) -> URL { folder.appendingPathComponent(ScreenPictureRules.fileName(deviceId)) }

    private func prepareFolder() throws {
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true,
                                                attributes: [.protectionKey: FileProtectionType.complete])
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        var url = folder
        try url.setResourceValues(values)
    }

    private nonisolated static func read(_ url: URL) async -> Picture? {
        guard let taken = date(url), let data = try? Data(contentsOf: url),
              let image = await UIImage(data: data)?.byPreparingForDisplay() else { return nil }
        return picture(image, taken: taken)
    }

    private nonisolated static func picture(_ image: UIImage, taken: Date) -> Picture {
        Picture(image: image, backdrop: PictureBake.blurred(image, spread: PictureBake.backdrop), taken: taken)
    }

    private nonisolated static func date(_ url: URL) -> Date? {
        try? url.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate
    }

    private static func scaled(_ image: CGImage) -> CGImage? {
        guard let size = ScreenPictureRules.size(width: image.width, height: image.height),
              let context = CGContext(data: nil, width: size.width, height: size.height, bitsPerComponent: 8, bytesPerRow: 0,
                                      space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)
        else { return nil }
        context.interpolationQuality = .high
        context.draw(image, in: CGRect(x: 0, y: 0, width: size.width, height: size.height))
        return context.makeImage()
    }

    private static func jpeg(_ image: CGImage) -> Data? {
        let data = NSMutableData()
        guard let to = CGImageDestinationCreateWithData(data, UTType.jpeg.identifier as CFString, 1, nil) else { return nil }
        CGImageDestinationAddImage(to, image, [kCGImageDestinationLossyCompressionQuality: 0.7] as CFDictionary)
        return CGImageDestinationFinalize(to) ? data as Data : nil
    }
}
