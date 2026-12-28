// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class ModelTests: XCTestCase {
    func testDevicesDecodeIgnoresUnknownFields() throws {
        let json = """
        {"self":"a1","devices":[
          {"id":"a1","name":"Desk PC","kind":"pc","source":"self","agent":true,"online":true,
           "actions":["shutdown","lock","sleep"],"caps":["power"],"primary":"lock","wake":{"mac":"AA:BB"},"future":1},
          {"id":"acc:bt:F8DF15A1B2C3","name":"WH-1000XM5","kind":"headphones","source":"accessory","agent":false,
           "parentId":"a1","connected":true,"online":true,"battery":{"level":70},"actions":["ring","ring_stop"]}
        ],"time":"2026-11-01T10:00:00Z"}
        """
        let r = try JSONDecoder().decode(DevicesResponse.self, from: Data(json.utf8))
        XCTAssertEqual(r.devices.count, 2)
        XCTAssertTrue(r.devices[1].isAccessory)
        XCTAssertEqual(r.devices[1].battery?.level, 70)
        XCTAssertEqual(Actions.sorted(r.devices[0].actions ?? []), ["lock", "sleep", "shutdown"])
    }

    /// A Mac agent's row as `GET /api/devices` sends it (actions from macBuiltins, PROTOCOL 16 and 22).
    func testMacRowButtons() throws {
        let json = """
        {"id":"m1","name":"MacBook","kind":"laptop","os":"darwin","source":"self","agent":true,"online":true,
         "actions":["shutdown","restart","sleep","lock","logoff","screen_off","cancel","mute","volume_down","volume_up",
                    "play_pause","next","previous","pause_media","ring","ring_stop","keep_awake_on","keep_awake_off",
                    "volume_set","mute_on","mute_off","screen","custom:backup"],
         "customActions":[{"id":"backup","label":"Back up now"}],
         "keepAwake":true,"volume":{"level":35,"muted":false},
         "media":{"app":"Music","title":"Song","artist":"Band","state":"playing","canPrev":true,"canNext":true,"canSeek":false,"at":"2026-11-01T10:00:00Z"},
         "pending":{"action":"shutdown","at":"2026-11-01T10:05:00Z"},"hidden":false,"caps":[],"updatedAt":"2026-11-01T10:00:00Z"}
        """
        let d = try JSONDecoder().decode(Device.self, from: Data(json.utf8))
        XCTAssertEqual(d.media?.line, "Song · Band")
        XCTAssertTrue(d.media?.isPlaying ?? false)
        XCTAssertEqual(d.volume?.level, 35)
        XCTAssertEqual(d.pending?.action, "shutdown")
        let b = Actions.buttons(for: d)
        // Client-side ids and the slider's volume_set are never buttons; keep awake is on, so only "Allow sleep";
        // not muted, so only "Mute" (mute_on) and not the plain toggle as well.
        for hidden in ["screen", "volume_set", "keep_awake_on", "mute_off", "mute"] { XCTAssertFalse(b.contains(hidden), hidden) }
        for shown in ["lock", "keep_awake_off", "mute_on", "custom:backup", "shutdown"] { XCTAssertTrue(b.contains(shown), shown) }
        XCTAssertEqual(b.first, "lock")
        XCTAssertEqual(Actions.label("custom:backup", custom: d.customActions), "Back up now")
        XCTAssertEqual(Actions.label("custom:gone", custom: d.customActions), "gone")
        XCTAssertEqual(Actions.label("keep_awake_off"), "Allow sleep")
    }

    /// Gaming mode (PROTOCOL 18.1): one button, the one that changes it.
    func testGamingModeButton() {
        var d = Device(id: "p", name: "PC", actions: ["lock", "gaming_on", "gaming_off"])
        XCTAssertEqual(Actions.buttons(for: d), ["lock", "gaming_on"])
        d.gaming = true
        XCTAssertEqual(Actions.buttons(for: d), ["lock", "gaming_off"])
        XCTAssertEqual(Actions.label("gaming_on"), "Gaming mode")
    }

    /// Coding mode (PROTOCOL 53): buttons only while the PC reports it, the one that changes it; the status line.
    func testCodingMode() throws {
        var d = Device(id: "p", name: "PC", actions: ["lock", "coding_on", "coding_off"])
        XCTAssertEqual(Actions.buttons(for: d), ["lock"]) // feature off on the PC: no codingMode
        d.codingMode = CodingMode(on: false, schedule: "auto")
        XCTAssertEqual(Actions.buttons(for: d), ["lock", "coding_on"])
        d.codingMode = CodingMode(on: true, source: "auto")
        XCTAssertEqual(Actions.buttons(for: d), ["lock", "coding_off"])
        XCTAssertEqual(Actions.label("coding_on"), "Coding mode")

        let json = """
        {"id":"p","name":"PC","codingMode":{"on":true,"source":"manual","until":"2026-12-13T16:30:00Z","schedule":"auto","watts":96.4,"costToday":11.2,"currency":"INR","future":1}}
        """
        let pc = try JSONDecoder().decode(Device.self, from: Data(json.utf8))
        let now = IDs.parseDate("2026-12-13T14:00:00Z")!
        let tz = TimeZone(identifier: "Asia/Kolkata")!
        XCTAssertEqual(pc.codingMode?.line(now: now, timeZone: tz), "Coding mode · until 22:00 · 96 W · ₹11 today")
        XCTAssertEqual(CodingMode(on: true, source: "auto").line(now: now, timeZone: tz), "Coding mode · auto")
        XCTAssertEqual(CodingMode(on: false, source: "pause", pausedUntil: "2026-12-13T14:20:00Z").line(now: now, timeZone: tz), "Coding mode · paused")
        XCTAssertEqual(CodingMode(on: false, schedule: "auto").line(now: now, timeZone: tz), "")
    }

    func testOlderAgentKeepsPlainMute() {
        let d = Device(id: "p", name: "PC", actions: ["mute", "lock"], volume: Volume(level: 10, muted: false))
        XCTAssertEqual(Actions.buttons(for: d), ["lock", "mute"])
    }

    func testScenesAndAgentMessages() throws {
        let s = try JSONDecoder().decode(ScenesResponse.self, from: Data("""
        {"scenes":[{"id":"s:1","name":"Goodnight","icon":"moon","steps":[{"deviceId":"a1","action":"lock"},{"deviceId":"a1","action":"shutdown","delaySec":60}],"updatedAt":"2026-11-01T10:00:00Z"},
                   {"id":"s:2","name":"Music","steps":[{"deviceId":"a1","action":"play_pause"}]}]}
        """.utf8))
        XCTAssertTrue(s.scenes[0].isDestructive)
        XCTAssertFalse(s.scenes[1].isDestructive)

        let m = try JSONDecoder().decode(AgentMsgList.self, from: Data("""
        {"messages":[{"id":"q1","kind":"question","agent":"Claude Code","title":"Deploy?","body":"**Now**","options":["Yes","No"],
          "state":"open","device":"Desk","created":"2026-11-01T10:00:00.123Z","read":false,"expires":"2026-11-01T10:10:00Z"},
          {"id":"q2","kind":"question","title":"Name?","state":"open","created":"2026-11-01T10:00:00Z","read":true},
          {"id":"r1","kind":"report","title":"Done","state":"done","created":"2026-11-01T09:00:00Z","read":true}],"unread":1}
        """.utf8))
        XCTAssertTrue(m.messages[0].isOpen)
        XCTAssertFalse(m.messages[0].takesText)
        XCTAssertTrue(m.messages[1].takesText, "a question without answer buttons always takes text")
        XCTAssertFalse(m.messages[2].isOpen)
        XCTAssertNotNil(IDs.parseDate(m.messages[0].created))
        XCTAssertNotNil(IDs.parseDate(m.messages[1].created))
    }

    func testInbox() throws {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        let t = IDs.iso(now)
        let msgs = try JSONDecoder().decode(InboxResponse.self, from: Data("""
        {"msgs":[
          {"id":"1111111111111111","type":"clipboard","from":"a1","fromName":"Desk PC","to":"ios-1","time":"\(t)","body":{"text":"hello"}},
          {"id":"2222222222222222","type":"clipboard","from":"a1","fromName":"Desk PC","to":"*","time":"\(t)","body":{"text":"123456","sensitive":true}},
          {"id":"3333333333333333","type":"share","from":"a1","fromName":"Desk PC","to":"*","time":"\(t)","body":{"kind":"url","url":"https://example.com/a"}},
          {"id":"4444444444444444","type":"share","from":"a1","to":"*","time":"\(t)","body":{"kind":"url","url":"javascript:alert(1)"}},
          {"id":"5555555555555555","type":"ring","from":"a1","fromName":"Desk PC","to":"ios-1","time":"\(t)"},
          {"id":"6666666666666666","type":"ring","from":"a1","to":"ios-1","time":"\(t)","body":{"target":"acc:bt:AA"}},
          {"id":"7777777777777777","type":"notification","from":"android-1","to":"*","time":"\(t)","body":{"title":"x"}},
          {"id":"1111111111111111","type":"clipboard","from":"a2","fromName":"Laptop","to":"*","time":"\(t)","body":{"text":"hello"}}
        ]}
        """.utf8)).msgs
        var s = InboxState()
        s.apply(msgs, now: now)
        XCTAssertEqual(s.received.map(\.kind), [.link, .clipboard, .clipboard], "newest first; the duplicate id from a second PC is dropped")
        XCTAssertTrue(s.received[1].sensitive)
        XCTAssertEqual(s.received[2].text, "hello")
        XCTAssertEqual(s.received[2].from, "Desk PC")
        XCTAssertTrue(s.isRinging(now))
        XCTAssertFalse(s.isRinging(now.addingTimeInterval(31)), "a ring stops by itself after 30 s")
        s.apply([Msg(id: "8888888888888888", type: "ring_stop", to: "ios-1", time: t)], now: now)
        XCTAssertFalse(s.isRinging(now))
        // A ring that waited on the PC for more than 2 minutes is over.
        s.apply([Msg(id: "9999999999999999", type: "ring", to: "ios-1", time: IDs.iso(now.addingTimeInterval(-300)))], now: now)
        XCTAssertFalse(s.isRinging(now))
        s.history.remove(s.received[0].id, now: now)
        XCTAssertEqual(s.received.count, 2)
    }

    func testOutgoing() throws {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        let link = InboxState.outgoingText(" https://example.com/x?y=1 ", to: "*", from: "ios-1", now: now)
        XCTAssertEqual(link.type, "share")
        XCTAssertEqual(link.body?.kind, "url")
        XCTAssertEqual(link.body?.url, "https://example.com/x?y=1")
        XCTAssertEqual(link.id.count, 16)
        let text = InboxState.outgoingText("see https://example.com", to: "a1", from: "ios-1", now: now)
        XCTAssertEqual(text.type, "share")
        XCTAssertEqual(text.body?.kind, "text")
        XCTAssertEqual(text.body?.text, "see https://example.com")
        XCTAssertEqual(text.to, "a1")
        let json = String(decoding: try JSONEncoder().encode(text), as: UTF8.self)
        XCTAssertTrue(json.contains(#""type":"share""#), json)
        let copied = InboxState.outgoingText(" https://example.com ", to: "*", from: "ios-1", now: now, clipboard: true)
        XCTAssertEqual(copied.type, "clipboard")
        XCTAssertEqual(copied.body?.text, " https://example.com ")
        XCTAssertNil(copied.body?.kind)
        XCTAssertFalse(InboxState.isWebLink("file:///etc/passwd"))
        XCTAssertFalse(InboxState.isWebLink("https://"))
    }

    func testPrivacyLine() {
        XCTAssertEqual(Privacy.line, "Your data stays on your own devices: on your home Wi-Fi, or over Tailscale if you add it for away from home. Nothing is sent to us or shared with anyone else.")
    }
}
