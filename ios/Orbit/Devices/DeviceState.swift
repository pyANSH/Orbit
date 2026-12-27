// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// How a device's state looks wherever one is shown: its icon, its dot, its line and its battery.

extension Device {
    var symbol: String {
        switch kind {
        case "pc": return "desktopcomputer"
        case "laptop": return "laptopcomputer"
        case "server": return "server.rack"
        // Generic symbols: Apple allows "iphone", "ipad" and "applewatch" only for its own products, and these may be
        // anyone's phone, tablet or watch.
        case "phone": return "candybarphone"
        case "tablet": return "rectangle.portrait"
        case "watch": return "watch.analog"
        case "earbuds": return "earbuds"
        case "headphones": return "headphones"
        case "speaker": return "hifispeaker"
        case "mouse": return "computermouse"
        case "keyboard": return "keyboard"
        case "controller": return "gamecontroller"
        case "tag": return "tag"
        default: return "dot.radiowaves.left.and.right"
        }
    }
}

extension Store {
    /// The list is from last time and a PC is being asked now: it says nothing about this moment.
    var checking: Bool { !checked && refreshing }

    func reachable(_ d: Device) -> Bool { whyNot(d) == nil }

    func line(_ d: Device) -> String {
        checking ? "Checking…" : DeviceStatus.line(d, paired: isPaired(d), reachable: reachable(d))
    }

    func facts(_ d: Device) -> String {
        if checking { return line(d) }
        let paired = isPaired(d)
        return DeviceStatus.facts(d, paired: paired, reachable: reachable(d), atHome: paired && home.preferred(d.id),
                                  features: paired ? SetupFile.count(of: d)?.text : nil)
    }

    func stateColor(_ d: Device) -> Color {
        if checking || !DeviceStatus.here(d) || !reachable(d) { return Palette.muted }
        return DeviceStatus.pending(d) == nil ? Palette.live : Palette.warn
    }

    /// Name, state and battery, as VoiceOver says them.
    func spoken(_ d: Device) -> String {
        var parts = [d.name, line(d)]
        if let level = DeviceStatus.level(d) { parts.append("battery \(level) percent") }
        if DeviceStatus.charging(d) { parts.append("charging") }
        return parts.joined(separator: ", ")
    }
}

/// The dot, the state and the battery. One text, so it wraps as one with large text.
struct DeviceStateLine: View {
    @EnvironmentObject private var store: Store
    let device: Device

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            StateDot(color: store.stateColor(device))
            Text("\(Text(store.line(device)))\(Self.battery(device).map { Text("  \($0)") } ?? Text(verbatim: ""))")
        }
        .font(.subheadline)
        .foregroundStyle(Palette.muted)
    }

    static func battery(_ device: Device) -> Text? {
        guard let level = DeviceStatus.level(device) else { return nil }
        let charging = DeviceStatus.charging(device)
        let color: Color
        switch DeviceStatus.here(device) ? DeviceStatus.batteryTone(level, charging: charging) : .normal {
        case .normal: color = Palette.muted
        case .warn: color = Palette.warn
        case .low: color = Palette.danger
        }
        return Text("\(Image(systemName: symbol(level, charging: charging))) \(level)%").foregroundStyle(color)
    }

    private static func symbol(_ level: Int, charging: Bool) -> String {
        if charging { return "battery.100percent.bolt" }
        switch level {
        case ..<13: return "battery.0percent"
        case ..<38: return "battery.25percent"
        case ..<63: return "battery.50percent"
        case ..<88: return "battery.75percent"
        default: return "battery.100percent"
        }
    }
}

struct StateDot: View {
    @ScaledMetric(relativeTo: .subheadline) private var size = 8
    let color: Color

    var body: some View {
        Circle().fill(color).frame(width: size, height: size).accessibilityHidden(true)
    }
}
