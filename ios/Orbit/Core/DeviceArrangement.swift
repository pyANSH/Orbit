// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// How the Devices tab is arranged on this iPhone: the main PC, the devices' order, and what is hidden. Stored as one
/// JSON value; reading never fails, a broken value gives the arrangement nobody changed.
struct DeviceArrangement: Codable, Equatable {
    /// The PC in the large panel; nil: the first one that is on.
    var main: String?
    /// Every device seen so far, in the order they are shown. An offline device moves to the end of the PCs' own list,
    /// and this is what keeps its place.
    private(set) var order: [String] = []
    var hidden: Set<String> = []
    var hiddenScenes: Set<String> = []
    var showsScenes = true

    init() {}

    init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        main = try? c.decodeIfPresent(String.self, forKey: .main)
        order = (try? c.decodeIfPresent([String].self, forKey: .order)) ?? []
        hidden = (try? c.decodeIfPresent(Set<String>.self, forKey: .hidden)) ?? []
        hiddenScenes = (try? c.decodeIfPresent(Set<String>.self, forKey: .hiddenScenes)) ?? []
        showsScenes = (try? c.decodeIfPresent(Bool.self, forKey: .showsScenes)) ?? true
    }

    // MARK: what is shown

    /// A device and the accessories that belong to it.
    struct Group: Identifiable, Equatable {
        var device: Device
        var accessories: [Device] = []
        var id: String { device.id }
    }

    /// Every device a PC doesn't hide, in order, each with its accessories: what can be arranged. An accessory whose
    /// device isn't in the list stands on its own.
    func groups(_ devices: [Device]) -> [Group] {
        let known = devices.filter { !($0.hidden ?? false) }
        let owners = Set(known.filter { !$0.isAccessory }.map(\.id))
        let own = known.filter { !$0.isAccessory || !owners.contains($0.parentId ?? "") }
        let place = Dictionary(order.enumerated().map { ($1, $0) }, uniquingKeysWith: { a, _ in a })
        let sorted = own.enumerated().sorted { a, b in
            (place[a.element.id] ?? order.count + a.offset) < (place[b.element.id] ?? order.count + b.offset)
        }
        return sorted.map { _, d in
            Group(device: d, accessories: d.isAccessory ? [] : known.filter { $0.isAccessory && $0.parentId == d.id })
        }
    }

    /// `groups` without what is hidden here. Hiding a device hides its accessories.
    func visible(_ devices: [Device]) -> [Group] {
        groups(devices).filter { !hidden.contains($0.id) }.map { g in
            Group(device: g.device, accessories: g.accessories.filter { !hidden.contains($0.id) })
        }
    }

    /// The main PC and the rest. Without a choice, or while the chosen one is gone, the main PC is the first that is
    /// on, else the first; PCs this iPhone is paired with go before the others, which it can only wake.
    func split(_ devices: [Device], paired: Set<String>) -> (main: Group?, others: [Group]) {
        let all = visible(devices)
        let pcs = all.filter { $0.device.isAgent && !$0.device.isAccessory }
        let mine = pcs.filter { paired.contains($0.id) }
        let pool = mine.isEmpty ? pcs : mine
        let top = pcs.first { $0.id == main } ?? pool.first { $0.device.isOnline } ?? pool.first
        return (top, all.filter { $0.id != top?.id })
    }

    func scenes<S>(_ all: [S], id: (S) -> String) -> [S] {
        showsScenes ? all.filter { !hiddenScenes.contains(id($0)) } : []
    }

    // MARK: changes

    /// Gives devices seen for the first time their place, at the end.
    mutating func note(_ devices: [Device]) {
        for g in groups(devices) where !order.contains(g.id) { order.append(g.id) }
    }

    mutating func setHidden(_ id: String, _ hide: Bool) {
        if hide { hidden.insert(id) } else { hidden.remove(id) }
        if hide && main == id { main = nil }
    }

    /// Choosing a hidden PC as the main one shows it again.
    mutating func setMain(_ id: String?) {
        main = id
        if let id { hidden.remove(id) }
    }

    /// Moves rows of the list on screen, `shown`. Devices that aren't on it keep their place.
    mutating func move(_ shown: [String], from: IndexSet, to: Int) {
        for id in shown where !order.contains(id) { order.append(id) }
        let moved = from.sorted().compactMap { shown.indices.contains($0) ? shown[$0] : nil }
        var next = shown.enumerated().filter { !from.contains($0.offset) }.map(\.element)
        next.insert(contentsOf: moved, at: min(max(to - from.filter { $0 < to }.count, 0), next.count))
        let slots = order.indices.filter { shown.contains(order[$0]) }
        for (slot, id) in zip(slots, next) { order[slot] = id }
    }

    // MARK: storage

    static let key = "deviceArrangement"
    /// Home before the tabs: its sections as JSON (Android still has it), an older style value, and a closed tip.
    static let oldLayoutKey = "home_layout"
    static let oldKeys = [oldLayoutKey, "homeStyle", "homeHoldHint"]

    /// The stored arrangement. The first time, what the old Home said that still means something, and then the old
    /// values are gone.
    static func load(from defaults: UserDefaults) -> DeviceArrangement {
        defer { oldKeys.forEach(defaults.removeObject) }
        if let data = defaults.data(forKey: key) {
            return (try? JSONDecoder().decode(DeviceArrangement.self, from: data)) ?? DeviceArrangement()
        }
        let first = migrated(fromHomeLayout: defaults.string(forKey: oldLayoutKey))
        first.save(to: defaults)
        return first
    }

    func save(to defaults: UserDefaults) {
        defaults.set(try? JSONEncoder().encode(self), forKey: Self.key)
    }

    /// Scenes stay hidden for someone who had turned the old Home's Shortcuts section off. The rest of that layout
    /// (looks, styles, accents) has nothing to move to.
    static func migrated(fromHomeLayout json: String?) -> DeviceArrangement {
        var a = DeviceArrangement()
        guard let data = json?.data(using: .utf8), case .object(let layout)? = try? JSONDecoder().decode(JSONValue.self, from: data),
              case .array(let blocks)? = layout["blocks"] else { return a }
        for case .object(let block) in blocks where block["id"] == .string("shortcuts") {
            if block["on"] == .bool(false) { a.showsScenes = false }
            break // the old reader took the first of two as well
        }
        return a
    }
}
