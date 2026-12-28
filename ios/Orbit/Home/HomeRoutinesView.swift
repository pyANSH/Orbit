// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct HomeRoutinesView: View {
    let device: Device
    let home: HomeState?
    @State private var editing: RoutineDraft?
    @EnvironmentObject private var store: Store
    @State private var rules: HomeRules?
    @State private var runs: [HomeRun]?
    @State private var error: String?
    @State private var logError: String?
    @State private var busy = false
    @State private var loadingLog = false
    @State private var changing: String?

    var body: some View {
        List {
            Section {
                if let error {
                    NoticeRow(error).panelRow()
                    Button("Reload routines") { Task { await load() } }
                }
                if let rules {
                    if rules.rows.isEmpty {
                        ContentUnavailableView {
                            Label("No routines yet", systemImage: "clock.arrow.circlepath")
                        } description: {
                            Text("Choose what happens when you leave home or a sensor changes.")
                        } actions: {
                            Button("Create routine") { editing = RoutineDraft() }.buttonStyle(.primaryInline)
                        }
                        .listRowBackground(Color.clear)
                    }
                    ForEach(rules.rows) { rule in
                        routine(rule, in: rules).panelRow()
                    }
                } else if error == nil {
                    WaitingRow("Loading routines…").panelRow()
                }
            } header: {
                ListHeading(device.name)
            }
            .disabled(busy)
            Section {
                if let logError {
                    NoticeRow(logError).panelRow()
                    Button("Reload runs") { Task { await loadLog() } }.disabled(loadingLog)
                }
                if let runs {
                    if runs.isEmpty && logError == nil {
                        Text("No runs since \(device.name) started Orbithread.").foregroundStyle(Palette.muted)
                    }
                    ForEach(runs.indices, id: \.self) { index in
                        RoutineRunRow(run: runs[index]).panelRow()
                    }
                } else if logError == nil {
                    WaitingRow("Loading recent runs…").panelRow()
                }
            } header: {
                ListHeading("Recent runs")
            }
        }
        .panelList()
        .navigationTitle("Routines")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if rules?.rows.isEmpty == false {
                Button("New routine", systemImage: "plus") { editing = RoutineDraft() }.disabled(busy)
            }
        }
        .sheet(item: $editing) { draft in
            RoutineEditor(draft: draft, home: home, pc: device.name) { change in
                guard let client else { throw APIError(message: "Pair \(device.name) with this iPhone first.", kind: .unreachable) }
                // The list as it is now: a change to another routine must not lock out this draft. The draft itself
                // carries what it started from, and is refused when this routine changed.
                rules = try await client.changeHomeRules(change, in: try await client.homeRules())
                error = nil
            }
        }
        .task { await load() }
        .refreshable { await load() }
    }

    private func routine(_ rule: HomeRoutine, in rules: HomeRules) -> some View {
        HStack(spacing: 12) {
            Button {
                do { editing = try rules.draft(rule.id) }
                catch { self.error = HomeRules.explain(error, pc: device.name) }
            } label: {
                HStack(spacing: 12) {
                    Image(systemName: rule.symbol)
                        .font(.title3)
                        .frame(width: Metrics.rowIcon)
                        .foregroundStyle(rule.enabled ? Palette.text : Palette.muted)
                    VStack(alignment: .leading, spacing: 4) {
                        Text(rule.name.isEmpty ? "Routine" : rule.name).font(.headline)
                        Text(rule.triggerLabel(in: home)).font(.subheadline).foregroundStyle(Palette.muted)
                        if let count = rule.stepCount {
                            Text(count == 1 ? "1 step" : "\(count) steps").font(.caption).foregroundStyle(Palette.muted)
                        }
                    }
                    Spacer(minLength: 0)
                    RowChevron()
                }
                .multilineTextAlignment(.leading)
                .frame(minHeight: 44)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityHint("Edit routine")
            if changing == rule.id {
                ProgressView().frame(width: 52).accessibilityLabel("Saving \(rule.name)")
            } else {
                Toggle(rule.name, isOn: Binding(get: { rule.enabled }, set: { on in
                    Task { await save(rule.id, on, rules) }
                })).labelsHidden()
            }
        }
        .padding(.horizontal, Metrics.margin)
        .padding(.vertical, 12)
    }

    private var client: AgentClient? { store.agent(device.id).map { store.client($0) } }

    private func load() async {
        guard !busy else { return }
        guard let client else { error = "Pair \(device.name) with this iPhone first."; logError = error; return }
        busy = true
        do {
            rules = try await client.homeRules()
            error = nil
        } catch {
            self.error = HomeRules.explain(error, pc: device.name)
        }
        busy = false
        if !Task.isCancelled { await loadLog() }
    }

    private func loadLog() async {
        guard let client else { logError = "Pair \(device.name) with this iPhone first."; return }
        guard !loadingLog else { return }
        loadingLog = true
        defer { loadingLog = false }
        logError = nil
        do { runs = try await client.homeRuns() }
        catch { logError = HomeRules.explain(error, pc: device.name) }
    }

    private func save(_ id: String, _ on: Bool, _ before: HomeRules) async {
        guard !busy else { return }
        guard let client else { error = "Pair \(device.name) with this iPhone first."; return }
        busy = true
        changing = id
        defer { busy = false; changing = nil }
        do {
            rules = try await client.setHomeRule(id, enabled: on, in: before)
            error = nil
        }
        catch { self.error = HomeRules.explain(error, pc: device.name) }
    }
}

private extension HomeRoutine {
    func triggerLabel(in home: HomeState?) -> String {
        if triggerType == "camera_motion", let triggerDevice,
           let camera = home?.cameras?.first(where: { $0.id == triggerDevice }) {
            return "Motion at \(camera.title)"
        }
        return trigger
    }

    var symbol: String {
        switch triggerType {
        case "leave_home": "figure.walk.departure"
        case "arrive_home": "house"
        case "camera_motion": "video"
        case "sensor": "sensor"
        case "device_state": "power"
        case "inverter", "battery_below", "battery_full": "battery.50"
        case "time": "clock"
        default: "bolt"
        }
    }
}

private struct RoutineRunRow: View {
    let run: HomeRun

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Image(systemName: run.ok ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                .foregroundStyle(run.ok ? Palette.live : Palette.danger)
                .frame(width: Metrics.rowIcon)
                .accessibilityLabel(run.ok ? "Succeeded" : "Failed")
            VStack(alignment: .leading, spacing: 4) {
                Text(run.name ?? "Routine").font(.body.weight(.medium))
                if let date = IDs.parseDate(run.time) {
                    Text(date.formatted(date: .abbreviated, time: .shortened)).font(.caption).foregroundStyle(Palette.muted)
                }
                if let trigger = run.trigger, !trigger.isEmpty {
                    Text(trigger).font(.subheadline).foregroundStyle(Palette.muted)
                }
                if !run.ok || run.message?.isEmpty == false {
                    Text(run.message.flatMap { $0.isEmpty ? nil : $0 } ?? "Check the routine on the PC.")
                        .font(.subheadline).foregroundStyle(run.ok ? Palette.muted : Palette.danger)
                }
            }
        }
        .padding(.horizontal, Metrics.margin)
        .padding(.vertical, 12)
        .accessibilityElement(children: .combine)
    }
}
