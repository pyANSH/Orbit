// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct DeviceRow: View {
    @EnvironmentObject var store: Store
    let device: Device
    /// Opens the device's page (DevicePage) when its name is tapped; nil on the page itself.
    var open: (() -> Void)? = nil
    @State private var confirm: String?

    var body: some View {
        let actions = store.actions(for: device)
        VStack(alignment: .leading, spacing: 10) {
            if let open {
                Button(action: open) { header(chevron: true) }
                    .buttonStyle(.plain)
                    .accessibilityHint("Opens \(device.name)")
            } else {
                header(chevron: false)
            }
            if !actions.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(actions, id: \.self) { a in
                            ActionChip(action: a, label: Actions.label(a, custom: device.customActions),
                                       busy: store.busy.contains("\(device.id)/\(a)")) {
                                if Actions.destructive.contains(a) { confirm = a } else {
                                    Task { await store.run(a, on: device) }
                                }
                            }
                        }
                    }
                }
            }
        }
        .padding(.vertical, 4)
        .padding(.leading, device.isAccessory ? 16 : 0)
        .confirmationDialog(confirm.map { "\(Actions.label($0, custom: device.customActions)) \(device.name)?" } ?? "",
                            isPresented: Binding(get: { confirm != nil }, set: { if !$0 { confirm = nil } }),
                            titleVisibility: .visible) {
            if let a = confirm {
                Button(Actions.label(a, custom: device.customActions), role: .destructive) { Task { await store.run(a, on: device) } }
            }
        }
    }

    @MainActor private func header(chevron: Bool) -> some View {
        HStack(spacing: 12) {
            Image(systemName: Self.icon(device.kind))
                .font(.title3)
                .frame(width: 32)
                .foregroundStyle(device.isOnline ? .primary : .secondary)
            VStack(alignment: .leading, spacing: 2) {
                Text(device.name).font(.body.weight(.semibold))
                Text(Self.meta(device, store: store)).font(.caption).foregroundStyle(.secondary)
            }
            Spacer()
            if let b = device.battery, let lvl = b.level {
                BatteryBadge(level: lvl, charging: b.charging ?? false)
            }
            if chevron {
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
            }
        }
        .contentShape(Rectangle())
    }

    /// The line under a device's name (here and in Home's list): note, pending action, online, latency, route, coding mode.
    @MainActor static func meta(_ device: Device, store: Store) -> String {
        var parts: [String] = []
        if let n = device.note, !n.isEmpty { parts.append(n) }
        if let p = device.pending, let at = IDs.parseDate(p.at) {
            parts.append("\(Actions.label(p.action)) at \(at.formatted(date: .omitted, time: .shortened))")
        }
        if device.isAccessory {
            parts.append(device.connected == true ? "Connected" : "Not connected")
        } else {
            let away = store.isPaired(device) && store.unreached[device.id] != nil
            parts.append(!device.isOnline ? "Offline" : away ? "Online, out of reach" : "Online")
        }
        if device.isAgent && !store.isPaired(device) && device.id != "" { parts.append("not paired") }
        if let ms = device.network?.latencyMs { parts.append("\(ms) ms") }
        if store.isPaired(device) && store.home.preferred(device.id) { parts.append("Home network") }
        // PROTOCOL 53: "Coding mode · until 09:00" while it's on (or paused).
        if device.isOnline, let line = device.codingMode?.line(), !line.isEmpty { parts.append(line) }
        // Set up Orbit: the PC's own count, when it tells this iPhone.
        if store.isPaired(device), let c = SetupFile.count(of: device) { parts.append(c.text) }
        return parts.joined(separator: " · ")
    }

    static func icon(_ kind: String?) -> String {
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

struct ActionChip: View {
    let action: String
    let label: String
    let busy: Bool
    let tap: () -> Void

    var body: some View {
        Button(action: tap) {
            HStack(spacing: 6) {
                if busy {
                    ProgressView().controlSize(.small)
                } else {
                    Image(systemName: Actions.icons[action] ?? "bolt.fill")
                }
                Text(label)
            }
            .font(.subheadline.weight(.medium))
            .padding(.horizontal, 12).padding(.vertical, 8)
        }
        .buttonStyle(.bordered)
        .buttonBorderShape(.capsule)
        .tint(Actions.destructive.contains(action) ? .red : .primary)
        .disabled(busy)
    }
}

/// Now playing and volume of a paired PC (PROTOCOL 16, 22): play / pause, previous, next, and a volume slider.
struct PlayerRow: View {
    @EnvironmentObject var store: Store
    let device: Device
    @State private var level: Double = 0
    @State private var dragging = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let m = device.media {
                HStack(spacing: 12) {
                    Image(systemName: "music.note")
                        .frame(width: 32)
                        .foregroundStyle(.secondary)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(m.line.isEmpty ? "Playing" : m.line).font(.subheadline.weight(.medium)).lineLimit(1)
                        if let app = m.app, !app.isEmpty, app != m.line {
                            Text(app).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                        }
                    }
                    Spacer()
                    Button { Task { await store.media("previous", on: device) } } label: { Image(systemName: "backward.fill") }
                        .disabled(m.canPrev == false)
                        .accessibilityLabel("Previous")
                    Button { Task { await store.media("play_pause", on: device) } } label: {
                        Image(systemName: m.isPlaying ? "pause.fill" : "play.fill").font(.title3)
                    }
                    .accessibilityLabel(m.isPlaying ? "Pause" : "Play")
                    Button { Task { await store.media("next", on: device) } } label: { Image(systemName: "forward.fill") }
                        .disabled(m.canNext == false)
                        .accessibilityLabel("Next")
                }
                .buttonStyle(.borderless)
            }
            if let v = device.volume, (device.actions ?? []).contains("volume_set") {
                HStack(spacing: 12) {
                    Image(systemName: (v.muted ?? false) ? "speaker.slash.fill" : "speaker.wave.2.fill")
                        .frame(width: 32)
                        .foregroundStyle(.secondary)
                    Slider(value: $level, in: 0...100, step: 1, onEditingChanged: { editing in
                        dragging = editing
                        if !editing { Task { await store.run("volume_set", on: device, value: Int(level)) } }
                    })
                    .accessibilityLabel("Volume of \(device.name)")
                    Text("\(Int(level))").font(.caption.monospacedDigit()).foregroundStyle(.secondary).frame(width: 30)
                }
                .onAppear { level = Double(v.level) }
                .onChange(of: v.level) { _, new in if !dragging { level = Double(new) } }
            }
        }
        .padding(.vertical, 2)
    }
}

struct BatteryBadge: View {
    let level: Int
    let charging: Bool

    var body: some View {
        HStack(spacing: 4) {
            Image(systemName: charging ? "battery.100.bolt" : Self.symbol(level))
            Text("\(level)%").monospacedDigit()
        }
        .font(.caption.weight(.medium))
        .foregroundStyle(level <= 15 && !charging ? .red : (level <= 30 && !charging ? .orange : .secondary))
    }

    static func symbol(_ l: Int) -> String {
        switch l {
        case ..<13: return "battery.0"
        case ..<38: return "battery.25"
        case ..<63: return "battery.50"
        case ..<88: return "battery.75"
        default: return "battery.100"
        }
    }
}
