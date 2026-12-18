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

    var isEnabled: Bool { enabled ?? false }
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
struct InputEvent: Codable, Equatable {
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
}

struct ScreenInput: Codable {
    var monitor: Int
    var events: [InputEvent]
}

/// Builds input events and merges them before they are sent (the same rules as Android's `Screen`).
enum ScreenEvents {
    static let left = "left"
    static let right = "right"

    /// Sticky modifiers of the keyboard panel: label, key name.
    static let modifiers: [(String, String)] = [("Ctrl", "ctrl"), ("Alt", "alt"), ("Shift", "shift"), ("Win", "win")]

    /// Special keys (they take the sticky modifiers): label, `key` name.
    static let keys: [(String, String)] = [
        ("Esc", "esc"), ("Tab", "tab"), ("←", "left"), ("↑", "up"), ("↓", "down"), ("→", "right"),
        ("Home", "home"), ("End", "end"), ("PgUp", "pageup"), ("PgDn", "pagedown"), ("Del", "delete"),
        ("F2", "f2"), ("F5", "f5"), ("F12", "f12"),
    ]

    /// One-tap shortcuts: label, `key` name.
    static let shortcuts: [(String, String)] = [
        ("Copy", "ctrl+c"), ("Paste there", "ctrl+v"), ("Cut", "ctrl+x"), ("Undo", "ctrl+z"), ("Redo", "ctrl+y"),
        ("Save", "ctrl+s"), ("Find", "ctrl+f"), ("Select all", "ctrl+a"), ("Alt+Tab", "alt+tab"), ("Start", "win"),
        ("Desktop", "win+d"), ("Task Mgr", "ctrl+shift+esc"),
    ]

    private static let modOrder = ["ctrl", "alt", "shift", "win"]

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

    static let ackType = "ack"
    private static let control: Set<String> = ["ack", "idr", "rate", "target", "fit"]
    private static let lastWins: Set<String> = ["idr", "rate", "target", "fit"]

    /// Not input: allowed in view-only sessions too (PROTOCOL 20.6).
    static func isControl(_ e: InputEvent) -> Bool { control.contains(e.t) }

    /// Merges what can be merged without changing the outcome: moves keep the last, scrolls add up, texts join
    /// (< 1000 characters), repeated idr / rate / target / fit keep the last. Everything else keeps its order.
    static func coalesce(_ events: [InputEvent]) -> [InputEvent] {
        var out: [InputEvent] = []
        for e in events {
            guard let last = out.last else { out.append(e); continue }
            if e.t == "move" && last.t == "move" {
                out[out.count - 1] = e
            } else if e.t == "scroll" && last.t == "scroll" {
                out[out.count - 1] = scroll((last.dy ?? 0) + (e.dy ?? 0), dx: (last.dx ?? 0) + (e.dx ?? 0))
            } else if e.t == "text" && last.t == "text" && (last.s ?? "").count + (e.s ?? "").count < 1000 {
                out[out.count - 1] = text((last.s ?? "") + (e.s ?? ""))
            } else if e.t == last.t && lastWins.contains(e.t) {
                out[out.count - 1] = e
            } else {
                out.append(e)
            }
        }
        return out.filter { !($0.t == "scroll" && ($0.dx ?? 0) == 0 && ($0.dy ?? 0) == 0) }
    }
}

/// Input waiting to be posted: events in order, merged on take, and only the newest ack, which rides at the end of
/// every batch. Thread-safe (gestures push on the main thread, the stream reader pushes acks on its own).
final class InputQueue: @unchecked Sendable {
    private let lock = NSLock()
    private var queue: [InputEvent] = []
    private var ack: InputEvent?
    private let max: Int

    init(max: Int = 200) { self.max = max }

    /// True when something was queued.
    @discardableResult
    func push(_ events: [InputEvent]) -> Bool {
        lock.lock(); defer { lock.unlock() }
        for e in events {
            if e.t == ScreenEvents.ackType { ack = e } else { queue.append(e) }
        }
        return !events.isEmpty
    }

    /// The next batch; empty when nothing waits.
    func take() -> [InputEvent] {
        lock.lock(); defer { lock.unlock() }
        let n = Swift.min(max, queue.count)
        var out = ScreenEvents.coalesce(Array(queue.prefix(n)))
        queue.removeFirst(n)
        if let a = ack { out.append(a); ack = nil }
        return out
    }

    func clear() {
        lock.lock(); defer { lock.unlock() }
        queue.removeAll()
        ack = nil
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
    static func video(session: String, preset: VideoPreset, scale: Double, monitor: Int) -> String {
        "/api/screen/stream?session=\(q(session))&fmt=h264&fps=\(preset.fps)&kbps=\(preset.kbps)&auto=\(preset.auto ? 1 : 0)" +
            "&scale=\(scaleText(scale))&monitor=\(monitor)"
    }

    /// `GET /api/screen/stream` as MJPEG (PROTOCOL 15); the PC draws its pointer into the picture.
    static func mjpeg(session: String, quality: ScreenQuality, monitor: Int) -> String {
        "/api/screen/stream?monitor=\(monitor)&fps=\(quality.fps)&scale=\(scaleText(quality.scale))&q=\(quality.q)&session=\(q(session))"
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
        if transport is URLSessionTransport { c.transport = PromptTransport() }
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
