// SPDX-License-Identifier: GPL-3.0-or-later
import QuickLook
import SwiftUI
import UniformTypeIdentifiers

/// Files to and from one PC (PROTOCOL 43): pick files in Files and send them, see what is on its way, and open what
/// the PC sent. Shown on a PC's page; files go only to paired PCs and Macs.
struct FilesView: View {
    @EnvironmentObject var store: Store
    @ObservedObject private var transfers = TransferCenter.shared
    @Environment(\.openURL) private var openURL
    let device: Device
    @State private var picking = false
    @State private var preview: URL?

    init(device: Device) {
        self.device = device
    }

    var body: some View {
        let pc = store.agent(device.id)
        List {
            if let pc {
                Section {
                    Button { picking = true } label: {
                        Label("Send files to \(pc.name)", systemImage: "square.and.arrow.up")
                    }
                } footer: {
                    Text("Pick one or more in Files. Big files go in parts and go on after a dropped connection, while Orbithread is open.")
                }
                let mine = transfers.jobs(for: pc.id)
                let sending = mine.filter { $0.direction == .send }
                let received = mine.filter { $0.direction == .receive }
                if !sending.isEmpty {
                    Section("Sending") {
                        ForEach(sending) { TransferRow(job: $0, preview: $preview) }
                    }
                }
                if !received.isEmpty {
                    Section("From \(pc.name)") {
                        ForEach(received) { TransferRow(job: $0, preview: $preview) }
                    }
                }
            } else {
                Section {
                    Text(device.isAgent
                         ? "Pair \(device.name) with this iPhone to send it files."
                         : "Files go to your paired PCs and Macs.")
                        .foregroundStyle(.secondary)
                }
            }
            Section {
                Button { openURL(TransferCenter.filesAppURL) } label: {
                    Label("Show received files", systemImage: "folder")
                }
            } footer: {
                Text("Files your PCs send are saved in Files › On My iPhone › Orbithread while Orbithread is open. Up to 25 MB they're saved at once; bigger ones wait for Save.")
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("Files")
        .fileImporter(isPresented: $picking, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            guard let pc else { return }
            switch result {
            case .success(let urls): transfers.send(urls, to: pc)
            case .failure: store.toast = "Orbithread can't read that file"
            }
        }
        .quickLookPreview($preview)
    }
}

extension TransferCenter {
    /// Orbit's folder in the Files app.
    static var filesAppURL: URL {
        URL(string: "shareddocuments://" + saveFolder.path.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed)!)!
    }
}

/// One transfer: its name, how far it got, and what can be done with it.
struct TransferRow: View {
    @ObservedObject private var transfers = TransferCenter.shared
    let job: TransferCenter.Job
    @Binding var preview: URL?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 10) {
                Image(systemName: job.direction == .send ? "arrow.up.doc" : "arrow.down.doc")
                    .foregroundStyle(.secondary)
                    .frame(width: 24)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.subheadline.weight(.medium)).lineLimit(1).truncationMode(.middle)
                    Text(status).font(.caption).foregroundStyle(isFailed ? .orange : .secondary).lineLimit(3)
                }
                Spacer(minLength: 0)
            }
            if job.state == .running {
                ProgressView(value: job.fraction)
            }
            HStack(spacing: 16) {
                switch job.state {
                case .waiting:
                    Button("Save") { transfers.save(job.id) }
                    Button("Not now", role: .cancel) { transfers.dismiss(job.id) }.foregroundStyle(.secondary)
                case .running, .queued:
                    Button("Cancel", role: .destructive) { transfers.cancel(job.id) }
                case .failed:
                    Button("Retry") { transfers.retry(job.id) }
                    Button("Dismiss", role: .cancel) { transfers.cancel(job.id) }.foregroundStyle(.secondary)
                case .done:
                    if let f = job.file, job.direction == .receive {
                        Button("Open") { preview = f }
                        ShareLink(item: f) { Text("Share") }
                    }
                    Button("Dismiss", role: .cancel) { transfers.dismiss(job.id) }.foregroundStyle(.secondary)
                }
            }
            .buttonStyle(.borderless)
            .font(.footnote.weight(.medium))
        }
        .padding(.vertical, 2)
    }

    /// The batch's waiting files show as one folder row.
    private var batchWaiting: [TransferCenter.Job] {
        guard job.state == .waiting, let b = job.share?.batch else { return [] }
        return transfers.waitingBatch(b)
    }

    private var title: String {
        if job.state == .waiting, let folder = job.share?.folder, !batchWaiting.isEmpty { return folder }
        return job.name
    }

    private var isFailed: Bool { if case .failed = job.state { return true } else { return false } }

    private var status: String {
        let size = Self.bytes(job.size)
        switch job.state {
        case .queued: return job.direction == .send ? "Waiting to send · \(size)" : "Waiting · \(size)"
        case .waiting:
            if let s = job.share, s.batch != nil, let count = s.count, Transfers.folderNeedsSave(count: s.count, total: s.total) {
                return "Folder from \(job.pcName) · \(count) files · \(Self.bytes(s.total ?? job.size)) · Save to keep it"
            }
            return "From \(job.pcName) · \(size) · Save to keep it"
        case .running:
            return "\(Int(job.fraction * 100))% of \(size)"
        case .failed(let why):
            return (job.direction == .send ? "Not sent: " : "Couldn't receive: ") + why
        case .done:
            return job.direction == .send ? "Sent to \(job.pcName)" : "From \(job.pcName) · saved in Files › Orbithread"
        }
    }

    static func bytes(_ n: Int64) -> String {
        ByteCountFormatter.string(fromByteCount: n, countStyle: .file)
    }
}

/// What PCs are sending this iPhone, under Home: the newest few received files (to save, on their way, or saved).
/// Rows of a big folder send show as one. Also takes new files from the inbox to TransferCenter.
struct IncomingFilesBar: View {
    @EnvironmentObject var store: Store
    @ObservedObject private var transfers = TransferCenter.shared
    @State private var preview: URL?

    var body: some View {
        let rows = visible
        VStack(spacing: 8) {
            ForEach(rows) { j in
                TransferRow(job: j, preview: $preview)
                    .padding(12)
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            }
        }
        .padding(.horizontal, 16)
        .padding(.bottom, rows.isEmpty ? 0 : 8)
        .animation(.default, value: rows.map(\.id))
        .quickLookPreview($preview)
        .onAppear {
            transfers.attach(store)
            transfers.offer(store.inbox.files)
        }
        .onChange(of: store.inbox.files) { _, files in transfers.offer(files) }
    }

    /// Received files not dismissed yet, newest first, one row per waiting folder, at most three.
    private var visible: [TransferCenter.Job] {
        var seenBatches: Set<String> = []
        var out: [TransferCenter.Job] = []
        for j in transfers.jobs.reversed() where j.direction == .receive {
            if j.state == .waiting, let b = j.share?.batch, Transfers.folderNeedsSave(count: j.share?.count, total: j.share?.total) {
                if seenBatches.contains(b) { continue }
                seenBatches.insert(b)
            }
            out.append(j)
            if out.count == 3 { break }
        }
        return out
    }
}
