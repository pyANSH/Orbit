// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// Home (docs/PROTOCOL.md 54) on the iPhone: a PC's smart devices, cameras and scenes, all through that PC's API
// (GET /api/home/state and the control routes paired devices may use, permission `home`). The iPhone never talks to a
// device or camera itself and never sees a camera's address or password: the PC leaves them out of /state.

/// GET /api/home/state, trimmed for phones by the PC.
struct HomeState: Codable, Equatable {
    var on: Bool?
    var running: Bool?
    var pc: String?
    var error: String?
    var devices: [HomeDevice]?
    var cameras: [HomeCamera]?
    var scenes: [HomeScene]?
}

extension HomeState {
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        on = try c.decodeIfPresent(Bool.self, forKey: .on)
        running = try c.decodeIfPresent(Bool.self, forKey: .running)
        pc = try c.decodeIfPresent(String.self, forKey: .pc)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        devices = try c.list(HomeDevice.self, .devices)
        cameras = try c.list(HomeCamera.self, .cameras)
        scenes = try c.list(HomeScene.self, .scenes)
    }
}

struct HomeDevice: Codable, Hashable, Identifiable {
    var id: String
    var name: String?
    var kind: String?
    var hidden: Bool?
    var armed: Bool?
    var state: HomeDeviceState?
    /// nil Tuya, "hue" a Hue bridge, "ha" Home Assistant.
    var source: String?
    var readOnly: Bool?
    /// Turning it off asks the user first (PROTOCOL 54.13); set on the PC.
    var protected: Bool?

    var title: String { (name?.isEmpty == false ? name : nil) ?? id }
}

struct HomeInverter: Codable, Hashable {
    var mode: String?
    var battery: Int?
    var loadW: Double?
    var loadPct: Int?
    var charging: Bool?
}

/// A device's last known state. `temp` 0 warm … 100 cool; `position` 0 closed … 100 open.
struct HomeDeviceState: Codable, Hashable {
    var online: Bool?
    var on: Bool?
    var brightness: Int?
    var temp: Int?
    var mode: String?
    var power: Double?
    var sensor: String?
    var battery: Int?
    var error: String?
    var position: Int?
    var locked: Bool?
    var target: Double?
    var current: Double?
    var text: String?
    var inverter: HomeInverter?
}

/// POST /api/home/devices/{id}/control: only the fields set are sent.
struct HomeCommand: Codable, Equatable {
    var on: Bool?
    var toggle: Bool?
    var brightness: Int?
    var temp: Int?
    var position: Int?
    var locked: Bool?
    var target: Double?
    /// The user agreed to turn off a protected device (PROTOCOL 54.13); without it the PC answers 409.
    var confirm: Bool?
}

struct HomeMotion: Codable, Hashable {
    var watching: Bool?
    var motion: Bool?
    var error: String?
}

struct HomeCamera: Codable, Hashable, Identifiable {
    var id: String
    var name: String?
    var armed: Bool?
    var ptz: Bool?
    var snapshot: Bool?
    var motion: HomeMotion?

    var title: String { (name?.isEmpty == false ? name : nil) ?? "Camera" }
}

struct HomeScene: Codable, Hashable, Identifiable {
    var id: String
    var name: String?
}

struct HomeSceneResult: Codable {
    var ok: Bool?
    var done: Int?
    var total: Int?
    var message: String?
}

struct HomeArm: Codable {
    var on: Bool
}

enum SmartHome {
    static let feature = "home"
    static let light = "light", plug = "plug", sw = "switch", fan = "fan", ac = "ac", cover = "cover", lock = "lock"
    static let scene = "scene", inverter = "inverter", sensor = "sensor", reading = "reading", other = "other"

    /// The order kinds are listed in, with their headings (the same as Android's).
    static let kinds: [(String, String)] = [
        (inverter, "Inverters"), (light, "Lights"), (plug, "Plugs"), (sw, "Switches"), (fan, "Fans"), (ac, "Air conditioners"),
        (cover, "Blinds and covers"), (lock, "Locks"), (scene, "Hue and Home Assistant scenes"), (sensor, "Sensors"),
        (reading, "Readings"), (other, "Other"),
    ]

    /// How often the open Home page asks again.
    static let pollSeconds: UInt64 = 5

    /// The PC offers Home: it said which features are on, and Home is one of them.
    static func offered(_ f: PCFeatures?) -> Bool { f?.on?.contains(feature) == true }

    /// Devices grouped by kind in `kinds` order (an unknown kind under Other), each group by name; hidden ones left out.
    static func groups(_ devices: [HomeDevice]) -> [(String, [HomeDevice])] {
        let known = Set(kinds.map(\.0))
        let by = Dictionary(grouping: devices.filter { $0.hidden != true }) { d in known.contains(d.kind ?? "") ? d.kind! : other }
        return kinds.compactMap { k, label in
            by[k].map { (label, $0.sorted { $0.title.lowercased() < $1.title.lowercased() }) }
        }
    }

    /// `c` would turn off the protected `d` without the user's say (PROTOCOL 54.13): ask first, then send it with confirm.
    static func needsConfirm(_ d: HomeDevice, _ c: HomeCommand) -> Bool {
        d.protected == true && d.readOnly != true && c.confirm != true && (c.on == false || (c.toggle == true && d.state?.on == true))
    }

    /// Whether a device has an on/off switch: not sensors, readings, inverters, locks, scenes or read-only devices.
    static func switchable(_ d: HomeDevice) -> Bool {
        d.readOnly != true && ![sensor, reading, inverter, lock, scene].contains(d.kind ?? other)
    }

    private static func n1(_ v: Double) -> String {
        let s = String(format: "%.1f", v)
        return s.hasSuffix(".0") ? String(s.dropLast(2)) : s
    }

    static func words(_ s: String) -> String {
        let t = s.replacingOccurrences(of: "_", with: " ")
        return t.prefix(1).uppercased() + t.dropFirst()
    }

    static func sensorLabel(_ s: String) -> String {
        switch s {
        case "motion": return "Motion"
        case "still": return "No motion"
        case "open": return "Open"
        case "closed": return "Closed"
        case "alarm": return "Alarm"
        case "normal": return "Normal"
        default: return words(s)
        }
    }

    static func modeLabel(_ m: String) -> String {
        switch m {
        case "battery": return "On battery"
        case "bypass": return "Bypass"
        case "mains": return "Mains"
        default: return words(m)
        }
    }

    /// One line under a device's name: its state, or why it can't be reached.
    static func line(_ d: HomeDevice, includeBrightness: Bool = true) -> String {
        guard let s = d.state else { return "No state yet" }
        if let e = s.error, !e.trimmingCharacters(in: .whitespaces).isEmpty { return e }
        if s.online != true { return "Offline" }
        var parts: [String] = []
        let kind = d.kind ?? other
        switch kind {
        case sensor:
            if let x = s.sensor { parts.append(sensorLabel(x)) } else if let t = s.text { parts.append(t) }
            if d.armed == true { parts.append("armed") }
        case inverter:
            if let m = s.inverter?.mode { parts.append(modeLabel(m)) }
            if let b = s.inverter?.battery { parts.append("battery \(b)%") }
            if let w = s.inverter?.loadW { parts.append("\(n1(w)) W") } else if let p = s.inverter?.loadPct { parts.append("load \(p)%") }
            if s.inverter?.charging == true { parts.append("charging") }
        case cover:
            if let p = s.position { parts.append(p <= 0 ? "Closed" : p >= 100 ? "Open" : "\(p)% open") } else if let t = s.text { parts.append(t) }
        case lock:
            if let l = s.locked { parts.append(l ? "Locked" : "Unlocked") } else if let t = s.text { parts.append(t) }
        case scene:
            parts.append(s.text ?? "Tap to run")
        case reading, other:
            if let t = s.text { parts.append(t) } else if let on = s.on { parts.append(on ? "On" : "Off") }
        default:
            if kind == ac && (s.target != nil || s.current != nil) {
                parts.append(s.on == false ? "Off" : s.mode.map(words) ?? "On")
                if s.on != false, let t = s.target { parts.append("set \(n1(t))°") }
                if let c = s.current { parts.append("now \(n1(c))°") }
            } else {
                if let on = s.on { parts.append(on ? "On" : "Off") }
                if includeBrightness, s.on == true, let b = s.brightness, kind == light { parts.append("\(b)%") }
                if let p = s.power { parts.append("\(n1(p)) W") }
            }
        }
        if kind != inverter, let b = s.battery { parts.append("battery \(b)%") }
        switch d.source {
        case "hue": parts.append("Hue")
        case "ha": parts.append("Home Assistant")
        default: break
        }
        return parts.isEmpty ? "Online" : parts.joined(separator: " · ")
    }

    /// A camera's motion line.
    static func motionLine(_ c: HomeCamera) -> String {
        if let e = c.motion?.error, !e.isEmpty { return e }
        if c.motion?.motion == true { return "Motion now" }
        if c.armed != true { return "Not armed" }
        return c.motion?.watching == true ? "Watching for motion" : "Not watching"
    }

    /// A thermostat's next target half a degree up or down.
    static func nudge(_ target: Double, up: Bool) -> Double { ((target + (up ? 0.5 : -0.5)) * 2).rounded() / 2 }

    static let state = "/api/home/state"
    static func controlPath(_ id: String) -> String { "/api/home/devices/\(AgentClient.segment(id))/control" }
    static func scenePath(_ id: String) -> String { "/api/home/scenes/\(AgentClient.segment(id))/run" }
    static func armPath(_ id: String) -> String { "/api/home/cameras/\(AgentClient.segment(id))/arm" }
    static func snapshotPath(_ id: String) -> String { "/api/home/cameras/\(AgentClient.segment(id))/snapshot" }

    /// What the iPhone says when the PC refused.
    static func explain(_ e: Error, pc: String) -> String {
        guard let a = e as? APIError else { return e.localizedDescription }
        switch a.status {
        case 409: return "Home isn’t running on \(pc)."
        case 403: return "\(pc) didn’t allow Home for this iPhone. Allow it in Orbithread on \(pc)."
        case 404: return "Update Orbithread on \(pc) to use Home from this iPhone."
        default: return a.localizedDescription
        }
    }
}

extension AgentClient {
    func homeState() async throws -> HomeState {
        try await send("GET", SmartHome.state)
    }

    func homeControl(_ id: String, _ c: HomeCommand) async throws -> HomeDeviceState {
        try await send("POST", SmartHome.controlPath(id), body: c, retry: false)
    }

    func homeScene(_ id: String) async throws -> HomeSceneResult {
        try await send("POST", SmartHome.scenePath(id), body: [String: String](), retry: false)
    }

    func homeArm(_ id: String, on: Bool) async throws {
        let _: ActionResponse = try await send("POST", SmartHome.armPath(id), body: HomeArm(on: on), retry: false)
    }

    /// A camera's still picture (JPEG).
    func homeSnapshot(_ id: String) async throws -> Data {
        try await raw("GET", SmartHome.snapshotPath(id), retry: true)
    }
}

extension SmartHome {
    static func presence(home: Bool, phoneID: String, now: Date) -> Msg {
        InboxState.outgoing(type: "home_state", to: "*", body: MsgBody(home: home, since: IDs.iso(now)), from: phoneID, now: now)
    }
}

enum HomeLevel: String, CaseIterable {
    case brightness = "Brightness", temperature = "Colour temperature", position = "Position"

    var minimum: Int { self == .brightness ? 1 : 0 }

    func value(_ device: HomeDevice) -> Int? {
        guard device.readOnly != true, let state = device.state else { return nil }
        if self == .position { return device.kind == SmartHome.cover ? state.position : nil }
        guard device.kind == SmartHome.light, state.on == true else { return nil }
        return self == .brightness ? state.brightness : state.temp
    }

    func command(_ value: Int) -> HomeCommand {
        let level = min(100, max(minimum, value))
        switch self {
        case .brightness: return HomeCommand(brightness: level)
        case .temperature: return HomeCommand(temp: level)
        case .position: return HomeCommand(position: level)
        }
    }
}
