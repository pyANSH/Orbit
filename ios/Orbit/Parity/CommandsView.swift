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

    var body: some View {
        List {
            if let error {
                Section { Text(error).foregroundStyle(.secondary) }
            }
            if loaded && list.isEmpty && error == nil {
                Section {
                    Text("No commands for phones on \(device.name). Save one in Orbithread on \(device.name), Settings → Commands, and turn on Phones can run this.")
                        .foregroundStyle(.secondary)
                }
            }
            if !list.isEmpty {
                Section {
                    ForEach(list) { c in
                        Button {
                            if c.isRunning, let id = c.last?.id { Task { await open(id) } } // mine: its output
                            else if c.oneTap == true { start(c) } else { confirm = c }
                        } label: {
                            HStack {
                                Image(systemName: c.isRunning ? "hourglass" : "terminal")
                                    .frame(width: 28)
                                    .foregroundStyle(Palette.text)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(c.title).foregroundStyle(.primary)
                                    Text(RunCommands.line(c.last)).font(.caption).foregroundStyle(.secondary)
                                }
                                Spacer()
                            }
                        }
                        .disabled(c.isRunning && c.last?.mine != true)
                        .swipeActions {
                            if c.last?.mine == true, let id = c.last?.id {
                                Button("Output") { Task { await open(id) } }.tint(.gray)
                            }
                        }
                    }
                } footer: {
                    Text(asks ? "\(device.name) asks on its screen before each run." : "Only commands marked for phones on \(device.name) are here.")
                }
            }
        }
        .navigationTitle("Commands")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task {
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
            list = r.commands ?? []
            asks = r.ask ?? false
            error = nil
        } catch {
            self.error = RunCommands.explain(error, pc: device.name)
        }
        loaded = true
    }

    private func start(_ c: PhoneCommand) {
        guard let client else { return }
        Task {
            do {
                try await ActionAuthentication.authorize(["commands"])
                run = try await client.startCommand(c.id)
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
                    Text((run.output ?? "").isEmpty ? "Nothing printed yet." : run.output!)
                        .font(.system(.footnote, design: .monospaced))
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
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
