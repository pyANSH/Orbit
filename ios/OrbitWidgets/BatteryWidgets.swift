// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import WidgetKit

// Every battery in one widget, drawn as nested rings or as bars. This iPhone's own is read here, not from a PC.

struct BatteryRingsWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "battery.rings", provider: LiveProvider(kind: .rings)) { LiveWidgetView(entry: $0, kind: .rings) }
            .configurationDisplayName("Battery rings")
            .description("Up to four batteries, with the lowest in the middle.")
            .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct BatteryBarsWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "battery.bars", provider: LiveProvider(kind: .bars)) { LiveWidgetView(entry: $0, kind: .bars) }
            .configurationDisplayName("Battery bars")
            .description("A bar for each battery: this iPhone, your PCs and accessories.")
            .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct BatteryRingsFace: View {
    let entry: LiveEntry
    let wide: Bool
    private static let colors: [Color] = [.green, .blue, .purple, .yellow]

    var body: some View {
        let list = Array(entry.batteries.prefix(4))
        if let low = list.min(by: { level($0) < level($1) }) {
            HStack(spacing: 16) {
                ZStack {
                    ForEach(Array(list.enumerated()), id: \.element.id) { i, d in
                        ZStack {
                            Circle().stroke(Self.colors[i].opacity(0.2), lineWidth: 7)
                            Circle().trim(from: 0, to: Double(level(d)) / 100)
                                .stroke(Self.colors[i], style: StrokeStyle(lineWidth: 7, lineCap: .round))
                                .rotationEffect(.degrees(-90))
                        }
                        .padding(4 + CGFloat(i) * 9.5)
                    }
                    VStack(spacing: 0) {
                        Text("\(level(low))%").font(.subheadline.weight(.semibold).monospacedDigit())
                        Image(systemName: low.widgetIcon).font(.caption2).foregroundStyle(.secondary)
                    }
                }
                .aspectRatio(1, contentMode: .fit)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(list.map { "\($0.name) \(level($0))%" }.joined(separator: ", "))
                if wide {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(Array(list.enumerated()), id: \.element.id) { i, d in
                            HStack(spacing: 7) {
                                Circle().fill(Self.colors[i]).frame(width: 8, height: 8)
                                Text(d.name).font(.subheadline)
                                Spacer(minLength: 4)
                                if DeviceStatus.charging(d) { Image(systemName: "bolt.fill").font(.caption2).foregroundStyle(.secondary) }
                                Text("\(level(d))%").font(.subheadline.weight(.medium).monospacedDigit())
                            }
                            .lineLimit(1)
                        }
                        entry.age
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            WidgetNote(text: "No battery to show yet.")
        }
    }

    private func level(_ d: Device) -> Int { DeviceStatus.level(d) ?? 0 }
}

struct BatteryBarsFace: View {
    let entry: LiveEntry
    let wide: Bool

    var body: some View {
        let list = Array(entry.batteries.prefix(wide ? 7 : 4))
        if list.isEmpty {
            WidgetNote(text: "No battery to show yet.")
        } else {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 0) {
                    ForEach(list) { d in
                        let level = DeviceStatus.level(d) ?? 0
                        VStack(spacing: 5) {
                            Image(systemName: DeviceStatus.charging(d) ? "bolt.fill" : d.widgetIcon).font(.caption).frame(height: 14)
                            GeometryReader { room in
                                Capsule().fill(.quaternary).overlay(alignment: .bottom) {
                                    Capsule().fill(d.batteryColor).frame(height: max(room.size.width, room.size.height * Double(level) / 100))
                                }
                            }
                            .frame(width: 10)
                            Text("\(level)").font(.caption.weight(.medium).monospacedDigit())
                            if wide { Text(d.name).font(.system(size: 9)).foregroundStyle(.secondary).padding(.horizontal, 2) }
                        }
                        .lineLimit(1)
                        .frame(maxWidth: .infinity)
                        .accessibilityElement(children: .ignore)
                        .accessibilityLabel("\(d.name) battery \(level)%\(DeviceStatus.charging(d) ? ", charging" : "")")
                    }
                }
                entry.age
            }
        }
    }
}
