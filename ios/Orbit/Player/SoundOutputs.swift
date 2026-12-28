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
        List {
            Section(device.name) {
                if !available {
                    Text("Sound output is unavailable on this PC.")
                    Button("Try again") { Task { await store.refresh(force: true) } }
                } else if loading {
                    ProgressView("Getting sound outputs…")
                } else if let problem {
                    Text(problem)
                    Button("Reload outputs") { attempt += 1 }
                } else if outputs.isEmpty {
                    Text("No sound outputs found.")
                    Button("Try again") { attempt += 1 }
                } else {
                    ForEach(outputs) { output in
                        Button {
                            guard selected != output.id else { return }
                            changing = output.id
                            Task { await choose(output) }
                        } label: {
                            HStack {
                                Text(output.name)
                                Spacer()
                                if changing == output.id { ProgressView() }
                                else if selected == output.id { Image(systemName: "checkmark").accessibilityHidden(true) }
                            }
                            .contentShape(.rect)
                        }
                        .disabled(changing != nil)
                        .accessibilityAddTraits(selected == output.id ? .isSelected : [])
                    }
                }
            }
        }
        .navigationTitle("Sound output")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: available ? attempt : nil) { if available { await load() } }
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
