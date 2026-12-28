// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import Foundation

/// One converter for both the live link and the meeting WAV. The consumer takes a copy off the audio thread.
final class PhoneInput {
    private let engine = AVAudioEngine()
    private var observer: NSObjectProtocol?
    private var tapped = false
    var receive: ((Data, Float) -> Void)?
    var interrupted: (@MainActor () -> Void)?
    private let outFormat = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: Double(MicLink.rate), channels: 1, interleaved: false)!

    /// Captures from the microphone in use now.
    func start() throws {
        let node = engine.inputNode
        let inFormat = node.outputFormat(forBus: 0)
        guard inFormat.sampleRate > 0, inFormat.channelCount > 0, let conv = AVAudioConverter(from: inFormat, to: outFormat) else {
            throw APIError(message: "This iPhone's microphone isn't available.", kind: .badAnswer)
        }
        node.installTap(onBus: 0, bufferSize: 1024, format: inFormat) { [weak self] buf, _ in self?.capture(buf, conv) }
        tapped = true
        engine.prepare()
        try engine.start()
        observer = NotificationCenter.default.addObserver(forName: .AVAudioEngineConfigurationChange, object: engine, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.interrupted?() }
        }
    }

    func stop() {
        if let observer { NotificationCenter.default.removeObserver(observer) }
        observer = nil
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
            Task { @MainActor [weak self] in self?.interrupted?() }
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
