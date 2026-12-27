// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import SwiftUI
import UIKit

/// Posts input and frame acks to `POST /api/screen/input?session=` one request at a time; what arrives meanwhile is
/// merged into the next (PROTOCOL 20.6). After a batch with input it waits 16 ms, so a dragging finger can't send
/// more than ~60 requests a second; acks alone never wait. A 401 / 403 means the session ended.
final class InputSender: @unchecked Sendable {
    /// The monitor input coordinates refer to, read by the sending task.
    private final class Monitor: @unchecked Sendable {
        private let lock = NSLock()
        private var value: Int
        init(_ v: Int) { value = v }
        func get() -> Int { lock.lock(); defer { lock.unlock() }; return value }
        func set(_ v: Int) { lock.lock(); value = v; lock.unlock() }
    }

    private let queue = InputQueue()
    private let wake: AsyncStream<Void>.Continuation
    private let task: Task<Void, Never>
    private let current: Monitor

    init(client: AgentClient, session: String, monitor: Int, onExpired: @escaping @Sendable () -> Void) {
        let (stream, wake) = AsyncStream.makeStream(of: Void.self, bufferingPolicy: .bufferingNewest(1))
        let q = queue
        let current = Monitor(monitor)
        self.wake = wake
        self.current = current
        task = Task.detached {
            for await _ in stream {
                while !Task.isCancelled {
                    let batch = q.take()
                    if batch.isEmpty { break }
                    do {
                        try await client.screenInput(ScreenInput(monitor: current.get(), events: batch), session: session)
                    } catch let e as APIError where e.status == 401 || e.status == 403 {
                        onExpired()
                    } catch {
                        // A dropped request loses that batch only; the next one goes out as usual.
                    }
                    if batch.contains(where: { !ScreenEvents.isControl($0) }) { try? await Task.sleep(nanoseconds: 16_000_000) }
                }
            }
        }
    }

    var monitor: Int {
        get { current.get() }
        set { current.set(newValue) }
    }

    func send(_ events: [InputEvent]) {
        if queue.push(events) { wake.yield() }
    }

    func close() {
        wake.finish()
        task.cancel()
    }
}

/// What a stream's reader hands to the main thread.
enum StreamEvent {
    case shown
    case image(CGImage)
    case needKey
    case videoFailed
    case broken
    case config(VideoConfig)
    case cursor(VideoCursor)
    case info(VideoInfo)
}

/// Turns stream bytes into pictures on the reader's queue: H.264 records into the video layer (acking each frame on
/// arrival), or MJPEG parts into decoded images.
final class StreamPipe: @unchecked Sendable {
    private let video: VideoParser?
    private let mjpeg: MjpegParser?
    private let renderer: H264Renderer?
    private let sender: InputSender
    private let post: (StreamEvent) -> Void
    private var shownOnce = false
    /// Remote control: the keep-alive stream's pictures are read and thrown away, never decoded.
    private let discard: Bool

    init(renderer: H264Renderer?, sender: InputSender, discard: Bool = false, post: @escaping (StreamEvent) -> Void) {
        self.renderer = renderer
        self.sender = sender
        self.discard = discard
        self.post = post
        video = renderer == nil ? nil : VideoParser()
        mjpeg = renderer == nil ? MjpegParser() : nil
    }

    /// false: the stream is broken (not what Orbit sends); stop reading it.
    func feed(_ data: Data) -> Bool {
        do {
            if let video, let renderer {
                for r in try video.feed(data) {
                    switch r {
                    case .frame(let key, let ms, let au):
                        sender.send([ScreenEvents.ack(ms)]) // on arrival, before decoding: the PC paces itself by it
                        switch renderer.frame(key: key, accessUnit: au) {
                        case .shown:
                            if !shownOnce { shownOnce = true; post(.shown) }
                        case .needKey: post(.needKey)
                        case .failed: post(.videoFailed); return false
                        }
                    case .config(let c): post(.config(c))
                    case .cursor(let c): post(.cursor(c))
                    case .info(let i): post(.info(i))
                    case .keepAlive: break
                    }
                }
            } else if let mjpeg, discard {
                // Its first picture says the stream runs, though nobody sees it (ScreenModel: one renewal per stream).
                if !(try mjpeg.feed(data)).isEmpty, !shownOnce { shownOnce = true; post(.shown) }
            } else if let mjpeg {
                // Only the newest part of a chunk is worth decoding.
                if let last = try mjpeg.feed(data).last, let img = UIImage(data: last)?.preparingForDisplay()?.cgImage {
                    post(.image(img))
                }
            }
            return true
        } catch {
            post(.broken)
            return false
        }
    }
}

/// One screen session with a PC (PROTOCOL 19.6, 20.6): connect, ask for the session (the PC may ask its user),
/// stream while the viewer is on screen, send input. The stream stops when Orbit leaves the screen (the session
/// ends on the PC a minute later) and starts again when it comes back.
@MainActor
final class ScreenModel: ObservableObject {
    enum Phase: Equatable {
        case connecting
        case waiting
        case live
        case failed(String)
    }

    @Published private(set) var phase = Phase.connecting
    @Published private(set) var waitingForPicture = true
    @Published private(set) var video = false
    @Published private(set) var locked = false
    @Published private(set) var monitors: [ScreenMonitor] = []
    @Published private(set) var monitor = 0
    @Published var note: String?
    @Published var mods = StickyMods()
    @Published var trackpad: Bool { didSet { defaults.set(!trackpad, forKey: "screenTouch") } }
    @Published var presetId: String { didSet { defaults.set(presetId, forKey: "screenPreset") } }
    @Published var qualityId: String { didSet { defaults.set(qualityId, forKey: "screenQuality") } }

    let deviceId: String
    let name: String
    /// Remote control (trackpad and keyboard, no picture): Features → Remote control, not Screen sharing.
    let remote: Bool
    private let defaults = UserDefaults.standard
    private var client: AgentClient?
    /// The way to the PC now (home network or Tailscale): it can change while the viewer is open.
    private var route: () -> AgentClient? = { nil }
    private var from = "iPhone"
    private var info: ScreenInfo?
    private var session: String?
    private var admin = false
    private var noVideo = false
    private var renewed = false
    private var running = false
    private var closed = false
    private var sender: InputSender?
    private var reader: StreamReader?
    private var renderer: H264Renderer?
    private weak var canvas: ScreenCanvasView?
    private var retry: Task<Void, Never>?
    private var backoff: UInt64 = 1
    private var lastIdr = Date.distantPast
    private var blockedTold = Date.distantPast
    private var heldTold = Date.distantPast
    private var lockedAt = Date.distantPast
    private var noteTask: Task<Void, Never>?
    /// Which stream events belong to: a stopped stream's last events are dropped.
    private var streamGen = 0

    init(device: Device, remote: Bool = false) {
        deviceId = device.id
        name = device.name
        self.remote = remote
        trackpad = remote || !UserDefaults.standard.bool(forKey: "screenTouch")
        presetId = UserDefaults.standard.string(forKey: "screenPreset") ?? "auto"
        qualityId = UserDefaults.standard.string(forKey: "screenQuality") ?? "medium"
    }

    var isLive: Bool { phase == .live }
    var qualityLabel: String {
        if remote { return ScreenQuality.keepAlive.label }
        return video ? VideoPreset.named(presetId).label : ScreenQuality.named(qualityId).label
    }

    func attach(_ c: ScreenCanvasView) {
        canvas = c
        c.trackpad = trackpad
        c.onInput = { [weak self] prefix, wrapped in self?.input(prefix, wrapped) }
        if video, let renderer { c.showVideo(renderer.layer) }
        if remote { padPicture() }
    }

    /// Remote control: the pad stands for the PC's screen (its shape), with the pointer where it is there.
    private func padPicture() {
        let m = monitors.first { $0.index == monitor }
        canvas?.showPad()
        canvas?.setPicture(w: m?.width ?? 1920, h: m?.height ?? 1080)
        waitingForPicture = false
    }

    // MARK: lifecycle

    func open(client: @escaping () -> AgentClient?, from: String) async {
        route = client
        guard let c = client() else {
            phase = .failed("Pair \(name) with this iPhone first.")
            return
        }
        self.client = c
        self.from = from
        running = true
        closed = false
        await connect()
    }

    /// Takes the way there is now; true when it is another one than before.
    @discardableResult
    private func reroute() -> Bool {
        guard let c = route(), c.host != client?.host || c.port != client?.port else { return false }
        client = c
        return true
    }

    private func makeSender(_ client: AgentClient, _ session: String) -> InputSender {
        InputSender(client: client, session: session, monitor: monitor) { [weak self] in
            Task { @MainActor in self?.expired() }
        }
    }

    func connect() async {
        reroute()
        guard let client else { return }
        phase = .connecting
        do {
            let i = try await client.screenInfo()
            guard i.isEnabled else {
                phase = .failed("Screen control is off on \(name). Turn it on in Orbithread's settings on that PC.")
                return
            }
            info = i
            monitors = i.monitors ?? []
            monitor = i.startMonitor
            await newSession()
        } catch {
            phase = .failed(explain(error, missing: "Update Orbithread on \(name) to control it from this iPhone."))
        }
    }

    /// Asks for a session on the current monitor; the PC may ask its user first (up to 30 s).
    func newSession() async {
        reroute()
        guard let client else { return }
        stopStream()
        sender?.close()
        sender = nil
        session = nil
        phase = .waiting
        do {
            let s = try await client.screenSession(monitor: monitor)
            guard !closed else { return } // the viewer was closed while the PC asked its user
            guard !s.session.isEmpty else { phase = .failed("Unexpected reply from \(name)."); return }
            session = s.session
            admin = s.admin ?? false
            sender = makeSender(client, s.session)
            phase = .live
            startStream()
        } catch let e as APIError where e.status == 403 {
            phase = .failed("\(name) declined screen sharing.")
        } catch {
            phase = .failed(explain(error, missing: "Update Orbithread on \(name) to view its screen."))
        }
    }

    /// Orbit left the screen: the stream stops (the PC ends the session after a minute without it).
    func pause() {
        running = false
        stopStream()
    }

    func resume() {
        guard !running else { return }
        running = true
        if phase == .live { startStream() }
    }

    func close() {
        running = false
        closed = true
        stopStream()
        sender?.close()
        sender = nil
        noteTask?.cancel()
    }

    func retryAfterFailure() {
        renewed = false
        Task {
            if info == nil { await connect() } else { await newSession() }
        }
    }

    // MARK: stream

    private func startStream() {
        // Left the Wi-Fi, or came back to it: the session goes on over the other way.
        if running, phase == .live, reader == nil, let session, reroute(), let client {
            sender?.close()
            sender = makeSender(client, session)
        }
        guard running, phase == .live, reader == nil, let client, let session, let sender else { return }
        retry?.cancel()
        waitingForPicture = true
        let useVideo = !remote && (info?.h264 ?? false) && !noVideo && !admin
        video = useVideo
        let path: String, accept: String, idle: TimeInterval
        var r: H264Renderer?
        if useVideo {
            let renderer = H264Renderer() // one per stream: a stopped stream's reader may still be finishing a frame
            self.renderer = renderer
            r = renderer
            canvas?.showVideo(renderer.layer)
            let preset = VideoPreset.named(presetId)
            let m = monitors.first { $0.index == monitor }
            let scale = preset.scaleFor(phoneLongPx: phoneLongPx, sourceLongPx: max(m?.width ?? 0, m?.height ?? 0))
            path = ScreenPaths.video(session: session, preset: preset, scale: scale, monitor: monitor)
            accept = "application/x-orbit-video"
            idle = 12 // a keep-alive comes every 2 s
        } else {
            canvas?.showImages()
            path = ScreenPaths.mjpeg(session: session, quality: remote ? ScreenQuality.keepAlive : ScreenQuality.named(qualityId),
                                     monitor: monitor)
            if remote { padPicture() }
            accept = "multipart/x-mixed-replace"
            idle = 120 // unchanged frames are skipped
        }
        let req: URLRequest
        do {
            req = try client.streamRequest(path, from: from, accept: accept)
        } catch {
            show(error.localizedDescription)
            retryLater()
            return
        }
        streamGen += 1
        let gen = streamGen
        let pipe = StreamPipe(renderer: r, sender: sender, discard: remote) { [weak self] e in
            Task { @MainActor in self?.handle(e, gen: gen) }
        }
        reader = StreamReader(request: req, pin: client.pin, idle: idle, onData: { pipe.feed($0) }, onEnd: { [weak self] end in
            Task { @MainActor in self?.ended(end, gen: gen) }
        })
    }

    /// The phone screen's long side in pixels (what Auto quality asks the PC for).
    private var phoneLongPx: Int {
        guard let s = canvas?.window?.windowScene?.screen.nativeBounds else { return 2400 }
        return Int(max(s.width, s.height))
    }

    private func stopStream() {
        streamGen += 1
        retry?.cancel()
        retry = nil
        reader?.cancel()
        reader = nil
    }

    private func retryLater() {
        retry?.cancel()
        let wait = backoff
        backoff = min(backoff * 2, 10)
        retry = Task { [weak self] in
            try? await Task.sleep(nanoseconds: wait * 1_000_000_000)
            guard !Task.isCancelled else { return }
            self?.startStream()
        }
    }

    private func ended(_ end: StreamReader.End, gen: Int) {
        guard gen == streamGen else { return }
        reader = nil
        guard running, phase == .live else { return }
        switch end {
        case .status(409) where video:
            noVideo = true
            show("\(name) can't send video: using the basic stream")
            startStream()
        case .status(401), .status(403), .status(404), .status(410):
            expired()
        case .status(let s):
            show("\(name) answered with an error (\(s)).")
            retryLater()
        case .failed(let e):
            let kind = AgentClient.classify(e)
            show(client?.pin == nil ? AgentClient.networkText(e, kind: kind, pc: name) : AgentClient.lanText(e, kind: kind, pc: name))
            retryLater()
        case .ended:
            retryLater()
        }
    }

    /// The session is gone (it timed out on the PC, or the PC ended it): one new session, then give up.
    private func expired() {
        guard phase == .live else { return }
        if !renewed {
            renewed = true
            Task { await newSession() }
        } else {
            stopStream()
            phase = .failed("\(name) ended screen sharing.")
        }
    }

    private func handle(_ e: StreamEvent, gen: Int) {
        guard gen == streamGen, reader != nil else { return } // a stream that was stopped meanwhile
        switch e {
        case .shown:
            waitingForPicture = false
            renewed = false
            backoff = 1
        case .image(let img):
            canvas?.showImage(img)
            if waitingForPicture { waitingForPicture = false; renewed = false; backoff = 1 }
            locked = false
        case .needKey:
            if Date().timeIntervalSince(lastIdr) > 1 {
                lastIdr = Date()
                sender?.send([ScreenEvents.idr()])
            }
        case .videoFailed:
            noVideo = true
            show("This iPhone can't play the video: using the basic stream")
            stopStream()
            startStream()
        case .broken:
            stopStream()
            show("Unexpected stream from \(name).")
            retryLater()
        case .config(let c):
            canvas?.setPicture(w: c.w, h: c.h)
            locked = false
        case .cursor(let c):
            canvas?.setPCCursor(c.point)
        case .info(let i):
            let now = Date()
            if i.blocked == true && now.timeIntervalSince(blockedTold) > 20 {
                blockedTold = now
                show("\(name) ignores taps and keys: it's locked, or an admin window is in front. Someone there has to close or answer it.")
            }
            if i.held == true && now.timeIntervalSince(heldTold) > 20 {
                heldTold = now
                show("A game or another program on \(name) is holding the pointer, so Orbithread can't control it. Close it there to go on.")
            }
            if i.locked == true {
                lockedAt = now
                locked = true
                // Repeated about every 2 s while the PC waits; quiet for 6 s means it isn't waiting any more.
                Task { [weak self] in
                    try? await Task.sleep(nanoseconds: 6_000_000_000)
                    guard let self, Date().timeIntervalSince(self.lockedAt) >= 6 else { return }
                    self.locked = false
                }
            }
        }
    }

    // MARK: input

    private func input(_ prefix: [InputEvent], _ wrapped: [InputEvent]) {
        guard let sender else { return }
        sender.send(prefix + (wrapped.isEmpty ? [] : mods.wrap(wrapped)))
    }

    func typeText(_ s: String) {
        sender?.send(mods.typed(s))
    }

    func backspace() {
        sender?.send([mods.key("backspace")])
    }

    /// A key or shortcut ("ctrl+c"), with the held modifiers added.
    func key(_ k: String) {
        sender?.send([mods.key(k)])
    }

    func paste(_ text: String) {
        guard let sender else { return }
        if text.isEmpty {
            show("The clipboard is empty")
        } else if text.utf8.count > 1 << 20 {
            show("That clipboard is over 1 MB")
        } else {
            sender.send([ScreenEvents.paste(text)])
            show("Pasted on \(name)")
        }
    }

    func setTrackpad(_ on: Bool) {
        guard !remote else { return } // remote control has no picture to touch
        trackpad = on
        canvas?.trackpad = on
        show(on ? "Trackpad: drag to move the pointer, tap to click" : "Touch: tap where you want to click")
    }

    func fit() { canvas?.resetZoom() }

    func pickMonitor(_ i: Int) {
        guard i != monitor else { return }
        monitor = i
        if video {
            // No reconnect: the PC switches and sends a new config and key frame (PROTOCOL 20.6 target).
            sender?.monitor = i
            sender?.send([InputEvent(t: "target", monitor: i)])
        } else {
            Task { await newSession() }
        }
    }

    func pickPreset(_ id: String) {
        presetId = id
        guard video else { return }
        let p = VideoPreset.named(id)
        let m = monitors.first { $0.index == monitor }
        let scale = p.scaleFor(phoneLongPx: phoneLongPx, sourceLongPx: max(m?.width ?? 0, m?.height ?? 0))
        sender?.send([ScreenEvents.rate(p, scale: scale)]) // no reconnect
    }

    func pickQuality(_ id: String) {
        qualityId = id
        guard !video else { return }
        stopStream()
        startStream()
    }

    // MARK: notes

    func show(_ text: String) {
        note = text
        noteTask?.cancel()
        noteTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 3_000_000_000)
            guard !Task.isCancelled else { return }
            self?.note = nil
        }
    }

    private func explain(_ error: Error, missing: String) -> String {
        if let e = error as? APIError, e.status == 404 { return missing }
        return error.localizedDescription
    }
}
