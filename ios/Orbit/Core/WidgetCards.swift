// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// One thing worth knowing about your devices: a card of the Ticker widget and the Clock widget's line.
struct WidgetCard: Equatable {
    enum Tone { case plain, good, warn, low }
    var symbol: String
    var title: String
    var detail = ""
    var tone = Tone.plain
}

/// What the Now playing, Clock, Ticker and Find widgets show, from the device list.
enum WidgetCards {
    /// Most urgent first, never empty: the last card counts what is online.
    static func cards(_ devices: [Device], phoneId: String, media: Bool = true) -> [WidgetCard] {
        let list = devices.filter { $0.id != phoneId && !($0.hidden ?? false) }
        let own = list.filter { !$0.isAccessory }
        var out: [WidgetCard] = own.compactMap { d in
            DeviceStatus.pending(d).map { WidgetCard(symbol: "power", title: d.name, detail: $0, tone: .warn) }
        }
        for d in list where DeviceStatus.here(d) && !DeviceStatus.charging(d) {
            guard let l = DeviceStatus.level(d), l >= 1 else { continue }
            switch DeviceStatus.batteryTone(l, charging: false) {
            case .low: out.append(WidgetCard(symbol: "battery.0percent", title: "\(d.name) \(l)%", detail: "Charge it soon", tone: .low))
            case .warn: out.append(WidgetCard(symbol: "battery.25percent", title: "\(d.name) \(l)%", detail: "Getting low", tone: .warn))
            case .normal: break
            }
        }
        if media {
            for d in own where d.isOnline && d.media?.isPlaying == true && d.media?.line.isEmpty == false {
                out.append(WidgetCard(symbol: "play.fill", title: d.media!.line, detail: "Playing on \(d.name)", tone: .good))
            }
        }
        for d in list where DeviceStatus.charging(d) {
            guard let l = DeviceStatus.level(d) else { continue }
            out.append(WidgetCard(symbol: "bolt.fill", title: "\(d.name) \(l)%", detail: "Charging", tone: .good))
        }
        for d in own where d.isAgent && !d.isOnline {
            out.append(WidgetCard(symbol: "wifi.slash", title: d.name, detail: "Offline"))
        }
        let online = own.filter(\.isOnline).count
        out.append(WidgetCard(symbol: "desktopcomputer", title: "\(online) of \(own.count) online", tone: online > 0 ? .good : .plain))
        return out
    }

    /// The paired PC the player shows: one that plays, else one that has something paused.
    static func player(_ devices: [Device], paired: Set<String>) -> Device? {
        let mine = devices.filter { paired.contains($0.id) && $0.isOnline && $0.media != nil }
        return mine.first { $0.media?.isPlaying ?? false } ?? mine.first
    }

    /// What can be made to ring now. A PC only when this iPhone is paired with it; the rest rings through a PC.
    static func ringable(_ devices: [Device], paired: Set<String>, phoneId: String) -> [Device] {
        devices.filter {
            $0.id != phoneId && !($0.hidden ?? false) && DeviceStatus.here($0) && $0.actions?.contains("ring") == true
                && (!$0.isAgent || paired.contains($0.id))
        }
    }

    /// `count` cards from `page` on, starting over at the end.
    static func page(_ cards: [WidgetCard], _ page: Int, count: Int) -> [WidgetCard] {
        guard !cards.isEmpty else { return [] }
        return (0..<min(count, cards.count)).map { cards[(page + $0) % cards.count] }
    }

    /// The Ticker moves on every five minutes, the closest together Apple advises for a widget.
    static let turn: TimeInterval = 300
    static func page(at date: Date, offset: Int) -> Int { Int(date.timeIntervalSince1970 / turn) + offset }

    /// The times of the next `count` turns after `now`.
    static func turns(after now: Date, count: Int) -> [Date] {
        let last = (now.timeIntervalSince1970 / turn).rounded(.down)
        return (1...count).map { Date(timeIntervalSince1970: (last + Double($0)) * turn) }
    }
}

/// Where a song is, as start and end times, so a widget's progress bar moves without Orbithread running.
struct SongSpan: Equatable {
    var start: Date
    var end: Date

    /// nil without a length. `heard`: when the PC's list arrived; a later sample time is only a clock that is ahead.
    init?(_ m: Media, heard: Date) {
        guard let length = m.durationMs, length > 0 else { return nil }
        let position = Double(min(max(m.positionMs ?? 0, 0), length)) / 1000
        let sampled = m.isPlaying ? min(IDs.parseDate(m.at) ?? heard, heard) : heard
        start = sampled.addingTimeInterval(-position)
        end = start.addingTimeInterval(Double(length) / 1000)
    }

    /// When the widget should ask again: just after the song ends, but not so often that iOS stops answering.
    static func reload(_ m: Media?, heard: Date, now: Date) -> Date {
        let latest = now.addingTimeInterval(900)
        guard let m, m.isPlaying, let span = SongSpan(m, heard: heard) else { return latest }
        return min(max(span.end.addingTimeInterval(3), now.addingTimeInterval(120)), latest)
    }
}

// MARK: the widgets for one PC, batteries, devices and accessories

extension WidgetCards {
    /// The PC a widget shows until one is chosen: the first paired one that is on, else the first.
    static func mainPC(_ devices: [Device], paired: [String]) -> String? {
        paired.first { id in devices.contains { $0.id == id && $0.isOnline } } ?? paired.first
    }

    /// Batteries that are known now: this iPhone, then devices, then accessories.
    static func batteries(_ devices: [Device], phone: Device?) -> [Device] {
        let here = devices.filter { $0.id != phone?.id && !($0.hidden ?? false) && DeviceStatus.here($0) && DeviceStatus.level($0) != nil }
        return (phone.map { [$0] } ?? []) + here.filter { !$0.isAccessory } + here.filter(\.isAccessory)
    }

    /// Accessories of `pc`, or of every device, the connected ones first.
    static func accessories(_ devices: [Device], of pc: String?) -> [Device] {
        let all = devices.filter { $0.isAccessory && !($0.hidden ?? false) && (pc == nil || $0.parentId == pc) }
        return all.filter(DeviceStatus.here) + all.filter { !DeviceStatus.here($0) }
    }

    /// The one button of a device in the Devices widget. What asks first is never it: that is for the app.
    static func primary(_ d: Device, paired: Bool) -> String? {
        let actions = d.actions ?? []
        func offered(_ a: String) -> Bool { actions.contains(a) && QuickMenu.enabled(a) }
        if d.isAgent {
            guard d.isOnline else { return offered("wake") ? "wake" : nil }
            guard paired else { return nil }
            if let own = d.primary, offered(own), own != "wake", !Actions.notButtons.contains(own), !ActionGate.needsConfirmation(own) { return own }
            return offered("lock") ? "lock" : nil
        }
        return DeviceStatus.here(d) && offered("ring") ? "ring" : nil
    }

    /// The PC power widget's buttons, `count` at most. A small one has no room for screen off and Coding mode.
    static func power(_ d: Device, count: Int) -> [String] {
        let actions = d.actions ?? []
        guard d.isOnline else { return ["wake"] }
        var ids = ["lock", "sleep", "screen_off", "restart", "shutdown"].filter(actions.contains)
        if let c = d.codingMode, actions.contains(c.isOn ? "coding_off" : "coding_on") { ids.append(c.isOn ? "coding_off" : "coding_on") }
        for extra in ["screen_off", "coding_on", "coding_off"] where ids.count > count { ids.removeAll { $0 == extra } }
        return Array(ids.prefix(count))
    }

    /// "82%, awake, volume 45%": what a PC's widget says under its name.
    static func facts(_ d: Device) -> String {
        guard d.isOnline else { return "Offline" }
        var parts: [String] = []
        if let l = DeviceStatus.level(d) { parts.append(DeviceStatus.charging(d) ? "\(l)% charging" : "\(l)%") }
        if d.keepAwake == true { parts.append("awake") }
        if d.codingMode?.isOn == true { parts.append("coding") }
        if let v = d.volume { parts.append(v.muted == true ? "muted" : "volume \(v.level)%") }
        let line = parts.isEmpty ? "online" : parts.joined(separator: ", ")
        return line.prefix(1).uppercased() + line.dropFirst()
    }
}
