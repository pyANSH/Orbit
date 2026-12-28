// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Human labels for agent action ids (docs/PROTOCOL.md 4.1, 16, 18) and which of them the iPhone offers as buttons.
enum Actions {
    static let labels: [String: String] = [
        "lock": "Lock", "sleep": "Sleep", "screen_off": "Screen off", "shutdown": "Shut down",
        "restart": "Restart", "hibernate": "Hibernate", "logoff": "Sign out", "cancel": "Cancel timer",
        "play_pause": "Play / Pause", "next": "Next", "previous": "Previous", "mute": "Mute",
        "volume_up": "Volume up", "volume_down": "Volume down", "wake": "Wake", "ring": "Ring",
        "ring_stop": "Stop ringing", "pause_media": "Pause media", "keep_awake_on": "Keep awake",
        "keep_awake_off": "Allow sleep", "mute_on": "Mute", "mute_off": "Unmute",
        "orbit_saver_on": "Turn on power saver", "orbit_saver_off": "Turn off power saver",
        "power_saver_on": "Turn on power saver", "power_saver_off": "Turn off power saver",
        "gaming_on": "Gaming mode", "gaming_off": "Gaming mode off",
        "coding_on": "Coding mode", "coding_off": "Coding mode off",
    ]
    static let icons: [String: String] = [
        "lock": "lock.fill", "sleep": "moon.fill", "screen_off": "display", "shutdown": "power",
        "restart": "arrow.clockwise", "hibernate": "zzz", "logoff": "rectangle.portrait.and.arrow.right",
        "cancel": "xmark.circle", "play_pause": "playpause.fill", "next": "forward.fill",
        "previous": "backward.fill", "mute": "speaker.slash.fill", "volume_up": "speaker.plus.fill",
        "volume_down": "speaker.minus.fill", "wake": "sunrise.fill", "ring": "bell.and.waves.left.and.right",
        "ring_stop": "bell.slash.fill", "pause_media": "pause.fill", "keep_awake_on": "cup.and.saucer.fill",
        "keep_awake_off": "cup.and.saucer", "mute_on": "speaker.slash.fill", "mute_off": "speaker.wave.2.fill",
        "orbit_saver_on": "leaf.fill", "orbit_saver_off": "leaf",
        "power_saver_on": "leaf.fill", "power_saver_off": "leaf",
        "gaming_on": "gamecontroller.fill", "gaming_off": "gamecontroller",
        "coding_on": "chevron.left.forwardslash.chevron.right", "coding_off": "chevron.left.forwardslash.chevron.right",
    ]
    /// Destructive actions require confirmation or a chance to undo.
    static let destructive: Set<String> = ["shutdown", "restart", "hibernate", "logoff"]
    static func asksFirst(_ action: String, on device: Device, paired: Bool) -> Bool {
        destructive.contains(action) && !(paired && ActionTimes.undoable(action, on: device))
    }

    /// Ids the client handles itself (screen viewer, dialer, Find), or that need a value (`volume_set`, shown as
    /// a slider): never sent as a plain button press.
    static let notButtons: Set<String> = ["screen", "call", "sms", "find", "volume_set"]
    /// The order actions are offered in; anything else the agent lists comes after, by name.
    static let order = ["lock", "sleep", "screen_off", "play_pause", "previous", "next", "volume_down", "volume_up",
                        "mute", "mute_on", "mute_off", "pause_media", "keep_awake_on", "keep_awake_off",
                        "orbit_saver_on", "orbit_saver_off", "power_saver_on", "power_saver_off", "gaming_on", "gaming_off",
                        "coding_on", "coding_off", "ring", "ring_stop", "wake", "cancel", "restart",
                        "shutdown", "hibernate", "logoff"]

    static func symbol(_ id: String) -> String { icons[id] ?? "bolt.fill" }

    static func label(_ id: String, custom: [CustomAction]? = nil) -> String {
        if id.hasPrefix("custom:") {
            let cid = String(id.dropFirst(7))
            return custom?.first { $0.id == cid }?.label ?? cid
        }
        return labels[id] ?? id
    }

    static func sorted(_ ids: [String]) -> [String] {
        ids.sorted { a, b in
            let ia = order.firstIndex(of: a) ?? Int.max, ib = order.firstIndex(of: b) ?? Int.max
            return ia == ib ? a < b : ia < ib
        }
    }

    /// The buttons for a device: what it lists, minus client-side ids, and for the on/off pairs only the one that
    /// changes its current state (keep awake, mute, power saver, gaming mode: PROTOCOL 18.1, coding mode: PROTOCOL 53).
    static func buttons(for d: Device) -> [String] {
        let list = d.actions ?? []
        var hide = notButtons
        hide.insert((d.keepAwake ?? false) ? "keep_awake_on" : "keep_awake_off")
        // PCs list both spellings for older clients. Only offer the direction that changes the switch.
        let suffix = (d.orbitSaver ?? d.powerSaver ?? false) ? "off" : "on"
        let current = "orbit_saver_" + suffix
        hide.formUnion(["orbit_saver_on", "orbit_saver_off", "power_saver_on", "power_saver_off"])
        hide.remove(list.contains(current) ? current : "power_saver_" + suffix)
        hide.insert((d.gaming ?? false) ? "gaming_on" : "gaming_off")
        // The PC only reports Coding mode while its feature is on.
        if let c = d.codingMode {
            hide.insert(c.isOn ? "coding_on" : "coding_off")
        } else {
            hide.formUnion(["coding_on", "coding_off"])
        }
        if let v = d.volume, list.contains("mute_on"), list.contains("mute_off") {
            hide.insert((v.muted ?? false) ? "mute_on" : "mute_off")
            hide.insert("mute") // the one-way button above says which way it goes
        } else {
            hide.formUnion(["mute_on", "mute_off"])
        }
        // Features: an action of a feature turned off (Ring, Play/Pause…) isn't offered.
        return sorted(list.filter { !hide.contains($0) && (Features.of(action: $0).map(Features.isOn) ?? true) })
    }
}
