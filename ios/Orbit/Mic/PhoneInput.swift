// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import Foundation

/// One converter for both the live link and the meeting WAV. The consumer takes a copy off the audio thread.
// The main actor owns engine changes. The tap only reads the format and callbacks set before start.
final class PhoneInput: @unchecked Sendable {
    private let engine = AVAudioEngine()
    private var observers: [NSObjectProtocol] = []
    private var reconnect: Task<Void, Never>?
    private var inputFormat: AVAudioFormat?
    private var tapped = false
    var receive: ((Data, Float) -> Void)?
    var interrupted: (@MainActor () -> Void)?
    private let outFormat = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: Double(MicLink.rate), channels: 1, interleaved: false)!

    /// Captures from the microphone in use now.
    @MainActor func start() throws {
        try connect()
        let center = NotificationCenter.default
        observers.append(center.addObserver(forName: .AVAudioEngineConfigurationChange, object: engine, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.refresh() }
        })
        observers.append(center.addObserver(forName: AVAudioSession.routeChangeNotification, object: nil, queue: .main) { [weak self] note in
            guard let raw = note.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt,
                  let reason = AVAudioSession.RouteChangeReason(rawValue: raw),
                  reason == .oldDeviceUnavailable || reason == .newDeviceAvailable else { return }
            MainActor.assumeIsolated { self?.refresh() }
        })
    }

    /// Bluetooth can issue several notifications while it negotiates a sample rate. A call may
    /// interrupt the session in the same turn. Stop cancels this work before it can reopen the mic.
    @MainActor private func refresh(force: Bool = false) {
        reconnect?.cancel()
        reconnect = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(150))
            guard !Task.isCancelled, let self, !observers.isEmpty, !OrbitOff.isOff else { return }
            if !force, engine.isRunning, engine.inputNode.outputFormat(forBus: 0) == inputFormat { return }
            disconnect()
            do { try connect() } catch { interrupted?() }
        }
    }

    @MainActor private func connect() throws {
        let node = engine.inputNode
        let inFormat = node.outputFormat(forBus: 0)
        guard inFormat.sampleRate > 0, inFormat.channelCount > 0, let conv = AVAudioConverter(from: inFormat, to: outFormat) else {
            throw APIError(message: "This iPhone's microphone isn't available.", kind: .badAnswer)
        }
        inputFormat = inFormat
        node.installTap(onBus: 0, bufferSize: 1024, format: inFormat) { @Sendable [weak self] buf, _ in self?.capture(buf, conv) }
        tapped = true
        engine.prepare()
        try engine.start()
    }

    @MainActor func stop() {
        reconnect?.cancel()
        observers.forEach { NotificationCenter.default.removeObserver($0) }
        observers.removeAll()
        disconnect()
    }

    @MainActor private func disconnect() {
        if tapped { engine.inputNode.removeTap(onBus: 0); tapped = false }
        engine.stop()
    }

    private func capture(_ buf: AVAudioPCMBuffer, _ converter: AVAudioConverter) {
        let cap = AVAudioFrameCount(Double(buf.frameLength) * outFormat.sampleRate / buf.format.sampleRate) + 32
        guard let out = AVAudioPCMBuffer(pcmFormat: outFormat, frameCapacity: cap) else { return }
        var given = false
        var err: NSError?
        _ = converter.convert(to: out, error: &err) { _, status in
            if given {
                status.pointee = .noDataNow
                return nil
            }
            given = true
            status.pointee = .haveData
            return buf
        }
        if err != nil {
            Task { @MainActor [weak self] in self?.refresh(force: true) }
            return
        }
        guard let ch = out.floatChannelData, out.frameLength > 0 else { return }
        let samples = UnsafeBufferPointer(start: ch[0], count: Int(out.frameLength))
        let pcm = MicLink.pcm16(samples)
        var peak: Float = 0
        for v in samples { peak = max(peak, abs(v)) }
        receive?(pcm, peak)
    }
}
