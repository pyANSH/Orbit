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

    private let microphone = PhoneInput()
    private let queue = DispatchQueue(label: "dev.orbit.mic")
    private var backlog = AudioBacklog()
    private var session: URLSession?
    private var task: URLSessionUploadTask?
    private var input: InputStream?
    private var output: OutputStream?
    private var timer: DispatchSourceTimer?
    private var stopped = false
    private var lastLevel = Date.distantPast
    /// The PC's pinned key when the upload goes over the home network (HOMEFIRST); nil over Tailscale.
    private var pin: String?

    /// Starts the audio session, the capture and the upload. Throws when the microphone can't start.
    @MainActor func start(_ req: URLRequest, pin: String? = nil) throws {
        self.pin = pin
        microphone.receive = { [weak self] in self?.capture($0, $1) }
        microphone.interrupted = { [weak self] in self?.onEnd?(nil) }
        try microphone.start()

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

    /// Ends everything; the PC sees the body end.
    @MainActor func stop() {
        queue.sync {
            guard !stopped else { return }
            stopped = true
            timer?.cancel()
            timer = nil
        }
        microphone.stop()
        output?.close()
        task?.cancel()
        session?.invalidateAndCancel()
    }

    private func capture(_ pcm: Data, _ peak: Float) {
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

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }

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
