// SPDX-License-Identifier: GPL-3.0-or-later
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class SearchTests: XCTestCase {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)

    private func pc(_ id: String, _ name: String, online: Bool = true, actions: [String] = ["lock", "sleep", "shutdown", "wake", "volume_up"]) -> Device {
        Device(id: id, name: name, kind: "pc", os: "windows", agent: true, online: online, actions: actions)
    }

    private func titles(_ q: String, _ items: [SearchItem], recent: [String] = []) -> [String] {
        SearchCatalog.find(q, in: items, recentDevices: recent).flatMap { $0.items.map(\.title) }
    }

    private var pcs: [Device] { [pc("s", "Studio PC"), pc("t", "Travel MacBook"), pc("o", "Office Café", online: false)] }
    private var actions: [SearchItem] { SearchCatalog.actions(pcs) { $0.actions ?? [] } }

    func testActionsByNameAndDevice() {
        XCTAssertEqual(titles("lock", actions), ["Lock Studio PC", "Lock Travel MacBook"], "a PC that is off can't lock")
        XCTAssertEqual(titles("lock studio", actions), ["Lock Studio PC"])
        XCTAssertEqual(titles("studio LOCK", actions), ["Lock Studio PC"], "in any order")
        XCTAssertEqual(titles("wake", actions), ["Wake Office Café"], "only PCs that are off")
        XCTAssertEqual(titles("volume", actions).first, "Volume up on Studio PC")
        XCTAssertEqual(titles("lock kitchen", actions), [], "every word has to match")
        XCTAssertEqual(titles("  ", actions), [])
    }

    func testAccentsPartialWordsAndSpaces() {
        let items = SearchCatalog.devices(pcs)
        XCTAssertEqual(titles("cafe", items), ["Office Café"])
        XCTAssertEqual(titles("ÓFF", items), ["Office Café"])
        XCTAssertEqual(titles("stu", items), ["Studio PC"])
        XCTAssertEqual(titles("book", items), ["Travel MacBook"], "the middle of a word")
        XCTAssertEqual(titles("studiopc", items), ["Studio PC"])
        XCTAssertEqual(titles("k", items), [], "one letter only at the start of a word")
        XCTAssertEqual(Set(titles("windows", items)).count, 3, "words that don't show")
    }

    func testBetterMatchesFirstThenTheDeviceUsedLast() {
        XCTAssertEqual(titles("lock", actions, recent: ["t", "s"]), ["Lock Travel MacBook", "Lock Studio PC"])
        let items = actions + SearchCatalog.devices(pcs)
        XCTAssertEqual(SearchCatalog.find("studio", in: items, recentDevices: []).first?.kind, .device, "its own name before its actions")
        let words = [SearchItem(kind: .setting, target: .setting("1"), title: "Unlocked"), SearchItem(kind: .setting, target: .setting("2"), title: "Locks"),
                     SearchItem(kind: .setting, target: .setting("3"), title: "The lock"), SearchItem(kind: .setting, target: .setting("4"), title: "Other", extra: "lock")]
        XCTAssertEqual(titles("lock", words, recent: []), ["The lock", "Locks", "Other", "Unlocked"])
    }

    func testCatalogNames() {
        let d = pc("s", "Studio PC", actions: ["mute_off", "custom:x"])
        var named = d
        named.customActions = [CustomAction(id: "x", label: "Start backup")]
        XCTAssertEqual(SearchCatalog.actions([named]) { $0.actions ?? [] }.map(\.title), ["Unmute Studio PC", "Start backup on Studio PC"])
    }

    func testSettingsFindAFeatureByWhatIsOnItsPage() {
        let steps = [SetupTour.Step(id: "notifications", name: "Notifications", line: "Hear about it", symbol: "bell", parts: ["push"], kind: .setup, asks: nil)]
        let items = SearchCatalog.settings(steps, isOn: { _ in false })
        XCTAssertEqual(SearchCatalog.find("while closed", in: items, recentDevices: []).first?.items.map(\.target), [.feature("notifications")])
        XCTAssertEqual(items.filter { $0.target == .setting("push") }, [], "one result per page")
        XCTAssertEqual(SearchCatalog.find("paired", in: items, recentDevices: []).first?.items.map(\.target), [.setting("paired-pcs")])
    }

    // MARK: recents

    func testRecentsKeepTheNewestOnceAndOnlyIds() throws {
        var r = SearchRecents()
        r.add(.note("Trips/Porto.md"), now: now)
        r.add(.action(device: "s", action: "lock"), now: now)
        r.add(.scene(pc: "t", id: "movie"), now: now)
        r.add(.action(device: "s", action: "lock"), now: now)
        XCTAssertEqual(r.targets, [.action(device: "s", action: "lock"), .scene(pc: "t", id: "movie"), .note("Trips/Porto.md")])
        XCTAssertEqual(r.devices, ["s", "t"])
        XCTAssertEqual(SearchRecents(stored: try r.data(), now: now), r)
        XCTAssertTrue(SearchRecents(stored: try r.data(), now: now.addingTimeInterval(SearchRecents.keepFor)).targets.isEmpty)
        for i in 0..<100 { r.add(.device("d\(i)"), now: now) }
        XCTAssertEqual(r.targets.count, SearchRecents.keep)
        r.clear()
        XCTAssertTrue(r.targets.isEmpty)
    }

    func testAnUnknownRecentDoesNotDropTheRest() throws {
        var r = SearchRecents()
        r.add(.device("s"), now: now)
        let good = String(decoding: try r.data(), as: UTF8.self).dropFirst()
        let stored = Data(#"[{"target":{"planet":{"_0":"x"}},"at":\#(now.timeIntervalSinceReferenceDate)},\#(good)"#.utf8)
        XCTAssertEqual(SearchRecents(stored: stored, now: now).targets, [.device("s")])
    }

    func testAnOlderAnswerNeverReplacesANewerOne() {
        var r = LatestRequest()
        let first = r.start(), second = r.start()
        XCTAssertFalse(r.isLatest(first))
        XCTAssertTrue(r.isLatest(second))
    }

    // MARK: notes and meetings in one list

    func testNotesAndMeetingsByLastChange() {
        let entries = [VaultEntry(path: "Meetings", kind: "folder"), VaultEntry(path: "Meetings/2027-01-14 — Review.md", kind: "note", mtime: 300),
                       VaultEntry(path: "Meetings/2027-01-14 — Review", kind: "folder", mtime: 100),
                       VaultEntry(path: "Meetings/2027-01-14 — Review/transcript.md", kind: "note", mtime: 200)]
        let meetings = Meetings.list(entries, props: [:], now: 1000)
        let hits = [VaultHit(path: "New.md", mtime: 400), VaultHit(path: "Meetings/2027-01-14 — Review.md", mtime: 300),
                    VaultHit(path: "Meetings/2027-01-14 — Review/transcript.md", mtime: 200), VaultHit(path: "Old.md", mtime: 50)]
        XCTAssertEqual(NotesList.recent(hits, meetings: meetings).map(\.id), ["New.md", "Meetings/2027-01-14 — Review", "Old.md"])
        XCTAssertEqual(NotesList.recent(hits, meetings: meetings, limit: 1).map(\.id), ["New.md"])
        XCTAssertEqual(NotesList.recent(hits, meetings: []).count, 4, "Meetings off: they are notes like any other")
        XCTAssertEqual(NotesList.entries([hits[2], hits[3], hits[1]], meetings: meetings).map(\.id), ["Meetings/2027-01-14 — Review", "Old.md"],
                       "search: in the PC's order, a meeting once")
    }
}
