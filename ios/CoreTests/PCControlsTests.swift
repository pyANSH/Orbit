// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class PCControlsTests: XCTestCase {
    func testSaverUsesOneDirectionAndPrefersCurrentIds() throws {
        var d = try JSONDecoder().decode(Device.self, from: Data(#"{"id":"pc","name":"Studio","orbitSaver":true,"actions":["power_saver_on","power_saver_off","orbit_saver_on","orbit_saver_off"]}"#.utf8))
        XCTAssertEqual(Actions.buttons(for: d), ["orbit_saver_off"])
        d.orbitSaver = false
        d.powerSaver = true
        XCTAssertEqual(Actions.buttons(for: d), ["orbit_saver_on"])
        d.orbitSaver = nil
        d.actions = ["power_saver_on", "power_saver_off"]
        XCTAssertEqual(Actions.buttons(for: d), ["power_saver_off"])
        d.powerSaver = nil
        XCTAssertEqual(Actions.buttons(for: d), ["power_saver_on"])
    }

    func testScreenshotFollowsScreenControl() {
        var d = Device(id: "pc", name: "Studio", agent: true, online: true, actions: ["screen"])
        XCTAssertTrue(DeviceOffer.links(d, paired: true, reachable: true).contains(.screenshot))
        XCTAssertFalse(DeviceOffer.links(d, paired: false, reachable: true).contains(.screenshot))
        d.actions = []
        XCTAssertFalse(DeviceOffer.links(d, paired: true, reachable: true).contains(.screenshot))
        XCTAssertTrue(DeviceOffer.links(d, paired: true, reachable: true).contains(.audio))
    }

    func testConfirmationOnlySkippedForCancellablePowerActionsOnPairedPCs() {
        var pc = Device(id: "pc", name: "Studio", actions: ["shutdown", "restart", "cancel"])
        for action in ["shutdown", "restart"] {
            XCTAssertFalse(Actions.asksFirst(action, on: pc, paired: true))
            XCTAssertTrue(Actions.asksFirst(action, on: pc, paired: false))
        }
        XCTAssertTrue(Actions.asksFirst("logoff", on: pc, paired: true))
        XCTAssertTrue(Actions.asksFirst("hibernate", on: pc, paired: true))
        XCTAssertFalse(Actions.asksFirst("sleep", on: pc, paired: true))
        pc.actions = ["shutdown", "restart"]
        XCTAssertTrue(Actions.asksFirst("shutdown", on: pc, paired: true))
        XCTAssertTrue(Actions.asksFirst("restart", on: pc, paired: true))
    }

    func testPowerTimers() throws {
        let now = try XCTUnwrap(IDs.parseDate("2026-10-15T08:00:00Z"))
        var d = Device(id: "pc", name: "Studio", actions: ["shutdown", "cancel"],
                       pending: Pending(action: "shutdown", at: "2026-10-15T09:00:00Z"))
        XCTAssertTrue(ActionTimes.undoable("shutdown", on: d))
        XCTAssertTrue(ActionTimes.undoable("restart", on: d))
        XCTAssertFalse(ActionTimes.undoable("sleep", on: d))
        d.actions = ["shutdown"]
        XCTAssertFalse(ActionTimes.undoable("shutdown", on: d))
        XCTAssertEqual(ActionTimes.pending(d, now: now), "Shutting down in 1:00:00")
        XCTAssertEqual(ActionTimes.pending(d, now: now.addingTimeInterval(3599.5)), "Shutting down in 0:01")
        XCTAssertEqual(ActionTimes.pending(d, now: now.addingTimeInterval(3600)), "Shutting down")
    }

    func testCodingSchedule() throws {
        let stamp = "2026-10-15T08:05:00Z"
        let now = try XCTUnwrap(IDs.parseDate(stamp)).addingTimeInterval(-300)
        var mode = try JSONDecoder().decode(CodingMode.self, from: Data(#"{"schedule":"auto","hand":"off","handUntil":"2026-10-15T08:05:00Z"}"#.utf8))
        XCTAssertTrue(mode.canGoAuto)
        XCTAssertEqual(mode.status(now: now), "Off for 5:00")
        mode.hand = nil
        mode.autoAt = stamp
        XCTAssertFalse(mode.canGoAuto)
        XCTAssertEqual(mode.status(now: now), "On in 5:00")
        mode.on = true
        mode.until = stamp
        mode.hand = "on"
        XCTAssertTrue(mode.canGoAuto)
        XCTAssertEqual(mode.status(now: now), "On, 5:00 left")
        mode.schedule = "manual"
        XCTAssertFalse(mode.canGoAuto)
        mode.pausedUntil = stamp
        XCTAssertEqual(mode.status(now: now), "Paused for 5:00")
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = try XCTUnwrap(TimeZone(secondsFromGMT: 3600))
        XCTAssertEqual(CodingMode.clockTime(now, calendar: calendar), "09:00")
    }

    func testNameForPairingAndReports() throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        PhoneName.save("  Pocket  ", in: defaults)
        XCTAssertEqual(PhoneName.read(defaults, fallback: "iPhone"), "Pocket")
        PhoneName.save(String(repeating: "a", count: 65), in: defaults)
        XCTAssertEqual(PhoneName.read(defaults, fallback: "iPhone"), "Pocket")
        PhoneName.save("  ", in: defaults)
        XCTAssertEqual(PhoneName.read(defaults, fallback: "iPhone"), "iPhone")
    }
}
