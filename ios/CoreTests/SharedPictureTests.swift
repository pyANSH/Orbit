// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class SharedPictureTests: XCTestCase {
    private let suite = "picture-tests-\(UUID().uuidString)"
    private let ref = ClipImage(fileId: "1234567890abcdef", via: "pc", size: 4, sha256: String(repeating: "a", count: 64),
                                width: 400, height: 200)
    private let now = Date()

    override func setUp() { OrbitOff.store = UserDefaults(suiteName: suite)! }

    override func tearDown() {
        OrbitOff.store.removePersistentDomain(forName: suite)
        OrbitOff.store = .standard
    }

    func testPictureChecksAndEcho() throws {
        var m = ref.message(from: "pc", now: now)
        let p = try XCTUnwrap(SharedPicture(m, now: now))
        XCTAssertTrue(p.matches(bytes: 4, digest: ref.sha256, width: 400, height: 200, mime: "image/png", depth: 8))
        XCTAssertFalse(p.matches(bytes: 5, digest: ref.sha256, width: 400, height: 200, mime: "image/png", depth: 8))
        XCTAssertFalse(p.matches(bytes: 4, digest: "", width: 400, height: 200, mime: "image/png", depth: 8))
        XCTAssertFalse(p.matches(bytes: 4, digest: ref.sha256, width: 400, height: 200, mime: "image/png", depth: 16))
        m.from = "another"
        XCTAssertNil(SharedPicture(m, now: now))
        m.from = "pc"
        m.body?.image?.size = ClipImage.maxBytes + 1
        XCTAssertNil(SharedPicture(m, now: now))
        XCTAssertFalse(ClipImage.fits(Int.max, Int.max))
        XCTAssertEqual(ClipImage.sampleSide(width: 8000, height: 6000), 4000)
        var sync = ClipSync()
        sync.received(hash: ref.sha256, changeCount: 2)
        XCTAssertFalse(sync.changed(2))
        XCTAssertFalse(sync.shouldSendPicture(ref.sha256, changeCount: 2))
        XCTAssertTrue(sync.changed(3))
        XCTAssertFalse(sync.shouldSendPicture("new", changeCount: 2))
        XCTAssertTrue(sync.shouldSendPicture("new", changeCount: 3))
    }

    func testOptInAndOrdering() {
        let image = ref.message(from: "pc", now: now)
        let text = ClipSync.message("copy", hash: "h", from: "pc", now: now)
        let shot = InboxState.outgoing(type: "pc_shot", to: "phone", body: MsgBody(size: 4, fileId: ref.fileId,
            via: "pc", sha256: ref.sha256, mime: "image/jpeg"), from: "pc", now: now)
        func report() -> Report { PhoneBattery.report(id: "phone", name: "Phone", version: "1", level: 40, charging: false, now: now) }
        XCTAssertNil(report().clipImages)
        var a = InboxState()
        a.apply([image, shot], now: now)
        XCTAssertNil(a.takePicture())
        XCTAssertTrue(a.history.pendingShots.isEmpty)
        Features.set("clipboard", on: true)
        XCTAssertEqual(report().clipImages, true)
        XCTAssertNil(report().pcShots)
        var b = InboxState()
        b.apply([image, text, shot], now: now)
        XCTAssertEqual(b.takeAutoClip()?.text, "copy")
        XCTAssertNil(b.takePicture())
        OrbitOff.store.set(true, forKey: SharedPicture.receiveKey)
        XCTAssertEqual(report().pcShots, true)
        var c = InboxState()
        c.apply([text, shot, image, shot], now: now)
        XCTAssertNil(c.takeAutoClip())
        XCTAssertEqual(c.takePicture()?.msg, image)
        XCTAssertEqual(c.history.pendingShots.map(\.msg), [shot])
        Features.set("files", on: false)
        XCTAssertNil(report().pcShots)
        _ = OrbitOff.set(true)
        XCTAssertNil(report().clipImages)
    }

    func testPendingShotsSurviveRestartAndExpireWithThePCFile() throws {
        Features.set("clipboard", on: true)
        OrbitOff.store.set(true, forKey: SharedPicture.receiveKey)
        let sent = Date(timeIntervalSince1970: 1_800_000_000)
        let arrived = sent.addingTimeInterval(480)
        let shot = InboxState.outgoing(type: "pc_shot", to: "phone",
            body: MsgBody(text: "unrelated data", size: 4, fileId: ref.fileId, via: "pc", sha256: ref.sha256, mime: "image/png"),
            from: "pc", now: sent)
        var inbox = InboxState()
        inbox.apply([shot, shot], now: arrived)
        let data = try inbox.history.data()
        XCTAssertFalse(String(decoding: data, as: UTF8.self).contains("unrelated data"))
        var json = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        var records = try XCTUnwrap(json["pendingShots"] as? [Any])
        records.insert(["bad": true], at: 0)
        json["pendingShots"] = records
        let stored = InboxHistory(stored: try JSONSerialization.data(withJSONObject: json), now: arrived)
        var restarted = InboxState()
        restarted.history.merge(stored, now: arrived)
        restarted.apply([shot], now: arrived)
        XCTAssertEqual(restarted.history.pendingShots.map(\.msg.id), [shot.id])
        XCTAssertEqual(restarted.history.pendingShots.first?.file, inbox.history.pendingShots.first?.file)
        XCTAssertTrue(restarted.history.has(shot.id))
        XCTAssertTrue(InboxHistory(stored: data, now: sent.addingTimeInterval(900)).pendingShots.isEmpty)

        restarted.history.finishShot(shot.id)
        XCTAssertTrue(InboxHistory(stored: try restarted.history.data(), now: arrived).pendingShots.isEmpty)
        XCTAssertTrue(restarted.history.has(shot.id))
        var removed = stored
        removed.removeAll(from: "pc")
        XCTAssertTrue(removed.pendingShots.isEmpty)
        inbox.history.clearShots()
        XCTAssertTrue(InboxHistory(stored: try inbox.history.data(), now: arrived).pendingShots.isEmpty)
        OrbitOff.store.set(false, forKey: SharedPicture.receiveKey)
        XCTAssertTrue(InboxHistory(stored: data, now: arrived).pendingShots.isEmpty)
    }

    func testUpload() async throws {
        let transport = FakeTransport([.success((200, #"{"fileId":"1234567890abcdef","name":"Clipboard.png","size":4}"#))])
        let client = AgentClient(host: "100.64.1.1", port: 17800, transport: transport, tailscaleUp: { true })
        let image = try await client.stageClip(Data([1,2,3,4]), digest: ref.sha256, width: 400, height: 200, via: "pc")
        XCTAssertEqual(image, ref)
        XCTAssertEqual(transport.sent.first?.url?.path, "/api/files")
        XCTAssertEqual(transport.sent.first?.value(forHTTPHeaderField: "X-Orbit-Name"), "Clipboard.png")
        XCTAssertEqual(transport.count, 1)
    }
}
