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
        let off = a.takePictures()
        XCTAssertNil(off.clip)
        XCTAssertTrue(off.shots.isEmpty)
        Features.set("clipboard", on: true)
        XCTAssertEqual(report().clipImages, true)
        XCTAssertNil(report().pcShots)
        var b = InboxState()
        b.apply([image, text, shot], now: now)
        XCTAssertEqual(b.takeAutoClip()?.text, "copy")
        XCTAssertNil(b.takePictures().clip)
        OrbitOff.store.set(true, forKey: SharedPicture.receiveKey)
        XCTAssertEqual(report().pcShots, true)
        var c = InboxState()
        c.apply([text, shot, image, shot], now: now)
        let received = c.takePictures()
        XCTAssertNil(c.takeAutoClip())
        XCTAssertEqual(received.clip?.msg, image)
        XCTAssertEqual(received.shots.map(\.msg), [shot])
        Features.set("files", on: false)
        XCTAssertNil(report().pcShots)
        _ = OrbitOff.set(true)
        XCTAssertNil(report().clipImages)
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
