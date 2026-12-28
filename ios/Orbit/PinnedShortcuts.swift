// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import WidgetKit

struct PinnedShortcuts: View {
    @EnvironmentObject private var store: Store
    @State private var pins = QuickPin.load(OrbitOff.store) ?? []
    @State private var editing = false

    var body: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 8) {
                ForEach(pins.filter(\.enabled)) { pin in
                    Button { QuickActionRouter.shared.pending = "pin:" + pin.id.uuidString } label: {
                        Label {
                            VStack(alignment: .leading, spacing: 0) {
                                Text(pin.title).font(.subheadline.weight(.medium))
                                Text(pin.destination).font(.caption).foregroundStyle(.secondary)
                            }
                        } icon: { Image(systemName: pin.symbol) }
                        .padding(.horizontal, 12)
                        .frame(minHeight: 48)
                        .card(radius: Metrics.tileRadius)
                    }
                    .buttonStyle(.plain)
                }
                Button(pins.isEmpty ? "Add a shortcut" : "Edit shortcuts", systemImage: pins.isEmpty ? "plus" : "pencil") { editing = true }
                    .frame(minHeight: 44)
            }
        }
        .scrollIndicators(.hidden)
        .pageSheet(editing) { editing = false }
        .sheet(isPresented: $editing) { PinEditor(pins: $pins) }
        .onChange(of: pins) {
            QuickPin.save(pins, to: OrbitOff.store)
            WidgetBridge.update(store)
            WidgetCenter.shared.reloadTimelines(ofKind: "shortcuts")
        }
    }
}

private struct PinEditor: View {
    @EnvironmentObject private var store: Store
    @Environment(\.dismiss) private var dismiss
    @Binding var pins: [QuickPin]
    @State private var catalog = SearchModel()
    @State private var loading = false

    var body: some View {
        NavigationStack {
            List {
                if !pins.isEmpty {
                    Section {
                        ForEach(pins) { pin in
                            RowLabel(pin.title, icon: pin.symbol, detail: pin.destination, emphasised: true)
                                .panelRow()
                        }
                        .onMove { pins.move(fromOffsets: $0, toOffset: $1) }
                        .onDelete { pins.remove(atOffsets: $0) }
                    } header: {
                        ListHeading("Pinned") { EditButton().font(.subheadline) }
                    } footer: {
                        Text("The first \(QuickMenu.max) enabled shortcuts appear when you hold the app icon.")
                    }
                }
                if !store.scenes.isEmpty {
                    Section("Scenes") {
                        ForEach(store.scenes) { s in
                            add(QuickPin(target: .scene(pc: s.agentId, id: s.scene.id), title: s.scene.name,
                                         destination: store.agent(s.agentId)?.name ?? "Scene"))
                        }
                    }
                }
                ForEach(store.agents) { pc in
                    Section(pc.name) {
                        if Features.isOn("files") {
                            add(QuickPin(target: .clipboard(pc: pc.id), title: "Send clipboard", destination: pc.name))
                        }
                        ForEach(catalog.commands[pc.id] ?? []) { command in
                            add(QuickPin(target: .command(pc: pc.id, id: command.id), title: command.title, destination: pc.name))
                        }
                        if let device = store.devices.first(where: { $0.id == pc.id }) {
                            actions(device)
                        }
                    }
                }
                ForEach(store.devices.filter { !store.isPaired($0) && !store.actions(for: $0).isEmpty }) { d in
                    Section(d.name) { actions(d) }
                }
                if loading { WaitingRow("Checking your PCs…").panelRow() }
                else {
                    if let error = store.lastError { Text(error).foregroundStyle(.secondary) }
                    Button("Refresh shortcuts") { Task { await load(refresh: true) } }
                }
            }
            .panelList()
            .navigationTitle("Shortcuts")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
            }
            .task { await load(refresh: false) }
        }
    }

    private func load(refresh: Bool) async {
        loading = true
        if refresh { await store.refresh(force: true) }
        await catalog.loadCommands(store, now: true)
        loading = false
    }

    private func actions(_ d: Device) -> some View {
        let offered = store.isPaired(d) ? QuickMenu.options(d) : store.actions(for: d)
        return ForEach(offered, id: \.self) { action in
            add(QuickPin(target: .action(device: d.id, action: action),
                         title: Actions.label(action, custom: d.customActions), destination: d.name))
        }
    }

    private func add(_ pin: QuickPin) -> some View {
        let added = pins.contains { $0.target == pin.target }
        return Button { pins.append(pin) } label: {
            HStack {
                Label(pin.title, systemImage: pin.symbol)
                Spacer()
                Image(systemName: added ? "checkmark.circle.fill" : "plus.circle")
                    .foregroundStyle(added ? Palette.live : Palette.text)
            }
            .frame(minHeight: 44)
        }
        .disabled(added)
        .accessibilityLabel(added ? "\(pin.title), pinned" : "Pin \(pin.title)")
    }
}
