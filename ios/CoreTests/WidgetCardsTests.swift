// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class WidgetCardsTests: XCTestCase {
    private func devices(_ json: String) throws -> [Device] { try JSONDecoder().decode([Device].self, from: Data(json.utf8)) }

    func testMostUrgentFirst() throws {
        let list = try devices(#"""
        [{"id":"me","name":"iPhone","kind":"phone","online":true,"battery":{"level":3}},
         {"id":"a","name":"Desk","agent":true,"online":true,"media":{"title":"Trees","artist":"Ana","state":"playing"}},
         {"id":"b","name":"Laptop","agent":true,"online":true,"battery":{"level":12},"pending":{"action":"shutdown"}},
         {"id":"c","name":"Server","agent":true,"online":false,"battery":{"level":5}},
         {"id":"d","name":"Tablet","online":true,"battery":{"level":60,"charging":true}},
         {"id":"e","name":"Mouse","parentId":"a","source":"accessory","online":true,"connected":false,"battery":{"level":4}},
         {"id":"f","name":"Hidden","agent":true,"online":true,"hidden":true,"battery":{"level":4}}]
        """#)
        let cards = WidgetCards.cards(list, phoneId: "me")
        // Neither this iPhone, a hidden device, nor the stale battery of something that isn't here.
        XCTAssertEqual(cards.map(\.title), ["Laptop", "Laptop 12%", "Trees · Ana", "Tablet 60%", "Server", "3 of 4 online"])
        XCTAssertEqual(cards[1].tone, .low)
        XCTAssertFalse(WidgetCards.cards(list, phoneId: "me", media: false).contains { $0.title.hasPrefix("Trees") })
        XCTAssertEqual(WidgetCards.cards([], phoneId: "me").map(\.title), ["0 of 0 online"])
    }

    func testPagesStartOverAndNeverRepeatACard() {
        let cards = ["a", "b", "c"].map { WidgetCard(symbol: "", title: $0) }
        XCTAssertEqual(WidgetCards.page(cards, 2, count: 2).map(\.title), ["c", "a"])
        XCTAssertEqual(WidgetCards.page(cards, 7, count: 5).map(\.title), ["b", "c", "a"])
        XCTAssertEqual(WidgetCards.page([], 4, count: 3), [])
        let now = Date(timeIntervalSince1970: 1000)
        let turns = WidgetCards.turns(after: now, count: 2)
        XCTAssertEqual(turns.map(\.timeIntervalSince1970), [1200, 1500])
        XCTAssertEqual(WidgetCards.page(at: turns[0], offset: 0), WidgetCards.page(at: now, offset: 1))
    }

    func testPlayerAndWhatCanRing() throws {
        let list = try devices(#"""
        [{"id":"me","name":"iPhone","online":true,"actions":["ring"]},
         {"id":"a","name":"Desk","agent":true,"online":true,"actions":["ring"],"media":{"title":"Paused","state":"paused"}},
         {"id":"b","name":"Laptop","agent":true,"online":true,"actions":["lock"],"media":{"title":"Trees","state":"playing"}},
         {"id":"c","name":"Not paired","agent":true,"online":true,"actions":["ring"],"media":{"title":"X","state":"playing"}},
         {"id":"d","name":"Old phone","online":false,"actions":["ring"]},
         {"id":"e","name":"Earbuds","source":"accessory","online":true,"connected":true,"actions":["ring"]}]
        """#)
        XCTAssertEqual(WidgetCards.player(list, paired: ["a", "b"])?.id, "b")
        XCTAssertEqual(WidgetCards.player(list, paired: ["a"])?.id, "a")
        XCTAssertEqual(WidgetCards.ringable(list, paired: ["a", "b"], phoneId: "me").map(\.id), ["a", "e"])
    }

    func testSongSpan() throws {
        let heard = Date(timeIntervalSince1970: 10_000)
        func song(_ state: String, at: Date) -> Media {
            var m = Media()
            (m.state, m.positionMs, m.durationMs, m.at) = (state, 60_000, 200_000, IDs.iso(at))
            return m
        }
        let playing = song("playing", at: heard.addingTimeInterval(-10))
        XCTAssertEqual(SongSpan(playing, heard: heard)?.start, heard.addingTimeInterval(-70))
        XCTAssertEqual(SongSpan(playing, heard: heard)?.end, heard.addingTimeInterval(130))
        // A PC whose clock is ahead, and a pause: the position is the one it sent.
        XCTAssertEqual(SongSpan(song("playing", at: heard.addingTimeInterval(500)), heard: heard)?.start, heard.addingTimeInterval(-60))
        XCTAssertEqual(SongSpan(song("paused", at: heard.addingTimeInterval(-500)), heard: heard)?.start, heard.addingTimeInterval(-60))
        XCTAssertNil(SongSpan(Media(), heard: heard))

        XCTAssertEqual(SongSpan.reload(playing, heard: heard, now: heard), heard.addingTimeInterval(133))
        XCTAssertEqual(SongSpan.reload(playing, heard: heard, now: heard.addingTimeInterval(125)), heard.addingTimeInterval(245))
        XCTAssertEqual(SongSpan.reload(nil, heard: heard, now: heard), heard.addingTimeInterval(900))
    }

    func testMainPCAndBatteries() throws {
        let list = try devices(#"""
        [{"id":"a","name":"Desk","agent":true,"online":false,"battery":{"level":50}},
         {"id":"e","name":"Mouse","parentId":"b","source":"accessory","online":true,"connected":true,"battery":{"level":40}},
         {"id":"x","name":"Pad","parentId":"b","source":"accessory","online":true,"connected":false,"battery":{"level":40}},
         {"id":"k","name":"Keyboard","parentId":"a","source":"accessory","online":true,"connected":true},
         {"id":"b","name":"Laptop","agent":true,"online":true,"battery":{"level":70}},
         {"id":"me","name":"iPhone","online":true,"battery":{"level":1}}]
        """#)
        XCTAssertEqual(WidgetCards.mainPC(list, paired: ["a", "b"]), "b")
        XCTAssertEqual(WidgetCards.mainPC(list, paired: ["a"]), "a")
        XCTAssertNil(WidgetCards.mainPC(list, paired: []))
        let phone = Device(id: "me", name: "iPhone", battery: Battery(level: 90))
        // This iPhone's own reading, not the one a PC kept; nothing that isn't here.
        XCTAssertEqual(WidgetCards.batteries(list, phone: phone).map(\.id), ["me", "b", "e"])
        XCTAssertEqual(WidgetCards.batteries(list, phone: phone).first?.battery?.level, 90)
        XCTAssertEqual(WidgetCards.accessories(list, of: nil).map(\.id), ["e", "k", "x"])
        XCTAssertEqual(WidgetCards.accessories(list, of: "b").map(\.id), ["e", "x"])
    }

    func testButtonsOfAWidget() throws {
        var pc = Device(id: "a", name: "Desk", agent: true, online: true, actions: ["lock", "sleep", "screen_off", "restart", "shutdown", "wake", "coding_on", "coding_off"])
        XCTAssertEqual(WidgetCards.power(pc, count: 4), ["lock", "sleep", "restart", "shutdown"])
        XCTAssertEqual(WidgetCards.power(pc, count: 6), ["lock", "sleep", "screen_off", "restart", "shutdown"])
        pc.codingMode = CodingMode(on: true)
        XCTAssertEqual(WidgetCards.power(pc, count: 6).last, "coding_off")
        XCTAssertEqual(WidgetCards.power(pc, count: 4), ["lock", "sleep", "restart", "shutdown"])
        XCTAssertEqual(WidgetCards.primary(pc, paired: true), "lock")
        XCTAssertNil(WidgetCards.primary(pc, paired: false))
        pc.primary = "shutdown"
        XCTAssertEqual(WidgetCards.primary(pc, paired: true), "lock", "a widget's row never powers a PC off")
        pc.primary = "sleep"
        XCTAssertEqual(WidgetCards.primary(pc, paired: true), "sleep")
        pc.volume = Volume(level: 45, muted: false)
        XCTAssertEqual(WidgetCards.facts(pc), "Coding, volume 45%")
        pc.online = false
        XCTAssertEqual(WidgetCards.primary(pc, paired: false), "wake")
        XCTAssertEqual(WidgetCards.power(pc, count: 4), ["wake"])
        XCTAssertEqual(WidgetCards.facts(pc), "Offline")
        XCTAssertEqual(WidgetCards.primary(Device(id: "p", name: "Phone", online: true, actions: ["ring"]), paired: false), "ring")
    }
}
