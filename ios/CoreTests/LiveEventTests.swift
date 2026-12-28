// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class LiveEventTests: XCTestCase {
    func testSplitChunksAndComments() {
        let input = ": keep-alive\r\n\r\nevent: hello\r\ndata: {\"name\":\r\ndata:\"机\"}\r\n\r\nevent:vault\ndata:null\n\n"
        var parser = EventParser()
        let events = input.utf8.flatMap { parser.feed(Data([$0])) }
        XCTAssertEqual(events, [.init(kind: .hello, data: Data("{\"name\":\n\"机\"}".utf8)),
                                .init(kind: .vault, data: Data("null".utf8))])
    }

    func testUnknownAndPartialEvents() {
        var parser = EventParser()
        XCTAssertEqual(parser.feed(Data("event: future\ndata: {}\n\nevent: home\n\ndata: {}\n\nevent: devices\ndata: {}".utf8)), [])
        XCTAssertEqual(parser.feed(Data("\n\n".utf8)).map(\.kind), [.devices])
    }

    func testBackoffAndPartialCoverage() {
        var retry = LiveRetry()
        XCTAssertEqual((0..<5).map { _ in retry.delay(status: nil, connected: false) }, [1, 2, 5, 10, 10])
        XCTAssertEqual(retry.delay(status: nil, connected: true), 1)
        XCTAssertEqual(retry.delay(status: 429, connected: false), 60)
        XCTAssertEqual(LiveRetry.refreshSeconds(paired: ["a", "b"], connected: ["a"]), 10)
        XCTAssertEqual(LiveRetry.refreshSeconds(paired: ["a"], connected: ["a"]), 30)
    }

    func testSnapshotKeepsOtherPCsAndRoutes() {
        let b = Device(id: "b", name: "Second")
        let a = Device(id: "a", name: "First")
        let before = [Reach.Listed(device: b, via: "b"), .init(device: .init(id: "old", name: "Old"), via: "a")]
        let after = Reach.snapshot([.init(id: "b", name: "Stale", online: true), a, a, .init(id: "me", name: "Phone")],
                                   from: "a", phone: "me", old: before)
        XCTAssertEqual(after, [before[0], .init(device: a, via: "a")])
    }
}
