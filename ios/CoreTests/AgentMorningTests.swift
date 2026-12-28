// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class AgentMorningTests: XCTestCase {
    private let message = #"{"id":"one","from":"pc","to":"phone","type":"agent_morning","body":{"pc":"pc","title":"Overnight","until":"2026-02-10T19:00:00Z","total":4,"lines":[{},{"kind":"waiting","title":"  Review  changes ","id":"m"}]}}"#
    private let now = Date(timeIntervalSince1970: 1770724800)

    func testAuthenticCardOnlyOnceAcrossRestarts() throws {
        var book = MorningBook()
        let msg = try JSONDecoder().decode(Msg.self, from: Data(message.utf8))
        book.receive([msg], from: "other", now: now)
        XCTAssertTrue(book.cards.isEmpty)
        book.receive([msg], from: "pc", now: now)
        XCTAssertEqual(book.cards["pc"]?.lines.first?.label, "Waits for you: Review changes")
        XCTAssertEqual(book.cards["pc"]?.more, 3)
        book.remove("pc", id: "one")
        var saved = try JSONDecoder().decode(MorningBook.self, from: JSONEncoder().encode(book))
        saved.receive([msg], from: "pc", now: now)
        XCTAssertTrue(saved.cards.isEmpty)
    }

    func testExpiryWithdrawalAndUnpair() throws {
        let msg = try JSONDecoder().decode(Msg.self, from: Data(message.utf8))
        let end = Msg(id: "end", type: "agent_morning_end", from: "pc", to: "phone", body: MsgBody(pc: "pc"))
        var book = MorningBook()
        book.receive([msg], from: "pc", now: now)
        var copy = book
        book.receive([end], from: "pc", now: now)
        XCTAssertNil(book.cards["pc"])
        book = copy
        book.prune(paired: [], now: now)
        XCTAssertNil(book.cards["pc"])
        copy.prune(paired: ["pc"], now: now.addingTimeInterval(86400))
        XCTAssertNil(copy.cards["pc"])
    }

    func testPresenceAndSeenAndOpen() async throws {
        let t = FakeTransport([.success((200, #"{"msgs":[]}"#)), .success((200, #"{"msgs":[]}"#)),
                               .success((200, #"{"ok":true}"#)), .success((200, #"{"ok":true,"locked":true}"#))])
        let c = AgentClient(host: "100.64.0.1", port: 80, transport: t, tailscaleUp: { true })
        _ = try await c.inbox()
        _ = try await c.inbox(screen: true)
        try await c.morningSeen()
        let result = try await c.openAgentMessage("m")
        XCTAssertEqual(t.sent.map(\.httpMethod), ["GET", "GET", "POST", "POST"])
        XCTAssertEqual(t.sent[0].url?.query, "wait=0")
        XCTAssertEqual(t.sent[1].url?.query, "wait=0&screen=1")
        XCTAssertEqual(t.sent[2].url?.path, "/api/agent/morning/seen")
        XCTAssertEqual(t.sent[3].url?.path, "/api/agent/messages/m/open")
        XCTAssertTrue(result.description(pc: "PC").contains("sign in"))
    }
}
