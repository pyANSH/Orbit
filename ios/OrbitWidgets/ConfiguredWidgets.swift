// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import SwiftUI
import WidgetKit

protocol PCConfiguration: WidgetConfigurationIntent {
    var pc: PCEntity? { get }
    var buttons: [PCActionEntity]? { get }
}

struct WidgetPC: PCConfiguration {
    static var title: LocalizedStringResource = "Choose a PC"
    @Parameter(title: "PC") var pc: PCEntity?
    var buttons: [PCActionEntity]? { nil }
}

struct WidgetButtons: PCConfiguration {
    static var title: LocalizedStringResource = "Choose a PC and actions"
    @Parameter(title: "PC") var pc: PCEntity?
    @Parameter(title: "Actions", size: .init(min: 0, max: 4)) var buttons: [PCActionEntity]?
}

struct PCEntry: TimelineEntry {
    var date = Date()
    var pc: PCEntity?
    var device: Device?
    var accessories: [Device] = []
    var buttons: [String] = []
    var updated: Date?
    var off = false
}

struct PCProvider<Configuration: PCConfiguration>: AppIntentTimelineProvider {
    var accessories = false

    func placeholder(in context: Context) -> PCEntry {
        PCEntry(pc: PCEntity(id: "desk", name: "Desk"),
                device: Device(id: "desk", name: "Desk", online: true, battery: Battery(level: 78),
                               actions: ["lock", "sleep", "restart", "shutdown"], volume: Volume(level: 40)),
                buttons: ["lock", "sleep"], updated: Date())
    }

    func snapshot(for configuration: Configuration, in context: Context) async -> PCEntry {
        if context.isPreview { return placeholder(in: context) }
        return await entry(configuration, refresh: false)
    }

    func timeline(for configuration: Configuration, in context: Context) async -> Timeline<PCEntry> {
        let item = await entry(configuration, refresh: true)
        return Timeline(entries: [item], policy: item.off ? .never : .after(Date().addingTimeInterval(900)))
    }

    private func entry(_ config: Configuration, refresh: Bool) async -> PCEntry {
        guard !AppGroup.readSwitches() else { return PCEntry(off: true) }
        guard let pc = config.pc, var snap = AppGroup.load(), let agent = snap.agent(pc.id) else { return PCEntry() }
        var updated = snap.seenAt?[pc.id].map(Date.init(timeIntervalSince1970:)) ?? snap.at
        if refresh {
            snap.agents = [agent]
            if let list = await OrbitProvider.fetch(snap), list.contains(where: { $0.id == pc.id }) {
                snap.devices = list
                updated = Date()
            }
        }
        let d = snap.device(pc.id)
        let ids = config.buttons?.map(\.id) ?? []
        return PCEntry(pc: pc, device: d,
                       accessories: accessories ? snap.devices.filter { $0.parentId == pc.id && $0.battery?.level != nil } : [],
                       buttons: ids.isEmpty ? ["lock", "mute"] : ids, updated: updated)
    }
}

struct ConfigurablePCWidget: Widget {
    var body: some WidgetConfiguration {
        AppIntentConfiguration(kind: "pc.custom", intent: WidgetButtons.self, provider: PCProvider<WidgetButtons>()) {
            PCWidgetView(entry: $0, kind: .buttons).containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("Custom PC buttons")
        .description("Choose a PC and up to four actions.")
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct PowerWidget: Widget {
    var body: some WidgetConfiguration {
        AppIntentConfiguration(kind: "pc.power", intent: WidgetPC.self, provider: PCProvider<WidgetPC>()) {
            PCWidgetView(entry: $0, kind: .power).containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("PC power")
        .description("Sleep, wake, restart or shut down a PC.")
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct BatteryWidget: Widget {
    var body: some WidgetConfiguration {
        AppIntentConfiguration(kind: "pc.battery", intent: WidgetPC.self, provider: PCProvider<WidgetPC>()) {
            PCWidgetView(entry: $0, kind: .battery).containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("PC battery")
        .description("Check a PC’s battery and charging state.")
        .supportedFamilies([.systemSmall, .accessoryInline, .accessoryCircular, .accessoryRectangular])
    }
}

struct AccessoryWidget: Widget {
    var body: some WidgetConfiguration {
        AppIntentConfiguration(kind: "pc.accessories", intent: WidgetPC.self, provider: PCProvider<WidgetPC>(accessories: true)) {
            PCWidgetView(entry: $0, kind: .accessories).containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("Accessory batteries")
        .description("Check batteries for accessories connected to a PC.")
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct VolumeWidget: Widget {
    var body: some WidgetConfiguration {
        AppIntentConfiguration(kind: "pc.volume", intent: WidgetPC.self, provider: PCProvider<WidgetPC>()) {
            PCWidgetView(entry: $0, kind: .volume).containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("PC volume")
        .description("Check the volume, adjust it or mute the PC.")
        .supportedFamilies([.systemMedium])
    }
}

private struct PCWidgetView: View {
    enum Kind { case buttons, power, volume, battery, accessories }
    @Environment(\.widgetFamily) private var family
    let entry: PCEntry
    let kind: Kind

    var body: some View {
        if entry.off { Text(OrbitOff.message).font(.caption) }
        else if let pc = entry.pc, let d = entry.device, let at = entry.updated {
            let age = ReportAge(updated: at, now: entry.date)
            if family == .accessoryInline {
                age.inline("\(pc.name) \(level(d))")
            } else if family == .accessoryCircular {
                if let charge = d.battery?.level {
                    Gauge(value: Double(charge), in: 0...100) {
                        age
                    } currentValueLabel: {
                        Text("\(charge)%").monospacedDigit().minimumScaleFactor(0.65)
                    }
                    .gaugeStyle(.accessoryCircular)
                    .accessibilityLabel("\(pc.name) battery")
                } else {
                    VStack(spacing: 0) { Text(level(d)).font(.caption2); age }
                }
            } else {
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text(pc.name).font(.caption.weight(.semibold))
                        Spacer(minLength: 2)
                        age.layoutPriority(1)
                    }.lineLimit(1).minimumScaleFactor(0.75)
                    switch kind {
                    case .battery:
                        Label(level(d), systemImage: d.battery?.charging == true ? "bolt.fill" : "battery.75percent")
                            .font(family == .systemSmall ? .title : .headline)
                    case .accessories:
                        if entry.accessories.isEmpty { Text("No battery reports").font(.caption) }
                        ForEach(entry.accessories.prefix(3)) { DeviceLine(device: $0, compact: true) }
                    case .power: buttons(["sleep", "wake", "restart", "shutdown"], pc, d)
                    case .buttons: buttons(entry.buttons, pc, d)
                    case .volume:
                        if let v = d.volume {
                            Text(v.muted == true ? "Muted" : "\(v.level)%").font(.title2.monospacedDigit())
                            buttons(["volume_down", "mute", "volume_up"], pc, d)
                        } else { Text("Volume unavailable").font(.caption) }
                    }
                    if !d.isOnline && kind != .power && kind != .buttons { Text("Offline").font(.caption2) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        } else { Text(entry.pc == nil ? "Edit this widget to choose a PC." : "Open Orbithread to check this PC.").font(.caption) }
    }

    private func level(_ d: Device) -> String {
        d.battery?.level.map { "\($0)%" } ?? (d.kind == "pc" ? "No battery" : "Unknown")
    }

    private func buttons(_ ids: [String], _ pc: PCEntity, _ d: Device) -> some View {
        let actions = ids.filter { QuickMenu.enabled($0) && ($0 == "wake" || d.actions?.contains($0) == true) }
        let columns = family == .systemSmall ? 2 : max(1, actions.count)
        return Group {
            if actions.isEmpty { Text("No actions available").font(.caption) }
            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 4), count: columns), spacing: 4) {
                ForEach(Array(actions.enumerated()), id: \.offset) { _, id in
                    let title = Actions.label(id, custom: d.customActions)
                    let icon = Actions.symbol(id)
                    if ActionGate.requiresApp(id, protected: ActionAuthentication.selection) {
                        Button(intent: OpenShortcutIntent("power:\(id):\(pc.id)")) { tile(title, icon) }
                    } else if id == "lock" {
                        Button(intent: LockPCIntent(pc: pc)) { tile(title, icon) }
                    } else if id == "mute" {
                        Button(intent: MutePCIntent(pc: pc)) { tile(d.volume?.muted == true ? "Unmute" : "Mute", icon) }
                    } else {
                        Button(intent: PCActionIntent(pc: pc, action: PCActionEntity(id: id, name: title))) { tile(title, icon) }
                    }
                }
            }
            .buttonStyle(.plain)
        }
    }

    private func tile(_ title: String, _ icon: String) -> some View {
        VStack(spacing: 2) {
            Image(systemName: icon)
            if family == .systemMedium { Text(title).font(.caption2).lineLimit(1) }
        }
        .frame(maxWidth: .infinity, minHeight: 44)
        .background(.quaternary, in: .rect(cornerRadius: 10))
        .accessibilityLabel(title)
    }
}
