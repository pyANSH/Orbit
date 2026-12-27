// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// What reaches the PC: nothing stays pressed there, nothing is clicked or typed twice.
final class InputSenderTests: XCTestCase {
    typealias E = ScreenEvents

    /// Stands in for the PC: fails the requests it is told to.
    final class FakePC: @unchecked Sendable {
        private let lock = NSLock()
        private var answers: [Error?]
        private var batches: [[InputEvent]] = []
        private var results: [String] = []
        init(_ answers: [Error?] = []) { self.answers = answers }
        func post(_ i: ScreenInput) throws {
            let e: Error? = lock.withLock {
                batches.append(i.events)
                return answers.isEmpty ? nil : answers.removeFirst()
            }
            if let e { throw e }
        }
        func report(_ o: InputSender.Outcome) {
            lock.withLock {
                switch o {
                case .sent: results.append("sent")
                case .lost(let l, _): results.append("lost \(l.map(\.t).joined(separator: " "))")
                case .expired(_): results.append("expired")
                }
            }
        }
        var got: [[InputEvent]] { lock.withLock { batches } }
        var told: [String] { lock.withLock { results } }
    }

    func sender(_ pc: FakePC, pressed: [InputEvent] = []) -> InputSender {
        InputSender(monitor: 0, pressed: pressed, pause: 0.01, post: { try pc.post($0) }, report: { pc.report($0) })
    }

    let lost = APIError(message: "No answer", kind: .unreachable)

    func testALostReleaseIsSentAgain() async {
        let pc = FakePC([nil, lost, lost])
        let s = sender(pc)
        s.send([E.move(0.1, 0.1), E.down()])
        while pc.told.isEmpty { try? await Task.sleep(nanoseconds: 1_000_000) }
        s.send([E.move(0.2, 0.2), E.up()])
        await s.finish()
        XCTAssertEqual(pc.got.first, [E.move(0.1, 0.1), E.down()])
        XCTAssertEqual(Array(pc.got[1...]), [[E.move(0.2, 0.2), E.up()], [E.up()], [E.up()]])
        XCTAssertEqual(s.pressed, [])
    }

    func testALostClickIsNotRepeatedButItsKeyIsLetGo() {
        let q = InputQueue()
        q.push([E.keyDown("ctrl"), E.click(), E.keyUp("ctrl"), E.text("a")])
        let batch = q.take()
        q.push([E.key("enter"), InputEvent(t: "idr")])
        let gone = q.failed(batch)
        XCTAssertEqual(gone.map(\.t), ["keydown", "click", "text", "key"])
        let next = q.take()
        XCTAssertEqual(next, [E.keyUp("ctrl"), E.idr()])
        q.sent(next)
        XCTAssertEqual(q.pressed, [])
    }

    func testADragGoesOnAfterALostMove() {
        let q = InputQueue()
        q.push([E.down()])
        q.sent(q.take())
        q.push([E.move(0.3, 0.3)])
        _ = q.failed(q.take())
        XCTAssertEqual(q.take(), [], "the finger is still down: nothing is let go")
        q.push([E.up()])
        XCTAssertEqual(q.take(), [E.up()])
    }

    func testAReleaseWithoutItsPressIsLeftOut() {
        let q = InputQueue()
        q.push([E.up(E.right), E.move(0.5, 0.5)])
        XCTAssertEqual(q.take(), [E.move(0.5, 0.5)])
    }

    func testFinishLetsGoOfEverything() async {
        let pc = FakePC()
        let s = sender(pc)
        s.send([E.keyDown("shift"), E.down()])
        await s.finish()
        XCTAssertEqual(Set(pc.got.flatMap { $0 }), [E.keyDown("shift"), E.down(), E.up(), E.keyUp("shift")])
        XCTAssertEqual(pc.got.flatMap { $0 }.filter { $0 == E.up() }.count, 1)
        XCTAssertEqual(s.pressed, [])
    }

    func testFinishDoesntWaitForAPCThatIsGone() async {
        let s = InputSender(monitor: 0, post: { _ in try await Task.sleep(nanoseconds: 60_000_000_000) }, report: { _ in })
        s.send([E.down()])
        let t = Date()
        await s.finish(within: 0.2)
        XCTAssertLessThan(Date().timeIntervalSince(t), 5)
        XCTAssertEqual(s.pressed, [E.up()], "still pressed, for the next session to let go")
    }

    func testTheNextSessionLetsGoFirst() async {
        let pc = FakePC()
        let s = sender(pc, pressed: [E.up()])
        await s.finish()
        XCTAssertEqual(pc.got, [[E.up()]])
    }

    func testAnEndedSessionAndAFeatureThatIsOff() async {
        let ended = FakePC([APIError(message: "No session.", kind: .http(403))])
        let a = sender(ended)
        a.send([E.click()])
        await a.finish()
        XCTAssertEqual(ended.told, ["expired"])
        let off = FakePC([APIError(message: "Module off.", kind: .http(403))])
        let b = sender(off)
        b.send([E.click()])
        await b.finish()
        XCTAssertEqual(off.told, ["lost click"])
    }

    /// A long pause in the network must not add up to more than the PC takes: it would refuse the whole batch.
    func testMergedMovementStaysInRange() {
        XCTAssertEqual(E.coalesce([E.scroll(80), E.scroll(80)]), [E.scroll(100)])
        XCTAssertEqual(E.coalesce([E.wheel(30, dx: 1), E.wheel(-10, dx: 2)]), [E.wheel(20, dx: 3)])
        XCTAssertEqual(E.coalesce([E.rel(9000, 5), E.rel(9000, -5)]), [E.rel(10_000, 0)])
        XCTAssertEqual(E.coalesce([E.rel(3, 0), E.rel(-3, 0)]), [])
    }

    func testLongTextGoesInPieces() {
        let s = String(repeating: "日本語", count: 1000) // 9000 bytes
        let e = E.texts(s)
        XCTAssertEqual(e.compactMap(\.s).joined(), s)
        XCTAssertTrue(e.allSatisfy { ($0.s ?? "").utf8.count <= 4096 })
        XCTAssertTrue(E.coalesce(e).allSatisfy { ($0.s ?? "").utf8.count <= 4096 })
        XCTAssertEqual(E.texts(""), [])
    }
}

final class ScreenKeysTests: XCTestCase {
    func testAMacGetsItsOwnKeys() {
        let mac = ScreenKeys(os: "darwin"), pc = ScreenKeys(os: "windows")
        func key(_ k: ScreenKeys, _ label: String) -> String? { k.shortcuts.first { $0.label == label }?.key }
        XCTAssertEqual(key(mac, "Copy"), "win+c", "win is Command there")
        XCTAssertEqual(key(pc, "Copy"), "ctrl+c")
        XCTAssertEqual(mac.modifiers.map(\.label), ["⌘", "⌥", "⌃", "⇧"])
        XCTAssertEqual(pc.modifiers.map(\.label), ["Ctrl", "Alt", "Shift", "Win"])
        XCTAssertEqual(ScreenKeys(os: nil), pc)
        for k in [mac, pc, ScreenKeys(os: "linux")] {
            let all = (k.modifiers + k.keys + k.shortcuts).map(\.id)
            XCTAssertEqual(Set(all).subtracting(k.modifiers.map(\.id)).count, all.count - 4 - (all.filter { $0 == "win" }.count - 1), "no key twice")
        }
    }

    func testAConnectedKeyboard() {
        let mac = ScreenKeys(os: "darwin"), pc = ScreenKeys(os: "windows")
        XCTAssertNil(pc.combo(.init(usage: 0x04, plain: "a")), "text")
        XCTAssertNil(pc.combo(.init(usage: 0x04, plain: "a", shift: true)), "still text")
        XCTAssertEqual(pc.combo(.init(usage: 0x06, plain: "c", cmd: true)), "ctrl+c")
        XCTAssertEqual(mac.combo(.init(usage: 0x06, plain: "c", cmd: true)), "win+c")
        XCTAssertEqual(mac.combo(.init(usage: 0x06, plain: "c", ctrl: true)), "ctrl+c")
        XCTAssertEqual(pc.combo(.init(usage: 0x2B, alt: true)), "alt+tab")
        XCTAssertEqual(pc.combo(.init(usage: 0x50, shift: true)), "shift+left")
        XCTAssertEqual(pc.combo(.init(usage: 0x3E)), "f5")
        XCTAssertEqual(pc.combo(.init(usage: 0x2A, ctrl: true)), "ctrl+backspace")
        XCTAssertNil(pc.combo(.init(usage: 0x2A)), "Backspace goes to the text, which may be composing")
        XCTAssertNil(pc.combo(.init(usage: 0x14, plain: "q", alt: true, rightAlt: true)), "AltGr+Q types @")
        XCTAssertNil(pc.combo(.init(usage: 0x51, composing: true)), "the arrow picks a candidate")
        XCTAssertEqual(pc.modifier(0xE3), "ctrl")
        XCTAssertEqual(mac.modifier(0xE3), "win")
        XCTAssertNil(mac.modifier(0x04))
    }

    func testCorrections() {
        var t = TypedText()
        func change(_ s: String) -> String { let c = t.change(to: s); return "\(c.deletes) \(c.insert)" }
        XCTAssertEqual(change("helo"), "0 helo")
        XCTAssertEqual(change("hello "), "1 lo ", "dictation and swipe typing correct what they wrote")
        XCTAssertEqual(change("hello"), "1 ")
        XCTAssertEqual(change("hello. "), "0 . ")
        t.reset()
        XCTAssertEqual(change("にほんご"), "0 にほんご")
        XCTAssertEqual(change(""), "4 ")
    }
}

final class ScreenWindowTests: XCTestCase {
    func testWindowsFromThePCAreChecked() throws {
        let json = #"{"windows":[{"id":"1a2b","title":"notes","app":"Editor","icon":"data:image/png;base64,AA=="},{"id":"../x","title":"bad"},{"id":"ff","title":"t","app":"","icon":"http://x"}]}"#
        let w = try JSONDecoder().decode(ScreenWindows.self, from: Data(json.utf8)).checked
        XCTAssertEqual(w.map(\.id), ["1a2b", "ff"])
        XCTAssertEqual(w.map(\.name), ["Editor", "t"])
        XCTAssertNil(w[1].icon)
        let f = ScreenWindows.fit(390, 700)
        XCTAssertEqual(f.w, 586)
        XCTAssertEqual(f.h, 1050)
        XCTAssertEqual(ScreenWindows.fit(10, 10).w, 320)
        XCTAssertTrue(ScreenPaths.video(session: "s", preset: .named("auto"), scale: 1, monitor: 0, window: "1a2b", fit: (586, 1050))
            .hasSuffix("&window=1a2b&fitw=586&fith=1050&takeover=1"))
    }

    func testAdminAnswers() async throws {
        func client(_ t: FakeTransport) -> AgentClient {
            var c = AgentClient(host: "100.101.102.103", port: 17800, token: "tok", name: "Desk")
            c.transport = t
            c.tailscaleUp = { true }
            return c
        }
        let t = FakeTransport([.success((401, #"{"error":"Admin password needed","challenge":{"salt":"AA==","iter":600000,"nonce":"AQ=="}}"#)),
                               .success((403, #"{"error":"Wrong admin password","triesLeft":2}"#)), .success((200, #"{"admin":true}"#))])
        let c = client(t)
        let ask = try await c.screenAdmin(session: "s", on: true)
        XCTAssertEqual(ask.challenge?.iter, 600_000)
        do {
            _ = try await c.screenAdmin(session: "s", on: true, proof: "x")
            XCTFail("a wrong password is an error")
        } catch let e as APIError {
            XCTAssertEqual(e.message, "Wrong admin password. 2 tries left.")
        }
        let on = try await c.screenAdmin(session: "s", on: true, proof: "y")
        XCTAssertEqual(on.admin, true)
    }

    /// A sender that is replaced says what the PC didn't confirm: the batch on its way and what waited.
    func testDroppedInputIsTold() {
        let q = InputQueue()
        q.push([ScreenEvents.text("a"), ScreenEvents.down()])
        _ = q.take()
        q.push([ScreenEvents.text("b"), ScreenEvents.up(), ScreenEvents.idr()])
        XCTAssertEqual(q.clear(), [ScreenEvents.text("a"), ScreenEvents.down(), ScreenEvents.text("b")])
        XCTAssertEqual(q.pressed, [ScreenEvents.up()])
        XCTAssertEqual(q.clear(), [])
    }

    /// The PC sends no frame until its last one is acked: a lost ack goes out again by itself, a newer one instead of it.
    func testALostAckIsSentAgain() {
        let q = InputQueue()
        q.push([ScreenEvents.click("left"), ScreenEvents.ack(5)])
        XCTAssertEqual(q.failed(q.take()), [ScreenEvents.click("left")])
        XCTAssertFalse(q.isEmpty)
        let again = q.take()
        XCTAssertEqual(again, [ScreenEvents.ack(5)])
        q.push([ScreenEvents.ack(6)])
        _ = q.failed(again)
        XCTAssertEqual(q.take(), [ScreenEvents.ack(6)])
        XCTAssertTrue(q.isEmpty)
    }

    func testHeldCombinations() {
        let win = ScreenKeys(os: "windows"), mac = ScreenKeys(os: "darwin")
        for k in ["left", "enter", "shift+down", "ctrl+left", "ctrl+backspace", "ctrl+shift+right"] { XCTAssertTrue(win.repeats(k), k) }
        for k in ["alt+tab", "ctrl+enter", "ctrl+w", "ctrl+pagedown", "alt+f4", "esc", "ctrl+alt+delete"] { XCTAssertFalse(win.repeats(k), k) }
        XCTAssertTrue(mac.repeats("alt+left"))
        for k in ["win+w", "win+tab", "ctrl+left", "win+backspace"] { XCTAssertFalse(mac.repeats(k), k) }
    }

    func testNumbersFromThePC() {
        var i = ScreenInfo()
        XCTAssertEqual(i.fineWheel, 0)
        i.wheel = 120
        XCTAssertEqual(i.fineWheel, 120)
        i.wheel = 1 << 60
        XCTAssertEqual(i.fineWheel, 0)
        XCTAssertEqual(VideoInfo(fps: 58.2, kbps: 7400, lat: 38).summary, "58 fps, 7.4 Mbit/s, 38 ms")
        XCTAssertEqual(VideoInfo(fps: 1e30, lat: -1e30).summary, "99999 fps, 0.0 Mbit/s, 0 ms")
        XCTAssertNil(VideoInfo(title: "x").summary)
    }
}
