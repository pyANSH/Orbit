// SPDX-License-Identifier: GPL-3.0-or-later
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

@MainActor
final class AppRouterTests: XCTestCase {
    /// The PC page keeps a sheet up, and iOS shows one sheet at a time: anything else that opens must close it.
    func testPCPageGivesWay() {
        let r = AppRouter()
        r.showDevice("studio")
        XCTAssertEqual(r.openDevice, "studio")
        r.controlsOnScreen = true

        r.sheet = .settings(feature: nil)
        XCTAssertNil(r.openDevice, "the controls are told to close")
        XCTAssertNil(r.presentedSheet, "and Settings waits for them")
        r.controlsOnScreen = false
        XCTAssertEqual(r.presentedSheet, .settings(feature: nil))
        r.sheetOnScreen = true

        r.sheet = nil
        XCTAssertNil(r.openDevice, "the controls wait for Settings in turn")
        r.sheetOnScreen = false
        XCTAssertEqual(r.openDevice, "studio")

        r.showAgentMessage("studio/1")
        XCTAssertNil(r.openDevice)
        XCTAssertEqual(r.devicesPath, [.init(id: "studio")], "the page is still there when you go back to Devices")
    }

    func testNotificationOpensItsMessageOverTheInbox() {
        let r = AppRouter()
        r.sheet = .pair
        r.inboxPath = [.init(id: "a"), .init(id: "b")]
        r.showAgentMessage("c")
        XCTAssertNil(r.sheet)
        XCTAssertEqual(r.tab, .inbox)
        XCTAssertEqual(r.inboxPath, [.init(id: "c")])
    }

    func testWhatIsGoneCloses() {
        let r = AppRouter()
        r.showDevice("old")
        r.showNotes(.meetings)
        r.close(notes: false, devices: ["studio"])
        XCTAssertEqual(r.tab, .devices)
        XCTAssertTrue(r.notesPath.isEmpty)
        XCTAssertTrue(r.devicesPath.isEmpty)
    }
}
