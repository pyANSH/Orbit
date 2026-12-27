// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import Foundation

/// The iPhone's microphone as 16 kHz mono PCM16, streamed in one chunked POST to the PC (docs/PROTOCOL.md 29.2).
/// Capture runs on the audio thread, the upload's body comes from a bound stream pair written on `queue`; when the
/// network can't keep up the oldest audio goes (at most 0.5 s waits), so the PC always hears the present.
final class MicStreamer: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    /// Called once, on the main actor, when the stream ends by itself (nil: the PC ended it normally).
    var onEnd: (@MainActor (Error?) -> Void)?
    /// The input level 0…1, on the main actor, about 10 times a second.
    var onLevel: (@MainActor (Float) -> Void)?

    private let engine = AVAudioEngine()
    private let queue = DispatchQueue(label: "dev.orbit.mic")
    private var backlog = AudioBacklog()
    private let outFormat = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: Double(MicLink.rate), channels: 1, interleaved: false)!
    private var session: URLSession?
    private var task: URLSessionUploadTask?
    private var input: InputStream?
    private var output: OutputStream?
    private var timer: DispatchSourceTimer?
    private var stopped = false
    private var routeObserver: NSObjectProtocol?
    private var lastLevel = Date.distantPast
    /// The PC's pinned key when the upload goes over the home network (HOMEFIRST); nil over Tailscale.
    private var pin: String?

    /// Starts the audio session, the capture and the upload. Throws when the microphone can't start.
    func start(_ req: URLRequest, pin: String? = nil) throws {
        self.pin = pin
        let s = AVAudioSession.sharedInstance()
        // voiceChat: the system's echo cancelling and level control, as in a call.
        try s.setCategory(.playAndRecord, mode: .voiceChat, options: [.allowBluetooth, .defaultToSpeaker])
        try s.setActive(true)

        try listen()
        // Headphones plugged in or taken off: the engine has stopped, and the new microphone may have another format.
        routeObserver = NotificationCenter.default.addObserver(forName: .AVAudioEngineConfigurationChange, object: engine, queue: .main) { [weak self] _ in
            guard let self, !self.queue.sync(execute: { self.stopped }) else { return }
            do { try self.listen() } catch { Task { @MainActor in self.onEnd?(error) } }
        }

        var i: InputStream?
        var o: OutputStream?
        Stream.getBoundStreams(withBufferSize: 16384, inputStream: &i, outputStream: &o)
        input = i
        output = o
        o?.open()
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 30
        if pin != nil { cfg.tlsMinimumSupportedProtocolVersion = .TLSv13 }
        let sess = URLSession(configuration: cfg, delegate: self, delegateQueue: nil)
        session = sess
        var r = req
        r.timeoutInterval = 30
        let t = sess.uploadTask(withStreamedRequest: r)
        task = t
        t.resume()

        let tm = DispatchSource.makeTimerSource(queue: queue)
        tm.schedule(deadline: .now() + .milliseconds(20), repeating: .milliseconds(20))
        tm.setEventHandler { [weak self] in self?.pump() }
        timer = tm
        tm.resume()
    }

    /// Captures from the microphone in use now.
    private func listen() throws {
        let node = engine.inputNode
        node.removeTap(onBus: 0)
        let inFormat = node.outputFormat(forBus: 0)
        guard inFormat.sampleRate > 0, inFormat.channelCount > 0, let conv = AVAudioConverter(from: inFormat, to: outFormat) else {
            throw APIError(message: "This iPhone's microphone isn't available.", kind: .badAnswer)
        }
        node.installTap(onBus: 0, bufferSize: 1024, format: inFormat) { [weak self] buf, _ in self?.capture(buf, conv) }
        engine.prepare()
        try engine.start()
    }

    /// Ends everything; the PC sees the body end.
    func stop() {
        if let o = routeObserver { NotificationCenter.default.removeObserver(o) }
        routeObserver = nil
        queue.sync {
            guard !stopped else { return }
            stopped = true
            timer?.cancel()
            timer = nil
        }
        engine.inputNode.removeTap(onBus: 0)
        engine.stop()
        output?.close()
        task?.cancel()
        session?.invalidateAndCancel()
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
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
        guard err == nil, let ch = out.floatChannelData, out.frameLength > 0 else { return }
        let samples = UnsafeBufferPointer(start: ch[0], count: Int(out.frameLength))
        let pcm = MicLink.pcm16(samples)
        var peak: Float = 0
        for v in samples { peak = max(peak, abs(v)) }
        queue.async { [weak self] in
            guard let self, !self.stopped else { return }
            self.backlog.append(pcm)
            if Date().timeIntervalSince(self.lastLevel) > 0.1 {
                self.lastLevel = Date()
                let level = min(peak * 2, 1)
                Task { @MainActor in self.onLevel?(level) }
            }
        }
    }

    /// Writes what the stream takes now; the rest waits for the next tick.
    private func pump() {
        guard !stopped, let o = output, o.streamStatus == .open, !backlog.isEmpty, o.hasSpaceAvailable else { return }
        let chunk = backlog.take(4096)
        let n = chunk.withUnsafeBytes { raw -> Int in
            guard let p = raw.baseAddress?.assumingMemoryBound(to: UInt8.self) else { return 0 }
            return o.write(p, maxLength: chunk.count)
        }
        if n < 0 {
            return // the upload ended: didCompleteWithError says why
        }
        if n < chunk.count { backlog.putBack(Data(chunk.dropFirst(n))) }
    }

    // MARK: URLSessionTaskDelegate

    /// Over the home network the handshake finishes only with the PC's pinned key, like every other request.
    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        PinCheck.answer(challenge, pin: pin, completionHandler: completionHandler)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, needNewBodyStream completionHandler: @escaping (InputStream?) -> Void) {
        completionHandler(input)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        guard !queue.sync(execute: { stopped }) else { return } // our own Stop
        let status = (task.response as? HTTPURLResponse)?.statusCode ?? 200
        let e: Error? = error ?? ((200..<300).contains(status) ? nil : APIError(message: "The PC ended the stream (\(status)).", kind: .http(status)))
        Task { @MainActor in self.onEnd?(e) }
    }
}
