// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// Home is one scrolling page of sections ("blocks"). A look is a named starting arrangement with its own way of
// drawing them; the user can then reorder, hide and restyle each section and pick an accent. All of it is stored as
// one JSON value (UserDefaults `home_layout`) and read here, as plain functions: the same rules, ids and JSON as the
// Android app's HomeLayout.kt. Reading never fails: unknown sections or styles are dropped, missing ones come back
// at their place in the look, a broken value gives the default. Foundation only (Orbit/Core).

/// A section of Home. `styles`: the ways it can be drawn.
enum HomeBlock: String, CaseIterable {
    case header, needs, summary, pc, shortcuts, devices, agents, notes

    var id: String { rawValue }

    var label: String {
        switch self {
        case .header: return "Greeting"
        case .needs: return "Needs you"
        case .summary: return "At a glance"
        case .pc: return "Main PC"
        case .shortcuts: return "Shortcuts"
        case .devices: return "Devices"
        case .agents: return "Agents"
        case .notes: return "Notes"
        }
    }

    var styles: [String] {
        switch self {
        case .header: return [HomeStyle.greeting, HomeStyle.title, HomeStyle.compact]
        case .needs: return [HomeStyle.cards]
        case .summary: return [HomeStyle.tiles, HomeStyle.row]
        case .pc: return [HomeStyle.card, HomeStyle.compact]
        case .shortcuts: return [HomeStyle.chips, HomeStyle.grid, HomeStyle.list]
        case .devices: return [HomeStyle.list, HomeStyle.cards, HomeStyle.rings, HomeStyle.batteries, HomeStyle.line]
        case .agents, .notes: return [HomeStyle.card]
        }
    }

    static func of(_ id: String?) -> HomeBlock? { id.flatMap { HomeBlock(rawValue: $0) } }
}

/// Style ids as stored, and the words on their chips.
enum HomeStyle {
    static let greeting = "greeting"
    static let title = "title"
    static let compact = "compact"
    static let cards = "cards"
    static let tiles = "tiles"
    static let row = "row"
    static let card = "card"
    static let chips = "chips"
    static let grid = "grid"
    static let list = "list"
    static let rings = "rings"
    static let batteries = "batteries"
    static let line = "line"

    static func label(_ style: String) -> String {
        switch style {
        case greeting: return "Large"
        case title: return "Title"
        case compact: return "Compact"
        case cards: return "Cards"
        case tiles: return "Tiles"
        case row: return "Row"
        case card: return "Card"
        case chips: return "Chips"
        case grid: return "Grid"
        case list: return "List"
        case rings: return "Rings"
        case batteries: return "Batteries"
        case line: return "One line"
        default: return style
        }
    }
}

/// How a look draws its sections: filled panels, outlined panels, or flat on the page with hairlines.
enum HomeSurface: Equatable { case filled, outlined, flat }

/// One section's place in an arrangement.
struct BlockSetting: Equatable {
    var block: HomeBlock
    var on: Bool
    var style: String
}

private func b(_ block: HomeBlock, _ style: String, on: Bool = true) -> BlockSetting {
    BlockSetting(block: block, on: on, style: style)
}

/// The six looks. Each sets the order and styles (`blocks`, every section listed, the ones it leaves out with
/// on = false), and how it draws: `surface`, corner `radius` (points), `isCompact` density, and `isBoard` (a
/// two-column board: the glance numbers four across, square shortcut tiles, Agents and Notes side by side).
enum HomeLook: String, CaseIterable {
    case overview, focus, board, console, rings, cards

    var id: String { rawValue }

    var label: String {
        switch self {
        case .overview: return "Overview"
        case .focus: return "Focus"
        case .board: return "Board"
        case .console: return "Console"
        case .rings: return "Rings"
        case .cards: return "Cards"
        }
    }

    var about: String {
        switch self {
        case .overview: return "Status, actions, every device"
        case .focus: return "Only what needs you and your PC"
        case .board: return "Tiles on a two-column board"
        case .console: return "Dense lists, exact numbers"
        case .rings: return "Your devices around Orbithread"
        case .cards: return "A card per device, as before"
        }
    }

    var surface: HomeSurface {
        switch self {
        case .board: return .outlined
        case .console: return .flat
        default: return .filled
        }
    }

    var radius: Int {
        switch self {
        case .overview: return 16
        case .focus: return 24
        case .board, .rings: return 20
        case .console: return 8
        case .cards: return 12
        }
    }

    var isCompact: Bool { self == .console }
    var isBoard: Bool { self == .board }

    var blocks: [BlockSetting] {
        switch self {
        case .overview:
            return [b(.header, HomeStyle.title), b(.summary, HomeStyle.tiles), b(.needs, HomeStyle.cards),
                    b(.pc, HomeStyle.card), b(.shortcuts, HomeStyle.grid), b(.devices, HomeStyle.list),
                    b(.agents, HomeStyle.card), b(.notes, HomeStyle.card)]
        case .focus:
            return [b(.header, HomeStyle.greeting), b(.needs, HomeStyle.cards), b(.pc, HomeStyle.card),
                    b(.shortcuts, HomeStyle.chips), b(.devices, HomeStyle.line),
                    b(.summary, HomeStyle.row, on: false), b(.agents, HomeStyle.card, on: false),
                    b(.notes, HomeStyle.card, on: false)]
        case .board:
            return [b(.header, HomeStyle.title), b(.summary, HomeStyle.tiles), b(.needs, HomeStyle.cards),
                    b(.pc, HomeStyle.card), b(.agents, HomeStyle.card), b(.notes, HomeStyle.card),
                    b(.shortcuts, HomeStyle.grid), b(.devices, HomeStyle.cards)]
        case .console:
            return [b(.header, HomeStyle.compact), b(.summary, HomeStyle.row), b(.needs, HomeStyle.cards),
                    b(.pc, HomeStyle.compact), b(.devices, HomeStyle.list), b(.shortcuts, HomeStyle.list),
                    b(.agents, HomeStyle.card), b(.notes, HomeStyle.card)]
        case .rings:
            return [b(.header, HomeStyle.compact), b(.devices, HomeStyle.rings), b(.needs, HomeStyle.cards),
                    b(.pc, HomeStyle.compact), b(.shortcuts, HomeStyle.chips),
                    b(.summary, HomeStyle.row, on: false), b(.agents, HomeStyle.card, on: false),
                    b(.notes, HomeStyle.card, on: false)]
        case .cards:
            return [b(.header, HomeStyle.greeting), b(.devices, HomeStyle.cards), b(.needs, HomeStyle.cards),
                    b(.pc, HomeStyle.card), b(.shortcuts, HomeStyle.chips), b(.agents, HomeStyle.card),
                    b(.notes, HomeStyle.card), b(.summary, HomeStyle.tiles, on: false)]
        }
    }

    func setting(_ block: HomeBlock) -> BlockSetting {
        blocks.first { $0.block == block } ?? b(block, block.styles[0])
    }

    static func of(_ id: String?) -> HomeLook? { id.flatMap { HomeLook(rawValue: $0) } }
}

/// The accent: online rings, charging, the unread badge and selected things, on dark and light (`dark` / `light`
/// as 0xRRGGBB). The colours that carry meaning (warnings, errors) never change with it.
enum HomeAccent: String, CaseIterable {
    case mint, blue, violet, pink, cyan, mono

    var id: String { rawValue }

    var label: String {
        switch self {
        case .mint: return "Mint"
        case .blue: return "Blue"
        case .violet: return "Violet"
        case .pink: return "Pink"
        case .cyan: return "Cyan"
        case .mono: return "Graphite"
        }
    }

    var dark: UInt32 {
        switch self {
        case .mint: return 0x34D399
        case .blue: return 0x60A5FA
        case .violet: return 0xA78BFA
        case .pink: return 0xF472B6
        case .cyan: return 0x22D3EE
        case .mono: return 0xE4E4E7
        }
    }

    var light: UInt32 {
        switch self {
        case .mint: return 0x059669
        case .blue: return 0x2563EB
        case .violet: return 0x7C3AED
        case .pink: return 0xDB2777
        case .cyan: return 0x0891B2
        case .mono: return 0x3F3F46
        }
    }

    static func of(_ id: String?) -> HomeAccent? { id.flatMap { HomeAccent(rawValue: $0) } }
}

/// What Home shows and how: the `look` it started from, the `accent` and the sections in order.
struct HomeLayout: Equatable {
    var look: HomeLook
    var accent: HomeAccent
    var blocks: [BlockSetting]

    /// Format version of `toJson()`. A newer one is read as far as it is understood.
    static let version = 1
    /// UserDefaults key of the stored layout.
    static let key = "home_layout"
    /// The 4.x / early 5.0 "Home style" value that meant the ring view.
    static let legacyRing = "ring"

    static let `default` = HomeLayout(look: .overview, accent: .mint, blocks: HomeLook.overview.blocks)

    static func of(_ look: HomeLook, accent: HomeAccent = .mint) -> HomeLayout {
        HomeLayout(look: look, accent: accent, blocks: look.blocks)
    }

    func setting(_ block: HomeBlock) -> BlockSetting { blocks.first { $0.block == block } ?? look.setting(block) }
    func on(_ block: HomeBlock) -> Bool { setting(block).on }
    func style(_ block: HomeBlock) -> String { setting(block).style }

    /// The user changed the order, a switch or a style since picking `look` (the accent doesn't count).
    var customised: Bool { blocks != look.blocks }

    /// Starts over from `next`'s arrangement; the accent stays.
    func withLook(_ next: HomeLook) -> HomeLayout { HomeLayout(look: next, accent: accent, blocks: next.blocks) }

    func reset() -> HomeLayout { withLook(look) }

    func withAccent(_ next: HomeAccent) -> HomeLayout {
        var l = self
        l.accent = next
        return l
    }

    /// Turns `block` on or off; the greeting always stays.
    func toggle(_ block: HomeBlock, on: Bool) -> HomeLayout {
        if block == .header { return self }
        var l = self
        l.blocks = blocks.map { $0.block == block ? BlockSetting(block: block, on: on, style: $0.style) : $0 }
        return l
    }

    /// Draws `block` as `style`; a style it doesn't have changes nothing.
    func withStyle(_ block: HomeBlock, _ style: String) -> HomeLayout {
        if !block.styles.contains(style) { return self }
        var l = self
        l.blocks = blocks.map { $0.block == block ? BlockSetting(block: block, on: $0.on, style: style) : $0 }
        return l
    }

    /// Moves `block` by `by` places (Move up = -1); nothing passes the greeting, which stays first.
    func move(_ block: HomeBlock, by: Int) -> HomeLayout {
        guard let from = blocks.firstIndex(where: { $0.block == block }) else { return self }
        return moveTo(from, from + by)
    }

    /// Moves the section at index `from` to index `to` (dragging); index 0 is the greeting's.
    func moveTo(_ from: Int, _ to: Int) -> HomeLayout {
        guard blocks.indices.contains(from), blocks[from].block != .header else { return self }
        let target = min(max(to, 1), blocks.count - 1)
        if target == from { return self }
        var list = blocks
        list.insert(list.remove(at: from), at: target)
        var l = self
        l.blocks = list
        return l
    }

    /// The stored form: `{"v":1,"look":…,"accent":…,"blocks":[{"id":…,"on":…,"style":…},…]}`, keys in this order.
    /// Every id is a fixed lower-case word, so nothing needs escaping.
    func toJson() -> String {
        let items = blocks.map { "{\"id\":\"\($0.block.id)\",\"on\":\($0.on ? "true" : "false"),\"style\":\"\($0.style)\"}" }
        return "{\"v\":\(Self.version),\"look\":\"\(look.id)\",\"accent\":\"\(accent.id)\",\"blocks\":[\(items.joined(separator: ","))]}"
    }

    /// Home's layout from the stored `json`. Nothing stored yet: the Rings look for someone who chose the ring view
    /// before (`legacyStyle` = "ring"), else Overview. Unreadable: the default. Never throws.
    static func read(_ json: String?, legacyStyle: String? = nil) -> HomeLayout {
        guard let json, !json.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return legacyStyle == legacyRing ? of(.rings) : .default
        }
        guard let data = json.data(using: .utf8),
              let value = try? JSONDecoder().decode(JSONValue.self, from: data),
              case .object(let o) = value,
              let look = HomeLook.of(str(o["look"])) else { return .default }
        let accent = HomeAccent.of(str(o["accent"])) ?? .mint
        var stored: [BlockSetting] = []
        if case .array(let items)? = o["blocks"] {
            for e in items {
                guard case .object(let item) = e, let block = HomeBlock.of(str(item["id"])) else { continue }
                if stored.contains(where: { $0.block == block }) { continue } // a later copy is dropped
                let style = str(item["style"]).flatMap { block.styles.contains($0) ? $0 : nil } ?? look.setting(block).style
                var on = look.setting(block).on
                if case .bool(let v)? = item["on"] { on = v }
                stored.append(BlockSetting(block: block, on: on, style: style))
            }
        }
        return HomeLayout(look: look, accent: accent, blocks: normalise(stored, look: look))
    }

    /// Puts `stored` in shape: the greeting first and on, every section once, a missing one right after the section
    /// it follows in `look` (or after the greeting) with the look's switch and style.
    static func normalise(_ stored: [BlockSetting], look: HomeLook) -> [BlockSetting] {
        var header = stored.first { $0.block == .header } ?? look.setting(.header)
        header.on = true
        var list = [header] + stored.filter { $0.block != .header }
        for (i, s) in look.blocks.enumerated() {
            if list.contains(where: { $0.block == s.block }) { continue }
            let before = look.blocks[0..<i].last { prev in list.contains { $0.block == prev.block } }?.block
            var at = 1
            if let before, let p = list.firstIndex(where: { $0.block == before }) { at = p + 1 }
            list.insert(s, at: min(max(at, 1), list.count))
        }
        return list
    }

    /// The rows Home draws for the sections `shown` in order: one section per row, except on a board look, where
    /// Agents and Notes next to each other share a row as half tiles.
    static func rows(_ shown: [HomeBlock], board: Bool) -> [[HomeBlock]] {
        let half: Set<HomeBlock> = [.agents, .notes]
        var out: [[HomeBlock]] = []
        var i = 0
        while i < shown.count {
            let a = shown[i]
            if board, half.contains(a), i + 1 < shown.count, half.contains(shown[i + 1]) {
                out.append([a, shown[i + 1]])
                i += 2
            } else {
                out.append([a])
                i += 1
            }
        }
        return out
    }

    private static func str(_ v: JSONValue?) -> String? {
        if case .string(let s)? = v { return s }
        return nil
    }
}
