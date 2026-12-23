// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// The ring and clipboard `ack` (Core/Ack.swift, PROTOCOL 50). Fakes only: nothing rings, nothing is posted to a
/// real PC.
final class LearnTests: XCTestCase {
    // MARK: ack (PROTOCOL 50)

    private let paired: Set<String> = ["pc1"]
    private let now = Date(timeIntervalSince1970: 1_765_270_000)

    private func ring(id: String = "1a2b3c4d5e6f7081", from: String? = "pc1", relayedBy: String? = nil, type: String = "ring") -> Msg {
        Msg(id: id, type: type, from: from, fromName: "Desk", to: "ios-1", time: IDs.iso(now), body: MsgBody(), relayedBy: relayedBy)
    }

    func testAckGoesStraightToTheSenderWithItsId() throws {
        let a = try XCTUnwrap(Ack.make(answering: ring(), phoneId: "ios-1", pairedPCs: paired, now: now))
        XCTAssertEqual(a.type, "ack")
        XCTAssertEqual(a.to, "pc1")
        XCTAssertEqual(a.from, "ios-1")
        XCTAssertEqual(a.body?.of, "ring")
        XCTAssertEqual(a.body?.id, "1a2b3c4d5e6f7081")
        XCTAssertEqual(a.id.count, 16)
        XCTAssertNotEqual(a.id, "1a2b3c4d5e6f7081")
        let body = try JSONSerialization.jsonObject(with: JSONEncoder().encode(a.body)) as? [String: String]
        XCTAssertEqual(body, ["of": "ring", "id": "1a2b3c4d5e6f7081"])
        XCTAssertEqual(Ack.make(answering: ring(type: "clipboard"), phoneId: "ios-1", pairedPCs: paired, now: now)?.body?.of, "clipboard")
    }

    func testNoAckTheAgentWouldDrop() {
        XCTAssertNil(Ack.make(answering: ring(type: "share"), phoneId: "ios-1", pairedPCs: paired, now: now))
        XCTAssertNil(Ack.make(answering: ring(from: "pc2"), phoneId: "ios-1", pairedPCs: paired, now: now)) // not paired
        XCTAssertNil(Ack.make(answering: ring(from: "*"), phoneId: "ios-1", pairedPCs: ["*"], now: now))
        XCTAssertNil(Ack.make(answering: ring(from: nil), phoneId: "ios-1", pairedPCs: paired, now: now))
        XCTAssertNil(Ack.make(answering: ring(relayedBy: "pc9"), phoneId: "ios-1", pairedPCs: paired, now: now))
        XCTAssertNotNil(Ack.make(answering: ring(relayedBy: "pc1"), phoneId: "ios-1", pairedPCs: paired, now: now))
        XCTAssertNil(Ack.make(answering: ring(id: String(repeating: "a", count: 65)), phoneId: "ios-1", pairedPCs: paired, now: now))
        XCTAssertNil(Ack.make(answering: ring(id: "a b"), phoneId: "ios-1", pairedPCs: paired, now: now))
        XCTAssertNotNil(Ack.make(answering: ring(id: String(repeating: "a", count: 64)), phoneId: "ios-1", pairedPCs: paired, now: now))
    }

    func testAckOnceAndOnlyWhileFresh() {
        var log = AckLog()
        XCTAssertTrue(log.first("ring", "m1"))
        XCTAssertFalse(log.first("ring", "m1"))
        XCTAssertTrue(log.first("clipboard", "m1"))
        XCTAssertTrue(Ack.fresh(now, now: now.addingTimeInterval(29)))
        XCTAssertFalse(Ack.fresh(now, now: now.addingTimeInterval(31)))
        XCTAssertFalse(Ack.fresh(now, now: now.addingTimeInterval(-1)))
    }

    private struct Down: Error {}
    private struct Answered: Error {}

    func testDeliverRetriesOnlyUnreachableAndStopsAt30s() async throws {
        let ack = try XCTUnwrap(Ack.make(answering: ring(), phoneId: "ios-1", pairedPCs: paired, now: now))
        var clock = now
        var posts: [Msg] = []
        // unreachable twice, then it arrives
        var left = 2
        let ok = await Ack.deliver(ack, at: now, post: { m in
            posts.append(m)
            if left > 0 { left -= 1; throw Down() }
        }, answered: { $0 is Answered }, now: { clock }, sleep: { clock = clock.addingTimeInterval($0) })
        XCTAssertTrue(ok)
        XCTAssertEqual(posts.count, 3)
        XCTAssertEqual(Set(posts.map(\.to)), ["pc1"])
        // the PC answered with an error: never again
        posts = []
        clock = now
        let refused = await Ack.deliver(ack, at: now, post: { m in posts.append(m); throw Answered() },
                                        answered: { $0 is Answered }, now: { clock }, sleep: { clock = clock.addingTimeInterval($0) })
        XCTAssertFalse(refused)
        XCTAssertEqual(posts.count, 1)
        // never reachable: given up within 30 s
        posts = []
        clock = now
        let late = await Ack.deliver(ack, at: now, post: { m in posts.append(m); throw Down() },
                                     answered: { $0 is Answered }, now: { clock }, sleep: { clock = clock.addingTimeInterval($0) })
        XCTAssertFalse(late)
        XCTAssertLessThanOrEqual(clock.timeIntervalSince(now), Ack.ttl)
        XCTAssertEqual(posts.count, 11) // at 0, 3 … 30 s
        // too late before the first try
        clock = now.addingTimeInterval(40)
        posts = []
        let stale = await Ack.deliver(ack, at: now, post: { m in posts.append(m) }, answered: { _ in true }, now: { clock }, sleep: { _ in })
        XCTAssertFalse(stale)
        XCTAssertTrue(posts.isEmpty)
    }

    func testInboxKeepsWhatToConfirm() {
        var s = InboxState()
        s.apply([ring()], now: now)
        XCTAssertTrue(s.isRinging(now))
        let r = s.takeRing()
        XCTAssertEqual(r?.msg.id, "1a2b3c4d5e6f7081")
        XCTAssertEqual(r?.at, now)
        XCTAssertNil(s.takeRing()) // once
        var c = InboxState()
        c.apply([Msg(id: "2222222222222222", type: "clipboard", from: "pc1", fromName: "Desk", to: "ios-1", time: IDs.iso(now),
                     body: MsgBody(text: "Hello from Orbithread"))], now: now)
        XCTAssertEqual(c.received.first?.source?.id, "2222222222222222")
        XCTAssertEqual(c.received.first?.arrived, now)
        c.stopRinging()
        XCTAssertNil(c.takeRing())
    }
}
