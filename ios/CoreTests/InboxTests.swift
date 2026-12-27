// SPDX-License-Identifier: GPL-3.0-or-later
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class InboxTests: XCTestCase {
    private let now = Date(timeIntervalSince1970: 1_800_000_000) // 2027-01-15 08:00 UTC
    private let day: TimeInterval = 86400
    private var utc: Calendar = {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "UTC")!
        return c
    }()

    private func text(_ id: String, _ body: String = "hello", secret: Bool = false, ago: TimeInterval = 0) -> Msg {
        Msg(id: id, type: "clipboard", from: "pc-a", fromName: "Studio PC", to: "ios-1", time: IDs.iso(now.addingTimeInterval(-ago)),
            body: MsgBody(text: body, sensitive: secret))
    }

    private func share(_ id: String, size: Int64 = 10, batch: String? = nil, count: Int? = nil, total: Int64? = nil, from: String = "pc-a") -> IncomingShare {
        IncomingShare(id: id, from: "Studio PC", fromId: from, name: "\(id).txt", size: size, fileId: "0123456789abcdef", via: "pc-a",
                      folder: batch == nil ? nil : "Photos", rel: batch == nil ? nil : "Photos/\(id).txt", batch: batch, count: count, total: total)
    }

    private func fileMsg(_ id: String, batch: String? = nil) -> Msg {
        Msg(id: id, type: "share", from: "pc-a", fromName: "Studio PC", to: "ios-1", time: IDs.iso(now),
            body: MsgBody(kind: "file", name: "\(id).txt", size: 10, fileId: "0123456789abcdef", via: "pc-a",
                          folder: batch.map { _ in "Photos" }, rel: batch.map { _ in "\(id).txt" }, batch: batch))
    }

    private func agent(_ id: String, kind: String = "alert", state: String? = nil, read: Bool? = true, ago: TimeInterval = 0,
                       expiresIn: TimeInterval? = nil, pc: String = "pc-a") -> AgentItem {
        AgentItem(msg: AgentMsg(id: id, kind: kind, title: id, options: ["Yes", "No"], state: state,
                                expires: expiresIn.map { IDs.iso(now.addingTimeInterval($0)) },
                                created: IDs.iso(now.addingTimeInterval(-ago)), read: read), agentId: pc, agentName: "Studio PC")
    }

    private func restarted(_ s: InboxState, at: Date? = nil) throws -> InboxState {
        InboxState(history: InboxHistory(stored: try s.history.data(), now: at ?? now))
    }

    // MARK: history

    func testHistoryKeepsReadStateOverARestart() throws {
        var s = InboxState()
        s.apply([text("a"), text("b")], now: now)
        s.history.setRead("a")
        let back = try restarted(s)
        XCTAssertEqual(back.received.map(\.id), ["b", "a"])
        XCTAssertEqual(back.received.map(\.read), [false, true])
        XCTAssertEqual(back.received[0].fromId, "pc-a")
        XCTAssertNil(back.received[0].source, "the message itself isn't stored")
    }

    func testAnItemSentTwiceShowsOnceAlsoAfterItWasDeleted() throws {
        var s = InboxState()
        s.apply([text("a"), text("a")], now: now)
        XCTAssertEqual(s.received.count, 1)
        s.history.remove("a", now: now)
        s = try restarted(s)
        s.apply([text("a")], now: now)
        XCTAssertTrue(s.received.isEmpty)
    }

    func testRemovingAPCRemovesWhatItSent() throws {
        var s = InboxState()
        s.apply([text("a")], now: now)
        var h = s.history
        h.removeAll(from: "another")
        XCTAssertEqual(h.items.count, 1)
        h.removeAll(from: "pc-a")
        XCTAssertTrue(h.items.isEmpty)
        XCTAssertTrue(h.has("a"), "it doesn't come back through another PC")
    }

    func testASecretIsNeverWritten() throws {
        var s = InboxState()
        s.apply([text("code", "493021", secret: true), text("plain")], now: now)
        XCTAssertEqual(s.received.count, 2)
        let written = String(decoding: try s.history.data(), as: UTF8.self)
        XCTAssertFalse(written.contains("493021"))
        XCTAssertFalse(written.contains("\"code\""), "nor its id, so another PC can still deliver it")

        var again = try restarted(s)
        XCTAssertEqual(again.received.map(\.id), ["plain"])
        again.apply([text("code", "493021", secret: true)], now: now)
        XCTAssertEqual(again.received.first?.id, "code")
        again.history.remove("code", now: now) // copied
        again = try restarted(again)
        again.apply([text("code", "493021", secret: true)], now: now)
        XCTAssertEqual(again.received.map(\.id), ["plain"])

        s.history.trim(now.addingTimeInterval(day))
        XCTAssertEqual(s.received.map(\.id), ["plain"], "a code is gone the next day")
    }

    func testItemsExpireAfter30Days() throws {
        var s = InboxState()
        s.apply([text("old", ago: 2 * day), text("new")], now: now)
        XCTAssertEqual(try restarted(s, at: now.addingTimeInterval(28 * day - 1)).received.map(\.id), ["new", "old"])
        XCTAssertEqual(try restarted(s, at: now.addingTimeInterval(28 * day)).received.map(\.id), ["new"])
        XCTAssertTrue(try restarted(s, at: now.addingTimeInterval(30 * day)).received.isEmpty)
    }

    func testCountAndSizeAreLimited() {
        var s = InboxState()
        s.apply((0..<(InboxHistory.maxItems + 5)).map { text("m\($0)") }, now: now)
        XCTAssertEqual(s.received.count, InboxHistory.maxItems)
        XCTAssertEqual(s.received.first?.id, "m\(InboxHistory.maxItems + 4)", "the oldest go")

        var big = InboxState()
        let half = String(repeating: "x", count: InboxHistory.maxBytes / 2)
        big.apply([text("1", half), text("2", half), text("3", "small")], now: now)
        XCTAssertEqual(big.received.map(\.id), ["3", "2"])
        big.apply([text("4", half + half + half)], now: now)
        XCTAssertEqual(big.received.map(\.id), ["4"], "the newest always shows")
    }

    /// What the version before wrote: a plain list, without read state or senders.
    func testTheListBeforeHistoryIsTakenOver() {
        let old = #"[{"id":"a","kind":"link","from":"Studio PC","title":"Trip","text":"https://example.com","sensitive":false,"time":\#(now.timeIntervalSinceReferenceDate)}]"#
        let h = InboxHistory(stored: Data(old.utf8), now: now)
        XCTAssertEqual(h.items.map(\.id), ["a"])
        XCTAssertEqual(h.items.map(\.read), [false])
        XCTAssertTrue(h.has("a"))
    }

    func testOneUnreadableEntryDoesNotDropTheRest() {
        let t = now.timeIntervalSinceReferenceDate
        let good = #"{"id":"a","kind":"text","from":"A","title":"Text","text":"x","sensitive":false,"time":\#(t),"read":true}"#
        let bad = #"{"id":"b","kind":"hologram","from":"A","title":"Text","text":"x","sensitive":false,"time":\#(t)}"#
        for json in ["[\(bad),7,\(good)]", #"{"version":2,"items":[\#(bad),null,\#(good)],"known":{"gone":\#(Int(now.timeIntervalSince1970))}}"#] {
            XCTAssertEqual(InboxHistory(stored: Data(json.utf8), now: now).items.map(\.id), ["a"], json)
        }
        XCTAssertEqual(InboxHistory(stored: Data(#"{"version":2,"items":[\#(good)],"known":3}"#.utf8), now: now).items.count, 1)
        XCTAssertTrue(InboxHistory(stored: Data("not json".utf8), now: now).items.isEmpty)
    }

    func testAListReadLateJoinsWhatArrivedMeanwhile() throws {
        var before = InboxState()
        before.apply([text("a"), text("b")], now: now)
        let stored = InboxHistory(stored: try before.history.data(), now: now)
        var s = InboxState()
        s.apply([text("c"), text("b")], now: now)
        s.history.remove("b", now: now)
        s.history.merge(stored, now: now)
        XCTAssertEqual(s.received.map(\.id), ["c", "a"], "what was deleted meanwhile stays deleted")
    }

    // MARK: files

    func testAFolderSendIsOneItem() throws {
        var h = InboxHistory()
        h.saved(share("f1", batch: "b1"), path: "Photos (1)/f1.txt", now: now)
        h.saved(share("f2", size: 30, batch: "b1"), path: "Photos (1)/f2.txt", now: now)
        h.saved(share("single"), path: "single (2).txt", now: now)
        XCTAssertEqual(h.items.map(\.title), ["single (2).txt", "Photos (1)"], "called what Files calls them")
        XCTAssertEqual(h.items[1].file, SavedFile(path: "Photos (1)", size: 40, via: "pc-a", files: 2))
        h.remove(h.items[1].id, now: now)
        h.saved(share("f3", batch: "b1"), path: "Photos (1)/f3.txt", now: now)
        XCTAssertEqual(h.items.count, 1, "deleted while its last files were coming")
    }

    func testFilesAreFetchedOnceAndARefusedFolderStaysAway() throws {
        var s = InboxState()
        s.apply([fileMsg("f1"), fileMsg("f2", batch: "0123456789abcdef")], now: now)
        XCTAssertEqual(s.files.map(\.id), ["f1", "f2"])
        s.history.refuse("0123456789abcdef", now: now)
        s = try restarted(s)
        s.apply([fileMsg("f1"), fileMsg("f3", batch: "0123456789abcdef"), fileMsg("f4", batch: "fedcba9876543210")], now: now)
        XCTAssertEqual(s.files.map(\.id), ["f4"])
    }

    func testAFolderStillComingIsOneRowWithWhatIsSaved() {
        var h = InboxHistory()
        h.saved(share("f1", size: 50, batch: "b1"), path: "Photos/f1.txt", now: now)
        func file(_ id: String, _ state: ArrivingFile.State, done: Int64 = 0, batch: String? = "b1") -> ArrivingFile {
            ArrivingFile(share: share(id, size: 25, batch: batch, count: 3, total: 100), pcName: "Studio PC", state: state, done: done, at: now)
        }
        var list = InboxList(received: h.items, files: [file("f2", .running, done: 25), file("f3", .queued), file("x", .failed("no"), batch: nil)],
                             agents: [], now: now, calendar: utc)
        XCTAssertEqual(list.entries.count, 2)
        guard case .arriving(let a)? = list.entries.first(where: { $0.id == "received/folder:b1" }) else { return XCTFail("no folder row") }
        XCTAssertEqual(a.title, "Photos")
        XCTAssertEqual(a.state, .running)
        XCTAssertEqual(a.fraction, 0.75)
        XCTAssertEqual([a.savedCount, a.count], [1, 3])
        XCTAssertFalse(a.needsUser)
        XCTAssertEqual(list.unread, 1, "only the file that failed")

        list = InboxList(received: h.items, files: [file("f2", .failed("gone")), file("f3", .waiting)], agents: [], now: now, calendar: utc)
        guard case .arriving(let w)? = list.entries.first else { return XCTFail("no row") }
        XCTAssertEqual(w.state, .waiting, "Save comes before trying the failed one again")
        XCTAssertEqual(w.failed, 1)
    }

    // MARK: the list

    func testOpenQuestionsComeFirstThenTheRestByDay() {
        var s = InboxState()
        s.apply([text("yesterday", ago: day), text("today", ago: 60)], now: now)
        let agents = [agent("report", kind: "report", ago: 3600), agent("ask", kind: "question", state: "open", read: false, ago: 2 * day),
                      agent("ranout", kind: "question", state: "open", ago: 3 * day, expiresIn: -5)]
        let list = InboxList(received: s.received, files: [], agents: agents, now: now, calendar: utc)
        XCTAssertEqual(list.questions.map(\.msg.id), ["ask"])
        XCTAssertEqual(list.days.map(\.label), ["Today", "Yesterday", "Tuesday, 12 January"])
        XCTAssertEqual(list.days.map { $0.entries.map(\.id) },
                       [["received/today", "agent/pc-a/report"], ["received/yesterday"], ["agent/pc-a/ranout"]])
        XCTAssertEqual(list.unread, 3, "two texts and the open question, which counts once")
    }

    func testFilterAndPC() {
        var s = InboxState()
        s.apply([text("clip")], now: now)
        s.history.saved(share("own"), path: "own.txt", now: now)
        s.history.saved(share("phone", from: "android-1"), path: "phone.txt", now: now)
        let agents = [agent("a"), agent("b", pc: "pc-b"), agent("q", kind: "question", state: "open", pc: "pc-b")]
        func ids(_ f: InboxFilter, pc: String? = nil) -> Set<String> {
            let l = InboxList(received: s.received, files: [], agents: agents, filter: f, pc: pc, now: now, calendar: utc)
            return Set(l.entries.map(\.id) + l.questions.map(\.id))
        }
        XCTAssertEqual(ids(.files), ["received/own", "received/phone"])
        XCTAssertEqual(ids(.text), ["received/clip"])
        XCTAssertEqual(ids(.agents), ["agent/pc-a/a", "agent/pc-b/b", "pc-b/q"])
        XCTAssertEqual(ids(.everything, pc: "pc-a"), ["received/clip", "received/own", "received/phone", "agent/pc-a/a"],
                       "a phone's file came through this PC")
        XCTAssertEqual(ids(.everything, pc: "pc-b"), ["agent/pc-b/b", "pc-b/q"])
    }

    func testAnswersStandInTheListOnlyWhenTheTitleSaysItAll() {
        var m = agent("q", kind: "question", state: "open").msg
        XCTAssertTrue(m.answersInList(now))
        m.review = true
        XCTAssertFalse(m.answersInList(now))
        m.review = false
        m.command = "rm -r build"
        XCTAssertFalse(m.answersInList(now))
        m.command = nil
        m.options = nil
        XCTAssertFalse(m.answersInList(now), "a written answer needs its page")
        m.options = ["Yes"]
        m.expires = IDs.iso(now.addingTimeInterval(-1))
        XCTAssertFalse(m.answersInList(now))
        XCTAssertEqual(m.outcome(now), "Expired")
    }

    func testPCsWhoseQuestionsMayBeMissing() {
        let pcs = ["a", "b", "c"].map { PairedAgent(id: $0, name: $0.uppercased(), host: "", port: 1) }
        let gaps = AgentGaps.list(pcs, refused: ["b": "Not allowed."], unreached: ["a", "b"])
        XCTAssertEqual(gaps.map(\.id), ["a", "b"])
        XCTAssertTrue(gaps[1].text.contains("Not allowed."))
    }
}
