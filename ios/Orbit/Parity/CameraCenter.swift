// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import SwiftUI
import UIKit

/// The iPhone's camera in a PC's camera viewer (docs/PROTOCOL.md 29): a PC's `media_link` asks, this iPhone asks its
/// person (every time: iOS runs the camera only with Orbit in front), then streams until Stop, the PC's stop, or
/// Orbit leaving the screen. Behind Features → Phone microphone (the PC's "Phone mic and camera").
@MainActor
final class CameraCenter: ObservableObject {
    static let shared = CameraCenter()

    /// A PC's request waiting for Allow or Don't allow.
    @Published var ask: CameraAsk?
    /// The PC the camera streams to now.
    @Published private(set) var running: CameraAsk?
    @Published private(set) var starting = false
    @Published var error: String?
    @Published private(set) var streamer: CameraStreamer?
    weak var store: Store?
    /// Counts up when a start is taken back (Don't allow, the PC's stop, Orbit left the screen), so a start that is
    /// still waiting for iOS or the PC doesn't turn the camera on afterwards.
    private var attempt = 0

    var shown: Bool { ask != nil || running != nil || error != nil }

    /// A PC's `media_link` for the camera (only from a paired PC: CameraLink.ask).
    func handle(_ a: CameraAsk) {
        switch a.op {
        case "start":
            if !Features.isOn("phone-mic") { decline(a, reason: "disabled"); return }
            if UIApplication.shared.applicationState == .background { decline(a, reason: "background"); return }
            if running != nil || starting || (ask != nil && ask?.pc != a.pc) {
                if running?.pc != a.pc && ask?.pc != a.pc { decline(a, reason: "busy") }
                return
            }
            error = nil
            ask = a
        case "stop":
            if ask?.pc == a.pc { ask = nil; attempt += 1 }
            if running?.pc == a.pc { end(tellPC: false) }
        case "switch":
            if running?.pc == a.pc { streamer?.switchCamera() }
        case "torch":
            if running?.pc == a.pc { streamer?.setTorch(a.torch ?? false) }
        default:
            break
        }
    }

    func allow() async {
        guard !starting else { return }
        guard let a = ask, let store, let pc = store.agent(a.pc), let ticket = a.ticket else { ask = nil; return }
        starting = true
        defer { starting = false }
        attempt += 1
        let mine = attempt
        let granted = await AVCaptureDevice.requestAccess(for: .video)
        guard mine == attempt else { return } // deny() told the PC
        guard granted else {
            ask = nil
            error = "Orbithread can’t use the camera. Allow it in Settings → Orbithread → Camera."
            try? await store.client(pc).stopCamera(reason: "permission")
            return
        }
        let c = store.client(pc)
        do {
            let s = try await c.startCamera(ticket: ticket)
            guard mine == attempt else {
                try? await c.stopCamera() // the PC allowed it after the No here
                return
            }
            let st = CameraStreamer()
            st.onEnd = { [weak self, weak st] e in
                guard let st else { return }
                st.stop()
                guard let self, self.streamer === st else { return }
                self.streamer = nil
                self.running = nil
                if let e { self.error = CameraLink.explain(e, pc: pc.name) }
            }
            try st.start(try c.cameraUploadRequest(stream: s.stream), pin: c.pin, front: a.facing == "front")
            streamer = st
            running = a
            ask = nil
        } catch {
            guard mine == attempt else { return }
            ask = nil
            self.error = CameraLink.explain(error, pc: pc.name)
            try? await c.stopCamera()
        }
    }

    /// Don't allow: the PC shows it at once.
    func deny(reason: String? = nil) {
        guard let a = ask else { return }
        ask = nil
        attempt += 1
        decline(a, reason: reason)
    }

    private func decline(_ a: CameraAsk, reason: String?) {
        if let store, let pc = store.agent(a.pc) {
            let c = store.client(pc)
            Task { try? await c.stopCamera(reason: reason) }
        }
    }

    /// Stop (or Orbit left the screen): the camera and the stream end; the PC hears so unless it asked.
    func end(tellPC: Bool = true) {
        streamer?.stop()
        streamer = nil
        if tellPC, let r = running, let store, let pc = store.agent(r.pc) {
            let c = store.client(pc)
            Task { try? await c.stopCamera() }
        }
        running = nil
    }
}

/// Full screen while a PC asks for or uses the camera.
struct CameraLinkView: View {
    @ObservedObject var center = CameraCenter.shared
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        VStack(spacing: 20) {
            if let r = center.running, let st = center.streamer {
                CameraPreview(session: st.capture)
                    .clipShape(RoundedRectangle(cornerRadius: 16))
                    .overlay(alignment: .top) {
                        Text("Camera in use by \(r.pcName)")
                            .font(.footnote.weight(.semibold))
                            .padding(.horizontal, 12).padding(.vertical, 6)
                            .background(Capsule().fill(Color.red))
                            .foregroundStyle(.white)
                            .padding(.top, 12)
                    }
                HStack {
                    Button { st.switchCamera() } label: { Label("Switch", systemImage: "arrow.triangle.2.circlepath.camera") }
                        .buttonStyle(.bordered)
                    Button(role: .destructive) { center.end() } label: { Text("Stop") }
                        .buttonStyle(.primaryStop)
                }
                .controlSize(.large)
            } else if let a = center.ask {
                Spacer()
                Image(systemName: "video.fill").font(.system(size: 56)).foregroundStyle(Palette.text)
                Text("\(a.pcName) wants to use this iPhone’s camera").font(.title3.weight(.semibold)).multilineTextAlignment(.center)
                Text("It shows in Orbithread’s camera window on \(a.pcName). The camera stops when you leave this screen or Orbithread.")
                    .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
                Spacer()
                Button { Task { await center.allow() } } label: { Text(center.starting ? "Starting…" : "Allow") }
                    .buttonStyle(.primary).disabled(center.starting)
                Button("Don’t allow") { center.deny() }.controlSize(.large)
            } else if let e = center.error {
                Spacer()
                Text(e).multilineTextAlignment(.center)
                Spacer()
                Button("OK") { center.error = nil }.buttonStyle(.primary)
            }
        }
        .padding(24)
        .onChange(of: scenePhase) { _, p in
            // Inactive is also iOS's own camera question: only a start left behind in the background is taken back.
            if p == .background { center.deny(reason: "background") }
            if p != .active { center.end() }
        }
    }
}

private struct CameraPreview: UIViewRepresentable {
    let session: AVCaptureSession

    final class PreviewView: UIView {
        override class var layerClass: AnyClass { AVCaptureVideoPreviewLayer.self }
        var preview: AVCaptureVideoPreviewLayer { layer as! AVCaptureVideoPreviewLayer }
    }

    func makeUIView(context: Context) -> PreviewView {
        let v = PreviewView()
        v.preview.session = session
        v.preview.videoGravity = .resizeAspectFill
        return v
    }

    func updateUIView(_ v: PreviewView, context: Context) {
        if v.preview.session !== session { v.preview.session = session }
    }
}
