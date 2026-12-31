// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit

/// Finds devices, actions, scenes, commands, notes, meetings and settings, and opens or runs them. What this iPhone
/// knows shows at once (Core/SearchCatalog.swift); notes follow from the PC. With nothing typed: what was opened or run
/// last.
struct SearchView: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    @Environment(NotesModel.self) private var notes
    @State private var model = SearchModel()
    /// Asked about before it runs.
    @State private var confirming: SearchItem?
    @State private var run: Run?

    /// A command's run, with the PC it is on.
    private struct Run: Identifiable {
        let run: CommandRun
        let device: Device
        var id: String { run.id }
    }

    var body: some View {
        let q = router.query.trimmingCharacters(in: .whitespaces)
        List {
            if q.isEmpty { recents } else { results(q) }
        }
        .panelList()
        .navigationTitle("Search")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: q) { await model.findNotes(q, in: notes) }
        .task {
            if Features.isOn("notes") { await notes.ensureLoaded() } // for the meetings, and the names of recent notes
        }
        .task(id: store.checked) { await model.loadCommands(store) }
        .confirmationDialog(confirming.map(question) ?? "", isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }),
                            titleVisibility: .visible, presenting: confirming) { item in
            Button(item.kind == .command ? "Run on \(item.detail)" : item.kind == .scene ? "Run \(item.title)" : item.title,
                   role: item.kind == .command ? nil : .destructive) { start(item) }
        } message: { item in
            if item.kind == .scene { Text("It shuts down, restarts or signs out a PC.") }
        }
        .sheet(item: $run, onDismiss: { Task { await model.loadCommands(store, now: true) } }) { RunSheet(device: $0.device, run: $0.run) }
        .pageSheet(run != nil) { run = nil }
    }

    // MARK: nothing typed

    @ViewBuilder private var recents: some View {
        let items = recentRows
        if items.isEmpty {
            ContentUnavailableView("Nothing opened yet", systemImage: "magnifyingglass",
                                   description: Text("Type a device, a note or an action, such as lock."))
                .listRowBackground(Color.clear)
        } else {
            Section {
                ForEach(items) { row in
                    switch row {
                    case .item(let i): itemRow(i).panelRow()
                    case .note(let h): NotesEntryRow(entry: .note(h)).panelRow()
                    }
                }
            } header: {
                ListHeading("Recent") { Button("Clear") { store.recents.clear() }.font(.subheadline) }
            }
        }
    }

    private enum RecentRow: Identifiable {
        case item(SearchItem)
        case note(VaultHit)

        var id: SearchTarget {
            switch self {
            case .item(let i): return i.target
            case .note(let h): return .note(h.path)
            }
        }
    }

    /// What is remembered and still there, as it is called now.
    private var recentRows: [RecentRow] {
        let items = Dictionary(catalog.map { ($0.target, $0) }, uniquingKeysWith: { a, _ in a })
        return Array(store.recents.list.targets.compactMap { t -> RecentRow? in
            guard case .note(let path) = t else { return items[t].map(RecentRow.item) }
            guard Features.isOn("notes") else { return nil }
            if let e = notes.entries.first(where: { $0.path == path }) { return .note(VaultHit(path: path, kind: e.kind, title: e.label)) }
            return notes.loaded ? nil : .note(VaultHit(path: path, title: VaultNote(path: path).displayTitle))
        }.prefix(10))
    }

    // MARK: results

    @ViewBuilder private func results(_ q: String) -> some View {
        let sections = SearchCatalog.find(q, in: catalog, recentDevices: store.recents.list.devices)
        let shown = Set(sections.flatMap { $0.items.map(\.target) })
        let found = NotesList.entries(model.hits, meetings: notes.meetings).filter { !shown.contains(.meeting($0.id)) }
        ForEach(sections) { s in
            Section { ForEach(s.items) { itemRow($0).panelRow() } } header: { ListHeading(s.kind.heading) }
        }
        if !found.isEmpty || model.searching || model.error != nil {
            Section {
                ForEach(found) { NotesEntryRow(entry: $0).panelRow() }
                if let e = model.error { NoticeRow(e).panelRow() } else if found.isEmpty { WaitingRow("Searching your notes…").panelRow() }
            } header: {
                ListHeading("Notes")
            }
        } else if sections.isEmpty {
            ContentUnavailableView.search(text: q).listRowBackground(Color.clear)
        }
    }

    /// Everything found without asking a PC, only of features that are on.
    private var catalog: [SearchItem] {
        SearchCatalog.devices(store.devices)
            + SearchCatalog.actions(store.devices, offered: store.actions(for:))
            + SearchCatalog.scenes(store.scenes, pcs: store.agents)
            + store.agents.flatMap { SearchCatalog.commands(model.commands[$0.id] ?? [], on: $0) }
            + SearchCatalog.meetings(notes.meetings, today: Meetings.dayString(Date()))
            + SearchCatalog.settings(SetupFile.steps, isOn: SetupFile.isOn)
    }

    private func itemRow(_ item: SearchItem) -> some View {
        Button { tap(item) } label: {
            RowLabel(item.title, icon: icon(item), detail: item.detail) {
                if isBusy(item) { ProgressView() } else if opensPage(item) { RowChevron() }
            }
        }
        .buttonStyle(.plain)
        .disabled(isBusy(item))
    }

    private func icon(_ item: SearchItem) -> String {
        guard case .device(let id) = item.target else { return item.icon }
        return store.devices.first { $0.id == id }?.symbol ?? item.icon
    }

    private func opensPage(_ item: SearchItem) -> Bool {
        switch item.kind {
        case .device, .meeting, .setting: return true
        case .action, .scene, .command: return false
        }
    }

    private func isBusy(_ item: SearchItem) -> Bool {
        if case .action(let d, let a) = item.target { return store.busy.contains("\(d)/\(a)") }
        return false
    }

    // MARK: opening and running

    private func tap(_ item: SearchItem) {
        switch item.target {
        case .device(let id): router.showDevice(id)
        case .note(let path): router.push(.note(path), in: .search)
        case .meeting(let id): router.push(.meeting(id), in: .search)
        case .feature(let id):
            store.recents.add(item.target)
            router.sheet = .settings(feature: id)
        case .setting:
            store.recents.add(item.target)
            router.sheet = .settings(feature: nil)
        case .action(let id, let a):
            guard let d = store.devices.first(where: { $0.id == id }) else { return }
            if Actions.asksFirst(a, on: d, paired: store.isPaired(d)) { confirming = item } else { start(item) }
        case .scene:
            if scene(item)?.scene.isDestructive == true { confirming = item } else { start(item) }
        case .command:
            guard let c = command(item) else { return }
            if c.isRunning, c.last?.mine == true { follow(item, c) } else if c.oneTap == true { start(item) } else { confirming = item }
        }
    }

    private func question(_ item: SearchItem) -> String { (item.kind == .action ? item.title : "Run \(item.title)") + "?" }

    private func start(_ item: SearchItem) {
        switch item.target {
        case .action(let id, let a):
            guard let d = store.devices.first(where: { $0.id == id }) else { return }
            Task { await store.run(a, on: d) }
        case .scene:
            guard let s = scene(item) else { return }
            Task { await store.runScene(s) }
        case .command(let pc, let id):
            store.recents.add(item.target)
            withClient(pc) { client in
                let r = try await ActionAuthentication.gate.startCommand(id, on: client)
                UINotificationFeedbackGenerator().notificationOccurred(.success)
                return r
            }
        case .device, .note, .meeting, .feature, .setting:
            break
        }
    }

    /// The output of a run this iPhone started and that is still going.
    private func follow(_ item: SearchItem, _ c: PhoneCommand) {
        guard let pc = item.target.device, let id = c.last?.id else { return }
        withClient(pc) { try await $0.commandRun(id) }
    }

    /// Opens the run that `ask` gets from PC `pc`.
    private func withClient(_ pc: String, _ ask: @escaping (AgentClient) async throws -> CommandRun) {
        guard let a = store.agent(pc), let d = store.devices.first(where: { $0.id == pc }) else { return }
        Task {
            do { run = Run(run: try await ask(store.client(a)), device: d) } catch { store.toast = RunCommands.explain(error, pc: a.name) }
        }
    }

    private func scene(_ item: SearchItem) -> SceneItem? {
        guard case .scene(let pc, let id) = item.target else { return nil }
        return store.scenes.first { $0.agentId == pc && $0.scene.id == id }
    }

    private func command(_ item: SearchItem) -> PhoneCommand? {
        guard case .command(let pc, let id) = item.target else { return nil }
        return model.commands[pc]?.first { $0.id == id }
    }
}
