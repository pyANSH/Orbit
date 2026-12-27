// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import Observation

/// What Search has to ask the PCs for: the commands they offer, once in a while, and the notes that match, once typing
/// pauses.
@MainActor
@Observable
final class SearchModel {
    /// PC id → its commands for phones.
    private(set) var commands: [String: [PhoneCommand]] = [:]
    private(set) var hits: [VaultHit] = []
    private(set) var searching = false
    private(set) var error: String?
    @ObservationIgnored private var asked = LatestRequest()
    @ObservationIgnored private var commandsAt = Date.distantPast

    /// Reads the commands of every PC in reach, at most once a minute, or `now` after a run changed their state.
    func loadCommands(_ store: Store, now: Bool = false) async {
        guard Features.isOn("commands") else {
            commands = [:]
            commandsAt = .distantPast
            return
        }
        // Before the first check nobody is known to be online, and the answer would be none for a minute.
        guard store.checked, now || Date().timeIntervalSince(commandsAt) > 60 else { return }
        commandsAt = Date()
        let pcs = store.devices.filter { $0.isOnline && RunCommands.offered($0.features) && store.whyNot($0) == nil }.compactMap { store.agent($0.id) }
        var found: [String: [PhoneCommand]] = [:]
        await withTaskGroup(of: (String, [PhoneCommand]?).self) { g in
            for pc in pcs {
                let c = store.client(pc)
                g.addTask { (pc.id, try? await c.commands().commands ?? []) }
            }
            for await (id, list) in g { found[id] = list }
        }
        if Task.isCancelled { commandsAt = .distantPast } else { commands = found }
    }

    /// The notes matching `text`. Until the PC answers, those of the last answer that still match stay.
    func findNotes(_ text: String, in notes: NotesModel) async {
        let request = asked.start()
        let q = text.trimmingCharacters(in: .whitespaces)
        error = nil
        guard !q.isEmpty, Features.isOn("notes") else {
            hits = []
            searching = false
            return
        }
        let words = SearchMatch.words(q)
        hits.removeAll { SearchMatch.score(words, title: SearchMatch.words($0.label), extra: SearchMatch.words($0.path + " " + ($0.snippet ?? ""))) == nil }
        searching = true
        try? await Task.sleep(for: .milliseconds(300))
        guard asked.isLatest(request), !Task.isCancelled else { return }
        do {
            let found = try await notes.client().vaultSearch(q, limit: 20)
            guard asked.isLatest(request) else { return }
            hits = found
        } catch {
            guard asked.isLatest(request), !Task.isCancelled else { return }
            hits = []
            self.error = notes.text(error)
        }
        searching = false
    }
}
