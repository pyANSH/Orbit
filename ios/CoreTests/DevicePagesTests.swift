// SPDX-License-Identifier: GPL-3.0-or-later
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// What the Devices tab and a device's page say and offer: DeviceStatus, Attention, DeviceOffer, HeldVolume,
/// ScreenPictureRules.
final class DevicePagesTests: XCTestCase {
    private func dev(_ id: String, pc: Bool = false, online: Bool = true, level: Int? = nil, charging: Bool? = nil,
                     of parent: String? = nil) -> Device {
        var d = Device(id: id, name: id, kind: pc ? "pc" : parent == nil ? "laptop" : "earbuds")
        d.agent = pc
        d.online = online
        d.battery = level.map { Battery(level: $0, charging: charging) }
        if let parent {
            d.parentId = parent
            d.source = "accessory"
            d.connected = online
        }
        return d
    }

    // MARK: state

    func testLine() {
        func line(_ d: Device, paired: Bool = true, reachable: Bool = true) -> String {
            DeviceStatus.line(d, paired: paired, reachable: reachable)
        }
        XCTAssertEqual(line(dev("Desk", pc: true)), "Online")
        XCTAssertEqual(line(dev("Desk", pc: true, online: false)), "Offline")
        XCTAssertEqual(line(dev("Desk", pc: true), reachable: false), "Online, out of reach")
        XCTAssertEqual(line(dev("Desk", pc: true), paired: false, reachable: false), "Online, not paired")
        XCTAssertEqual(line(dev("Buds", of: "Desk")), "Connected")
        XCTAssertEqual(line(dev("Buds", online: false, of: "Desk")), "Not connected")

        var d = dev("Desk", pc: true)
        d.note = "key mismatch"
        XCTAssertEqual(line(d), "Online, key mismatch")
        d.note = "not paired"
        XCTAssertEqual(line(d, paired: false), "Online, not paired", "not said twice")
        d.pending = Pending(action: "shutdown", at: nil)
        XCTAssertEqual(line(d), "Shutting down")
        d.online = false
        XCTAssertNil(DeviceStatus.pending(d), "a PC that is off isn't shutting down")
    }

    func testFactsAreOnlyWhatIsKnown() {
        func facts(_ d: Device, atHome: Bool = false, reachable: Bool = true, features: String? = nil) -> String {
            DeviceStatus.facts(d, paired: true, reachable: reachable, atHome: atHome, features: features)
        }
        XCTAssertEqual(facts(dev("Desk", pc: true)), "Online")
        XCTAssertEqual(facts(dev("Desk", pc: true), atHome: true, features: "9 of 12 features on"),
                       "Online, on your home network, 9 of 12 features on")
        var near = dev("Desk", pc: true)
        near.network = Network(latencyMs: 8)
        XCTAssertEqual(facts(near), "Online, answers in 8 ms")
        XCTAssertEqual(facts(dev("Desk", pc: true), atHome: true, reachable: false), "Online, out of reach")
        XCTAssertEqual(facts(dev("Laptop", level: 81, charging: true)), "Online, battery 81% and charging")
        XCTAssertEqual(facts(dev("Laptop", online: false, level: 40), atHome: true), "Offline")
    }

    func testBattery() {
        XCTAssertFalse(DeviceStatus.charging(dev("Laptop", online: false, level: 40, charging: true)), "a stale answer")
        XCTAssertEqual(DeviceStatus.level(dev("L", level: 150)), 100)
        XCTAssertEqual(DeviceStatus.batteryTone(15, charging: false), .low)
        XCTAssertEqual(DeviceStatus.batteryTone(30, charging: false), .warn)
        XCTAssertEqual(DeviceStatus.batteryTone(31, charging: false), .normal)
        XCTAssertEqual(DeviceStatus.batteryTone(5, charging: true), .normal)
        XCTAssertEqual(DeviceStatus.low(dev("Buds", level: 15, of: "Desk")), 15)
        XCTAssertNil(DeviceStatus.low(dev("Buds", level: 0, of: "Desk")), "0 is a device that doesn't know")
        XCTAssertNil(DeviceStatus.low(dev("Watch", level: 5, charging: true)))
        XCTAssertNil(DeviceStatus.low(dev("Keys", online: false, level: 3)))
    }

    func testLastConnectedOnlyForAnAccessoryThatIsAway() throws {
        let now = try XCTUnwrap(IDs.parseDate("2026-12-28T10:00:00Z"))
        var pad = dev("Pad", online: false, of: "desk")
        XCTAssertNil(DeviceStatus.lastConnected(pad, now: now), "an older PC doesn't say")
        pad.lastConnected = "2026-12-26T10:00:00Z"
        XCTAssertTrue(try XCTUnwrap(DeviceStatus.lastConnected(pad, now: now)).hasPrefix("Last connected "))
        pad.lastConnected = "2026-12-29T10:00:00Z"
        XCTAssertNil(DeviceStatus.lastConnected(pad, now: now), "a PC whose clock is ahead")
        var here = dev("Pad", of: "desk")
        here.lastConnected = "2026-12-26T10:00:00Z"
        XCTAssertNil(DeviceStatus.lastConnected(here, now: now))
    }

    // MARK: attention

    func testAttention() {
        var desk = dev("desk", pc: true)
        desk.pending = Pending(action: "shutdown", at: nil)
        let old = PairedAgent(id: "old", name: "Old PC", host: "192.0.2.1", port: 1)
        let away = "desk: \(Away.notHomeNote)"
        let all = Attention.list([dev("buds", level: 9, of: "desk"), desk], needsPair: [old], homeNetworkOff: false,
                                 error: "shed: no answer\n" + away)
        XCTAssertEqual(all, [.pending(desk), .lowBattery(dev("buds", level: 9, of: "desk"), level: 9), .forgotten(old),
                             .problem("shed: no answer"), .notHome(away)])
        XCTAssertEqual(Set(all.map(\.id)).count, all.count)
        XCTAssertEqual(Attention.list([], needsPair: [], homeNetworkOff: true, error: "desk: no answer"), [.homeNetworkOff],
                       "the reason once, not also what it caused")
        XCTAssertEqual(Attention.list([dev("desk", pc: true)], needsPair: [], homeNetworkOff: false, error: nil), [])
        XCTAssertEqual(Attention.list([], needsPair: [], homeNetworkOff: false, error: away, pasteAsks: true), [.pasteAsks, .notHome(away)])
    }

    // MARK: what is offered

    func testMainPCTiles() {
        func tiles(_ a: [String], online: Bool = true, reachable: Bool = true, screen: Bool = true) -> [DeviceOffer.Tile] {
            DeviceOffer.main(a, online: online, reachable: reachable, screen: screen)
        }
        let all = ["ring", "shutdown", "lock", "sleep", "screen_off", "mute", "wake"]
        XCTAssertEqual(tiles(all), [.action("lock"), .action("sleep"), .action("mute"), .screen])
        XCTAssertEqual(tiles(all, screen: false), [.action("lock"), .action("sleep"), .action("mute"), .action("screen_off")])
        XCTAssertEqual(tiles(["shutdown"], screen: false), [], "nothing that asks first")
        XCTAssertEqual(tiles(all, reachable: false), [])
        XCTAssertEqual(tiles(all, online: false, reachable: false), [.action("wake")])
        XCTAssertEqual(tiles(["lock"], online: false), [])
    }

    func testRowButton() {
        XCTAssertEqual(DeviceOffer.row(["lock", "wake"], online: true, reachable: true), "lock")
        XCTAssertNil(DeviceOffer.row(["lock", "wake"], online: true, reachable: false))
        XCTAssertEqual(DeviceOffer.row(["lock", "wake"], online: false, reachable: false), "wake")
        XCTAssertNil(DeviceOffer.row(["ring"], online: true, reachable: true))
    }

    func testPageControlsLoseNoAction() {
        let all = ["restart", "volume_up", "lock", "play_pause", "sleep", "shutdown", "screen_off", "ring"]
        let c = DeviceOffer.page(all, online: true, slots: 2, player: false, volume: false)
        XCTAssertEqual(c.tiles, ["lock", "sleep"])
        XCTAssertEqual(Set(c.tiles + c.more + c.destructive), Set(all))
        XCTAssertTrue(c.destructive.allSatisfy(Actions.destructive.contains))
        XCTAssertFalse(c.more.contains(where: Actions.destructive.contains))

        let shown = DeviceOffer.page(all, online: true, slots: 2, player: true, volume: true)
        XCTAssertEqual(shown.more, ["screen_off", "ring"])
        XCTAssertFalse(shown.more.contains("play_pause"), "the player on the page has it")
        XCTAssertFalse(shown.more.contains("volume_up"))
        XCTAssertEqual(DeviceOffer.page(["ring"], online: true, slots: 3, player: false, volume: false), .init(tiles: ["ring"]))
        XCTAssertEqual(DeviceOffer.page(all + ["wake"], online: false, slots: 2, player: false, volume: false), .init(tiles: ["wake"]))
    }

    func testLinksAndScreen() {
        var d = dev("desk", pc: true)
        d.actions = ["lock"]
        XCTAssertFalse(DeviceOffer.screen(d, paired: true, reachable: true), "its own switch is off")
        XCTAssertFalse(DeviceOffer.links(d, paired: true, reachable: true).contains(.remote))
        d.actions = ["lock", "screen"]
        XCTAssertTrue(DeviceOffer.screen(d, paired: true, reachable: true))
        XCTAssertFalse(DeviceOffer.screen(d, paired: false, reachable: true))
        XCTAssertTrue(DeviceOffer.links(d, paired: true, reachable: true).contains(.files))
        XCTAssertFalse(DeviceOffer.links(d, paired: true, reachable: true).contains(.commands), "the PC doesn't have it on")
        XCTAssertEqual(DeviceOffer.links(d, paired: true, reachable: false), [])
        d.online = false
        XCTAssertFalse(DeviceOffer.screen(d, paired: true, reachable: true))
        XCTAssertEqual(DeviceOffer.links(d, paired: true, reachable: true), [])
    }

    func testWakeGoesThroughAnotherPC() {
        XCTAssertEqual(Reach.waker(of: "desk", via: "shed", paired: ["desk", "laptop", "shed"], silent: ["desk"]), "shed")
        XCTAssertEqual(Reach.waker(of: "desk", via: "desk", paired: ["desk", "laptop"], silent: ["desk"]), "laptop")
        XCTAssertNil(Reach.waker(of: "desk", via: "desk", paired: ["desk"], silent: []), "a sleeping PC can't wake itself")
        XCTAssertNil(Reach.waker(of: "desk", via: "shed", paired: ["desk", "shed"], silent: ["shed"]))
    }

    func testSeveralPCsNotAtHomeAreOneSentence() {
        let error = [Away.notHomeText("Desk"), Away.notHomeText("Shed")].joined(separator: "\n")
        XCTAssertEqual(Attention.list([], needsPair: [], homeNetworkOff: false, error: error),
                       [.notHome("Desk and Shed are not at home. Add Tailscale to reach them from anywhere.")])
    }

    // MARK: looks (PROTOCOL 69)

    func testFormComesFromThePCThenFromItsKind() {
        XCTAssertEqual(DeviceForm.of(kind: "pc", look: DeviceLook(form: "mini")), .mini)
        XCTAssertEqual(DeviceForm.of(kind: "laptop", look: DeviceLook(form: "hologram")), .laptop, "a newer PC's word")
        XCTAssertEqual(DeviceForm.of(kind: "pc", look: DeviceLook(form: "phone")), .tower, "a PC is no phone")
        XCTAssertNil(DeviceForm.of(kind: "earbuds", look: nil))
        XCTAssertEqual(DeviceFinish.of(os: "darwin", look: nil), .silver)
        XCTAssertEqual(DeviceFinish.of(os: "darwin", look: DeviceLook(finish: "black")), .black)
    }

    func testOldLookImagesGo() {
        let now = DeviceLookFiles.name(device: "a/../b", image: .wallpaper, id: "2")
        let old = DeviceLookFiles.name(device: "a/../b", image: .wallpaper, id: "1")
        let gone = DeviceLookFiles.name(device: "c", image: .picture, id: "1")
        XCTAssertFalse(now.contains("/") || now.contains("."))
        XCTAssertEqual(DeviceLookFiles.stale([now, old, gone], looks: ["a/../b": DeviceLook(wallpaper: "2", picture: "")]), [old, gone])
    }

    // MARK: player

    func testVolumeStaysUnderTheFinger() {
        var v = HeldVolume(40)
        v.heard(45)
        XCTAssertEqual(v.level, 45)
        v.hold()
        v.drag(to: 70)
        v.heard(45)
        XCTAssertEqual(v.level, 70, "a refresh doesn't pull it back")
        let first = v.released()
        v.heard(45)
        XCTAssertEqual(v.level, 70, "nor before the PC has done it")
        v.hold()
        v.drag(to: 200)
        v.settle(first, at: 70)
        XCTAssertEqual(v.level, 100, "the end of the first drag doesn't end the second")
        v.settle(v.released(), at: 98)
        XCTAssertEqual(v.level, 98)
        v.heard(30)
        XCTAssertEqual(v.level, 30)
    }

    func testCover() {
        var m = Media()
        m.art = "data:image/jpeg;base64,AQID"
        XCTAssertEqual(m.artData, Data([1, 2, 3]))
        for bad in [nil, "", "https://example.com/a.jpg", "data:text/html;base64,AQID", "data:image/png,AQID", "data:image/png;base64,***"] {
            m.art = bad
            XCTAssertNil(m.artData, bad ?? "nil")
        }
    }

    // MARK: the kept picture of the screen

    func testScreenPictureAgeAndSize() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        let day: TimeInterval = 24 * 3600
        XCTAssertTrue(ScreenPictureRules.isCurrent(now.addingTimeInterval(-6 * day), now: now))
        XCTAssertFalse(ScreenPictureRules.isCurrent(now.addingTimeInterval(-7 * day), now: now))
        XCTAssertFalse(ScreenPictureRules.isCurrent(now.addingTimeInterval(day), now: now))
        XCTAssertTrue(ScreenPictureRules.size(width: 2560, height: 1440)! == (1280, 720))
        XCTAssertTrue(ScreenPictureRules.size(width: 1000, height: 600)! == (1000, 600), "never larger than it was")
        XCTAssertTrue(ScreenPictureRules.size(width: 10000, height: 1)! == (1280, 1))
        XCTAssertNil(ScreenPictureRules.size(width: 0, height: 5))
    }

    func testScreenPictureFiles() {
        let now = Date()
        XCTAssertFalse(ScreenPictureRules.fileName("../../a:b").contains { "/:".contains($0) })
        XCTAssertNotEqual(ScreenPictureRules.fileName("a:b"), ScreenPictureRules.fileName("a/b"))
        let desk = ScreenPictureRules.fileName("desk"), shed = ScreenPictureRules.fileName("shed"), gone = ScreenPictureRules.fileName("gone")
        let files = [desk: now, shed: now.addingTimeInterval(-8 * 24 * 3600), gone: now, "other.txt": now]
        XCTAssertEqual(Set(ScreenPictureRules.stale(files, paired: ["desk", "shed"], now: now)), [shed, gone, "other.txt"])
    }
}
