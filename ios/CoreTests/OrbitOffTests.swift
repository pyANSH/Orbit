// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// Turn Orbit off (Core/OrbitOff.swift) and Features (Core/Features.swift). Fakes only: nothing reaches a PC.
final class OrbitOffTests: XCTestCase {
    private static let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent()
    private var suite = ""

    override func setUp() {
        suite = "orbit-off-tests-\(UUID().uuidString)"
        OrbitOff.store = UserDefaults(suiteName: suite)!
    }

    override func tearDown() {
        OrbitOff.store.removePersistentDomain(forName: suite)
        OrbitOff.store = .standard
    }

    private func client(_ t: FakeTransport) -> AgentClient {
        var c = AgentClient(host: "100.101.102.103", port: 17800, token: "tok", name: "MacBook")
        c.transport = t
        c.tailscaleUp = { true }
        return c
    }

    func testOffRefusesEveryRequestBeforeItLeaves() async throws {
        let t = FakeTransport([.success((200, "{}"))])
        XCTAssertTrue(OrbitOff.set(true))
        XCTAssertFalse(OrbitOff.set(true), "turning off twice tells the PCs once")
        do {
            try await client(t).report(OrbitOff.goodbye(id: "ios-1", name: "iPhone", version: "5", time: "t"))
            XCTFail("sent while off")
        } catch let e as APIError {
            XCTAssertEqual(e.message, OrbitOff.message)
        }
        XCTAssertEqual(t.count, 0)
    }

    func testOnlyTheGoodbyeGetsThrough() async throws {
        let t = FakeTransport([.success((200, "{}"))])
        OrbitOff.set(true)
        try await OrbitOff.$bypass.withValue(true) {
            try await client(t).report(OrbitOff.goodbye(id: "ios-1", name: "iPhone", version: "5", time: "t"))
        }
        XCTAssertEqual(t.count, 1)
        let body = String(data: t.sent[0].httpBody ?? Data(), encoding: .utf8) ?? ""
        XCTAssertTrue(body.contains("\"off\":true"), body)
        XCTAssertFalse(body.contains("battery"), body)
    }

    func testAnOrdinaryReportHasNoOff() throws {
        let r = Report(id: "ios-1", name: "iPhone", kind: "phone", os: "ios", version: "5", battery: nil, time: "t")
        let s = String(data: try JSONEncoder().encode(r), encoding: .utf8) ?? ""
        XCTAssertFalse(s.contains("off"), s)
    }

    func testOffPersistsUntilTurnedOnAndOnSendsAgain() async throws {
        OrbitOff.set(true)
        // A restart: a new process reads the same defaults.
        OrbitOff.store = UserDefaults(suiteName: suite)!
        XCTAssertTrue(OrbitOff.isOff)
        XCTAssertTrue(OrbitOff.set(false))
        let t = FakeTransport([.success((200, "{}"))])
        try await client(t).report(OrbitOff.goodbye(id: "ios-1", name: "iPhone", version: "5", time: "t"))
        XCTAssertEqual(t.count, 1)
    }

    // MARK: Features

    private func featuresFile() throws -> Data {
        try Data(contentsOf: Self.root.appendingPathComponent("agent/web/ui/src/lib/shared/features.json"))
    }

    func testEveryIPhoneFeatureHasARowAndFits() throws {
        let list = Features.list(try featuresFile())
        XCTAssertFalse(list.isEmpty)
        XCTAssertEqual(Set(list.map(\.id)), Set(Features.rows.map(\.id)), "features.json and Features.rows disagree")
        XCTAssertEqual(list.count, Features.rows.count, "each feature once")
        // Every feature the file lists for the iPhone has a row, and the iPhone's own words are only for the others.
        let file = Set(Features.parse(try featuresFile()).map(\.id))
        XCTAssertTrue(file.isSubset(of: Set(Features.rows.map(\.id))))
        for w in Features.ownWords { XCTAssertEqual(Features.problems(w), [], w.id) }
        // The file lists the iPhone for every feature with its own words now, in the same words (the fallback agrees).
        let parsed = Features.parse(try featuresFile())
        for w in Features.ownWords {
            let f = parsed.first { $0.id == w.id }
            XCTAssertEqual(f?.name, w.name, w.id)
            XCTAssertEqual(f?.line, w.line, w.id)
        }
        for f in list { XCTAssertEqual(Features.problems(f), [], f.id) }
        XCTAssertEqual(list.first { $0.id == "phone-mic" }?.name, "Phone microphone and camera")
    }

    func testTheWordsRules() {
        XCTAssertFalse(Features.wordProblems("Don't").isEmpty)
        XCTAssertFalse(Features.wordProblems("Open the app").isEmpty)
        XCTAssertEqual(Features.wordProblems("Don’t miss a ring"), [])
    }

    func testANewSwitchIsKeptPerDeviceAndExistingOnesArentHere() {
        XCTAssertTrue(Features.isOn("find"))
        Features.set("find", on: false)
        XCTAssertFalse(Features.isOn("find"))
        Features.set("push", on: false) // push is PushCenter's own switch
        XCTAssertTrue(Features.isOn("push"))
        Features.set("find", on: true)
        XCTAssertTrue(Features.isOn("find"))
    }

    func testAFeatureTurnedOffHidesItsButtonsAndSettings() {
        let d = Device(id: "pc", name: "PC", kind: "pc", online: true, actions: ["lock", "ring", "play_pause"])
        XCTAssertTrue(Actions.buttons(for: d).contains("ring"))
        Features.set("find", on: false)
        Features.set("media", on: false)
        XCTAssertEqual(Actions.buttons(for: d), ["lock"])
        XCTAssertTrue(SettingsIndex.shown(SettingsIndex.page("push"), off: ["push"]).isEmpty)
        XCTAssertEqual(SettingsIndex.shown(SettingsIndex.page("push")).map(\.id), ["push"])
    }
}
