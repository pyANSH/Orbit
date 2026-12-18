// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class HomeGlanceTests: XCTestCase {
    func dev(_ name: String, online: Bool = true, level: Int? = nil, charging: Bool? = nil, parent: String? = nil) -> Device {
        var d = Device(id: name.lowercased(), name: name, kind: parent == nil ? "pc" : "earbuds")
        d.online = online
        d.battery = level.map { Battery(level: $0, charging: charging) }
        if let parent {
            d.parentId = parent
            d.source = "accessory"
            d.connected = online
        }
        return d
    }

    func testGreeting() {
        XCTAssertEqual(HomeGlance.greeting(hour: 5), "Good morning")
        XCTAssertEqual(HomeGlance.greeting(hour: 11), "Good morning")
        XCTAssertEqual(HomeGlance.greeting(hour: 12), "Good afternoon")
        XCTAssertEqual(HomeGlance.greeting(hour: 17), "Good afternoon")
        XCTAssertEqual(HomeGlance.greeting(hour: 18), "Good evening")
        XCTAssertEqual(HomeGlance.greeting(hour: 2), "Good evening")
    }

    func testStatus() {
        typealias S = HomeGlance.Status
        XCTAssertEqual(HomeGlance.status([], noPCs: true, loading: false), S(text: "Pair a PC to get started", tone: .quiet))
        XCTAssertEqual(HomeGlance.status([], noPCs: false, loading: true), S(text: "Checking your devices…", tone: .quiet))
        XCTAssertEqual(HomeGlance.status([], noPCs: false, loading: false), S(text: "No other devices yet", tone: .quiet))
        XCTAssertEqual(HomeGlance.status([dev("Desk")], noPCs: false, loading: false), S(text: "Desk is connected", tone: .good))
        // Accessories don't count.
        let buds = dev("Buds", online: false, parent: "desk")
        XCTAssertEqual(HomeGlance.status([dev("Desk"), dev("Laptop"), buds], noPCs: false, loading: false),
                       S(text: "All 2 devices connected", tone: .good))
        XCTAssertEqual(HomeGlance.status([dev("Desk"), dev("Gaming", online: false)], noPCs: false, loading: false),
                       S(text: "Gaming is offline", tone: .warn))
        XCTAssertEqual(HomeGlance.status([dev("Desk"), dev("A", online: false), dev("B", online: false)], noPCs: false, loading: false),
                       S(text: "A and B are offline", tone: .warn))
        XCTAssertEqual(HomeGlance.status([dev("A", online: false), dev("B", online: false)], noPCs: false, loading: false),
                       S(text: "None of your devices answer", tone: .warn))
        XCTAssertEqual(HomeGlance.status([dev("X"), dev("A", online: false), dev("B", online: false), dev("C", online: false)],
                                         noPCs: false, loading: false), S(text: "3 devices are offline", tone: .warn))
        var hidden = dev("Hidden", online: false)
        hidden.hidden = true
        XCTAssertEqual(HomeGlance.status([dev("Desk"), hidden], noPCs: false, loading: false).tone, .good)
    }

    func testTopDevicesAndCentre() {
        let buds = dev("Buds", parent: "desk")
        let list = [buds, dev("Desk"), dev("Laptop", online: false)]
        XCTAssertEqual(HomeGlance.topDevices(list).map(\.name), ["Desk", "Laptop", "Buds"])
        XCTAssertEqual(HomeGlance.centre(list, noPCs: false, loading: false), "1 of 2 online")
        XCTAssertEqual(HomeGlance.centre([], noPCs: false, loading: false), "No other devices yet")
    }

    func testOverflow() {
        XCTAssertEqual(HomeGlance.overflow(4), HomeGlance.Overflow(shown: 4, more: 0))
        XCTAssertEqual(HomeGlance.overflow(10), HomeGlance.Overflow(shown: 10, more: 0))
        XCTAssertEqual(HomeGlance.overflow(12), HomeGlance.Overflow(shown: 9, more: 3))
        XCTAssertEqual(HomeGlance.overflow(12).slots, 10)
    }

    func testLinesAndRings() {
        XCTAssertEqual(HomeGlance.line(dev("Desk")), "Online")
        XCTAssertEqual(HomeGlance.line(dev("Desk", online: false, level: 50)), "Offline")
        XCTAssertEqual(HomeGlance.line(dev("Laptop", level: 64)), "64%")
        XCTAssertEqual(HomeGlance.line(dev("Laptop", level: 81, charging: true)), "Charging · 81%")
        XCTAssertEqual(HomeGlance.line(dev("Buds", online: false, level: 40, parent: "desk")), "Not connected")
        var pending = dev("Desk")
        pending.pending = Pending(action: "shutdown", at: nil)
        XCTAssertEqual(HomeGlance.line(pending), "Shutting down")
        // A stale "charging" from an offline device is not shown.
        XCTAssertFalse(HomeGlance.charging(dev("Laptop", online: false, level: 40, charging: true)))
        XCTAssertEqual(HomeGlance.ring(dev("Desk")), HomeGlance.Ring(fraction: 1, thin: true, tone: .live))
        XCTAssertEqual(HomeGlance.ring(dev("Desk", online: false)).tone, .offline)
        XCTAssertEqual(HomeGlance.ring(dev("L", level: 12)).tone, .bad)
        XCTAssertEqual(HomeGlance.ring(dev("L", level: 25)).tone, .warn)
        XCTAssertEqual(HomeGlance.ring(dev("L", level: 12, charging: true)).tone, .live)
        XCTAssertEqual(HomeGlance.ring(dev("L", level: 0)).fraction, 0.02)
        XCTAssertEqual(HomeGlance.ring(dev("L", level: 150)).fraction, 1)
        XCTAssertEqual(HomeGlance.describe(dev("Laptop", level: 81, charging: true)), "Laptop, online, 81 percent, charging")
    }

    func testRingGeometry() {
        let pts = HomeGlance.ringPoints(4)
        XCTAssertEqual(pts.count, 4)
        XCTAssertEqual(pts[0].x, 0, accuracy: 1e-9)
        XCTAssertEqual(pts[0].y, -1, accuracy: 1e-9) // 12 o'clock first
        XCTAssertEqual(pts[1].x, 1, accuracy: 1e-9)  // then clockwise
        XCTAssertTrue(HomeGlance.ringPoints(0).isEmpty)
        // A phone-wide square holds a few devices easily, with full-size bubbles.
        let g = HomeGlance.geometry(size: 343, slots: 3)
        XCTAssertTrue(g.fits)
        XCTAssertEqual(g.bubble, HomeGlance.bubbleMax)
        XCTAssertLessThanOrEqual(g.centre, HomeGlance.centreMax)
        // Ten in a small square don't: the ring shows fewer and a "+more".
        XCTAssertFalse(HomeGlance.geometry(size: 280, slots: 10).fits)
        let ov = HomeGlance.ringOverflow(12, size: 280)
        XCTAssertLessThan(ov.slots, 10)
        XCTAssertGreaterThan(ov.more, 0)
        XCTAssertEqual(ov.shown + ov.more, 12)
        XCTAssertTrue(HomeGlance.geometry(size: 280, slots: ov.slots).fits || ov.slots == 3)
        XCTAssertEqual(HomeGlance.ringOverflow(3, size: 343), HomeGlance.Overflow(shown: 3, more: 0))
        XCTAssertFalse(HomeGlance.ringFits(width: 300, height: 600, slots: 3, largeText: false))
        XCTAssertFalse(HomeGlance.ringFits(width: 390, height: 600, slots: 3, largeText: true))
        XCTAssertTrue(HomeGlance.ringFits(width: 390, height: 600, slots: 3, largeText: false))
    }
    func testMainPCAndItsButtons() {
        var desk = dev("Desk", online: false); desk.agent = true
        var laptop = dev("Laptop"); laptop.agent = true
        let phone = dev("Pixel")
        XCTAssertEqual(HomeGlance.hero([phone, desk, laptop])?.name, "Laptop") // the first online PC
        XCTAssertEqual(HomeGlance.hero([phone, desk])?.name, "Desk") // else the first PC
        XCTAssertNil(HomeGlance.hero([phone]))
        XCTAssertEqual(HomeGlance.others([phone, desk, laptop], heroId: "laptop").map(\.name), ["Pixel", "Desk"])
        XCTAssertEqual(HomeGlance.heroActions(["ring", "shutdown", "lock", "sleep", "screen_off", "wake"], online: true),
                       ["lock", "sleep", "screen_off", "ring"])
        XCTAssertEqual(HomeGlance.heroActions(["lock", "wake"], online: false), ["wake"])
        XCTAssertEqual(HomeGlance.heroActions(["lock"], online: false), [])
    }

    func testNeedsYou() {
        var desk = dev("Desk"); desk.pending = Pending(action: "shutdown", at: nil)
        var asleep = dev("Asleep", online: false); asleep.pending = Pending(action: "sleep", at: nil)
        let buds = dev("Buds", level: 12, parent: "desk")
        let charging = dev("Watch", level: 5, charging: true)
        let gone = dev("Keys", online: false, level: 3)
        let empty = dev("Mouse", level: 0)
        let a = HomeGlance.attention([desk, asleep, buds, charging, gone, empty], questions: 2)
        XCTAssertEqual(a.map(\.key), ["questions", "pending:desk", "battery:buds"])
        XCTAssertEqual(a.last, .lowBattery(buds, level: 12))
        XCTAssertEqual(HomeGlance.attention([], questions: 0), [])
        XCTAssertNil(HomeGlance.needsYou(0))
        XCTAssertEqual(HomeGlance.needsYou(1), "1 thing needs you")
        XCTAssertEqual(HomeGlance.needsYou(3), "3 things need you")
        XCTAssertEqual(HomeGlance.badge(desk), 1)
        XCTAssertEqual(HomeGlance.badge(buds), 1)
        XCTAssertEqual(HomeGlance.badge(asleep), 0)
    }

    func testAtAGlanceBatteriesAndOneLine() {
        let desk = dev("Desk")
        let laptop = dev("Laptop", online: false, level: 9)
        let watch = dev("Watch", level: 58, charging: true)
        let buds = dev("Buds", level: 12, parent: "desk")
        let keys = dev("Keys", level: 80, parent: "desk")
        let g = HomeGlance.glance([desk, laptop, watch, buds, keys], needs: 2, unread: 1)
        // Accessories don't count as devices online; they do for the lowest battery (offline and charging don't).
        XCTAssertEqual(g.online, 2); XCTAssertEqual(g.count, 3)
        XCTAssertEqual(g.lowest?.name, "Buds"); XCTAssertEqual(g.lowestLevel, 12)
        XCTAssertEqual(g.needs, 2); XCTAssertEqual(g.unread, 1)
        XCTAssertNil(HomeGlance.glance([desk], needs: 0, unread: 0).lowest)
        XCTAssertEqual(HomeGlance.byBattery([desk, laptop, watch, buds, keys]).map(\.name), ["Buds", "Watch", "Keys", "Laptop"])
        XCTAssertEqual(HomeGlance.devicesLine([]), "No devices yet")
        XCTAssertEqual(HomeGlance.devicesLine([desk]), "1 device")
        XCTAssertEqual(HomeGlance.devicesLine([desk, laptop, watch, buds, keys]), "5 devices · 1 offline · Buds at 12%")
        XCTAssertEqual(HomeGlance.devicesLine([desk, keys]), "2 devices") // 80% is not worth a word
    }
}
