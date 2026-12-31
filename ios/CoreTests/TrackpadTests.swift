// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// The trackpad: gestures, pointer speed and scrolling.
final class TrackpadTests: XCTestCase {
    typealias A = TouchGestures.Action

    func testASmallSlowMovementMovesThePointer() {
        var g = TouchGestures()
        XCTAssertEqual(g.down(1, 100, 100, at: 0), [.touched])
        XCTAssertEqual(g.move([(1, 103, 100)], at: 0.15), [], "still a tap or a hold")
        XCTAssertEqual(g.move([(1, 105, 100)], at: 0.2), [], "decided; the pointer doesn't jump by what came before")
        XCTAssertEqual(g.move([(1, 106, 100)], at: 0.25), [.move(dx: 1, dy: 0, dt: 0.25 - 0.2)])
        XCTAssertEqual(g.up(1, at: 0.3), [], "no click after a movement")
        XCTAssertTrue(g.isIdle)
    }

    func testAQuickTapMaySlide() {
        var g = TouchGestures()
        _ = g.down(1, 100, 100, at: 0)
        XCTAssertEqual(g.move([(1, 107, 100)], at: 0.05), [])
        XCTAssertEqual(g.up(1, at: 0.08), [.tap(x: 100, y: 100)])
    }

    func testHoldAndLiftOrDrag() {
        var g = TouchGestures()
        _ = g.down(1, 100, 100, at: 0)
        XCTAssertEqual(g.holdAt, 0.4)
        XCTAssertEqual(g.tick(0.39), [])
        XCTAssertEqual(g.tick(0.4), [.held])
        XCTAssertEqual(g.up(1, at: 0.6), [.rightTap(x: 100, y: 100)])

        _ = g.down(2, 100, 100, at: 1)
        _ = g.tick(1.5)
        XCTAssertEqual(g.move([(2, 107, 100)], at: 1.6), [.press(x: 107, y: 100)])
        // A second finger takes over: the drag goes on after the first one left.
        _ = g.down(3, 20, 200, at: 1.7)
        XCTAssertEqual(g.up(2, at: 1.8), [])
        XCTAssertEqual(g.move([(3, 25, 200)], at: 1.8), [.move(dx: 5, dy: 0, dt: 1.8 - 1.7)])
        XCTAssertEqual(g.up(3, at: 1.9), [.release])
        XCTAssertTrue(g.isIdle)
    }

    func testACancelledDragLetsGo() {
        var g = TouchGestures()
        _ = g.down(1, 0, 0, at: 0)
        _ = g.tick(0.5)
        _ = g.move([(1, 20, 0)], at: 0.6)
        XCTAssertEqual(g.cancel(), [.release])
        XCTAssertEqual(g.cancel(), [])
        _ = g.down(2, 0, 0, at: 1)
        XCTAssertEqual(g.cancel(), [], "a cancelled tap clicks nothing")
    }

    func testACancelledScrollEnds() {
        var g = TouchGestures()
        _ = g.down(1, 100, 100, at: 0)
        _ = g.down(2, 200, 100, at: 0)
        _ = g.move([(1, 100, 120), (2, 200, 120)], at: 0.02)
        XCTAssertEqual(g.cancel(), [.scrollEnded(vx: 0, vy: 0)])
    }

    func testTwoFingers() {
        var g = TouchGestures()
        _ = g.down(1, 100, 100, at: 0)
        _ = g.down(2, 200, 100, at: 0.02)
        XCTAssertEqual(g.up(1, at: 0.1), [])
        XCTAssertEqual(g.up(2, at: 0.12), [.rightTap(x: 150, y: 100)])

        // Scrolling: fingers that spread a little on the way still scroll, straight down.
        _ = g.down(1, 100, 100, at: 1)
        _ = g.down(2, 200, 100, at: 1)
        XCTAssertEqual(g.move([(1, 98, 112), (2, 204, 112)], at: 1.02), [.scrollBegan(x: 151, y: 112)])
        XCTAssertEqual(g.move([(1, 90, 122), (2, 212, 122)], at: 1.04), [.scroll(dx: 0, dy: 10)])
        XCTAssertEqual(g.move([(1, 90, 132), (2, 212, 132)], at: 1.06), [.scroll(dx: 0, dy: 10)])
        let end = g.up(1, at: 1.07)
        guard case .scrollEnded(let vx, let vy)? = end.first else { return XCTFail("\(end)") }
        XCTAssertEqual(vx, 0)
        XCTAssertGreaterThan(vy, 300)
        XCTAssertEqual(g.move([(2, 300, 300)], at: 1.1), [], "the finger that stays doesn't move the pointer")
        XCTAssertEqual(g.up(2, at: 1.2), [])
    }

    func testFingersThatRestBeforeLeavingDontGlide() {
        var g = TouchGestures()
        _ = g.down(1, 100, 100, at: 0)
        _ = g.down(2, 200, 100, at: 0)
        _ = g.move([(1, 100, 120), (2, 200, 120)], at: 0.05)
        _ = g.move([(1, 100, 140), (2, 200, 140)], at: 0.1)
        XCTAssertEqual(g.up(1, at: 0.6), [.scrollEnded(vx: 0, vy: 0)])
    }

    func testPinchOnlyWithAPicture() {
        var g = TouchGestures()
        _ = g.down(1, 100, 100, at: 0)
        _ = g.down(2, 200, 100, at: 0)
        XCTAssertEqual(g.move([(1, 90, 100), (2, 210, 100)], at: 0.1), [])
        XCTAssertEqual(g.move([(1, 60, 100), (2, 240, 100)], at: 0.2), [.zoom(factor: 1.5, x: 150, y: 100, dx: 0, dy: 0)])
        var pad = TouchGestures(canZoom: false)
        _ = pad.down(1, 100, 100, at: 0)
        _ = pad.down(2, 200, 100, at: 0)
        XCTAssertEqual(pad.move([(1, 60, 100), (2, 240, 100)], at: 0.2), [])
    }

    func testThreeFingerTap() {
        var g = TouchGestures()
        for i in 1...3 { _ = g.down(i, Double(i) * 50, 100, at: 0) }
        XCTAssertEqual(g.up(1, at: 0.1) + g.up(2, at: 0.1), [])
        guard case .middleTap? = g.up(3, at: 0.1).first else { return XCTFail("no middle click") }
    }

    func testTouchMode() {
        var g = TouchGestures(trackpad: false)
        _ = g.down(1, 10, 10, at: 0)
        XCTAssertEqual(g.up(1, at: 0.1), [.tap(x: 10, y: 10)])
        _ = g.down(1, 10, 10, at: 1)
        XCTAssertEqual(g.move([(1, 40, 10)], at: 1.1), [.press(x: 10, y: 10), .drag(x: 40, y: 10)])
        XCTAssertEqual(g.up(1, at: 1.2), [.release])
        _ = g.down(1, 10, 10, at: 2)
        XCTAssertEqual(g.tick(2.5), [.held, .rightTap(x: 10, y: 10)])
        XCTAssertEqual(g.up(1, at: 2.6), [], "one right click, not a click after it")
    }

    func testPointerSpeed() {
        XCTAssertEqual(PointerSpeed.gain(at: 0), PointerSpeed.slow)
        XCTAssertEqual(PointerSpeed.gain(at: 5000), PointerSpeed.fast)
        var last = 0.0
        for v in stride(from: 0.0, through: 1200, by: 50) {
            XCTAssertGreaterThanOrEqual(PointerSpeed.gain(at: v), last)
            last = PointerSpeed.gain(at: v)
        }
        var slow = PointerSpeed(), twice = PointerSpeed(setting: 2)
        let a = slow.move(1, 0, dt: 0.05), b = twice.move(1, 0, dt: 0.05)
        XCTAssertEqual(a.0, PointerSpeed.slow, accuracy: 1e-9)
        XCTAssertEqual(b.0, a.0 * 2, accuracy: 1e-9)
        // One late touch (the same way in 1 ms) doesn't make it jump to full speed.
        var s = PointerSpeed()
        for _ in 0..<10 { _ = s.move(1, 0, dt: 0.016) }
        XCTAssertLessThan(s.move(3, 0, dt: 0.001).0 / 3, 2)
    }

    /// The same swipe crosses the same part of the PC's screen in portrait and landscape; zoomed in it is finer.
    func testTheSameSwipeInEveryOrientation() {
        let portrait = PointerSpeed.part(100, of: 390, long: 390)
        XCTAssertEqual(portrait, PointerSpeed.part(100, of: 660, long: 660), accuracy: 1e-9)
        XCTAssertEqual(portrait, 100 / 1600, accuracy: 1e-9)
        XCTAssertLessThan(PointerSpeed.part(100, of: 3300, long: 3300), portrait)
        // Up and down the pointer moves as far as sideways, on a 16:9 picture too.
        XCTAssertEqual(PointerSpeed.part(100, of: 219.375, long: 390) * 219.375, portrait * 390, accuracy: 1e-9)
        XCTAssertEqual(PointerSpeed.part(1, of: 0, long: 0), 0)
    }

    func testScrollSteps() {
        var windows = ScrollSteps(fine: 120)
        XCTAssertEqual(windows.add(0, 12), ScreenEvents.wheel(60))
        XCTAssertEqual(windows.add(12, 0), ScreenEvents.wheel(0, dx: -60), "the page follows the fingers sideways too")
        var old = ScrollSteps()
        XCTAssertNil(old.add(0, 20))
        XCTAssertEqual(old.add(0, 30), ScreenEvents.scroll(2), "whole notches, what is left over counts")
        var turned = ScrollSteps(settings: PadSettings(scrolling: 2, natural: false), fine: 120)
        XCTAssertEqual(turned.add(0, 12), ScreenEvents.wheel(-120))
        var mac = ScrollSteps(mac: true)
        XCTAssertEqual(mac.add(0, 12), ScreenEvents.scroll(2))
    }

    func testMomentumEnds() {
        XCTAssertNil(ScrollMomentum(vx: 0, vy: 100))
        guard var m = ScrollMomentum(vx: 0, vy: 1000) else { return XCTFail("a fast scroll glides") }
        var way = 0.0, steps = 0
        while let d = m.step(1 / 60) { way += d.1; steps += 1; if steps > 1000 { break } }
        XCTAssertEqual(way, 1000 * ScrollMomentum.decay, accuracy: 15)
        XCTAssertLessThan(steps, 120)
    }

    func testSettingsStayInRange() {
        XCTAssertEqual(PadSettings.clamped(0), 1, "never set")
        XCTAssertEqual(PadSettings.clamped(100), 2.5)
        XCTAssertEqual(PadSettings.clamped(.nan), 1)
    }
}
