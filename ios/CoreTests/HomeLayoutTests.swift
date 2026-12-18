// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// Home's arrangement (HomeLayout): the looks, the stored JSON, reading it back whatever it holds, the edits. The
/// same cases as the Android app's HomeLayoutTest.kt, so both apps read each other's rules the same way.
final class HomeLayoutTests: XCTestCase {
    private func ids(_ l: HomeLayout) -> [String] { l.blocks.map { $0.block.id } }

    func testEveryLookListsEverySectionOnceGreetingFirst() {
        for look in HomeLook.allCases {
            XCTAssertEqual(Set(look.blocks.map { $0.block }), Set(HomeBlock.allCases), look.id)
            XCTAssertEqual(look.blocks.count, HomeBlock.allCases.count, look.id)
            XCTAssertEqual(look.blocks.first?.block, .header, look.id)
            XCTAssertTrue(look.blocks.first?.on ?? false, look.id)
            for s in look.blocks { XCTAssertTrue(s.block.styles.contains(s.style), "\(look.id) \(s.block.id)") }
        }
    }

    func testLooksCanBeToldApart() {
        // No two looks share order, styles and drawing all at once.
        let keys = HomeLook.allCases.map { l in
            l.blocks.filter(\.on).map { "\($0.block.id)/\($0.style)" }.joined(separator: ",") + "|\(l.surface)|\(l.radius)"
        }
        XCTAssertEqual(Set(keys).count, keys.count)
        XCTAssertEqual(HomeLayout.default.look.id, "overview")
    }

    func testNothingStoredStartsOnOverviewOrRingsForRingUsers() {
        XCTAssertEqual(HomeLayout.read(nil).look, .overview)
        XCTAssertEqual(HomeLayout.read("", legacyStyle: "simple").look, .overview)
        XCTAssertEqual(HomeLayout.read(nil, legacyStyle: "minimal").look, .overview)
        XCTAssertEqual(HomeLayout.read(nil, legacyStyle: "ring").look, .rings)
        XCTAssertEqual(HomeLayout.read(nil, legacyStyle: "ring").blocks, HomeLook.rings.blocks)
        // Once a layout is stored the old style no longer matters.
        XCTAssertEqual(HomeLayout.read(HomeLayout.of(.focus).toJson(), legacyStyle: "ring").look, .focus)
    }

    func testJsonRoundTrips() {
        let l = HomeLayout.of(.console, accent: .violet)
            .move(.notes, by: -3).toggle(.summary, on: false).withStyle(.devices, HomeStyle.batteries)
        let json = l.toJson()
        XCTAssertTrue(json.hasPrefix("{\"v\":1,\"look\":\"console\",\"accent\":\"violet\",\"blocks\":[{\"id\":\"header\",\"on\":true,\"style\":\"compact\"}"), json)
        XCTAssertEqual(HomeLayout.read(json), l)
    }

    func testBrokenValuesGiveTheDefault() {
        for v in ["{", "[]", "42", "{\"look\":\"spaceship\"}", "{\"v\":1}", "null"] {
            XCTAssertEqual(HomeLayout.read(v), HomeLayout.default, v)
        }
    }

    func testUnknownSectionsAndStylesAreDroppedMissingOnesComeBackInPlace() {
        let json = """
        {"v":7,"look":"overview","accent":"neon","blocks":[
            {"id":"header","on":false,"style":"huge"},
            {"id":"weather","on":true,"style":"card"},
            {"id":"devices","on":true,"style":"rings"},
            {"id":"pc","on":false,"style":"sideways"},
            {"id":"devices","on":false,"style":"list"},
            {"id":"needs","style":"cards"},
            {"id":"notes","on":"yes"}
        ]}
        """
        let l = HomeLayout.read(json)
        XCTAssertEqual(l.accent, .mint) // unknown accent
        let header = l.setting(.header)
        XCTAssertTrue(header.on); XCTAssertEqual(header.style, HomeStyle.title) // always on; unknown style = the look's
        XCTAssertEqual(l.style(.devices), HomeStyle.rings) // the first copy wins
        XCTAssertFalse(l.on(.pc)); XCTAssertEqual(l.style(.pc), HomeStyle.card)
        XCTAssertTrue(l.on(.needs)); XCTAssertTrue(l.on(.notes)) // missing / unreadable switch = the look's
        // Each missing one goes after the nearest section before it in Overview: Summary after the greeting,
        // Shortcuts after Pc, Agents after Devices.
        XCTAssertEqual(ids(l), ["header", "summary", "devices", "agents", "pc", "shortcuts", "needs", "notes"])
    }

    func testGreetingStaysFirstAndOn() {
        let l = HomeLayout.default
        XCTAssertEqual(l.toggle(.header, on: false), l)
        XCTAssertEqual(l.move(.header, by: 3), l)
        XCTAssertEqual(ids(l.move(.summary, by: -1)).first, "header")
        XCTAssertEqual(l.moveTo(0, 4), l)
        XCTAssertEqual(ids(l.moveTo(5, 0)).first, "header")
        // A stored list with the greeting elsewhere is put back in order.
        let json = """
        {"v":1,"look":"focus","blocks":[{"id":"pc","on":true,"style":"card"},{"id":"header","on":true,"style":"compact"}]}
        """
        let r = HomeLayout.read(json)
        XCTAssertEqual(ids(r).first, "header")
        XCTAssertEqual(r.style(.header), HomeStyle.compact)
    }

    func testEditsMoveToggleAndRestyle() {
        let l = HomeLayout.default
        XCTAssertEqual(ids(l), ["header", "summary", "needs", "pc", "shortcuts", "devices", "agents", "notes"])
        XCTAssertEqual(ids(l.move(.devices, by: -1)), ["header", "summary", "needs", "pc", "devices", "shortcuts", "agents", "notes"])
        XCTAssertEqual(l.move(.notes, by: 1), l) // already last
        XCTAssertEqual(ids(l.moveTo(5, 1)), ["header", "devices", "summary", "needs", "pc", "shortcuts", "agents", "notes"])
        XCTAssertFalse(l.toggle(.agents, on: false).on(.agents))
        XCTAssertEqual(l.withStyle(.devices, HomeStyle.cards).style(.devices), HomeStyle.cards)
        XCTAssertEqual(l.withStyle(.devices, HomeStyle.chips), l) // not one of its styles
    }

    func testCustomisedAndPickingALook() {
        let l = HomeLayout.of(.board, accent: .pink)
        XCTAssertFalse(l.customised)
        XCTAssertFalse(l.withAccent(.blue).customised) // the accent isn't the arrangement
        let changed = l.toggle(.notes, on: false)
        XCTAssertTrue(changed.customised)
        XCTAssertEqual(changed.reset(), l)
        let focus = changed.withLook(.focus)
        XCTAssertEqual(focus.look, .focus); XCTAssertEqual(focus.accent, .pink); XCTAssertFalse(focus.customised)
    }

    func testBoardPutsAgentsAndNotesSideBySide() {
        let shown: [HomeBlock] = [.summary, .agents, .notes, .devices]
        XCTAssertEqual(HomeLayout.rows(shown, board: true).map(\.count), [1, 2, 1])
        XCTAssertEqual(HomeLayout.rows(shown, board: false).map(\.count), [1, 1, 1, 1])
        // Apart, or only one of them: full width.
        XCTAssertEqual(HomeLayout.rows([.agents, .pc, .notes], board: true).map(\.count), [1, 1, 1])
        XCTAssertEqual(HomeLayout.rows([.notes], board: true).map(\.count), [1])
    }
}
