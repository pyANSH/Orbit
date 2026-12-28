// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct CodingControls: View {
    @EnvironmentObject private var store: Store
    @Environment(\.dismiss) private var dismiss
    let id: String
    @State private var time = Calendar.current.date(bySettingHour: 9, minute: 0, second: 0, of: Date()) ?? Date()

    var body: some View {
        NavigationStack {
            Form {
                if let d = store.devices.first(where: { $0.id == id }), let mode = d.codingMode,
                   store.isPaired(d), store.reachable(d), d.isOnline, !store.orbitOff {
                    Section(d.name) {
                        TimelineView(.periodic(from: .now, by: 1)) { tick in
                            Text(mode.status(now: tick.date)).monospacedDigit()
                        }
                        if d.actions?.contains("coding_off") == true {
                            if mode.canGoAuto { Button("Back to auto") { run(d, on: false, until: "auto") } }
                            if mode.isOn { Button("Turn off now") { run(d, on: false) } }
                        }
                    }
                    if !mode.isOn, d.actions?.contains("coding_on") == true {
                        Section("Turn on for") {
                            Button("30 minutes") { run(d, minutes: 30) }
                            Button("1 hour") { run(d, minutes: 60) }
                            Button("2 hours") { run(d, minutes: 120) }
                            Button("Until I turn it off") { run(d) }
                        }
                        Section {
                            DatePicker("Until", selection: $time, displayedComponents: .hourAndMinute)
                            Button("Turn on until \(time.formatted(date: .omitted, time: .shortened))") {
                                run(d, until: CodingMode.clockTime(time))
                            }
                        } footer: {
                            Text("Uses the clock on \(d.name).")
                        }
                    }
                } else {
                    Text("Coding mode is unavailable on this PC.")
                    Button("Try again") { Task { await store.refresh(force: true) } }
                }
            }
            .navigationTitle("Coding mode")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
        }
    }

    private func run(_ d: Device, on: Bool = true, minutes: Int? = nil, until: String? = nil) {
        dismiss()
        Task { await store.run(on ? "coding_on" : "coding_off", on: d, value: minutes, until: until) }
    }
}
