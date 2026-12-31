// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// What can't wait, at the top of the Devices tab: one panel each. Agents' questions aren't here, the Inbox has them.
enum Attention: Equatable, Identifiable {
    /// A delayed shutdown, restart or sleep runs on this device soon.
    case pending(Device)
    case lowBattery(Device, level: Int)
    /// A PC that removed this iPhone.
    case forgotten(PairedAgent)
    /// Home network is off and Tailscale isn't there: no way to any PC.
    case homeNetworkOff
    case problem(String)
    /// Clipboard sync is on and iOS asks before each read.
    case pasteAsks
    /// The PC is at home and this iPhone isn't: where it is, not an error.
    case notHome(String)

    var id: String {
        switch self {
        case .pending(let d): return "pending:" + d.id
        case .lowBattery(let d, _): return "battery:" + d.id
        case .forgotten(let a): return "forgotten:" + a.id
        case .homeNetworkOff: return "homeNetworkOff"
        case .problem: return "problem"
        case .pasteAsks: return "pasteAsks"
        case .notHome: return "notHome"
        }
    }

    /// The most pressing first. `devices`: those shown on the tab. `error`: how the last refresh failed, a line per PC.
    static func list(_ devices: [Device], needsPair: [PairedAgent], homeNetworkOff: Bool, error: String?,
                     pasteAsks: Bool = false) -> [Attention] {
        var out = devices.filter { DeviceStatus.pending($0) != nil }.map(Attention.pending)
        out += devices.compactMap { d in DeviceStatus.low(d).map { .lowBattery(d, level: $0) } }
        out += needsPair.map(Attention.forgotten)
        if homeNetworkOff { return out + [.homeNetworkOff] } // it is why every PC failed
        let lines = (error ?? "").split(separator: "\n").map(String.init)
        let away = lines.filter { $0.contains(Away.notHomeNote) }
        let problems = lines.filter { !$0.contains(Away.notHomeNote) }
        if !problems.isEmpty { out.append(.problem(problems.joined(separator: "\n"))) }
        if pasteAsks { out.append(.pasteAsks) }
        if !away.isEmpty { out.append(.notHome(notHome(away))) }
        return out
    }

    /// One sentence for all of them, however many there are.
    private static func notHome(_ lines: [String]) -> String {
        let mark = " is \(Away.notHome.lowercased())"
        let names = lines.compactMap { l in l.range(of: mark).map { String(l[..<$0.lowerBound]) } }
        guard names.count == lines.count, names.count > 1 else { return lines.joined(separator: "\n") }
        return "\(names.dropLast().joined(separator: ", ")) and \(names.last!) are \(Away.notHome.lowercased()). Add Tailscale to reach them from anywhere."
    }
}
