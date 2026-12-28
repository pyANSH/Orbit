// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class AgentFormTests: XCTestCase {
    let form = #"{"id":"m","kind":"question","options":["Yes"],"body":"Older apps","details":"Intro","state":"open","questions":[{"question":"Go?","options":["Yes","No"]},{"question":"When?","details":"Local time"}]}"#

    func testRequiresEveryAnswerInOrder() throws {
        var msg = try JSONDecoder().decode(AgentMsg.self, from: Data(form.utf8))
        let now = Date()
        XCTAssertTrue(msg.isForm)
        XCTAssertFalse(msg.answersInList(now))
        XCTAssertNil(msg.validAnswers(["Yes"], now: now))
        XCTAssertNil(msg.validAnswers(["Other", "Tonight"], now: now))
        XCTAssertNil(msg.validAnswers(["Yes", " "], now: now))
        XCTAssertNil(msg.validAnswers(["Yes", String(repeating: "é", count: 2049)], now: now))
        XCTAssertEqual(msg.validAnswers([" Yes ", "Tonight "], now: now), ["Yes", "Tonight"])
        msg.state = "answered"
        XCTAssertNil(msg.validAnswers(["Yes", "Tonight"], now: now))
    }

    func testDraftRestoresAndTypingReplacesSelection() throws {
        let questions = try XCTUnwrap(JSONDecoder().decode(AgentMsg.self, from: Data(form.utf8)).questions)
        var draft = FormDraft()
        draft.pick("Yes", at: 0)
        draft.write("Tonight", at: 1)
        let restored = try JSONDecoder().decode(FormDraft.self, from: JSONEncoder().encode(draft))
        XCTAssertEqual(restored.values(for: questions), ["Yes", "Tonight"])
        draft.write("Other", at: 0)
        XCTAssertNil(draft.picked[0])
        draft.pick("No", at: 0)
        draft.pick("No", at: 0)
        XCTAssertEqual(draft.values(for: questions), ["", "Tonight"])
    }

    func testSingleRequestForForm() async throws {
        let t = FakeTransport([.success((200, form))])
        let client = AgentClient(host: "100.64.0.1", port: 80, transport: t, tailscaleUp: { true })
        _ = try await client.answerForm("m", ["Yes", "Tonight"])
        XCTAssertEqual(t.count, 1)
        XCTAssertEqual(t.sent.first?.url?.path, "/api/agent/messages/m/answer")
        let body = try XCTUnwrap(t.sent.first?.httpBody)
        XCTAssertEqual(try JSONDecoder().decode([String: [String]].self, from: body), ["answers": ["Yes", "Tonight"]])
    }
}
