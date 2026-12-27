// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// How the last picture of a PC's screen is kept (PC/ScreenPictures.swift).
enum ScreenPictureRules {
    static let keepFor: TimeInterval = 7 * 24 * 3600
    /// The longest side in pixels: sharp at the width of any iPhone, a few hundred KB at most.
    static let longSide = 1280

    /// A picture taken in the future means the clock was set back: its age is unknown, so it goes.
    static func isCurrent(_ taken: Date, now: Date) -> Bool {
        let age = now.timeIntervalSince(taken)
        return age < keepFor && age > -60
    }

    /// The size to keep a `width` × `height` picture at; nil when there is nothing in it.
    static func size(width: Int, height: Int) -> (width: Int, height: Int)? {
        guard width > 0, height > 0 else { return nil }
        let scale = min(1, Double(longSide) / Double(max(width, height)))
        return (max(1, Int((Double(width) * scale).rounded())), max(1, Int((Double(height) * scale).rounded())))
    }

    /// The device's id as a file name, whatever it holds ("acc:bt:…", or a "/" from a PC that means harm).
    static func fileName(_ deviceId: String) -> String {
        Data(deviceId.utf8).map { String(format: "%02x", $0) }.joined() + ".jpg"
    }

    /// Files to delete: too old, or of a PC this iPhone isn't paired with any more.
    static func stale(_ files: [String: Date], paired: Set<String>, now: Date) -> [String] {
        let known = Set(paired.map(fileName))
        return files.filter { !known.contains($0.key) || !isCurrent($0.value, now: now) }.map(\.key).sorted()
    }
}
