// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// A transport that answers from a script and records what was sent.
final class FakeTransport: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var answers: [Result<(Int, String), Error>]
    private(set) var sent: [URLRequest] = []

    init(_ answers: [Result<(Int, String), Error>]) { self.answers = answers }

    func send(_ req: URLRequest) async throws -> (Int, Data) {
        let next: Result<(Int, String), Error> = lock.withLock {
            sent.append(req)
            return answers.isEmpty ? .success((500, "")) : answers.removeFirst()
        }
        let (status, body) = try next.get()
        return (status, Data(body.utf8))
    }

    var count: Int { lock.withLock { sent.count } }
}

final class ClientTests: XCTestCase {
    func client(_ t: FakeTransport, up: Bool = true, token: String? = "tok") -> AgentClient {
        var c = AgentClient(host: "100.101.102.103", port: 17800, token: token, name: "MacBook")
        c.transport = t
        c.tailscaleUp = { up }
        return c
    }

    func testIPhoneAccessReportAndCameraRefusal() async throws {
        let t = FakeTransport([.success((200, #"{"ok":true}"#)), .success((200, #"{"ok":true}"#))])
        let c = client(t)
        var report = PhoneBattery.report(id: "ip", name: "Phone", version: "1", level: nil, charging: nil, now: Date())
        report.ios = IOSStatus(find: true, cameraEnabled: false, camera: .ask, microphone: .allowed,
                               notifications: .denied, push: .unavailable)
        try await c.report(report)
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: XCTUnwrap(t.sent.first?.httpBody)) as? [String: Any])
        let status = try XCTUnwrap(body["ios"] as? [String: Any])
        XCTAssertEqual(status["camera"] as? String, "ask")
        XCTAssertEqual(status["cameraEnabled"] as? Bool, false)
        XCTAssertEqual(status["push"] as? String, "unavailable")
        XCTAssertNil(status["foreground"])
        try await c.stopCamera(reason: "permission")
        XCTAssertEqual(t.sent.last?.url?.query, "reason=permission")
    }

    func testURLs() {
        XCTAssertEqual(AgentClient(host: "100.64.0.1", port: 17800).url("/api/ping")?.absoluteString, "http://100.64.0.1:17800/api/ping")
        XCTAssertEqual(AgentClient(host: "fd7a:115c:a1e0::1", port: 17800).url("/api/ping")?.absoluteString, "http://[fd7a:115c:a1e0::1]:17800/api/ping")
        XCTAssertNil(AgentClient(host: "192.168.1.2", port: 17800).url("/api/ping"))
        XCTAssertNil(AgentClient(host: "100.64.0.1", port: 17800).url("api/ping"))
        XCTAssertEqual(AgentClient.segment("acc:bt:F8DF15A1B2C3"), "acc:bt:F8DF15A1B2C3")
        XCTAssertEqual(AgentClient.segment("a/b c"), "a%2Fb%20c")
    }

    func testRequestCarriesTokenAndJSON() async throws {
        let t = FakeTransport([.success((200, #"{"ok":true,"action":"lock","message":"Locked"}"#))])
        let r = try await client(t).action("lock")
        XCTAssertEqual(r.message, "Locked")
        let req = try XCTUnwrap(t.sent.first)
        XCTAssertEqual(req.httpMethod, "POST")
        XCTAssertEqual(req.url?.absoluteString, "http://100.101.102.103:17800/api/action")
        XCTAssertEqual(req.value(forHTTPHeaderField: "Authorization"), "Bearer tok")
        XCTAssertEqual(req.value(forHTTPHeaderField: "Content-Type"), "application/json")
        let body = try JSONDecoder().decode(ActionRequest.self, from: try XCTUnwrap(req.httpBody))
        XCTAssertEqual(body.action, "lock")
        XCTAssertNil(body.value)
        XCTAssertEqual(body.actionId.count, 24)
    }

    func testClearingTheAgentInbox() async throws {
        let t = FakeTransport([.success((200, #"{"ok":true,"deleted":3}"#))])
        try await client(t).clearAgentMessages()
        XCTAssertEqual(t.sent.first?.httpMethod, "DELETE")
        XCTAssertEqual(t.sent.first?.url?.path, "/api/agent/messages")
    }

    func testActionLaterAndUntil() async throws {
        let t = FakeTransport([.success((200, #"{"ok":true}"#)), .success((200, #"{"ok":true}"#)), .success((200, #"{"ok":true}"#))])
        _ = try await client(t).action("shutdown", delaySec: 1800)
        _ = try await client(t).action("coding_on", until: "09:00")
        _ = try await client(t).action("lock")
        let sent = try t.sent.map { try XCTUnwrap(JSONSerialization.jsonObject(with: try XCTUnwrap($0.httpBody)) as? [String: Any]) }
        XCTAssertEqual(sent[0]["delaySec"] as? Int, 1800)
        XCTAssertEqual(sent[1]["until"] as? String, "09:00")
        XCTAssertNil(sent[2]["delaySec"])
        XCTAssertNil(sent[2]["until"])
    }

    func testScreenshotIsAskedForOnce() async throws {
        let t = FakeTransport([.failure(URLError(.networkConnectionLost)), .success((200, "png"))])
        do {
            _ = try await client(t).screenshot()
            XCTFail("a dropped connection must not ask the PC again")
        } catch {}
        XCTAssertEqual(t.count, 1)
        XCTAssertEqual(t.sent.first?.httpMethod, "POST")
        XCTAssertEqual(t.sent.first?.url?.path, "/api/screen/shot")
    }

    func testDeviceActionPathAndValue() async throws {
        let t = FakeTransport([.success((200, #"{"ok":true}"#))])
        _ = try await client(t).action("volume_set", device: "acc:bt:AA", value: 40)
        XCTAssertEqual(t.sent.first?.url?.path, "/api/devices/acc:bt:AA/action")
        let body = try JSONDecoder().decode(ActionRequest.self, from: try XCTUnwrap(t.sent.first?.httpBody))
        XCTAssertEqual(body.value, 40)
    }

    /// Without Tailscale on the iPhone nothing is sent at all (the token must not go over Wi-Fi or mobile data).
    func testNothingSentWithoutTailscale() async {
        let t = FakeTransport([])
        do {
            _ = try await client(t, up: false).devices()
            XCTFail("expected an error")
        } catch let e as APIError {
            XCTAssertEqual(e.kind, .tailscaleOff)
            XCTAssertEqual(t.count, 0)
        } catch { XCTFail("\(error)") }
    }

    func testErrorTexts() async {
        for (status, body, want) in [
            (401, #"{"error":"unauthorized"}"#, "MacBook doesn’t know this iPhone any more. Pair it again."),
            (403, #"{"error":"forbidden"}"#, "MacBook refused this iPhone. Sign in to Tailscale with the same account on both (shared and tagged devices are refused)."),
            (401, #"{"error":"wrong or expired code — make a new one on the PC"}"#, "Wrong or expired code — make a new one on the PC."),
            (403, #"{"error":"permission denied: media"}"#, "Permission denied: media."),
            (500, "", "MacBook answered with an error (500)."),
            (302, "", "MacBook tried to send this iPhone to another address (302). Orbithread doesn’t follow that."),
        ] {
            let t = FakeTransport([.success((status, body))])
            do {
                let _: DevicesResponse = try await client(t).send("GET", "/api/devices")
                XCTFail("expected an error")
            } catch let e as APIError {
                XCTAssertEqual(e.kind, .http(status))
                XCTAssertEqual(e.message.replacingOccurrences(of: "'", with: "’"), want)
            } catch { XCTFail("\(error)") }
        }
    }

    /// A connection that dropped mid-request is tried once more when repeating it is harmless (an action with its
    /// actionId, a GET), never for an answer to an agent's question.
    func testRetryOnlyWhenHarmless() async throws {
        let lost = URLError(.networkConnectionLost)
        var t = FakeTransport([.failure(lost), .success((200, #"{"ok":true}"#))])
        _ = try await client(t).action("lock")
        XCTAssertEqual(t.count, 2)
        XCTAssertEqual(t.sent[0].httpBody, t.sent[1].httpBody, "the retry repeats the same actionId")

        t = FakeTransport([.failure(lost), .success((200, #"{"id":"q1","state":"answered"}"#))])
        do {
            _ = try await client(t).answer("q1", "Yes")
            XCTFail("expected an error")
        } catch let e as APIError {
            XCTAssertEqual(e.kind, .dropped)
            XCTAssertEqual(t.count, 1)
        }

        t = FakeTransport([.failure(URLError(.timedOut))])
        do {
            _ = try await client(t).devices()
            XCTFail("expected an error")
        } catch let e as APIError {
            XCTAssertEqual(e.kind, .unreachable)
            XCTAssertEqual(t.count, 1, "a timeout isn't retried")
            XCTAssertTrue(e.message.contains("No answer from MacBook"))
        }
    }

    /// The app's session never follows a redirect: the request (and its token) stays with the PC.
    func testRedirectRefused() throws {
        let session = URLSessionTransport.session
        XCTAssertTrue(session.delegate is NoRedirects)
        let url = try XCTUnwrap(URL(string: "http://100.101.102.103:17800/api/devices"))
        let elsewhere = try XCTUnwrap(URL(string: "http://203.0.113.9/api/devices"))
        let resp = try XCTUnwrap(HTTPURLResponse(url: url, statusCode: 302, httpVersion: "HTTP/1.1",
                                                 headerFields: ["Location": elsewhere.absoluteString]))
        var next: URLRequest? = URLRequest(url: elsewhere)
        NoRedirects().urlSession(session, task: session.dataTask(with: url), willPerformHTTPRedirection: resp,
                                 newRequest: URLRequest(url: elsewhere)) { next = $0 }
        XCTAssertNil(next)
    }

    func testBadAnswer() async {
        let t = FakeTransport([.success((200, "<html>"))])
        do {
            _ = try await client(t).devices()
            XCTFail("expected an error")
        } catch let e as APIError {
            XCTAssertEqual(e.kind, .badAnswer)
        } catch { XCTFail("\(error)") }
    }

    func testLocalNetworkProhibitedText() {
        let e = NSError(domain: NSURLErrorDomain, code: -1009, userInfo: ["_NSURLErrorNWPathKey": "unsatisfied (Local network prohibited)"])
        XCTAssertTrue(AgentClient.networkText(e, kind: .unreachable, pc: "Mac").contains("Local Network"))
    }

    func testHealth() {
        var h = AgentHealth()
        let now = Date(timeIntervalSince1970: 1000)
        XCTAssertTrue(h.shouldAsk("a", now: now))
        h.record("a", APIError(message: "", kind: .http(401)), now: now)
        XCTAssertFalse(h.shouldAsk("a", now: now.addingTimeInterval(3600)))
        h.record("b", APIError(message: "", kind: .http(429)), now: now)
        XCTAssertFalse(h.shouldAsk("b", now: now.addingTimeInterval(30)))
        XCTAssertTrue(h.shouldAsk("b", now: now.addingTimeInterval(61)))
        h.record("c", APIError(message: "", kind: .unreachable), now: now)
        XCTAssertTrue(h.shouldAsk("c", now: now))
        h.paired("a")
        XCTAssertTrue(h.shouldAsk("a", now: now))
        h.record("b", APIError(message: "", kind: .http(429)), now: now)
        h.clearBackoff()
        XCTAssertTrue(h.shouldAsk("b", now: now))
    }
}
