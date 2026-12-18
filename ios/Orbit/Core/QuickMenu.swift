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
        enum Kind: String { case notes, send, lock, scene }
        var kind: Kind
        var title: String
        var target: String?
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
