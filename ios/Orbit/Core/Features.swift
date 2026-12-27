// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Features (docs/FEATURES.md): one switch per thing Orbit does on this iPhone, on the Features section at the top of
/// Settings. The words are the dashboard's file agent/web/ui/src/lib/shared/features.json (bundled by project.yml); the
/// iPhone reads the entries whose `on` lists "ios", with its `ios` words where it has them. Off: the
/// feature does nothing and shows nothing; its settings are kept. Push already had a switch (PushCenter.on): its row
/// is that switch. The others are new, here, per device and never synced; nothing stored = on.
enum Features {
    static let maxName = 28
    static let maxLine = 90

    struct Feature: Equatable {
        let id: String
        let name: String
        let line: String
    }

    /// What the iPhone's table says about one feature: what its switch is and what it hides.
    struct Row: Equatable {
        let id: String
        let isNew: Bool
        let hides: String
        /// Off until the person turns it on (it needs an iOS permission or asks iOS for something each time).
        var startsOff = false
    }

    /// The iPhone's table; CoreTests fail when features.json and this disagree.
    static let rows: [Row] = [
        Row(id: "screen", isNew: true, hides: "Screen on a PC's page and in Quick search"),
        Row(id: "files", isNew: true, hides: "Send and the share sheet's target"),
        Row(id: "find", isNew: true, hides: "Ring on a PC's page; a PC ringing this iPhone"),
        Row(id: "media", isNew: true, hides: "The player, and play, pause and skip on a PC's page"),
        Row(id: "notes", isNew: true, hides: "The Notes tab"),
        Row(id: "meetings", isNew: true, hides: "Meetings in the Notes tab"),
        Row(id: "agents", isNew: true, hides: "AI agents and their questions in the Inbox"),
        Row(id: "phone-mic", isNew: true, hides: "Phone microphone on a PC's page"),
        Row(id: "push", isNew: false, hides: "Notifications while closed (PushCenter.on)"),
        // Android parity (docs/FEATURES.md, iPhone). features.json lists "ios" for these; `ownWords` stays as the fallback.
        Row(id: "clipboard", isNew: true, hides: "Clipboard sync while Orbithread is open (Send still pastes by hand)", startsOff: true),
        Row(id: "remote", isNew: true, hides: "Remote on a PC's page"),
        Row(id: "commands", isNew: true, hides: "Commands on a PC's page"),
        Row(id: "home", isNew: true, hides: "Home on a PC's page"),
        Row(id: "calendar", isNew: true, hides: "This iPhone's calendar on your PCs", startsOff: true),
        Row(id: "alerts", isNew: true, hides: "Low battery alerts; the battery shortcut reports nothing"),
        Row(id: "sync", isNew: true, hides: "The Focus filter sends nothing"),
        Row(id: "screenshots", isNew: true, hides: "New screenshots to a PC", startsOff: true),
    ]

    /// The iPhone's words for features whose features.json entry doesn't list "ios" (that file belongs to the
    /// dashboard and is changed there). It lists all of these now, so the file's words are used and these are only a
    /// fallback for an older file (OrbitOffTests checks they match).
    static let ownWords: [Feature] = [
        Feature(id: "clipboard", name: "Clipboard sync",
                line: "Copy on this iPhone, paste on your PCs, and the other way round, while Orbithread is open."),
        Feature(id: "remote", name: "Remote control", line: "Use this iPhone as a trackpad and keyboard for your PCs."),
        Feature(id: "commands", name: "Commands", line: "Run the commands you saved on your PCs from this iPhone."),
        Feature(id: "home", name: "Home", line: "Your smart devices and cameras at home, through your PC, from anywhere."),
        Feature(id: "calendar", name: "Calendar", line: "This iPhone’s next meetings on your PCs, with a Join button."),
        Feature(id: "alerts", name: "Battery alerts",
                line: "Hear when a battery runs low, and tell your PCs this iPhone’s battery from Shortcuts."),
        Feature(id: "sync", name: "Do Not Disturb sync", line: "A Focus on this iPhone turns on Do Not Disturb on your PCs."),
        Feature(id: "screenshots", name: "Screenshots to your PCs",
                line: "Screenshots you take on this iPhone go to a PC while Orbithread is open."),
    ]

    static let offKey = "features.off"
    /// The switches that start off and were turned on.
    static let onKey = "features.on"

    /// The new switches that are off (OrbitOff.store: the App Group's defaults).
    static var off: Set<String> { Set(OrbitOff.store.stringArray(forKey: offKey) ?? []) }
    static var turnedOn: Set<String> { Set(OrbitOff.store.stringArray(forKey: onKey) ?? []) }

    static func startsOff(_ id: String) -> Bool { rows.contains { $0.id == id && $0.startsOff } }

    static func isOn(_ id: String) -> Bool { startsOff(id) ? turnedOn.contains(id) : !off.contains(id) }

    /// Told after a switch changed (PhoneSyncCenter: screenshots taken while it was off are never sent; ScreenPictures).
    static var changed: [(_ id: String) -> Void] = []

    static func set(_ id: String, on: Bool) {
        guard rows.contains(where: { $0.id == id && $0.isNew }) else { return }
        defer { changed.forEach { $0(id) } }
        if startsOff(id) {
            var s = turnedOn
            if on { s.insert(id) } else { s.remove(id) }
            OrbitOff.store.set(Array(s).sorted(), forKey: onKey)
            return
        }
        var s = off
        if on { s.remove(id) } else { s.insert(id) }
        OrbitOff.store.set(Array(s).sorted(), forKey: offKey)
    }

    /// The iPhone's features: the file's (`parse`), then those it doesn't list for the iPhone yet, in `rows` order.
    static func list(_ data: Data?) -> [Feature] {
        let file = parse(data)
        guard !file.isEmpty else { return [] }
        let have = Set(file.map(\.id))
        return file + rows.filter { !have.contains($0.id) }.compactMap { r in ownWords.first { $0.id == r.id } }
    }

    /// The feature a PC action belongs to, or nil (power, volume…).
    static func of(action: String) -> String? {
        switch action {
        case "screen", "touchpad": return "screen"
        case "ring", "ring_stop": return "find"
        case "play_pause", "next", "previous", "pause_media": return "media"
        default: return nil
        }
    }

    private struct Words: Codable { var name: String?; var line: String? }
    private struct Entry: Codable { var id: String; var name: String; var line: String; var on: [String]?; var ios: Words? }
    private struct File: Codable { var features: [Entry] }

    /// The iPhone's features, in the file's order; empty for a missing or bad file (no Features section, no crash).
    static func parse(_ data: Data?) -> [Feature] {
        guard let data, let f = try? JSONDecoder().decode(File.self, from: data) else { return [] }
        return f.features.filter { $0.on?.contains("ios") == true }.map {
            Feature(id: $0.id, name: $0.ios?.name ?? $0.name, line: $0.ios?.line ?? $0.line)
        }
    }

    /// Why `s` breaks the words rules, or empty: no straight quotes, no names Orbit never uses, sentence case.
    static func wordProblems(_ s: String) -> [String] {
        var out: [String] = []
        if s.contains("'") || s.contains("\"") { out.append("straight quote") }
        for w in ["Dynamic Island", "Pomodoro", "the app"] where s.range(of: w, options: .caseInsensitive) != nil { out.append(w) }
        if let c = s.first, !c.isUppercase { out.append("not sentence case") }
        return out
    }

    static func problems(_ f: Feature) -> [String] {
        var out: [String] = []
        if f.name.isEmpty || f.name.count > maxName { out.append("\(f.id): name \(f.name.count) characters") }
        if f.line.isEmpty || f.line.count > maxLine { out.append("\(f.id): line \(f.line.count) characters") }
        out += (wordProblems(f.name) + wordProblems(f.line)).map { "\(f.id): \($0)" }
        return out
    }
}
