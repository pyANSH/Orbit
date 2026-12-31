// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

struct APIError: LocalizedError, Equatable {
    enum Kind: Equatable {
        case http(Int)       // the agent answered with this status
        case tailscaleOff    // nothing was sent: Tailscale isn't connected on this iPhone
        case unreachable     // no connection (refused, timed out, no route)
        case dropped         // the connection broke mid-request
        case badAddress
        case badAnswer       // 2xx, but not the JSON expected
    }

    var message: String
    var kind: Kind

    var status: Int? { if case .http(let s) = kind { return s } else { return nil } }
    var errorDescription: String? { message }
}

/// Sends a request and returns the status and body. URLSession in the app; tests replace it (Linux end-to-end
/// tests point it at a local test agent).
protocol HTTPTransport: Sendable {
    func send(_ req: URLRequest) async throws -> (Int, Data)
    /// The same way to the PC, waiting long enough for its user to answer a prompt there (PromptTransport).
    var forPrompt: HTTPTransport { get }
}

extension HTTPTransport {
    var forPrompt: HTTPTransport { self }
}

struct URLSessionTransport: HTTPTransport {
    var forPrompt: HTTPTransport { PromptTransport() }

    static let session: URLSession = {
        let c = URLSessionConfiguration.ephemeral
        // A Tailscale tunnel that has just woken up on mobile data can take a few seconds (PROTOCOL 20.4).
        c.timeoutIntervalForRequest = 8
        c.timeoutIntervalForResource = 20
        #if canImport(Darwin)
        c.waitsForConnectivity = false // fail at once without a network (read-only, and always so, on Linux)
        #endif
        c.httpShouldSetCookies = false
        c.urlCache = nil
        return URLSession(configuration: c, delegate: NoRedirects(), delegateQueue: nil)
    }()

    func send(_ req: URLRequest) async throws -> (Int, Data) {
        let (data, resp) = try await Self.session.data(for: req)
        return ((resp as? HTTPURLResponse)?.statusCode ?? 0, data)
    }
}

/// A transport that finishes a TLS handshake only with the certificate whose pin is `pin` (PROTOCOL 20.1;
/// Orbit/HomeNetwork.swift). AgentClient sends a home network request only through one with the PC's pin.
protocol PinnedHTTPTransport: HTTPTransport {
    var pin: String { get }
}

/// A scene changed after the authentication check, or needs confirmation.
struct SceneChanged: LocalizedError, Equatable {
    var name: String
    var errorDescription: String? { "\(name) changed. Check it on the Devices tab and try again." }
}

/// Refuses every HTTP redirect: an answer from the PC must never send the request, with its token, to another host.
/// The 3xx answer itself then ends the request, and AgentClient treats it as an error.
final class NoRedirects: NSObject, URLSessionTaskDelegate {
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}

/// HTTP client for one Orbit agent (docs/PROTOCOL.md 19.7) over Tailscale, or over the home network when `pin` is set.
struct AgentClient {
    var host: String
    var port: Int
    var token: String?
    /// The token is on this iPhone but can't be read now (before the first unlock after a restart): nothing is sent,
    /// so the PC doesn't answer "not paired" to a request that only lacked it.
    var locked = false
    /// The PC's name, for error messages.
    var name: String?
    var transport: HTTPTransport = URLSessionTransport()
    /// Whether Tailscale is connected on this iPhone, checked before every request (PROTOCOL 19.3).
    var tailscaleUp: @Sendable () -> Bool = { Interfaces.tailscaleUp() }
    /// Home network (PROTOCOL 20.1): `host` is the PC's private address, requests go over HTTPS, and the transport
    /// must be a PinnedHTTPTransport with this pin. nil: Tailscale.
    var pin: String?

    /// The request URL; nil unless host is a tailnet address literal (or, on the home network, a private one).
    func url(_ path: String) -> URL? {
        guard path.hasPrefix("/") else { return nil }
        let h = host.contains(":") && !host.hasPrefix("[") ? "[\(host)]" : host
        if pin != nil {
            guard Lan.isPrivateLiteral(host) else { return nil }
            return URL(string: "https://\(h):\(port)\(path)")
        }
        guard Tailnet.isTailnet(host) else { return nil }
        return URL(string: "http://\(h):\(port)\(path)")
    }

    func ping() async throws -> Ping {
        try await send("GET", "/api/ping")
    }

    func pair(_ req: PairRequest) async throws -> PairResponse {
        try await send("POST", "/api/pair", body: req)
    }

    func devices() async throws -> DevicesResponse {
        try await send("GET", "/api/devices")
    }

    func report(_ rep: Report) async throws {
        var rep = rep
        rep.network = Interfaces.tailnetAddress().map { Network(tailscaleIp: $0) }
        let _: ActionResponse = try await send("POST", "/api/report", body: rep, retry: true)
    }

    /// `POST /api/action` runs on this agent itself; `POST /api/devices/{id}/action` reaches its phones,
    /// accessories and Wake-on-LAN targets. The action id makes a repeated request harmless (docs/V3-API.md 2), so it
    /// is retried once when the connection dropped.
    func action(_ action: String, device: String? = nil, value: Int? = nil, delaySec: Int? = nil,
                until: String? = nil) async throws -> ActionResponse {
        let path = device.map { "/api/devices/\(Self.segment($0))/action" } ?? "/api/action"
        return try await send("POST", path, body: ActionRequest(action: action, value: value, actionId: IDs.hex(12),
                                                                delaySec: delaySec, until: until), retry: true)
    }

    /// A picture (PNG) of this PC's main display (PROTOCOL 31.2, perm screen_view). The PC may ask its user first, and
    /// refuses while it is locked. Not retried: a second request could ask again.
    func screenshot() async throws -> Data {
        try await forPrompt.raw("POST", "/api/screen/shot")
    }

    /// Play / pause, next, previous on this PC's media (PROTOCOL 22.2, perm media).
    func media(_ action: String) async throws {
        let _: ActionResponse = try await send("POST", "/api/media", body: MediaRequest(action: action))
    }

    /// This PC's own scenes: it runs only those for a phone, so another PC's are asked of that PC.
    func scenes() async throws -> [SceneInfo] {
        let r: ScenesResponse = try await send("GET", "/api/scenes?local=1")
        return r.scenes
    }

    /// Runs a scene of this PC's as it is there now. `known`: its steps as this iPhone last saw them. When it shuts
    /// down, restarts or signs out a PC and the person hasn't agreed to that (`confirmed`, for the known steps), it
    /// isn't run. Throws too when a step failed: the PC says how many worked.
    func runScene(_ id: String, known: [SceneStep]? = nil, confirmed: Bool = false) async throws {
        guard let now = try await scenes().first(where: { $0.id == id }) else {
            throw APIError(message: "That scene isn’t on \(name ?? "the PC") any more.", kind: .http(404))
        }
        if let known, known != now.steps { throw SceneChanged(name: now.name) }
        guard !now.isDestructive || (confirmed && known == now.steps) else { throw SceneChanged(name: now.name) }
        let r: ActionResponse = try await forPrompt.send("POST", "/api/scenes/\(Self.segment(id))/run", body: [String: String]())
        if r.ok == false { throw APIError(message: r.message ?? "\(now.name) didn’t work.", kind: .badAnswer) }
    }

    /// Messages for this iPhone waiting on the PC (PROTOCOL 10); taken off the PC's queue by reading them.
    func inbox(screen: Bool = false) async throws -> [Msg] {
        let path = screen ? "/api/inbox?wait=0&screen=1" : "/api/inbox?wait=0"
        let r: InboxResponse = try await send("GET", path, retry: false)
        return r.msgs
    }

    /// Posts a message (PROTOCOL 10). Its id makes a repeat harmless (the agent drops ids it has seen).
    func post(_ m: Msg) async throws {
        let _: ActionResponse = try await send("POST", "/api/msg", body: m, retry: true)
    }

    func agentMessages() async throws -> AgentMsgList {
        try await send("GET", "/api/agent/messages")
    }

    func answer(_ id: String, _ answer: String) async throws -> AgentMsg {
        try await send("POST", "/api/agent/messages/\(Self.segment(id))/answer", body: AnswerRequest(answer: answer))
    }

    func dismiss(_ id: String) async throws -> AgentMsg {
        try await send("POST", "/api/agent/messages/\(Self.segment(id))/dismiss", body: [String: String]())
    }

    /// Marks messages as read for all of the user's devices.
    func markAgentMessagesRead(_ ids: [String]) async throws {
        let _: ActionResponse = try await send("POST", "/api/agent/messages/read", body: ["ids": ids], retry: true)
    }

    /// Deletes one message. An open question is dismissed, not deleted: its agent would wait for nothing.
    func deleteAgentMessage(_ id: String) async throws {
        let _: ActionResponse = try await send("DELETE", "/api/agent/messages/\(Self.segment(id))", retry: true)
    }

    /// Deletes every message of this PC's inbox but the questions still open (PROTOCOL 59). A PC older than 5.2 answers 404/405.
    func clearAgentMessages() async throws {
        struct Cleared: Decodable { var ok: Bool? }
        let _: Cleared = try await send("DELETE", "/api/agent/messages")
    }

    /// Percent-encodes one path segment (device ids look like "acc:bt:F8DF15A1B2C3").
    static func segment(_ s: String) -> String {
        var allowed = CharacterSet.alphanumerics.intersection(CharacterSet(charactersIn: Unicode.Scalar(0)..<Unicode.Scalar(128)))
        allowed.insert(charactersIn: "-._~:")
        return s.addingPercentEncoding(withAllowedCharacters: allowed) ?? ""
    }

    func request(_ method: String, _ path: String, body: Data?) throws -> URLRequest {
        // Turn Orbit off (OrbitOff.swift): the one gate. Every request to a PC is built here, so nothing leaves.
        guard OrbitOff.allows() else { throw APIError(message: OrbitOff.message, kind: .unreachable) }
        guard !locked else { throw APIError(message: "Unlock this iPhone, then try again.", kind: .badAddress) }
        guard let url = url(path) else {
            throw APIError(message: pin == nil ? "That isn't a Tailscale address." : "That isn't a home network address.", kind: .badAddress)
        }
        var req = URLRequest(url: url)
        req.httpMethod = method
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        if let token { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = body
        }
        return req
    }

    func send<Out: Decodable>(_ method: String, _ path: String, retry: Bool? = nil) async throws -> Out {
        try await send(method, path, body: Optional<[String: String]>.none, retry: retry)
    }

    /// retry: send once more after a dropped connection (default: GET only; also callers whose request carries an
    /// id the agent deduplicates).
    func send<In: Encodable, Out: Decodable>(_ method: String, _ path: String, body: In?, retry: Bool? = nil) async throws -> Out {
        try checkRoute()
        let req = try request(method, path, body: try body.map { try JSONEncoder().encode($0) })
        let canRetry = retry ?? (method == "GET")
        var attempt = 0
        while true {
            attempt += 1
            let status: Int, data: Data
            do {
                (status, data) = try await transport.send(req)
            } catch {
                let kind = Self.classify(error)
                if kind == .dropped && canRetry && attempt == 1 { continue }
                let text = pin == nil ? Self.networkText(error, kind: kind, pc: name ?? host)
                    : Self.lanText(error, kind: kind, pc: name ?? host)
                throw APIError(message: text, kind: kind)
            }
            guard (200..<300).contains(status) else {
                let msg = (try? JSONDecoder().decode([String: String].self, from: data))?["error"]
                throw APIError(message: Self.explain(status, msg, pc: name ?? host), kind: .http(status))
            }
            do {
                return try JSONDecoder().decode(Out.self, from: data)
            } catch {
                throw APIError(message: "Orbithread on this iPhone can't read the reply from \(name ?? host). Update Orbithread on both.", kind: .badAnswer)
            }
        }
    }

    /// Checked on every request (JSON, raw, streams, the microphone upload), not only when pairing: the token goes to a
    /// tailnet address over Tailscale, or into a TLS connection that proves the PC's pinned key, or nowhere. A home
    /// network client never needs Tailscale (HOMEFIRST).
    func checkRoute() throws {
        if let pin {
            guard Pin.isValid(pin), let t = transport as? PinnedHTTPTransport, Pin.same(t.pin, pin) else {
                throw APIError(message: "Orbithread can't check the key of \(name ?? host). Pair it again.", kind: .badAddress)
            }
        } else {
            guard tailscaleUp() else { throw APIError(message: Self.tailscaleOffText, kind: .tailscaleOff) }
        }
    }

    /// A request that could go only over Tailscale while it isn't connected here: the PC is "Not at home".
    static let tailscaleOffText = "\(Away.notHome). \(Away.notHomeNote)."

    /// Sorts a transport error: a connection that broke mid-request may be retried; the rest never are.
    static func classify(_ error: Error) -> APIError.Kind {
        guard let u = error as? URLError else { return .unreachable }
        switch u.code {
        case .networkConnectionLost: return .dropped
        default: return .unreachable
        }
    }

    /// Human text for a network failure (never the system's raw text).
    static func networkText(_ error: Error, kind: APIError.Kind, pc: String) -> String {
        let code = (error as? URLError)?.code
        // iOS blocks local-network addresses an app isn't allowed to reach with "Local network prohibited" (in the
        // error's network path, `_NSURLErrorNWPathKey`).
        let ns = error as NSError
        let texts = ["\(error)", ns.description] + ns.userInfo.values.map { "\($0)" }
        if texts.contains(where: { $0.localizedCaseInsensitiveContains("local network prohibited") }) {
            return "iOS blocked the connection to \(pc). Allow Local Network for Orbithread in Settings."
        }
        switch code {
        case .some(.timedOut):
            return "No answer from \(pc) over Tailscale. Check that it's on and connected to Tailscale."
        case .some(.cannotConnectToHost):
            return "\(pc) refused the connection. Check that Orbithread is running on it. On a Mac, also check that the firewall lets Orbithread in."
        case .some(.notConnectedToInternet), .some(.dataNotAllowed):
            return "This iPhone is offline."
        case .some(.networkConnectionLost):
            return "The connection to \(pc) dropped. Try again."
        default:
            return "Can't reach \(pc) over Tailscale."
        }
    }

    /// Human text for a failure on the home network.
    static func lanText(_ error: Error, kind: APIError.Kind, pc: String) -> String {
        let code = (error as? URLError)?.code
        let ns = error as NSError
        let texts = ["\(error)", ns.description] + ns.userInfo.values.map { "\($0)" }
        if texts.contains(where: { $0.localizedCaseInsensitiveContains("local network prohibited") }) {
            return "iOS blocked the connection to \(pc). Allow Local Network for Orbithread in Settings."
        }
        switch code {
        case .some(.cancelled), .some(.secureConnectionFailed), .some(.serverCertificateUntrusted),
             .some(.serverCertificateHasBadDate), .some(.serverCertificateHasUnknownRoot), .some(.serverCertificateNotYetValid):
            return "The device at \(pc)'s home network address didn't show the key it was paired with, so Orbithread sent it nothing."
        case .some(.timedOut), .some(.cannotConnectToHost):
            return "No answer from \(pc) on the home network. Check that it's on and on the same Wi-Fi."
        case .some(.notConnectedToInternet), .some(.dataNotAllowed):
            return "This iPhone is offline."
        case .some(.networkConnectionLost):
            return "The connection to \(pc) dropped. Try again."
        default:
            return "Can't reach \(pc) on the home network."
        }
    }

    static func explain(_ status: Int, _ msg: String?, pc: String) -> String {
        let m = msg?.trimmingCharacters(in: .whitespaces) ?? ""
        switch status {
        case 401 where m.isEmpty || m == "unauthorized":
            return "\(pc) doesn't know this iPhone any more. Pair it again."
        case 403 where m.isEmpty || m == "forbidden":
            return "\(pc) refused this iPhone. Sign in to Tailscale with the same account on both (shared and tagged devices are refused)."
        case 429:
            return m.isEmpty ? "Too many tries. Wait a minute, then try again." : capitalized(m)
        case 300..<400:
            return "\(pc) tried to send this iPhone to another address (\(status)). Orbithread doesn't follow that."
        default:
            return m.isEmpty ? "\(pc) answered with an error (\(status))." : capitalized(m)
        }
    }

    /// The agent's errors are lowercase phrases ("wrong or expired code — make a new one on the PC").
    static func capitalized(_ s: String) -> String {
        guard let f = s.first else { return s }
        let t = String(f).uppercased() + s.dropFirst()
        return t.hasSuffix(".") || t.hasSuffix("?") || t.hasSuffix("!") ? t : t + "."
    }
}
