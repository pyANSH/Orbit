// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Reads one long HTTP response (a screen stream) chunk by chunk, on its own serial queue, until it ends or is
/// cancelled. A status other than 200 ends it at once with that status. Redirects are refused, like every request
/// to a PC.
final class StreamReader: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    enum End {
        case status(Int)
        case failed(Error)
        case ended
    }

    private let lock = NSLock()
    private var session: URLSession?
    private var status = 0
    private var cancelled = false
    private let onResponse: ((HTTPURLResponse) -> Void)?
    private let onData: (Data) -> Bool
    private let onEnd: (End) -> Void
    /// The PC's pinned key when the stream goes over the home network (HOMEFIRST); nil over Tailscale.
    private let pin: String?

    /// idle: seconds without a byte before the stream counts as lost (the video stream sends a keep-alive every
    /// 2 s; an MJPEG stream sends nothing while the screen stands still).
    /// onData returns false when the bytes aren't a stream it can read: reading stops there (onEnd isn't called).
    init(request: URLRequest, pin: String? = nil, idle: TimeInterval,
         onResponse: ((HTTPURLResponse) -> Void)? = nil, onData: @escaping (Data) -> Bool, onEnd: @escaping (End) -> Void) {
        self.onResponse = onResponse
        self.onData = onData
        self.onEnd = onEnd
        self.pin = pin
        super.init()
        let c = URLSessionConfiguration.ephemeral
        if pin != nil { c.tlsMinimumSupportedProtocolVersion = .TLSv13 }
        c.timeoutIntervalForRequest = idle
        c.timeoutIntervalForResource = 24 * 3600
        c.waitsForConnectivity = false
        c.httpShouldSetCookies = false
        c.urlCache = nil
        let q = OperationQueue()
        q.maxConcurrentOperationCount = 1
        q.qualityOfService = .userInteractive
        let s = URLSession(configuration: c, delegate: self, delegateQueue: q)
        session = s
        s.dataTask(with: request).resume()
    }

    /// Over the home network the handshake finishes only with the PC's pinned key, like every other request.
    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        PinCheck.answer(challenge, pin: pin, completionHandler: completionHandler)
    }

    /// Stops reading; onEnd is not called after this.
    func cancel() {
        lock.lock()
        cancelled = true
        let s = session
        session = nil
        lock.unlock()
        s?.invalidateAndCancel()
    }

    private var isCancelled: Bool {
        lock.lock(); defer { lock.unlock() }
        return cancelled
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse,
                    completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
        status = (response as? HTTPURLResponse)?.statusCode ?? 0
        if status == 200, let http = response as? HTTPURLResponse, !isCancelled { onResponse?(http) }
        // URLSession takes a multipart/x-mixed-replace body apart by itself: a response like this one for each part, then
        // only the part's bytes. The parser reads the stream as the PC sends it, so the part gets its header back.
        if status == 200, response.mimeType?.hasPrefix("image/") == true, !isCancelled,
           !onData(Data("--frame\r\nContent-Length: \(response.expectedContentLength)\r\n\r\n".utf8)) {
            completionHandler(.cancel)
            cancel()
            return
        }
        completionHandler(status == 200 ? .allow : .cancel)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        if !isCancelled && !onData(data) { cancel() }
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        session.finishTasksAndInvalidate() // the session holds this delegate until it is invalidated
        guard !isCancelled else { return }
        if status != 0 && status != 200 {
            onEnd(.status(status))
        } else if let error {
            onEnd(.failed(error))
        } else {
            onEnd(.ended)
        }
    }
}
