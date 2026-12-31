// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// What a search result opens or runs. Only ids and paths: it is also what Search remembers (SearchRecents).
enum SearchTarget: Codable, Hashable {
    case device(String)
    case action(device: String, action: String)
    case scene(pc: String, id: String)
    case command(pc: String, id: String)
    case note(String)
    case meeting(String)
    /// A feature's page in Settings.
    case feature(String)
    /// Another setting, by its id in SettingsIndex.
    case setting(String)

    /// The device it is about, for ties.
    var device: String? {
        switch self {
        case .device(let id), .action(let id, _), .scene(let id, _), .command(let id, _): return id
        case .note, .meeting, .feature, .setting: return nil
        }
    }
}

/// One result.
struct SearchItem: Identifiable, Equatable {
    enum Kind: CaseIterable { case action, device, scene, command, meeting, setting

        var heading: String {
            switch self {
            case .action: return "Actions"
            case .device: return "Devices"
            case .scene: return "Scenes"
            case .command: return "Commands"
            case .meeting: return "Meetings"
            case .setting: return "Settings"
            }
        }
    }

    var kind: Kind
    var target: SearchTarget
    var title: String
    var detail = ""
    /// The system's symbol, where the result itself says which; a device's is its kind.
    var icon = ""
    /// Words that find it without showing.
    var extra = ""

    var id: SearchTarget { target }
}

/// Everything Search finds without asking a PC.
enum SearchCatalog {
    struct Section: Identifiable, Equatable {
        let kind: SearchItem.Kind
        var items: [SearchItem]
        var id: SearchItem.Kind { kind }
    }

    /// The best results of `query` by kind, the kind with the best result first. Equal ones: the device used last
    /// (`recentDevices`, newest first) wins, then the order in `items`.
    static func find(_ query: String, in items: [SearchItem], recentDevices: [String]) -> [Section] {
        let words = SearchMatch.words(query)
        let rank = Dictionary(recentDevices.enumerated().map { ($1, $0) }, uniquingKeysWith: min)
        let found = items.enumerated().compactMap { i, item -> (item: SearchItem, score: Int, device: Int, order: Int)? in
            guard let s = SearchMatch.score(words, title: SearchMatch.words(item.title), extra: SearchMatch.words(item.extra)) else { return nil }
            return (item, s, item.target.device.flatMap { rank[$0] } ?? .max, i)
        }.sorted { a, b in
            if a.score != b.score { return a.score > b.score }
            return a.device != b.device ? a.device < b.device : a.order < b.order
        }
        var out: [Section] = []
        for f in found {
            if let i = out.firstIndex(where: { $0.kind == f.item.kind }) { out[i].items.append(f.item) } else {
                out.append(Section(kind: f.item.kind, items: [f.item]))
            }
        }
        return out
    }

    // MARK: what there is

    static func devices(_ devices: [Device]) -> [SearchItem] {
        devices.map { d in
            let on = d.isAccessory ? (d.connected == true ? "Connected" : "Not connected") : (d.isOnline ? "Online" : "Offline")
            return SearchItem(kind: .device, target: .device(d.id), title: d.name, detail: on,
                              extra: [d.kind, d.os, d.isAgent ? "pc computer" : nil].compactMap { $0 }.joined(separator: " "))
        }
    }

    /// `offered`: Store.actions(for:). A PC that is off can only be woken, and one that is on needs no waking.
    static func actions(_ devices: [Device], offered: (Device) -> [String]) -> [SearchItem] {
        devices.flatMap { d in
            offered(d).filter { $0 == "wake" ? !d.isOnline : d.isOnline || !d.isAgent }.map { a in
                SearchItem(kind: .action, target: .action(device: d.id, action: a), title: title(a, on: d),
                           icon: Actions.icons[a] ?? "bolt.fill")
            }
        }
    }

    /// "Lock Studio PC", but "Volume up on Studio PC".
    static func title(_ action: String, on d: Device) -> String {
        let label = Actions.label(action, custom: d.customActions)
        return label + (takesDevice.contains(action) ? " " : " on ") + d.name
    }

    private static let takesDevice: Set<String> = ["lock", "sleep", "shutdown", "restart", "hibernate", "wake", "ring", "mute", "mute_on", "mute_off"]

    static func scenes(_ scenes: [SceneItem], pcs: [PairedAgent]) -> [SearchItem] {
        scenes.map { s in
            SearchItem(kind: .scene, target: .scene(pc: s.agentId, id: s.scene.id), title: s.scene.name,
                       detail: pcs.first { $0.id == s.agentId }?.name ?? "", icon: "sparkles", extra: "scene run")
        }
    }

    static func commands(_ commands: [PhoneCommand], on pc: PairedAgent) -> [SearchItem] {
        commands.map { c in
            SearchItem(kind: .command, target: .command(pc: pc.id, id: c.id), title: c.title, detail: pc.name, icon: "terminal",
                       extra: "command run " + pc.name)
        }
    }

    static func meetings(_ meetings: [Meetings.Meeting], today: String) -> [SearchItem] {
        meetings.map { m in
            SearchItem(kind: .meeting, target: .meeting(m.id), title: m.title, detail: Meetings.dayLabel(m.day, today: today), icon: "person.2",
                       extra: (["meeting", m.summary] + m.with).joined(separator: " "))
        }
    }

    /// Settings' pages. A feature's page is there while the feature is off too, because that is where it is turned on.
    static func settings(_ steps: [SetupTour.Step], index: [SettingsIndex.Item] = SettingsIndex.items, isOn: (SetupTour.Step) -> Bool) -> [SearchItem] {
        steps.map { s in
            let there = index.filter { i in i.feature.map { SetupTour.step($0, in: steps)?.id == s.id } ?? false }
            return SearchItem(kind: .setting, target: .feature(s.id), title: s.name, detail: isOn(s) ? "On" : "Off", icon: s.symbol,
                              extra: (["settings feature", s.line] + there.map(\.label)).joined(separator: " "))
        } + index.filter { $0.feature == nil }.map {
            SearchItem(kind: .setting, target: .setting($0.id), title: $0.label, icon: "gearshape", extra: "settings")
        }
    }
}
