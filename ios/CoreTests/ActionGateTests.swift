// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class ActionGateTests: XCTestCase {
    func testOnlyChosenActionsPromptAndScenePromptsOnce() async throws {
        var prompts = 0
        var gate = ActionGate(protected: []) { prompts += 1 }
        try await gate.authorize(ActionGate.choices)
        gate.protected = ["shutdown", "sleep", "screen", "commands"]
        try await gate.authorize(["volume_up", "restart"])
        XCTAssertEqual(prompts, 0)
        try await gate.authorize(["shutdown", "sleep"])
        try await gate.authorize(["touchpad"])
        try await gate.authorize(["custom:compile"])
        XCTAssertEqual(prompts, 3)
    }

    func testRefusalStopsAction() async {
        let gate = ActionGate(protected: ["screen"]) { throw CancellationError() }
        do {
            try await gate.authorize(["screen"])
            XCTFail("Control must not start")
        } catch { XCTAssertTrue(error is CancellationError) }
    }

    func testPinOrderSurvivesRestartAndEmptyIsNotDefault() throws {
        let suite = UUID().uuidString
        let d = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { d.removePersistentDomain(forName: suite) }
        XCTAssertNil(QuickPin.load(d))
        let pins = (0..<5).map { QuickPin(target: .action(device: "pc:\($0)", action: "sleep"),
                                           title: "Sleep", destination: "PC \($0)") }
        QuickPin.save(pins.reversed(), to: d)
        let loaded = try XCTUnwrap(QuickPin.load(d))
        XCTAssertEqual(loaded, pins.reversed())
        XCTAssertEqual(QuickMenu.items(pins: loaded).compactMap(\.target), loaded.prefix(4).map { $0.id.uuidString })
        QuickPin.save([], to: d)
        XCTAssertEqual(QuickPin.load(d), [])
    }

    func testShortcutOptionsKeepBothDirectionsAndSkipClientActions() {
        let d = Device(id: "pc", name: "PC", actions: ["screen", "volume_set", "coding_off", "coding_on", "sleep"])
        XCTAssertEqual(QuickMenu.options(d), ["sleep", "coding_on", "coding_off"])
    }

    func testBadCommandDoesNotHideOthers() throws {
        let data = Data(#"{"commands":[{},{"id":"build","name":"Build"}]}"#.utf8)
        XCTAssertEqual(try JSONDecoder().decode(PhoneCommandList.self, from: data).commands?.map(\.id), ["build"])
    }
}

extension ActionGateTests {
    func testShortcutKeepsExactTargetAndRejectsRemovedPin() {
        let first = QuickPin(target: .action(device: "pc:a", action: "restart"), title: "Restart", destination: "Desk")
        let next = QuickPin(target: .clipboard(pc: "pc:b"), title: "Send clipboard", destination: "Laptop")
        let tap = "pin:" + first.id.uuidString
        XCTAssertEqual(QuickMenu.Request(tap, pins: [next, first]), .run(first.target))
        XCTAssertNil(QuickMenu.Request(tap, pins: [next]))
        XCTAssertEqual(QuickMenu.Request("power:restart:pc:a", pins: []), .run(first.target))
        XCTAssertEqual(QuickMenu.Request("clipboard:pc:b", pins: []), .run(next.target))
        XCTAssertNil(QuickMenu.Request("power:unknown:pc:a", pins: []))
    }

    func testSceneChangedToProtectedSleepStopsBeforePost() async throws {
        let scene = #"{"scenes":[{"id":"one","name":"Night","steps":[{"deviceId":"desk","action":"sleep"}]}]}"#
        let transport = FakeTransport([.success((200, scene))])
        var client = AgentClient(host: "100.100.100.12", port: 17800, token: "test", transport: transport)
        client.tailscaleUp = { true }
        do {
            try await client.runScene("one", known: [SceneStep(deviceId: "desk", action: "mute")])
            XCTFail("Ran a changed scene")
        } catch { XCTAssertTrue(error is SceneChanged) }
        XCTAssertEqual(transport.count, 1)
    }

    @MainActor func testForegroundShortcutWaitsForExistingSheet() {
        let router = AppRouter()
        router.showDevice("desk")
        router.controlsOnScreen = true
        router.prepareShortcut()
        XCTAssertFalse(router.canPresentShortcut)
        router.controlsGone()
        XCTAssertTrue(router.canPresentShortcut)
        XCTAssertNil(router.openDevice)
    }
}

extension ActionGateTests {
    func testWidgetAndAppAgreeOnActionsNeedingForeground() {
        let protected: Set<String> = ["commands", "sleep"]
        for action in ["shutdown", "hibernate", "restart", "logoff", "custom:build", "sleep"] {
            XCTAssertTrue(ActionGate.requiresApp(action, protected: protected))
            XCTAssertEqual(QuickMenu.Request("power:\(action):pc:desk", pins: [], protected: protected),
                           .run(.action(device: "pc:desk", action: action)))
        }
        XCTAssertTrue(ActionGate.requiresApp("custom:build", protected: []))
        XCTAssertTrue(ActionGate.requiresApp("touchpad", protected: ["screen"]))
        XCTAssertFalse(ActionGate.requiresApp("sleep", protected: []))
        XCTAssertNil(QuickMenu.Request("power:mute:desk", pins: [], protected: protected))
        XCTAssertNil(QuickMenu.Request("power:custom::desk", pins: [], protected: protected))
    }

    func testRejectedAuthenticationSendsNoCommandSceneOrScreenshot() async {
        let t = FakeTransport([])
        var client = AgentClient(host: "100.100.100.12", port: 17800, token: "test", transport: t)
        client.tailscaleUp = { true }
        var checks = 0
        let gate = ActionGate(protected: ["commands", "sleep", "screen"]) {
            checks += 1
            throw CancellationError()
        }
        let scene = SceneInfo(id: "one", name: "Night", steps: [SceneStep(deviceId: "desk", action: "sleep")])
        do { _ = try await gate.startCommand("build", on: client); XCTFail() } catch { XCTAssertTrue(error is CancellationError) }
        do { try await gate.runScene(scene, on: client); XCTFail() } catch { XCTAssertTrue(error is CancellationError) }
        do { _ = try await gate.screenshot(on: client); XCTFail() } catch { XCTAssertTrue(error is CancellationError) }
        XCTAssertEqual(checks, 3)
        XCTAssertEqual(t.count, 0)
    }

    func testOnlyOldReportsShowAnAgeAndCacheWriteDoesNotRefreshIt() {
        let now = Date(timeIntervalSince1970: 200000)
        let devices = [Device(id: "desk", name: "Desk"), Device(id: "lap", name: "Laptop")]
        let report = WidgetReport.updated(devices: devices, seenAt: ["desk": 199999, "lap": 198200, "other": 1], fallback: now)
        XCTAssertEqual(WidgetReport.age(since: report, now: now), "30m")
        XCTAssertNil(WidgetReport.age(since: report, now: now.addingTimeInterval(-1)))
        XCTAssertEqual(WidgetReport.age(since: report, now: report.addingTimeInterval(7200)), "2h")
        XCTAssertEqual(WidgetReport.age(since: report, now: report.addingTimeInterval(86400)), "1d")
        XCTAssertEqual(WidgetReport.updated(devices: devices, seenAt: nil, fallback: now), now)
    }
}
