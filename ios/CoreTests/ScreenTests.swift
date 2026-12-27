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

final class ScreenTests: XCTestCase {
    func client(_ t: FakeTransport, up: Bool = true) -> AgentClient {
        var c = AgentClient(host: "100.101.102.103", port: 17800, token: "tok", name: "Desk")
        c.transport = t
        c.tailscaleUp = { up }
        return c
    }

    func testInfoDecodesOldAndNewPCs() throws {
        let mac = try JSONDecoder().decode(ScreenInfo.self, from: Data(#"{"enabled":true,"monitors":[{"index":0,"width":2560,"height":1600,"primary":true}]}"#.utf8))
        XCTAssertTrue(mac.isEnabled)
        XCTAssertFalse(mac.h264)
        XCTAssertEqual(mac.startMonitor, 0)
        let win = try JSONDecoder().decode(ScreenInfo.self, from: Data(#"{"enabled":true,"monitors":[{"index":0,"width":1920,"height":1080},{"index":1,"width":3840,"height":2160,"primary":true}],"mic":"","video":["h264"],"windows":true,"pipe":true,"admin":false,"extra":1}"#.utf8))
        XCTAssertTrue(win.h264)
        XCTAssertEqual(win.startMonitor, 1)
        XCTAssertEqual(try JSONDecoder().decode(ScreenInfo.self, from: Data("{}".utf8)).startMonitor, 0)
    }

    func testEventsLeaveOutUnusedFields() throws {
        let json = String(decoding: try JSONEncoder().encode(ScreenEvents.click(ScreenEvents.right, n: 2)), as: UTF8.self)
        XCTAssertTrue(json.contains(#""t":"click""#) && json.contains(#""b":"right""#) && json.contains(#""n":2"#))
        XCTAssertFalse(json.contains("null") || json.contains(#""x""#))
        XCTAssertEqual(ScreenEvents.move(1.4, -0.2), InputEvent(t: "move", x: 1, y: 0))
        XCTAssertEqual(ScreenEvents.ack(4_000_000_000).ms, 4_000_000_000)
    }

    func testCoalesce() {
        let E = ScreenEvents.self
        let got = E.coalesce([E.move(0.1, 0.1), E.move(0.2, 0.2), E.click(), E.scroll(2), E.scroll(-1), E.scroll(-1),
                              E.text("ab"), E.text("c"), E.idr(), E.idr(), E.key("enter")])
        XCTAssertEqual(got, [E.move(0.2, 0.2), E.click(), E.text("abc"), E.idr(), E.key("enter")])
        let long = String(repeating: "x", count: 999)
        XCTAssertEqual(E.coalesce([E.text(long), E.text("y")]).count, 2)
    }

    func testCombos() {
        XCTAssertEqual(ScreenEvents.combo(["shift", "ctrl"], "p"), "ctrl+shift+p")
        XCTAssertEqual(ScreenEvents.combo(["ctrl"], "ctrl+c"), "ctrl+c")
        XCTAssertEqual(ScreenEvents.combo([], "a", upper: true), "shift+a")
        XCTAssertEqual(ScreenEvents.comboKey("A"), "a")
        XCTAssertEqual(ScreenEvents.comboKey("/"), "slash")
        XCTAssertEqual(ScreenEvents.comboKey("é"), nil)
    }

    func testQueueKeepsOnlyTheNewestAckLast() {
        let q = InputQueue()
        q.push([ScreenEvents.ack(1), ScreenEvents.move(0.5, 0.5), ScreenEvents.ack(2), ScreenEvents.click()])
        XCTAssertEqual(q.take(), [ScreenEvents.move(0.5, 0.5), ScreenEvents.click(), ScreenEvents.ack(2)])
        XCTAssertEqual(q.take(), [])
        let small = InputQueue(max: 2)
        small.push([ScreenEvents.key("a"), ScreenEvents.key("b"), ScreenEvents.key("c")])
        XCTAssertEqual(small.take().count, 2)
        XCTAssertEqual(small.take(), [ScreenEvents.key("c")])
    }

    func testScaleAndPaths() {
        XCTAssertEqual(VideoPreset.autoScale(phoneLongPx: 2400, sourceLongPx: 3840), 0.63)
        XCTAssertEqual(VideoPreset.autoScale(phoneLongPx: 2400, sourceLongPx: 2560), 1)
        XCTAssertEqual(VideoPreset.autoScale(phoneLongPx: 800, sourceLongPx: 7680), 0.25)
        XCTAssertEqual(VideoPreset.named("nope").id, "auto")
        XCTAssertEqual(ScreenPaths.video(session: "a b", preset: VideoPreset.named("saver"), scale: 0.5, monitor: 1),
                       "/api/screen/stream?session=a%20b&fmt=h264&fps=15&kbps=1000&auto=0&scale=0.50&monitor=1&takeover=1")
        XCTAssertEqual(ScreenPaths.mjpeg(session: "s1", quality: ScreenQuality.named(nil), monitor: 0),
                       "/api/screen/stream?monitor=0&fps=10&scale=0.60&q=65&session=s1&takeover=1")
        XCTAssertEqual(ScreenPaths.scaleText(1), "1")
        XCTAssertEqual(ScreenPaths.headerSafe(" Ana’s iPhone "), "Ana%E2%80%99s%20iPhone")
    }

    func testSessionAndInputRequests() async throws {
        let t = FakeTransport([.success((200, #"{"session":"s3cret","monitor":0,"control":true,"admin":false}"#)), .success((200, #"{"ok":true}"#))])
        let c = client(t)
        let s = try await c.screenSession(monitor: 0)
        XCTAssertEqual(s.session, "s3cret")
        try await c.screenInput(ScreenInput(monitor: 0, events: [ScreenEvents.click()]), session: s.session)
        XCTAssertEqual(t.sent[0].url?.path, "/api/screen/session")
        XCTAssertEqual(t.sent[1].url?.absoluteString, "http://100.101.102.103:17800/api/screen/input?session=s3cret")
        let body = try JSONDecoder().decode(ScreenInput.self, from: try XCTUnwrap(t.sent[1].httpBody))
        XCTAssertEqual(body.events, [ScreenEvents.click()])
    }

    func testStreamRequestNeedsTailscale() throws {
        let c = client(FakeTransport([]), up: false)
        XCTAssertThrowsError(try c.streamRequest("/api/screen/stream", from: "Phone", accept: "application/x-orbit-video"))
        let r = try client(FakeTransport([])).streamRequest("/api/screen/stream?session=x", from: "My Phone", accept: "application/x-orbit-video")
        XCTAssertEqual(r.value(forHTTPHeaderField: "Authorization"), "Bearer tok")
        XCTAssertEqual(r.value(forHTTPHeaderField: "Accept"), "application/x-orbit-video")
        XCTAssertEqual(r.value(forHTTPHeaderField: "X-Orbit-From"), "My%20Phone")
        var lan = AgentClient(host: "192.168.1.5", port: 17800, token: "tok")
        lan.tailscaleUp = { true }
        XCTAssertThrowsError(try lan.streamRequest("/api/screen/stream", from: "Phone", accept: "x"))
    }
}
