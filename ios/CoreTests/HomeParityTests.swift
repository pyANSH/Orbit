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

final class HomeParityTests: XCTestCase {
    private func client(_ t: HTTPTransport) -> AgentClient {
        AgentClient(host: "100.101.102.103", port: 17800, token: "test", transport: t, tailscaleUp: { true })
    }

    func testRoutineListKeepsTheCameraAndCountsEvenUnknownSteps() throws {
        let rules = try HomeRules(Data(#"""
        {"rules":[{"id":"entry","name":"Lights","trigger":{"type":"camera_motion","device":"door"},
          "actions":[{"type":"wait","delaySec":2},{"type":"future"}]}]}
        """#.utf8))
        let row = try XCTUnwrap(rules.rows.first)
        XCTAssertEqual(row.triggerDevice, "door")
        XCTAssertEqual(row.triggerType, "camera_motion")
        XCTAssertEqual(row.stepCount, 2)
    }

    func testLightStatusWhenBrightnessHasItsOwnSlider() {
        let lamp = HomeDevice(id: "lamp", kind: "light", state: HomeDeviceState(online: true, on: true, brightness: 60, power: 7))
        XCTAssertEqual(SmartHome.line(lamp, includeBrightness: false), "On · 7 W")
        XCTAssertEqual(SmartHome.line(lamp), "On · 60% · 7 W")
    }

    func testPresence() throws {
        let now = Date(timeIntervalSince1970: 300)
        for home in [false, true] {
            let msg = SmartHome.presence(home: home, phoneID: "phone", now: now)
            XCTAssertEqual(msg.to, "*")
            XCTAssertEqual(msg.from, "phone")
            XCTAssertEqual(msg.type, "home_state")
            XCTAssertEqual(msg.body?.since, IDs.iso(now))
            XCTAssertEqual(msg.body?.home, home)
            let body = try JSONSerialization.jsonObject(with: JSONEncoder().encode(msg.body)) as? [String: Any]
            XCTAssertEqual(body?.count, 2)
        }
    }

    func testLevelsAndCamera() throws {
        let state = try JSONDecoder().decode(HomeState.self, from: Data(#"{"devices":[false,{"id":"lamp","kind":"light","state":{"on":true,"temp":0}}],"cameras":[null,{"id":"a","ptz":true}]}"#.utf8))
        var device = try XCTUnwrap(state.devices?.first)
        XCTAssertEqual(state.cameras?.first?.ptz, true)
        XCTAssertEqual(HomeLevel.temperature.value(device), 0)
        XCTAssertEqual(HomeLevel.temperature.command(0), HomeCommand(temp: 0))
        device.readOnly = true
        XCTAssertNil(HomeLevel.temperature.value(device))
        XCTAssertEqual(HomeLevel.position.command(108), HomeCommand(position: 100))
        XCTAssertEqual(HomeLevel.brightness.command(0), HomeCommand(brightness: 1))
    }

    func testHEVC() throws {
        XCTAssertEqual(CameraCodec("hvc1.1.2.H150.90"), .hevc)
        XCTAssertEqual(CameraCodec("hev1"), .hevc)
        XCTAssertEqual(CameraCodec("avc1.640033"), .avc)
        XCTAssertNil(CameraCodec("vp9"))
        let sets: [UInt8] = [0,0,1,64,1, 0,0,0,1,66,1, 0,0,1,68,1, 0,0,1,70,1]
        let ps = try XCTUnwrap(H264.hevcSets(sets))
        XCTAssertEqual(ps.vps, [64,1])
        XCTAssertEqual(ps.sps, [66,1])
        XCTAssertEqual(ps.pps, [68,1])
        XCTAssertNil(H264.hevcSets(Array(sets.dropFirst(5))))
        XCTAssertFalse(H264.hasPicture(sets, codec: .hevc))
        let frame = sets + [0,0,1,38,1,9]
        XCTAssertTrue(H264.hasPicture(frame, codec: .hevc))
        XCTAssertEqual(H264.avcc(frame, codec: .hevc), [0,0,0,3,38,1,9])
    }

    @MainActor func testStopEvenAfterFailureAndQuickRelease() async {
        let motion = CameraMotion()
        var moves: [HomeMove] = []
        var errors: [String] = []
        func send(_ move: HomeMove) async throws {
            moves.append(move)
            if move == .left { throw URLError(.timedOut) }
        }
        motion.press(.left, send: send, failed: { errors.append($0) })
        await motion.pending?.value
        motion.press(.closer, send: send, failed: { errors.append($0) })
        motion.stop()
        motion.stop()
        await motion.pending?.value
        XCTAssertEqual(moves, [.left, HomeMove(stop: true), .closer, HomeMove(stop: true)])
        XCTAssertEqual(errors.count, 1)
    }

    @MainActor func testLeavingStopsCurrentMoveAndDropsQueuedPress() async {
        let motion = CameraMotion()
        let (started, signal) = AsyncStream<Void>.makeStream()
        var moves: [HomeMove] = []
        func send(_ move: HomeMove) async throws {
            moves.append(move)
            signal.finish()
        }
        motion.press(.up, send: send, failed: { XCTFail($0) })
        for await _ in started {}
        motion.press(.right, send: send, failed: { XCTFail($0) })
        await motion.leave()?.value
        XCTAssertEqual(moves, [.up, HomeMove(stop: true)])
    }

    func testCameraRecovery() {
        let camera = HomeCamera(id: "a", snapshot: true)
        let lost = CameraRecovery(APIError(message: "", kind: .dropped), camera: camera)
        XCTAssertTrue(lost.retry)
        XCTAssertTrue(lost.snapshot)
        let refused = CameraRecovery(APIError(message: "", kind: .http(403)), camera: camera)
        XCTAssertFalse(refused.retry)
        XCTAssertFalse(refused.snapshot)
        let unsupported = CameraRecovery(APIError(message: "", kind: .badAnswer), camera: camera)
        XCTAssertFalse(unsupported.retry)
        XCTAssertTrue(unsupported.snapshot)
    }

    func testClipAndCameraRequests() async throws {
        let pin = HomeNetworkTests.pin
        let transport = FakePinned(pin: pin, [
            .success((200, #"{"clips":[{},{"id":"../x"},{"id":"c1/file","name":"Front door","bytes":20,"seconds":4.5}]}"#)),
            .success((206, "abcd")), .success((200, #"{"ok":true}"#)), .failure(URLError(.networkConnectionLost))
        ])
        var c = AgentClient(host: "192.168.1.20", port: 17800, token: "test", transport: transport, tailscaleUp: { false }, pin: pin)
        let req = try c.cameraRequest("front door")
        XCTAssertEqual(req.url?.absoluteString, "https://192.168.1.20:17800/api/home/cameras/front%20door/live")
        XCTAssertEqual(req.value(forHTTPHeaderField: "Accept"), "application/x-orbit-video")
        let clips = try await c.homeClips()
        XCTAssertEqual(clips.count, 1)
        let clip = try XCTUnwrap(clips.first)
        let data = try await c.clipRange(clip, from: 5, length: 4)
        XCTAssertEqual(data, Data("abcd".utf8))
        try await c.cameraMove("c1", .up)
        do { try await c.deleteClip(clip); XCTFail() } catch {}
        let sent = transport.inner.sent
        XCTAssertEqual(sent.map(\.httpMethod), ["GET", "GET", "POST", "DELETE"])
        XCTAssertEqual(sent[1].url?.path, "/api/home/clips/c1/file")
        XCTAssertEqual(sent[1].value(forHTTPHeaderField: "Range"), "bytes=5-8")
        XCTAssertEqual(sent[1].value(forHTTPHeaderField: "Authorization"), "Bearer test")
        XCTAssertEqual(sent[3].url, sent[1].url)
        c.pin = HomeNetworkTests.other
        XCTAssertThrowsError(try c.cameraRequest("c1"))
        do { _ = try await c.clipRange(clip, from: 0, length: 2); XCTFail() } catch {}
        XCTAssertEqual(transport.inner.count, 4)
    }

    func testRulesPreserveUnreadableAndUnknownValues() async throws {
        let before = #"{"rules":[{"id":"one","actions":[{"new":9007199254740993}],"enabled":false},null,{"id":"two","unknown":true}]}"#
        let after = before.replacingOccurrences(of: "false", with: "true")
        let t = FakeTransport([.success((200, before)), .success((200, after))])
        let rules = try HomeRules(Data(before.utf8))
        XCTAssertEqual(rules.rows.map(\.id), ["one", "two"])
        let saved = try await client(t).setHomeRule("one", enabled: true, in: rules)
        XCTAssertTrue(saved.rows[0].enabled)
        XCTAssertEqual(t.sent.map(\.httpMethod), ["GET", "PUT"])
        let body = try XCTUnwrap(t.sent.last?.httpBody)
        XCTAssertTrue(String(decoding: body, as: UTF8.self).contains("9007199254740993"))
        XCTAssertEqual(try JSONSerialization.jsonObject(with: body) as? NSDictionary,
                       try JSONSerialization.jsonObject(with: Data(after.utf8)) as? NSDictionary)
    }

    func testFailedRuleWritesAreNotRetried() async throws {
        let body = #"{"rules":[{"id":"one","enabled":true,"trigger":{"type":"battery_below","percent":25}}]}"#
        let rules = try HomeRules(Data(body.utf8))
        XCTAssertEqual(rules.rows.first?.trigger, "When a battery drops below 25%")
        let t = FakeTransport([.success((200, body)), .failure(URLError(.networkConnectionLost))])
        do { _ = try await client(t).setHomeRule("one", enabled: false, in: rules); XCTFail() }
        catch { XCTAssertEqual((error as? APIError)?.kind, .dropped) }
        XCTAssertEqual(t.sent.map(\.httpMethod), ["GET", "PUT"])
        XCTAssertEqual(t.sent.last?.value(forHTTPHeaderField: "Content-Type"), "application/json")
    }

    func testChangedRulesNeverWrittenAndFailureShown() async throws {
        let rules = try HomeRules(Data(#"{"rules":[{"id":"one"}]}"#.utf8))
        let t = FakeTransport([.success((200, #"{"rules":[{"id":"one"},{"id":"new"}]}"#)),
                               .success((200, #"{"runs":[{},{"ok":false,"message":"Light offline"}]}"#))])
        let c = client(t)
        do { _ = try await c.setHomeRule("one", enabled: true, in: rules); XCTFail() }
        catch { XCTAssertEqual((error as? APIError)?.status, 409) }
        let runs = try await c.homeRuns()
        XCTAssertEqual(runs.count, 1)
        XCTAssertEqual(runs.first?.ok, false)
        XCTAssertEqual(runs.first?.message, "Light offline")
        XCTAssertEqual(t.sent.map(\.httpMethod), ["GET", "GET"])
    }
}
