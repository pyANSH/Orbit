// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import SwiftUI

/// This iPhone as a paired PC's microphone (docs/PROTOCOL.md 29): the PC plays it into its virtual cable, and apps
/// there pick "CABLE Output" as their microphone. Runs only while this screen is open and Orbit is in front: iOS
/// would let an audio background mode keep it going, but a microphone that stays on after you leave the app is
/// not what anyone expects, so leaving stops it.
@MainActor
struct PhoneMicView: View {
    let device: Device
    @EnvironmentObject var store: Store
    @Environment(\.scenePhase) private var scenePhase
    @StateObject private var model = PhoneMicModel()

    init(device: Device) {
        self.device = device
    }

    var body: some View {
        List {
            Section {
                VStack(spacing: 16) {
                    Image(systemName: model.state == .on ? "mic.fill" : "mic.slash")
                        .font(.system(size: 44, weight: .semibold))
                        .foregroundStyle(model.state == .on ? Color.white : Color.secondary)
                        .frame(width: 96, height: 96)
                        .background(Circle().fill(model.state == .on ? Color.red : Color.secondary.opacity(0.15)))
                        .scaleEffect(model.state == .on ? 1 + CGFloat(model.level) * 0.12 : 1)
                        .animation(.easeOut(duration: 0.1), value: model.level)
                        .accessibilityHidden(true)
                    Text(headline).font(.headline).multilineTextAlignment(.center)
                    Button(role: model.state == .on ? .destructive : nil) {
                        if model.state == .off {
                            Task { await model.start(client(), pc: device.name) }
                        } else {
                            model.stop()
                        }
                    } label: {
                        Text(model.state == .on ? "Stop" : model.state == .starting ? "Starting…" : "Use as microphone")
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(model.state == .on ? Color.red : Color.accentColor)
                    .controlSize(.large)
                    .disabled(model.state == .starting)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
            }
            if let e = model.error {
                Section { Text(e).font(.footnote) }
            }
            Section {
                Text("On \(device.name), choose “CABLE Output” as the microphone in your call or recording app. \(device.name) may ask before it lets this iPhone in.")
                    .font(.footnote).foregroundStyle(.secondary)
                Text("The microphone stops when you leave this screen or Orbithread.")
                    .font(.footnote).foregroundStyle(.secondary)
            }
        }
        .navigationTitle("Use as microphone")
        .navigationBarTitleDisplayMode(.inline)
        .onDisappear { model.stop() }
        .onChange(of: scenePhase) { _, p in
            if p != .active, model.state != .off { model.stop(note: "Stopped: Orbithread left the screen.") }
        }
    }

    private var headline: String {
        switch model.state {
        case .off: return "This iPhone isn’t sending sound"
        case .starting: return "Waiting for \(device.name)…"
        case .on: return "On: \(device.name) hears this iPhone"
        }
    }

    private func client() -> AgentClient? { store.agent(device.id).map { store.client($0) } }
}

@MainActor
final class PhoneMicModel: ObservableObject {
    enum State { case off, starting, on }

    @Published private(set) var state = State.off
    @Published private(set) var error: String?
    @Published private(set) var level: Float = 0
    private var streamer: MicStreamer?
    private var client: AgentClient?
    /// Counts up at every start and stop: a start that was stopped while the PC asked its user goes no further.
    private var attempt = 0

    func start(_ c: AgentClient?, pc: String) async {
        guard let c else {
            error = "Pair \(pc) first."
            return
        }
        error = nil
        guard await Self.permission() else {
            error = "Allow the microphone for Orbithread in iPhone Settings → Privacy & Security → Microphone."
            return
        }
        state = .starting
        client = c
        attempt += 1
        let mine = attempt
        do {
            let s = try await c.startMic()
            guard mine == attempt else { // stopped while the PC was asking its user
                if state == .off { try? await c.stopMic() }
                return
            }
            let m = MicStreamer()
            streamer = m
            m.onLevel = { [weak self] l in self?.level = l }
            m.onEnd = { [weak self] _ in self?.ended("\(pc) stopped the microphone, or the connection was lost.") }
            try m.start(try c.micUploadRequest(stream: s.stream), pin: c.pin)
            state = .on
        } catch {
            guard mine == attempt else { return }
            streamer?.stop()
            streamer = nil
            state = .off
            self.error = MicLink.explain(error, pc: pc)
        }
    }

    /// This iPhone's Stop: the stream ends and the PC is told at once.
    func stop(note: String? = nil) {
        let was = state
        ended(note)
        if was == .on, let c = client { Task { try? await c.stopMic() } }
    }

    private func ended(_ note: String?) {
        attempt += 1
        streamer?.stop()
        streamer = nil
        state = .off
        level = 0
        if let note { error = note }
    }

    private static func permission() async -> Bool {
        switch AVAudioApplication.shared.recordPermission {
        case .granted: return true
        case .denied: return false
        default: return await AVAudioApplication.requestRecordPermission()
        }
    }
}
