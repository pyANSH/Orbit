// SPDX-License-Identifier: GPL-3.0-or-later
import AVKit
import SwiftUI
import UniformTypeIdentifiers

struct HomeClipsView: View {
    let device: Device
    @EnvironmentObject private var store: Store
    @State private var clips: [HomeClip]?
    @State private var selection: ClipLoader?
    @State private var deleting: HomeClip?
    @State private var busy = false
    @State private var error: String?

    private var client: AgentClient? { store.agent(device.id).map { store.client($0) } }

    var body: some View {
        List {
            if busy && clips == nil { WaitingRow("Loading clips…").panelRow() }
            if let error {
                NoticeRow(error).panelRow()
                Button("Reload clips") { Task { await load() } }
            }
            if let clips {
                if clips.isEmpty && error == nil {
                    ContentUnavailableView("No clips on \(device.name)", systemImage: "film")
                        .listRowBackground(Color.clear)
                }
                ForEach(clips) { clip in
                    Button { selection = ClipLoader(clip: clip) } label: {
                        RowLabel(clip.title, icon: clip.live == true ? "record.circle" : "play.circle", detail: clip.details, emphasised: true) { RowChevron() }
                    }
                    .buttonStyle(.plain)
                    .panelRow()
                    .swipeActions(allowsFullSwipe: false) {
                        if clip.live != true {
                            Button("Delete", systemImage: "trash", role: .destructive) { deleting = clip }
                        }
                    }
                }
            }
        }
        .panelList()
        .navigationBarTitleDisplayMode(.inline)
        .disabled(busy)
        .navigationTitle("Camera clips")
        // Full screen can hide the inline view without popping its navigation destination.
        .navigationDestination(item: Binding(get: { selection }, set: { next in
            if next == nil { selection?.stop() }
            selection = next
        })) { loader in
            ClipPlayer(device: device, loader: loader)
        }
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
    let clip: HomeClip
    private var position = CMTime.zero
    private var shouldPlay = true
    private var suspended = false
    private var restoring = false
    private var observer: Any?

    init(clip: HomeClip) { self.clip = clip }

    func resume(_ client: AgentClient) {
        let wasSuspended = suspended
        suspended = false
        if let player {
            if wasSuspended && shouldPlay && !restoring { player.play() }
            return
        }
        self.client = client
        problem = nil
        guard (clip.bytes ?? 0) > 0 else { problem = "This clip has no video yet. Refresh the list."; return }
        let asset = AVURLAsset(url: URL(string: "orbit-clip://local/video.mp4")!)
        asset.resourceLoader.setDelegate(self, queue: .main)
        let item = AVPlayerItem(asset: asset)
        restoring = true
        status = item.observe(\.status, options: [.new]) { [weak self] item, _ in
            Task { @MainActor in
                guard let self, let player = self.player, player.currentItem === item else { return }
                if item.status == .failed {
                    self.problem = "This iPhone couldn't play the clip."
                    self.stop()
                } else if item.status == .readyToPlay && self.restoring {
                    if self.position > .zero {
                        _ = await player.seek(to: self.position, toleranceBefore: .zero, toleranceAfter: .zero)
                    }
                    guard self.player === player else { return }
                    self.restoring = false
                    if self.shouldPlay && !self.suspended { player.play() }
                }
            }
        }
        let player = AVPlayer(playerItem: item)
        self.player = player
        // A failed item can already have lost its timeline by the time its status changes.
        observer = player.addPeriodicTimeObserver(forInterval: CMTime(value: 1, timescale: 2), queue: .main) { [weak self, weak player] _ in
            MainActor.assumeIsolated {
                guard self?.player === player else { return }
                self?.remember()
            }
        }
    }

    private func remember() {
        guard !restoring, !suspended, let player, player.currentItem?.status == .readyToPlay else { return }
        let time = player.currentTime()
        if time.isNumeric { position = time }
        shouldPlay = player.timeControlStatus != .paused
    }

    func pause() {
        remember()
        suspended = true
        player?.pause()
    }

    func stop() {
        remember()
        status = nil
        if let observer { player?.removeTimeObserver(observer); self.observer = nil }
        player?.pause()
        player?.replaceCurrentItem(with: nil)
        player = nil
        client = nil
        for task in requests.values { task.cancel() }
        requests.removeAll()
    }

    func resourceLoader(_ resourceLoader: AVAssetResourceLoader, shouldWaitForLoadingOfRequestedResource request: AVAssetResourceLoadingRequest) -> Bool {
        guard let client, let size = clip.bytes, (player?.currentItem?.asset as? AVURLAsset)?.resourceLoader === resourceLoader else { return false }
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
    @ObservedObject var loader: ClipLoader

    var body: some View {
        VStack {
            if let player = loader.player {
                VideoPlayer(player: player)
            } else if let problem = loader.problem {
                NoticeRow(problem)
                Button("Try again", action: start).buttonStyle(.primaryInline)
            } else { ProgressView("Opening clip…") }
            Text(loader.clip.details).font(.subheadline).foregroundStyle(Palette.muted).padding()
        }
        .navigationTitle(loader.clip.title)
        .onChange(of: phase, initial: true) { _, now in
            switch now {
            case .active: if loader.problem == nil { start() }
            case .background: loader.stop()
            default: loader.pause()
            }
        }
    }

    private func start() {
        guard phase == .active, Features.isOn(SmartHome.feature), !OrbitOff.isOff else { return }
        guard let agent = store.agent(device.id) else { loader.problem = "Pair \(device.name) with this iPhone first."; return }
        loader.resume(store.client(agent))
    }
}
