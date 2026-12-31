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
    /// No PC was chosen, so an accessory says which one it belongs to.
    var everywhere = false
}

struct PCProvider<Configuration: PCConfiguration>: AppIntentTimelineProvider {
    var accessories = false

    func placeholder(in context: Context) -> PCEntry {
        PCEntry(pc: PCEntity(id: "desk", name: "Desk"),
                device: Device(id: "desk", name: "Desk", online: true, battery: Battery(level: 78),
                               actions: ["lock", "sleep", "screen_off", "restart", "shutdown", "volume_up", "volume_down", "mute"], volume: Volume(level: 40)),
                accessories: [Device(id: "buds", name: "Earbuds", kind: "earbuds", source: "accessory", online: true, battery: Battery(level: 65), connected: true, note: "Desk"),
                              Device(id: "mouse", name: "Mouse", kind: "mouse", source: "accessory", online: true, battery: Battery(level: 28), connected: true, note: "Desk")],
                buttons: ["lock", "sleep"], updated: Date(), everywhere: true)
    }

    func snapshot(for configuration: Configuration, in context: Context) async -> PCEntry {
        if context.isPreview { return placeholder(in: context) }
        return await entry(configuration, refresh: false)
    }

    func timeline(for configuration: Configuration, in context: Context) async -> Timeline<PCEntry> {
        let item = await entry(configuration, refresh: true)
        guard !item.off else { return Timeline(entries: [item], policy: .never) }
        // When a delayed shutdown is due its countdown goes, and the PC is asked how it is.
        if let due = IDs.parseDate(item.device?.pending?.at), due > item.date, due < item.date.addingTimeInterval(900) {
            var after = item
            after.date = due
            after.device?.pending = nil
            return Timeline(entries: [item, after], policy: .after(due.addingTimeInterval(20)))
        }
        return Timeline(entries: [item], policy: .after(Date().addingTimeInterval(900)))
    }

    private func entry(_ config: Configuration, refresh: Bool) async -> PCEntry {
        guard !AppGroup.readSwitches() else { return PCEntry(off: true) }
        guard var snap = AppGroup.load(),
              let agent = (config.pc?.id ?? WidgetCards.mainPC(snap.devices, paired: snap.agents.map(\.id))).flatMap(snap.agent) else { return PCEntry(pc: config.pc) }
        let pc = PCEntity(id: agent.id, name: agent.name)
        let everywhere = accessories && config.pc == nil
        var updated = snap.seenAt?[pc.id].map(Date.init(timeIntervalSince1970:)) ?? snap.at
        if refresh {
            // Itself first; when it is off, another PC still says so, and Wake can be offered.
            snap.agents = [agent] + snap.agents.filter { $0.id != agent.id }
            if let list = await OrbitProvider.fetch(snap), everywhere || list.contains(where: { $0.id == pc.id }) {
                snap.devices = list
                updated = Date()
            }
        }
        let d = snap.device(pc.id)
        let ids = config.buttons?.map(\.id) ?? []
        return PCEntry(pc: pc, device: d,
                       accessories: accessories ? WidgetCards.accessories(snap.devices, of: everywhere ? nil : pc.id).map(named(snap)) : [],
                       buttons: ids.isEmpty ? ["lock", "mute"] : ids, updated: updated, everywhere: everywhere)
    }

    /// `note` carries the name of the device an accessory belongs to.
    private func named(_ snap: SharedSnapshot) -> (Device) -> Device {
        { d in
            var d = d
            d.note = d.parentId.flatMap(snap.device)?.name
            return d
        }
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
        .description("Lock, sleep, restart or shut down a PC, cancel a timer, or wake it.")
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
        .configurationDisplayName("Accessories")
        .description("What is connected, its battery, and when the rest last was. Every PC, or the one you choose.")
        .supportedFamilies([.systemSmall, .systemMedium, .systemLarge])
    }
}

struct VolumeWidget: Widget {
    var body: some WidgetConfiguration {
        AppIntentConfiguration(kind: "pc.volume", intent: WidgetPC.self, provider: PCProvider<WidgetPC>()) {
            PCWidgetView(entry: $0, kind: .volume).containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("PC volume")
        .description("Check the volume, adjust it or mute the PC.")
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct PCWidgetView: View {
    @Environment(\.widgetFamily) private var family
    let entry: PCEntry
    let kind: PCWidgetFace.Kind

    var body: some View { PCWidgetFace(entry: entry, kind: kind, family: family) }
}

struct PCWidgetFace: View {
    enum Kind { case buttons, power, volume, battery, accessories }
    let entry: PCEntry
    let kind: Kind
    let family: WidgetFamily

    var body: some View {
        if entry.off { WidgetNote(text: OrbitOff.message) }
        else if kind == .accessories, let at = entry.updated { accessories(ReportAge(updated: at, now: entry.date)) }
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
            } else if kind == .volume {
                volume(d, age)
            } else {
                VStack(alignment: .leading, spacing: 4) {
                    header(pc.name, age)
                    switch kind {
                    case .battery:
                        Label(level(d), systemImage: d.battery?.charging == true ? "bolt.fill" : "battery.75percent")
                            .font(family == .systemSmall ? .title : .headline)
                        if !d.isOnline { Text("Offline").font(.caption2) }
                    case .power: power(d)
                    case .buttons: buttons(entry.buttons, d)
                    case .volume, .accessories: EmptyView()
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            }
        } else { WidgetNote(text: entry.pc == nil ? "Open Orbithread and pair a PC to see it here." : "Open Orbithread to check this PC.") }
    }

    private func header(_ title: String, _ age: ReportAge) -> some View {
        HStack {
            Text(title).font(.caption.weight(.semibold))
            Spacer(minLength: 2)
            age.layoutPriority(1)
        }.lineLimit(1).minimumScaleFactor(0.75)
    }

    private func level(_ d: Device) -> String {
        d.battery?.level.map { "\($0)%" } ?? (d.kind == "pc" ? "No battery" : "Unknown")
    }

    private func buttons(_ ids: [String], _ d: Device) -> some View {
        let actions = ids.filter { QuickMenu.enabled($0) && ($0 == "wake" || d.actions?.contains($0) == true) }
        let small = family == .systemSmall
        return Group {
            if actions.isEmpty { Text("No actions available").font(.caption) }
            WidgetGrid(items: actions, columns: small ? min(2, max(1, actions.count)) : actions.count > 4 ? 3 : max(1, actions.count)) { id in
                ActionButton(action: id, device: d) { title, symbol in
                    WidgetTile(title: title, symbol: symbol, named: !small || actions.count < 3, danger: Actions.destructive.contains(id))
                }
            }
        }
    }

    // MARK: power

    @ViewBuilder private func power(_ d: Device) -> some View {
        Text(WidgetCards.facts(d)).font(.caption2).foregroundStyle(.secondary).lineLimit(1).minimumScaleFactor(0.75)
        if d.isOnline, let p = d.pending, let due = IDs.parseDate(p.at), due > entry.date {
            VStack(alignment: .leading, spacing: 0) {
                Text(DeviceStatus.pendingVerb(p.action)).font(.caption).foregroundStyle(.orange)
                Text(timerInterval: entry.date...due, countsDown: true).font(.title2.weight(.semibold).monospacedDigit())
            }
            if d.actions?.contains("cancel") == true {
                ActionButton(action: "cancel", device: d) { title, symbol in
                    Label(title, systemImage: symbol).font(.subheadline.weight(.medium)).lineLimit(1).minimumScaleFactor(0.8)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .background(.quaternary, in: .rect(cornerRadius: 12))
                }
            }
        } else {
            buttons(WidgetCards.power(d, count: family == .systemSmall ? 4 : 6), d)
        }
    }

    // MARK: volume

    @ViewBuilder private func volume(_ d: Device, _ age: ReportAge) -> some View {
        if let v = d.volume, d.isOnline {
            let muted = v.muted == true
            let ring = ZStack {
                Circle().trim(from: 0, to: 0.75).stroke(.quaternary, style: StrokeStyle(lineWidth: 6, lineCap: .round)).rotationEffect(.degrees(135))
                Circle().trim(from: 0, to: 0.75 * Double(min(max(v.level, 0), 100)) / 100)
                    .stroke(muted ? Color.secondary : .green, style: StrokeStyle(lineWidth: 6, lineCap: .round)).rotationEffect(.degrees(135))
                if muted { Image(systemName: "speaker.slash.fill") } else { Text("\(v.level)").font(.headline.monospacedDigit()) }
            }
            .padding(3)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(muted ? "Muted" : "Volume \(v.level)%")
            let words = VStack(alignment: .leading, spacing: 0) {
                Text(d.name).font(family == .systemSmall ? .caption : .subheadline).fontWeight(.semibold)
                    .lineLimit(family == .systemSmall ? 2 : 1)
                if d.media?.isPlaying == true, Features.isOn("media") { Text(d.media!.line).font(.caption).foregroundStyle(.secondary) }
                else if muted { Text("Muted").font(.caption).foregroundStyle(.secondary) }
                age
            }.lineLimit(1)
            if family == .systemSmall {
                VStack(alignment: .leading, spacing: 8) {
                    HStack(alignment: .top, spacing: 8) { ring.frame(width: 54, height: 54); words }
                    buttons(["volume_down", "mute", "volume_up"], named: false, d)
                }
            } else {
                HStack(spacing: 14) {
                    ring.frame(width: 84, height: 84)
                    VStack(alignment: .leading, spacing: 8) { words; buttons(["volume_down", "mute", "volume_up"], named: true, d) }
                }
            }
        } else {
            VStack(alignment: .leading, spacing: 4) { header(d.name, age); WidgetNote(text: d.isOnline ? "This PC doesn’t report its volume." : "Offline") }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    private func buttons(_ ids: [String], named: Bool, _ d: Device) -> some View {
        let actions = ids.filter { d.actions?.contains($0) == true }
        return WidgetGrid(items: actions, columns: max(1, actions.count)) { id in
            ActionButton(action: id, device: d) { title, symbol in
                WidgetTile(title: id == "volume_up" ? "Up" : id == "volume_down" ? "Down" : title, symbol: symbol, named: named)
            }
        }
    }

    // MARK: accessories

    private func accessories(_ age: ReportAge) -> some View {
        let connected = entry.accessories.filter(DeviceStatus.here).count
        return VStack(alignment: .leading, spacing: 6) {
            header(entry.everywhere ? "\(connected) connected" : "\(entry.pc?.name ?? "PC"): \(connected) connected", age)
            if entry.accessories.isEmpty { WidgetNote(text: "No accessories yet.") }
            ForEach(entry.accessories.prefix(family == .systemLarge ? 8 : 3)) { d in
                let here = DeviceStatus.here(d)
                HStack(spacing: family == .systemSmall ? 6 : 8) {
                    Image(systemName: DeviceLine.icon(d.kind)).font(.subheadline).frame(width: 20).foregroundStyle(here ? .primary : .secondary)
                    VStack(alignment: .leading, spacing: 0) {
                        Text(d.name).font(family == .systemSmall ? .caption : .subheadline).fontWeight(here ? .medium : .regular)
                            .foregroundStyle(here ? .primary : .secondary).minimumScaleFactor(0.8)
                        if family != .systemSmall {
                            Text(here ? (entry.everywhere ? d.note.map { "On \($0)" } : nil) ?? "Connected" : DeviceStatus.lastConnected(d, now: entry.date) ?? "Not connected")
                                .font(.caption2).foregroundStyle(.secondary)
                        }
                    }
                    Spacer(minLength: 4)
                    if here, let l = DeviceStatus.level(d) {
                        Text("\(l)%").font(.caption.weight(.medium).monospacedDigit()).foregroundStyle(l > DeviceStatus.warnBattery ? .primary : d.batteryColor)
                    }
                }
                .lineLimit(1)
                .accessibilityElement(children: .combine)
            }
            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}
