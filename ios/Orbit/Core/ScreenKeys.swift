// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// The keyboard panel's keys for the system the PC runs, and what a keyboard connected to the iPhone sends. The PC
/// takes one set of key names on every system (PROTOCOL 15): "win" is Command on a Mac and Super on Linux.
struct ScreenKeys: Equatable {
    struct Item: Hashable, Identifiable {
        let label: String
        let key: String
        /// What VoiceOver says for a symbol.
        var spoken: String?
        var id: String { key }
    }

    enum System { case windows, mac, linux }

    let system: System

    init(os: String?) {
        switch (os ?? "").lowercased() {
        case "darwin", "macos", "mac": system = .mac
        case "linux": system = .linux
        default: system = .windows
        }
    }

    var mac: Bool { system == .mac }

    /// Sticky modifiers, in the order of the system's own keyboard.
    var modifiers: [Item] {
        switch system {
        case .mac:
            return [Item(label: "⌘", key: "win", spoken: "Command"), Item(label: "⌥", key: "alt", spoken: "Option"),
                    Item(label: "⌃", key: "ctrl", spoken: "Control"), Item(label: "⇧", key: "shift", spoken: "Shift")]
        case .windows, .linux:
            return [Item(label: "Ctrl", key: "ctrl"), Item(label: "Alt", key: "alt"), Item(label: "Shift", key: "shift"),
                    system == .linux ? Item(label: "Super", key: "win") : Item(label: "Win", key: "win")]
        }
    }

    /// Special keys (they take the sticky modifiers).
    var keys: [Item] {
        [Item(label: "Esc", key: "esc", spoken: "Escape"), Item(label: "Tab", key: "tab"),
         Item(label: "←", key: "left", spoken: "Left arrow"), Item(label: "↑", key: "up", spoken: "Up arrow"),
         Item(label: "↓", key: "down", spoken: "Down arrow"), Item(label: "→", key: "right", spoken: "Right arrow"),
         Item(label: "Home", key: "home"), Item(label: "End", key: "end"), Item(label: "PgUp", key: "pageup", spoken: "Page up"),
         Item(label: "PgDn", key: "pagedown", spoken: "Page down"),
         Item(label: mac ? "⌦" : "Del", key: "delete", spoken: "Forward delete")] +
            (1...12).map { Item(label: "F\($0)", key: "f\($0)") }
    }

    /// One-tap shortcuts, then sound and playback.
    var shortcuts: [Item] {
        let sound = [Item(label: "Play / pause", key: "playpause"), Item(label: "Quieter", key: "volumedown"),
                     Item(label: "Louder", key: "volumeup"), Item(label: "Mute", key: "mute")]
        let c = mac ? "win" : "ctrl"
        var out = [Item(label: "Copy", key: "\(c)+c"), Item(label: "Paste there", key: "\(c)+v"), Item(label: "Cut", key: "\(c)+x"),
                   Item(label: "Undo", key: "\(c)+z"), Item(label: "Redo", key: mac ? "shift+win+z" : "ctrl+y"),
                   Item(label: "Save", key: "\(c)+s"), Item(label: "Find", key: "\(c)+f"), Item(label: "Select all", key: "\(c)+a"),
                   Item(label: "Close tab", key: "\(c)+w")]
        switch system {
        case .mac:
            out += [Item(label: "Switch app", key: "win+tab"), Item(label: "Spotlight", key: "win+space"),
                    Item(label: "Mission Control", key: "ctrl+up"), Item(label: "Quit app", key: "win+q"),
                    Item(label: "Force quit", key: "alt+win+esc")]
        case .windows:
            out += [Item(label: "Switch app", key: "alt+tab"), Item(label: "Start", key: "win"), Item(label: "Desktop", key: "win+d"),
                    Item(label: "Close app", key: "alt+f4"), Item(label: "Task Manager", key: "ctrl+shift+esc")]
        case .linux:
            out += [Item(label: "Switch app", key: "alt+tab"), Item(label: "Activities", key: "win"), Item(label: "Close app", key: "alt+f4")]
        }
        return out + sound
    }

    // MARK: a keyboard connected to the iPhone

    /// A modifier key (USB HID usage 0xE0–0xE7) as the PC's key name. ⌘ is Command on a Mac. On other PCs it is Ctrl,
    /// where Copy and Paste are, because the keyboards people pair with an iPhone have ⌘ there; the panel has Win.
    func modifier(_ usage: Int) -> String? {
        switch usage {
        case 0xE0, 0xE4: return "ctrl"
        case 0xE1, 0xE5: return "shift"
        case 0xE2, 0xE6: return "alt"
        case 0xE3, 0xE7: return mac ? "win" : "ctrl"
        default: return nil
        }
    }

    struct Press {
        /// USB HID usage of the key.
        var usage: Int
        /// The character without modifiers, in the iPhone's keyboard layout.
        var plain = ""
        var ctrl = false
        var alt = false
        var shift = false
        var cmd = false
        /// The right Option (AltGr) types a character (@ or € on many layouts) instead of being a modifier.
        var rightAlt = false
        /// Text is being composed: arrows, Return and Esc choose there first.
        var composing = false
    }

    /// The key or combination to send for a pressed key; nil: it is text, and the iPhone's text input handles it.
    func combo(_ p: Press) -> String? {
        if p.composing { return nil }
        let alt = p.alt && !p.rightAlt
        var mods: [String] = []
        if p.ctrl || (p.cmd && !mac) { mods.append("ctrl") }
        if alt { mods.append("alt") }
        if p.shift { mods.append("shift") }
        if p.cmd && mac { mods.append("win") }
        if let special = Self.special[p.usage] { return ScreenEvents.combo(mods, special) }
        guard p.ctrl || p.cmd || alt else { return nil }
        if let t = Self.typed[p.usage] { return ScreenEvents.combo(mods, t) }
        guard let c = p.plain.first, p.plain.count == 1, let k = ScreenEvents.comboKey(c) else { return nil }
        return ScreenEvents.combo(mods, k)
    }

    /// The combination goes on while it is held: moving, deleting and typing keys, also a word at a time or while
    /// selecting. No other shortcut: a held Command+W would close every tab, a held Alt+Tab go through every window.
    func repeats(_ combo: String) -> Bool {
        let parts = combo.split(separator: "+").map(String.init)
        guard let key = parts.last else { return false }
        let mods = Set(parts.dropLast())
        if mods.isEmpty {
            return ["left", "right", "up", "down", "backspace", "delete", "pageup", "pagedown", "tab", "enter", "space"].contains(key)
        }
        if mods == ["shift"] { return ["left", "right", "up", "down", "pageup", "pagedown", "tab", "backspace"].contains(key) }
        return mods.isSubset(of: ["shift", mac ? "alt" : "ctrl"]) && ["left", "right", "backspace", "delete"].contains(key)
    }

    /// Keys that never type a character.
    private static let special: [Int: String] = {
        var m = [0x29: "esc", 0x2B: "tab", 0x46: "printscreen", 0x49: "insert", 0x4A: "home", 0x4B: "pageup", 0x4C: "delete",
                 0x4D: "end", 0x4E: "pagedown", 0x4F: "right", 0x50: "left", 0x51: "down", 0x52: "up"]
        for n in 1...12 { m[0x39 + n] = "f\(n)" }
        for n in 13...20 { m[0x68 + n - 13] = "f\(n)" }
        return m
    }()

    /// Keys the text input handles unless a modifier makes them a shortcut.
    private static let typed = [0x28: "enter", 0x58: "enter", 0x2A: "backspace", 0x2C: "space"]
}

/// What was typed since the caret on the PC last moved, so that a correction (dictation, swipe typing, an input method)
/// becomes the fewest keys there: Backspace over what changed, then the new text.
struct TypedText: Equatable {
    private(set) var sent = ""

    /// The iPhone's text is `new` now.
    mutating func change(to new: String) -> (deletes: Int, insert: String) {
        let old = Array(sent), now = Array(new)
        var same = 0
        while same < min(old.count, now.count), old[same] == now[same] { same += 1 }
        sent = new
        return (old.count - same, String(now[same...]))
    }

    mutating func reset() { sent = "" }
}
