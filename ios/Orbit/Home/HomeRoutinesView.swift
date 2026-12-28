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

    var body: some View {
        List {
            Section(device.name) {
                if let error {
                    Text(error)
                    Button("Reload routines") { Task { await load() } }
                } else if let rules {
                    Button { editing = RoutineDraft() } label: { Label("New routine", systemImage: "plus") }
                    ForEach(rules.rows) { rule in
                        HStack {
                            Button {
                                do { editing = try rules.draft(rule.id) }
                                catch { self.error = HomeRules.explain(error, pc: device.name) }
                            } label: {
                                RowLabel(rule.name, icon: "pencil", detail: rule.trigger)
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("Edit \(rule.name)")
                            Toggle(rule.name, isOn: Binding(get: { rule.enabled }, set: { on in
                                Task { await save(rule.id, on, rules) }
                            })).labelsHidden()
                            .padding(.trailing, Metrics.margin)
                        }
                        .listRowInsets(EdgeInsets())
                    }
                }
                if busy { ProgressView() }
            }
            .disabled(busy)
            Section("Recent runs") {
                if let logError {
                    Text(logError)
                    Button("Reload runs") { Task { await loadLog() } }
                } else if let runs {
                    if runs.isEmpty { Text("No runs since \(device.name) started Orbithread.") }
                    ForEach(runs.indices, id: \.self) { index in
                        let run = runs[index]
                        VStack(alignment: .leading, spacing: 4) {
                            Label(run.name ?? "Routine", systemImage: run.ok ? "checkmark.circle" : "exclamationmark.triangle")
                            if let date = IDs.parseDate(run.time) {
                                Text(date.formatted(date: .abbreviated, time: .shortened)).font(.caption).foregroundStyle(.secondary)
                            }
                            if let trigger = run.trigger { Text(trigger).font(.subheadline) }
                            if run.ok {
                                Text(run.message ?? "Done").foregroundStyle(.secondary)
                            } else {
                                Text("Failed: \(run.message ?? "Check the routine on the PC.")").foregroundStyle(Palette.danger)
                            }
                        }
                    }
                } else { ProgressView() }
            }
        }
        .navigationTitle("Routines")
        .sheet(item: $editing) { draft in
            RoutineEditor(draft: draft, home: home, pc: device.name) { change in
                guard let client else { throw APIError(message: "Pair \(device.name) with this iPhone first.", kind: .unreachable) }
                // The list as it is now: a change to another routine must not lock out this draft. The draft itself
                // carries what it started from, and is refused when this routine changed.
                rules = try await client.changeHomeRules(change, in: try await client.homeRules())
            }
        }
        .task { await load() }
        .refreshable { await load() }
    }

    private var client: AgentClient? { store.agent(device.id).map { store.client($0) } }

    private func load() async {
        guard !busy else { return }
        guard let client else { error = "Pair \(device.name) with this iPhone first."; logError = error; return }
        busy = true
        defer { busy = false }
        do {
            rules = try await client.homeRules()
            error = nil
        } catch {
            self.error = HomeRules.explain(error, pc: device.name)
        }
        if !Task.isCancelled { await loadLog() }
    }

    private func loadLog() async {
        guard let client else { logError = "Pair \(device.name) with this iPhone first."; return }
        logError = nil
        runs = nil
        do { runs = try await client.homeRuns() }
        catch { logError = HomeRules.explain(error, pc: device.name) }
    }

    private func save(_ id: String, _ on: Bool, _ before: HomeRules) async {
        guard !busy else { return }
        guard let client else { error = "Pair \(device.name) with this iPhone first."; return }
        busy = true
        defer { busy = false }
        do { rules = try await client.setHomeRule(id, enabled: on, in: before) }
        catch { self.error = HomeRules.explain(error, pc: device.name) }
    }
}
