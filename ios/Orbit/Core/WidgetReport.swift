// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

enum WidgetReport {
    /// A cache write is not a PC report. Use the oldest known report among the PCs still on screen.
    static func updated(devices: [Device], seenAt: [String: Double]?, fallback: Date) -> Date {
        devices.compactMap { seenAt?[$0.id] }.min().map(Date.init(timeIntervalSince1970:)) ?? fallback
    }

    static func age(since date: Date, now: Date) -> String? {
        let seconds = now.timeIntervalSince(date)
        guard seconds >= 1800 else { return nil }
        if seconds < 3600 { return "\(Int(seconds / 60))m" }
        if seconds < 86400 { return "\(Int(seconds / 3600))h" }
        return "\(Int(seconds / 86400))d"
    }
}
