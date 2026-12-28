// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import SwiftUI

/// This iPhone as a paired PC's microphone (docs/PROTOCOL.md 29): the PC plays it into its virtual cable, and apps
/// there pick "CABLE Output" as their microphone. Closing this screen always ends the link.
@MainActor
struct PhoneMicView: View {
    let device: Device
    @EnvironmentObject var store: Store
    @Environment(\.scenePhase) private var scenePhase
    @AppStorage("backgroundMicrophone") private var background = false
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
                    }
                    .buttonStyle(model.state == .on ? .primaryStop : .primary)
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
                Toggle("Keep sending sound in the background", isOn: $background)
                Text(background ? "The PC can hear you while the iPhone is locked or you use another app. Tap Stop or go back to disconnect." :
                         "The microphone stops when you leave this screen or Orbithread.")
                    .font(.footnote).foregroundStyle(.secondary)
            }
        }
        .navigationTitle("Use as microphone")
        .navigationBarTitleDisplayMode(.inline)
        .onDisappear { model.stop() }
        .onChange(of: scenePhase) { _, p in
            if p == .background, model.state != .off, !background || model.state == .starting {
                model.stop(note: "The microphone stopped when you left Orbithread.")
            }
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
    private var disconnect: Task<Void, Never>?
    /// Counts up at every start and stop: a start that was stopped while the PC asked its user goes no further.
    private var attempt = 0

    func start(_ c: AgentClient?, pc: String) async {
        guard let c else {
            error = "Pair \(pc) first."
            return
        }
        error = nil
        state = .starting
        attempt += 1
        let mine = attempt
        await disconnect?.value
        guard mine == attempt else { return }
        let allowed = await PhoneAudio.permission()
        guard mine == attempt else { return }
        guard allowed else {
            state = .off
            error = "Allow the microphone for Orbithread in iPhone Settings → Privacy & Security → Microphone."
            return
        }
        guard Features.isOn("phone-mic") else { ended(nil); return }
        client = c
        do {
            let s = try await c.startMic()
            guard mine == attempt else { return }
            guard Features.isOn("phone-mic") else { ended(nil); return }
            try PhoneAudio.shared.begin(.microphone) { [weak self] in
                self?.stop(note: "The microphone was interrupted.")
            }
            let m = MicStreamer()
            streamer = m
            m.onLevel = { [weak self] l in if self?.attempt == mine { self?.level = l } }
            m.onEnd = { [weak self] _ in
                guard self?.attempt == mine else { return }
                self?.ended("The microphone was interrupted or disconnected from \(pc).")
            }
            try m.start(try c.micUploadRequest(stream: s.stream), pin: c.pin)
            state = .on
        } catch {
            guard mine == attempt else { return }
            ended(MicLink.explain(error, pc: pc))
        }
    }

    /// This iPhone's Stop: the stream ends and the PC is told at once.
    func stop(note: String? = nil) {
        let was = state
        ended(note)
        if was == .on, let c = client { disconnect = Task { try? await c.stopMic() } }
    }

    private func ended(_ note: String?) {
        attempt += 1
        streamer?.stop()
        if streamer != nil { PhoneAudio.shared.end(.microphone) }
        streamer = nil
        state = .off
        level = 0
        if let note { error = note }
    }
}
