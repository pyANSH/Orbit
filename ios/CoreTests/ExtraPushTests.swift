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

    func testFormPushOpensWithoutPartialAnswers() throws {
        for kind in ["question", "call"] {
            var push = PushMessage(v: 1, k: kind, id: "q", pc: "pc", t: "Release plan",
                                   b: "Legacy first question instructions", o: ["Ship", "Wait"], x: true, s: 1)
            XCTAssertEqual(PushContent.of(push)?.options, ["Ship", "Wait"])
            XCTAssertEqual(PushContent.of(push)?.allowText, true)
            push.f = true
            let decoded = try XCTUnwrap(PushRules.decode(JSONEncoder().encode(push)))
            let content = try XCTUnwrap(PushContent.of(decoded))
            XCTAssertTrue(content.options.isEmpty)
            XCTAssertFalse(content.allowText)
            XCTAssertEqual(content.category, "")
            XCTAssertFalse(content.body.contains("Legacy"))
            if kind == "call" {
                let call = try XCTUnwrap(AgentCall(push: decoded))
                let script = AgentCalls.script(call)
                XCTAssertFalse(script.contains("You can answer"))
                XCTAssertFalse(script.contains("Legacy"))
                XCTAssertTrue(script.contains("Open Orbithread"))
            }
            push.o = nil
            push.x = nil
            XCTAssertEqual(PushContent.of(push)?.allowText, false)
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
