// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// What a device's state is called on screen: its one line in the list, and the facts on its own page.
enum DeviceStatus {
    /// Battery at or under this, not charging: red and worth a panel; at or under `warnBattery`: orange.
    static let lowBattery = 15
    static let warnBattery = 30
    /// The note a PC gives another one it isn't paired with.
    private static let notPaired = "not paired"

    enum BatteryTone: Equatable { case normal, warn, low }

    /// An accessory counts as here only while it is connected.
    static func here(_ d: Device) -> Bool { d.isAccessory ? d.isOnline && d.connected != false : d.isOnline }

    /// Charging counts only while the device is here: a stale "charging" from an offline device would be a lie.
    static func charging(_ d: Device) -> Bool { (d.battery?.charging ?? false) && here(d) }

    /// The battery level 0…100, or nil when the device reports none.
    static func level(_ d: Device) -> Int? { d.battery?.level.map { min(max($0, 0), 100) } }

    static func batteryTone(_ level: Int, charging: Bool) -> BatteryTone {
        if charging || level > warnBattery { return .normal }
        return level <= lowBattery ? .low : .warn
    }

    /// `d`'s battery level when it is low enough to mention (here, not charging, 1…`lowBattery`), else nil.
    static func low(_ d: Device) -> Int? {
        guard here(d), !charging(d), let l = level(d), l >= 1, l <= lowBattery else { return nil }
        return l
    }

    /// "Last connected 2 days ago" for an accessory that isn't here now.
    static func lastConnected(_ d: Device, now: Date) -> String? {
        guard d.isAccessory, !here(d), let at = IDs.parseDate(d.lastConnected), at <= now else { return nil }
        let style = Date.RelativeFormatStyle(presentation: .named)
        return "Last connected " + style.format(at)
    }

    static func pendingVerb(_ action: String) -> String {
        switch action {
        case "shutdown": return "Shutting down"
        case "restart": return "Restarting"
        case "sleep": return "Sleeping"
        case "hibernate": return "Hibernating"
        case "logoff": return "Signing out"
        default: return Actions.label(action)
        }
    }

    /// "Shutting down at 18:00" while a delayed power action waits on a running device; nil otherwise.
    static func pending(_ d: Device) -> String? {
        guard d.isOnline, let p = d.pending, !p.action.isEmpty else { return nil }
        let at = IDs.parseDate(p.at).map { " at " + $0.formatted(date: .omitted, time: .shortened) } ?? ""
        return pendingVerb(p.action) + at
    }

    /// The device's one line. `paired`: this iPhone is paired with it. `reachable`: and it answers this iPhone.
    static func line(_ d: Device, paired: Bool, reachable: Bool) -> String {
        if let p = pending(d) { return p }
        let state: String
        if d.isAccessory {
            state = here(d) ? "Connected" : "Not connected"
        } else if !d.isOnline {
            state = "Offline"
        } else if d.isAgent && !paired {
            state = "Online, not paired"
        } else {
            state = reachable ? "Online" : "Online, out of reach"
        }
        guard let note = d.note, !note.isEmpty, note != notPaired else { return state }
        return "\(state), \(note)"
    }

    /// The line on the device's page: `line`, then what else is known about it now. `features`: "9 of 12 features on".
    static func facts(_ d: Device, paired: Bool, reachable: Bool, atHome: Bool, features: String?) -> String {
        var parts = [line(d, paired: paired, reachable: reachable)]
        if atHome && reachable && d.isOnline { parts.append("on your home network") }
        if d.isOnline, let ms = d.network?.latencyMs { parts.append("answers in \(ms) ms") }
        if here(d), let l = level(d) { parts.append(charging(d) ? "battery \(l)% and charging" : "battery \(l)%") }
        if d.isOnline, let coding = d.codingMode?.line(), !coding.isEmpty {
            parts.append(coding.prefix(1).lowercased() + coding.dropFirst().replacingOccurrences(of: " · ", with: ", "))
        }
        if let features { parts.append(features) }
        return parts.joined(separator: ", ")
    }
}
