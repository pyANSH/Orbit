// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct SoundOutputs: View {
    @EnvironmentObject private var store: Store
    let device: Device
    @State private var outputs: [SoundOutput] = []
    @State private var selected: String?
    @State private var changing: String?
    @State private var loading = true
    @State private var problem: String?
    @State private var attempt = 0

    private var available: Bool {
        guard let pc = store.devices.first(where: { $0.id == device.id }) else { return false }
        return !store.orbitOff && Features.isOn("media") && store.isPaired(pc) && pc.isOnline && store.reachable(pc)
    }

    var body: some View {
        let ready = available
        List {
            Section {
                if !ready {
                    NoticeRow("Sound output is unavailable on this PC.").panelRow()
                    retry("Try again") { Task { await store.refresh(force: true) } }
                        .disabled(store.refreshing)
                } else if loading {
                    WaitingRow("Getting sound outputs…").panelRow()
                } else if let problem {
                    NoticeRow(problem).panelRow()
                    retry("Reload outputs") { attempt += 1 }
                } else if outputs.isEmpty {
                    NoticeRow("No sound outputs found.", icon: "speaker.slash").panelRow()
                    retry("Try again") { attempt += 1 }
                } else {
                    ForEach(outputs) { output in
                        let current = selected == output.id
                        Button {
                            guard !current else { return }
                            changing = output.id
                            Task { await choose(output) }
                        } label: {
                            RowLabel(output.name, icon: current ? "speaker.wave.2.fill" : "speaker", emphasised: current) {
                                if changing == output.id { ProgressView() }
                                else if current { Image(systemName: "checkmark").accessibilityHidden(true) }
                            }
                        }
                        .buttonStyle(.plain)
                        .disabled(changing != nil)
                        .accessibilityAddTraits(current ? .isSelected : [])
                        .panelRow()
                    }
                }
            } header: {
                ListHeading(device.name)
            }
        }
        .panelList()
        .navigationTitle("Sound output")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: ready ? attempt : nil) { if ready { await load() } }
    }

    private func retry(_ title: String, action: @escaping () -> Void) -> some View {
        Button(action: action) { RowLabel(title, icon: "arrow.clockwise") }
            .buttonStyle(.plain)
            .panelRow()
    }

    private func load() async {
        guard let a = store.agent(device.id) else { return }
        loading = true
        problem = nil
        do {
            let list = try await store.client(a).outputs()
            guard !Task.isCancelled else { return }
            outputs = list
            selected = list.first { $0.selected == true }?.id
        } catch {
            guard !Task.isCancelled else { return }
            problem = store.pcError(error, from: a)
        }
        loading = false
    }

    private func choose(_ output: SoundOutput) async {
        defer { changing = nil }
        guard available, let a = store.agent(device.id) else { return }
        do {
            try await store.client(a).setOutput(output.id)
            selected = output.id
            store.toast = "\(device.name) now uses \(output.name)"
            await store.refresh()
        } catch {
            problem = store.pcError(error, from: a)
        }
    }
}
