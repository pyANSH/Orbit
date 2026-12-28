// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct HomeRoutinesView: View {
    let device: Device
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
                    if rules.rows.isEmpty { Text("No routines yet. Add one on \(device.name).") }
                    ForEach(rules.rows, id: \.id) { rule in
                        Toggle(isOn: Binding(get: { rule.enabled }, set: { on in
                            Task { await save(rule.id, on, rules) }
                        })) {
                            VStack(alignment: .leading) {
                                Text(rule.name)
                                if !rule.trigger.isEmpty { Text(rule.trigger).font(.caption).foregroundStyle(.secondary) }
                            }
                        }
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
                                Text("Failed: \(run.message ?? "Check the routine on the PC.")").foregroundStyle(.red)
                            }
                        }
                    }
                } else { ProgressView() }
            }
        }
        .navigationTitle("Routines")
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
