// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// A scene as widgets, quick actions and App Intents need it (the app writes them for its extensions).
struct SharedScene: Codable, Hashable, Identifiable {
    var id: String
    var name: String
    var agentId: String
    var destructive: Bool
}

/// The quick actions on the app icon (long press) and the rules widgets and App Intents share.
enum QuickMenu {
    /// One quick action: `kind` says what it does, `target` names the PC or scene it does it on.
    struct Item: Equatable {
        enum Kind: String { case notes, send, lock, scene, pin }
        var kind: Kind
        var title: String
        var target: String?
        var symbol: String?
        var subtitle: String?
    }

    /// iOS shows four quick actions at most.
    static let max = 4

    /// Notes, Send, Lock for the first paired PC, then scenes that don't power anything off.
    static func items(agents: [PairedAgent], scenes: [SharedScene]) -> [Item] {
        var out = [Item(kind: .notes, title: "Notes", target: nil)]
        guard let first = agents.first else { return out }
        out.append(Item(kind: .send, title: "Send to your PCs", target: nil))
        out.append(Item(kind: .lock, title: "Lock \(first.name)", target: first.id))
        for s in scenes where !s.destructive && out.count < max {
            out.append(Item(kind: .scene, title: s.name, target: s.id))
        }
        return out
    }

    /// Mute toggles: the one-way action that changes the current state when the PC lists both, else plain "mute".
    static func muteAction(for d: Device?) -> String {
        let list = d?.actions ?? []
        if list.contains("mute_on"), list.contains("mute_off") {
            return (d?.volume?.muted ?? false) ? "mute_off" : "mute_on"
        }
        return "mute"
    }
}

/// Pins name an exact target. A removed PC or a reordered list must never redirect a pending tap.
struct QuickPin: Identifiable, Codable, Equatable {
    enum Target: Codable, Equatable {
        case action(device: String, action: String)
        case scene(pc: String, id: String)
        case command(pc: String, id: String)
        case clipboard(pc: String)
    }

    var id = UUID()
    var target: Target
    var title: String
    var destination: String

    var symbol: String {
        switch target {
        case .action(_, let id): return Actions.symbol(id)
        case .command: return "terminal"
        case .scene: return "sparkles"
        case .clipboard: return "clipboard"
        }
    }

    var enabled: Bool {
        switch target {
        case .action(_, let id): return QuickMenu.enabled(id)
        case .command: return Features.isOn("commands")
        case .clipboard: return Features.isOn("files")
        case .scene: return true
        }
    }

    static let key = "pinnedShortcuts"
    static func load(_ defaults: UserDefaults) -> [QuickPin]? {
        guard let data = defaults.data(forKey: key) else { return nil }
        return (try? JSONDecoder().decode(Lenient<QuickPin>.self, from: data).items) ?? []
    }

    static func save(_ pins: [QuickPin], to defaults: UserDefaults) {
        defaults.set(try? JSONEncoder().encode(pins), forKey: key)
    }
}

extension QuickMenu {
    static func enabled(_ action: String) -> Bool {
        if action.hasPrefix("custom:") { return Features.isOn("commands") }
        return Features.of(action: action).map(Features.isOn) ?? true
    }

    /// Unlike a button that redraws immediately, a shortcut may need either direction of an on/off pair.
    static func options(_ device: Device) -> [String] {
        Actions.sorted((device.actions ?? []).filter { !Actions.notButtons.contains($0) && enabled($0) })
    }

    static func items(pins: [QuickPin]) -> [Item] {
        pins.filter(\.enabled).prefix(max).map {
            Item(kind: .pin, title: $0.title, target: $0.id.uuidString, symbol: $0.symbol, subtitle: $0.destination)
        }
    }
}

extension QuickMenu {
    /// Identifiers can contain colons. Split off the action before reading the entire device ID.
    enum Request: Equatable {
        case notes, send
        case scene(String)
        case run(QuickPin.Target)
        case screenshot(String)

        init?(_ string: String, pins: [QuickPin], protected: Set<String> = []) {
            let parts = string.split(separator: ":", maxSplits: 1).map(String.init)
            if string == "notes" { self = .notes; return }
            if string == "send" { self = .send; return }
            guard parts.count == 2 else { return nil }
            let id = parts[1]
            switch parts[0] {
            case "lock": self = .run(.action(device: id, action: "lock"))
            case "scene": self = .scene(id)
            case "clipboard": self = .run(.clipboard(pc: id))
            case "shot": self = .screenshot(id)
            case "power":
                let custom = id.hasPrefix("custom:")
                let pair = id.split(separator: ":", maxSplits: custom ? 2 : 1, omittingEmptySubsequences: false)
                guard pair.count == (custom ? 3 : 2), pair.allSatisfy({ !$0.isEmpty }), let device = pair.last else { return nil }
                let action = pair.dropLast().joined(separator: ":")
                guard ActionGate.requiresApp(action, protected: protected) else { return nil }
                self = .run(.action(device: String(device), action: action))
            case "pin":
                guard let pin = pins.first(where: { $0.id.uuidString == id }), pin.enabled else { return nil }
                self = .run(pin.target)
            default: return nil
            }
        }
    }
}
