// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import SwiftUI
import WidgetKit

struct PinsEntry: TimelineEntry {
    var date = Date()
    var off = false
    var pins: [QuickPin] = []
    var snapshot: SharedSnapshot?
}

private struct PinsProvider: TimelineProvider {
    func placeholder(in context: Context) -> PinsEntry {
        PinsEntry(pins: [("lock", "Lock"), ("sleep", "Sleep"), ("mute", "Mute"), ("ring", "Ring")].map {
            QuickPin(target: .action(device: "desk", action: $0.0), title: $0.1, destination: "Desk")
        })
    }
    private var entry: PinsEntry {
        guard !AppGroup.readSwitches() else { return PinsEntry(off: true) }
        return PinsEntry(pins: (QuickPin.load(OrbitOff.store) ?? []).filter(\.enabled), snapshot: AppGroup.load())
    }
    func getSnapshot(in context: Context, completion: @escaping (PinsEntry) -> Void) {
        completion(context.isPreview && entry.pins.isEmpty ? placeholder(in: context) : entry)
    }
    func getTimeline(in context: Context, completion: @escaping (Timeline<PinsEntry>) -> Void) {
        completion(Timeline(entries: [entry], policy: .never))
    }
}

struct ShortcutsWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "shortcuts", provider: PinsProvider()) {
            ShortcutsWidgetView(entry: $0).containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("Shortcuts")
        .description("The first shortcuts pinned on the Devices tab: four, or six in the wide size.")
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}

private struct ShortcutsWidgetView: View {
    @Environment(\.widgetFamily) private var family
    let entry: PinsEntry
    var body: some View { ShortcutsFace(entry: entry, wide: family == .systemMedium) }
}

struct ShortcutsFace: View {
    let entry: PinsEntry
    let wide: Bool

    var body: some View {
        if entry.off { WidgetNote(text: OrbitOff.message) }
        else if entry.pins.isEmpty { WidgetNote(text: "Add a shortcut on the Devices tab.") }
        else {
            let pins = Array(entry.pins.prefix(wide ? 6 : 4))
            WidgetGrid(items: pins, columns: pins.count == 1 ? 1 : wide && pins.count != 4 ? min(3, pins.count) : 2) { button($0) }
        }
    }

    /// Straight to the PC when nothing has to be asked; a clipboard, a command and what is locked go through the app.
    @ViewBuilder private func button(_ pin: QuickPin) -> some View {
        switch pin.target {
        case .action(let id, let action):
            if let d = entry.snapshot?.device(id), entry.snapshot?.agent(id) != nil,
               !ActionGate.requiresApp(action, protected: ActionAuthentication.selection) {
                ActionButton(action: action, device: d) { _, _ in face(pin) }
            } else { open(pin) }
        case .scene(let pc, let id):
            if let s = entry.snapshot?.scenes.first(where: { $0.id == id }), s.agentId == pc, !s.destructive {
                Button(intent: RunSceneIntent(scene: SceneEntity(id: s.id, name: s.name))) { face(pin) }.buttonStyle(.plain)
            } else { open(pin) }
        case .command, .clipboard: open(pin)
        }
    }

    private func open(_ pin: QuickPin) -> some View {
        Button(intent: OpenShortcutIntent("pin:" + pin.id.uuidString)) { face(pin) }.buttonStyle(.plain)
    }

    private func face(_ pin: QuickPin) -> some View {
        VStack(spacing: 2) {
            Image(systemName: pin.symbol).font(.body)
            Text(pin.title).font(.caption2.weight(.medium))
            if wide { Text(pin.destination).font(.system(size: 9)).foregroundStyle(.secondary) }
        }
        .lineLimit(1)
        .minimumScaleFactor(0.8)
        .padding(.horizontal, 4)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(.quaternary, in: .rect(cornerRadius: 12))
        .contentShape(.rect)
    }
}
