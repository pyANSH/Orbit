// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit
import UniformTypeIdentifiers

// "Share → Orbit": sends what another app shares (files, photos, text, a link) to one paired PC, straight from this
// extension over the home network or Tailscale with the token the app shared (AppGroup). Files go in parts like the app's (FileSender);
// the sheet stays open until they are sent, since iOS stops a share extension once it closes.

/// The extension's entry point (NSExtensionPrincipalClass in project.yml): hosts the SwiftUI sheet.
final class ShareViewController: UIViewController {
    override func viewDidLoad() {
        super.viewDidLoad()
        let providers = (extensionContext?.inputItems as? [NSExtensionItem] ?? []).flatMap { $0.attachments ?? [] }
        let model = ShareModel(providers: providers) { [weak self] sent in
            if sent {
                self?.extensionContext?.completeRequest(returningItems: nil)
            } else {
                self?.extensionContext?.cancelRequest(withError: CocoaError(.userCancelled))
            }
        }
        let host = UIHostingController(rootView: ShareSheet(model: model))
        addChild(host)
        host.view.frame = view.bounds
        host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(host.view)
        host.didMove(toParent: self)
    }
}

/// One thing shared: a file (copied out of the sharing app first), a web link or text.
enum SharedItem {
    case file(URL, name: String)
    case link(String)
    case text(String)
}

@MainActor
final class ShareModel: ObservableObject {
    let snapshot: SharedSnapshot?
    @Published var target: String
    @Published private(set) var items: [SharedItem] = []
    @Published private(set) var loading = true
    @Published private(set) var sending = false
    @Published private(set) var status: String?
    @Published private(set) var error: String?
    /// Bytes sent of all files so far, and of how many.
    @Published private(set) var sent: Int64 = 0
    @Published private(set) var total: Int64 = 0
    /// Shared things that couldn't be read: they aren't sent, and the sheet says so.
    @Published private(set) var unread = 0
    private let providers: [NSItemProvider]
    private let finish: (Bool) -> Void
    private var task: Task<Void, Never>?

    init(providers: [NSItemProvider], finish: @escaping (Bool) -> Void) {
        self.providers = providers
        self.finish = finish
        let snap = AppGroup.load()
        snapshot = snap
        let agents = snap?.agents ?? []
        let last = AppGroup.lastShareTarget
        target = agents.first { $0.id == last }?.id ?? agents.first?.id ?? ""
    }

    /// The temporary folder this extension copies shared files into (emptied each time).
    nonisolated private static var inbox: URL { FileManager.default.temporaryDirectory.appendingPathComponent("share", isDirectory: true) }

    func load() async {
        defer { loading = false }
        try? FileManager.default.removeItem(at: Self.inbox)
        try? FileManager.default.createDirectory(at: Self.inbox, withIntermediateDirectories: true)
        var out: [SharedItem] = []
        for (i, p) in providers.enumerated() {
            if let item = await Self.item(p, index: i) { out.append(item) }
        }
        items = out
        unread = providers.count - out.count
        total = Self.bytes(out)
        if out.isEmpty { error = "Orbithread can't send this. Share a file, a photo, text or a link." }
    }

    private static func bytes(_ items: [SharedItem]) -> Int64 {
        items.reduce(0) { sum, it in
            if case .file(let u, _) = it { return sum + ((try? FileSender.size(of: u)) ?? 0) }
            return sum
        }
    }

    /// What one attachment is, in this order: a file, a web link, text, any other data as a file.
    private static func item(_ p: NSItemProvider, index: Int) async -> SharedItem? {
        let file = UTType.fileURL.identifier, url = UTType.url.identifier, text = UTType.plainText.identifier
        if p.hasItemConformingToTypeIdentifier(file) {
            return await copy(p, type: UTType.item.identifier, index: index)
        }
        if p.hasItemConformingToTypeIdentifier(url),
           let u = try? await p.loadItem(forTypeIdentifier: url) as? URL, !u.isFileURL {
            return .link(u.absoluteString)
        }
        // Text without a file name is text (a note, a selection); a named one is a .txt file.
        if p.hasItemConformingToTypeIdentifier(text), p.suggestedName == nil,
           let s = try? await p.loadItem(forTypeIdentifier: text) as? String, !s.isEmpty {
            return .text(s)
        }
        let type = p.registeredTypeIdentifiers.first { UTType($0)?.conforms(to: .data) == true } ?? UTType.data.identifier
        return await copy(p, type: type, index: index)
    }

    /// Copies the attachment's file into this extension's own folder (the system's copy goes away after the call).
    private static func copy(_ p: NSItemProvider, type: String, index: Int) async -> SharedItem? {
        await withCheckedContinuation { (done: CheckedContinuation<SharedItem?, Never>) in
            _ = p.loadFileRepresentation(forTypeIdentifier: type) { url, _ in
                guard let url else { return done.resume(returning: nil) }
                let name = Transfers.safeFileName(p.suggestedName.map { n in
                    n.contains(".") || url.pathExtension.isEmpty ? n : n + "." + url.pathExtension
                } ?? url.lastPathComponent)
                // One folder per item, so two shared files with the same name don't collide.
                let dir = inbox.appendingPathComponent(String(index), isDirectory: true)
                let dest = dir.appendingPathComponent(name)
                do {
                    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
                    try FileManager.default.copyItem(at: url, to: dest)
                    done.resume(returning: .file(dest, name: name))
                } catch {
                    done.resume(returning: nil)
                }
            }
        }
    }

    var summary: String {
        let files = items.filter { if case .file = $0 { return true } else { return false } }.count
        if files == items.count {
            return files == 1 ? "1 file · \(ByteCountFormatter.string(fromByteCount: total, countStyle: .file))"
                : "\(files) files · \(ByteCountFormatter.string(fromByteCount: total, countStyle: .file))"
        }
        if items.count == 1, case .link(let u) = items[0] { return u }
        if items.count == 1, case .text(let t) = items[0] { return String(t.prefix(200)) }
        return "\(items.count) items"
    }

    func send() {
        // Turn Orbit off, and Files and sending off in Features: the share target says so and sends nothing.
        if AppGroup.readSwitches() { error = "\(OrbitOff.message). Turn it on in Orbithread to send."; return }
        if !Features.isOn("files") { error = "Files and sending is turned off in Features."; return }
        guard let snap = snapshot, let pc = snap.agent(target) else { return }
        AppGroup.lastShareTarget = pc.id
        sending = true
        error = nil
        sent = 0
        let items = self.items
        total = Self.bytes(items)
        task = Task {
            var before: Int64 = 0
            var done = 0
            do {
                status = "Reaching \(pc.name)…"
                let client = try await snap.reach(pc.id)
                let sender = FileSender(client: client, pcId: pc.id, pcName: pc.name, phoneId: snap.phoneId)
                for item in items {
                    switch item {
                    case .file(let u, let name):
                        status = "Sending \(name)…"
                        let base = before
                        try await sender.send(u, name: name) { n in
                            Task { @MainActor [weak self] in self?.sent = base + n }
                        }
                        before += (try? FileSender.size(of: u)) ?? 0
                    case .link(let s), .text(let s):
                        status = "Sending…"
                        try await client.post(InboxState.outgoingText(s, to: pc.id, from: snap.phoneId, now: Date()))
                    }
                    done += 1
                }
                try? FileManager.default.removeItem(at: Self.inbox)
                finish(true)
            } catch is CancellationError {
                return
            } catch {
                sending = false
                status = nil
                self.items = Array(items.dropFirst(done)) // Send again sends only what isn't there yet
                total = Self.bytes(self.items)
                self.error = (done > 0 ? "\(done) of \(items.count) sent. " : "") + Transfers.explain(error, pc: pc.name)
            }
        }
    }

    func cancel() {
        task?.cancel()
        try? FileManager.default.removeItem(at: Self.inbox)
        finish(false)
    }
}

struct ShareSheet: View {
    @ObservedObject var model: ShareModel

    var body: some View {
        NavigationStack {
            Form {
                if let snap = model.snapshot, !snap.agents.isEmpty {
                    Section {
                        if model.loading {
                            HStack { ProgressView(); Text("Getting it ready…").foregroundStyle(.secondary) }
                        } else if !model.items.isEmpty {
                            Text(model.summary).lineLimit(4)
                            if model.unread > 0 {
                                Text(model.unread == 1 ? "1 more couldn't be read and won't be sent." : "\(model.unread) more couldn't be read and won't be sent.")
                                    .font(.footnote).foregroundStyle(.secondary)
                            }
                        }
                    }
                    Section("Send to") {
                        Picker("Send to", selection: $model.target) {
                            ForEach(snap.agents) { a in Text(a.name).tag(a.id) }
                        }
                        .disabled(model.sending)
                    }
                    if model.sending {
                        Section {
                            if model.total > 0 {
                                ProgressView(value: Double(model.sent), total: Double(max(model.total, 1)))
                            }
                            Text(model.status ?? "Sending…").font(.footnote).foregroundStyle(.secondary)
                        } footer: {
                            Text("Keep this open until it's sent.")
                        }
                    }
                } else {
                    Text("Open Orbithread and pair a PC first. Then you can share to it from here.")
                        .foregroundStyle(.secondary)
                }
                if let e = model.error {
                    Label(e, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(Color.orange)
                }
            }
            .navigationTitle("Orbithread")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { model.cancel() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Send") { model.send() }
                        .disabled(model.loading || model.sending || model.items.isEmpty || model.snapshot?.agent(model.target) == nil)
                }
            }
        }
        .task { await model.load() }
    }
}
