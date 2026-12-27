// SPDX-License-Identifier: GPL-3.0-or-later
import CryptoKit
import Foundation
import SwiftUI
import UIKit

/// Files to and from PCs while the app is open (PROTOCOL 43). Sends go one at a time, in parts that go on after a
/// drop. Received files up to 25 MB are saved at once; bigger ones, and big folder sends (one Save for the whole
/// folder), wait for Save. They are saved in Orbit's folder in Files (On My iPhone › Orbit), a folder send in a
/// folder of its own. iOS gives a transfer about half a minute more when the app leaves the screen; after that it
/// stops, and Retry goes on from the bytes that arrived.
@MainActor
final class TransferCenter: ObservableObject {
    static let shared = TransferCenter()

    enum Direction: Equatable { case send, receive }

    enum State: Equatable {
        case queued
        /// A received file (or folder) waiting for Save.
        case waiting
        case running
        case failed(String)
        case done
    }

    struct Job: Identifiable, Equatable {
        var id: String
        var direction: Direction
        var pcId: String
        var pcName: String
        var name: String
        var size: Int64
        var done: Int64 = 0
        var state: State
        /// Sending: the picked file. Receiving: where it was saved.
        var file: URL?
        var share: IncomingShare?
        /// The picked file is security-scoped and its access must be given back.
        var scoped = false
        /// A received file arrived damaged once already.
        var damagedOnce = false
        /// Receiving: the user chose Save (or it needs none), and when the PC's message came.
        var approved = false
        var at = Date()

        var fraction: Double { size > 0 ? min(1, Double(done) / Double(size)) : (state == .done ? 1 : 0) }
    }

    @Published private(set) var jobs: [Job] = []
    private var tasks: [String: Task<Void, Never>] = [:]
    private var taken: Set<String> = []
    private var approvedBatches: Set<String> = []
    private weak var store: Store?
    private var background: UIBackgroundTaskIdentifier = .invalid

    /// Where received files go: the app's Documents folder, shown in Files as On My iPhone › Orbit.
    static var saveFolder: URL { FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0] }
    /// Partial downloads, private to the app.
    private static var partFolder: URL {
        FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("incoming", isDirectory: true)
    }
    /// A folder send's folder in Files, per send id (so its files land together, " (1)" when the name is taken).
    private var batchFolders: [String: String] {
        get { (UserDefaults.standard.dictionary(forKey: "batchFolders") as? [String: String]) ?? [:] }
        set { UserDefaults.standard.set(newValue, forKey: "batchFolders") }
    }

    func attach(_ store: Store) {
        guard self.store !== store else { return }
        self.store = store
        cleanParts()
        restore()
    }

    /// Files that were still coming, or waiting for Save, when Orbit last ran: the PC told this iPhone only once.
    private func restore() {
        let list = UserDefaults.standard.data(forKey: Self.pendingKey).flatMap { try? JSONDecoder().decode([PendingShare].self, from: $0) } ?? []
        for p in PendingShare.current(list, now: Date()) where !taken.contains(p.share.id) {
            guard let pc = store?.agent(p.share.via) else { continue }
            taken.insert(p.share.id)
            if p.approved, let b = p.share.batch { approvedBatches.insert(b) }
            jobs.append(Job(id: p.share.id, direction: .receive, pcId: pc.id, pcName: pc.name, name: p.share.name, size: p.share.size,
                            state: p.approved ? .queued : .waiting, share: p.share, approved: p.approved, at: p.at))
        }
        // Folder sends that are over; the rest of one still coming goes into the folder it started.
        let coming = Set(jobs.compactMap { $0.share?.batch ?? $0.share?.folder })
        batchFolders = batchFolders.filter { coming.contains($0.key) }
        pump()
    }

    private static let pendingKey = "incomingShares"
    private var saving: Task<Void, Never>?

    private func savePending() {
        saving?.cancel()
        saving = nil
        let list = jobs.compactMap { j -> PendingShare? in
            guard j.direction == .receive, j.state != .done, let s = j.share else { return nil }
            return PendingShare(share: s, approved: j.approved, at: j.at)
        }
        if list.isEmpty { UserDefaults.standard.removeObject(forKey: Self.pendingKey) } else {
            UserDefaults.standard.set(try? JSONEncoder().encode(list), forKey: Self.pendingKey)
        }
    }

    /// The same in a moment: a folder of many small files finishes several a second.
    private func savePendingSoon() {
        guard saving == nil else { return }
        saving = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 500_000_000)
            guard !Task.isCancelled else { return }
            self?.savePending()
        }
    }

    func jobs(for pcId: String) -> [Job] { jobs.filter { $0.pcId == pcId } }

    // MARK: sending

    /// Queues files picked in Files for a paired PC.
    func send(_ urls: [URL], to pc: PairedAgent) {
        for u in urls {
            let scoped = u.startAccessingSecurityScopedResource()
            let size = (try? FileSender.size(of: u)) ?? 0
            jobs.append(Job(id: IDs.hex(8), direction: .send, pcId: pc.id, pcName: pc.name, name: u.lastPathComponent,
                            size: size, state: .queued, file: u, scoped: scoped))
        }
        pump()
    }

    // MARK: receiving

    /// Takes the files PCs sent (Store's inbox) that are new: small ones start, big ones wait for Save.
    func offer(_ shares: [IncomingShare]) {
        guard shares.contains(where: { !taken.contains($0.id) }) else { return }
        for s in shares where !taken.contains(s.id) {
            taken.insert(s.id)
            let pcName = store?.agent(s.via)?.name ?? s.from
            let approved = s.batch.map { approvedBatches.contains($0) } ?? false
            let big = (s.batch != nil && Transfers.folderNeedsSave(count: s.count, total: s.total)) || s.size > Transfers.autoSaveBytes
            let state: State = !approved && big ? .waiting : .queued
            jobs.append(Job(id: s.id, direction: .receive, pcId: s.via, pcName: pcName, name: s.name, size: s.size,
                            state: state, share: s, approved: state == .queued))
        }
        savePending()
        pump()
    }

    /// Save on a waiting file; for a big folder send, on all its files (and the ones still coming).
    func save(_ id: String) {
        guard let j = jobs.first(where: { $0.id == id }) else { return }
        if let b = j.share?.batch, Transfers.folderNeedsSave(count: j.share?.count, total: j.share?.total) {
            approvedBatches.insert(b)
            for i in jobs.indices where jobs[i].share?.batch == b && jobs[i].state == .waiting {
                jobs[i].state = .queued
                jobs[i].approved = true
            }
        } else {
            update(id) {
                $0.state = .queued
                $0.approved = true
            }
        }
        savePending()
        pump()
    }

    /// The files of a folder send waiting for its Save (shown as one row).
    func waitingBatch(_ batch: String) -> [Job] {
        jobs.filter { $0.share?.batch == batch && $0.state == .waiting }
    }

    // MARK: both

    func cancel(_ id: String) {
        tasks[id]?.cancel()
        tasks[id] = nil
        if let j = jobs.first(where: { $0.id == id }) {
            if j.direction == .receive, let s = j.share, let p = Self.part(s) { try? FileManager.default.removeItem(at: p) }
            release(j)
        }
        jobs.removeAll { $0.id == id }
        savePendingSoon()
        pump()
    }

    func retry(_ id: String) {
        update(id) { $0.state = .queued }
        pump()
    }

    /// Takes a finished or failed row off the list.
    func dismiss(_ id: String) {
        guard let j = jobs.first(where: { $0.id == id }), j.state != .running else { return }
        if j.state == .waiting, j.direction == .receive, let b = j.share?.batch {
            // Not wanted: the whole waiting folder goes.
            jobs.removeAll { $0.share?.batch == b && $0.state == .waiting }
        } else {
            release(j)
            jobs.removeAll { $0.id == id }
        }
        savePendingSoon()
    }

    private func release(_ j: Job) {
        if j.scoped, let u = j.file { u.stopAccessingSecurityScopedResource() }
    }

    private func update(_ id: String, _ change: (inout Job) -> Void) {
        if let i = jobs.firstIndex(where: { $0.id == id }) { change(&jobs[i]) }
    }

    /// Starts the next queued send and the next queued receive (one of each at a time).
    private func pump() {
        for dir in [Direction.send, .receive] where !jobs.contains(where: { $0.direction == dir && $0.state == .running }) {
            guard let j = jobs.first(where: { $0.direction == dir && $0.state == .queued }) else { continue }
            update(j.id) { $0.state = .running }
            tasks[j.id] = Task { [weak self] in
                if dir == .send { await self?.runSend(j.id) } else { await self?.runReceive(j.id) }
            }
        }
        holdBackground(jobs.contains { $0.state == .running })
    }

    /// Asks iOS for time to finish when the app leaves the screen mid-transfer.
    private func holdBackground(_ busy: Bool) {
        if busy, background == .invalid {
            background = UIApplication.shared.beginBackgroundTask(withName: "Orbithread transfers") { [weak self] in
                Task { @MainActor in self?.holdBackground(false) }
            }
        } else if !busy, background != .invalid {
            UIApplication.shared.endBackgroundTask(background)
            background = .invalid
        }
    }

    private func finish(_ id: String, _ state: State) {
        tasks[id] = nil
        // Sent: the picked file's access isn't needed any more (a failed one keeps it for Retry).
        if state == .done, let j = jobs.first(where: { $0.id == id }) {
            release(j)
            update(id) { $0.scoped = false }
        }
        update(id) { $0.state = state }
        savePendingSoon()
        pump()
    }

    private func runSend(_ id: String) async {
        guard let j = jobs.first(where: { $0.id == id }), let url = j.file else { return }
        guard let store, let pc = store.agent(j.pcId) else { return finish(id, .failed("\(j.pcName) isn't paired with this iPhone any more.")) }
        let sender = FileSender(client: store.client(pc), pcId: pc.id, pcName: pc.name, phoneId: store.phoneId)
        do {
            try await sender.send(url, name: j.name) { n in
                Task { @MainActor in TransferCenter.shared.update(id) { $0.done = n } }
            }
            finish(id, .done)
            store.toast = "Sent \(j.name) to \(pc.name)"
        } catch is CancellationError {
            return
        } catch {
            guard !Task.isCancelled else { return }
            finish(id, .failed(Transfers.explain(error, pc: pc.name)))
        }
    }

    private func runReceive(_ id: String) async {
        guard let j = jobs.first(where: { $0.id == id }), let s = j.share else { return }
        guard let store, let pc = store.agent(s.via) else {
            return finish(id, .failed("Pair \(j.pcName) with this iPhone to get files from it."))
        }
        guard let part = Self.part(s) else { return finish(id, .failed("Orbithread refused a file with a bad id.")) }
        if s.folder != nil, Transfers.folderParts(folder: s.folder, rel: s.rel) == nil {
            return finish(id, .failed("Orbithread refused \(j.name): its path in the folder isn't safe."))
        }
        let have = (try? part.resourceValues(forKeys: [.fileSizeKey]).fileSize).map { Int64($0) } ?? 0
        let free = try? Self.saveFolder.resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey])
            .volumeAvailableCapacityForImportantUsage
        if let free, !Transfers.fits(s.size - have, free: free) {
            return finish(id, .failed("Not enough room on this iPhone for \(j.name)."))
        }
        // Kept from the last start: which way the PC answers isn't known before the first refresh.
        if !store.checked { await store.refresh(now: true) }
        guard !Task.isCancelled else { return }
        let client = store.client(pc)
        do {
            try FileManager.default.createDirectory(at: Self.partFolder, withIntermediateDirectories: true)
            try await Ranged.fetch(into: part, size: s.size, fetch: { from, n in
                try await client.fileRange(s.fileId, from: from, length: n)
            }, progress: { n in TransferCenter.shared.update(id) { $0.done = n } })
            let want: String?
            if let sum = s.sha256 { want = sum } else {
                do { want = try await client.fileSHA256(s.fileId) } catch let e as APIError where [404, 405].contains(e.status) {
                    want = nil // an older PC has no checksums; any other failure isn't a checked file, and Retry asks again
                }
            }
            if let want, try await Ranged.sha256(of: part) != want {
                try? FileManager.default.removeItem(at: part)
                if j.damagedOnce { return finish(id, .failed("\(j.name) arrived damaged twice. Ask for it again.")) }
                update(id) {
                    $0.damagedOnce = true
                    $0.done = 0
                }
                return finish(id, .queued)
            }
            let dest = try place(part, s)
            update(id) { $0.file = dest }
            store.saved(s, path: String(dest.path.dropFirst(Self.saveFolder.path.count + 1)))
            finish(id, .done)
        } catch is CancellationError {
            return
        } catch {
            guard !Task.isCancelled else { return }
            finish(id, .failed(Transfers.explain(error, pc: pc.name)))
        }
    }

    static func part(_ s: IncomingShare) -> URL? {
        Transfers.partName(via: s.via, fileId: s.fileId).map { partFolder.appendingPathComponent($0) }
    }

    /// Moves a whole part into the save folder: a free name there, or for a folder send its folder (made once per
    /// send) and the path inside it.
    private func place(_ part: URL, _ s: IncomingShare) throws -> URL {
        let fm = FileManager.default
        var dir = Self.saveFolder
        if let parts = Transfers.folderParts(folder: s.folder, rel: s.rel), let batch = s.batch ?? s.folder {
            var roots = batchFolders
            let root = roots[batch] ?? Transfers.freeName(parts[0]) { fm.fileExists(atPath: dir.appendingPathComponent($0).path) }
            roots[batch] = root
            batchFolders = roots
            dir.appendPathComponent(root, isDirectory: true)
            for p in parts.dropFirst() { dir.appendPathComponent(p, isDirectory: true) }
            try fm.createDirectory(at: dir, withIntermediateDirectories: true)
        }
        let name = Transfers.freeName(s.name) { fm.fileExists(atPath: dir.appendingPathComponent($0).path) }
        let dest = dir.appendingPathComponent(name)
        try fm.moveItem(at: part, to: dest)
        return dest
    }

    /// Download (Notes): moves a fetched file into Files › On My iPhone › Orbit, under a free name.
    static func keep(_ file: URL) throws {
        let fm = FileManager.default
        let dir = saveFolder
        let name = Transfers.freeName(file.lastPathComponent) { fm.fileExists(atPath: dir.appendingPathComponent($0).path) }
        try fm.moveItem(at: file, to: dir.appendingPathComponent(name))
    }

    /// Throws away partial downloads older than a day.
    private func cleanParts() {
        let fm = FileManager.default
        let old = Date().addingTimeInterval(-Transfers.keepPart)
        let items = (try? fm.contentsOfDirectory(at: Self.partFolder, includingPropertiesForKeys: [.contentModificationDateKey])) ?? []
        for u in items {
            let changed = try? u.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate
            guard changed.map({ $0 < old }) ?? true else { continue }
            try? fm.removeItem(at: u)
        }
    }
}

/// Fetching a file in ranges into a partial file, going on from what it holds (PROTOCOL 43.2).
enum Ranged {
    static func fetch(into part: URL, size: Int64, fetch: (Int64, Int) async throws -> Data,
                      progress: @escaping @MainActor (Int64) -> Void) async throws {
        let fm = FileManager.default
        if !fm.fileExists(atPath: part.path) { fm.createFile(atPath: part.path, contents: nil) }
        let fh = try FileHandle(forWritingTo: part)
        defer { try? fh.close() }
        var have = Int64(try fh.seekToEnd())
        if have > size {
            try fh.truncate(atOffset: 0)
            have = 0
        }
        var n = Transfers.firstPart
        var fails = 0
        await progress(have)
        while have < size {
            try Task.checkCancellation()
            let want = Int(min(Int64(n), size - have))
            let started = Date()
            do {
                let d = try await fetch(have, want)
                // An agent that ignores the range sends the whole file: fine from the start, wrong anywhere else.
                guard !d.isEmpty, d.count <= want || (have == 0 && Int64(d.count) == size) else {
                    throw APIError(message: "The PC sent a different file size than it announced.", kind: .badAnswer)
                }
                try fh.write(contentsOf: d)
                have += Int64(d.count)
                fails = 0
                n = Transfers.nextPart(after: d.count, seconds: Date().timeIntervalSince(started))
                await progress(have)
            } catch let e as APIError where e.status == nil && e.kind != .badAnswer {
                fails += 1
                if fails > Transfers.maxTries { throw e }
                n = max(Transfers.minPart, n / 2)
                try await Task.sleep(nanoseconds: UInt64(Transfers.backoff(fails) * 1e9))
            }
        }
    }

    /// The SHA-256 of a file, as lowercase hex (read in 1 MB pieces).
    static func sha256(of url: URL) async throws -> String {
        let fh = try FileHandle(forReadingFrom: url)
        defer { try? fh.close() }
        var h = SHA256()
        while let d = try fh.read(upToCount: 1 << 20), !d.isEmpty {
            try Task.checkCancellation()
            h.update(data: d)
        }
        return h.finalize().map { String(format: "%02x", $0) }.joined()
    }
}
