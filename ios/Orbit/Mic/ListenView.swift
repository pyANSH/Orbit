// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import MediaPlayer
import SwiftUI

struct ListenView: View {
    @EnvironmentObject private var store: Store
    @ObservedObject private var player = PCListener.shared
    @AppStorage("listenLow") private var low = false
    @AppStorage private var noMute: Bool
    let device: Device

    init(device: Device) {
        self.device = device
        _noMute = AppStorage(wrappedValue: false, "listenNoMute.\(device.id)")
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Panel {
                    RowLabel(device.name, icon: device.symbol, detail: status, emphasised: true) {
                        if player.starting { ProgressView() }
                        if player.playing {
                            Image(systemName: "headphones").foregroundStyle(Palette.live).accessibilityHidden(true)
                        }
                    }
                }
                if let problem = player.problem { NoticeRow(problem) }
                if player.playing || player.starting {
                    Button(player.starting ? "Cancel connection" : "Stop listening", systemImage: "stop.fill", role: .destructive) {
                        player.stop()
                    }
                    .buttonStyle(.primaryStop)
                } else {
                    Button("Start listening", systemImage: "headphones") {
                        guard let agent = store.agent(device.id) else { player.problem = "Pair this PC first."; return }
                        player.start(store.client(agent), device: device, low: low)
                    }
                    .buttonStyle(.primary)
                }
                Panel {
                    if player.playing {
                        Button { player.changeMute() } label: {
                            RowLabel(player.muted ? "Unmute PC" : "Mute PC", icon: player.muted ? "speaker.wave.2" : "speaker.slash") {
                                if player.changing { ProgressView() }
                            }
                        }
                        .buttonStyle(.plain)
                        .disabled(player.changing)
                    } else {
                        Toggle("Mute PC while listening", isOn: Binding(get: { !noMute }, set: { noMute = !$0 }))
                            .padding(Metrics.margin)
                        Divider().padding(.leading, Metrics.margin)
                        Toggle("Use less data", isOn: $low).padding(Metrics.margin)
                    }
                }
                .disabled(player.starting)
                Text("Audio continues when you lock this iPhone or switch apps. Stop on the Lock Screen or go back to disconnect.")
                    .font(.footnote).foregroundStyle(Palette.muted)
                    .padding(.horizontal, 4)
            }
            .padding(Metrics.margin)
        }
        .navigationTitle("Listen to PC")
        .navigationBarTitleDisplayMode(.inline)
        .onDisappear { player.stop() }
    }

    private var status: String {
        if player.starting { return "Connecting…" }
        if player.playing { return player.muted ? "Playing on this iPhone only" : "Playing on this iPhone and PC" }
        return "Play this PC’s audio on your iPhone"
    }
}

/// Only StreamReader's serial delegate queue touches the incoming buffer reference.
private final class ListenStream: @unchecked Sendable {
    var buffer: ListenBuffer?
}

@MainActor
private final class PCListener: ObservableObject {
    static let shared = PCListener()
    @Published private(set) var playing = false
    @Published private(set) var starting = false
    @Published private(set) var muted = false
    @Published private(set) var changing = false
    @Published var problem: String?
    private var reader: StreamReader?
    private var engine: AVAudioEngine?
    private var client: AgentClient?
    private var generation = 0
    private var pc = ""
    private var commands: [(MPRemoteCommand, Any)] = []
    private var route: NSObjectProtocol?
    // DELETE addresses a phone and kind, not an individual grant. A late approval must
    // be released before another start, including after closing and reopening this page.
    private var handover: Task<Void, Never>?
    private var manual = false

    func start(_ client: AgentClient, device: Device, low: Bool) {
        guard !starting, !playing else { return }
        generation += 1
        let current = generation
        starting = true
        problem = nil
        pc = device.id
        manual = false
        let mute = !UserDefaults.standard.bool(forKey: "listenNoMute.\(pc)")
        let previous = handover
        handover = Task { [weak self] in
            guard let self else { return }
            do {
                await previous?.value
                guard current == generation else { return }
                guard Features.isOn("phone-mic") else { stop(); return }
                let stream = try await client.startListening(low: low, mute: mute)
                guard current == generation else {
                    try? await client.stopListening()
                    return
                }
                self.client = client
                guard Features.isOn("phone-mic") else { stop(); return }
                let request = try client.listenRequest(stream.stream)
                try PhoneAudio.shared.begin(.listen) { [weak self] in self?.stop("Listening was interrupted.") }
                let pipe = ListenStream()
                reader = StreamReader(request: request, pin: client.pin, idle: 10, onResponse: { [weak self] response in
                    let format = ListenFormat(stream, low: low, header: response.value(forHTTPHeaderField: "Content-Type"))
                    let held = response.value(forHTTPHeaderField: "X-Orbit-Muted") == "1"
                    let buffer = ListenBuffer(format, muted: held)
                    pipe.buffer = buffer
                    Task { @MainActor in
                        guard let self, self.generation == current else { return }
                        self.muted = held
                        do { try self.play(buffer, name: device.name) }
                        catch { self.stop(error.localizedDescription) }
                    }
                }, onData: { [weak self] data in
                    if pipe.buffer?.append(data) == true {
                        Task { @MainActor in
                            guard current == self?.generation else { return }
                            let devices = try? await client.devices()
                            guard let self, current == self.generation, !self.manual, self.muted,
                                  devices?.devices.first(where: { $0.id == device.id })?.media?.isPlaying == true else { return }
                            self.changeMute(automatic: true)
                        }
                    }
                    return true
                }, onEnd: { [weak self] reason in
                    Task { @MainActor in
                        guard self?.generation == current else { return }
                        if case .status(404) = reason { self?.stop("Update Orbithread on \(device.name) to listen.") }
                        else { self?.stop("The PC stopped playing or the connection was lost.") }
                    }
                })
            } catch {
                guard current == generation else { return }
                stop((error as? APIError)?.status == 404 ? "Update Orbithread on \(device.name) to listen." : error.localizedDescription)
            }
        }
    }

    func changeMute(automatic: Bool = false) {
        guard let client, !changing else { return }
        changing = true
        manual = !automatic
        let current = generation
        let on = !muted
        Task {
            guard current == generation else { return }
            do {
                let now = try await client.muteListening(on)
                guard current == generation else { return }
                muted = now
                problem = automatic ? "Muting this PC also silences Orbithread. PC sound will stay on." : nil
                UserDefaults.standard.set(!now, forKey: "listenNoMute.\(pc)")
            } catch {
                guard current == generation else { return }
                problem = error.localizedDescription
            }
            changing = false
        }
    }

    private func play(_ buffer: ListenBuffer, name: String) throws {
        let engine = AVAudioEngine()
        let f = buffer.format
        let format = AVAudioFormat(standardFormatWithSampleRate: Double(f.rate), channels: AVAudioChannelCount(f.channels))!
        let source = AVAudioSourceNode(format: format) { _, _, frames, list in
            let output = UnsafeMutableAudioBufferListPointer(list)
            for channel in output {
                if let p = channel.mData { memset(p, 0, Int(channel.mDataByteSize)) }
            }
            _ = buffer.read(frames: Int(frames)) { bytes, count in
                for channel in 0..<f.channels {
                    guard let samples = output[channel].mData?.assumingMemoryBound(to: Float.self) else { continue }
                    for frame in 0..<count {
                        let i = frame * f.frame + channel * 2
                        let value = bytes.loadUnaligned(fromByteOffset: i, as: Int16.self)
                        samples[frame] = Float(Int16(littleEndian: value)) / 32768
                    }
                }
            }
            return noErr
        }
        engine.attach(source)
        engine.connect(source, to: engine.mainMixerNode, format: format)
        try engine.start()
        self.engine = engine
        starting = false
        playing = true
        route = NotificationCenter.default.addObserver(forName: .AVAudioEngineConfigurationChange, object: engine, queue: .main) { [weak self, weak engine] _ in
            MainActor.assumeIsolated {
                if let engine, self?.engine === engine { self?.stop("The audio output changed. Start listening again.") }
            }
        }
        let remote = MPRemoteCommandCenter.shared()
        for command in [remote.stopCommand, remote.pauseCommand, remote.togglePlayPauseCommand] {
            let token = command.addTarget { [weak self] _ in
                Task { @MainActor in self?.stop() }
                return .success
            }
            commands.append((command, token))
        }
        MPNowPlayingInfoCenter.default().nowPlayingInfo = [
            MPMediaItemPropertyTitle: name, MPMediaItemPropertyArtist: "Orbithread",
            MPNowPlayingInfoPropertyIsLiveStream: true, MPNowPlayingInfoPropertyPlaybackRate: 1.0
        ]
    }

    func stop(_ message: String? = nil) {
        generation += 1
        starting = false
        playing = false
        changing = false
        problem = message
        if let route { NotificationCenter.default.removeObserver(route) }
        route = nil
        let ownsAudio = reader != nil
        reader?.cancel()
        reader = nil
        engine?.stop()
        engine = nil
        if let client {
            for (command, target) in commands { command.removeTarget(target) }
            commands = []
            if ownsAudio {
                MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
                PhoneAudio.shared.end(.listen)
            }
            self.client = nil
            handover = Task { try? await client.stopListening() }
        }
    }
}
