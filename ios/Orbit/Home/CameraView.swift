// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import SwiftUI

@MainActor
private final class CameraModel: ObservableObject {
    @Published var renderer: H264Renderer?
    @Published var aspect: CGFloat = 16 / 9
    @Published var playing = false
    @Published var problem: String?
    @Published var movingError: String?
    @Published var still: UIImage?
    @Published var taken: Date?
    let motion = CameraMotion()
    private var reader: StreamReader?

    func stop() {
        if let pending = motion.leave() {
            // iOS can suspend the app before a late move reply and the stop that follows it.
            var id = UIBackgroundTaskIdentifier.invalid
            func finish() {
                if id != .invalid { UIApplication.shared.endBackgroundTask(id); id = .invalid }
            }
            id = UIApplication.shared.beginBackgroundTask(withName: "Stop camera") {
                MainActor.assumeIsolated { finish() }
            }
            Task { await pending.value; finish() }
        }
        reader?.cancel()
        reader = nil
        renderer = nil
        playing = false
        still = nil
        taken = nil
    }

    func watch(_ camera: HomeCamera, pc: String, route: () -> AgentClient?) async {
        problem = nil
        while !Task.isCancelled && Features.isOn(SmartHome.feature) && !OrbitOff.isOff {
            guard let client = route() else { problem = "Pair \(pc) with this iPhone first."; return }
            let recovery: CameraRecovery
            do {
                try await connect(camera.id, client: client)
                return
            } catch {
                if Task.isCancelled { return }
                problem = SmartHome.explain(error, pc: pc)
                recovery = CameraRecovery(error, camera: camera)
            }
            motion.stop()
            playing = false
            renderer = nil
            if recovery.snapshot, still == nil, let data = try? await client.homeSnapshot(camera.id), !Task.isCancelled {
                still = UIImage(data: data)
                taken = Date()
            }
            if !recovery.retry { return }
            try? await Task.sleep(for: .seconds(2))
        }
    }

    private enum Update {
        case event(StreamEvent)
        case end(StreamReader.End)
    }

    private func connect(_ id: String, client: AgentClient) async throws {
        let request = try client.cameraRequest(id)
        let renderer = H264Renderer()
        self.renderer = renderer
        let (events, output) = AsyncStream<Update>.makeStream()
        let pipe = StreamPipe(renderer: renderer, sender: nil) { event in
            switch event {
            case .config, .shown, .broken, .videoFailed: output.yield(.event(event))
            default: break
            }
        }
        let stream = StreamReader(request: request, pin: client.pin, idle: 12, onData: { pipe.feed($0) },
                                  onEnd: { output.yield(.end($0)) })
        reader = stream
        defer {
            stream.cancel()
            output.finish()
            if reader === stream { reader = nil }
        }
        for await update in events {
            try Task.checkCancellation()
            switch update {
            case .event(.config(let config)):
                aspect = CGFloat(config.w) / CGFloat(config.h)
            case .event(.shown):
                playing = true
                problem = nil
                still = nil
                taken = nil
            case .event(.videoFailed):
                throw APIError(message: "This iPhone can't decode the camera's video.", kind: .badAnswer)
            case .end(.status(let code)):
                throw APIError(message: "The PC couldn't send live video.", kind: .http(code))
            default:
                throw APIError(message: "Lost the camera connection. Reconnecting…", kind: .dropped)
            }
        }
    }
}

private struct CameraPicture: UIViewRepresentable {
    let layer: AVSampleBufferDisplayLayer

    final class Picture: UIView {
        override func layoutSubviews() {
            super.layoutSubviews()
            layer.sublayers?.first?.frame = bounds
        }
    }

    func makeUIView(context: Context) -> Picture {
        let view = Picture()
        view.layer.addSublayer(layer)
        return view
    }

    func updateUIView(_ uiView: Picture, context: Context) {}
}

struct CameraView: View {
    let device: Device
    let camera: HomeCamera
    @EnvironmentObject private var store: Store
    @Environment(\.scenePhase) private var phase
    @StateObject private var model = CameraModel()
    @State private var attempt = 0

    private var client: AgentClient? { store.agent(device.id).map { store.client($0) } }

    var body: some View {
        ScrollView {
            VStack(spacing: 16) {
                if let renderer = model.renderer {
                    CameraPicture(layer: renderer.layer)
                        .id(ObjectIdentifier(renderer))
                        .aspectRatio(model.aspect, contentMode: .fit)
                        .background(.black)
                        .accessibilityLabel("Live video from \(camera.title)")
                        .frame(height: model.playing ? nil : 0)
                        .clipped()
                }
                if !model.playing {
                    if let still = model.still, let date = model.taken {
                        Image(uiImage: still).resizable().scaledToFit().accessibilityLabel("Picture from \(camera.title)")
                        Text("Still picture taken at \(date.formatted(date: .omitted, time: .standard))").font(.caption)
                    }
                    if let problem = model.problem {
                        Text(problem)
                        Button("Try live video again") { attempt += 1 }.buttonStyle(.bordered)
                    } else {
                        ProgressView("Connecting to \(camera.title)…")
                    }
                }
                if camera.ptz == true && model.playing {
                    HStack(spacing: 32) {
                        VStack(spacing: 8) {
                            control("Tilt up", "chevron.up", .up)
                            HStack(spacing: 64) {
                                control("Pan left", "chevron.left", .left)
                                control("Pan right", "chevron.right", .right)
                            }
                            control("Tilt down", "chevron.down", .down)
                        }
                        VStack(spacing: 16) {
                            control("Zoom in", "plus.magnifyingglass", .closer)
                            control("Zoom out", "minus.magnifyingglass", .farther)
                        }
                    }
                    .padding(Metrics.margin)
                    .card()
                }
                if let message = model.movingError { Text(message).foregroundStyle(Palette.danger) }
            }
            .padding()
        }
        .background(Palette.page)
        .navigationTitle(camera.title)
        .navigationBarTitleDisplayMode(.inline)
        .task(id: phase == .active ? attempt : nil) {
            guard phase == .active else { model.stop(); return }
            await model.watch(camera, pc: device.name) { client }
        }
        .onDisappear { model.stop() }
    }

    private func control(_ label: String, _ icon: String, _ move: HomeMove) -> some View {
        CameraButton(label: label, icon: icon) { [model] pressed in
            guard pressed else { model.motion.stop(); return }
            guard phase == .active, model.playing, let client else { return }
            model.movingError = nil
            let id = camera.id
            model.motion.press(move, send: { try await client.cameraMove(id, $0) },
                               failed: { [weak model] in model?.movingError = $0 })
        }
    }
}

private struct CameraButton: View {
    let label: String
    let icon: String
    let change: (Bool) -> Void
    @GestureState private var pressed = false

    var body: some View {
        Image(systemName: icon)
            .font(.title2)
            .frame(width: 48, height: 48)
            .background(pressed ? Palette.raised : Palette.action, in: Circle())
            .overlay(Circle().strokeBorder(Palette.actionEdge))
            .contentShape(Circle())
            .gesture(DragGesture(minimumDistance: 0).updating($pressed) { _, state, _ in state = true })
            .onChange(of: pressed) { _, down in change(down) }
            .onDisappear { if pressed { change(false) } }
            .accessibilityLabel(label)
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { change(true); change(false) }
    }
}
