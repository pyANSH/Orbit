// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import SwiftUI
import WidgetKit

private struct PinsEntry: TimelineEntry {
    var date = Date()
    var off = false
    var pins: [QuickPin] = []
}

private struct PinsProvider: TimelineProvider {
    func placeholder(in context: Context) -> PinsEntry { PinsEntry() }
    private var entry: PinsEntry {
        guard !AppGroup.readSwitches() else { return PinsEntry(off: true) }
        return PinsEntry(pins: Array((QuickPin.load(OrbitOff.store) ?? []).filter(\.enabled).prefix(4)))
    }
    func getSnapshot(in context: Context, completion: @escaping (PinsEntry) -> Void) { completion(entry) }
    func getTimeline(in context: Context, completion: @escaping (Timeline<PinsEntry>) -> Void) {
        completion(Timeline(entries: [entry], policy: .never))
    }
}

struct ShortcutsWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "shortcuts", provider: PinsProvider()) { entry in
            Group {
                if entry.off { Text(OrbitOff.message) }
                else if entry.pins.isEmpty { Text("Add a shortcut on the Devices tab.") }
                else {
                    LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())]) {
                        ForEach(entry.pins) { pin in
                            Button(intent: OpenShortcutIntent("pin:" + pin.id.uuidString)) {
                                Label {
                                    VStack(alignment: .leading) {
                                        Text(pin.title).font(.subheadline)
                                        Text(pin.destination).font(.caption).foregroundStyle(.secondary)
                                    }.lineLimit(1)
                                } icon: { Image(systemName: pin.symbol) }
                                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                            }.buttonStyle(.plain)
                        }
                    }
                }
            }.containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("Shortcuts")
        .description("Run the first four shortcuts pinned on the Devices tab.")
        .supportedFamilies([.systemMedium])
    }
}
