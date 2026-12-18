// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class ScreenViewTests: XCTestCase {
    func layout() -> PictureLayout { PictureLayout(viewW: 400, viewH: 800, picW: 1920, picH: 1080) }

    func testFitAndMapping() {
        let l = layout()
        XCTAssertEqual(l.fit, PictureLayout.Rect(x: 0, y: 287.5, w: 400, h: 225))
        let p = l.picturePoint(200, 400)
        XCTAssertEqual(p?.0 ?? -1, 0.5, accuracy: 1e-9)
        XCTAssertEqual(p?.1 ?? -1, 0.5, accuracy: 1e-9)
        XCTAssertNil(l.picturePoint(200, 100), "far above the picture")
        XCTAssertEqual(l.picturePoint(200, 280)?.1, 0, "just above: clamped")
        let v = l.viewPoint(1, 1)
        XCTAssertEqual(v.0, 400)
        XCTAssertEqual(v.1, 512.5)
    }

    func testZoomKeepsTheCentreAndClamps() {
        var l = layout()
        l.zoom(by: 2, at: 100, 400)
        XCTAssertEqual(l.zoom, 2)
        // the point under the fingers is the same picture point as before
        XCTAssertEqual(l.picturePoint(100, 400)?.0 ?? -1, 0.25, accuracy: 1e-9)
        l.zoom(by: 10, at: 100, 400)
        XCTAssertEqual(l.zoom, PictureLayout.maxZoom)
        l.pan(10_000, 0)
        XCTAssertEqual(l.shown.x, 0, "can't move past the left edge")
        l.pan(-100_000, 0)
        XCTAssertEqual(l.shown.maxX, 400, accuracy: 1e-9)
        l.zoom(by: 0.01, at: 0, 0)
        XCTAssertEqual(l.zoom, 1)
        XCTAssertEqual(l.shown, l.fit, "back to fitted and centred")
    }

    func testFollowKeepsThePointerInView() {
        var l = layout()
        l.zoom(by: 3, at: 200, 400)
        XCTAssertGreaterThan(l.viewPoint(0.8, 0.5).0, 400, "out of view at first")
        l.follow(0.8, 0.5)
        let (px, _) = l.viewPoint(0.8, 0.5)
        XCTAssertEqual(px, 360, accuracy: 1e-9)
    }

    func testScrollNotches() {
        var s = ScrollNotches(pointsPerNotch: 24)
        XCTAssertEqual(s.add(10), 0)
        XCTAssertEqual(s.add(40), 2)
        XCTAssertEqual(s.add(-30), -1)
    }

    func testStickyMods() {
        var m = StickyMods()
        m.tap("ctrl")
        XCTAssertEqual(m.typed("c"), [ScreenEvents.key("ctrl+c")])
        XCTAssertEqual(m.active, [])
        m.tap("ctrl"); m.tap("ctrl") // locked
        m.tap("shift")
        XCTAssertEqual(m.key("tab"), ScreenEvents.key("ctrl+shift+tab"))
        XCTAssertEqual(m.active, ["ctrl"])
        XCTAssertEqual(m.wrap([ScreenEvents.click()]), [ScreenEvents.keyDown("ctrl"), ScreenEvents.click(), ScreenEvents.keyUp("ctrl")])
        m.tap("ctrl") // off
        XCTAssertEqual(m.typed("hi\nyo"), [ScreenEvents.text("hi"), ScreenEvents.key("enter"), ScreenEvents.text("yo")])
    }
}
