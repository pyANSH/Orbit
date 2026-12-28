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

final class PlaybackTests: XCTestCase {
    func testSampleTimeAndSeek() throws {
        var song = try JSONDecoder().decode(Media.self, from: Data(#"{"title":"Trees","durationMs":150000,"state":"playing","at":"2026-10-12T02:33:04Z"}"#.utf8))
        let start = try XCTUnwrap(IDs.parseDate(song.at))
        let now = start.addingTimeInterval(4)
        var clock = Playback(song, now: start)
        XCTAssertEqual(clock.milliseconds(now: now, duration: 150000), 4000)
        clock.begin(60000, now: now)
        clock.heard(song, now: now)
        XCTAssertEqual(clock.milliseconds(now: now, duration: 150000), 60000)
        clock.finish(success: true)
        song.at = IDs.iso(start.addingTimeInterval(2))
        song.positionMs = 2000
        clock.heard(song, now: now.addingTimeInterval(1))
        XCTAssertEqual(clock.milliseconds(now: now.addingTimeInterval(2), duration: 150000), 62000)
        // A new sample can still describe the old position while the PC player catches up.
        song.at = IDs.iso(now.addingTimeInterval(1))
        song.positionMs = 5000
        clock.heard(song, now: now.addingTimeInterval(1))
        XCTAssertEqual(clock.milliseconds(now: now.addingTimeInterval(2), duration: 150000), 62000)
        song.at = IDs.iso(now.addingTimeInterval(2))
        song.state = "paused"
        song.positionMs = 61900
        clock.heard(song, now: now.addingTimeInterval(3))
        XCTAssertEqual(clock.milliseconds(now: now.addingTimeInterval(5), duration: 150000), 61900)
        clock.begin(400, now: now.addingTimeInterval(6))
        clock.finish(success: false)
        XCTAssertEqual(clock.milliseconds(now: now.addingTimeInterval(8), duration: 150000), 61900)
    }

    func testPlaybackAndSeekWithDifferentPCClocks() {
        let phone = Date(timeIntervalSince1970: 1_800_000_000)
        for skew in [-300.0, 300.0] {
            let pc = phone.addingTimeInterval(skew)
            var song = Media(state: "playing", positionMs: 12000, at: IDs.iso(pc))
            var clock = Playback(song, now: phone)
            func position(_ seconds: Double) -> Int {
                clock.milliseconds(now: phone.addingTimeInterval(seconds), duration: 150000)
            }
            XCTAssertEqual(position(0), 12000)
            XCTAssertEqual(position(4), 16000)
            clock.heard(song, now: phone.addingTimeInterval(4))
            XCTAssertEqual(position(5), 17000, "A repeated PC reading must not rewind progress")
            clock.begin(60000, now: phone.addingTimeInterval(5))
            clock.finish(success: true)

            // This PC sample is newer than the first but older than the seek.
            song.at = IDs.iso(pc.addingTimeInterval(4))
            song.positionMs = 16000
            song.state = "paused"
            clock.heard(song, now: phone.addingTimeInterval(6))
            XCTAssertEqual(position(6), 61000)
            XCTAssertEqual(position(8), 61000, "A stale position must not hide a pause")
            song.at = IDs.iso(pc.addingTimeInterval(7))
            song.positionMs = 60800
            clock.heard(song, now: phone.addingTimeInterval(9))
            XCTAssertEqual(position(10), 60800, "The PC confirmed the paused position")
            song.state = "playing"
            clock.heard(song, now: phone.addingTimeInterval(11))
            XCTAssertEqual(position(12), 61800, "Resume even with an unchanged stamp")

            clock.begin(10000, now: phone.addingTimeInterval(13))
            song.state = "paused"
            clock.heard(song, now: phone.addingTimeInterval(14))
            clock.finish(success: true)
            XCTAssertEqual(position(16), 11000, "A pause during the request freezes the seek target")
            song.at = IDs.iso(pc.addingTimeInterval(16))
            song.positionMs = 35000
            clock.heard(song, now: phone.addingTimeInterval(17))
            XCTAssertEqual(position(20), 35000, "A later external seek wins")
        }
    }

    func testMissingTimeAndBounds() {
        let now = Date()
        let song = Media(state: "playing", positionMs: 500)
        var clock = Playback(song, now: now)
        XCTAssertEqual(clock.milliseconds(now: now.addingTimeInterval(-1), duration: 600), 500)
        XCTAssertEqual(clock.milliseconds(now: now.addingTimeInterval(1), duration: 600), 600)
        clock.begin(80, now: now)
        clock.finish(success: true)
        clock.heard(song, now: now)
        XCTAssertEqual(clock.milliseconds(now: now, duration: 600), 80)
    }

    func testOutputsAndSeekRequests() async throws {
        let transport = FakeTransport([
            .success((200, #"{"outputs":[{"id":"s","name":"Speakers","default":true},3,{"name":"broken"},{"id":"h","name":"Headphones"}]}"#)),
            .success((200, #"{"ok":true}"#)), .success((200, #"{"ok":true}"#)),
            .failure(URLError(.networkConnectionLost)), .failure(URLError(.networkConnectionLost)),
        ])
        var client = AgentClient(host: "100.64.0.1", port: 17800, token: "test")
        client.tailscaleUp = { true }
        client.transport = transport
        let outputs = try await client.outputs()
        XCTAssertEqual(outputs.map(\.id), ["s", "h"])
        XCTAssertEqual(outputs.first?.selected, true)
        try await client.setOutput("h")
        try await client.seek(0)
        XCTAssertEqual(transport.sent.map(\.httpMethod), ["GET", "PUT", "POST"])
        XCTAssertEqual(transport.sent.map { $0.url?.path }, ["/api/audio/outputs", "/api/audio/output", "/api/media"])
        XCTAssertEqual(try JSONDecoder().decode([String: String].self, from: XCTUnwrap(transport.sent[1].httpBody)), ["id": "h"])
        let seek = try JSONSerialization.jsonObject(with: XCTUnwrap(transport.sent[2].httpBody)) as? [String: Any]
        XCTAssertEqual(seek?["action"] as? String, "seek")
        XCTAssertEqual(seek?["positionMs"] as? Int, 0)
        do { try await client.seek(1000); XCTFail("expected dropped connection") } catch {}
        do { try await client.setOutput("s"); XCTFail("expected dropped connection") } catch {}
        XCTAssertEqual(transport.count, 5)
    }
}
