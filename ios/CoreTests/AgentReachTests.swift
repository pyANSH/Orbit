// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// Which PCs answer (Core/Reach.swift), agents' questions (Core/AgentAsk.swift) and calls (Core/AgentCalls.swift).
final class AgentReachTests: XCTestCase {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)

    private func iso(_ after: TimeInterval) -> String { ISO8601DateFormatter().string(from: now.addingTimeInterval(after)) }

    private func json<T: Decodable>(_ t: T.Type, _ s: String) throws -> T { try JSONDecoder().decode(t, from: Data(s.utf8)) }

    private func device(_ id: String, online: Bool = true) throws -> Device {
        try json(Device.self, #"{"id":"\#(id)","name":"\#(id)","agent":true,"online":\#(online),"volume":{"level":30}}"#)
    }

    private func question(_ more: String = "") throws -> AgentMsg {
        try json(AgentMsg.self, #"{"id":"q1","kind":"question","state":"open","title":"Deploy?"\#(more)}"#)
    }

    // MARK: Reach

    func testSilentPCsAreShownOffline() throws {
        let old = [Reach.Listed(device: try device("desk"), via: "desk"), Reach.Listed(device: try device("tv"), via: "desk")]
        let out = Reach.merge(fresh: [], old: old, silent: ["desk"], paired: ["desk"], answered: [])
        XCTAssertEqual(out.map(\.device.id), ["desk", "tv"])
        XCTAssertTrue(out.allSatisfy { $0.device.online == false && $0.device.volume == nil }, "the last Online would be a guess")
    }

    func testMergeKeepsWhatOthersSay() throws {
        let old = [Reach.Listed(device: try device("desk"), via: "desk"), Reach.Listed(device: try device("laptop"), via: "laptop"),
                   Reach.Listed(device: try device("gone"), via: "laptop"), Reach.Listed(device: try device("old"), via: "removed")]
        // The laptop answered and still sees the desk: that wins over the desk's own silence.
        let fresh = [Reach.Listed(device: try device("laptop"), via: "laptop"), Reach.Listed(device: try device("desk"), via: "laptop")]
        let out = Reach.merge(fresh: fresh, old: old, silent: ["desk"], paired: ["desk", "laptop"], answered: ["laptop"])
        XCTAssertEqual(out.map(\.device.id), ["laptop", "desk"], "what the laptop dropped and a removed PC's devices go")
        XCTAssertEqual(out.last?.device.online, true)
        // Not asked this time (it said to wait): it keeps what it said.
        let waiting = Reach.merge(fresh: [], old: [old[0]], silent: [], paired: ["desk"], answered: [])
        XCTAssertEqual(waiting.first?.device.online, true)
        // A list saved by an older version doesn't say who listed what.
        let legacy = Reach.merge(fresh: [], old: [.init(device: try device("tv"), via: "")], silent: ["desk"], paired: ["desk"], answered: [])
        XCTAssertEqual(legacy.first?.device.online, false)
    }

    func testWhyNot() {
        XCTAssertNil(Reach.why("Desk", failed: nil, online: true, needsPair: false, seen: nil))
        XCTAssertEqual(Reach.why("Desk", failed: "x", online: false, needsPair: false, seen: "2 hours ago"),
                       "Desk doesn’t answer. It may be off, asleep or on another network. Last reached 2 hours ago.")
        XCTAssertEqual(Reach.why("Desk", failed: "Not at home.", online: true, needsPair: false, seen: nil),
                       "Desk is on, but this iPhone can’t reach it. Not at home.")
        XCTAssertTrue(Reach.why("Desk", failed: nil, online: true, needsPair: true, seen: nil)?.contains("Pair it again") ?? false)
    }

    // MARK: questions

    func testQuestionRunsOut() throws {
        XCTAssertTrue(try question().canAnswer(now))
        XCTAssertTrue(try question(#","expires":"\#(iso(5))""#).canAnswer(now))
        XCTAssertFalse(try question(#","expires":"\#(iso(-5))""#).canAnswer(now))
        XCTAssertFalse(try json(AgentMsg.self, #"{"id":"q","kind":"question","state":"answered"}"#).canAnswer(now))
    }

    func testPermissionButtons() throws {
        let p = try question(#","tool":"Bash","options":["Allow once","Deny","Allow for this session"],"project":"api","branch":"","app":"T3 Code""#)
        XCTAssertEqual(p.options?.map(p.tone), [.main, .refuse, .plain])
        XCTAssertEqual(p.place, "api · T3 Code")
        let q = try question(#","options":["Allow","Deny"]"#)
        XCTAssertEqual(q.options?.map(q.tone), [.plain, .plain], "not a permission request: Orbithread can't tell which is safe")
    }

    func testAnswerFailures() {
        func of(_ status: Int) -> AnswerFailure { .of(APIError(message: "no", kind: .http(status)), pc: "Desk") }
        XCTAssertEqual(of(409), .over)
        XCTAssertEqual(of(404), .gone)
        XCTAssertEqual(of(403), .refused("no"))
        XCTAssertEqual(of(500), .notSent("no"))
        XCTAssertEqual(AnswerFailure.of(APIError(message: "off", kind: .unreachable), pc: "Desk"), .notSent("off"))
        XCTAssertTrue(of(409).closed && of(404).closed)
        XCTAssertFalse(of(403).closed || of(500).closed)
    }

    // MARK: calls

    private func push(_ k: String, cut: Bool? = nil) -> PushMessage {
        PushMessage(v: 1, k: k, id: "q1", pc: "desk", pn: "Desk", a: "Claude Code", t: "Deploy **now**?", b: "See [the plan](https://x.y/z)\n```\nrm -rf\n```",
                    cut: cut, o: ["Yes", "No"], r: "Tests pass", e: 1_800_000_600, s: 1_800_000_000, n: 2)
    }

    func testCallFromPush() {
        XCTAssertNil(AgentCall(push: push("question")))
        let c = AgentCall(push: push("call"))
        XCTAssertEqual(c?.key, "desk/q1")
        XCTAssertEqual(c?.ring, 2)
        XCTAssertEqual(c?.expires, now.addingTimeInterval(600))
    }

    func testWhatACallSays() throws {
        let c = try XCTUnwrap(AgentCall(push: push("call")))
        XCTAssertEqual(AgentCalls.script(c), "Claude Code on Desk asks: Deploy now? See the plan (code on the screen). Why it calls: Tests pass. You can answer: Yes, or No. Open Orbithread to answer.")
        var long = c
        long.body = String(repeating: "word ", count: 300)
        XCTAssertTrue(AgentCalls.script(long).contains("The rest is on the screen."))
        XCTAssertLessThan(AgentCalls.script(long).count, 700)
    }

    func testRingsOnceAndOnlyFresh() throws {
        XCTAssertTrue(AgentCalls.shouldRing(try question(#","urgent":true,"rangAt":"\#(iso(-3))""#), now: now))
        XCTAssertFalse(AgentCalls.shouldRing(try question(#","urgent":true,"rangAt":"\#(iso(-300))""#), now: now), "found minutes later")
        XCTAssertFalse(AgentCalls.shouldRing(try question(#","rangAt":"\#(iso(-3))""#), now: now), "not a call")
        var r = AgentCalls.Rung()
        XCTAssertTrue(r.take("desk/q1", ring: 1))
        XCTAssertFalse(r.take("desk/q1", ring: 1))
        XCTAssertTrue(r.take("desk/q1", ring: 2))
        XCTAssertTrue(r.take("laptop/q1", ring: 1))
    }

    func testCallEnds() throws {
        XCTAssertNil(AgentCalls.end(try question(), now: now))
        XCTAssertEqual(AgentCalls.end(nil, now: now), .over)
        XCTAssertEqual(AgentCalls.end(try json(AgentMsg.self, #"{"id":"q","kind":"question","state":"answered"}"#), now: now), .answered)
        XCTAssertEqual(AgentCalls.end(try question(#","expires":"\#(iso(-1))""#), now: now), .over)
        XCTAssertFalse(AgentCalls.callKitAllowed(region: "cn"))
        XCTAssertTrue(AgentCalls.callKitAllowed(region: "IN") && AgentCalls.callKitAllowed(region: nil))
    }

    func testCallMessageAsksForAgentMessages() {
        var s = InboxState()
        s.apply([Msg(id: "m1", type: "agent_call", to: "me")], now: now)
        XCTAssertTrue(s.takeAgentCallChange())
        XCTAssertFalse(s.takeAgentCallChange())
        s.apply([Msg(id: "m2", type: "agent_call_end", to: "me")], now: now)
        XCTAssertTrue(s.takeAgentCallChange())
    }

    // MARK: push

    func testKindMustFit() {
        XCTAssertTrue(PushRules.fits(push("call"), kind: "call"))
        XCTAssertTrue(PushRules.fits(push("question"), kind: "alert"))
        XCTAssertFalse(PushRules.fits(push("call"), kind: "alert"))
        XCTAssertFalse(PushRules.fits(push("text"), kind: "call"))
    }

    func testAnswerButtonsKeepTheirText() {
        func content(_ o: [String], text: Bool = false) -> PushContent { PushContent(title: "", subtitle: "", body: "", options: o, allowText: text) }
        let c = content(["Yes | later", "No+text"])
        XCTAssertEqual(c.option("o:0", prefix: "o:"), "Yes | later")
        XCTAssertEqual(c.option("o:1", prefix: "o:"), "No+text")
        for bad in ["o:2", "o:-1", "o:", "text", "com.apple.UNNotificationDefaultActionIdentifier"] { XCTAssertNil(c.option(bad, prefix: "o:")) }
        XCTAssertNotEqual(content(["A|B", "C"]).category, content(["A", "B|C"]).category, "other buttons, another category")
        XCTAssertNotEqual(content(["A+text"]).category, content(["A"], text: true).category)
        XCTAssertEqual(content(["Yes", "No"], text: true).category, "agent.Yes|No+text")
    }

    func testRegistrationLeavesOutTheCallToken() throws {
        let plain = String(decoding: try JSONEncoder().encode(RelayRegistration(key: "k", env: "production", token: "aa")), as: UTF8.self)
        XCTAssertFalse(plain.contains("voipToken"), "the relay forgets a token that is left out")
        let voip = String(decoding: try JSONEncoder().encode(RelayRegistration(key: "k", env: "production", token: "aa", voipToken: "bb")), as: UTF8.self)
        XCTAssertTrue(voip.contains(#""voipToken":"bb""#))
    }
}
