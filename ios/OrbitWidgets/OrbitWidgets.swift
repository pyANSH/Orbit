// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import SwiftUI
import WidgetKit

// Home-screen widgets: your devices with battery and online state, and buttons for a PC (lock, mute) and scenes.
// They show what Orbit last saw (the app shares it while open) and, when a paired PC can be reached, ask it for the
// current list when iOS lets them refresh (about every 15 minutes or more). The buttons run App Intents in this
// extension, straight to the PC.

@main
struct OrbitWidgets: WidgetBundle {
    var body: some Widget {
        DevicesWidget()
        ActionsWidget()
        ConfigurablePCWidget()
        PowerWidget()
        BatteryWidget()
        AccessoryWidget()
        VolumeWidget()
        NowPlayingWidget()
        ClockWidget()
        TickerWidget()
        FindWidget()
        BatteryRingsWidget()
        BatteryBarsWidget()
        ShortcutsWidget()
        LockControl()
        MuteControl()
        CodingControl()
        ScreenshotControl()
        SceneControl()
        ClipboardControl()
    }
}

struct OrbitEntry: TimelineEntry {
    var date: Date
    var snapshot: SharedSnapshot?
    /// Turn Orbit off: the widget says so and fetches nothing.
    var off = false

    /// Devices to show: no accessories, PCs first.
    var devices: [Device] {
        let list = (snapshot?.devices ?? []).filter { !$0.isAccessory && $0.id != snapshot?.phoneId }
        return list.filter(\.isAgent) + list.filter { !$0.isAgent }
    }
}

struct OrbitProvider: TimelineProvider {
    func placeholder(in context: Context) -> OrbitEntry {
        OrbitEntry(date: Date(), snapshot: SharedSnapshot(
            phoneId: "", agents: [PairedAgent(id: "pc", name: "Desk", host: "", port: 0)],
            devices: [Device(id: "pc", name: "Desk", kind: "pc", agent: true, online: true, battery: nil),
                      Device(id: "lap", name: "Laptop", kind: "laptop", agent: true, online: true, battery: Battery(level: 80, charging: false))],
            scenes: [], at: Date()))
    }

    func getSnapshot(in context: Context, completion: @escaping (OrbitEntry) -> Void) {
        guard !AppGroup.readSwitches() else { completion(OrbitEntry(date: Date(), snapshot: nil, off: true)); return }
        completion(context.isPreview && AppGroup.load() == nil ? placeholder(in: context) : OrbitEntry(date: Date(), snapshot: AppGroup.load()))
    }

    func getTimeline(in context: Context, completion: @escaping (Timeline<OrbitEntry>) -> Void) {
        Task {
            if AppGroup.readSwitches() {
                completion(Timeline(entries: [OrbitEntry(date: Date(), snapshot: nil, off: true)], policy: .never))
                return
            }
            var entry = OrbitEntry(date: Date(), snapshot: AppGroup.load())
            if var snap = entry.snapshot, let devices = await Self.fetch(snap) {
                snap.devices = devices
                snap.at = Date()
                for d in devices where d.isAgent && d.isOnline {
                    snap.seenAt?[d.id] = snap.at.timeIntervalSince1970
                }
                entry.snapshot = snap
            }
            completion(Timeline(entries: [entry], policy: .after(Date().addingTimeInterval(15 * 60))))
        }
    }

    /// The device list from the first paired PC that answers within a few seconds; nil when none can be reached.
    static func fetch(_ snap: SharedSnapshot) async -> [Device]? {
        for a in snap.agents {
            guard let c = await PCRoute.reach(snap.ways(a.id)) else { continue }
            let r = await withTaskGroup(of: [Device]?.self) { g -> [Device]? in
                g.addTask { try? await c.devices().devices }
                g.addTask {
                    try? await Task.sleep(nanoseconds: 6_000_000_000)
                    return nil
                }
                let first = await g.next() ?? nil
                g.cancelAll()
                return first
            }
            if let r { return r.filter { !($0.hidden ?? false) } }
        }
        return nil
    }
}

struct DevicesWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "devices", provider: OrbitProvider()) { entry in
            DevicesWidgetView(entry: entry)
                .containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("Devices")
        .description("Your devices, online or not, with their battery and a button to lock, wake or ring each.")
        .supportedFamilies([.systemSmall, .systemMedium, .systemLarge])
    }
}

struct ActionsWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "actions", provider: OrbitProvider()) { entry in
            ActionsWidgetView(entry: entry)
                .containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("PC buttons")
        .description("Lock or mute your PCs and run a scene.")
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct DevicesWidgetView: View {
    @Environment(\.widgetFamily) private var family
    let entry: OrbitEntry

    var body: some View { DevicesFace(entry: entry, family: family) }
}

struct DevicesFace: View {
    let entry: OrbitEntry
    let family: WidgetFamily

    var body: some View {
        let devices = Array(entry.devices.prefix(family == .systemLarge ? 8 : 4))
        VStack(alignment: .leading, spacing: family == .systemSmall ? 6 : 4) {
            if entry.off {
                Text(OrbitOff.message).font(.caption).foregroundStyle(.secondary)
            } else if entry.snapshot == nil {
                OpenOrbitNote()
            } else if devices.isEmpty {
                Text("No devices yet").font(.footnote).foregroundStyle(.secondary)
            } else if family == .systemSmall {
                ForEach(devices) { d in DeviceLine(device: d, compact: true) }
            } else {
                if family == .systemLarge {
                    HStack {
                        Text("\(entry.devices.filter(\.isOnline).count) of \(entry.devices.count) online").font(.headline)
                        Spacer(minLength: 4)
                        Button(intent: RefreshIntent()) { Image(systemName: "arrow.clockwise").frame(width: 44, height: 32, alignment: .trailing).contentShape(.rect) }
                            .buttonStyle(.plain)
                            .accessibilityLabel("Refresh")
                    }
                }
                ForEach(devices) { d in row(d) }
            }
            if family != .systemMedium { Spacer(minLength: 0) }
            if let snap = entry.snapshot, !devices.isEmpty {
                ReportAge(updated: WidgetReport.updated(devices: devices, seenAt: snap.seenAt, fallback: snap.at), now: entry.date)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private func row(_ d: Device) -> some View {
        HStack(spacing: 10) {
            DeviceRing(device: d, size: 28)
            Text(d.name).font(.subheadline.weight(.medium)).foregroundStyle(d.isOnline ? .primary : .secondary)
            Spacer(minLength: 4)
            if !d.isOnline { Text("Offline").font(.caption).foregroundStyle(.secondary) }
            else if let l = DeviceStatus.level(d) {
                Text("\(l)%").font(.caption.monospacedDigit()).foregroundStyle(l > DeviceStatus.warnBattery || DeviceStatus.charging(d) ? .secondary : d.batteryColor)
            }
            if let action = WidgetCards.primary(d, paired: entry.snapshot?.agent(d.id) != nil) {
                ActionButton(action: action, device: d) { _, symbol in
                    Image(systemName: symbol).font(.subheadline).frame(width: 46).frame(maxHeight: .infinity)
                        .background(.quaternary, in: .rect(cornerRadius: 9)).contentShape(.rect)
                }
            } else {
                Color.clear.frame(width: 46)
            }
        }
        .lineLimit(1)
        .frame(maxHeight: 34)
    }
}

struct DeviceLine: View {
    let device: Device
    let compact: Bool

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: Self.icon(device.kind))
                .font(.caption)
                .frame(width: 16)
                .foregroundStyle(device.isOnline ? .primary : .secondary)
            Text(device.name).font(compact ? .caption.weight(.medium) : .subheadline.weight(.medium)).lineLimit(1)
            Spacer(minLength: 4)
            if let b = device.battery, let l = b.level {
                Text("\(l)%")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(l <= 15 && b.charging != true ? .red : .secondary)
                if b.charging == true { Image(systemName: "bolt.fill").font(.caption2).foregroundStyle(.secondary) }
            } else {
                Circle().fill(device.isOnline ? Color.green : Color.secondary.opacity(0.5)).frame(width: 7, height: 7)
                    .accessibilityLabel(device.isOnline ? "Online" : "Offline")
            }
        }
    }

    /// Generic symbols, as in the app (Apple's own product symbols are only for Apple's products).
    static func icon(_ kind: String?) -> String {
        switch kind {
        case "pc": return "desktopcomputer"
        case "laptop": return "laptopcomputer"
        case "server": return "server.rack"
        case "phone": return "candybarphone"
        case "tablet": return "rectangle.portrait"
        case "watch": return "watch.analog"
        case "earbuds": return "earbuds"
        case "headphones": return "headphones"
        case "mouse": return "computermouse.fill"
        case "keyboard": return "keyboard"
        case "gamepad": return "gamecontroller.fill"
        default: return "dot.radiowaves.left.and.right"
        }
    }
}

struct ActionsWidgetView: View {
    @Environment(\.widgetFamily) private var family
    let entry: OrbitEntry

    var body: some View {
        let pcs = Array((entry.snapshot?.agents ?? []).prefix(family == .systemSmall ? 1 : 2))
        let scenes = family == .systemSmall ? [] : Array((entry.snapshot?.scenes ?? []).filter { !$0.destructive }.prefix(2))
        VStack(alignment: .leading, spacing: 8) {
            if entry.off {
                Text(OrbitOff.message).font(.caption).foregroundStyle(.secondary)
            } else if entry.snapshot == nil || pcs.isEmpty {
                OpenOrbitNote()
            } else {
                ForEach(pcs) { a in
                    VStack(alignment: .leading, spacing: 4) {
                        Text(a.name).font(.caption.weight(.semibold)).lineLimit(1)
                        HStack(spacing: 6) {
                            let pc = PCEntity(id: a.id, name: a.name)
                            Button(intent: LockPCIntent(pc: pc)) {
                                Label("Lock", systemImage: "lock.fill").frame(maxWidth: .infinity)
                            }
                            Button(intent: MutePCIntent(pc: pc)) {
                                Label("Mute", systemImage: "speaker.slash.fill").frame(maxWidth: .infinity)
                            }
                        }
                        .labelStyle(.iconOnly)
                        .buttonStyle(.bordered)
                    }
                }
                if !scenes.isEmpty {
                    HStack(spacing: 6) {
                        ForEach(scenes) { s in
                            Button(intent: RunSceneIntent(scene: SceneEntity(id: s.id, name: s.name))) {
                                Text(s.name).font(.caption).lineLimit(1).frame(maxWidth: .infinity)
                            }
                            .buttonStyle(.bordered)
                        }
                    }
                }
            }
            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}

/// Shown until the app has shared its PCs (never opened since install, or the build lost its app group).
struct OpenOrbitNote: View {
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Image(systemName: "circle.circle").font(.title3)
            Text("Open Orbithread and pair a PC to see it here.").font(.caption).foregroundStyle(.secondary)
        }
    }
}
