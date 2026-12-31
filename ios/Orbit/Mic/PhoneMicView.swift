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
    @State private var model = PhoneMicModel()

    init(device: Device) {
        self.device = device
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Panel {
                    RowLabel(device.name, icon: device.symbol, detail: headline, emphasised: true) {
                        if model.state == .starting { ProgressView() }
                        if model.state == .on {
                            Image(systemName: "mic.fill").foregroundStyle(Palette.danger).accessibilityHidden(true)
                        }
                    }
                    if model.state == .on { MicrophoneLevel(model: model) }
                }
                if let error = model.error { NoticeRow(error) }
                Button(role: model.state == .on ? .destructive : nil) {
                    if model.state == .off {
                        Task { await model.start(client(), pc: device.name) }
                    } else {
                        model.stop()
                    }
                } label: {
                    Label(model.state == .on ? "Stop microphone" : model.state == .starting ? "Connecting…" : "Start microphone",
                          systemImage: model.state == .on ? "stop.fill" : "mic.fill")
                }
                .buttonStyle(model.state == .on ? .primaryStop : .primary)
                .disabled(model.state == .starting)
                Panel {
                    Toggle("Keep microphone on in background", isOn: $background)
                        .padding(Metrics.margin)
                }
                Text(background ? "The PC can hear you while this iPhone is locked or you use another app. Go back to disconnect." :
                         "The microphone stops when you leave this screen or switch apps.")
                    .font(.footnote).foregroundStyle(Palette.muted)
                    .padding(.horizontal, 4)
                Label("Choose “CABLE Output” as the microphone in your PC app. The PC may ask you to allow the connection.",
                      systemImage: "info.circle")
                    .font(.subheadline).foregroundStyle(Palette.muted)
                    .padding(.horizontal, 4)
            }
            .padding(Metrics.margin)
        }
        .navigationTitle("iPhone microphone")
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
        case .off: return "Microphone off"
        case .starting: return "Waiting for approval…"
        case .on: return "Sending audio from this iPhone"
        }
    }

    private func client() -> AgentClient? { store.agent(device.id).map { store.client($0) } }
}

/// Only the meter reads the input level, which changes ten times a second.
private struct MicrophoneLevel: View {
    let model: PhoneMicModel

    var body: some View {
        ProgressView(value: model.level, total: 1)
            .tint(Palette.danger)
            .padding(.horizontal, Metrics.margin)
            .padding(.bottom, Metrics.margin)
            .accessibilityLabel("Microphone level")
    }
}

@MainActor @Observable
final class PhoneMicModel {
    enum State { case off, starting, on }

    private(set) var state = State.off
    private(set) var error: String?
    private(set) var level: Float = 0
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
