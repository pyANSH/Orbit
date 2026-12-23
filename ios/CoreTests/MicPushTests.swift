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

final class MicLinkTests: XCTestCase {
    func testPCM16() {
        XCTAssertEqual(MicLink.pcm16([0, 1, -1, 2, .nan, 0.5]), Data([0, 0, 0xFF, 0x7F, 0x01, 0x80, 0xFF, 0x7F, 0, 0, 0x00, 0x40]))
    }

    func testBacklogKeepsWholeSamplesAndDropsTheOldest() {
        var b = AudioBacklog(max: 6)
        b.append(Data([1, 2, 3, 4]))
        b.append(Data([5, 6, 7, 8]))
        XCTAssertEqual(b.data, Data([3, 4, 5, 6, 7, 8]))
        XCTAssertEqual(b.take(3), Data([3, 4]))
        b.putBack(Data([9]))
        XCTAssertEqual(b.data.count % 2, 0)
        XCTAssertEqual(b.take(100), Data([9, 5, 6, 7]))
        XCTAssertTrue(b.isEmpty)
    }

    func testRequests() async throws {
        let t = FakeTransport([.success((409, #"{"error":"no virtual cable on this PC"}"#)), .success((200, #"{"stream":"st1","kind":"mic","rate":16000,"channels":1}"#))])
        var c = AgentClient(host: "100.64.0.9", port: 17800, token: "tok", name: "Desk")
        c.transport = t
        c.tailscaleUp = { true }
        do {
            _ = try await c.startMic()
            XCTFail("409 accepted")
        } catch {
            XCTAssertEqual(MicLink.explain(error, pc: "Desk"), MicLink.noCableHint("Desk"))
        }
        let s = try await c.startMic()
        XCTAssertEqual(s.stream, "st1")
        let body = try JSONDecoder().decode(PhoneLinkRequest.self, from: try XCTUnwrap(t.sent[1].httpBody))
        XCTAssertEqual(body.kind, "mic")
        let up = try c.micUploadRequest(stream: s.stream)
        XCTAssertEqual(up.url?.absoluteString, "http://100.64.0.9:17800/api/phone/link/mic?stream=st1")
        XCTAssertEqual(up.value(forHTTPHeaderField: "Content-Type"), "audio/L16; rate=16000; channels=1")
        XCTAssertEqual(up.value(forHTTPHeaderField: "Authorization"), "Bearer tok")
        c.tailscaleUp = { false }
        XCTAssertThrowsError(try c.micUploadRequest(stream: "st1"))
    }
}

final class PushWireTests: XCTestCase {
    let now = Date(timeIntervalSince1970: 1_800_000_000)

    func msg(_ k: String, pc: String = "desk1", s: Int64 = 1_800_000_000, e: Int64? = nil, b: String? = "Body") -> PushMessage {
        PushMessage(v: 1, k: k, id: "m1", pc: pc, pn: "Desk", a: "Claude Code", t: "Deploy now?", b: b, o: ["Yes", "No"], s: s)
            .with { $0.e = e }
    }

    func testDecodeWithPadding() {
        let raw = #"{"v":1,"k":"question","id":"m1","pc":"desk1","pn":"Desk","t":"Deploy now?","o":["Yes","No"],"s":1800000000}"#
        let padded = Data((raw + String(repeating: " ", count: 512 - raw.count)).utf8)
        XCTAssertEqual(PushRules.decode(padded)?.o ?? [], ["Yes", "No"])
        XCTAssertNil(PushRules.decode(Data(#"{"v":2,"k":"question","id":"m1","pc":"d","t":"","s":1}"#.utf8)))
        XCTAssertNil(PushRules.decode(Data("garbage".utf8)))
    }

    func testAccept() {
        XCTAssertTrue(PushRules.accept(msg("question"), pairPC: "desk1", now: now, seen: []))
        XCTAssertFalse(PushRules.accept(msg("question"), pairPC: "laptop", now: now, seen: []), "a PC speaking for another")
        XCTAssertFalse(PushRules.accept(msg("question"), pairPC: nil, now: now, seen: []))
        XCTAssertFalse(PushRules.accept(msg("question", e: 1_799_999_999), pairPC: "desk1", now: now, seen: []), "expired")
        XCTAssertFalse(PushRules.accept(msg("question", s: 1_800_000_000 + 600), pairPC: "desk1", now: now, seen: []), "from the future")
        XCTAssertFalse(PushRules.accept(msg("question", s: 1_800_000_000 - 90_000), pairPC: "desk1", now: now, seen: []), "too old")
        XCTAssertFalse(PushRules.accept(msg("question"), pairPC: "desk1", now: now, seen: ["m1|question|0"]), "shown already")
        XCTAssertTrue(PushRules.accept(msg("call"), pairPC: "desk1", now: now, seen: ["m1|question|0"]))
        var seen: [String] = []
        for i in 0..<250 { seen = PushRules.remember("k\(i)", in: seen) }
        XCTAssertEqual(seen.count, PushRules.keepSeen)
        XCTAssertEqual(seen.last, "k249")
    }

    func testContent() {
        let q = PushContent.of(msg("question"))
        XCTAssertEqual(q?.title, "Claude Code asks")
        XCTAssertEqual(q?.subtitle, "on Desk")
        XCTAssertEqual(q?.body, "Deploy now?\nBody")
        XCTAssertEqual(q?.category, "agent.Yes|No")
        XCTAssertEqual(PushContent.of(msg("file", b: "a.pdf"))?.body, "a.pdf · Open Orbithread to save it.")
        XCTAssertNil(PushContent.of(msg("file", b: nil)))
        XCTAssertEqual(PushContent.of(msg("ring"))?.ring, true)
        XCTAssertEqual(PushContent.of(msg("link", b: "https://example.com"))?.body, "https://example.com")
        XCTAssertNil(PushContent.of(msg("text", b: " ")))
        XCTAssertNil(PushContent.of(msg("unknown")))
    }

    func testRelayHelpers() {
        XCTAssertEqual(Base64URL.encode(Data([0xFB, 0xFF, 0xFE])), "-__-")
        XCTAssertEqual(Base64URL.decode("-__-"), Data([0xFB, 0xFF, 0xFE]))
        XCTAssertEqual(Base64URL.decode("AQ"), Data([1]))
        let m = String(decoding: RelaySigning.message(method: "PUT", path: "/v1/devices", time: 17, nonce: "n", bodySHA256: [0xAB, 0x01]), as: UTF8.self)
        XCTAssertEqual(m, "orbit-relay v1\nPUT\n/v1/devices\n17\nn\nab01")
        XCTAssertEqual(RelaySigning.address(publicKeySHA256: Array(0..<32)), Base64URL.encode(Data(Array(0..<16))))
        XCTAssertEqual(RelayURL.check(" https://relay.example.com/push/ ")?.absoluteString, "https://relay.example.com/push")
        XCTAssertNil(RelayURL.check("http://relay.example.com"))
        XCTAssertNil(RelayURL.check("https://u:p@relay.example.com"))
        XCTAssertNil(RelayURL.check("https://relay.example.com/?a=1"))
    }

    func testAPNsEnvironment() {
        let plist = #"<?xml version="1.0"?><plist version="1.0"><dict><key>Entitlements</key><dict><key>aps-environment</key><string>development</string></dict></dict></plist>"#
        XCTAssertEqual(APNsEnvironment.from(provision: Data(("garbage-cms" + plist + "more").utf8)), "sandbox")
        XCTAssertEqual(APNsEnvironment.from(provision: nil), "production")
    }
}

extension PushMessage {
    func with(_ f: (inout PushMessage) -> Void) -> PushMessage {
        var m = self
        f(&m)
        return m
    }
}
