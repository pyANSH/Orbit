// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class ExtraPushTests: XCTestCase {
    private let suite = "push-tests-\(UUID().uuidString)"

    override func setUp() { OrbitOff.store = UserDefaults(suiteName: suite)! }

    override func tearDown() {
        OrbitOff.store.removePersistentDomain(forName: suite)
        OrbitOff.store = .standard
    }

    func testInboxAndBoxUseTheSameKeyWithoutRevealingDetails() throws {
        let now = Date()
        for (type, body, kind) in [
            ("alert", MsgBody(title: "Private"), ExtraPush.alert),
            ("alert", MsgBody(kind: "app", title: "Private"), .notification),
            ("notification", MsgBody(text: "Private"), .notification),
            ("left_behind", MsgBody(item: "Private", on: true), .leftBehind)
        ] {
            let m = InboxState.outgoing(type: type, to: "*", body: body, from: "pc", now: now)
            let push = PushMessage(v: 1, k: kind.rawValue, id: m.id, pc: "pc", pn: "Private", a: "Private",
                                   t: "Private", b: "Private", o: ["Private"], s: Int64(now.timeIntervalSince1970))
            XCTAssertEqual(m.extraPush, kind)
            let content = try XCTUnwrap(PushContent.of(push))
            XCTAssertFalse([content.title, content.subtitle, content.body, content.category].joined().contains("Private"))
            XCTAssertEqual(content.timeSensitive, kind == .leftBehind)
            var inbox = InboxState()
            inbox.apply([m, m], now: now, pc: "pc")
            XCTAssertEqual(inbox.received.map(\.id), [m.id])
            XCTAssertTrue(PushRules.accept(push, pairPC: "pc", now: now, seen: []))
            XCTAssertFalse(PushRules.accept(push, pairPC: "pc", now: now, seen: [kind.seenKey(m.id)]))
        }
    }

    func testNoPhoneMirrorsOngoingProgressOrDismissals() {
        let now = Date()
        var inbox = InboxState()
        inbox.apply([
            InboxState.outgoing(type: "notification", to: "*", body: MsgBody(text: "mirror"), from: "phone", now: now),
            InboxState.outgoing(type: "notification", to: "*", body: MsgBody(text: "ongoing", live: true), from: "pc", now: now),
            InboxState.outgoing(type: "left_behind", to: "*", body: MsgBody(on: false), from: "phone", now: now)
        ], now: now, pc: "pc")
        XCTAssertTrue(inbox.received.isEmpty)
    }
}
