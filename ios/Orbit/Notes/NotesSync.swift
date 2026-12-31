// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

extension NotesModel {
    var paired: Set<String> { Set(store?.agents.map { VaultDisk.peer($0.id) } ?? []) }

    func resetCopy() {
        syncTask?.cancel()
        syncTask = nil
        restoreTask?.cancel()
        restoreTask = nil
        _ = loads.start()
        _ = searches.start()
        slots = [:]
        tree = []
        detached = []
        recovery = []
        hits = []
        restored = false
        loaded = false
        loading = false
        meetingFiles = []
        meetingProps = [:]
        publish()
    }

    func restore() async throws {
        try Vault.requireNotes()
        if restored { return }
        let scope = paired
        if restoreTask == nil {
            restoreTask = Task { try await disk.index(paired: scope) }
        }
        guard let task = restoreTask else { return }
        defer { if scope == paired { restoreTask = nil } }
        let result = try await task.value
        try Vault.requireNotes()
        guard scope == paired, !task.isCancelled else { throw CancellationError() }
        if restored { return }
        slots = result.slots
        detached = result.detached
        recovery = result.recovery
        tree = result.entries
        restored = true
        publish()
    }

    func publish() {
        entries = VaultSync.entries(tree, slots: slots, now: Date())
        recent = VaultSync.recent(entries)
        checklists = entries.filter { $0.checklist != nil }.sorted { ($0.checklist?.made ?? 0) > ($1.checklist?.made ?? 0) }
        pending = slots.values.filter(\.pending).count
        drafts = (try? NoteDrafts.shared.all()) ?? []
        listMeetings()
    }

    func put(_ record: VaultRecord) throws {
        try disk.save(record)
        slots[record.note.path] = VaultSlot(record)
    }

    func local(_ path: String) throws -> VaultRecord? {
        try slots[path].map { try disk.read($0.id) }
    }

    func forget(_ path: String) throws {
        if let old = slots[path] {
            guard !old.pending else { throw VaultSync.changed }
            try disk.remove(old.id)
            slots[path] = nil
        }
        tree.removeAll { $0.path == path }
    }

    /// One writer sends the queue. A save can replace a pending version while a request is in flight.
    func load() async {
        if let syncTask {
            await syncTask.value
            return
        }
        let request = loads.start()
        let task = Task {
            loading = true
            defer {
                if loads.isLatest(request) {
                    loading = false
                    syncTask = nil
                    if again {
                        again = false
                        Task { await load() }
                    }
                }
            }
            do {
                try await restore()
                try await sync(request)
            } catch {
                if loads.isLatest(request), !Task.isCancelled {
                    self.error = text(error)
                    publish()
                }
            }
        }
        syncTask = task
        await task.value
    }

    func requestSync() {
        if syncTask != nil { again = true }
        else { Task { await load() } }
    }

    func check(_ peer: String) throws {
        try Vault.requireNotes()
        guard paired.contains(peer) else { throw CancellationError() }
    }

    private func reach() async throws -> (String, AgentClient, VaultTree) {
        guard let store else { throw CancellationError() }
        let peers = store.agents.map { VaultDisk.peer($0.id) }
        let candidates = VaultSync.order(peers, selected: pcId.map(VaultDisk.peer), pending: slots.values.filter(\.pending).map(\.peers))
        var failure: Error?
        for peer in candidates {
            guard let agent = store.agents.first(where: { VaultDisk.peer($0.id) == peer }) else { continue }
            try check(peer)
            let client = store.client(agent)
            do {
                let answer = try await client.vaultTree()
                try check(peer)
                pcId = agent.id
                return (peer, client, answer)
            } catch {
                if failure == nil || (error as? APIError)?.status != nil { failure = error }
            }
        }
        throw failure ?? APIError(message: "Pair a PC first.", kind: .badAddress)
    }

    private func sync(_ request: Int) async throws {
        let (peer, client, initial) = try await reach()
        var remote = initial
        var problem: String?
        let waiting = slots.values.filter(\.pending)
        let occupied = Set(initial.entries.map(\.path))
        for slot in waiting {
            try check(peer)
            guard slot.peers.contains(peer) else {
                problem = "Some edits are waiting for a PC paired when you saved them."
                continue
            }
            do {
                try await flush(slot.entry.path, client: client, peer: peer, occupied: occupied)
            } catch let e as APIError where e.status != nil {
                problem = text(e)
            }
        }
        try check(peer)
        if !waiting.isEmpty { remote = try await client.vaultTree() }
        try check(peer)
        let lists = try? await client.vaultChecklists()
        try check(peer)
        let details = Dictionary((lists ?? []).map { ($0.path, $0.checklist) }, uniquingKeysWith: { a, _ in a })
        tree = remote.entries.map { item in
            var item = item
            if let info = details[item.path] { item.checklist = info }
            return item
        }
        let plan = VaultSync.plan(local: slots, remote: tree, peer: peer, complete: remote.complete)
        if remote.complete {
            if !recovery.contains(where: { $0.file.lastPathComponent == "tree.json" }) {
                try disk.save(VaultDisk.Snapshot(peer: peer, entries: tree))
            }
            for path in plan.drop {
                if let slot = slots[path], !slot.pending {
                    try disk.remove(slot.id)
                    slots[path] = nil
                }
            }
        }
        loaded = true
        error = problem
        publish()
        await readMeetings(client, request)
        for path in plan.fetch {
            try check(peer)
            if again { return }
            guard slots[path]?.pending != true, !mutating.contains(path) else { continue }
            let version = slots[path]?.version
            do {
                let note = try await client.vaultNote(path)
                try check(peer)
                guard version == slots[path]?.version, !mutating.contains(path) else { continue }
                try cache(note, at: path, peer: peer)
            } catch let e as APIError where e.status != nil || e.kind == .badAnswer {
                problem = text(e)
            }
        }
        try check(peer)
        error = problem
        publish()
    }

    func cache(_ note: VaultNote, at path: String, peer: String) throws {
        guard note.path == path, note.content != nil, note.hash?.isEmpty == false else {
            throw APIError(message: "Update Orbithread on the PC to sync notes.", kind: .badAnswer)
        }
        guard slots[path]?.pending != true else { return }
        try put(VaultRecord(id: slots[path]?.id ?? UUID(), note: note, peers: paired, source: peer))
    }

    private func flush(_ path: String, client: AgentClient, peer: String, occupied: Set<String>) async throws {
        var target = path
        // Bound contention. A later sync continues from the saved version.
        for _ in 0..<4 {
            try check(peer)
            guard let sent = try local(target), let base = sent.base, !base.isEmpty, sent.peers.contains(peer) else { return }
            let answer: VaultNote
            do {
                answer = try await client.vaultWrite(target, content: sent.note.text, ifHash: base)
            } catch let e as APIError where e.status == 409 {
                try check(peer)
                let remote: VaultNote?
                do { remote = try await client.vaultNote(target) }
                catch let missing as APIError where missing.status == 404 { remote = nil }
                try check(peer)
                guard slots[target]?.version == sent.note.hash else { return }
                switch VaultSync.conflict(sent, remote: remote, now: Date()) {
                case .accepted(let note):
                    // The PC may also have edits after ours. Keep its entire latest version.
                    try put(VaultRecord(id: sent.id, note: note, peers: sent.peers, source: peer))
                    publish()
                    return
                case .recover:
                    var saved = sent
                    saved.peers = []
                    try disk.save(saved)
                    detached.append(VaultSlot(saved))
                    slots[target] = nil
                    tree.removeAll { $0.path == target }
                    if let remote { try cache(remote, at: target, peer: peer) }
                    store?.toast = "The note changed. Your unsent text is under On this iPhone."
                    publish()
                    return
                case .reapply(let merged):
                    try put(merged)
                    publish()
                    continue
                case .copy:
                    let copy = VaultSync.copyPath(path, occupied: occupied.union(slots.keys).union([target]))
                    let moved = sent.copy(to: copy)
                    // Reuse the file id. A crash leaves either the original edit or the queued copy.
                    try put(moved)
                    slots[target] = nil
                    tree.removeAll { $0.path == target }
                    if let remote { try cache(remote, at: target, peer: peer) }
                    store?.toast = "The note changed elsewhere. Your edits are in \(copy)."
                    target = copy
                    publish()
                    continue
                }
            }
            try check(peer)
            guard let latest = try local(target),
                  let settled = VaultSync.settled(sent, latest: latest, answer: answer, peer: peer) else {
                throw VaultSync.changed
            }
            try put(settled)
            publish()
            return
        }
        throw VaultSync.changed
    }
}
