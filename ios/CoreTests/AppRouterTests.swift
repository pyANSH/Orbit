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

    /// A page's own sheet closes for what a notification or link asks for, and that waits until it is gone.
    func testAPagesOwnSheetGivesWay() {
        let r = AppRouter()
        let editor = UUID()
        r.pageSheets.insert(editor)
        let before = r.arrivals
        r.sheet = .pair
        XCTAssertGreaterThan(r.arrivals, before)
        XCTAssertNil(r.presentedSheet)
        r.pageSheets.remove(editor)
        XCTAssertEqual(r.presentedSheet, .pair)

        let then = r.arrivals
        r.showAgentMessage("a")
        XCTAssertGreaterThan(r.arrivals, then)
    }

    func testRecordingControlsCloseWithMeetingsAndForAShortcut() {
        let r = AppRouter()
        r.sheet = .recordMeeting
        r.close(notes: true, meetings: true, devices: [])
        XCTAssertEqual(r.sheet, .recordMeeting)
        r.close(notes: true, meetings: false, devices: [])
        XCTAssertNil(r.sheet)
        r.sheet = .recordMeeting
        r.sheetOnScreen = true
        r.prepareShortcut()
        XCTAssertNil(r.presentedSheet)
        XCTAssertFalse(r.canPresentShortcut) // until it has left the screen
        r.sheetOnScreen = false
        XCTAssertTrue(r.canPresentShortcut)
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

    // The controls of a PC's page. The tests do what iOS and PCControlsPresenter do.

    /// The controls came up, as the router asked.
    private func up(_ r: AppRouter, _ id: String = "studio") {
        r.showDevice(id)
        XCTAssertTrue(r.showsControls)
        r.controlsOnScreen = true
    }

    func testControlsComeBackAfterAnAppWideSheet() {
        let r = AppRouter()
        up(r)
        r.sheet = .pair
        XCTAssertFalse(r.showsControls)
        r.controlsLeave()
        XCTAssertNil(r.presentedSheet)
        r.controlsGone()
        XCTAssertEqual(r.presentedSheet, .pair)
        r.sheetOnScreen = true
        r.closed(.pair)
        XCTAssertFalse(r.showsControls, "Pair is still sliding away")
        r.sheetOnScreen = false
        XCTAssertTrue(r.showsControls)
        XCTAssertEqual(r.controlsDevice, "studio")
    }

    /// A ring or a notification while Send is open over the controls: Send closes, then the controls, then it opens.
    func testWhatTheControlsOpenedClosesFirst() {
        let r = AppRouter()
        up(r)
        r.pageModal = .send
        XCTAssertEqual(r.presentedPageModal, .send)
        r.pageModalOnScreen = true
        r.sheet = .settings(feature: nil)
        XCTAssertNil(r.presentedPageModal)
        XCTAssertTrue(r.showsControls, "not while Send is closing over them")
        r.pageModalOnScreen = false
        XCTAssertFalse(r.showsControls)
        r.controlsLeave()
        r.controlsGone()
        XCTAssertEqual(r.presentedSheet, .settings(feature: nil))
        r.closed(.settings(feature: nil))
        XCTAssertTrue(r.showsControls)
        XCTAssertNil(r.presentedPageModal, "Send doesn't come back by itself")
    }

    func testBackSwipeClosesTheControlsAndACancelledOneDoesNot() {
        let r = AppRouter()
        up(r)
        // SwiftUI changes the path when a swipe is finished, never for one that is cancelled.
        XCTAssertTrue(r.showsControls)
        r.devicesPath = []
        XCTAssertFalse(r.showsControls)
        XCTAssertEqual(r.controlsDevice, "studio", "what they show stays while they slide away")
        r.controlsLeave()
        r.showDevice("laptop")
        XCTAssertFalse(r.showsControls, "opened again too soon, iOS would drop them")
        r.controlsGone()
        XCTAssertTrue(r.showsControls)
        XCTAssertEqual(r.controlsDevice, "laptop")
    }

    func testControlsFollowTheTab() {
        let r = AppRouter()
        up(r)
        XCTAssertTrue(r.showsDevicePage)
        r.tab = .inbox
        XCTAssertFalse(r.showsControls)
        XCTAssertFalse(r.showsDevicePage)
        r.controlsLeave()
        r.controlsGone()
        r.tab = .devices
        XCTAssertTrue(r.showsControls)
    }

    /// Closed before they were ever on screen: nothing will say that they left.
    func testControlsThatNeverCameUp() {
        let r = AppRouter()
        r.showDevice("studio")
        r.devicesPath = []
        r.controlsLeave()
        r.showDevice("studio")
        XCTAssertTrue(r.showsControls)
    }

    func testAnotherDeviceInPlace() {
        let r = AppRouter()
        up(r)
        r.switchDevice("laptop")
        XCTAssertEqual(r.devicesPath, [.init(id: "laptop")])
        XCTAssertTrue(r.showsControls)
        XCTAssertEqual(r.controlsDevice, "laptop")
    }

    func testAnAccessoryOpensOverItsPC() {
        let r = AppRouter()
        up(r)
        r.pushDevice("buds")
        r.pushDevice("buds") // a double tap
        XCTAssertEqual(r.devicesPath, [.init(id: "studio"), .init(id: "buds")])
        XCTAssertEqual(r.controlsDevice, "buds")
        r.devicesPath.removeLast()
        XCTAssertTrue(r.showsControls)
        XCTAssertEqual(r.controlsDevice, "studio")
    }

    func testDeviceThatIsGoneClosesItsPageAndControls() {
        let r = AppRouter()
        up(r)
        r.pageModal = .screen
        r.pageModalOnScreen = true
        r.close(notes: true, devices: ["laptop"])
        XCTAssertNil(r.presentedPageModal)
        r.pageModalOnScreen = false
        XCTAssertFalse(r.showsControls)
        r.sheet = .screen("studio")
        r.close(notes: true, devices: ["laptop"])
        XCTAssertNil(r.sheet, "no empty screen over the app")
    }

    func testAScreenIsACoverAndTakesItsTurn() {
        let r = AppRouter()
        r.sheet = .player
        r.sheetOnScreen = true
        r.sheet = .screen("studio")
        XCTAssertNil(r.presentedSheet)
        XCTAssertNil(r.presentedCover, "the player is still closing")
        r.closed(.player)
        XCTAssertEqual(r.sheet, .screen("studio"), "closing the player doesn't cancel what came after it")
        r.sheetOnScreen = false
        XCTAssertEqual(r.presentedCover, .screen("studio"))
        r.coverOnScreen = true
        r.sheet = .pair
        XCTAssertNil(r.presentedCover)
        XCTAssertNil(r.presentedSheet)
        r.coverOnScreen = false
        XCTAssertEqual(r.presentedSheet, .pair)
    }

    func testNotesPagesOpenWhereTheyWereTapped() {
        let r = AppRouter()
        r.showNotes(.note("Plan.md"))
        r.push(.folder("Trips"), in: .notes)
        r.push(.meeting("Meetings/Review"), in: .search)
        XCTAssertEqual(r.notesPath, [.note("Plan.md"), .folder("Trips")])
        XCTAssertEqual(r.searchPath, [.meeting("Meetings/Review")])
        r.push(.note("Meetings/Review.md"), in: .search)
        r.push(.meetings, in: .notes)
        r.inboxPath = [.init(id: "a")]
        r.close(notes: true, meetings: false, agents: false, devices: [])
        XCTAssertEqual(r.notesPath, [.note("Plan.md"), .folder("Trips")])
        XCTAssertTrue(r.searchPath.isEmpty, "a page opened from a meeting goes with it")
        XCTAssertTrue(r.inboxPath.isEmpty)
    }

    func testMeetingsOffOpensNotesInstead() {
        let before = OrbitOff.store
        defer { OrbitOff.store = before }
        OrbitOff.store = UserDefaults(suiteName: "AppRouterTests")!
        defer { OrbitOff.store.removePersistentDomain(forName: "AppRouterTests") }
        Features.set("meetings", on: false)
        let r = AppRouter()
        r.showNotes(.meetings)
        XCTAssertEqual(r.tab, .notes)
        XCTAssertTrue(r.notesPath.isEmpty)
        r.push(.meeting("x"), in: .search)
        XCTAssertTrue(r.searchPath.isEmpty)
    }
}
