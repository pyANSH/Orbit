// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// Set up Orbit (SetupTour): the steps are the iPhone's shown features in the groups' order, the count and the
/// stored decisions, and a PC's count from GET /api/features.
final class SetupTourTests: XCTestCase {
    private static let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent()

    private func file() throws -> Data {
        try Data(contentsOf: Self.root.appendingPathComponent("agent/web/ui/src/lib/shared/features.json"))
    }

    // Every iPhone switch is in exactly one step; every step has words, a symbol and only iPhone parts.
    func testStepsCoverEveryIPhoneFeature() throws {
        let data = try file()
        let steps = SetupTour.steps(data)
        let ios = Features.parse(data).map(\.id)
        XCTAssertFalse(steps.isEmpty)
        XCTAssertEqual(steps.flatMap(\.parts).sorted(), ios.sorted())
        XCTAssertEqual(Set(steps.map(\.id)).count, steps.count, "ids are unique")
        for s in steps {
            XCTAssertFalse(s.name.isEmpty, s.id)
            XCTAssertFalse(s.line.isEmpty, s.id)
            XCTAssertNotNil(SetupTour.symbols[s.id], "\(s.id) has no symbol")
            XCTAssertTrue(Features.wordProblems(s.name).isEmpty, s.id)
            XCTAssertTrue(Features.wordProblems(s.line).isEmpty, s.id)
        }
        // Push is set up on its page; the phone microphone asks for the microphone.
        let push = try XCTUnwrap(steps.first { $0.parts.contains("push") })
        XCTAssertEqual(push.kind, .setup)
        XCTAssertEqual(steps.first { $0.parts.contains("phone-mic") }?.asks, "microphone")
        XCTAssertTrue(steps.filter { !$0.parts.contains("push") }.allSatisfy { $0.kind == .toggle })
    }

    func testStepsFollowTheGroups() {
        let json = """
        {"features":[
          {"id":"a","name":"A","line":"A line.","on":["ios"],"ios":{"name":"A here"}},
          {"id":"b","name":"B","line":"B line.","on":["ios","win"]},
          {"id":"c","name":"C","line":"C line.","on":["win"]},
          {"id":"push","name":"Push","line":"Push line.","on":["ios"]},
          {"id":"lone","name":"Lone","line":"Lone line.","on":["ios"]}],
         "shownFeatures":[
          {"id":"sa","parts":["a"]},
          {"id":"sb","name":"Shown B","line":"Shown B line.","parts":["c","b"],"ios":{"line":"B on iPhone."}},
          {"id":"sc","name":"Only PC","line":"x","parts":["c"]},
          {"id":"notifications","name":"Notifications","line":"N.","parts":["push"]}],
         "featureGroups":[{"id":"g1","features":["sb","sc"]},{"id":"g2","features":["sa"]}]}
        """
        let steps = SetupTour.steps(Data(json.utf8))
        XCTAssertEqual(steps.map(\.id), ["sb", "sa", "notifications", "lone"])
        XCTAssertEqual(steps[0].name, "Shown B")
        XCTAssertEqual(steps[0].line, "B on iPhone.")
        XCTAssertEqual(steps[0].parts, ["b"])
        XCTAssertEqual(steps[1].name, "A here")
        XCTAssertEqual(steps[1].line, "A line.")
        XCTAssertEqual(steps[2].kind, .setup)
        XCTAssertEqual(steps[3].parts, ["lone"])
        XCTAssertTrue(SetupTour.steps(nil).isEmpty)
        XCTAssertTrue(SetupTour.steps(Data("nope".utf8)).isEmpty)
    }

    func testCountAndProgress() throws {
        let steps = SetupTour.steps(try file())
        let all = SetupTour.count(steps) { _ in true }
        XCTAssertEqual(all.on, steps.count)
        XCTAssertEqual(all.total, steps.count)
        let noPush = SetupTour.count(steps) { $0 != "push" }
        XCTAssertEqual(noPush.on, steps.count - 1)
        XCTAssertEqual(SetupTour.count(steps) { _ in false }.on, 0)
        XCTAssertEqual(SetupTour.countText(on: 3, total: 9), "3 of 9 features on")
        XCTAssertEqual(SetupTour.progress(2, of: 9), "3 of 9")
    }

    func testFirstUndecidedAndStoredDecisions() throws {
        let steps = SetupTour.steps(try file())
        XCTAssertEqual(SetupTour.firstUndecided(steps, decided: [:]), 0)
        var d = [steps[0].id: "on", steps[1].id: "off"]
        XCTAssertEqual(SetupTour.firstUndecided(steps, decided: d), 2)
        for s in steps { d[s.id] = "on" }
        XCTAssertNil(SetupTour.firstUndecided(steps, decided: d))
        let stored = SetupTour.encode(["b": "off", "a": "on"])
        XCTAssertEqual(stored, "a=on,b=off")
        XCTAssertEqual(SetupTour.decode(stored), ["a": "on", "b": "off"])
        XCTAssertEqual(SetupTour.decode("a=maybe,=on,junk,c=on"), ["c": "on"])
        XCTAssertEqual(SetupTour.decode(""), [:])
    }

    func testWhenHomeShowsIt() {
        XCTAssertTrue(SetupTour.shows(welcomeDone: true, paired: true, orbitOff: false, done: false, later: false, reopened: false))
        XCTAssertFalse(SetupTour.shows(welcomeDone: false, paired: true, orbitOff: false, done: false, later: false, reopened: false))
        XCTAssertFalse(SetupTour.shows(welcomeDone: true, paired: false, orbitOff: false, done: false, later: false, reopened: true))
        XCTAssertFalse(SetupTour.shows(welcomeDone: true, paired: true, orbitOff: true, done: false, later: false, reopened: true))
        XCTAssertFalse(SetupTour.shows(welcomeDone: true, paired: true, orbitOff: false, done: true, later: false, reopened: false))
        XCTAssertFalse(SetupTour.shows(welcomeDone: true, paired: true, orbitOff: false, done: false, later: true, reopened: false))
        XCTAssertTrue(SetupTour.shows(welcomeDone: true, paired: true, orbitOff: false, done: true, later: true, reopened: true))
    }

    func testAPCsCount() throws {
        let shown = SetupTour.shown(try file())
        XCTAssertFalse(shown.isEmpty)
        let body = #"{"features":[{"id":"clipboard","on":true},{"id":"clip-history","on":false},{"id":"files","on":false},{"id":"screenshots","on":false},{"id":"island","on":true},{"id":"unknown","on":true}]}"#
        let list = try JSONDecoder().decode(SetupTour.FeatureList.self, from: Data(body.utf8))
        let c = try XCTUnwrap(SetupTour.pcCount(shown, list: list.features))
        // clipboard (on: one part on), files (off: both parts off), island (on).
        XCTAssertEqual(c.on, 2)
        XCTAssertEqual(c.total, 3)
        XCTAssertNil(SetupTour.pcCount(shown, list: []))
        XCTAssertNil(SetupTour.pcCount(shown, list: [.init(id: "unknown", on: true)]))
    }

    // PROTOCOL 48.5: a PC's device entry lists its switches on and off; an older PC has none.
    func testAPCsCountFromItsDeviceEntry() throws {
        let shown = SetupTour.shown(try file())
        let body = #"{"id":"pc1","name":"PC","kind":"pc","features":{"on":["clipboard","island"],"off":["files","screenshots"]}}"#
        let d = try JSONDecoder().decode(Device.self, from: Data(body.utf8))
        let c = try XCTUnwrap(d.features.flatMap { SetupTour.pcCount(shown, list: $0.list) })
        XCTAssertEqual(c, SetupCount(on: 2, total: 3))
        XCTAssertEqual(c.text, "2 of 3 features on")
        let old = try JSONDecoder().decode(Device.self, from: Data(#"{"id":"pc2","name":"PC","kind":"pc"}"#.utf8))
        XCTAssertNil(old.features)
    }

    // Settings → Features: a whole step's switch leaves the parts that need a permission to their own switch.
    func testAStepsSwitchAndItsPage() throws {
        let steps = SetupTour.steps(try file())
        let files = try XCTUnwrap(steps.first { $0.id == "files" })
        XCTAssertEqual(files.parts, ["files", "screenshots"])
        XCTAssertEqual(SetupTour.partsToTurnOn(files, startsOff: Features.startsOff), ["files"])
        let clip = try XCTUnwrap(steps.first { $0.id == "clipboard" })
        XCTAssertEqual(SetupTour.partsToTurnOn(clip, startsOff: Features.startsOff), ["clipboard"])
        XCTAssertEqual(SetupTour.step("push", in: steps)?.id, "notifications")
        XCTAssertEqual(SetupTour.step("files", in: steps)?.id, "files")
        XCTAssertNil(SetupTour.step("nothing", in: steps))
    }

    func testFooterWords() {
        XCTAssertTrue(Features.wordProblems(SetupTour.footer).isEmpty)
        XCTAssertTrue(SetupTour.footer.hasPrefix("Orbithread has no cloud."))
    }
}
