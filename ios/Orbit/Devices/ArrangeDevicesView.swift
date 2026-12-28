// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The main PC, the devices' order, and which devices and scenes the Devices tab shows. Every change is saved at once.
struct ArrangeDevicesView: View {
    @EnvironmentObject private var store: Store
    @Environment(ArrangementStore.self) private var arrangement
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        let now = arrangement.current
        let groups = now.groups(store.devices)
        let pcs = groups.map(\.device).filter { $0.isAgent && !$0.isAccessory }
        let accessories = groups.flatMap(\.accessories)
        NavigationStack {
            List {
                if pcs.count > 1 {
                    Section {
                        Picker("Main PC", selection: Binding(get: { pcs.contains { $0.id == now.main } ? now.main : nil },
                                                             set: { id in arrangement.change { $0.setMain(id) } })) {
                            Text("First online PC").tag(String?.none)
                            ForEach(pcs) { Text($0.name).tag(String?.some($0.id)) }
                        }
                    }
                }
                Section("Devices") {
                    ForEach(groups) { g in
                        shownToggle(g.device).accessibilityActions { moves(g.id, in: groups.map(\.id)) }
                    }
                    .onMove { from, to in arrangement.change { $0.move(groups.map(\.id), from: from, to: to) } }
                }
                if !accessories.isEmpty {
                    Section("Accessories") {
                        ForEach(accessories) { a in
                            shownToggle(a).disabled(a.parentId.map(now.hidden.contains) ?? false)
                        }
                    }
                }
                if !store.scenes.isEmpty {
                    Section("Scenes") {
                        Toggle("Show scenes", isOn: Binding(get: { now.showsScenes },
                                                            set: { on in arrangement.change { $0.showsScenes = on } }))
                        if now.showsScenes {
                            ForEach(store.scenes) { s in
                                Toggle(s.scene.name, isOn: Binding(get: { !now.hiddenScenes.contains(s.id) }, set: { on in
                                    arrangement.change { if on { $0.hiddenScenes.remove(s.id) } else { $0.hiddenScenes.insert(s.id) } }
                                }))
                            }
                        }
                    }
                }
            }
            .panelList()
            .overlay {
                if groups.isEmpty && store.scenes.isEmpty {
                    ContentUnavailableView("No devices to arrange", systemImage: "desktopcomputer",
                                           description: store.agents.isEmpty ? Text("Pair a PC to choose what appears in Devices.") : nil)
                }
            }
            // Always movable: the handles are the point of this page.
            .environment(\.editMode, .constant(.active))
            .navigationTitle("Arrange devices")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
            }
        }
    }

    private func shownToggle(_ d: Device) -> some View {
        Toggle(isOn: Binding(get: { !arrangement.current.hidden.contains(d.id) },
                             set: { on in arrangement.change { $0.setHidden(d.id, !on) } })) {
            Label(d.name, systemImage: d.symbol).foregroundStyle(Palette.text)
        }
        .accessibilityLabel("Show \(d.name)")
    }

    @ViewBuilder private func moves(_ id: String, in ids: [String]) -> some View {
        if let i = ids.firstIndex(of: id) {
            if i > 0 {
                Button("Move up") { arrangement.change { $0.move(ids, from: [i], to: i - 1) } }
            }
            if i < ids.count - 1 {
                Button("Move down") { arrangement.change { $0.move(ids, from: [i], to: i + 2) } }
            }
        }
    }
}
