// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// Meetings on the iPhone (Core/Meetings.swift, MEET): the same made-up vault as Android's MeetingsTest, the same
/// answers: order, a row with its folder, a folder without notes, notes still being written, early notes.md, days,
/// search, and "hidden means gone".
final class MeetingsTests: XCTestCase {
    private static let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent()

    private let day: Int64 = 24 * 60 * 60 * 1000
    private let now: Int64 = 1_796_839_200_000 // 2026-12-09 18:00 UTC

    private func note(_ p: String, _ title: String? = nil, _ mtime: Int64? = nil) -> VaultEntry {
        VaultEntry(path: p, kind: "note", size: 100, mtime: mtime ?? now - 2 * day, title: title, tags: nil)
    }
    private func file(_ p: String, _ mtime: Int64? = nil) -> VaultEntry {
        VaultEntry(path: p, kind: "file", size: 100, mtime: mtime ?? now - 2 * day, title: nil, tags: nil)
    }
    private func folder(_ p: String, _ mtime: Int64? = nil) -> VaultEntry {
        VaultEntry(path: p, kind: "folder", size: 0, mtime: mtime ?? now - 2 * day, title: nil, tags: nil)
    }

    private var tree: [VaultEntry] {
        [
            folder("Meetings"),
            file("Meetings/_database.json"),
            note("Meetings/2026-12-09 — Pricing review.md", "Pricing review", now - 3 * day),
            folder("Meetings/2026-12-09 — Pricing review"),
            note("Meetings/2026-12-09 — Pricing review/transcript.md", "transcript"),
            folder("Meetings/2026-12-09 — Pricing review/shots"),
            file("Meetings/2026-12-09 — Pricing review/shots/0002.jpg"),
            file("Meetings/2026-12-09 — Pricing review/shots/0001.jpg"),
            file("Meetings/2026-12-09 — Pricing review/shots/notes.txt"),
            file("Meetings/2026-12-09 — Pricing review/audio-me.wav"),
            folder("Meetings/2026-12-01 09-30 Zoom call"),
            note("Meetings/2026-12-01 09-30 Zoom call/transcript.md", "transcript", now - 8 * day),
            folder("Meetings/2026-12-09 17-10 Teams call", now - 10 * 60 * 1000),
            note("Meetings/2026-12-09 17-10 Teams call/transcript.md", "transcript", now - 10 * 60 * 1000),
            folder("Meetings/2026-11-20 11-17 Meeting"),
            note("Meetings/2026-11-20 11-17 Meeting/notes.md", "Meeting, 20 November 2026 11:17"),
            note("Meetings/2026-12-08 — Zoom call 16-45.md", "2026-12-08 — Zoom call 16-45"),
            note("Meetings/Kick-off with Dana.md", "Kick-off with Dana", now - 30 * day),
            note("Inbox/2026-12-09.md"),
            folder("Meetings/.trash"),
        ]
    }
    private var props: [String: Meetings.Props] {
        [
            "Meetings/2026-12-09 — Pricing review.md": Meetings.props([
                "date": .string("2026-12-09T14:05"), "with": .array([.string("Alex"), .string("Sam")]),
                "summary": .string("We agreed on the new prices.\nMore."),
            ]),
            "Meetings/Kick-off with Dana.md": Meetings.props(["date": .string("2026-11-02"), "with": .array([.string("Dana")])]),
        ]
    }
    private func list() -> [Meetings.Meeting] { Meetings.list(tree, props: props, now: now) }

    func testEveryMeetingNewestFirst() {
        XCTAssertEqual(list().map(\.title), ["Teams call", "Pricing review", "Zoom call", "Zoom call", "Meeting", "Kick-off with Dana"])
        XCTAssertEqual(list()[2].day, "2026-12-08")
        XCTAssertEqual(list()[2].time, "16:45")
        XCTAssertEqual(list()[3].time, "09:30")
    }

    func testARowWithItsFolder() throws {
        let m = try XCTUnwrap(list().first { $0.title == "Pricing review" })
        XCTAssertEqual(m.id, "Meetings/2026-12-09 — Pricing review")
        XCTAssertEqual(m.notes, "Meetings/2026-12-09 — Pricing review.md")
        XCTAssertEqual(m.transcript, "Meetings/2026-12-09 — Pricing review/transcript.md")
        XCTAssertEqual(m.pictures, ["Meetings/2026-12-09 — Pricing review/shots/0001.jpg", "Meetings/2026-12-09 — Pricing review/shots/0002.jpg"])
        XCTAssertEqual(m.sounds, ["Meetings/2026-12-09 — Pricing review/audio-me.wav"])
        XCTAssertEqual(m.with, ["Alex", "Sam"])
        XCTAssertEqual(m.time, "14:05")
        XCTAssertEqual(m.state, .notes)
        XCTAssertEqual(Meetings.firstLine(m.summary), "We agreed on the new prices.")
    }

    func testWithoutNotesTheFilesSayWhy() throws {
        let old = try XCTUnwrap(list().first { $0.id == "Meetings/2026-12-01 09-30 Zoom call" })
        XCTAssertNil(old.notes)
        XCTAssertEqual(Meetings.stateText(old.state), "No notes yet")
        let fresh = try XCTUnwrap(list().first { $0.id == "Meetings/2026-12-09 17-10 Teams call" })
        XCTAssertEqual(Meetings.stateText(fresh.state), "Notes are being written")
        XCTAssertNil(Meetings.stateText(.notes))
    }

    func testEarlyNotesAndHandWrittenRows() throws {
        let early = try XCTUnwrap(list().first { $0.id == "Meetings/2026-11-20 11-17 Meeting" })
        XCTAssertEqual(early.notes, "Meetings/2026-11-20 11-17 Meeting/notes.md")
        XCTAssertEqual(early.title, "Meeting")
        let dana = try XCTUnwrap(list().first { $0.title == "Kick-off with Dana" })
        XCTAssertEqual(dana.id, "Meetings/Kick-off with Dana.md")
        XCTAssertNil(dana.folder)
        XCTAssertEqual(dana.day, "2026-11-02")
    }

    func testNoMeetingsFolderNoMeetings() {
        XCTAssertEqual(Meetings.list([note("Inbox/a.md"), note("Notes about Meetings.md")], props: [:], now: now), [])
    }

    func testByDayAndSearch() {
        XCTAssertEqual(Meetings.byDay(list(), today: "2026-12-09").map(\.label),
                       ["Today", "Yesterday", "Tuesday, 1 December", "Friday, 20 November", "Monday, 2 November"])
        XCTAssertEqual(Meetings.dayLabel("2025-12-03", today: "2026-12-09"), "3 December 2025")
        XCTAssertEqual(Meetings.search(list(), "sam PRICES").map(\.title), ["Pricing review"])
        XCTAssertEqual(Meetings.search(list(), "dana").map(\.title), ["Kick-off with Dana"])
        XCTAssertEqual(Meetings.search(list(), "  "), list())
    }

    func testDatesAndNames() {
        XCTAssertEqual(Meetings.parseDate("2026-12-09T10:30"), DateComponents(year: 2026, month: 12, day: 9, hour: 10, minute: 30))
        XCTAssertEqual(Meetings.parseDate("\"2026-12-09\""), DateComponents(year: 2026, month: 12, day: 9))
        XCTAssertNil(Meetings.parseDate("soon"))
        let a = Meetings.parseName("2026-12-09 14-05 Zoom call 2")
        XCTAssertEqual(a.0?.hour, 14)
        XCTAssertEqual(a.1, "Zoom call 2")
        let b = Meetings.parseName("2026-12-09 — Meeting 16-45")
        XCTAssertEqual(b.0?.minute, 45)
        XCTAssertEqual(b.1, "Meeting")
        XCTAssertNil(Meetings.parseName("Weekly sync").0)
    }

    // Hidden means gone: the switch off (or Notes off) offers nothing and opens nothing.
    func testOfferedOnlyWithTheSwitchAndSomethingToShow() {
        XCTAssertTrue(Meetings.offered(meetingsOn: true, notesOn: true, hasMeetings: true, pcRecords: false))
        XCTAssertTrue(Meetings.offered(meetingsOn: true, notesOn: true, hasMeetings: false, pcRecords: true))
        XCTAssertFalse(Meetings.offered(meetingsOn: true, notesOn: true, hasMeetings: false, pcRecords: false))
        XCTAssertFalse(Meetings.offered(meetingsOn: false, notesOn: true, hasMeetings: true, pcRecords: true))
        XCTAssertFalse(Meetings.offered(meetingsOn: true, notesOn: false, hasMeetings: true, pcRecords: true))
        XCTAssertFalse(Meetings.canOpen(meetingsOn: false, notesOn: true))
        XCTAssertTrue(Meetings.canOpen(meetingsOn: true, notesOn: true))
        let suite = "meetings-tests-\(UUID().uuidString)"
        let saved = OrbitOff.store
        OrbitOff.store = UserDefaults(suiteName: suite)!
        defer { OrbitOff.store.removePersistentDomain(forName: suite); OrbitOff.store = saved }
        XCTAssertTrue(Features.isOn("meetings"))
        Features.set("meetings", on: false)
        XCTAssertFalse(Features.isOn("meetings"), "Meetings is a switch of its own on the iPhone")
    }

    func testAPCThatRecords() {
        XCTAssertTrue(Meetings.records([Device(id: "pc", name: "PC", kind: "pc", os: "windows", agent: true)]))
        XCTAssertTrue(Meetings.records([Device(id: "mac", name: "Mac", kind: "pc", os: "darwin", agent: true)]))
        XCTAssertFalse(Meetings.records([Device(id: "nas", name: "NAS", kind: "pc", os: "linux", agent: true)]))
    }

    func testTheIPhoneHasTheSwitch() throws {
        let data = try Data(contentsOf: Self.root.appendingPathComponent("agent/web/ui/src/lib/shared/features.json"))
        let f = try XCTUnwrap(Features.parse(data).first { $0.id == "meetings" })
        XCTAssertEqual(f.name, "Meetings")
        XCTAssertTrue(f.line.hasPrefix("Read your meeting notes"))
        XCTAssertTrue(Features.rows.contains { $0.id == "meetings" && $0.isNew })
    }
}
