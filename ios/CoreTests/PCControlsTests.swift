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
