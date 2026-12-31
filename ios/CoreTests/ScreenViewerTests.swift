// SPDX-License-Identifier: GPL-3.0-or-later
// The viewer against a small PC made here, which answers like the agent (PROTOCOL 15, 20.6). In the app's tests only
// (`ios/build.sh test`): it needs UIKit.
#if !canImport(OrbitCore)
import Network
import SwiftUI
import VideoToolbox
import XCTest
@testable import Orbit

/// Answers the screen requests on this Mac's own Tailscale address (Orbit asks no other kind) and writes down what it was asked.
private final class FakePC: @unchecked Sendable {
    private let lock = NSLock()
    private let queue = DispatchQueue(label: "fake-pc")
    private var listener: NWListener!
    private var streams: [NWConnection] = []
    private var log: [String] = []
    private var input: [InputEvent] = []
    private var refuse: [Int] = []
    private var failInput = 0
    private var ms: UInt32 = 0
    var info = ScreenInfo(enabled: true, monitors: [ScreenMonitor(index: 0, width: 2560, height: 1440, primary: true)])
    private let frame: Data

    init(frame: Data) { self.frame = frame }

    private func locked<T>(_ f: () -> T) -> T { lock.lock(); defer { lock.unlock() }; return f() }
    var requests: [String] { locked { log } }
    var events: [InputEvent] { locked { input } }
    /// The next stream requests get these answers.
    func refuseStreams(_ status: [Int]) { locked { refuse = status } }
    /// The next input requests are answered with an error.
    func failInputs(_ n: Int) { locked { failInput = n } }
    /// A key frame on every open video stream. Returns its time, which its ack repeats.
    func sendPicture(_ au: Data) -> UInt32 {
        let t = locked { ms += 100; return ms }
        var be = t.bigEndian
        for s in locked({ streams }) { record(s, 2, Data(bytes: &be, count: 4) + au, flags: 1) }
        return t
    }
    func dropStreams() { for s in locked({ streams }) { s.cancel() } }
    func count(_ prefix: String) -> Int { requests.filter { $0.hasPrefix(prefix) }.count }

    func start(on host: String) async throws -> Int {
        let p = NWParameters.tcp
        p.requiredLocalEndpoint = .hostPort(host: NWEndpoint.Host(host), port: .any)
        listener = try NWListener(using: p)
        listener.newConnectionHandler = { [weak self] c in
            guard let self else { return }
            c.start(queue: self.queue)
            self.read(c, Data())
        }
        listener.start(queue: queue)
        for _ in 0..<100 {
            if let p = listener.port?.rawValue, p != 0 { return Int(p) }
            try await Task.sleep(nanoseconds: 20_000_000)
        }
        throw URLError(.cannotConnectToHost)
    }

    func stop() { listener?.cancel(); dropStreams() }

    private func read(_ c: NWConnection, _ have: Data) {
        c.receive(minimumIncompleteLength: 1, maximumLength: 1 << 20) { [weak self] d, _, done, e in
            guard let self, let d, e == nil else { return }
            var all = have + d
            while let end = all.range(of: Data("\r\n\r\n".utf8)) {
                let head = String(decoding: all[..<end.lowerBound], as: UTF8.self)
                let lines = head.components(separatedBy: "\r\n")
                let size = lines.first { $0.lowercased().hasPrefix("content-length:") }.flatMap { Int($0.dropFirst(15).trimmingCharacters(in: .whitespaces)) } ?? 0
                guard all.distance(from: end.upperBound, to: all.endIndex) >= size else { break }
                let body = Data(all[end.upperBound..<all.index(end.upperBound, offsetBy: size)])
                all = Data(all[all.index(end.upperBound, offsetBy: size)...])
                self.answer(c, lines[0].components(separatedBy: " ").prefix(2).joined(separator: " "), body)
            }
            if !done { self.read(c, all) }
        }
    }

    private func answer(_ c: NWConnection, _ what: String, _ body: Data) {
        locked { log.append(what) }
        func json(_ s: String, _ status: Int = 200) {
            c.send(content: Data("HTTP/1.1 \(status) X\r\nContent-Type: application/json\r\nContent-Length: \(s.utf8.count)\r\n\r\n\(s)".utf8), completion: .idempotent)
        }
        if what.contains("/api/screen/info") {
            json(String(decoding: try! JSONEncoder().encode(info), as: UTF8.self))
        } else if what.contains("/api/screen/session") {
            json(#"{"session":"s\#(count("POST /api/screen/session"))"}"#)
        } else if what.contains("/api/screen/windows") {
            json(#"{"windows":[{"id":"1a","title":"Deliveries.xlsx","app":"Excel"},{"id":"2b","title":"Inbox (3)","app":"Mail"},{"id":"3c","title":"Terminal"}]}"#)
        } else if what.contains("/api/screen/release") {
            dropStreams()
            json(#"{"ok":true}"#)
        } else if what.contains("/api/screen/input") {
            if locked({ failInput > 0 ? { failInput -= 1; return true }() : false }) { json(#"{"error":"no"}"#, 500); return }
            if let i = try? JSONDecoder().decode(ScreenInput.self, from: body) {
                locked { input += i.events }
                if let t = i.events.last(where: { $0.t == "target" }), t.window != "dead" {
                    for s in locked({ streams }) { config(s, window: t.window ?? "") }
                }
                // A window that is gone: the PC says so and stays with what it showed.
                if i.events.contains(where: { $0.window == "dead" }) { for s in locked({ streams }) { record(s, 4, Data(#"{"closed":true}"#.utf8)) } }
            }
            json(#"{"ok":true}"#)
        } else if what.contains("/api/screen/stream") {
            if let s = locked({ refuse.isEmpty ? nil : refuse.removeFirst() }) { json(#"{"error":"no"}"#, s); return }
            locked { streams.append(c) }
            if what.contains("fmt=h264") {
                c.send(content: Data("HTTP/1.1 200 OK\r\nContent-Type: application/x-orbit-video\r\nConnection: close\r\n\r\n".utf8), completion: .idempotent)
                config(c, window: "")
                return
            }
            c.send(content: Data("HTTP/1.1 200 OK\r\nContent-Type: multipart/x-mixed-replace; boundary=frame\r\nConnection: close\r\n\r\n".utf8), completion: .idempotent)
            part(c)
        } else {
            json(#"{"error":"not found"}"#, 404)
        }
    }

    /// One record of the video stream (PROTOCOL 20.6).
    private func record(_ c: NWConnection, _ type: UInt8, _ body: Data, flags: UInt8 = 0) {
        var n = UInt32(body.count).bigEndian
        c.send(content: Data("OV".utf8) + [type, flags] + Data(bytes: &n, count: 4) + body, completion: .idempotent)
    }

    private func config(_ c: NWConnection, window: String) {
        record(c, 1, Data(#"{"codec":"avc1.640028","w":320,"h":176,"target":{"monitor":0,"window":"\#(window)"}}"#.utf8))
    }

    private func part(_ c: NWConnection) {
        let head = "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: \(frame.count)\r\n\r\n"
        c.send(content: Data(head.utf8) + frame + Data("\r\n".utf8), completion: .contentProcessed { [weak self] e in
            guard e == nil else { return }
            self?.queue.asyncAfter(deadline: .now() + 0.2) { self?.part(c) }
        })
    }
}

@MainActor
final class ScreenViewerTests: XCTestCase {
    private var pc: FakePC!
    private var port = 0
    private var host = ""

    override func setUp() async throws {
        pc = FakePC(frame: Self.desktop())
        guard let a = Interfaces.current().first(where: { Tailnet.isTailnet($0.address) && !$0.address.contains(":") }) else {
            throw XCTSkip("Tailscale isn't connected on this Mac")
        }
        host = a.address
        port = try await pc.start(on: host)
    }

    override func tearDown() async throws { pc?.stop() }

    private static let device = Device(id: "pc1", name: "Desk")

    private func client() -> AgentClient {
        var c = AgentClient(host: host, port: port, token: "t", name: "Desk")
        c.tailscaleUp = { true }
        return c
    }

    private func eventually(_ what: String, _ seconds: Double = 5, _ ok: () -> Bool) async throws {
        let end = Date().addingTimeInterval(seconds)
        while !ok() {
            if Date() > end { XCTFail("not in time: \(what). \(pc.requests.suffix(12))"); throw CancellationError() }
            try await Task.sleep(nanoseconds: 20_000_000)
        }
    }

    private func opened(remote: Bool = false) async throws -> ScreenModel {
        let m = ScreenModel(device: Self.device, remote: remote)
        let c = client()
        await m.open(client: { c }, from: "Test")
        XCTAssertEqual(m.phase, .live)
        try await eventually("a picture") { m.takesInput }
        return m
    }

    /// Leaving Orbit in the middle of a drag: the button and Shift come up, the PC keeps the session, and coming back
    /// streams on it without asking the PC's user again.
    func testLeavingAndComingBack() async throws {
        let m = try await opened()
        m.mods.tap("shift")
        m.press("left", at: (0.5, 0.5), by: .canvas)
        try await eventually("the button is down") { self.pc.events.contains { $0.t == "down" } }
        m.pause()
        try await eventually("the stream is given back") { self.pc.count("POST /api/screen/release") == 1 }
        XCTAssertEqual(pc.events.map(\.t).filter { $0 != "move" }, ["keydown", "down", "up", "keyup"])
        m.resume()
        try await eventually("a picture again") { m.takesInput }
        XCTAssertEqual(pc.count("POST /api/screen/session"), 1)
        XCTAssertEqual(pc.count("GET /api/screen/stream"), 2)
        m.close()
    }

    /// Closing the viewer lets go of the button while the stream is still open: the PC takes no input after it.
    func testClosingLetsGo() async throws {
        let m = try await opened(remote: true)
        m.movePointer(by: 10, 0)
        m.press("right", at: nil, by: .canvas)
        try await eventually("the button is down") { self.pc.events.contains { $0.t == "down" } }
        m.close()
        try await eventually("the button is up") { self.pc.events.last == ScreenEvents.up("right") }
        XCTAssertEqual(pc.events.first, ScreenEvents.rel(16, 0), "2560 pixels are 1600 points of the trackpad")
    }

    /// The fingers' actions reach the PC through the view itself, and a cancelled Ctrl+scroll uses Ctrl up.
    func testTheCanvasControls() async throws {
        let m = try await opened()
        let c = ScreenCanvasView()
        c.frame = CGRect(x: 0, y: 0, width: 400, height: 300)
        m.attach(c)
        c.layoutIfNeeded()
        c.perform([.touched, .move(dx: 16, dy: 0, dt: 0.1), .tap(x: 1, y: 1)])
        try await eventually("a click") { self.pc.events.contains { $0.t == "click" } }
        XCTAssertGreaterThan(try XCTUnwrap(pc.events.first { $0.t == "move" }?.x), 0.5)

        // The button on the screen is held: neither a tap nor the end of a drag on the canvas lets go of it.
        m.press("left", at: nil, by: .button)
        c.perform([.tap(x: 1, y: 1), .press(x: 1, y: 1), .release])
        m.release("left", by: .button)
        m.mods.tap("ctrl")
        c.perform([.scrollBegan(x: 1, y: 1), .scroll(dx: 0, dy: 60), .scrollEnded(vx: 0, vy: 0)])
        XCTAssertEqual(m.mods.active, [])
        try await eventually("a scroll") { self.pc.events.contains { $0.t == "scroll" } }
        XCTAssertEqual(pc.events.map(\.t).filter { $0 != "move" }, ["click", "down", "up", "keydown", "scroll", "keyup"])
        m.close()
    }

    /// Text being composed goes to the PC before the caret moves there, and what was typed earlier isn't sent again.
    func testComposingThenClicking() {
        let v = KeyCatcherView()
        var texts: [String] = [], deletes = 0
        v.onText = { texts.append($0); return true }
        v.onBackspace = { deletes += 1 }
        v.insertText("ab")
        v.setMarkedText("か", selectedRange: NSRange(location: 1, length: 0))
        v.textViewDidChange(v)
        XCTAssertEqual(texts, ["ab"], "composed text waits")
        v.caretMoves()
        v.insertText("x")
        XCTAssertEqual(texts, ["ab", "か", "x"])
        XCTAssertEqual(deletes, 0)
        v.deleteBackward()
        v.deleteBackward()
        XCTAssertEqual(deletes, 2, "also with nothing typed here")
    }

    /// Leaving and coming back twice in a moment: a late "give the stream back" doesn't end the new stream.
    func testQuickSwitching() async throws {
        let m = try await opened()
        m.pause(); m.resume(); m.pause(); m.resume()
        XCTAssertFalse(m.typeText("lost"), "no stream, no input")
        try await eventually("a picture again") { m.takesInput }
        let streams = pc.count("GET /api/screen/stream")
        try await Task.sleep(nanoseconds: 1_000_000_000)
        XCTAssertTrue(m.takesInput)
        XCTAssertEqual(pc.count("GET /api/screen/stream"), streams)
        XCTAssertEqual(pc.count("POST /api/screen/session"), 1)
        XCTAssertFalse(pc.events.contains { $0.t == "text" })
        m.close()
    }

    /// Picking a window that is gone goes back to the whole screen on the PC too, not to the window from before.
    func testAWindowThatIsGone() async throws {
        pc.info.video = ["h264"]
        pc.info.windows = true
        let m = ScreenModel(device: Self.device)
        let c = client()
        await m.open(client: { c }, from: "Test")
        XCTAssertTrue(m.video)
        try await eventually("the stream") { self.pc.count("GET /api/screen/stream") == 1 }
        let au = try Self.keyFrame()
        // A lost ack is sent again without any touch: the PC would wait for it for good.
        try await Task.sleep(nanoseconds: 300_000_000)
        pc.failInputs(1)
        let first = pc.sendPicture(au)
        try await eventually("the first picture") { m.takesInput }
        try await eventually("its ack") { self.pc.events.contains(ScreenEvents.ack(first)) }
        // The PC has switched, but the picture here is still the old one: no tap until the new one is shown.
        m.pickWindow(ScreenWindow(id: "1a", title: "Deliveries"))
        try await eventually("the switch") { self.pc.events.contains { $0.window == "1a" } }
        try await Task.sleep(nanoseconds: 500_000_000)
        XCTAssertFalse(m.takesInput)
        _ = pc.sendPicture(au)
        try await eventually("the window's picture") { m.takesInput }
        m.pickWindow(ScreenWindow(id: "dead", title: "Gone"))
        try await eventually("the whole screen") { self.pc.events.filter { $0.t == "target" }.map { $0.window ?? "" } == ["1a", "dead", ""] }
        XCTAssertNil(m.window)
        try await Task.sleep(nanoseconds: 500_000_000)
        XCTAssertFalse(m.takesInput)
        _ = pc.sendPicture(au)
        try await eventually("the whole screen's picture") { m.takesInput }
        XCTAssertEqual(pc.count("GET /api/screen/stream"), 1)
        m.close()
    }

    /// The buttons on the screen press where the pointer drawn here is, and a drag that is cut off twice still lets go.
    func testButtonsPressAtThePointer() async throws {
        let m = try await opened()
        let c = ScreenCanvasView()
        m.attach(c)
        XCTAssertEqual(m.pointer?.0, 0.5)
        m.press("left", at: m.pointer, by: .button)
        try await eventually("the button is down") { self.pc.events.contains { $0.t == "down" } }
        XCTAssertEqual(pc.events.first?.t, "move")
        m.pause(); m.resume(); m.pause(); m.resume()
        try await eventually("a picture again") { m.takesInput }
        XCTAssertEqual(pc.events.last, ScreenEvents.up("left"))
        m.click("left", at: nil)
        try await eventually("a click after it") { self.pc.events.last?.t == "click" }
        // Alt on the panel and Tab held on a connected keyboard: once, not through every window.
        m.mods.tap("alt"); m.mods.tap("alt")
        for again in [false, true, true] { m.hardwareKey("tab", again: again) }
        m.mods.tap("alt")
        for again in [false, true] { m.hardwareKey("left", again: again) }
        try await eventually("the arrows") { self.pc.events.filter { $0.k == "left" }.count == 2 }
        XCTAssertEqual(pc.events.filter { $0.k == "alt+tab" }.count, 1)
        c.trackpad = false
        XCTAssertNil(m.pointer)
        m.close()
    }

    /// One refusal can be the old stream still ending; only the second one means the PC has no video.
    func testVideoRefused() async throws {
        pc.info.video = ["h264"]
        pc.refuseStreams([409, 409])
        let m = ScreenModel(device: Self.device)
        let c = client()
        await m.open(client: { c }, from: "Test")
        try await eventually("the basic stream", 8) { m.takesInput }
        XCTAssertFalse(m.video)
        let streams = pc.requests.filter { $0.contains("/api/screen/stream") }
        XCTAssertEqual(streams.map { $0.contains("fmt=h264") }, [true, true, false])
        m.close()
    }

    /// Two taps are two clicks; a sticky Ctrl goes with the first one only.
    func testClicksAndKeys() async throws {
        let m = try await opened()
        m.mods.tap("ctrl")
        m.click("left", at: (0.25, 0.5))
        m.click("left", at: (0.25, 0.5))
        XCTAssertTrue(m.typeText("hi"))
        m.mods.tap("ctrl")
        XCTAssertFalse(m.typeText("c"), "a shortcut isn't text")
        try await eventually("the keys") { self.pc.events.contains { $0.k == "ctrl+c" } }
        XCTAssertEqual(pc.events.map { $0.t + ($0.k ?? $0.s ?? "") }.filter { $0 != "move" },
                       ["keydownctrl", "click", "keyupctrl", "click", "texthi", "keyctrl+c"])
        m.close()
    }

    /// Only the viewer turns; the rest of Orbit is portrait.
    func testRotation() async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        ScreenOrientation.viewerOpened()
        ScreenOrientation.turn(toLandscape: true)
        try await eventually("landscape") { scene.interfaceOrientation.isLandscape }
        ScreenOrientation.viewerClosed()
        try await eventually("portrait") { scene.interfaceOrientation == .portrait }
        XCTAssertEqual(ScreenOrientation.allowed, .portrait)
    }

    /// Pictures of the viewer for a person to look at: TEST_RUNNER_ORBIT_SHOTS=<folder> in front of xcodebuild.
    func testShots() async throws {
        guard let folder = ProcessInfo.processInfo.environment["ORBIT_SHOTS"] else { throw XCTSkip("no folder") }
        let d = UserDefaults.standard
        let id = "test-pc"
        let device = Device(id: id, name: "Desk")
        guard TokenStore.set("t", for: id) else { throw XCTSkip("an unsigned build has no Keychain: CODE_SIGN_IDENTITY=-") }
        let before = ["agents", "screenHelpSeen"].map { ($0, d.object(forKey: $0)) }
        defer {
            TokenStore.delete(id)
            for (k, v) in before { d.set(v, forKey: k) }
        }
        d.set(try JSONEncoder().encode([PairedAgent(id: id, name: "Desk", host: host, port: port)]), forKey: "agents")
        d.set(true, forKey: "screenHelpSeen")
        let store = Store()
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)

        func window(_ view: some View) -> (UIWindow, UIViewController) {
            let host = UIHostingController(rootView: view.environmentObject(store).environment(\.scenePhase, .active))
            let w = UIWindow(windowScene: scene)
            w.rootViewController = host
            w.makeKeyAndVisible()
            return (w, host)
        }
        func shot(_ w: UIWindow, _ name: String) async throws {
            try await Task.sleep(nanoseconds: 700_000_000)
            let png = UIGraphicsImageRenderer(bounds: w.bounds).pngData { _ in w.drawHierarchy(in: w.bounds, afterScreenUpdates: true) }
            try png.write(to: URL(fileURLWithPath: folder).appendingPathComponent("\(name).png"))
        }
        for (name, remote, keys) in [("screen", false, false), ("remote", true, false), ("keys", false, true)] {
            let (w, host) = window(NavigationStack { PCScreenView(device: device, remote: remote, keyboard: keys) })
            try await Task.sleep(nanoseconds: 1_500_000_000)
            try await shot(w, "\(name)-large-portrait")
            ScreenOrientation.turn(toLandscape: true)
            try await eventually("landscape") { scene.interfaceOrientation.isLandscape }
            try await shot(w, "\(name)-large-landscape")
            if name == "screen", let c = Self.find(ScreenCanvasView.self, in: host.view) {
                // The PC's pointer over a video picture (black here).
                c.showVideo(.init())
                c.setPCCursor(VideoCursor(x: 0.4, y: 0.4, on: true, shape: "text"))
                try await shot(w, "pointer")
                c.showImages()
            }
            ScreenOrientation.turn(toLandscape: false)
            try await eventually("portrait") { scene.interfaceOrientation == .portrait }
            // An iPhone SE.
            w.frame = CGRect(x: 0, y: 0, width: 375, height: 667)
            try await shot(w, "\(name)-small-portrait")
            w.frame = CGRect(x: 0, y: 0, width: 667, height: 375)
            host.traitOverrides.verticalSizeClass = .compact
            try await shot(w, "\(name)-small-landscape")
            w.isHidden = true
            w.rootViewController = nil
        }
        let m = try await opened()
        for (name, view) in [("settings", AnyView(ScreenSettingsSheet(model: m))), ("windows", AnyView(WindowPicker(model: m)))] {
            let (w, _) = window(view)
            try await shot(w, name)
            w.isHidden = true
            w.rootViewController = nil
        }
        m.close()
    }

    private static func find<V: UIView>(_ t: V.Type, in v: UIView) -> V? {
        if let v = v as? V { return v }
        for s in v.subviews { if let f = find(t, in: s) { return f } }
        return nil
    }

    /// One black H.264 key frame as the PC sends it: parameter sets and slices behind start codes.
    private static func keyFrame() throws -> Data {
        var session: VTCompressionSession?
        XCTAssertEqual(VTCompressionSessionCreate(allocator: nil, width: 320, height: 176, codecType: kCMVideoCodecType_H264, encoderSpecification: nil,
                                                  imageBufferAttributes: nil, compressedDataAllocator: nil, outputCallback: nil, refcon: nil,
                                                  compressionSessionOut: &session), noErr)
        var image: CVPixelBuffer?
        CVPixelBufferCreate(nil, 320, 176, kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange, nil, &image)
        let s = try XCTUnwrap(session), px = try XCTUnwrap(image)
        let box = Box()
        VTCompressionSessionEncodeFrame(s, imageBuffer: px, presentationTimeStamp: .zero, duration: .invalid, frameProperties: nil, infoFlagsOut: nil) { _, _, b in
            box.sample = b
        }
        VTCompressionSessionCompleteFrames(s, untilPresentationTimeStamp: .invalid)
        let sample = try XCTUnwrap(box.sample), format = try XCTUnwrap(CMSampleBufferGetFormatDescription(sample))
        let start = Data([0, 0, 0, 1])
        var out = Data()
        for i in 0..<2 {
            var p: UnsafePointer<UInt8>?, n = 0
            CMVideoFormatDescriptionGetH264ParameterSetAtIndex(format, parameterSetIndex: i, parameterSetPointerOut: &p, parameterSetSizeOut: &n,
                                                              parameterSetCountOut: nil, nalUnitHeaderLengthOut: nil)
            out += start + Data(bytes: try XCTUnwrap(p), count: n)
        }
        let avcc = [UInt8](try XCTUnwrap(CMSampleBufferGetDataBuffer(sample)).dataBytes())
        var at = 0
        while at + 4 < avcc.count {
            let n = avcc[at..<at + 4].reduce(0) { $0 << 8 | Int($1) }
            out += start + avcc[at + 4..<at + 4 + n]
            at += 4 + n
        }
        return out
    }

    private final class Box: @unchecked Sendable { var sample: CMSampleBuffer? }

    /// A made-up PC desktop: 1280 × 720.
    private static func desktop() -> Data {
        let size = CGSize(width: 1280, height: 720)
        let f = UIGraphicsImageRendererFormat()
        f.scale = 1
        return UIGraphicsImageRenderer(size: size, format: f).jpegData(withCompressionQuality: 0.8) { c in
            UIColor(red: 0.16, green: 0.32, blue: 0.42, alpha: 1).setFill()
            c.fill(CGRect(origin: .zero, size: size))
            UIColor.white.setFill()
            c.fill(CGRect(x: 180, y: 90, width: 780, height: 480))
            UIColor(white: 0.88, alpha: 1).setFill()
            c.fill(CGRect(x: 180, y: 90, width: 780, height: 36))
            UIColor(white: 0.12, alpha: 1).setFill()
            c.fill(CGRect(x: 0, y: 680, width: 1280, height: 40))
            let text = (1...16).map { "Line \($0) of the report on last month's deliveries" }.joined(separator: "\n") as NSString
            text.draw(in: CGRect(x: 200, y: 140, width: 740, height: 420), withAttributes: [.font: UIFont.systemFont(ofSize: 18), .foregroundColor: UIColor.black])
        }
    }
}
#endif
