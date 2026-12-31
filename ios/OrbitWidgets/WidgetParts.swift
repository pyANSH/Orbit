// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import SwiftUI
import WidgetKit

/// A widget's button for one action on a device, with the intent that action needs: straight to the PC, or through the
/// app for what asks first or is behind Face ID.
struct ActionButton<Face: View>: View {
    let action: String
    let device: Device
    @ViewBuilder let face: (_ title: String, _ symbol: String) -> Face

    var body: some View {
        let muted = action == "mute" && device.volume?.muted == true
        let title = muted ? "Unmute" : Actions.label(action, custom: device.customActions)
        let look = face(title, muted ? "speaker.wave.2.fill" : Actions.symbol(action))
        let pc = PCEntity(id: device.id, name: device.name)
        Group {
            if ActionGate.requiresApp(action, protected: ActionAuthentication.selection) {
                Button(intent: OpenShortcutIntent("power:\(action):\(device.id)")) { look }
            } else if action == "lock" {
                Button(intent: LockPCIntent(pc: pc)) { look }
            } else if action == "mute" {
                Button(intent: MutePCIntent(pc: pc)) { look }
            } else if action == "ring" {
                Button(intent: RingIntent(device: device.id, stop: false)) { look }
            } else if action == "coding_on" || action == "coding_off" {
                Button(intent: CodingControlIntent(pc: pc)) { look }
            } else if EasyActionIntent.allowed.contains(action) {
                Button(intent: EasyActionIntent(pc: device.id, action: action)) { look }
            } else {
                Button(intent: PCActionIntent(pc: pc, action: PCActionEntity(id: action, name: title))) { look }
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(title) \(device.name)")
    }
}

/// A button's face: its icon, over its name where there is room.
struct WidgetTile: View {
    let title: String
    let symbol: String
    var named = true
    var danger = false

    var body: some View {
        VStack(spacing: 3) {
            Image(systemName: symbol).font(.body).foregroundStyle(danger ? AnyShapeStyle(.red) : AnyShapeStyle(.primary))
            if named { Text(title).font(.caption2.weight(.medium)).lineLimit(1).minimumScaleFactor(0.75) }
        }
        .padding(.horizontal, 3)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(.quaternary, in: .rect(cornerRadius: 12))
        .contentShape(.rect)
    }
}

/// `items` in rows of `columns`, every cell as large as the others.
struct WidgetGrid<Item, Cell: View>: View {
    let items: [Item]
    let columns: Int
    @ViewBuilder let cell: (Item) -> Cell

    var body: some View {
        Grid(horizontalSpacing: 6, verticalSpacing: 6) {
            ForEach(Array(stride(from: 0, to: items.count, by: columns)), id: \.self) { row in
                GridRow {
                    ForEach(row..<min(row + columns, items.count), id: \.self) { cell(items[$0]) }
                }
            }
        }
    }
}

struct WidgetNote: View {
    let text: String
    var body: some View { Text(text).font(.caption).foregroundStyle(.secondary) }
}

extension Device {
    var widgetIcon: String { kind == "phone" && os == "ios" ? "iphone" : DeviceLine.icon(kind) }

    /// The colour of its battery in a widget.
    var batteryColor: Color {
        guard let l = DeviceStatus.level(self), DeviceStatus.here(self) else { return .secondary }
        switch DeviceStatus.batteryTone(l, charging: DeviceStatus.charging(self)) {
        case .low: return .red
        case .warn: return .orange
        case .normal: return .green
        }
    }
}

/// What a device is, in a ring that is as full as its battery.
struct DeviceRing: View {
    let device: Device
    var size: CGFloat = 34

    var body: some View {
        ZStack {
            Circle().stroke(.quaternary, lineWidth: size * 0.1)
            if let l = DeviceStatus.level(device), DeviceStatus.here(device) {
                Circle().trim(from: 0, to: Double(l) / 100)
                    .stroke(device.batteryColor, style: StrokeStyle(lineWidth: size * 0.1, lineCap: .round))
                    .rotationEffect(.degrees(-90))
            }
            Image(systemName: DeviceStatus.charging(device) ? "bolt.fill" : device.widgetIcon).font(.system(size: size * 0.38))
                .foregroundStyle(DeviceStatus.here(device) ? .primary : .secondary)
        }
        .padding(size * 0.05)
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}
