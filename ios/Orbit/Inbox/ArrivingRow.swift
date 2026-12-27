// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Files that aren't saved yet: a file, or a whole folder send, waiting for Save, on its way, or failed.
struct ArrivingRow: View {
    @EnvironmentObject private var store: Store
    let item: Arriving

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            InboxRowFace(icon: Received.fileSymbol(item.title, folder: item.isFolder), title: item.title, detail: line, time: item.at,
                         unread: item.needsUser, lines: 4)
            VStack(alignment: .leading, spacing: 12) {
                if item.state == .running { ProgressView(value: item.fraction).tint(Palette.live).accessibilityLabel("Received") }
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) { buttons }
                    VStack(alignment: .leading, spacing: 8) { buttons }
                }
                .buttonStyle(.bordered)
                .buttonBorderShape(.capsule)
                .controlSize(.large)
                .font(.subheadline.weight(.medium))
            }
            .padding(.leading, Metrics.margin + Metrics.rowIcon + 12)
            .padding(.trailing, Metrics.margin)
            .padding(.bottom, 12)
        }
    }

    @ViewBuilder private var buttons: some View {
        let transfers = TransferCenter.shared
        switch item.state {
        case .waiting:
            Button("Save") { transfers.save(item) }
            Button("Not now") {
                refuse()
                transfers.leave(item)
            }
        case .running, .queued:
            Button("Stop") {
                refuse()
                transfers.stop(item)
            }
        case .failed:
            Button("Try again") { transfers.retry(item) }
            Button("Dismiss") { transfers.leave(item) }
        }
    }

    /// The rest of a folder, when its PC is still announcing its files.
    private func refuse() {
        if let b = item.batch { store.refuse(b) }
    }

    private var line: String {
        let size = Received.bytes(item.size)
        let what = item.isFolder ? "\(item.count == 1 ? "1 file" : "\(item.count) files"), \(size)" : size
        switch item.state {
        case .waiting: return "\(what) from \(item.from). It is on this iPhone once you save it."
        case .queued: return "\(what) from \(item.from), waiting for its turn"
        case .running:
            let done = Int(item.fraction * 100)
            return item.isFolder ? "\(item.savedCount) of \(what) from \(item.from)" : "\(done)% of \(size) from \(item.from)"
        case .failed(let why):
            return item.isFolder ? "\(item.failed) of \(item.count == 1 ? "1 file" : "\(item.count) files") didn’t arrive. \(why)" : "It didn’t arrive. \(why)"
        }
    }
}

extension TransferCenter {
    /// The files PCs sent that aren't saved yet.
    var arriving: [ArrivingFile] {
        jobs.compactMap { j in
            guard j.direction == .receive, let s = j.share else { return nil }
            let state: ArrivingFile.State
            switch j.state {
            case .done: return nil
            case .waiting: state = .waiting
            case .queued: state = .queued
            case .running: state = .running
            case .failed(let why): state = .failed(why)
            }
            return ArrivingFile(share: s, pcName: j.pcName, state: state, done: j.done, at: j.at)
        }
    }

    func save(_ a: Arriving) {
        for f in a.files where f.state == .waiting { save(f.id) }
    }

    func retry(_ a: Arriving) {
        for f in a.files { if case .failed = f.state { retry(f.id) } }
    }

    /// Not now on what waits for Save, Dismiss on what failed. The other files of the folder go on.
    func leave(_ a: Arriving) {
        for f in a.files {
            switch f.state {
            case .waiting: dismiss(f.id)
            case .failed: cancel(f.id) // with the part that did arrive
            case .running, .queued: break
            }
        }
    }

    func stop(_ a: Arriving) {
        // The one on its way last: stopping it starts the next one.
        for f in a.files where f.state != .running { cancel(f.id) }
        for f in a.files where f.state == .running { cancel(f.id) }
    }
}
