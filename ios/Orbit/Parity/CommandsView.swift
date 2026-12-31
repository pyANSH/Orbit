// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The commands a PC saved for phones (PROTOCOL 57.5): each with how its last run ended. One tap runs a command its PC
/// marked safe for one tap; the others ask first. A run opens in a sheet with its output and Stop.
struct CommandsView: View {
    let device: Device
    @EnvironmentObject var store: Store
    @State private var list: [PhoneCommand] = []
    @State private var asks = false
    @State private var error: String?
    @State private var loaded = false
    @State private var confirm: PhoneCommand?
    @State private var run: CommandRun?
    @State private var starting: String?
    @Environment(\.scenePhase) private var phase

    var body: some View {
        List {
            if let error {
                Section {
                    NoticeRow(error).panelRow()
                    Button("Try again") { Task { await load() } }
                }
            } else if !loaded {
                WaitingRow("Loading commands…").panelRow()
            }
            if loaded && list.isEmpty && error == nil {
                ContentUnavailableView("No commands available", systemImage: "terminal", description:
                    Text("On \(device.name), open Commands in Orbithread settings. Save a command and turn on “Phones can run this”."))
                    .listRowBackground(Color.clear)
            }
            if !list.isEmpty {
                Section {
                    ForEach(list) { c in
                        Button {
                            if c.isRunning, let id = c.last?.id { Task { await open(id) } } // mine: its output
                            else if c.oneTap == true { start(c) } else { confirm = c }
                        } label: {
                            RowLabel(c.title, icon: "terminal", detail: RunCommands.line(c.last), emphasised: true) {
                                if starting == c.id { ProgressView() }
                                else if c.isRunning { Image(systemName: "hourglass") }
                                else { Image(systemName: "play.fill").font(.footnote) }
                            }
                        }
                        .buttonStyle(.plain)
                        .accessibilityHint(c.isRunning ? "View output" : c.oneTap == true ? "Runs immediately" : "Asks before running")
                        .disabled(starting != nil || (c.isRunning && c.last?.mine != true))
                        .panelRow()
                        .swipeActions {
                            if c.last?.mine == true, let id = c.last?.id {
                                Button("Output") { Task { await open(id) } }.tint(.gray)
                            }
                        }
                    }
                } header: {
                    ListHeading(device.name)
                } footer: {
                    if asks { Text("Approve each run on \(device.name).") }
                    if list.contains(where: { $0.last?.mine == true }) {
                        Text("Swipe left on a command to see its last output.")
                    }
                }
            }
        }
        .panelList()
        .navigationTitle("Commands")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task(id: phase) {
            guard phase == .active else { return }
            while !Task.isCancelled {
                await load()
                try? await Task.sleep(nanoseconds: 15_000_000_000)
            }
        }
        .confirmationDialog("Run \(confirm?.title ?? "")?", isPresented: Binding(get: { confirm != nil }, set: { if !$0 { confirm = nil } }),
                            titleVisibility: .visible) {
            Button("Run on \(device.name)") { if let c = confirm { start(c) } }
        }
        .sheet(item: Binding(get: { run.map { RunBox(run: $0) } }, set: { run = $0?.run })) { box in
            RunSheet(device: device, run: box.run).environmentObject(store)
        }
    }

    private var client: AgentClient? { store.agent(device.id).map { store.client($0) } }

    private func load() async {
        guard let client else { error = "Pair \(device.name) with this iPhone first."; return }
        do {
            let r = try await client.commands()
            guard !Task.isCancelled else { return }
            let commands = r.commands ?? []
            if list != commands { list = commands }
            asks = r.ask ?? false
            error = nil
        } catch {
            guard !Task.isCancelled else { return }
            self.error = RunCommands.explain(error, pc: device.name)
        }
        loaded = true
    }

    private func start(_ c: PhoneCommand) {
        guard let client, starting == nil else { return }
        starting = c.id
        Task {
            defer { starting = nil }
            do {
                run = try await ActionAuthentication.gate.startCommand(c.id, on: client)
                UINotificationFeedbackGenerator().notificationOccurred(.success)
            } catch {
                store.toast = RunCommands.explain(error, pc: device.name)
            }
            await load()
        }
    }

    private func open(_ runId: String) async {
        guard let client else { return }
        do { run = try await client.commandRun(runId) } catch { store.toast = RunCommands.explain(error, pc: device.name) }
    }
}

private struct RunBox: Identifiable {
    let run: CommandRun
    var id: String { run.id }
}

/// One run: its state, what it printed (asked again while it runs) and Stop.
struct RunSheet: View {
    let device: Device
    @State var run: CommandRun
    /// Why the run can't be followed now; `gone`: nor later.
    @State private var trouble: String?
    @State private var gone = false
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    if !gone { Text(RunCommands.line(run)).font(.subheadline).foregroundStyle(.secondary) }
                    if let trouble { Text(trouble).font(.subheadline).foregroundStyle(.orange) }
                    if let e = run.error, !e.isEmpty { Text(e).foregroundStyle(.red) }
                    if let output = run.output, !output.isEmpty {
                        Text(verbatim: output)
                            .font(.system(.footnote, design: .monospaced))
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(Metrics.margin)
                            .card(Palette.raised, radius: Metrics.tileRadius)
                    } else {
                        Text(run.isRunning && !gone ? "Waiting for output…" : "No output")
                            .foregroundStyle(Palette.muted)
                    }
                    if run.cut == true { Text("Only the last 64 KB are shown.").font(.caption).foregroundStyle(.secondary) }
                }
                .padding()
            }
            .navigationTitle(run.name ?? "Command")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } }
                if run.isRunning && !gone {
                    ToolbarItem(placement: .destructiveAction) {
                        Button("Stop", role: .destructive) { Task { await stop() } }
                    }
                }
            }
        }
        .task {
            while run.isRunning && !gone && !Task.isCancelled {
                try? await Task.sleep(nanoseconds: UInt64(RunCommands.pollSeconds * 1_000_000_000))
                await follow()
            }
        }
    }

    private func follow() async {
        guard let client, !Task.isCancelled else { return }
        do {
            run = try await client.commandRun(run.id)
            trouble = nil
        } catch {
            if Task.isCancelled { return }
            gone = RunCommands.gone(error)
            trouble = gone ? "\(device.name) doesn’t have this run any more. This is what it printed until then."
                : "Can’t reach \(device.name). Trying again…"
        }
    }

    private var client: AgentClient? { store.agent(device.id).map { store.client($0) } }

    private func stop() async {
        guard let client else { return }
        do {
            try await client.stopCommand(run.id)
        } catch {
            // 404: it ended by itself a moment ago; what follows shows how.
            if (error as? APIError)?.status != 404 { store.toast = RunCommands.explain(error, pc: device.name) }
        }
        await follow()
    }
}
