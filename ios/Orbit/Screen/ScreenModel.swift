// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import Network
import SwiftUI
import UIKit

/// One screen session with a PC (PROTOCOL 19.6, 20.6): connect, ask for the session (the PC may ask its user), stream
/// while the viewer is on screen, send input. When Orbit leaves the screen the stream is given back and the session
/// kept (the PC ends it a minute later), so coming back soon doesn't ask again.
@MainActor
final class ScreenModel: ObservableObject {
    enum Phase: Equatable {
        case connecting
        case waiting
        case live
        case failed(String)
    }

    /// The PC asks for its admin password; error = what was wrong with the last one.
    struct AdminAsk: Equatable {
        var challenge: AdminChallenge
        var error: String?
    }

    @Published private(set) var phase = Phase.connecting
    @Published private(set) var waitingForPicture = true
    @Published private(set) var video = false
    @Published private(set) var locked = false
    @Published private(set) var monitors: [ScreenMonitor] = []
    @Published private(set) var monitor = 0
    /// The one window shared instead of the whole screen.
    @Published private(set) var window: ScreenWindow?
    @Published private(set) var admin = false
    @Published private(set) var stats: String?
    /// Text an input method is composing, not sent yet.
    @Published private(set) var composing = ""
    @Published var adminAsk: AdminAsk?
    @Published var note: String?
    @Published var mods = StickyMods()
    @Published var trackpad: Bool { didSet { defaults.set(!trackpad, forKey: "screenTouch") } }
    @Published var presetId: String { didSet { defaults.set(presetId, forKey: "screenPreset") } }
    @Published var qualityId: String { didSet { defaults.set(qualityId, forKey: "screenQuality") } }
    @Published var fitsWindow: Bool {
        didSet {
            defaults.set(fitsWindow, forKey: "screenFitsWindow")
            if fitsWindow { fitWindow() }
        }
    }
    @Published var showsStats: Bool {
        didSet {
            defaults.set(showsStats, forKey: "screenStats")
            if !showsStats { stats = nil }
        }
    }
    @Published var showsButtons: Bool { didSet { defaults.set(showsButtons, forKey: remote ? "remoteButtons" : "screenButtons") } }
    @Published var pad: PadSettings {
        didSet {
            defaults.set(pad.pointer, forKey: "padPointer")
            defaults.set(pad.scrolling, forKey: "padScrolling")
            defaults.set(pad.natural, forKey: "padNatural")
            scrolling.settings = pad
        }
    }

    let deviceId: String
    let name: String
    let keys: ScreenKeys
    /// Remote control (trackpad and keyboard, no picture): Features → Remote control, not Screen sharing.
    let remote: Bool
    /// Modifiers held on a keyboard connected to the iPhone, for Ctrl+click.
    var heldModifiers: Set<String> = []
    weak var catcher: KeyCatcherView?

    private let defaults = UserDefaults.standard
    private var client: AgentClient?
    /// The way to the PC now (home network or Tailscale): it can change while the viewer is open.
    private var route: () -> AgentClient? = { nil }
    private var from = "iPhone"
    private var info: ScreenInfo?
    private var session: String?
    private var noVideo = false
    /// Tries of the video stream the PC refused (409) in a row.
    private var refused = 0
    private var renewed = false
    private var running = false
    private var closed = false
    /// The viewer opened, or a request failed, while Orbit was away: ask again when it is back.
    private var interrupted = false
    private var sender: InputSender?
    private var senderGen = 0
    /// What the last sender may have left pressed on the PC; the next one lets go of it first.
    private var leftPressed: [InputEvent] = []
    private var reader: StreamReader?
    private var renderer: H264Renderer?
    private weak var canvas: ScreenCanvasView?
    private var retry: Task<Void, Never>?
    private var restarting: Task<Void, Never>?
    /// Giving the stream back to the PC. One at a time, and the next stream starts after it: the PC ends whatever stream
    /// the session has when the request arrives.
    private var handover: Task<Void, Never>?
    private var backoff: UInt64 = 1
    private var lastIdr = Date.distantPast
    private var blockedTold = Date.distantPast
    private var heldTold = Date.distantPast
    private var errorTold = Date.distantPast
    private var lockedAt = Date.distantPast
    private var lastRestart = Date.distantPast
    private var losses = 0
    private var noteTask: Task<Void, Never>?
    private var fitTask: Task<Void, Never>?
    private var fitted: (w: Int, h: Int)?
    private var path: NWPathMonitor?
    private var network: String?
    private var scrolling = ScrollSteps()
    private var steps = Steps()
    /// What can hold a mouse button down: a finger on the canvas, or the button on the screen.
    enum Presser { case canvas, button }
    /// The buttons held now: by what, and the modifiers that went down with them and come up with them (Shift+drag).
    private var presses: [String: (by: Presser, mods: [String])] = [:]
    /// Another window or monitor was picked and its picture isn't here yet: a tap would be meant for the old one.
    private var switching: String?
    /// The PC switched; its next picture shows the new target.
    private var switched = false
    private var switchTask: Task<Void, Never>?
    private var deadline: Task<Void, Never>?
    private var scrollUsedMods = false
    /// The last key of a connected keyboard goes on while it is held.
    private var repeating = false
    /// Which stream events belong to: a stopped stream's last events are dropped.
    private var streamGen = 0

    init(device: Device, remote: Bool = false) {
        deviceId = device.id
        name = device.name
        keys = ScreenKeys(os: device.os)
        self.remote = remote
        let d = UserDefaults.standard
        func number(_ k: String) -> Double { PadSettings.clamped(d.object(forKey: k) as? Double ?? 1) }
        trackpad = remote || !d.bool(forKey: "screenTouch")
        presetId = d.string(forKey: "screenPreset") ?? "auto"
        qualityId = d.string(forKey: "screenQuality") ?? "medium"
        fitsWindow = d.bool(forKey: "screenFitsWindow")
        showsStats = d.bool(forKey: "screenStats")
        showsButtons = d.object(forKey: remote ? "remoteButtons" : "screenButtons") as? Bool ?? remote
        pad = PadSettings(pointer: number("padPointer"), scrolling: number("padScrolling"), natural: d.object(forKey: "padNatural") as? Bool ?? true)
    }

    var isLive: Bool { phase == .live }
    private let picture = ScreenPicture()
    @Published private(set) var floating = false
    var canFloat: Bool { ScreenPicture.supported && video && takesInput && !remote }

    func floatScreen() {
        guard canFloat else { return }
        floating = true
        canvas?.letGo()
        heldModifiers.removeAll()
        mods = StickyMods()
        repeating = false
        composing = ""
        presses.removeAll()
        sender?.releaseForViewing()
        picture.start { [weak self] error in
            guard let self else { return }
            self.floating = false
            if let error { self.show(error) }
            if UIApplication.shared.applicationState == .background { self.pause() }
        }
    }

    func restoreScreen() { picture.requestStop() }

    var takesInput: Bool { !floating && isLive && reader != nil && !waitingForPicture && switching == nil }
    /// Where the pointer drawn on the iPhone is; nil: only the PC knows.
    var pointer: (Double, Double)? { canvas?.pointer }
    var canShareWindows: Bool { video && info?.windows == true }
    var canAdmin: Bool { info?.admin == true || admin }

    func attach(_ c: ScreenCanvasView) {
        canvas = c
        c.model = self
        c.trackpad = trackpad
        if video, let renderer { c.showVideo(renderer.layer) }
        if remote { c.showPad() }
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
        watchNetwork()
        await connect()
    }

    /// Takes the way there is now; true when it is another one than before.
    @discardableResult
    private func reroute() -> Bool {
        guard let c = route(), c.host != client?.host || c.port != client?.port else { return false }
        client = c
        return true
    }

    func connect() async {
        reroute()
        guard let client else { return }
        phase = .connecting
        do {
            let i = try await client.screenInfo()
            guard !closed else { return }
            guard i.isEnabled else {
                phase = .failed("Screen control is off on \(name). Turn it on in Orbithread's settings on that PC.")
                return
            }
            info = i
            monitors = i.monitors ?? []
            monitor = i.startMonitor
            await newSession()
        } catch {
            failed(explain(error, missing: "Update Orbithread on \(name) to control it from this iPhone."))
        }
    }

    /// Asks for a session on the current monitor; the PC may ask its user first (up to 30 s).
    func newSession() async {
        reroute()
        guard let client, !closed else { return }
        stopStream()
        dropSender()
        session = nil
        window = nil
        refused = 0
        phase = .waiting
        do {
            let s = try await client.screenSession(monitor: monitor)
            guard !closed else { return } // the viewer was closed while the PC asked its user
            guard !s.session.isEmpty else { phase = .failed("Unexpected reply from \(name)."); return }
            session = s.session
            admin = s.admin ?? false
            phase = .live
            startStream()
        } catch let e as APIError where e.status == 403 {
            phase = .failed("\(name) declined screen sharing.")
        } catch {
            failed(explain(error, missing: "Update Orbithread on \(name) to view its screen."))
        }
    }

    /// iOS ends requests when Orbit leaves the screen; that isn't an error to show, but one to repeat.
    private func failed(_ message: String) {
        guard !closed else { return }
        if running { phase = .failed(message) } else { interrupted = true }
    }

    /// Orbit left the screen. Buttons and keys come up, then the PC gets its stream back but keeps the session for a
    /// minute.
    func pause() {
        guard running else { return }
        keepPicture()
        running = false
        streamGen += 1
        retry?.cancel()
        restarting?.cancel()
        canvas?.letGo()
        let sender = sender, reader = reader, client = client, session = session
        self.sender = nil
        self.reader = nil
        presses = [:] // finish() lets go of them
        giveBack { [weak self] in
            await sender?.finish()
            if let sender { self?.leftPressed = sender.pressed } // else an earlier one's still count
            if let client, let session, reader != nil { await Self.release(client, session) }
            reader?.cancel()
        }
    }

    func resume() {
        guard !running, !closed else { return }
        running = true
        Task {
            while let h = handover {
                await h.value
                if handover == h { break } // else Orbit left again meanwhile, and gives another stream back
            }
            guard running else { return }
            if interrupted {
                interrupted = false
                if info == nil { await connect() } else { await newSession() }
            } else if phase == .live {
                startStream()
            }
        }
    }

    func close() {
        guard !closed else { return }
        if running { keepPicture() }
        running = false
        closed = true
        picture.stop()
        streamGen += 1
        retry?.cancel()
        restarting?.cancel()
        noteTask?.cancel()
        fitTask?.cancel()
        switchTask?.cancel()
        deadline?.cancel()
        path?.cancel()
        path = nil
        let sender = sender, reader = reader
        self.sender = nil
        self.reader = nil
        // The PC takes the last releases only while the stream is open, so it ends after them.
        inBackground {
            await sender?.finish()
            reader?.cancel()
        }
    }

    /// The whole screen as it is now becomes the picture on the PC's page. Not a shared window, which isn't the PC's
    /// screen, and nothing of Admin mode or a locked PC.
    private func keepPicture() {
        guard !remote, phase == .live, !waitingForPicture, !locked, !admin, window == nil, switching == nil,
              let shown = canvas?.shownPicture() else { return }
        ScreenPictures.shared.save(shown, for: deviceId)
    }

    @discardableResult
    private func giveBack(_ work: @escaping @MainActor () async -> Void) -> Task<Void, Never> {
        let before = handover
        let t = inBackground {
            await before?.value
            await work()
        }
        handover = t
        return t
    }

    /// Runs to its end also while Orbit leaves the screen.
    @discardableResult
    private func inBackground(_ work: @escaping @MainActor () async -> Void) -> Task<Void, Never> {
        var id = UIBackgroundTaskIdentifier.invalid
        let task = Task { @MainActor in
            await work()
            if id != .invalid { UIApplication.shared.endBackgroundTask(id); id = .invalid }
        }
        id = UIApplication.shared.beginBackgroundTask(withName: "Orbithread screen") {
            MainActor.assumeIsolated {
                task.cancel()
                if id != .invalid { UIApplication.shared.endBackgroundTask(id); id = .invalid }
            }
        }
        return task
    }

    /// Asks the PC for the stream back, for at most 2 seconds. An older PC (404) ends the session with the stream.
    private static func release(_ client: AgentClient, _ session: String) async {
        let ask = Task { try? await client.releaseScreen(session: session) }
        let late = Task {
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            ask.cancel()
        }
        await ask.value
        late.cancel()
    }

    func retryAfterFailure() {
        renewed = false
        noVideo = false
        Task {
            if info == nil { await connect() } else { await newSession() }
        }
    }

    // MARK: network changes

    /// Leaving the Wi-Fi cuts the stream without a word: start it again right away over the way there is now, instead of
    /// waiting for it to time out.
    private func watchNetwork() {
        guard path == nil else { return }
        let m = NWPathMonitor()
        m.pathUpdateHandler = { [weak self] p in
            let now = "\(p.status) \(p.availableInterfaces.first?.name ?? "")"
            Task { @MainActor in self?.networkChanged(now) }
        }
        m.start(queue: .global(qos: .utility))
        path = m
    }

    private func networkChanged(_ now: String) {
        defer { network = now }
        guard let network, network != now, running, phase == .live else { return }
        Task { [weak self] in
            try? await Task.sleep(nanoseconds: 1_000_000_000) // Orbit notices the new network at the same moment
            guard let self, self.network == now, self.running, self.phase == .live else { return }
            let moved = self.route().map { $0.host != self.client?.host || $0.port != self.client?.port } ?? false
            if moved || self.client?.pin != nil || self.reader == nil { self.restartStream() }
        }
    }

    // MARK: stream

    private func makeSender(_ client: AgentClient, _ session: String) -> InputSender {
        senderGen += 1
        let gen = senderGen
        let s = InputSender(monitor: monitor, pressed: leftPressed,
                            post: { try await client.screenInput($0, session: session) },
                            report: { [weak self] o in Task { @MainActor in self?.report(o, gen: gen) } })
        leftPressed = []
        return s
    }

    private func dropSender() {
        guard let old = sender else { return }
        leftPressed = old.pressed
        presses = [:] // the next sender lets go of them
        sender = nil
        senderGen += 1 // what it lost is said here, not again when its last request ends
        if old.close().contains(where: Self.isFelt) { lost() }
    }

    private func startStream() {
        guard running, phase == .live, reader == nil, let session else { return }
        picture.stop()
        guard running else { return }
        // Left the Wi-Fi, or came back to it: the session goes on over the other way.
        if reroute() { dropSender() }
        guard let client else { return }
        let sender = sender ?? makeSender(client, session)
        self.sender = sender
        retry?.cancel()
        waitingForPicture = true
        let useVideo = !remote && (info?.h264 ?? false) && !noVideo && !admin
        video = useVideo
        if !useVideo { window = nil; stats = nil }
        let path: String, accept: String, idle: TimeInterval
        var r: H264Renderer?
        if useVideo {
            let renderer = H264Renderer() // one per stream: a stopped stream's reader may still be finishing a frame
            self.renderer = renderer
            r = renderer
            canvas?.showVideo(renderer.layer)
            picture.prepare(renderer.layer)
            path = ScreenPaths.video(session: session, preset: VideoPreset.named(presetId), scale: streamScale, monitor: monitor,
                                     window: window?.id ?? "", fit: fitsWindow ? windowSize : nil)
            accept = "application/x-orbit-video"
            idle = 12 // a keep-alive comes every 2 s
        } else {
            if remote { canvas?.showPad() } else { canvas?.showImages() }
            path = ScreenPaths.mjpeg(session: session, quality: remote ? ScreenQuality.keepAlive : ScreenQuality.named(qualityId),
                                     monitor: monitor)
            accept = "multipart/x-mixed-replace"
            idle = 120 // older PCs send nothing while the screen stands still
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
        switching = nil
        switched = false // this stream starts with what is picked now
        if useVideo { expectPicture(gen) }
        let pipe = StreamPipe(renderer: r, sender: sender, discard: remote) { [weak self] e in
            Task { @MainActor in self?.handle(e, gen: gen) }
        }
        reader = StreamReader(request: req, pin: client.pin, idle: idle, onData: { pipe.feed($0) }, onEnd: { [weak self] end in
            Task { @MainActor in self?.ended(end, gen: gen) }
        })
    }

    /// A video that never shows a picture is given up for the basic stream. A locked PC may take its time.
    private func expectPicture(_ gen: Int) {
        deadline?.cancel()
        deadline = Task { [weak self] in
            while true {
                try? await Task.sleep(nanoseconds: 15_000_000_000)
                guard !Task.isCancelled, let self, gen == self.streamGen, self.waitingForPicture, self.reader != nil else { return }
                if self.locked { continue }
                self.noVideo = true
                self.show("No picture from \(self.name) as video. Using the basic stream.")
                self.restartStream()
                return
            }
        }
    }

    /// The phone screen's long side in pixels (what Auto quality asks the PC for).
    private var phoneLongPx: Int {
        guard let s = canvas?.window?.windowScene?.screen.nativeBounds else { return 2400 }
        return Int(max(s.width, s.height))
    }

    /// The part of the source's size the chosen quality needs on this iPhone. A small window is sent at full size.
    private var streamScale: Double {
        let m = monitors.first { $0.index == monitor }
        var long = max(m?.width ?? 0, m?.height ?? 0)
        if let window {
            if fitsWindow, let f = windowSize { long = max(f.w, f.h) } else if let w = window.w, let h = window.h, w > 0, h > 0 { long = max(w, h) }
        }
        return VideoPreset.named(presetId).scaleFor(phoneLongPx: phoneLongPx, sourceLongPx: long)
    }

    private func sendRate() {
        guard video else { return }
        sender?.send([ScreenEvents.rate(VideoPreset.named(presetId), scale: streamScale)]) // no reconnect
    }

    private func stopStream() {
        picture.stop()
        streamGen += 1
        retry?.cancel()
        retry = nil
        restarting?.cancel()
        restarting = nil
        reader?.cancel()
        reader = nil
    }

    /// Starts the stream again on the same session. Hanging up would end the session and ask the PC's user again, so the
    /// PC is asked to give it back first.
    private func restartStream() {
        guard running, phase == .live, let session else { return }
        streamGen += 1
        lastRestart = Date()
        retry?.cancel()
        let old = reader
        reader = nil
        waitingForPicture = true
        restarting?.cancel()
        let c = route() ?? client
        let done = giveBack {
            if old != nil, let c { await Self.release(c, session) }
            old?.cancel()
        }
        restarting = Task { [weak self] in
            await done.value
            guard !Task.isCancelled else { return }
            self?.startStream()
        }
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
        picture.stop()
        guard running, phase == .live else { return }
        waitingForPicture = true
        switch end {
        case .status(409) where video:
            // Once can be the old stream still ending there; twice means the PC has no video to send.
            refused += 1
            if refused < 2 { retryLater(); return }
            noVideo = true
            show("\(name) can't send video. Using the basic stream.")
            startStream()
        case .status(404) where window != nil:
            window = nil
            show("That window was closed. Showing the whole screen.")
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
        guard phase == .live, running else { return }
        if !renewed {
            renewed = true
            Task { await newSession() }
        } else {
            stopStream()
            dropSender()
            phase = .failed("\(name) ended screen sharing.")
        }
    }

    private func gotPicture() {
        guard waitingForPicture else { return }
        waitingForPicture = false
        renewed = false
        refused = 0
        backoff = 1
    }

    private func handle(_ e: StreamEvent, gen: Int) {
        guard gen == streamGen, reader != nil else { return } // a stream that was stopped meanwhile
        switch e {
        case .shown:
            gotPicture()
            if switched { switching = nil; switched = false }
        case .image(let img):
            canvas?.showImage(img)
            gotPicture()
            locked = false
        case .needKey:
            if Date().timeIntervalSince(lastIdr) > 1 {
                lastIdr = Date()
                sender?.send([ScreenEvents.idr()])
            }
        case .videoFailed:
            noVideo = true
            show("This iPhone can't play the video. Using the basic stream.")
            restartStream()
        case .broken:
            show("Unexpected stream from \(name).")
            waitingForPicture = true
            let wait = backoff
            backoff = min(backoff * 2, 10)
            retry?.cancel()
            retry = Task { [weak self] in
                try? await Task.sleep(nanoseconds: wait * 1_000_000_000)
                if !Task.isCancelled { self?.restartStream() }
            }
        case .config(let c):
            canvas?.setPicture(w: c.w, h: c.h)
            locked = false
            switched = switching != nil && c.target.map { Self.target($0.monitor ?? monitor, $0.window ?? "") } == switching
        case .cursor(let c):
            canvas?.setPCCursor(c)
        case .info(let i):
            told(i)
        }
    }

    private func told(_ i: VideoInfo) {
        let now = Date()
        if i.closed == true, window != nil {
            // The PC may still show the window from before the one that is gone, so the whole screen is asked for.
            window = nil
            fitted = nil
            show("That window was closed. Showing the whole screen.")
            switches(to: Self.target(monitor, ""))
            send([ScreenEvents.target(monitor)])
            sendRate()
        }
        if let t = i.title, window != nil { window?.title = String(t.prefix(300)) }
        if showsStats, let s = i.summary { stats = s }
        if i.blocked == true && now.timeIntervalSince(blockedTold) > 20 {
            blockedTold = now
            show("\(name) ignores taps and keys: it's locked, or an admin window is in front. " +
                (canAdmin ? "Turn on Admin mode in the menu to answer it here." : "Someone there has to close or answer it."))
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

    // MARK: input

    /// What happened to a batch. Taps and text that didn't arrive are said, never sent again by themselves.
    private func report(_ o: InputSender.Outcome, gen: Int) {
        guard gen == senderGen else { return }
        switch o {
        case .sent(let events):
            losses = 0
            if events.contains(where: { $0.t == "paste" }) { show("Pasted on \(name)") }
        case .expired(let events):
            if events.contains(where: Self.isFelt) { lost() }
            expired()
        case .lost(let events, let error):
            let status = (error as? APIError)?.status
            if status == nil {
                losses += 1
                // The stream can hang for seconds on a network that is gone; two lost requests say so earlier.
                if losses >= 2, reader != nil, Date().timeIntervalSince(lastRestart) > 5 { restartStream() }
            }
            let felt = events.contains(where: Self.isFelt)
            if felt { catcher?.lost() }
            if events.contains(where: { $0.t == "paste" }) {
                show(status == nil ? "The clipboard may not have reached \(name)" : "The clipboard didn't reach \(name)")
            } else if status == nil || status == 409 { // 409: the stream had just ended
                if felt { lost() }
            } else if !events.isEmpty, Date().timeIntervalSince(errorTold) > 10 {
                errorTold = Date()
                if let e = error as? APIError, InputSender.isOff(e) {
                    show("Remote control is off on \(name). Turn it on in Orbithread's settings there.")
                } else if status == 400, events.contains(where: { $0.t == "rel" }) {
                    show("Update Orbithread on \(name) to use this trackpad.")
                } else {
                    show(error.localizedDescription)
                }
            }
        }
    }

    /// Clicks and text: the person notices when one is missing. Movement goes on by itself.
    private static func isFelt(_ e: InputEvent) -> Bool { !["move", "rel", "scroll", "wheel"].contains(e.t) && !ScreenEvents.isControl(e) }

    /// "May": a request can arrive and only its answer get lost.
    private func lost() {
        show("That may not have reached \(name)")
        catcher?.lost()
    }

    /// Stream settings and letting go: always on their way.
    private func send(_ events: [InputEvent]) { sender?.send(events) }

    /// What the person does. false: the PC can't take it now, and it isn't kept for later, when the screen may show
    /// something else.
    @discardableResult
    private func act(_ events: [InputEvent]) -> Bool {
        guard takesInput else { return false }
        sender?.send(events)
        return true
    }

    /// The sticky modifiers and those held on a connected keyboard.
    private var modifiers: [String] { ScreenEvents.modOrder.filter { mods.active.contains($0) || heldModifiers.contains($0) } }

    private func moves(_ p: (Double, Double)?) -> [InputEvent] { p.map { [ScreenEvents.move($0.0, $0.1)] } ?? [] }

    func movePointer(to x: Double, _ y: Double) { act([ScreenEvents.move(x, y)]) }

    /// Without the picture: from where the PC's pointer is, in points of a screen `PointerSpeed.screen` long.
    func movePointer(by dx: Double, _ dy: Double) {
        let m = monitors.first { $0.index == monitor }
        // A Mac counts in points already; elsewhere it is pixels, more of them on a 4K screen.
        let k = keys.mac ? 1 : min(max(Double(max(m?.width ?? 0, m?.height ?? 0)) / PointerSpeed.screen, 1), 8)
        let (x, y) = steps.add(dx * k, dy * k)
        if x != 0 || y != 0 { act([ScreenEvents.rel(x, y)]) }
    }

    func click(_ button: String, at p: (Double, Double)?) {
        guard takesInput, presses[button] == nil else { return } // a click would let go of the held button
        catcher?.caretMoves()
        act(moves(p) + mods.wrap([ScreenEvents.click(button)], also: heldModifiers))
    }

    /// Presses a mouse button until `release`, with the modifiers on now held as long.
    func press(_ button: String, at p: (Double, Double)?, by: Presser) {
        guard takesInput, presses[button] == nil else { return }
        catcher?.caretMoves()
        let m = modifiers
        presses[button] = (by, m)
        mods.consume()
        act(moves(p) + m.map(ScreenEvents.keyDown) + [ScreenEvents.down(button)])
    }

    /// Only what pressed the button lets go of it.
    func release(_ button: String, by: Presser) {
        guard let p = presses[button], p.by == by else { return }
        presses[button] = nil
        send([ScreenEvents.up(button)] + p.mods.reversed().map(ScreenEvents.keyUp))
    }

    func scrollBegan(at p: (Double, Double)?) {
        scrolling.fine = admin ? 0 : info?.fineWheel ?? 0 // the admin helper takes whole notches
        scrolling.mac = keys.mac
        scrolling.settings = pad
        scrolling.reset()
        act(moves(p))
    }

    func scroll(_ dx: Double, _ dy: Double) {
        guard let e = scrolling.add(dx, dy) else { return }
        // Ctrl+scroll zooms, Shift+scroll goes sideways. Alt and Win alone would open menus there.
        let m = modifiers.filter { $0 == "ctrl" || $0 == "shift" || (keys.mac && $0 == "win") }
        if !m.isEmpty { scrollUsedMods = true }
        act(m.map(ScreenEvents.keyDown) + [e] + m.reversed().map(ScreenEvents.keyUp))
    }

    func scrollEnded() {
        if scrollUsedMods { mods.consume() }
        scrollUsedMods = false
    }

    /// false: a sticky modifier made it a shortcut, so it isn't text on the PC.
    func typeText(_ s: String) -> Bool {
        guard takesInput else { show("That didn't reach \(name)"); return false }
        let plain = mods.active.isEmpty
        act(mods.typed(s))
        return plain
    }

    func backspace() { if takesInput { act([mods.key("backspace")]) } }

    func compose(_ s: String) { if s != composing { composing = s } }

    /// A key or shortcut of the panel ("ctrl+c"), with the sticky modifiers added.
    func key(_ k: String) {
        guard takesInput else { return }
        catcher?.caretMoves()
        act([mods.key(k)])
    }

    /// A key of a connected keyboard. again: it is held down; repeats stop while the network can't keep up.
    func hardwareKey(_ k: String, again: Bool) {
        let repeats = keys.repeats(ScreenEvents.combo(mods.active, k)) // the panel's modifiers count too
        if !again { repeating = repeats } else if !repeats || !repeating || sender?.waiting ?? 0 > 3 { return }
        key(k)
    }

    func paste(_ text: String) {
        if text.isEmpty {
            show("The clipboard is empty")
        } else if text.utf8.count > 1 << 20 {
            show("That clipboard is over 1 MB")
        } else if !takesInput {
            show("\(name) isn't connected yet")
        } else {
            catcher?.caretMoves()
            act([ScreenEvents.paste(text)]) // said when it arrived (report)
        }
    }

    // MARK: view options

    func setTrackpad(_ on: Bool) {
        guard !remote else { return } // remote control has no picture to touch
        trackpad = on
        canvas?.trackpad = on
        show(on ? "Trackpad: drag to move the pointer, tap to click" : "Touch: tap where you want to click")
    }

    func fit() { canvas?.resetZoom() }

    func pickMonitor(_ i: Int) {
        guard i != monitor || window != nil else { return }
        monitor = i
        window = nil
        fitted = nil
        canvas?.resetZoom()
        sender?.monitor = i
        if video {
            // No reconnect: the PC switches and sends a new config and key frame (PROTOCOL 20.6 target).
            switches(to: Self.target(i, ""))
            send([ScreenEvents.target(i), ScreenEvents.rate(VideoPreset.named(presetId), scale: streamScale)])
        } else {
            Task { await newSession() } // the basic stream shows the monitor its session was made for
        }
    }

    func pickPreset(_ id: String) {
        presetId = id
        sendRate()
    }

    func pickQuality(_ id: String) {
        qualityId = id
        if !video && !remote { restartStream() }
    }

    private static func target(_ monitor: Int, _ window: String) -> String { window.isEmpty ? "\(monitor)" : window }

    /// Waits with input until the new target's picture is here, for at most 4 seconds: a new stream asks for it.
    private func switches(to t: String) {
        switching = t
        switched = false
        switchTask?.cancel()
        switchTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 4_000_000_000)
            guard !Task.isCancelled, let self, self.switching == t else { return }
            self.restartStream()
        }
    }

    // MARK: one window

    func windows() async throws -> [ScreenWindow] {
        guard let client, let session else { return [] }
        return try await client.screenWindows(session: session)
    }

    /// Shares one window; nil = the whole screen again.
    func pickWindow(_ w: ScreenWindow?) {
        guard video, w?.id != window?.id else { return }
        window = w
        fitted = nil
        canvas?.resetZoom()
        switches(to: Self.target(monitor, w?.id ?? ""))
        send([ScreenEvents.target(monitor, window: w?.id ?? "")])
        if w != nil, fitsWindow { fitWindow() } else { sendRate() }
    }

    /// The size a shared window gets to fill this iPhone.
    private var windowSize: (w: Int, h: Int)? {
        guard window != nil, let s = canvas?.bounds.size, s.width > 0, s.height > 0 else { return nil }
        return ScreenWindows.fit(Double(s.width), Double(s.height))
    }

    private func fitWindow() {
        guard video, fitsWindow, let f = windowSize, fitted?.w != f.w || fitted?.h != f.h else { return }
        fitted = f
        send([ScreenEvents.fit(f.w, f.h), ScreenEvents.rate(VideoPreset.named(presetId), scale: streamScale)])
    }

    /// The picture's place on the iPhone changed (rotation): the shared window follows once it has settled.
    func viewResized(_ size: CGSize) {
        guard window != nil, fitsWindow else { return }
        fitTask?.cancel()
        fitTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 500_000_000)
            guard !Task.isCancelled else { return }
            self?.fitWindow()
        }
    }

    // MARK: admin mode

    func toggleAdmin() {
        guard let client, let session else { return }
        let on = !admin
        Task {
            do {
                let s = try await client.screenAdmin(session: session, on: on)
                guard session == self.session else { return }
                if let c = s.challenge { adminAsk = AdminAsk(challenge: c) } else { setAdmin(s.admin ?? false) }
            } catch {
                show(error.localizedDescription)
            }
        }
    }

    /// Answers the PC's challenge. The password is used here only and isn't kept.
    func answerAdmin(_ password: String, _ ask: AdminAsk) {
        guard let client, let session, !password.isEmpty else { return }
        Task {
            let proof = await Task.detached { AdminProof.prove(password, ask.challenge) }.value
            guard let proof else { show("This PC's admin password can't be checked from this iPhone"); return }
            do {
                let s = try await client.screenAdmin(session: session, on: true, proof: proof)
                guard session == self.session else { return }
                if let c = s.challenge { adminAsk = AdminAsk(challenge: c, error: s.error) } else { setAdmin(s.admin ?? false) }
            } catch let e as APIError where e.status == 403 {
                // A challenge is good for one answer: the next try needs a new one.
                let again = try? await client.screenAdmin(session: session, on: true)
                if let c = again?.challenge, session == self.session {
                    adminAsk = AdminAsk(challenge: c, error: e.localizedDescription)
                } else {
                    show(e.localizedDescription)
                }
            } catch {
                show(error.localizedDescription)
            }
        }
    }

    private func setAdmin(_ on: Bool) {
        guard on != admin else { return }
        admin = on
        show(on ? "Admin mode is on. You can answer admin prompts on \(name)." : "Admin mode is off")
        if !remote { restartStream() } // the picture comes another way in admin mode
    }

    // MARK: notes

    func show(_ text: String) {
        note = text
        noteTask?.cancel()
        // Long enough to read: about 15 characters a second.
        let seconds = min(max(Double(text.count) / 15, 3), 8)
        noteTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(seconds * 1e9))
            guard !Task.isCancelled else { return }
            self?.note = nil
        }
        UIAccessibility.post(notification: .announcement, argument: text)
    }

    private func explain(_ error: Error, missing: String) -> String {
        if let e = error as? APIError, e.status == 404 { return missing }
        return error.localizedDescription
    }
}
