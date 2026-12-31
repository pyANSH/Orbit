// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Untimed modes keep a static label, including in the lowered device sheet.
struct CodingStatusRow: View {
    let title: String
    let mode: CodingMode
    var opensControls = false

    var body: some View {
        if mode.pausedUntil != nil || mode.until != nil || mode.handUntil != nil || mode.autoAt != nil {
            TimelineView(.periodic(from: .now, by: 1)) { tick in row(at: tick.date) }
        } else {
            row(at: .now)
        }
    }

    private func row(at date: Date) -> some View {
        RowLabel(title, icon: Actions.symbol("coding_on"), detail: mode.status(now: date), emphasised: !opensControls) {
            if opensControls { RowChevron() }
        }
        .monospacedDigit()
    }
}

struct CodingControls: View {
    @EnvironmentObject private var store: Store
    @Environment(\.dismiss) private var dismiss
    let id: String
    @State private var time = Calendar.current.date(bySettingHour: 9, minute: 0, second: 0, of: Date()) ?? Date()

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: Metrics.gap) {
                    if let d = store.devices.first(where: { $0.id == id }), let mode = d.codingMode,
                       store.isPaired(d), store.reachable(d), d.isOnline, !store.orbitOff {
                        Panel {
                            CodingStatusRow(title: d.name, mode: mode)
                            if d.actions?.contains("coding_off") == true {
                                if mode.canGoAuto {
                                    RowDivider()
                                    Button { run(d, on: false, until: "auto") } label: {
                                        RowLabel("Resume automatic schedule", icon: "calendar")
                                    }
                                }
                                if mode.isOn {
                                    RowDivider()
                                    Button { run(d, on: false) } label: { RowLabel("Turn off now", icon: "power") }
                                }
                            }
                        }
                        if !mode.isOn, d.actions?.contains("coding_on") == true {
                            SectionHeading("Turn on for")
                            Panel {
                                ForEach([30, 60, 120], id: \.self) { minutes in
                                    if minutes != 30 { RowDivider() }
                                    Button { run(d, minutes: minutes) } label: {
                                        RowLabel(minutes == 30 ? "30 minutes" : minutes == 60 ? "1 hour" : "2 hours", icon: "timer")
                                    }
                                }
                                RowDivider()
                                Button { run(d) } label: { RowLabel("Until I turn it off", icon: "infinity") }
                            }
                            SectionHeading("Custom end time")
                            DatePicker("Time on \\(d.name)", selection: $time, displayedComponents: .hourAndMinute)
                                .padding(.horizontal, 4)
                            Button("Turn on until \\(time.formatted(date: .omitted, time: .shortened))") {
                                run(d, until: CodingMode.clockTime(time))
                            }
                            .buttonStyle(.primary)
                        }
                    } else {
                        NoticeRow("Coding mode is unavailable on this PC.")
                        Button("Try again") { Task { await store.refresh(force: true) } }
                            .buttonStyle(PillButtonStyle())
                            .disabled(store.refreshing)
                    }
                }
                .buttonStyle(.plain)
                .padding(Metrics.margin)
            }
            .navigationTitle("Coding mode")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
        }
        .environment(\.panelGround, .glass)
    }

    private func run(_ d: Device, on: Bool = true, minutes: Int? = nil, until: String? = nil) {
        dismiss()
        Task { await store.run(on ? "coding_on" : "coding_off", on: d, value: minutes, until: until) }
    }
}
