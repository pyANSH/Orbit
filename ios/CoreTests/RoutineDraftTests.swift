// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class RoutineDraftTests: XCTestCase {
    private let document = Data(#"""
    {"version":5,"rules":[null,{"id":"a","name":"Before","enabled":false,"extra":9007199254740993,
    "trigger":{"type":"future","n":9223372036854775807},"conditions":[{"type":"future"},null,{"type":"coding_on"}],
    "actions":[{"type":"wait","delaySec":8,"future":true},{"type":"future","value":9007199254740993},{"type":"wait","delaySec":2}]},
    {"id":"b","name":"Another","trigger":{"type":"camera_motion","new":true},"actions":[{"type":"home_device","deviceId":"x","set":{"brightness":30}}]}]}
    """#.utf8)

    func testRenameKeepsUnrecognizedObjectsAndLargeNumbers() throws {
        let rules = try HomeRules(document)
        var draft = try rules.draft("a")
        XCTAssertFalse(draft.dirty)
        XCTAssertTrue(draft.hasOtherFields)
        XCTAssertNil(draft.trigger)
        draft.choose(.arrive)
        XCTAssertNil(draft.conditionLabel(0))
        XCTAssertNil(draft.conditionLabel(1))
        XCTAssertNil(RoutineStep.label(draft.steps[0], home: nil))
        draft.removeCondition(0)
        draft.removeStep(0, home: nil)
        XCTAssertFalse(draft.dirty)
        draft.name = "  After  "
        XCTAssertTrue(draft.dirty)
        let result = try rules.applying(.save(draft), current: document)
        let text = String(decoding: result, as: UTF8.self)
        XCTAssertTrue(text.contains("9223372036854775807"))
        XCTAssertEqual(text.components(separatedBy: "9007199254740993").count, 3)
        let expected = String(decoding: document, as: UTF8.self).replacingOccurrences(of: "Before", with: "After")
        XCTAssertEqual(try JSONSerialization.jsonObject(with: result) as? NSDictionary,
                       try JSONSerialization.jsonObject(with: Data(expected.utf8)) as? NSDictionary)
        XCTAssertNil(try rules.draft("b").trigger)
    }

    func testOccupancyChoicesAreMutuallyExclusiveUntilRemoved() {
        var draft = RoutineDraft()
        draft.add(.nobody)
        draft.add(.someone)
        XCTAssertEqual(draft.conditions.count, 1)
        XCTAssertEqual(draft.available, [.dark, .coding])
        draft.removeCondition(0)
        XCTAssertTrue(draft.available.contains(.someone))
        draft.add(.someone)
        XCTAssertFalse(draft.available.contains(.nobody))
    }

    func testNewRoutineAndTriggerChoices() throws {
        let rules = try HomeRules(document)
        var draft = RoutineDraft()
        XCTAssertFalse(draft.dirty)
        XCTAssertThrowsError(try rules.applying(.save(draft), current: document))
        draft.choose(.inverter, device: "power", kind: "battery_below", percent: 50)
        XCTAssertEqual(draft.percent, 50)
        draft.choose(.sensor, device: "door", kind: "open")
        draft.add(.dark)
        draft.add(.dark)
        draft.add(RoutineStep(kind: .camera))
        draft.add(RoutineStep(kind: .notify, target: "cam", text: " Door open "))
        XCTAssertNil(draft.problem)
        XCTAssertEqual(draft.conditions.count, 1)
        let result = try rules.applying(.save(draft), current: document)
        let root = try XCTUnwrap(JSONSerialization.jsonObject(with: result) as? [String: Any])
        let list = try XCTUnwrap(root["rules"] as? [Any])
        XCTAssertEqual(list.count, 4)
        let item = try XCTUnwrap(list.last as? [String: Any])
        XCTAssertEqual(item["name"] as? String, "A sensor changes")
        XCTAssertEqual(item["enabled"] as? Bool, true)
        XCTAssertEqual(item["trigger"] as? [String: String], ["type": "sensor", "kind": "open", "device": "door"])
        let steps = try XCTUnwrap(item["actions"] as? [[String: Any]])
        XCTAssertEqual(steps.last?["text"] as? String, "Door open")
        XCTAssertEqual(steps.last?["deviceId"] as? String, "cam")
    }

    func testReorderAcrossUnknownStepsAndDelete() throws {
        let rules = try HomeRules(document)
        var draft = try rules.draft("a")
        draft.moveUp(2)
        draft.removeCondition(2)
        draft.add(.someone)
        let output = try rules.applying(.save(draft), current: document)
        let updated = try HomeRules(output)
        let saved = try updated.draft("a")
        XCTAssertEqual(saved.conditionLabel(2), "Someone is home")
        XCTAssertEqual(RoutineStep.label(saved.steps[1], home: nil), "Wait 2 s")
        XCTAssertEqual((saved.steps[2] as? [String: Any])?["value"] as? Int, 9007199254740993)
        let deleted = try updated.applying(.delete(updated.draft("a")), current: output)
        let root = try XCTUnwrap(JSONSerialization.jsonObject(with: deleted) as? [String: Any])
        let remaining = try XCTUnwrap(root["rules"] as? [Any])
        XCTAssertEqual(remaining.count, 2)
        XCTAssertTrue(remaining[0] is NSNull)
        XCTAssertEqual(try HomeRules(deleted).rows.map(\.id), ["b"])
    }

    func testStaleEditAndDelete() throws {
        let rules = try HomeRules(document)
        var draft = try rules.draft("a")
        draft.name = "My typed name"
        let other = try rules.applying(.toggle("a", true), current: document)
        XCTAssertThrowsError(try rules.applying(.delete(rules.draft("a")), current: other))
        XCTAssertThrowsError(try rules.applying(.save(draft), current: other))
        let refreshed = try HomeRules(other)
        XCTAssertThrowsError(try refreshed.applying(.save(draft), current: other))
        XCTAssertThrowsError(try refreshed.applying(.delete(draft), current: other))
        // Only another routine changed: with the list read again, this draft still saves.
        let elsewhere = try rules.applying(.toggle("b", false), current: document)
        let saved = try HomeRules(HomeRules(elsewhere).applying(.save(draft), current: elsewhere))
        XCTAssertEqual(saved.rows.first { $0.id == "a" }?.name, "My typed name")
        XCTAssertEqual(draft.name, "My typed name")
    }

    func testStepLimitsAndFields() {
        XCTAssertNil(RoutineStep(kind: .wait, text: "3601").json)
        XCTAssertNil(RoutineStep(kind: .notify, text: " ").json)
        XCTAssertNil(RoutineStep(kind: .device).json)
        XCTAssertNil(RoutineStep(kind: .scene).json)
        XCTAssertEqual(RoutineStep(kind: .scene, target: "x").json?["sceneId"] as? String, "x")
        XCTAssertEqual(RoutineStep(kind: .sensor, on: false).json?["on"] as? Bool, false)
        XCTAssertEqual(RoutineStep(kind: .device, target: "lamp", on: true).json?["set"] as? [String: Bool], ["on": true])
        var draft = RoutineDraft()
        for _ in 0..<21 { draft.add(RoutineStep(kind: .wait, text: "1")) }
        XCTAssertEqual(draft.steps.count, 20)
        draft.removeStep(0, home: nil)
        XCTAssertEqual(draft.steps.count, 19)
    }
}
