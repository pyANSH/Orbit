// SPDX-License-Identifier: GPL-3.0-or-later
import CryptoKit
import Foundation
import Security

// How a request reaches a paired PC, for the app, its widgets, App Intents and the share extension alike: over the
// home network with the PC's pinned key (docs/PROTOCOL.md 20.1), or over Tailscale.

enum PCRoute {
    /// Clients for the PC's home network addresses, the one it last answered on first: none when its key isn't known
    /// or this iPhone isn't on a network with one of them.
    static func homes(_ a: PairedAgent, token: String?, links: LanLinks?, nets: [Lan.Net] = Lan.currentNets()) -> [AgentClient] {
        guard let l = links, l.usable, let pin = l.pin, let port = l.port else { return [] }
        return Lan.reachable(l.inOrder, nets).map { home(ip: $0, port: port, pin: pin, token: token, name: a.name) }
    }

    static func home(ip: String, port: Int, pin: String, token: String?, name: String) -> AgentClient {
        var c = AgentClient(host: ip, port: port, token: token, name: name)
        c.pin = pin
        c.transport = PinnedTransport(pin: pin)
        return c
    }

    /// The ways to this PC that can be tried now, the home network first. `links` nil: Home network is off.
    static func ways(_ a: PairedAgent, token: String?, links: LanLinks?) -> [AgentClient] {
        var out = homes(a, token: token, links: links)
        if Tailnet.isTailnet(a.host), Interfaces.tailscaleUp() {
            out.append(AgentClient(host: a.host, port: a.port, token: token, name: a.name))
        }
        return out
    }

    /// The first way the PC answers on. With more than one it is asked who it is first (harmless), so an action or
    /// an answer is sent once, never tried twice over two ways.
    static func reach(_ ways: [AgentClient]) async -> AgentClient? {
        guard ways.count > 1 else { return ways.first }
        for c in ways {
            let up = await withTaskGroup(of: Bool.self) { g -> Bool in
                g.addTask { (try? await c.ping()) != nil }
                g.addTask {
                    try? await Task.sleep(nanoseconds: 3_000_000_000)
                    return false
                }
                let first = await g.next() ?? false
                g.cancelAll()
                return first
            }
            if up { return c }
        }
        return ways.last
    }
}

/// HTTPS to one PC's home network address: TLS 1.3 only, and the handshake finishes only when the PC's certificate
/// has the pin stored at pairing (no CA, no host name, PROTOCOL 20.1). The bearer token is inside the request, which
/// URLSession writes only after the handshake, so it never reaches a device without that key.
struct PinnedTransport: PinnedHTTPTransport {
    let pin: String
    /// Waits as long as PromptTransport does.
    var prompt = false

    var forPrompt: HTTPTransport { PinnedTransport(pin: pin, prompt: true) }

    func send(_ req: URLRequest) async throws -> (Int, Data) {
        let (data, resp) = try await PinnedSessions.shared.session(for: pin, prompt: prompt).data(for: req)
        return ((resp as? HTTPURLResponse)?.statusCode ?? 0, data)
    }
}

/// One URLSession per pin (each PC has its own key), and one more for its prompts, kept for the app's life.
final class PinnedSessions: @unchecked Sendable {
    static let shared = PinnedSessions()
    private let lock = NSLock()
    private var sessions: [String: URLSession] = [:]

    func session(for pin: String, prompt: Bool = false) -> URLSession {
        let key = prompt ? pin + "|prompt" : pin
        lock.lock()
        defer { lock.unlock() }
        if let s = sessions[key] { return s }
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = prompt ? 50 : 8
        c.timeoutIntervalForResource = prompt ? 60 : 20
        c.waitsForConnectivity = false
        c.httpShouldSetCookies = false
        c.urlCache = nil
        c.tlsMinimumSupportedProtocolVersion = .TLSv13
        let s = URLSession(configuration: c, delegate: PinCheck(pin: pin), delegateQueue: nil)
        sessions[key] = s
        return s
    }
}

/// Accepts exactly the server certificate whose pin is `pin`, and refuses every redirect (like NoRedirects).
final class PinCheck: NSObject, URLSessionTaskDelegate {
    let pin: String

    init(pin: String) { self.pin = pin }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        Self.answer(challenge, pin: pin, completionHandler: completionHandler)
    }

    /// The pinned-key answer to a TLS challenge, for every session that may carry a home network request (the
    /// stream reader and the microphone upload too). `pin` nil: a Tailscale request, the system's own handling.
    static func answer(_ challenge: URLAuthenticationChallenge, pin: String?,
                       completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        guard let pin else {
            completionHandler(.performDefaultHandling, nil)
            return
        }
        let space = challenge.protectionSpace
        switch space.authenticationMethod {
        case NSURLAuthenticationMethodServerTrust:
            guard let trust = space.serverTrust, let got = Self.leafPin(trust), Pin.same(got, pin) else {
                completionHandler(.cancelAuthenticationChallenge, nil)
                return
            }
            completionHandler(.useCredential, URLCredential(trust: trust))
        case NSURLAuthenticationMethodClientCertificate:
            // The PC asks for a client certificate but never requires one from a phone (only PCs send theirs).
            // Default handling goes on without a certificate.
            completionHandler(.performDefaultHandling, nil)
        default:
            completionHandler(.cancelAuthenticationChallenge, nil)
        }
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }

    /// The pin of the certificate the server showed first (its own).
    static func leafPin(_ trust: SecTrust) -> String? {
        guard let chain = SecTrustCopyCertificateChain(trust) as? [SecCertificate], let leaf = chain.first else { return nil }
        let der = SecCertificateCopyData(leaf) as Data
        return Pin.encode(Data(SHA256.hash(data: der)))
    }
}
