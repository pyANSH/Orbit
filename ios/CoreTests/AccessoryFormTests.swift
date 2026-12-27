// SPDX-License-Identifier: GPL-3.0-or-later
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class AccessoryFormTests: XCTestCase {
    func testTheNameTellsWhichOneItIs() {
        for (kind, name, want) in [
            ("earbuds", "Alex’s AirPods Max", AccessoryForm.airPodsMax), ("earbuds", "Alex’s AirPods Pro", .airPodsPro),
            ("earbuds", "AirPods", .airPods), ("earbuds", "Galaxy Buds3", .earbuds), ("headphones", "WH-1000XM5", .headphones),
            ("mouse", "MX Master 3S", .ergonomicMouse), ("mouse", "Magic Mouse", .flatMouse), ("mouse", "M720", .mouse),
            ("other", "Magic Trackpad", .trackpad), ("other", "Play 75 BT1", .keyboard), ("controller", "Xbox Wireless Controller", .controller),
        ] { XCTAssertEqual(AccessoryForm.of(kind: kind, name: name), want, name) }
        XCTAssertNil(AccessoryForm.of(kind: "other", name: "Thermometer"))
    }

    func testAnAccessorysPageOffersItsPictureEvenWhenItIsAway() {
        var d = Device(id: "a", name: "AirPods")
        d.source = "accessory"
        XCTAssertEqual(DeviceOffer.links(d, paired: false, reachable: false), [.look])
    }

    func testTheShelfHasWhatIsHereFirstAndShortNames() {
        func dev(_ id: String, _ name: String, _ connected: Bool) -> Device {
            var d = Device(id: id, name: name)
            d.source = "accessory"
            d.online = true
            d.connected = connected
            return d
        }
        let s = AccessoryShelf([dev("a", "Alex’s AirPods Pro", false), dev("b", "MX Master 3S", true), dev("c", "Alex's Watch", true), dev("d", "Sam’s Watch", false)])
        XCTAssertEqual(s.here.map(\.name), ["MX Master 3S", "Alex's Watch"], "two watches keep their owners")
        XCTAssertEqual(s.away.map(\.name), ["AirPods Pro", "Sam’s Watch"])
        XCTAssertEqual(AccessoryShelf.short("Bose"), "Bose")
    }
}
