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

final class PhoneAudioTests: XCTestCase {
    private let sample = PhoneMeeting(pc: "pc", pcName: "Desk", device: "Phone", title: "Review",
                                      routine: "summary", started: 1_800_000_000_000)
    private func client(_ transport: FakeTransport) -> AgentClient {
        var client = AgentClient(host: "100.64.0.8", port: 17800)
        client.transport = transport
        client.tailscaleUp = { true }
        return client
    }

    func testCrashRecoveryAndReceiptBeforeCleanup() throws {
        let files = MeetingFiles(root: FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString))
        defer { try? FileManager.default.removeItem(at: files.root) }
        var job = sample
        job.marks = [.init(at: 2200, note: "Later")]
        job.photoTimes = [500]
        try files.create(job)
        let audio = files.folder(job).appendingPathComponent(PhoneMeeting.audio)
        let photo = files.folder(job).appendingPathComponent(PhoneMeeting.photo(0))
        try Data([1]).write(to: photo)
        try (MeetingAudio.header(0) + Data(repeating: 1, count: 32001)).write(to: audio)
        var recovered = try XCTUnwrap(files.load().jobs.first)
        XCTAssertEqual(recovered.duration, 1000)
        XCTAssertEqual(recovered.marks.first?.at, 1000)
        XCTAssertEqual(recovered.state, .queued)
        XCTAssertEqual(try Data(contentsOf: audio).count, 32044)
        XCTAssertEqual(try Data(contentsOf: audio).prefix(44), MeetingAudio.header(32000))
        recovered.upload = "partial"
        try files.save(recovered)
        XCTAssertEqual(try files.load().jobs.first?.upload, "partial")
        files.clearConfirmed(recovered)
        XCTAssertTrue(FileManager.default.fileExists(atPath: audio.path))
        recovered.accepted("Review 1")
        try files.save(recovered)
        XCTAssertEqual(try files.load().jobs.first?.receipt, "Review 1")
        XCTAssertFalse(FileManager.default.fileExists(atPath: audio.path))
        XCTAssertFalse(FileManager.default.fileExists(atPath: photo.path))
    }

    func testWAVHeaderLowSpaceAndLimit() throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: file) }
        let audio = try MeetingAudio(file)
        try audio.append(Data(count: 32000)) { nil }
        XCTAssertEqual(audio.milliseconds, 1000)
        XCTAssertThrowsError(try audio.append(Data(count: 128000)) { 1 })
        try audio.close()
        let header = try Data(contentsOf: file).prefix(44)
        XCTAssertEqual(String(decoding: header.prefix(4), as: UTF8.self), "RIFF")
        XCTAssertEqual(Array(header[20..<28]), [1, 0, 1, 0, 128, 62, 0, 0])
        XCTAssertEqual(Array(header[40..<44]), [0, 113, 2, 0])
        XCTAssertLessThanOrEqual(MeetingAudio.limit + 36, Int(UInt32.max))
        XCTAssertEqual(MeetingAudio.limit / 32000, 86400)
        XCTAssertEqual(try MeetingAudio.repair(file), 5000)
    }

    func testSubmissionAndPolling() async throws {
        let t = FakeTransport([.success((200, #"{"routines":[{"id":"summary"},false]}"#)),
                               .success((202, #"{"id":"Review 1"}"#)),
                               .success((200, #"{"state":"done","notes":false}"#))])
        let c = client(t)
        let routines = try await c.phoneRoutines()
        XCTAssertEqual(routines.map(\.id), ["summary"])
        var job = sample
        job.photoTimes = [12]
        job.finish(milliseconds: 100)
        job.files[PhoneMeeting.audio] = "a"
        XCTAssertNil(job.submission)
        job.files[PhoneMeeting.photo(0)] = "b"
        let body = try XCTUnwrap(job.submission)
        XCTAssertEqual(body.photos.first?.fileId, "b")
        XCTAssertEqual(body.client, job.id)
        let id = try await c.submitMeeting(body)
        job.accepted(id)
        XCTAssertNil(job.submission)
        job.update(try await c.phoneMeeting(id), now: .now)
        XCTAssertEqual(job.state, .done)
        XCTAssertFalse(job.due(.distantFuture))
        XCTAssertEqual(job.notes, false)
        XCTAssertTrue(t.sent.last?.url?.absoluteString.hasSuffix("/phone/Review%201") == true)
    }

    func testRefusalsExpiredUploadsAndUnavailablePC() async throws {
        var job = sample
        let now = Date()
        job.finish(milliseconds: 1000)
        job.upload = "resume"
        job.failed(APIError(message: "Offline", kind: .unreachable), now: now)
        XCTAssertFalse(job.due(now))
        XCTAssertTrue(job.due(now.addingTimeInterval(30)))
        XCTAssertEqual(job.upload, "resume")
        job.failed(APIError(message: "Gone", kind: .http(404)), now: now)
        XCTAssertNil(job.upload)
        job.files = [PhoneMeeting.audio: "old"]
        job.failed(APIError(message: "Upload it first", kind: .http(404)), now: now)
        XCTAssertTrue(job.files.isEmpty)
        job.failed(APIError(message: "No such routine", kind: .http(400)), now: now)
        XCTAssertTrue(job.routineMissing)
        job.failed(APIError(message: "Forbidden", kind: .http(403)), now: now)
        XCTAssertEqual(job.state, .failed)
        XCTAssertTrue(job.status.contains("Files"))
        job.retry()
        job.files = [PhoneMeeting.audio: "new"]
        let t = FakeTransport([.success((202, #"{"id":""}"#))])
        do {
            _ = try await client(t).submitMeeting(XCTUnwrap(job.submission))
            XCTFail("Accepted an empty receipt")
        } catch { XCTAssertEqual((error as? APIError)?.kind, .badAnswer) }
    }

    func testForegroundAndOnlineWakeOnlyWaitingJobs() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        var job = sample
        job.finish(milliseconds: 100)
        job.upload = "partial"
        for _ in 0..<8 { job.failed(APIError(message: "Offline", kind: .unreachable), now: now) }
        XCTAssertEqual(job.next, now.addingTimeInterval(1800))
        job.reconnected(pcIDs: ["other"], now: now)
        XCTAssertFalse(job.due(now))
        job.reconnected(pcIDs: [job.pc], now: now)
        XCTAssertTrue(job.due(now))
        XCTAssertEqual(job.upload, "partial")
        job.failed(APIError(message: "Offline", kind: .unreachable), now: now)
        job.reconnected(pcIDs: nil, now: now)
        XCTAssertTrue(job.due(now))
        job.failed(APIError(message: "Forbidden", kind: .http(403)), now: now)
        job.reconnected(pcIDs: nil, now: now)
        XCTAssertFalse(job.due(now))
        job.accepted("receipt")
        job.update(PhoneMeetingStatus(state: "reading"), now: now)
        job.reconnected(pcIDs: nil, now: now)
        XCTAssertFalse(job.due(now))
        job.failed(APIError(message: "Offline", kind: .unreachable), now: now)
        job.reconnected(pcIDs: [job.pc], now: now)
        XCTAssertTrue(job.due(now))
        XCTAssertEqual(job.receipt, "receipt")
    }

    func testOffKeepsRecordingUntilExplicitRetryEvenAcrossLaunch() throws {
        let files = MeetingFiles(root: FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString))
        defer { try? FileManager.default.removeItem(at: files.root) }
        var job = sample
        try files.create(job)
        let audio = files.folder(job).appendingPathComponent(PhoneMeeting.audio)
        try (MeetingAudio.header(0) + Data(count: 32000)).write(to: audio)
        try files.recover(&job, keepLocal: true)
        var kept = try XCTUnwrap(files.load().jobs.first)
        kept.reconnected(pcIDs: nil, now: .now)
        XCTAssertFalse(kept.due(.distantFuture))
        XCTAssertEqual(kept.duration, 1000)
        XCTAssertTrue(FileManager.default.fileExists(atPath: audio.path))
        kept.retry()
        XCTAssertTrue(kept.due(.now))
    }

    func testListenWireAndRoute() async throws {
        let t = FakeTransport([.success((200, #"{"stream":"one"}"#)), .success((200, #"{"muted":false}"#))])
        var c = client(t)
        let stream = try await c.startListening(low: true, mute: true)
        let body = try JSONDecoder().decode(PhoneLinkRequest.self, from: XCTUnwrap(t.sent.first?.httpBody))
        XCTAssertEqual(body.kind, "listen")
        XCTAssertEqual(body.mute, true)
        XCTAssertEqual(body.low, true)
        XCTAssertEqual(try c.listenRequest(stream.stream).url?.path, "/api/phone/link/listen")
        let muted = try await c.muteListening(false)
        XCTAssertFalse(muted)
        c.tailscaleUp = { false }
        XCTAssertThrowsError(try c.listenRequest("one"))
    }

    func testJitterSplitFrameUnderflowAndOverflow() {
        let format = ListenFormat(.init(stream: "a"), low: true, header: "audio/L16; rate=48000; channels=2")
        XCTAssertEqual(format.frame, 4)
        let buffer = ListenBuffer(format, muted: true)
        let target = format.second / 10
        XCTAssertFalse(buffer.append(Data(count: target - 1)))
        XCTAssertEqual(buffer.read(frames: 1) { _, _ in XCTFail() }, 0)
        XCTAssertFalse(buffer.append(Data([1, 2, 3])))
        XCTAssertEqual(buffer.read(frames: 6000) { bytes, n in XCTAssertEqual(bytes[n * 4 - 1], 1) }, target / 4)
        XCTAssertFalse(buffer.append(Data(count: format.second)))
        XCTAssertEqual(buffer.read(frames: 6000) { _, _ in }, target / 4)
        let quiet = ListenBuffer(format, muted: true)
        XCTAssertTrue(quiet.append(Data(count: format.second * 3)))
        XCTAssertFalse(quiet.append(Data(count: format.second * 3)))
    }

    func testFloatingScreenReleasesInFlightPressAndDropsQueuedInput() {
        let queue = InputQueue()
        queue.push([ScreenEvents.keyDown("shift"), ScreenEvents.down()])
        let batch = queue.take()
        queue.push([ScreenEvents.click(), ScreenEvents.down("right"), ScreenEvents.ack(7)])
        queue.releaseForViewing()
        _ = queue.failed(batch)
        let releases = queue.take()
        XCTAssertEqual(releases, [ScreenEvents.up(), ScreenEvents.keyUp("shift"), ScreenEvents.ack(7)])
        queue.sent(releases)
        XCTAssertTrue(queue.pressed.isEmpty)
    }
}
