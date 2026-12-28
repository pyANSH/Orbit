// SPDX-License-Identifier: GPL-3.0-or-later
import AVKit
import SwiftUI
import UniformTypeIdentifiers

struct HomeClipsView: View {
    let device: Device
    @EnvironmentObject private var store: Store
    @State private var clips: [HomeClip]?
    @State private var deleting: HomeClip?
    @State private var busy = false
    @State private var error: String?

    private var client: AgentClient? { store.agent(device.id).map { store.client($0) } }

    var body: some View {
        List {
            if busy { ProgressView() }
            if let error {
                Text(error)
                Button("Reload clips") { Task { await load() } }
            }
            if let clips {
                if clips.isEmpty { Text("No clips on \(device.name).") }
                ForEach(clips) { clip in
                    NavigationLink {
                        ClipPlayer(device: device, clip: clip)
                    } label: {
                        Label {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(clip.title)
                                Text(clip.details).font(.caption).foregroundStyle(.secondary)
                            }
                        } icon: { Image(systemName: "play.circle") }
                    }
                    .swipeActions(allowsFullSwipe: false) {
                        if clip.live != true {
                            Button("Delete", systemImage: "trash", role: .destructive) { deleting = clip }
                        }
                    }
                }
            }
        }
        .disabled(busy)
        .navigationTitle("Camera clips")
        .task { await load() }
        .refreshable { await load() }
        .confirmationDialog("Delete this clip from \(device.name)?", isPresented: Binding(
            get: { deleting != nil }, set: { if !$0 { deleting = nil } }
        ), titleVisibility: .visible, presenting: deleting) { clip in
            Button("Delete clip", role: .destructive) { Task { await remove(clip) } }
            Button("Cancel", role: .cancel) {}
        } message: { clip in
            Text("\(clip.title), \(clip.recorded). Any copy in Google Drive stays there.")
        }
    }

    private func load() async {
        guard !busy else { return }
        guard let client else { error = "Pair \(device.name) with this iPhone first."; return }
        busy = true
        defer { busy = false }
        do {
            clips = try await client.homeClips()
            error = nil
        } catch {
            self.error = SmartHome.explain(error, pc: device.name)
        }
    }

    private func remove(_ clip: HomeClip) async {
        guard !busy else { return }
        guard let client else { error = "Pair \(device.name) with this iPhone first."; return }
        busy = true
        defer { busy = false }
        do {
            try await client.deleteClip(clip)
            clips?.removeAll { $0.id == clip.id }
            error = nil
        } catch {
            self.error = HomeClip.explain(error, pc: device.name)
        }
    }
}

// AVPlayer sees only a private scheme. Every byte goes through AgentClient, including the requests after a seek.
@MainActor
private final class ClipLoader: NSObject, @preconcurrency AVAssetResourceLoaderDelegate, ObservableObject {
    @Published var player: AVPlayer?
    @Published var problem: String?
    private var requests: [ObjectIdentifier: Task<Void, Never>] = [:]
    private var status: NSKeyValueObservation?
    private var client: AgentClient?
    private let clip: HomeClip

    init(clip: HomeClip) { self.clip = clip }

    func start(_ client: AgentClient) {
        stop()
        self.client = client
        problem = nil
        guard (clip.bytes ?? 0) > 0 else { problem = "This clip has no video yet. Refresh the list."; return }
        let asset = AVURLAsset(url: URL(string: "orbit-clip://local/video.mp4")!)
        asset.resourceLoader.setDelegate(self, queue: .main)
        let item = AVPlayerItem(asset: asset)
        status = item.observe(\.status, options: [.new]) { [weak self] item, _ in
            guard item.status == .failed else { return }
            Task { @MainActor in
                guard let self, self.player?.currentItem === item, self.problem == nil else { return }
                self.problem = "This iPhone couldn't play the clip."
                self.stop()
            }
        }
        player = AVPlayer(playerItem: item)
        player?.play()
    }

    func stop() {
        status = nil
        player?.pause()
        player?.replaceCurrentItem(with: nil)
        player = nil
        client = nil
        for task in requests.values { task.cancel() }
        requests.removeAll()
    }

    func resourceLoader(_ resourceLoader: AVAssetResourceLoader, shouldWaitForLoadingOfRequestedResource request: AVAssetResourceLoadingRequest) -> Bool {
        guard let client, let size = clip.bytes else { return false }
        if let info = request.contentInformationRequest {
            info.contentType = UTType.mpeg4Movie.identifier
            info.contentLength = size
            info.isByteRangeAccessSupported = true
        }
        guard let data = request.dataRequest else { request.finishLoading(); return true }
        let key = ObjectIdentifier(request)
        let clip = self.clip
        requests[key] = Task { [weak self] in
            defer { self?.requests[key] = nil }
            do {
                var offset = max(data.requestedOffset, data.currentOffset)
                let end = data.requestsAllDataToEndOfResource ? size : data.requestedOffset + min(size - data.requestedOffset, Int64(data.requestedLength))
                while offset < end {
                    try Task.checkCancellation()
                    let count = Int(min(end - offset, 512 * 1024))
                    let chunk = try await client.clipRange(clip, from: offset, length: count)
                    try Task.checkCancellation()
                    data.respond(with: chunk)
                    offset += Int64(chunk.count)
                }
                if !Task.isCancelled { request.finishLoading() }
            } catch {
                guard !Task.isCancelled else { return }
                self?.problem = HomeClip.explain(error, pc: client.name ?? "the PC")
                request.finishLoading(with: error)
                self?.stop()
            }
        }
        return true
    }

    func resourceLoader(_ resourceLoader: AVAssetResourceLoader, didCancel request: AVAssetResourceLoadingRequest) {
        requests.removeValue(forKey: ObjectIdentifier(request))?.cancel()
    }
}

private struct ClipPlayer: View {
    let device: Device
    @EnvironmentObject private var store: Store
    @Environment(\.scenePhase) private var phase
    @StateObject private var loader: ClipLoader
    let clip: HomeClip

    init(device: Device, clip: HomeClip) {
        self.device = device
        self.clip = clip
        _loader = StateObject(wrappedValue: ClipLoader(clip: clip))
    }

    var body: some View {
        VStack {
            if let player = loader.player {
                VideoPlayer(player: player)
            } else if let problem = loader.problem {
                Text(problem)
                Button("Try again", action: start).buttonStyle(.bordered)
            } else { ProgressView() }
            Text(clip.recorded).foregroundStyle(.secondary)
        }
        .navigationTitle(clip.title)
        .onAppear { start() }
        .onChange(of: phase) { _, now in
            if now == .active { start() } else { loader.stop() }
        }
        .onDisappear { loader.stop() }
    }

    private func start() {
        guard phase == .active, Features.isOn(SmartHome.feature), !OrbitOff.isOff else { return }
        guard let agent = store.agent(device.id) else { loader.problem = "Pair \(device.name) with this iPhone first."; return }
        loader.start(store.client(agent))
    }
}
