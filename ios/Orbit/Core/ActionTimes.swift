// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

enum ActionTimes {
    static let timers = ["sleep", "restart", "shutdown"]
    static let undoDelay = 10
    static let undoWindow: TimeInterval = 5

    static func undoable(_ action: String, on device: Device) -> Bool {
        (action == "shutdown" || action == "restart") && device.actions?.contains("cancel") == true
    }

    static func clock(seconds: Int) -> String {
        let s = max(0, seconds)
        let hours = s >= 3600 ? "\(s / 3600):" : ""
        return hours + String(format: hours.isEmpty ? "%d:%02d" : "%02d:%02d", s / 60 % 60, s % 60)
    }

    static func remaining(_ stamp: String?, now: Date) -> String? {
        guard let end = IDs.parseDate(stamp), end > now else { return nil }
        return clock(seconds: Int(ceil(end.timeIntervalSince(now))))
    }

    static func pending(_ d: Device, now: Date) -> String? {
        guard let p = d.pending else { return nil }
        let verb = DeviceStatus.pendingVerb(p.action)
        if let left = remaining(p.at, now: now) { return "\(verb) in \(left)" }
        return verb
    }
}

extension CodingMode {
    var canGoAuto: Bool { schedule == "auto" && (hand == "off" || hand == "on") }

    static func clockTime(_ date: Date, calendar: Calendar = .current) -> String {
        String(format: "%02d:%02d", calendar.component(.hour, from: date), calendar.component(.minute, from: date))
    }

    func status(now: Date) -> String {
        func left(_ stamp: String?) -> String? { ActionTimes.remaining(stamp, now: now) }
        if let time = left(pausedUntil) { return "Paused for \(time)" }
        if source == "pause" { return "Paused" }
        if isOn {
            if let time = left(until ?? handUntil) { return "On, \(time) left" }
            if source == "test" { return "On, test" }
            return source == "auto" ? "On, auto" : "On"
        }
        if hand == "off" { return left(handUntil).map { "Off for \($0)" } ?? "Off" }
        if let time = left(autoAt) { return "On in \(time)" }
        return schedule == "auto" ? "Off, auto" : "Off"
    }
}
