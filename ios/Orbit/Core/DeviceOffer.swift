// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Which of a device's actions get a button where. `available` is always Store.actions: what this iPhone may run on it.
enum DeviceOffer {
    /// A tile of the main PC's panel.
    enum Tile: Hashable, Identifiable {
        case action(String)
        case screen
        var id: Self { self }
    }

    static let mainTiles = 4

    /// The main PC's tiles: lock, sleep, mute and its screen, and screen off or ring in place of one it doesn't have.
    /// While it is off only Wake, and none while this iPhone can't reach it.
    static func main(_ available: [String], online: Bool, reachable: Bool, screen: Bool) -> [Tile] {
        guard online else { return available.contains("wake") ? [.action("wake")] : [] }
        guard reachable else { return [] }
        let mute = ["mute_on", "mute_off", "mute"].first(where: available.contains)
        let wanted: [Tile?] = [.action("lock"), .action("sleep"), mute.map(Tile.action), screen ? .screen : nil,
                               .action("screen_off"), .action("ring")]
        let offered = wanted.compactMap { $0 }.filter { t in
            if case .action(let a) = t { return available.contains(a) }
            return true
        }
        return Array(offered.prefix(mainTiles))
    }

    /// The one button of a device's row.
    static func row(_ available: [String], online: Bool, reachable: Bool) -> String? {
        let a = online ? "lock" : "wake"
        return available.contains(a) && (reachable || !online) ? a : nil
    }

    /// The controls of a device's page: tiles for the first few actions, the rest behind More.
    struct Controls: Equatable {
        var tiles: [String] = []
        var more: [String] = []
        /// Behind More too, apart from the rest: these ask first.
        var destructive: [String] = []
    }

    /// `slots`: how many tiles there is room for. `player` and `volume`: those are on the page, so their keys aren't
    /// offered a second time.
    static func page(_ available: [String], online: Bool, slots: Int, player: Bool, volume: Bool) -> Controls {
        guard online else { return Controls(tiles: available.filter { $0 == "wake" }) }
        var shown: Set<String> = []
        if player { shown.formUnion(["play_pause", "previous", "next"]) }
        if volume { shown.formUnion(["volume_up", "volume_down"]) }
        let list = available.filter { !shown.contains($0) }
        let plain = list.filter { !Actions.destructive.contains($0) }
        let first = ["lock", "sleep", "ring"].filter(plain.contains)
        let tiles = Array((first + plain.filter { !first.contains($0) }).prefix(slots))
        return Controls(tiles: tiles, more: plain.filter { !tiles.contains($0) },
                        destructive: list.filter(Actions.destructive.contains))
    }

    /// The device's screen can be controlled from here. The PC lists the action while its own switch is on.
    static func screen(_ d: Device, paired: Bool, reachable: Bool) -> Bool {
        paired && reachable && d.isOnline && listsScreen(d) && Features.isOn("screen")
    }

    private static func listsScreen(_ d: Device) -> Bool { (d.actions ?? []).contains("screen") }

    /// What else a device does from its page.
    enum Link: String, CaseIterable, Identifiable {
        case files, commands, smartHome, audio, microphone, listen, screenshot, remote, look
        var id: String { rawValue }
    }

    /// `keeper`: a paired PC answers that keeps the looks of other devices.
    static func links(_ d: Device, paired: Bool, reachable: Bool, keeper: Bool = false) -> [Link] {
        if !d.isAgent { return keeper ? [.look] : [] }
        guard paired, reachable, d.isOnline else { return [] }
        return Link.allCases.filter { l in
            switch l {
            case .files: return Features.isOn("files")
            case .commands: return Features.isOn("commands") && RunCommands.offered(d.features)
            case .smartHome: return Features.isOn("home") && SmartHome.offered(d.features)
            case .audio: return Features.isOn("media")
            case .microphone, .listen: return Features.isOn("phone-mic")
            case .screenshot: return screen(d, paired: paired, reachable: reachable)
            // The trackpad rides on a screen session.
            case .remote: return Features.isOn("remote") && listsScreen(d)
            case .look: return d.look != nil // a PC from before PROTOCOL 69 has nothing to change
            }
        }
    }
}
