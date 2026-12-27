// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// What must survive a newer PC, a lost answer, a restart of the app or a scene edited meanwhile.
final class RobustnessTests: XCTestCase {
    private func client(_ t: HTTPTransport) -> AgentClient {
        var c = AgentClient(host: "100.101.102.103", port: 17800, token: "tok", name: "MacBook")
        c.transport = t
        c.tailscaleUp = { true }
        return c
    }

    // MARK: lists

    func testOneUnreadableMessageDoesNotCostTheOthers() async throws {
        let t = FakeTransport([.success((200, #"{"msgs":[{"id":1,"type":[]},{"id":"m2","type":"alert","to":"ios-1","body":{"title":"Hi"}},"x"]}"#)),
                               .success((200, #"{"msgs":null}"#))])
        let got = try await client(t).inbox()
        XCTAssertEqual(got.map(\.id), ["m2"])
        let none = try await client(t).inbox()
        XCTAssertTrue(none.isEmpty)
    }

    func testDevicesSkipWhatTheyCannotReadButNeedAList() async throws {
        let t = FakeTransport([.success((200, #"{"self":"pc-a","devices":[{"id":"pc-a","name":"A"},{"name":5}]}"#)),
                               .success((200, #"{"ok":true}"#))])
        let r = try await client(t).devices()
        XCTAssertEqual(r.devices.map(\.id), ["pc-a"])
        do {
            _ = try await client(t).devices()
            XCTFail("not a device list")
        } catch { XCTAssertEqual((error as? APIError)?.kind, .badAnswer) }
    }

    // MARK: scenes

    private let night = #"{"scenes":[{"id":"s1","name":"Night","steps":[{"deviceId":"pc-a","action":"mute_on"}]}]}"#
    private let off = #"{"scenes":[{"id":"s1","name":"Night","steps":[{"deviceId":"pc-a","action":"shutdown"}]}]}"#

    func testASceneRunsAsThePCHasItNow() async throws {
        let t = FakeTransport([.success((200, night)), .success((200, #"{"ok":true}"#))])
        try await client(t).runScene("s1")
        XCTAssertEqual(t.sent.map { $0.url!.absoluteString.replacingOccurrences(of: "http://100.101.102.103:17800", with: "") },
                       ["/api/scenes?local=1", "/api/scenes/s1/run"])
    }

    func testASceneThatPowersOffNowIsNotRunUnasked() async throws {
        let known = try JSONDecoder().decode(ScenesResponse.self, from: Data(night.utf8)).scenes[0].steps
        let now = try JSONDecoder().decode(ScenesResponse.self, from: Data(off.utf8)).scenes[0].steps
        for (steps, confirmed) in [(nil, false), (known, false), (known, true), (now, false)] as [([SceneStep]?, Bool)] {
            let t = FakeTransport([.success((200, off)), .success((200, #"{"ok":true}"#))])
            do {
                try await client(t).runScene("s1", known: steps, confirmed: confirmed)
                XCTFail("ran without a yes")
            } catch { XCTAssertEqual(error as? SceneChanged, SceneChanged(name: "Night")) }
            XCTAssertEqual(t.count, 1)
        }
        let t = FakeTransport([.success((200, off)), .success((200, #"{"ok":true}"#))])
        try await client(t).runScene("s1", known: now, confirmed: true)
        XCTAssertEqual(t.count, 2)
    }

    func testASceneThatIsGoneOrFailedSaysSo() async throws {
        let gone = FakeTransport([.success((200, #"{"scenes":null}"#))])
        do {
            try await client(gone).runScene("s1")
            XCTFail("ran a scene that is gone")
        } catch { XCTAssertEqual((error as? APIError)?.status, 404) }
        let half = FakeTransport([.success((200, night)), .success((200, #"{"ok":false,"message":"Night · 1 of 3 done"}"#))])
        do {
            try await client(half).runScene("s1")
            XCTFail("a failed step went unsaid")
        } catch { XCTAssertEqual(error.localizedDescription, "Night · 1 of 3 done") }
    }

    // MARK: requests

    func testNothingIsSentWhileTheTokenCannotBeRead() async {
        let t = FakeTransport([])
        var c = client(t)
        c.token = nil
        c.locked = true
        do {
            _ = try await c.devices()
            XCTFail("sent a request without its token")
        } catch { XCTAssertNil((error as? APIError)?.status) } // not an answer: the pairing stays
        XCTAssertEqual(t.count, 0)
    }

    private struct Patient: HTTPTransport {
        let slow: FakeTransport
        var forPrompt: HTTPTransport { slow }
        func send(_ req: URLRequest) async throws -> (Int, Data) { throw URLError(.timedOut) }
    }

    func testWhatThePCMayAskAboutUsesThePatientTransport() async throws {
        let slow = FakeTransport([.success((200, #"{"sha256":"ab"}"#))])
        _ = try await client(Patient(slow: slow)).fileSHA256("0123456789abcdef")
        XCTAssertEqual(slow.count, 1)
    }

    // MARK: addresses

    func testTheAddressThatAnsweredComesFirst() {
        var l = LanLinks(ips: ["172.16.0.1", "192.168.1.20"], port: 17801, pin: HomeNetworkTests.pin)
        XCTAssertEqual(l.inOrder, l.ips)
        l.good = "192.168.1.20"
        XCTAssertEqual(l.inOrder, ["192.168.1.20", "172.16.0.1"])
        let c = ConnectInfo(lan: LanConnect(on: true, port: 17801, ips: ["172.16.0.1", "192.168.1.20"], pin: nil))
        XCTAssertEqual(l.merge(c, trusted: false).good, "192.168.1.20")
        l.good = "10.0.0.9" // not the PC's any more
        XCTAssertEqual(l.inOrder, l.ips)
    }

    func testAPCsOwnTailscaleAddressIsLearned() throws {
        func ip(_ s: String, id: String = "pc-a") throws -> String? {
            let json = #"[{"id":"pc-b","name":"B","network":{"tailscaleIp":"100.64.0.9"}},{"id":"\#(id)","name":"A","network":{"tailscaleIp":"\#(s)"}}]"#
            return Tailnet.learned(from: try JSONDecoder().decode([Device].self, from: Data(json.utf8)), pc: "pc-a")
        }
        XCTAssertEqual(try ip("100.64.0.5"), "100.64.0.5")
        XCTAssertNil(try ip("192.168.1.2"))
        XCTAssertNil(try ip(""))
        XCTAssertNil(try ip("100.64.0.5", id: "pc-c"))
    }

    // MARK: kept for the next start

    func testReceivedItemsAreKeptWithoutSecrets() throws {
        let now = Date()
        let m = InboxState.outgoing(type: "clipboard", to: "ios-1", body: MsgBody(text: "x"), from: "pc-a", now: now)
        func item(_ id: String, sensitive: Bool = false, age: TimeInterval = 0) -> Received {
            Received(id: id, kind: .clipboard, from: "A", title: "Clipboard", text: "x", sensitive: sensitive, time: now.addingTimeInterval(-age),
                     source: m, arrived: now)
        }
        let kept = Received.kept([item("a"), item("b", sensitive: true), item("c", age: 2 * 86400)], now: now)
        XCTAssertEqual(kept.map(\.id), ["a"])
        XCTAssertNil(kept[0].source)
        let back = try JSONDecoder().decode([Received].self, from: JSONEncoder().encode(kept))
        XCTAssertEqual(back.map(\.text), ["x"])
        // The same message from another PC doesn't show twice after a start.
        var s = InboxState(received: back)
        var again = m
        again.id = "a"
        s.apply([again], now: now)
        XCTAssertEqual(s.received.count, 1)
    }

    func testAnEmptyFileArrivesAndIsKeptForADay() throws {
        let m = Msg(id: "m1", type: "share", from: "pc-a", fromName: "A", to: "ios-1", time: nil,
                    body: MsgBody(kind: "file", name: "empty.txt", fileId: "0123456789abcdef", via: "win-0123456789abcdef"))
        let s = try XCTUnwrap(IncomingShare.parse(m))
        XCTAssertEqual(s.size, 0)
        let now = Date()
        let list = [PendingShare(share: s, approved: true, at: now.addingTimeInterval(-60)),
                    PendingShare(share: s, approved: false, at: now.addingTimeInterval(-90000))]
        let back = try JSONDecoder().decode([PendingShare].self, from: JSONEncoder().encode(list))
        XCTAssertEqual(PendingShare.current(back, now: now), [list[0]])
    }
}
