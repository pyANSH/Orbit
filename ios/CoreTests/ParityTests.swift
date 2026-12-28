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

/// The iPhone's Android-parity features: clipboard sync, commands, Home, calendar, battery, Do Not Disturb sync and
/// screenshots (Core only; fakes, nothing reaches a PC).
final class ParityTests: XCTestCase {
    private var suite = ""

    override func setUp() {
        suite = "parity-tests-\(UUID().uuidString)"
        OrbitOff.store = UserDefaults(suiteName: suite)!
    }

    override func tearDown() {
        OrbitOff.store.removePersistentDomain(forName: suite)
        OrbitOff.store = .standard
    }

    private func client(_ t: FakeTransport) -> AgentClient {
        var c = AgentClient(host: "100.101.102.103", port: 17800, token: "tok", name: "Desk")
        c.transport = t
        c.tailscaleUp = { true }
        return c
    }

    private func body(_ req: URLRequest?) throws -> [String: Any] {
        try XCTUnwrap(JSONSerialization.jsonObject(with: try XCTUnwrap(req?.httpBody)) as? [String: Any])
    }

    // MARK: Features

    func testNewFeaturesThatNeedAPermissionStartOff() {
        XCTAssertFalse(Features.isOn("calendar"))
        XCTAssertFalse(Features.isOn("clipboard"))
        XCTAssertFalse(Features.isOn("screenshots"))
        XCTAssertTrue(Features.isOn("remote"))
        XCTAssertTrue(Features.isOn("commands"))
        Features.set("calendar", on: true)
        XCTAssertTrue(Features.isOn("calendar"))
        Features.set("calendar", on: false)
        XCTAssertFalse(Features.isOn("calendar"))
        Features.set("home", on: false)
        XCTAssertFalse(Features.isOn("home"))
    }

    // MARK: Clipboard sync

    func testPasteQuestionShowsInHowLongTheReadTook() {
        XCTAssertEqual(ClipSync.asked(waited: .seconds(2), types: ["public.utf8-plain-text"]), true)
        XCTAssertEqual(ClipSync.asked(waited: .milliseconds(5), types: ["public.utf8-plain-text"]), false)
        XCTAssertNil(ClipSync.asked(waited: .seconds(2), types: [ClipSync.remoteType]), "waiting for the other device")
    }

    func testClipSyncSendsOnlyNewTextAndNeverAnEcho() {
        var c = ClipSync()
        XCTAssertFalse(c.changed(5), "the first look only records")
        XCTAssertFalse(c.changed(5))
        XCTAssertTrue(c.changed(6))
        XCTAssertTrue(c.shouldSend("hello", hash: "h1", types: ["public.utf8-plain-text"]))
        XCTAssertFalse(c.shouldSend("hello", hash: "h1", types: []), "same text twice")
        XCTAssertFalse(c.shouldSend("pw", hash: "h2", types: [ClipSync.concealedType]), "a password manager's secret")
        XCTAssertFalse(c.shouldSend("  \n", hash: "h3", types: []))
        XCTAssertFalse(c.shouldSend(String(repeating: "a", count: ClipSync.maxBytes + 1), hash: "h4", types: []))
        c.received(hash: "h5", changeCount: 9)
        XCTAssertFalse(c.changed(9), "Orbithread's own write isn't a change")
        XCTAssertFalse(c.shouldSend("from pc", hash: "h5", types: []), "never sent back")

        let m = ClipSync.message("hello", hash: "h1", from: "ios-1", now: Date())
        XCTAssertEqual(m.type, "clipboard")
        XCTAssertEqual(m.to, "*")
        XCTAssertEqual(m.body?.auto, true)
        XCTAssertEqual(m.body?.hash, "h1")
    }

    func testAnAutomaticClipGoesOnTheClipboardOnlyWithTheFeatureOn() {
        let m = Msg(id: "a1", type: "clipboard", from: "pc", fromName: "Desk", to: "*", time: IDs.iso(Date()),
                    body: MsgBody(text: "copied", auto: true, hash: "hh"))
        var off = InboxState()
        off.apply([m], now: Date())
        XCTAssertNil(off.autoClip)
        XCTAssertEqual(off.received.count, 1, "off: shown, copied on a tap as before")

        Features.set("clipboard", on: true)
        var on = InboxState()
        on.apply([m], now: Date())
        XCTAssertTrue(on.received.isEmpty)
        XCTAssertEqual(on.takeAutoClip()?.text, "copied")
        XCTAssertNil(on.takeAutoClip(), "once")

        var secret = InboxState()
        var s = m
        s.id = "a2"
        s.body?.sensitive = true
        secret.apply([s], now: Date())
        XCTAssertNil(secret.autoClip, "a code is never applied by itself")
    }

    // MARK: Commands

    func testCommandsWordsAndRoutes() async throws {
        XCTAssertTrue(RunCommands.validId("abcd1234"))
        XCTAssertFalse(RunCommands.validId("../x"))
        XCTAssertFalse(RunCommands.validId("ABCD"))
        XCTAssertEqual(RunCommands.word("failed", exit: 3), "Failed, exit 3")
        XCTAssertEqual(RunCommands.took(48_000), "48 s")
        XCTAssertEqual(RunCommands.took(185_000), "3 min 5 s")
        XCTAssertEqual(RunCommands.took(400), "0.4 s")
        XCTAssertEqual(RunCommands.line(nil), "Not run yet")
        XCTAssertEqual(RunCommands.line(PhoneRun(id: "r", state: "done", exit: 0, ms: 2000)), "Worked in 2 s")
        XCTAssertTrue(RunCommands.offered(PCFeatures(on: ["commands"], off: [])))
        XCTAssertFalse(RunCommands.offered(PCFeatures(on: [], off: ["commands"])))
        XCTAssertFalse(RunCommands.offered(nil))

        let t = FakeTransport([
            .success((200, #"{"commands":[{"id":"abcd1234","name":"Build","oneTap":true}],"ask":true}"#)),
            .success((200, #"{"id":"run1","state":"running","ms":10}"#)),
        ])
        let list = try await client(t).commands()
        XCTAssertEqual(list.commands?.first?.title, "Build")
        XCTAssertEqual(list.ask, true)
        let run = try await client(t).startCommand("abcd1234")
        XCTAssertTrue(run.isRunning)
        XCTAssertEqual(t.sent.last?.url?.path, "/api/run/commands/abcd1234")
        XCTAssertEqual(t.sent.last?.httpMethod, "POST")
        do {
            _ = try await client(t).startCommand("../etc")
            XCTFail("a bad id reached a URL")
        } catch {}
        XCTAssertEqual(t.count, 2)
    }

    // MARK: Home

    func testHomeGroupsLinesAndControl() async throws {
        let json = #"{"on":true,"running":true,"devices":[{"id":"l1","name":"Desk lamp","kind":"light","state":{"online":true,"on":true,"brightness":40}},{"id":"s1","name":"Door","kind":"sensor","armed":true,"state":{"online":true,"sensor":"open"}},{"id":"x","name":"Hidden","kind":"plug","hidden":true},{"id":"w","name":"Weird","kind":"toaster","state":{"online":false}}],"cameras":[{"id":"c1","name":"Porch","armed":true,"motion":{"watching":true}}],"scenes":[{"id":"sc","name":"Movie"}]}"#
        let v = try JSONDecoder().decode(HomeState.self, from: Data(json.utf8))
        let g = SmartHome.groups(v.devices ?? [])
        XCTAssertEqual(g.map(\.0), ["Lights", "Sensors", "Other"])
        XCTAssertEqual(SmartHome.line(v.devices![0]), "On · 40%")
        XCTAssertEqual(SmartHome.line(v.devices![1]), "Open · armed")
        XCTAssertEqual(SmartHome.line(v.devices![3]), "Offline")
        XCTAssertTrue(SmartHome.switchable(v.devices![0]))
        XCTAssertFalse(SmartHome.switchable(v.devices![1]))
        XCTAssertEqual(SmartHome.motionLine(v.cameras![0]), "Watching for motion")
        XCTAssertEqual(SmartHome.nudge(21.3, up: true), 22)

        let t = FakeTransport([.success((200, #"{"online":true,"on":false}"#))])
        let s = try await client(t).homeControl("l1", HomeCommand(on: false))
        XCTAssertEqual(s.on, false)
        XCTAssertEqual(t.sent.first?.url?.path, "/api/home/devices/l1/control")
        let b = try body(t.sent.first)
        XCTAssertEqual(b["on"] as? Bool, false)
        XCTAssertNil(b["toggle"], "only the fields set are sent")
    }

    func testHomeProtectedAsksFirst() throws {
        let json = #"{"id":"p1","name":"Fridge","kind":"plug","protected":true,"state":{"online":true,"on":true}}"#
        let d = try JSONDecoder().decode(HomeDevice.self, from: Data(json.utf8))
        XCTAssertTrue(SmartHome.needsConfirm(d, HomeCommand(on: false)))
        XCTAssertTrue(SmartHome.needsConfirm(d, HomeCommand(toggle: true)))
        XCTAssertFalse(SmartHome.needsConfirm(d, HomeCommand(on: false, confirm: true)))
        XCTAssertFalse(SmartHome.needsConfirm(d, HomeCommand(on: true)))
        var open = d
        open.protected = nil
        XCTAssertFalse(SmartHome.needsConfirm(open, HomeCommand(on: false)))
    }

    // MARK: Calendar

    func testCalendarBuildsTheSameListAsAndroid() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        func row(_ id: String, _ begin: TimeInterval, _ len: TimeInterval, title: String? = "Standup", allDay: Bool = false,
                 declined: Bool = false, location: String? = nil, notes: String? = nil) -> CalendarSync.Row {
            CalendarSync.Row(eventId: id, begin: now.addingTimeInterval(begin), end: now.addingTimeInterval(begin + len), title: title,
                             location: location, notes: notes, url: nil, allDay: allDay, busy: true, cancelled: false, declined: declined)
        }
        let rows = [
            row("b", 3600, 900, title: " \u{7}Review\n"),
            row("a", 600, 900, location: "Room 4", notes: "Join https://example.com/x then https://meet.google.com/abc-defg-hij."),
            row("c", -7200, 900), // ended
            row("d", 100, 900, allDay: true),
            row("e", 100, 900, declined: true),
            row("f", 100, 0), // zero length
            row("a", 600, 900), // the same occurrence twice
            row("g", 7200, 900, title: ""),
        ]
        let ev = CalendarSync.build(rows, now: now)
        XCTAssertEqual(ev.map(\.title), ["Standup", "Review", "Busy"])
        XCTAssertEqual(ev[0].url, "https://meet.google.com/abc-defg-hij")
        XCTAssertEqual(ev[0].location, "Room 4")
        XCTAssertEqual(ev[0].id, "a:\(Int64(now.addingTimeInterval(600).timeIntervalSince1970 * 1000))")
        XCTAssertNil(ev[1].url)
        XCTAssertEqual(MeetingLinks.find("http://zoom.us/j/1", "see https://acme.zoom.us/j/123)."), "https://acme.zoom.us/j/123")
        XCTAssertEqual(MeetingLinks.service("https://teams.microsoft.com/l/x"), "Microsoft Teams")

        let m = CalendarSync.message(ev, from: "ios-1", now: now)
        XCTAssertEqual(m.type, "calendar_sync")
        XCTAssertEqual(m.body?.events?.count, 3)
        XCTAssertTrue(CalendarSync.due(ev, last: nil, lastAt: nil, now: now))
        XCTAssertFalse(CalendarSync.due(ev, last: ev, lastAt: now, now: now.addingTimeInterval(60)))
        XCTAssertFalse(CalendarSync.due([], last: ev, lastAt: now, now: now.addingTimeInterval(5)), "10 s apart")
        XCTAssertTrue(CalendarSync.due([], last: ev, lastAt: now, now: now.addingTimeInterval(11)))
        XCTAssertTrue(CalendarSync.due(ev, last: ev, lastAt: now, now: now.addingTimeInterval(CalendarSync.period)))
    }

    // MARK: Battery, Do Not Disturb, screenshots

    func testBatteryWatchTellsOncePerCrossing() {
        var w = BatteryWatch()
        func d(_ lvl: Int, charging: Bool = false) -> Device {
            Device(id: "pc", name: "Laptop", online: true, battery: Battery(level: lvl, charging: charging))
        }
        XCTAssertEqual(w.check([d(40)], phoneId: "ios-1").count, 0)
        XCTAssertEqual(w.check([d(15)], phoneId: "ios-1").map(\.id), ["pc"])
        XCTAssertEqual(w.check([d(12)], phoneId: "ios-1").count, 0, "once")
        XCTAssertEqual(w.check([d(12, charging: true)], phoneId: "ios-1").count, 0)
        XCTAssertEqual(w.check([d(11)], phoneId: "ios-1").count, 1, "again after charging")
        XCTAssertEqual(w.check([Device(id: "ios-1", name: "Me", battery: Battery(level: 3))], phoneId: "ios-1").count, 0)

        let r = PhoneBattery.report(id: "ios-1", name: "iPhone", version: "5", level: 140, charging: true, now: Date())
        XCTAssertEqual(r.battery?.level, 100)
        XCTAssertEqual(r.os, "ios")
    }

    func testDndSyncMessage() {
        let m = DndSync.message(on: true, phoneId: "ios-1", now: Date())
        XCTAssertEqual(m.type, "dnd_sync")
        XCTAssertEqual(m.to, "*")
        XCTAssertEqual(m.body?.on, true)
        XCTAssertEqual(m.body?.device, "ios-1")
        XCTAssertNotNil(m.body?.at)
    }

    func testScreenshotWatchSendsEachNewOneOnce() async throws {
        let now = Date()
        var w = ScreenshotWatch()
        let old = now.addingTimeInterval(-3600), new = now.addingTimeInterval(-5)
        XCTAssertEqual(w.pick([("old", old), ("new", new)], now: now), ["new"], "the first look ever: only under a minute old")
        w.done("new")
        w.finished(now)
        XCTAssertEqual(w.pick([("old", old), ("new", new), ("next", now)], now: now), ["next"])
        w.done("next")
        w.finished(now)
        // Back after ten minutes away: what was taken meanwhile goes, once.
        let later = now.addingTimeInterval(600)
        var back = ScreenshotWatch(since: w.since)
        XCTAssertEqual(back.pick([("away", now.addingTimeInterval(300)), ("before", now.addingTimeInterval(-300))], now: later), ["away"])
        // One that didn't get there is picked again, also after Orbit started again; the one that did isn't.
        let two: [(id: String, created: Date?)] = [("b", later), ("a", later.addingTimeInterval(-9))]
        XCTAssertEqual(back.pick(two, now: later), ["a", "b"], "oldest first")
        back.done("a")
        var again = try JSONDecoder().decode(ScreenshotWatch.self, from: JSONEncoder().encode(back))
        XCTAssertEqual(again.pick(two, now: later.addingTimeInterval(3600)), ["b"])
        // More than ten between two looks: all of them.
        let many = (0..<25).map { (id: "m\($0)", created: Date?.some(later.addingTimeInterval(Double($0)))) }
        XCTAssertEqual(again.pick(many, now: later.addingTimeInterval(60)).count, 25)
        // Switched off, or another PC chosen: what was taken until then never goes.
        again.skip(to: later.addingTimeInterval(100))
        XCTAssertEqual(again.pick(two + many, now: later.addingTimeInterval(120)), [])
        again.finished(later.addingTimeInterval(120))
        XCTAssertEqual(again.pick(two + many, now: later.addingTimeInterval(130)), [], "finishing a look doesn't go back before it")

        for s in [400, 403, 413, 415] { XCTAssertTrue(ScreenshotWatch.final(s), "\(s)") }
        for s in [nil, 401, 408, 409, 429, 500, 503, 507] as [Int?] { XCTAssertFalse(ScreenshotWatch.final(s), "\(s ?? 0)") }

        let tz = TimeZone(identifier: "UTC")!
        XCTAssertEqual(ScreenshotWatch.name(Date(timeIntervalSince1970: 0), ext: "png", timeZone: tz), "Screenshot 1970-01-01 00.00.00.png")

        let t = FakeTransport([.success((200, #"{"ok":true,"saved":"a.png"}"#))])
        let r = try await client(t).phoneScreenshot(Data([0x89, 0x50]), name: "Screenshot 1.png")
        XCTAssertEqual(r.saved, "a.png")
        XCTAssertEqual(t.sent.first?.value(forHTTPHeaderField: "X-Orbit-Name"), "Screenshot%201.png")
    }

    // MARK: Camera (PROTOCOL 29)

    func testBacklogKeepsTheRestOfABegunRecord() throws {
        var b = RecordBacklog(max: 100)
        let one = CameraLink.record(type: 2, Data(repeating: 1, count: 40)), two = CameraLink.record(type: 2, Data(repeating: 2, count: 32))
        XCTAssertTrue(b.add(one))
        XCTAssertTrue(b.add(two))
        var wire = Data(try XCTUnwrap(b.first).prefix(10))
        b.wrote(10)
        XCTAssertFalse(b.add(Data(count: 60)), "over the limit")
        XCTAssertEqual(b.records.count, 1, "only the begun record's rest stays")
        XCTAssertEqual(b.bytes, one.count - 10)
        XCTAssertTrue(b.add(CameraLink.keepAlive))
        while let f = b.first { wire.append(f); b.wrote(f.count) }
        XCTAssertEqual(wire, one + CameraLink.keepAlive, "the PC reads whole records")
        XCTAssertEqual(b.bytes, 0)

        XCTAssertTrue(b.add(two))
        XCTAssertFalse(b.add(Data(count: 99)))
        XCTAssertTrue(b.isEmpty, "nothing begun: everything goes")
    }

    func testStoppingACommandTakesThePCsOk() async throws {
        let t = FakeTransport([.success((200, #"{"ok":true}"#))])
        try await client(t).stopCommand("r1abcd")
        XCTAssertEqual(t.sent.first?.url?.path, "/api/run/runs/r1abcd/stop")
        XCTAssertTrue(RunCommands.gone(APIError(message: "", kind: .http(404))))
        XCTAssertFalse(RunCommands.gone(APIError(message: "", kind: .http(503))))
        XCTAssertFalse(RunCommands.gone(APIError(message: "", kind: .unreachable)))
    }

    func testCameraAskOnlyFromAPairedPCWithATicket() {
        let now = Date()
        func m(_ from: String, _ body: MsgBody, age: TimeInterval = 0) -> Msg {
            Msg(id: IDs.hex(8), type: "media_link", from: from, fromName: "Desk", to: "ios-1", time: IDs.iso(now.addingTimeInterval(-age)), body: body)
        }
        let start = MsgBody(kind: "camera", op: "start", ticket: "t1", facing: "front")
        XCTAssertEqual(CameraLink.ask(m("pc", start), pairedPCs: ["pc"], now: now)?.ticket, "t1")
        XCTAssertEqual(CameraLink.ask(m("pc", start), pairedPCs: ["pc"], now: now)?.facing, "front")
        XCTAssertNil(CameraLink.ask(m("other", start), pairedPCs: ["pc"], now: now), "not a paired PC")
        XCTAssertNil(CameraLink.ask(m("pc", start, age: 300), pairedPCs: ["pc"], now: now), "too old")
        XCTAssertNil(CameraLink.ask(m("pc", MsgBody(kind: "camera", op: "start")), pairedPCs: ["pc"], now: now), "no ticket")
        XCTAssertNil(CameraLink.ask(m("pc", MsgBody(kind: "mic", op: "start", ticket: "t")), pairedPCs: ["pc"], now: now))
        XCTAssertEqual(CameraLink.ask(m("pc", MsgBody(kind: "camera", on: true, op: "torch")), pairedPCs: ["pc"], now: now)?.torch, true)

        var inbox = InboxState()
        inbox.apply([m("pc", start)], now: now)
        XCTAssertEqual(inbox.takeMediaLinks().count, 1)
        XCTAssertTrue(inbox.takeMediaLinks().isEmpty)
    }

    func testCameraRecordsParseAsTheViewerReadsThem() throws {
        let sps = Data([0x67, 0x42, 0xe0, 0x1f, 0xaa]), pps = Data([0x68, 0xce])
        let avcc = Data([0, 0, 0, 2, 0x65, 0x88, 0, 0, 0, 1, 0x06])
        let au = try XCTUnwrap(CameraLink.annexB(avcc, parameterSets: [sps, pps]))
        XCTAssertEqual([UInt8](au), [0, 0, 0, 1, 0x67, 0x42, 0xe0, 0x1f, 0xaa, 0, 0, 0, 1, 0x68, 0xce, 0, 0, 0, 1, 0x65, 0x88, 0, 0, 0, 1, 0x06])
        XCTAssertNil(CameraLink.annexB(Data([0, 0, 0, 9, 1])), "a length past the end")
        XCTAssertEqual(CameraLink.codec(sps: sps), "avc1.42e01f")

        let cfg = CameraConfig(codec: "avc1.42e01f", w: 1280, h: 720, fps: 30, kbps: 2500, encoder: "VideoToolbox", hw: true,
                               facing: "back", torch: false, rotation: 90, torchAvailable: true)
        let stream = CameraLink.config(cfg) + CameraLink.frame(key: true, captureMs: 1234, au) + CameraLink.keepAlive
        let recs = try VideoParser().feed(stream)
        XCTAssertEqual(recs.count, 3)
        if case .config(let c) = recs[0] { XCTAssertEqual(c.w, 1280) } else { XCTFail("config first") }
        XCTAssertEqual(recs[1], .frame(key: true, captureMs: 1234, data: [UInt8](au)))
        XCTAssertEqual(recs[2], .keepAlive)
    }
}
