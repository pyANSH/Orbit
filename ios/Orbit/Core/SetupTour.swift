// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Set up Orbit (SetupBar.swift): the card at the top of Home that steps through every feature this iPhone has, one
/// at a time, after the first page. The steps are the shared file's shown features (agent/web/ui/src/lib/shared/
/// features.json "shownFeatures", in "featureGroups" order) that have a part the iPhone has (a feature whose `on`
/// lists "ios"), in the iPhone's words. A shown feature is on while any of its parts here is on, as on the dashboard.
/// Pure, so CoreTests can run it; the switches are Features (and PushCenter for push).
enum SetupTour {
    /// "Done" was tapped: the card never comes back by itself (the count still reopens it).
    static let doneKey = "setupTour.done"
    /// "Later" was tapped: hidden until the count is tapped.
    static let laterKey = "setupTour.later"
    /// What was decided per step (step id → "on" / "off"), as `encode` writes it.
    static let decidedKey = "setupTour.decided"

    static let title = "Set up Orbithread"
    static let finishing = "Finishing up Orbithread"
    static let finished = "Orbithread is set up"
    static let footer = "Orbithread has no cloud. Your information stays on your devices and travels only between them — Orbithread doesn’t send it anywhere or store it anywhere else."

    /// How a step turns on: its switch at once, or a screen of its own (push needs its relay's address and the
    /// notifications permission: its page in Settings).
    enum Kind: Equatable { case toggle, setup }

    struct Step: Equatable {
        let id: String
        let name: String
        let line: String
        let symbol: String
        /// The iPhone's switches (features.json "features" ids) that make it up.
        let parts: [String]
        let kind: Kind
        /// The permission "Turn on" asks for (nil: none).
        let asks: String?
    }

    /// The parts whose switch is a flow of its own (PushCenter), not Features'.
    static let setupParts: Set<String> = ["push"]
    /// The permission a part asks for when it is turned on here.
    static let permissions: [String: String] = ["phone-mic": "microphone"]
    /// SF Symbols per step id (the same as the iPhone's buttons for them).
    static let symbols: [String: String] = [
        "files": "paperplane", "find": "bell.and.waves.left.and.right", "media": "play.circle",
        "notifications": "bell.badge", "phone-mic": "mic", "screen": "display", "notes": "note.text",
        "meetings": "person.2", "agents": "sparkles", "clipboard": "doc.on.clipboard",
        "remote": "rectangle.and.hand.point.up.left", "automation": "calendar", "commands": "terminal", "home": "house",
    ]

    private struct Words: Codable { var name: String?; var line: String? }
    private struct Raw: Codable { var id: String; var name: String; var line: String; var on: [String]?; var ios: Words? }
    private struct Shown: Codable { var id: String; var name: String?; var line: String?; var parts: [String]; var ios: Words? }
    private struct GroupEntry: Codable { var id: String; var features: [String] }
    private struct File: Codable { var features: [Raw]; var shownFeatures: [Shown]?; var featureGroups: [GroupEntry]? }

    /// A shown feature's id and parts (every device's), for counting a PC's features.
    struct ShownParts: Equatable {
        let id: String
        let parts: [String]
    }

    /// The shown features of the file, in its order; empty for a missing or bad file.
    static func shown(_ data: Data?) -> [ShownParts] {
        guard let data, let f = try? JSONDecoder().decode(File.self, from: data) else { return [] }
        return (f.shownFeatures ?? []).map { ShownParts(id: $0.id, parts: $0.parts) }
    }

    /// The steps of this iPhone: the groups' order, then shown features in no group, then iPhone parts in no shown
    /// feature (each its own step). Empty for a missing or bad file (no card, no crash).
    static func steps(_ data: Data?) -> [Step] {
        guard let data, let f = try? JSONDecoder().decode(File.self, from: data) else { return [] }
        let raw = f.features.filter { $0.on?.contains("ios") == true }
        let here = Dictionary(raw.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        let shown = f.shownFeatures ?? []
        var order: [String] = []
        for g in f.featureGroups ?? [] { for id in g.features where !order.contains(id) { order.append(id) } }
        for s in shown where !order.contains(s.id) { order.append(s.id) }
        var out: [Step] = []
        var used = Set<String>()
        for id in order {
            guard let s = shown.first(where: { $0.id == id }) else { continue }
            let parts = s.parts.filter { here[$0] != nil }
            guard let first = parts.first.flatMap({ here[$0] }) else { continue }
            used.formUnion(parts)
            let own = here[s.parts[0]]
            let name = s.ios?.name ?? s.name ?? own?.ios?.name ?? own?.name ?? first.ios?.name ?? first.name
            let line = s.ios?.line ?? s.line ?? own?.ios?.line ?? own?.line ?? first.ios?.line ?? first.line
            out.append(step(id: s.id, name: name, line: line, parts: parts))
        }
        for r in raw where !used.contains(r.id) {
            out.append(step(id: r.id, name: r.ios?.name ?? r.name, line: r.ios?.line ?? r.line, parts: [r.id]))
        }
        return out
    }

    private static func step(id: String, name: String, line: String, parts: [String]) -> Step {
        Step(id: id, name: name, line: line, symbol: symbols[id] ?? "circle.dashed", parts: parts,
             kind: parts.contains(where: setupParts.contains) ? .setup : .toggle,
             asks: parts.lazy.compactMap { permissions[$0] }.first)
    }

    /// A step is on while any of its parts is on.
    static func isOn(_ s: Step, partOn: (String) -> Bool) -> Bool { s.parts.contains(where: partOn) }

    /// What the switch of a whole step (Settings → Features) turns on: its parts, without those that start off because
    /// they need a permission or send by themselves (`startsOff`); those have their own switch on the step's page. A
    /// step of nothing else turns on all of it. Off turns every part off.
    static func partsToTurnOn(_ s: Step, startsOff: (String) -> Bool) -> [String] {
        let plain = s.parts.filter { !startsOff($0) }
        return plain.isEmpty ? s.parts : plain
    }

    /// The step a page id opens: a step's own id, or the step that has that part ("push" is on Notifications).
    static func step(_ id: String, in steps: [Step]) -> Step? {
        steps.first { $0.id == id } ?? steps.first { $0.parts.contains(id) }
    }

    /// How many steps are on, of how many.
    static func count(_ steps: [Step], partOn: (String) -> Bool) -> SetupCount {
        SetupCount(on: steps.filter { isOn($0, partOn: partOn) }.count, total: steps.count)
    }

    static func countText(on: Int, total: Int) -> String { "\(on) of \(total) features on" }

    /// "3 of 9": step `index` (from 0) of `total`.
    static func progress(_ index: Int, of total: Int) -> String { "\(index + 1) of \(total)" }

    /// The first step nothing was decided for, or nil when all were.
    static func firstUndecided(_ steps: [Step], decided: [String: String]) -> Int? {
        steps.firstIndex { decided[$0.id] == nil }
    }

    /// Whether Home shows the card by itself: after the first page, with a PC paired, Orbit on, not done and not put
    /// off with Later. `reopened` (the count was tapped) shows it anyway.
    static func shows(welcomeDone: Bool, paired: Bool, orbitOff: Bool, done: Bool, later: Bool, reopened: Bool) -> Bool {
        if orbitOff || !welcomeDone || !paired { return false }
        return reopened || (!done && !later)
    }

    /// The stored decisions ("id=on,id=off"); unknown values are dropped.
    static func decode(_ s: String) -> [String: String] {
        var out: [String: String] = [:]
        for pair in s.split(separator: ",") {
            let kv = pair.split(separator: "=", maxSplits: 1).map(String.init)
            if kv.count == 2, kv[1] == "on" || kv[1] == "off", !kv[0].isEmpty { out[kv[0]] = kv[1] }
        }
        return out
    }

    static func encode(_ d: [String: String]) -> String {
        d.keys.sorted().map { "\($0)=\(d[$0]!)" }.joined(separator: ",")
    }

    // MARK: a PC's count

    /// One of a PC's switches (agent/internal/server/features.go featureView).
    struct PartState: Codable, Equatable {
        var id: String
        var on: Bool
    }

    struct FeatureList: Codable, Equatable {
        var features: [PartState]
    }

    /// A PC's shown features on, of those it has (any part in its list), like its dashboard counts them; nil when
    /// the list names none of them. GET /api/features answers only on the PC itself, so the list is the one in the
    /// PC's device entry (PCFeatures).
    static func pcCount(_ shown: [ShownParts], list: [PartState]) -> SetupCount? {
        let on = Dictionary(list.map { ($0.id, $0.on) }, uniquingKeysWith: { a, _ in a })
        var total = 0
        var n = 0
        for s in shown {
            let parts = s.parts.filter { on[$0] != nil }
            if parts.isEmpty { continue }
            total += 1
            if parts.contains(where: { on[$0] == true }) { n += 1 }
        }
        return total == 0 ? nil : SetupCount(on: n, total: total)
    }
}

/// A PC's feature switches in its device entry (PROTOCOL 48.5): the ids on and off there.
struct PCFeatures: Codable, Hashable {
    var on: [String]?
    var off: [String]?

    var list: [SetupTour.PartState] {
        (on ?? []).map { SetupTour.PartState(id: $0, on: true) } + (off ?? []).map { SetupTour.PartState(id: $0, on: false) }
    }
}

/// "N of M features on".
struct SetupCount: Equatable {
    var on: Int
    var total: Int
    var text: String { SetupTour.countText(on: on, total: total) }
}
