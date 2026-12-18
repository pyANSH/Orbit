// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// What Home shows, as plain functions so the choices are tested (the same rules as the Android app's Home): the
/// greeting, the status line, the main PC and its buttons, what needs you, "At a glance", the devices section's
/// styles and where the ring puts the devices (the arrangement itself is HomeLayout). Every input is data Home
/// already has. Foundation only (Orbit/Core).
enum HomeGlance {
    enum Tone: Equatable { case good, warn, quiet }

    struct Status: Equatable {
        var text: String
        var tone: Tone
    }

    /// Battery at or under this, not charging: red; at or under `warnBattery`: orange (as the battery badge).
    static let lowBattery = 15
    static let warnBattery = 30

    /// Morning until noon, afternoon until six, evening after (a 2 a.m. "Good night" reads like a goodbye).
    static func greeting(hour: Int) -> String {
        switch hour {
        case 5...11: return "Good morning"
        case 12...17: return "Good afternoon"
        default: return "Good evening"
        }
    }

    /// The devices that count for the status line: no accessories (earbuds in their case are not "offline" news),
    /// nothing hidden. This iPhone is never in the list (Store drops it).
    static func main(_ visible: [Device]) -> [Device] {
        visible.filter { !($0.hidden ?? false) && !$0.isAccessory }
    }

    /// The one line under the greeting.
    static func status(_ visible: [Device], noPCs: Bool, loading: Bool) -> Status {
        if noPCs { return Status(text: "Pair a PC to get started", tone: .quiet) }
        let others = main(visible)
        if others.isEmpty {
            return Status(text: loading ? "Checking your devices…" : "No other devices yet", tone: .quiet)
        }
        let offline = others.filter { !$0.isOnline }
        if offline.isEmpty {
            return others.count == 1 ? Status(text: "\(others[0].name) is connected", tone: .good)
                : Status(text: "All \(others.count) devices connected", tone: .good)
        }
        if offline.count == others.count && others.count > 1 { return Status(text: "None of your devices answer", tone: .warn) }
        switch offline.count {
        case 1: return Status(text: "\(offline[0].name) is offline", tone: .warn)
        case 2: return Status(text: "\(offline[0].name) and \(offline[1].name) are offline", tone: .warn)
        default: return Status(text: "\(offline.count) devices are offline", tone: .warn)
        }
    }

    // MARK: the device cards and rings

    /// Most devices the cards or the rings draw; past it the rest share one "+N" that shows them all.
    static let topMax = 10

    /// Everything visible, accessories after the rest, the list's order kept within each group.
    static func topDevices(_ visible: [Device]) -> [Device] {
        let shown = visible.filter { !($0.hidden ?? false) }
        return shown.filter { !$0.isAccessory } + shown.filter { $0.isAccessory }
    }

    /// `shown` devices, then one "+more" bubble when there are more than `max` (`slots` counts it).
    struct Overflow: Equatable {
        var shown: Int
        var more: Int
        var slots: Int { shown + (more > 0 ? 1 : 0) }
    }

    static func overflow(_ n: Int, max: Int = topMax) -> Overflow {
        n <= max ? Overflow(shown: n, more: 0) : Overflow(shown: max - 1, more: n - (max - 1))
    }

    /// The ring's middle line: "2 of 3 online" (no accessories), or the status text when there is nothing to count.
    static func centre(_ visible: [Device], noPCs: Bool, loading: Bool) -> String {
        let m = main(visible)
        if m.isEmpty { return status(visible, noPCs: noPCs, loading: loading).text }
        return "\(m.filter(\.isOnline).count) of \(m.count) online"
    }

    /// An accessory counts as here only while it is connected.
    static func here(_ d: Device) -> Bool { d.isAccessory ? d.isOnline && d.connected != false : d.isOnline }

    /// Charging counts only while the device is here: a stale "charging" from an offline device would be a lie.
    static func charging(_ d: Device) -> Bool { (d.battery?.charging ?? false) && here(d) }

    /// The battery level 0…100, or nil when the device reports none.
    static func level(_ d: Device) -> Int? { d.battery?.level.map { min(max($0, 0), 100) } }

    enum RingTone: Equatable { case live, warn, bad, offline }

    /// How a device's ring looks: `fraction` filled (a full thin ring without a battery), and its colour.
    struct Ring: Equatable {
        var fraction: Double
        var thin: Bool
        var tone: RingTone
    }

    static func ring(_ d: Device) -> Ring {
        let online = here(d)
        guard let lvl = level(d) else { return Ring(fraction: 1, thin: true, tone: online ? .live : .offline) }
        let tone: RingTone
        if !online { tone = .offline } else if charging(d) { tone = .live } else if lvl <= lowBattery { tone = .bad }
        else if lvl <= warnBattery { tone = .warn } else { tone = .live }
        return Ring(fraction: max(Double(lvl) / 100, 0.02), thin: false, tone: tone)
    }

    /// The short line under a device's name on a device card: a power action about to run, else offline, else
    /// charging with its level, else the battery, else "Online".
    static func line(_ d: Device) -> String {
        if d.isOnline, let p = d.pending, !p.action.isEmpty { return pendingVerb(p.action) }
        if !here(d) { return d.isAccessory ? "Not connected" : "Offline" }
        guard let lvl = level(d) else { return "Online" }
        return charging(d) ? "Charging · \(lvl)%" : "\(lvl)%"
    }

    /// VoiceOver line of a device card or ring bubble: name, online, battery, charging.
    static func describe(_ d: Device) -> String {
        var parts = [d.name, here(d) ? "online" : (d.isAccessory ? "not connected" : "offline")]
        if let lvl = level(d) { parts.append("\(lvl) percent") }
        if charging(d) { parts.append("charging") }
        return parts.joined(separator: ", ")
    }

    static func pendingVerb(_ action: String) -> String {
        switch action {
        case "shutdown": return "Shutting down"
        case "restart": return "Restarting"
        case "sleep": return "Sleeping"
        case "hibernate": return "Hibernating"
        case "logoff": return "Signing out"
        default: return Actions.label(action)
        }
    }

    // MARK: the main PC, what needs you, "At a glance"

    /// The PC the main PC section is about: the first online one (the list order is the user's), else the first PC.
    static func hero(_ visible: [Device]) -> Device? {
        let pcs = visible.filter { $0.isAgent && !($0.hidden ?? false) && !$0.isAccessory }
        return pcs.first { $0.isOnline } ?? pcs.first
    }

    /// The main PC's big buttons, at most 4, from the actions this iPhone may run on it (`available`): online, what
    /// people use most on a PC (lock, sleep, screen off, ring); offline, Wake when it can.
    static func heroActions(_ available: [String], online: Bool) -> [String] {
        if !online { return available.contains("wake") ? ["wake"] : [] }
        return Array(["lock", "sleep", "screen_off", "ring"].filter { available.contains($0) }.prefix(4))
    }

    /// Every visible device but the main PC (it has its own section), in the user's order.
    static func others(_ visible: [Device], heroId: String?) -> [Device] {
        visible.filter { !($0.hidden ?? false) && $0.id != heroId }
    }

    /// One item under "Needs you", most pressing kind first. `key` is stable for the list.
    enum Attention: Equatable {
        /// Agents on the PCs asked `count` questions.
        case questions(count: Int)
        /// A delayed shutdown / restart / sleep runs on this device soon.
        case pending(Device)
        case lowBattery(Device, level: Int)

        var key: String {
            switch self {
            case .questions: return "questions"
            case .pending(let d): return "pending:" + d.id
            case .lowBattery(let d, _): return "battery:" + d.id
            }
        }
    }

    /// What needs the user: open agent questions, a power action about to run, a low battery. Empty = no section.
    static func attention(_ visible: [Device], questions: Int) -> [Attention] {
        let shown = visible.filter { !($0.hidden ?? false) }
        var out: [Attention] = []
        if questions > 0 { out.append(.questions(count: questions)) }
        for d in shown where d.isOnline && !(d.pending?.action ?? "").isEmpty { out.append(.pending(d)) }
        for d in shown { if let l = low(d) { out.append(.lowBattery(d, level: l)) } }
        return out
    }

    /// `d`'s battery level when it is low enough to mention (here, not charging, 1…`lowBattery`), else nil.
    static func low(_ d: Device) -> Int? {
        guard here(d), !charging(d), let l = level(d), l >= 1, l <= lowBattery else { return nil }
        return l
    }

    /// The line under the status when something needs the user; nil = nothing does.
    static func needsYou(_ count: Int) -> String? {
        switch count {
        case 0: return nil
        case 1: return "1 thing needs you"
        default: return "\(count) things need you"
        }
    }

    /// The four numbers of "At a glance": `online` of `count` devices (the status line's rule: no accessories), the
    /// `lowest` battery among the devices that are here and not charging (accessories too) at `lowestLevel`, the
    /// `needs` count and the `unread` agent messages.
    struct Glance: Equatable {
        var online: Int
        var count: Int
        var lowest: Device?
        var lowestLevel: Int?
        var needs: Int
        var unread: Int
    }

    static func glance(_ visible: [Device], needs: Int, unread: Int) -> Glance {
        let m = main(visible)
        let low = lowestBattery(topDevices(visible))
        return Glance(online: m.filter(\.isOnline).count, count: m.count, lowest: low, lowestLevel: low.flatMap(level),
                      needs: needs, unread: unread)
    }

    /// The device with the least battery that is here and not charging; nil when none reports one.
    static func lowestBattery(_ devices: [Device]) -> Device? {
        devices.filter { level($0) != nil && here($0) && !charging($0) }.min { (level($0) ?? 0) < (level($1) ?? 0) }
    }

    /// "Batteries": every device that reports one, lowest first (offline ones after, they may be stale).
    static func byBattery(_ devices: [Device]) -> [Device] {
        let with = devices.filter { level($0) != nil }
        let up = with.filter(here).sorted { (level($0) ?? 0) < (level($1) ?? 0) }
        let down = with.filter { !here($0) }.sorted { (level($0) ?? 0) < (level($1) ?? 0) }
        return up + down
    }

    /// "One line": "6 devices · 2 offline · Buds at 12%" (the battery only when it is low enough to warn about).
    static func devicesLine(_ devices: [Device]) -> String {
        let n = devices.count
        if n == 0 { return "No devices yet" }
        var parts = [n == 1 ? "1 device" : "\(n) devices"]
        let offline = devices.filter { !here($0) }.count
        if offline > 0 { parts.append("\(offline) offline") }
        if let low = lowestBattery(devices), let l = level(low), l <= warnBattery { parts.append("\(low.name) at \(l)%") }
        return parts.joined(separator: " · ")
    }

    /// What a device's ring badge counts: a power action about to run, a low battery (the same rules as
    /// "Needs you", so the two never disagree).
    static func badge(_ d: Device) -> Int {
        (d.isOnline && !(d.pending?.action ?? "").isEmpty ? 1 : 0) + (low(d) != nil ? 1 : 0)
    }

    // MARK: ring geometry (points)

    static let bubbleMin = 52.0
    static let bubbleMax = 76.0
    static let centreMin = 96.0
    static let centreMax = 152.0
    /// Narrower than this the ring falls back to the Simple layout.
    static let ringMinWidth = 320.0
    /// Height of the name under a bubble at the default text size.
    static let label = 18.0

    /// Unit offsets (x right, y down) of `slots` points evenly on a circle: the first at 12 o'clock, then clockwise.
    static func ringPoints(_ slots: Int) -> [(x: Double, y: Double)] {
        (0..<max(slots, 0)).map { i in
            let a = -Double.pi / 2 + 2 * Double.pi * Double(i) / Double(slots)
            return (cos(a), sin(a))
        }
    }

    /// `bubble` diameter, `radius` of the circle the bubble centres sit on, `centre` circle diameter. `fits`:
    /// neighbours don't touch even at the smallest bubble and the centre has room for its text.
    struct Geometry: Equatable {
        var bubble: Double
        var radius: Double
        var centre: Double
        var fits: Bool
    }

    /// Lays `slots` bubbles (each over a `label`-high name) on a circle in a `size` square. Bubbles shrink as slots
    /// grow so neighbours keep a gap: the chord between two centres must hold one bubble plus its label.
    static func geometry(size: Double, slots: Int, label: Double = label) -> Geometry {
        func chord(_ r: Double) -> Double { slots <= 1 ? .greatestFiniteMagnitude : 2 * r * sin(Double.pi / Double(slots)) }
        var bubble = bubbleMax
        var room = Double.greatestFiniteMagnitude
        // Bubble size and radius depend on each other; a few rounds settle it.
        for _ in 0..<4 {
            room = chord((size - bubble - label) / 2) - label - 4
            bubble = min(max(room, bubbleMin), bubbleMax)
        }
        let radius = (size - bubble - label) / 2
        let centre = min(2 * radius - bubble - label - 12, centreMax)
        return Geometry(bubble: bubble, radius: radius, centre: centre, fits: room >= bubbleMin && centre >= centreMin)
    }

    /// Whether the ring fits `width` × `height` points; false (or large accessibility text) = draw the Simple layout.
    static func ringFits(width: Double, height: Double, slots: Int, largeText: Bool) -> Bool {
        !largeText && width >= ringMinWidth && geometry(size: min(width - 32, height), slots: slots).fits
    }

    /// How many of `n` devices the ring draws in a `size` square: up to `topMax`, fewer when the bubbles wouldn't
    /// fit (the rest share the "+more" bubble), at least 3 slots.
    static func ringOverflow(_ n: Int, size: Double) -> Overflow {
        var m = topMax
        while m > 3 && !geometry(size: size, slots: overflow(n, max: m).slots).fits { m -= 1 }
        return overflow(n, max: m)
    }
}
