// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

// View and control a PC's screen (docs/PROTOCOL.md 15, 19.6, 20.5, 20.6): the wire models, input events and the
// requests. The H.264 / MJPEG stream parsers are in VideoStream.swift. Foundation only, like the rest of Core.

struct ScreenMonitor: Codable, Hashable {
    var index: Int
    var width: Int?
    var height: Int?
    var primary: Bool?
}

/// `GET /api/screen/info`. Every field but the monitors is optional, so older and newer PCs both decode.
struct ScreenInfo: Codable, Hashable {
    var enabled: Bool?
    var monitors: [ScreenMonitor]?
    /// Stream formats besides tiles / MJPEG (PROTOCOL 20.6): "h264". Absent on Macs.
    var video: [String]?
    /// Admin mode is on and set up there (PROTOCOL 48.4).
    var admin: Bool?
    /// One window can be shared (`GET /api/screen/windows`).
    var windows: Bool?
    /// Smooth scrolling: `wheel` units to one notch. Absent: whole notches (`scroll`) only.
    var wheel: Int?

    var isEnabled: Bool { enabled ?? false }
    /// `wheel` when it is a size that makes sense, else 0: whole notches.
    var fineWheel: Int { (1...1200).contains(wheel ?? 0) ? wheel ?? 0 : 0 }
    var h264: Bool { (video ?? []).contains("h264") }
    /// The primary monitor, else the first one, else 0.
    var startMonitor: Int { (monitors?.first { $0.primary == true } ?? monitors?.first)?.index ?? 0 }
}

/// `POST /api/screen/session` (PROTOCOL 19.6).
struct ScreenSessionRequest: Codable {
    var monitor: Int
    var control: Bool
}

struct ScreenSession: Codable {
    var session: String
    /// The session sees and controls the PC as administrator (PROTOCOL 48.4): it streams MJPEG, not H.264.
    var admin: Bool?
}

/// One input or control event of `POST /api/screen/input` (PROTOCOL 15, 20.6). Unused fields stay nil and are left
/// out of the JSON.
struct InputEvent: Codable, Hashable {
    var t: String
    var x: Double?
    var y: Double?
    var dx: Int?
    var dy: Int?
    var b: String?
    var n: Int?
    var s: String?
    var k: String?
    var ms: Int64?
    var fps: Int?
    var kbps: Int?
    var auto: Bool?
    var scale: Double?
    var monitor: Int?
    var window: String?
    var w: Int?
    var h: Int?
}

struct ScreenInput: Codable {
    var monitor: Int
    var events: [InputEvent]
}

/// One window the PC can share. icon: a 32 × 32 PNG as a data URL, or "".
struct ScreenWindow: Codable, Hashable, Identifiable {
    var id: String
    var title: String?
    var app: String?
    var icon: String?
    /// Its size in the PC's pixels.
    var w: Int?
    var h: Int?
    var min: Bool?

    /// What to call it: the app, else the window's title.
    var name: String { [app, title].compactMap { $0 }.first { !$0.isEmpty } ?? "Window" }
}

struct ScreenWindows: Codable {
    var windows: [ScreenWindow]?

    /// Hex ids only, at most 64 windows, short names, and icons that are PNG data URLs under 256 KB.
    var checked: [ScreenWindow] {
        (windows ?? []).filter { (1...16).contains($0.id.count) && $0.id.allSatisfy(\.isHexDigit) && $0.id.utf8.count == $0.id.count }.prefix(64).map {
            var w = $0
            w.title = w.title.map { String($0.prefix(300)) }
            w.app = w.app.map { String($0.prefix(100)) }
            if let i = w.icon, !i.hasPrefix("data:image/png;base64,") || i.utf8.count >= 262_144 { w.icon = nil }
            return w
        }
    }

    /// "Fit to iPhone": the shared window's size in PC pixels for a view of w × h points. 1.5 pixels to a point gives
    /// about 600 pixels in portrait and 1300 in landscape: wide enough for most windows, with text that can be read.
    static func fit(_ w: Double, _ h: Double) -> (w: Int, h: Int) {
        func even(_ v: Double, _ least: Int) -> Int { Swift.max(least, Int((v * 1.5 / 2).rounded()) * 2) }
        return (even(w, 320), even(h, 240))
    }
}

/// `POST /api/screen/admin/session` (PROTOCOL 48.4).
struct ScreenAdminRequest: Codable {
    var on: Bool
    var proof: String?
}

struct ScreenAdminState: Codable {
    var admin: Bool?
    var challenge: AdminChallenge?
    var error: String?
    var triesLeft: Int?
}

/// What the PC's screen helper asks: the proof for this nonce, made with the admin password (Screen/AdminProof.swift).
struct AdminChallenge: Codable, Equatable {
    var salt: String
    var iter: Int
    var nonce: String
}

/// Builds input events and merges them before they are sent (the same rules as Android's `Screen`).
enum ScreenEvents {
    static let left = "left"
    static let right = "right"

    static let middle = "middle"

    static let modOrder = ["ctrl", "alt", "shift", "win"]

    /// The key name of a typed character in a combo with modifiers (US layout), or nil.
    static func comboKey(_ c: Character) -> String? {
        if let a = c.asciiValue {
            switch a {
            case UInt8(ascii: "a")...UInt8(ascii: "z"), UInt8(ascii: "0")...UInt8(ascii: "9"): return String(c)
            case UInt8(ascii: "A")...UInt8(ascii: "Z"): return String(c).lowercased()
            default: break
            }
        }
        switch c {
        case " ": return "space"
        case "`": return "backquote"
        case "/": return "slash"
        case "\\": return "backslash"
        case "[": return "bracketleft"
        case "]": return "bracketright"
        case ";": return "semicolon"
        case "'": return "quote"
        case ",": return "comma"
        case ".": return "period"
        case "-": return "minus"
        case "=": return "equal"
        case "\n": return "enter"
        case "\t": return "tab"
        default: return nil
        }
    }

    /// key with mods in front ("ctrl+shift+p"); upper adds shift. Duplicates dropped, modifiers in a fixed order.
    static func combo(_ mods: [String], _ key: String, upper: Bool = false) -> String {
        let parts = key.split(separator: "+").map(String.init)
        let all = Set(mods + (upper ? ["shift"] : []) + parts)
        return (modOrder.filter { all.contains($0) } + parts.filter { !modOrder.contains($0) }).joined(separator: "+")
    }

    static func move(_ x: Double, _ y: Double) -> InputEvent { InputEvent(t: "move", x: min(max(x, 0), 1), y: min(max(y, 0), 1)) }
    static func click(_ b: String = left, n: Int = 1) -> InputEvent { InputEvent(t: "click", b: b, n: n) }
    static func down(_ b: String = left) -> InputEvent { InputEvent(t: "down", b: b) }
    static func up(_ b: String = left) -> InputEvent { InputEvent(t: "up", b: b) }
    static func scroll(_ dy: Int, dx: Int = 0) -> InputEvent { InputEvent(t: "scroll", dx: dx, dy: dy) }
    /// Smooth scrolling, in the PC's own units (`ScreenInfo.wheel` to a notch).
    static func wheel(_ dy: Int, dx: Int = 0) -> InputEvent { InputEvent(t: "wheel", dx: dx, dy: dy) }
    /// Moves the pointer from where it is (pixels; points on a Mac).
    static func rel(_ dx: Int, _ dy: Int) -> InputEvent { InputEvent(t: "rel", dx: dx, dy: dy) }
    static func text(_ s: String) -> InputEvent { InputEvent(t: "text", s: s) }
    static func key(_ k: String) -> InputEvent { InputEvent(t: "key", k: k) }
    static func keyDown(_ k: String) -> InputEvent { InputEvent(t: "keydown", k: k) }
    static func keyUp(_ k: String) -> InputEvent { InputEvent(t: "keyup", k: k) }
    /// Text put on the PC's clipboard, then Ctrl+V there (≤ 1 MB).
    static func paste(_ s: String) -> InputEvent { InputEvent(t: "paste", s: s) }
    /// The frame captured at captureMs arrived (sent on arrival, before decoding: the PC paces itself by it).
    static func ack(_ captureMs: UInt32) -> InputEvent { InputEvent(t: "ack", ms: Int64(captureMs)) }
    /// Ask for a key frame (the decoder lost track).
    static func idr() -> InputEvent { InputEvent(t: "idr") }
    static func rate(_ p: VideoPreset, scale: Double) -> InputEvent {
        InputEvent(t: "rate", fps: p.fps, kbps: p.kbps, auto: p.auto, scale: scale)
    }

    /// Share a window ("" = the whole monitor) without reconnecting.
    static func target(_ monitor: Int, window: String = "") -> InputEvent { InputEvent(t: "target", monitor: monitor, window: window) }
    /// Resize the shared window to w × h of the PC's pixels.
    static func fit(_ w: Int, _ h: Int) -> InputEvent { InputEvent(t: "fit", w: w, h: h) }

    static let ackType = "ack"
    /// Stream settings: the newest one counts, and sending it twice is harmless.
    static let settings = ["target", "fit", "rate", "idr"]
    private static let control = Set(settings + ["ack"])
    /// These add up when they follow each other; each stays within what the PC takes in one event.
    private static let adds: [String: Int] = ["scroll": 100, "wheel": 4000, "rel": 10_000]

    /// What lets go of a pressed button or key; nil when e presses nothing.
    static func release(of e: InputEvent) -> InputEvent? {
        switch e.t {
        case "down": return up(e.b ?? left)
        case "keydown": return e.k.map(keyUp)
        default: return nil
        }
    }

    static func isRelease(_ e: InputEvent) -> Bool { e.t == "up" || e.t == "keyup" }

    /// Text in pieces the PC takes (4096 bytes each).
    static func texts(_ s: String) -> [InputEvent] {
        var out: [InputEvent] = []
        var piece = ""
        var size = 0
        for c in s {
            let n = String(c).utf8.count
            if size + n > maxText { out.append(text(piece)); piece = ""; size = 0 }
            piece.append(c)
            size += n
        }
        if !piece.isEmpty { out.append(text(piece)) }
        return out
    }

    private static let maxText = 4000

    /// Not input: allowed in view-only sessions too (PROTOCOL 20.6).
    static func isControl(_ e: InputEvent) -> Bool { control.contains(e.t) }

    /// Merges what can be merged without changing the outcome: moves keep the last, scrolls and relative moves add up,
    /// texts join (< 1000 characters), repeated idr / rate / target / fit keep the last. Everything else keeps its
    /// order.
    static func coalesce(_ events: [InputEvent]) -> [InputEvent] {
        var out: [InputEvent] = []
        for e in events {
            guard let last = out.last, e.t == last.t else { out.append(e); continue }
            if e.t == "move" || settings.contains(e.t) {
                out[out.count - 1] = e
            } else if let limit = adds[e.t] {
                func sum(_ a: Int?, _ b: Int?) -> Int { min(max((a ?? 0) + (b ?? 0), -limit), limit) }
                out[out.count - 1].dx = sum(last.dx, e.dx)
                out[out.count - 1].dy = sum(last.dy, e.dy)
            } else if e.t == "text", let a = last.s, let b = e.s, a.count + b.count < 1000, a.utf8.count + b.utf8.count <= maxText {
                out[out.count - 1] = text(a + b)
            } else {
                out.append(e)
            }
        }
        return out.filter { !(adds[$0.t] != nil && ($0.dx ?? 0) == 0 && ($0.dy ?? 0) == 0) }
    }
}

/// MJPEG quality (PROTOCOL 15: the agent clamps fps 1–20, scale 0.2–1, q 30–90). For PCs without H.264 (Macs,
/// admin sessions).
struct ScreenQuality: Equatable {
    var id: String
    var label: String
    var fps: Int
    var scale: Double
    var q: Int

    static let all = [
        ScreenQuality(id: "low", label: "Fast", fps: 6, scale: 0.4, q: 45),
        ScreenQuality(id: "medium", label: "Balanced", fps: 10, scale: 0.6, q: 65),
        ScreenQuality(id: "high", label: "Sharp", fps: 15, scale: 1, q: 85),
    ]

    static func named(_ id: String?) -> ScreenQuality { all.first { $0.id == id } ?? all[1] }

    /// Remote control without the picture (PROTOCOL 15 "Touchpad"): the PC takes input only while a stream is open,
    /// so the smallest one it allows keeps the session alive and the iPhone throws its frames away.
    static let keepAlive = ScreenQuality(id: "remote", label: "Remote", fps: 1, scale: 0.2, q: 30)
}

/// H.264 quality (PROTOCOL 20.6 fps / kbps / auto / scale). scale 0 = chosen from the phone's screen (autoScale).
struct VideoPreset: Equatable {
    var id: String
    var label: String
    var fps: Int
    var kbps: Int
    var auto: Bool
    var scale: Double

    static let all = [
        VideoPreset(id: "auto", label: "Auto", fps: 60, kbps: 4000, auto: true, scale: 0),
        VideoPreset(id: "saver", label: "Data saver", fps: 15, kbps: 1000, auto: false, scale: 0.5),
        VideoPreset(id: "sharp", label: "Sharp", fps: 30, kbps: 8000, auto: false, scale: 1),
    ]

    static func named(_ id: String?) -> VideoPreset { all.first { $0.id == id } ?? all[0] }

    func scaleFor(phoneLongPx: Int, sourceLongPx: Int) -> Double {
        scale > 0 ? scale : Self.autoScale(phoneLongPx: phoneLongPx, sourceLongPx: sourceLongPx)
    }

    /// The phone's long side in stream pixels (at least 1280), never more than the source; 0.25–1 in steps of 0.01,
    /// and 1 from 0.9 up (resampling blurs text for a few % of data).
    static func autoScale(phoneLongPx: Int, sourceLongPx: Int) -> Double {
        guard sourceLongPx > 0 else { return 1 }
        let s = Double(Swift.max(1280, phoneLongPx)) / Double(sourceLongPx)
        if s >= 0.9 { return 1 }
        return Swift.min(Swift.max((s * 100).rounded() / 100, 0.25), 1)
    }
}

enum ScreenPaths {
    /// A query value: unreserved characters only.
    static func q(_ s: String) -> String {
        var allowed = CharacterSet.alphanumerics.intersection(CharacterSet(charactersIn: Unicode.Scalar(0)..<Unicode.Scalar(128)))
        allowed.insert(charactersIn: "-._~")
        return s.addingPercentEncoding(withAllowedCharacters: allowed) ?? ""
    }

    /// `GET /api/screen/stream?…&fmt=h264` (PROTOCOL 20.6). The picture never holds the pointer: the viewer draws it
    /// from the cursor records.
    /// window: share that window instead of the monitor, resized to fit (PC pixels) when given.
    /// Every stream asks to take over (`takeover=1`): after a network change the PC may still be sending the old one.
    static func video(session: String, preset: VideoPreset, scale: Double, monitor: Int, window: String = "",
                      fit: (w: Int, h: Int)? = nil) -> String {
        var p = "/api/screen/stream?session=\(q(session))&fmt=h264&fps=\(preset.fps)&kbps=\(preset.kbps)&auto=\(preset.auto ? 1 : 0)" +
            "&scale=\(scaleText(scale))&monitor=\(monitor)"
        if !window.isEmpty {
            p += "&window=\(q(window))"
            if let fit { p += "&fitw=\(fit.w)&fith=\(fit.h)" }
        }
        return p + takeover
    }

    private static let takeover = "&takeover=1"

    /// `GET /api/screen/stream` as MJPEG (PROTOCOL 15); the PC draws its pointer into the picture.
    static func mjpeg(session: String, quality: ScreenQuality, monitor: Int) -> String {
        "/api/screen/stream?monitor=\(monitor)&fps=\(quality.fps)&scale=\(scaleText(quality.scale))&q=\(quality.q)&session=\(q(session))\(takeover)"
    }

    static func input(session: String) -> String { "/api/screen/input?session=\(q(session))" }

    /// "0.63", "1" — never "1.0000001".
    static func scaleText(_ s: Double) -> String {
        let r = (s * 100).rounded() / 100
        return r == r.rounded() ? String(Int(r)) : String(format: "%.2f", r).replacingOccurrences(of: ",", with: ".")
    }

    /// `X-Orbit-From`: percent-encoded UTF-8 (the agent decodes it).
    static func headerSafe(_ s: String) -> String { q(s.trimmingCharacters(in: .whitespacesAndNewlines)) }
}

/// A URLSession transport that waits up to 50 s for an answer: the PC may ask its user first (a 30 s consent
/// prompt) before it answers `POST /api/screen/session` or `POST /api/phone/link`.
struct PromptTransport: HTTPTransport {
    static let session: URLSession = {
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = 50
        c.timeoutIntervalForResource = 60
        #if canImport(Darwin)
        c.waitsForConnectivity = false
        #endif
        c.httpShouldSetCookies = false
        c.urlCache = nil
        return URLSession(configuration: c, delegate: NoRedirects(), delegateQueue: nil)
    }()

    func send(_ req: URLRequest) async throws -> (Int, Data) {
        let (data, resp) = try await Self.session.data(for: req)
        return ((resp as? HTTPURLResponse)?.statusCode ?? 0, data)
    }
}

extension AgentClient {
    /// This client, waiting long enough for a prompt on the PC (tests keep their own transport).
    var forPrompt: AgentClient {
        var c = self
        c.transport = transport.forPrompt
        return c
    }

    func screenInfo() async throws -> ScreenInfo {
        try await send("GET", "/api/screen/info")
    }

    /// Asks for a control session on monitor; the PC may ask its user first. 403 = refused there.
    func screenSession(monitor: Int, control: Bool = true) async throws -> ScreenSession {
        try await forPrompt.send("POST", "/api/screen/session", body: ScreenSessionRequest(monitor: monitor, control: control))
    }

    /// One batch of input (and the newest frame ack). Not retried: a repeated click is not harmless.
    func screenInput(_ input: ScreenInput, session: String) async throws {
        let _: ActionResponse = try await send("POST", ScreenPaths.input(session: session), body: input, retry: false)
    }

    /// Lets go of the stream but keeps the session for a minute (PROTOCOL 20.6), so coming back to Orbit doesn't ask
    /// the PC's user again. A PC older than 4.1.7 answers 404 and ends the session with the stream.
    func releaseScreen(session: String) async throws {
        let _: ActionResponse = try await send("POST", "/api/screen/release?session=\(ScreenPaths.q(session))", retry: false)
    }

    /// The windows the PC can share (PROTOCOL 20.6), checked: they come from another machine.
    func screenWindows(session: String) async throws -> [ScreenWindow] {
        let r: ScreenWindows = try await send("GET", "/api/screen/windows?session=\(ScreenPaths.q(session))")
        return r.checked
    }

    /// Admin mode on or off for this session (PROTOCOL 48.4). Without a proof the PC answers 401 with a challenge for
    /// the admin password, which isn't an error here.
    func screenAdmin(session: String, on: Bool, proof: String? = nil) async throws -> ScreenAdminState {
        try checkRoute()
        let body = try JSONEncoder().encode(ScreenAdminRequest(on: on, proof: proof))
        let req = try request("POST", "/api/screen/admin/session?session=\(ScreenPaths.q(session))", body: body)
        let pc = name ?? host
        let status: Int, data: Data
        do {
            (status, data) = try await forPrompt.transport.send(req) // the PC may start its screen helper first
        } catch {
            let kind = Self.classify(error)
            throw APIError(message: pin == nil ? Self.networkText(error, kind: kind, pc: pc) : Self.lanText(error, kind: kind, pc: pc), kind: kind)
        }
        let state = try? JSONDecoder().decode(ScreenAdminState.self, from: data)
        if (200..<300).contains(status), let state { return state }
        if status == 401, let state, state.challenge != nil { return state }
        var text = Self.explain(status, state?.error, pc: pc)
        if status == 403, let n = state?.triesLeft { text += n == 1 ? " 1 try left." : " \(n) tries left." }
        throw APIError(message: text, kind: .http(status))
    }

    /// The GET request of a stream (video or MJPEG), checked like every other request (`checkRoute`: Tailscale up for a
    /// tailnet address, or the PC's pinned key on the home network; the reader then checks that key, `pin`).
    /// from = this iPhone's name, shown on the PC.
    func streamRequest(_ path: String, from: String, accept: String) throws -> URLRequest {
        try checkRoute()
        var req = try request("GET", path, body: nil)
        req.setValue(accept, forHTTPHeaderField: "Accept")
        req.setValue(ScreenPaths.headerSafe(from), forHTTPHeaderField: "X-Orbit-From")
        return req
    }
}
