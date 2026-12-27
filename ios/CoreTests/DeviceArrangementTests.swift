// SPDX-License-Identifier: GPL-3.0-or-later
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class DeviceArrangementTests: XCTestCase {
    private func dev(_ id: String, pc: Bool = false, online: Bool = true, of parent: String? = nil) -> Device {
        var d = Device(id: id, name: id, kind: pc ? "pc" : parent == nil ? "phone" : "earbuds")
        d.agent = pc
        d.online = online
        if let parent {
            d.parentId = parent
            d.source = "accessory"
            d.connected = online
        }
        return d
    }

    private var defaults: UserDefaults!
    private let suite = "DeviceArrangementTests"

    override func setUp() {
        defaults = UserDefaults(suiteName: suite)
        defaults.removePersistentDomain(forName: suite)
    }

    override func tearDown() { defaults.removePersistentDomain(forName: suite) }

    func testOfflineDevicesKeepTheirPlaceAndNewOnesComeLast() {
        var a = DeviceArrangement()
        a.note([dev("studio", pc: true), dev("tablet"), dev("laptop", pc: true)])
        // The PCs' own list puts an offline device last, and a new one anywhere.
        let now = [dev("watch"), dev("laptop", pc: true), dev("tablet"), dev("studio", pc: true, online: false)]
        XCTAssertEqual(a.groups(now).map(\.id), ["studio", "tablet", "laptop", "watch"])
        a.note(now)
        XCTAssertEqual(a.order, ["studio", "tablet", "laptop", "watch"])
    }

    func testAccessoriesStayWithTheirPC() {
        let list = [dev("buds", of: "studio"), dev("studio", pc: true), dev("mouse", of: "gone")]
        var a = DeviceArrangement()
        XCTAssertEqual(a.groups(list).map(\.id), ["studio", "mouse"], "one whose PC isn't listed stands alone")
        XCTAssertEqual(a.groups(list)[0].accessories.map(\.id), ["buds"])
        a.setHidden("buds", true)
        XCTAssertEqual(a.visible(list)[0].accessories, [])
        a.setHidden("studio", true)
        XCTAssertEqual(a.visible(list).map(\.id), ["mouse"], "hiding a PC hides what belongs to it")
    }

    func testDevicesAPCHidesStayHidden() {
        var secret = dev("secret")
        secret.hidden = true
        var a = DeviceArrangement()
        a.note([secret, dev("tablet")])
        XCTAssertEqual(a.order, ["tablet"])
        XCTAssertEqual(a.groups([secret, dev("tablet")]).map(\.id), ["tablet"])
    }

    func testMainPC() {
        let list = [dev("tablet"), dev("studio", pc: true, online: false), dev("laptop", pc: true), dev("shed", pc: true)]
        var a = DeviceArrangement()
        XCTAssertEqual(a.split(list, paired: ["studio", "laptop"]).main?.id, "laptop", "the first that is on")
        XCTAssertEqual(a.split(list, paired: ["shed"]).main?.id, "shed", "a paired PC before one that can only be woken")
        XCTAssertEqual(a.split([list[0], list[1]], paired: []).main?.id, "studio", "else the first PC")
        XCTAssertNil(a.split([list[0]], paired: []).main)

        a.setMain("studio")
        let chosen = a.split(list, paired: ["studio", "laptop"])
        XCTAssertEqual(chosen.main?.id, "studio", "the chosen one stays, also while it is off")
        XCTAssertEqual(chosen.others.map(\.id), ["tablet", "laptop", "shed"])
        XCTAssertEqual(a.split([list[2]], paired: ["laptop"]).main?.id, "laptop", "while it is gone another takes its place")

        a.setHidden("studio", true)
        XCTAssertNil(a.main)
        a.setMain("studio")
        XCTAssertFalse(a.hidden.contains("studio"), "the main PC can't be hidden")
    }

    func testMoveLeavesDevicesThatAreNotOnScreenInPlace() {
        var a = DeviceArrangement()
        a.note(["a", "gone", "b", "c"].map { dev($0) })
        a.move(["a", "b", "c"], from: [2], to: 0)
        XCTAssertEqual(a.order, ["c", "gone", "a", "b"])
        a.move(["c", "a", "b"], from: [0], to: 3)
        XCTAssertEqual(a.order, ["a", "gone", "b", "c"])
    }

    func testScenes() {
        var a = DeviceArrangement()
        a.hiddenScenes = ["night"]
        XCTAssertEqual(a.scenes(["night", "work"]) { $0 }, ["work"])
        a.showsScenes = false
        XCTAssertEqual(a.scenes(["night", "work"]) { $0 }, [])
    }

    func testStorage() {
        var a = DeviceArrangement.load(from: defaults)
        XCTAssertEqual(a, DeviceArrangement())
        a.note([dev("studio", pc: true), dev("tablet")])
        a.setMain("studio")
        a.setHidden("tablet", true)
        a.hiddenScenes = ["night"]
        a.save(to: defaults)
        XCTAssertEqual(DeviceArrangement.load(from: defaults), a)

        defaults.set(Data("{oops".utf8), forKey: DeviceArrangement.key)
        XCTAssertEqual(DeviceArrangement.load(from: defaults), DeviceArrangement())
        defaults.set(Data(#"{"main":7,"order":["studio"],"hidden":"x"}"#.utf8), forKey: DeviceArrangement.key)
        XCTAssertEqual(DeviceArrangement.load(from: defaults).order, ["studio"], "one broken field doesn't cost the others")
    }

    func testMigrationFromTheOldHome() {
        let off = #"{"v":1,"blocks":[{"id":"devices","on":true},{"id":"shortcuts","on":false}]}"#
        defaults.set(off, forKey: "home_layout")
        defaults.set("orbit", forKey: "homeStyle")
        defaults.set(true, forKey: "homeHoldHint")
        XCTAssertFalse(DeviceArrangement.load(from: defaults).showsScenes)
        for key in DeviceArrangement.oldKeys { XCTAssertNil(defaults.object(forKey: key), key) }

        // Only once: a value that turns up later (a restored backup) changes nothing.
        var a = DeviceArrangement.load(from: defaults)
        a.showsScenes = true
        a.save(to: defaults)
        defaults.set(off, forKey: "home_layout")
        XCTAssertTrue(DeviceArrangement.load(from: defaults).showsScenes)
        XCTAssertNil(defaults.object(forKey: "home_layout"))
    }

    func testMigrationReadsAnything() {
        let same = [nil, "", "{", "[]", "7", #"{"blocks":3}"#, #"{"blocks":[4,null,{"id":"shortcuts"}]}"#,
                    #"{"blocks":[{"id":"shortcuts","on":"no"}]}"#, #"{"blocks":[{"id":"shortcuts","on":true}]}"#]
        for json in same { XCTAssertEqual(DeviceArrangement.migrated(fromHomeLayout: json), DeviceArrangement(), json ?? "nil") }
    }
}
