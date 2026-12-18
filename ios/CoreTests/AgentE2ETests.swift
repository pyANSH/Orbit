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

/// Talks to a real Go agent. Runs only when ORBIT_E2E_FILE names a file holding "<addr> <pairing code>", written by
/// a test agent that serves the real handler on <addr> and makes every request look like it came from a tailnet
/// address (the agent's own Go test env); skipped otherwise. The client still builds every URL for the tailnet host
/// in the pairing link; this transport only carries it to <addr>.
final class AgentE2ETests: XCTestCase {
    struct Redirect: HTTPTransport {
        var addr: String
        func send(_ req: URLRequest) async throws -> (Int, Data) {
            var r = req
            var c = URLComponents(url: req.url!, resolvingAgainstBaseURL: false)!
            let parts = addr.split(separator: ":")
            c.host = String(parts[0])
            c.port = Int(parts[1])
            r.url = c.url
            return try await URLSessionTransport().send(r)
        }
    }

    func testPairAndUseAgent() async throws {
        guard let file = ProcessInfo.processInfo.environment["ORBIT_E2E_FILE"],
              let line = try? String(contentsOfFile: file, encoding: .utf8) else { throw XCTSkip("no test agent") }
        let f = line.split(separator: " ").map(String.init)
        let addr = f[0], code = f[1]
        let t = Redirect(addr: addr)
        // The QR the agent's PairURI would draw for it.
        let link = try XCTUnwrap(PairLink(url: URL(string: "orbit://pair?v=3&id=self1&name=Desk&host=100.64.1.1&port=17800&code=\(code)&bt=AA%3ABB%3ACC%3ADD%3AEE%3A00")!))
        var c = AgentClient(host: link.host, port: link.port, token: nil, name: link.name)
        c.transport = t
        c.tailscaleUp = { true }

        let ping = try await c.ping()
        XCTAssertEqual(ping.app, "orbit")
        XCTAssertEqual(ping.id, "self1")

        // A wrong code first: the agent's own words come through.
        do {
            _ = try await c.pair(PairRequest(code: "AAAAAAAA", id: "ios-0123456789abcdef", name: "Test iPhone", kind: "phone", os: "ios"))
            XCTFail("a wrong code paired")
        } catch let e as APIError {
            XCTAssertEqual(e.status, 401)
            XCTAssertTrue(e.message.hasPrefix("Wrong or expired code"), e.message)
        }
        let res = try await c.pair(PairRequest(code: code, id: "ios-0123456789abcdef", name: "Test iPhone", kind: "phone", os: "ios"))
        XCTAssertEqual(res.agentId, "self1")
        c.token = res.token

        try await c.report(Report(id: "ios-0123456789abcdef", name: "Test iPhone", kind: "phone", os: "ios", version: "5.0.0",
                                  battery: Battery(level: 80, charging: false, plugged: false), time: IDs.iso(Date())))
        let devs = try await c.devices()
        XCTAssertEqual(devs.`self`, "self1")
        let me = try XCTUnwrap(devs.devices.first { $0.id == "ios-0123456789abcdef" }, "the reported iPhone is listed")
        XCTAssertEqual(me.battery?.level, 80)
        let pc = try XCTUnwrap(devs.devices.first { $0.id == "self1" })
        XCTAssertTrue(Actions.buttons(for: pc).contains("lock"))

        let r = try await c.action("lock")
        XCTAssertEqual(r.ok, true)

        let scenes = try await c.scenes()
        XCTAssertEqual(scenes.map(\.name), ["Goodnight"])
        try await c.runScene("s:1")

        // Clipboard to every device, and a link.
        try await c.post(InboxState.outgoingText("hello from the iPhone", to: "*", from: "ios-0123456789abcdef", now: Date()))
        try await c.post(InboxState.outgoingText("https://example.com/", to: "self1", from: "ios-0123456789abcdef", now: Date()))

        // A clip the PC queued for this iPhone.
        var push = URLRequest(url: URL(string: "http://\(addr)/test/push?to=ios-0123456789abcdef")!)
        push.httpMethod = "POST"
        push.httpBody = Data(#"{"id":"abcdefabcdefabcd","type":"clipboard","from":"self1","fromName":"Desk","to":"ios-0123456789abcdef","body":{"text":"from the PC"}}"#.utf8)
        _ = try await URLSession.shared.data(for: push)
        var inbox = InboxState()
        inbox.apply(try await c.inbox(), now: Date())
        XCTAssertEqual(inbox.received.first?.text, "from the PC")
        XCTAssertEqual(inbox.received.first?.from, "Desk")
        let again = try await c.inbox()
        XCTAssertTrue(again.isEmpty, "read messages leave the queue")

        // An AI agent's question, answered from the iPhone.
        let list = try await c.agentMessages()
        let q = try XCTUnwrap(list.messages.first { $0.isOpen })
        do {
            _ = try await c.answer(q.id, "Maybe")
            XCTFail("an answer outside the options was taken")
        } catch let e as APIError {
            XCTAssertEqual(e.status, 409)
        }
        let answered = try await c.answer(q.id, "Yes")
        XCTAssertEqual(answered.state, "answered")
        XCTAssertEqual(answered.answeredBy, "Test iPhone")

        // Removed on the PC: 401, which the app turns into "pair again" and stops asking.
        var un = URLRequest(url: URL(string: "http://\(addr)/test/unpair?id=ios-0123456789abcdef")!)
        un.httpMethod = "POST"
        _ = try await URLSession.shared.data(for: un)
        do {
            _ = try await c.devices()
            XCTFail("a removed iPhone still got the devices")
        } catch let e as APIError {
            XCTAssertEqual(e.status, 401)
            var h = AgentHealth()
            h.record("self1", e, now: Date())
            XCTAssertFalse(h.shouldAsk("self1", now: Date()))
            XCTAssertTrue(e.message.contains("Pair it again"), e.message)
        }
    }
}
