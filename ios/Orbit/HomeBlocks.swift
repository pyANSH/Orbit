// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// Home's sections other than the devices (HomeTop.swift): the greeting in its three styles, "Needs you", "At a
// glance", the main PC, shortcuts, agents and notes, the half tiles of the Board look and the pinned player. Each
// draws itself the way the current look says (HomeSkin).

// MARK: greeting

/// The page's first section in its `style`: "greeting" (big, the status line and, when something needs you, a second
/// line unless that section follows at once), "title" (smaller, with the date and a status pill) or "compact" (one
/// line). The status leads to the devices it talks about (`onStatus`).
struct HomeHeader: View {
    let style: String
    let greeting: String
    let status: HomeGlance.Status
    let needs: Int
    let needsBelow: Bool
    let play: Bool
    let onStatus: (() -> Void)?
    let onNeeds: () -> Void
    @Environment(\.homeAccent) private var accent

    var body: some View {
        if style == HomeStyle.title {
            VStack(alignment: .leading, spacing: 0) {
                Text(greeting).font(.title2.weight(.semibold)).accessibilityAddTraits(.isHeader)
                    .settleIn(play, 0)
                Text(Date().formatted(.dateTime.weekday(.wide).day().month(.wide)))
                    .font(.subheadline).foregroundStyle(.secondary)
                    .settleIn(play, 0)
                statusPill.padding(.top, 12).settleIn(play, 1)
            }
            .padding(.leading, 20)
            .padding(.trailing, 16)
            .padding(.top, 4)
        } else if style == HomeStyle.compact {
            line(status.text, action: onStatus, hint: "Show devices", lead: greeting) { dot }
                .padding(.horizontal, 12)
                .settleIn(play, 0)
        } else {
            VStack(alignment: .leading, spacing: 2) {
                Text(greeting).font(.largeTitle.weight(.bold)).accessibilityAddTraits(.isHeader)
                    .padding(.horizontal, 8)
                    .settleIn(play, 0)
                line(status.text, action: onStatus, hint: "Show devices", lead: nil) { dot }
                    .settleIn(play, 1)
                // Not when "Needs you" comes right after: it would say the same thing twice.
                if !needsBelow, let text = HomeGlance.needsYou(needs) {
                    line(text, action: onNeeds, hint: "Show what needs you", lead: nil) {
                        Image(systemName: "exclamationmark.circle").font(.footnote).foregroundStyle(.orange)
                    }
                    .settleIn(play, 2)
                }
            }
            .padding(.horizontal, 12)
            .padding(.top, 8)
        }
    }

    private var tone: Color {
        switch status.tone {
        case .good: return accent
        case .warn: return .orange
        case .quiet: return .secondary
        }
    }

    private var dot: some View { Circle().fill(tone).frame(width: 8, height: 8) }

    /// The status as one pill: dot, text, chevron when it leads somewhere.
    private var statusPill: some View {
        Button { onStatus?() } label: {
            HStack(spacing: 8) {
                dot
                Text(status.text).font(.subheadline.weight(.medium)).foregroundStyle(.primary).lineLimit(2)
                if onStatus != nil {
                    Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(HomeInk.faint)
                }
            }
            .padding(.leading, 12)
            .padding(.trailing, onStatus != nil ? 10 : 14)
            .frame(minHeight: 36)
            .background(HomeInk.raised, in: Capsule())
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .disabled(onStatus == nil)
        .accessibilityHint(onStatus != nil ? "Show devices" : "")
    }

    /// One tappable line: a mark (dot or icon), the text and a chevron. `lead`: the compact greeting before it.
    private func line<Mark: View>(_ text: String, action: (() -> Void)?, hint: String, lead: String?,
                                  @ViewBuilder mark: () -> Mark) -> some View {
        Button { action?() } label: {
            HStack(spacing: 6) {
                if let lead {
                    Text(lead).font(.headline).foregroundStyle(.primary).lineLimit(1)
                        .accessibilityAddTraits(.isHeader)
                        .padding(.trailing, 4)
                }
                mark().frame(width: 16, height: 16)
                Text(text).font(.subheadline).foregroundStyle(.secondary).lineLimit(2).multilineTextAlignment(.leading)
                if action != nil {
                    Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(HomeInk.faint)
                }
            }
            .padding(.horizontal, 8)
            .frame(minHeight: 40)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(action == nil)
        .accessibilityHint(action != nil ? hint : "")
    }
}

// MARK: needs you

/// One "Needs you" item in words, and the one button that deals with it.
struct NeedItem: Identifiable {
    var id: String
    var icon: String
    var title: String
    var text: String
    var action: String
    var warn: Bool
    var run: () -> Void
}

/// "Needs you": one card per item, or on the Board look two tiles per row (one with large text).
struct NeedsList: View {
    let items: [NeedItem]
    @Environment(\.homeSkin) private var skin
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        if skin.board && typeSize < .xxxLarge {
            let rows = stride(from: 0, to: items.count, by: 2).map { Array(items[$0..<min($0 + 2, items.count)]) }
            VStack(spacing: 8) {
                ForEach(rows, id: \.first?.id) { row in
                    HStack(alignment: .top, spacing: 8) {
                        ForEach(row) { NeedTile(item: $0) }
                        if row.count == 1 { Color.clear.frame(maxWidth: .infinity, maxHeight: 1) }
                    }
                    .fixedSize(horizontal: false, vertical: true)
                }
            }
        } else {
            VStack(spacing: 8) {
                ForEach(items) { NeedCard(item: $0) }
            }
        }
    }
}

struct NeedCard: View {
    let item: NeedItem
    @Environment(\.homeSkin) private var skin
    @Environment(\.homeAccent) private var accent

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: item.icon).font(.body).foregroundStyle(item.warn ? Color.orange : accent)
                .frame(width: 22).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(item.title).font(.subheadline.weight(.semibold))
                if !item.text.isEmpty {
                    Text(item.text).font(.footnote).foregroundStyle(.secondary).lineLimit(2)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            Button(item.action, action: item.run)
                .font(.subheadline.weight(.medium))
                .buttonStyle(.bordered)
                .buttonBorderShape(.capsule)
                .tint(item.warn ? .orange : .primary)
        }
        .padding(.leading, skin.pad)
        .padding(.trailing, 10)
        .padding(.vertical, skin.compact ? 8 : 12)
        .homePanel()
    }
}

/// A "Needs you" item as a tile: mark, what happened, the button at the bottom.
struct NeedTile: View {
    let item: NeedItem
    @Environment(\.homeAccent) private var accent

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 2) {
                Image(systemName: item.icon).font(.body).foregroundStyle(item.warn ? Color.orange : accent)
                    .padding(.bottom, 8)
                    .accessibilityHidden(true)
                Text(item.title).font(.subheadline.weight(.semibold)).lineLimit(3)
                if !item.text.isEmpty {
                    Text(item.text).font(.footnote).foregroundStyle(.secondary).lineLimit(2)
                }
            }
            .accessibilityElement(children: .combine)
            Spacer(minLength: 8)
            Button(item.action, action: item.run)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(item.warn ? Color.orange : Color.primary)
                .buttonStyle(.borderless)
                .frame(minHeight: 44)
        }
        .padding(.leading, 14)
        .padding(.trailing, 8)
        .padding(.top, 14)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .homeTile()
    }
}

// MARK: at a glance

/// One number of "At a glance": `value` over `caption`, a ring or a symbol, a tap goes to what it counts.
struct GlanceCell: Identifiable {
    var id: String
    var value: String
    var caption: String
    var description: String
    var color: Color
    var onTap: (() -> Void)?
    var ring: Double? = nil
    var ringColor: Color = .secondary
    var symbol: String? = nil
    var symbolColor: Color = .secondary
}

/// "At a glance" as tiles (2 × 2, or four small tiles across on the Board look) or as one row of four numbers.
struct GlanceView: View {
    let cells: [GlanceCell]
    let row: Bool
    @Environment(\.homeSkin) private var skin
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        if row {
            let across = typeSize >= .xxxLarge ? 2 : 4
            let rows = stride(from: 0, to: cells.count, by: across).map { Array(cells[$0..<min($0 + across, cells.count)]) }
            VStack(spacing: 0) {
                ForEach(Array(rows.enumerated()), id: \.offset) { r, cs in
                    if r > 0 { RowLine() }
                    HStack(spacing: 0) {
                        ForEach(Array(cs.enumerated()), id: \.element.id) { i, c in
                            if i > 0 { HomeInk.line.frame(width: 1).padding(.vertical, 10) }
                            Button { c.onTap?() } label: {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(c.caption).font(.caption2).foregroundStyle(.secondary).lineLimit(1)
                                    Text(c.value).font(.headline.monospacedDigit()).foregroundStyle(c.color).lineLimit(1)
                                }
                                .padding(.horizontal, 12)
                                .padding(.vertical, 10)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .disabled(c.onTap == nil)
                            .accessibilityElement(children: .ignore)
                            .accessibilityLabel(c.description)
                        }
                    }
                    .fixedSize(horizontal: false, vertical: true)
                }
            }
            .homePanel()
        } else {
            let small = skin.board && typeSize < .xxxLarge
            let across = small ? 4 : 2
            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: across), spacing: 8) {
                ForEach(cells) { c in GlanceTile(cell: c, small: small) }
            }
        }
    }
}

struct GlanceTile: View {
    let cell: GlanceCell
    let small: Bool

    var body: some View {
        Button { cell.onTap?() } label: {
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(cell.value)
                        .font((small ? Font.headline : Font.title2.weight(.semibold)).monospacedDigit())
                        .foregroundStyle(cell.color)
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                    Text(cell.caption).font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                if !small {
                    if let ring = cell.ring {
                        ArcRing(fraction: ring, color: cell.ringColor)
                    } else if let symbol = cell.symbol {
                        Image(systemName: symbol).font(.body).foregroundStyle(cell.symbolColor).accessibilityHidden(true)
                    }
                }
            }
            .padding(small ? 10 : 14)
            .homeTile()
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(cell.onTap == nil)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(cell.description)
    }
}

// MARK: main PC

/// The main PC: ring, name, how it's connected, and its most used actions as big buttons (offline: Wake and Retry).
struct PcCard: View {
    @EnvironmentObject var store: Store
    let device: Device
    let cb: HomeCallbacks
    @Environment(\.homeSkin) private var skin
    @Environment(\.homeAccent) private var accent
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        let d = device
        let actions = HomeGlance.heroActions(store.actions(for: d), online: d.isOnline)
        let count = actions.count + (d.isOnline ? 0 : 1)
        VStack(spacing: 0) {
            Button { cb.open(d) } label: {
                HStack(spacing: 14) {
                    BatteryRing(device: d, size: 64, badge: HomeGlance.badge(d))
                    VStack(alignment: .leading, spacing: 2) {
                        Text(d.name).font(.title3.weight(.semibold)).foregroundStyle(d.isOnline ? .primary : .secondary).lineLimit(1)
                        PcMeta(device: d)
                    }
                    Spacer(minLength: 4)
                    if let level = HomeGlance.level(d) {
                        Text("\(level)%").font(.caption.weight(.medium).monospacedDigit())
                            .foregroundStyle(!d.isOnline ? HomeInk.faint : (HomeGlance.charging(d) ? accent : batteryTint(level, normal: .secondary)))
                    }
                    Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(HomeInk.faint)
                }
                .padding(.leading, skin.pad)
                .padding(.trailing, 12)
                .padding(.top, 16)
                .padding(.bottom, 12)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(HomeGlance.describe(d))
            .accessibilityValue(store.isPaired(d) ? SetupFile.count(of: d)?.text ?? "" : "")
            .accessibilityHint("Opens \(d.name)")
            if count > 0 {
                let perRow = typeSize.isAccessibilitySize ? 2 : count
                LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: perRow), spacing: 8) {
                    ForEach(actions, id: \.self) { a in
                        let label = Actions.label(a, custom: d.customActions)
                        PcButton(label: label, icon: Actions.icons[a] ?? "bolt.fill",
                                 busy: store.busy.contains("\(d.id)/\(a)")) { cb.act(d, a) }
                            .accessibilityLabel("\(label) \(d.name)")
                    }
                    if !d.isOnline {
                        PcButton(label: store.refreshing ? "Trying…" : "Retry", icon: "arrow.clockwise", busy: store.refreshing,
                                 action: cb.refresh)
                            .accessibilityLabel("Check again whether \(d.name) is online")
                    }
                }
                .padding(.horizontal, 12)
                .padding(.bottom, 12)
            }
        }
        .homePanel()
    }
}

/// The main PC's second line: a power action about to run (orange), else how it's connected.
struct PcMeta: View {
    @EnvironmentObject var store: Store
    let device: Device

    var body: some View {
        if device.isOnline, let p = device.pending, !p.action.isEmpty {
            Text(HomeGlance.pendingVerb(p.action) + (IDs.parseDate(p.at).map { " " + $0.formatted(date: .omitted, time: .shortened) } ?? ""))
                .font(.footnote.monospacedDigit()).foregroundStyle(.orange).lineLimit(2)
        } else {
            Text(DeviceRow.meta(device, store: store)).font(.footnote.monospacedDigit()).foregroundStyle(.secondary).lineLimit(2)
        }
    }
}

/// A big square-ish action: icon over a label, the label wraps to two lines with large text.
struct PcButton: View {
    let label: String
    let icon: String
    let busy: Bool
    let action: () -> Void
    @Environment(\.homeSkin) private var skin

    var body: some View {
        Button(action: action) {
            VStack(spacing: 6) {
                Group {
                    if busy { ProgressView() } else { Image(systemName: icon).font(.title3) }
                }
                .frame(height: 24)
                Text(label).font(.caption.weight(.medium)).lineLimit(2).multilineTextAlignment(.center)
            }
            .padding(.horizontal, 4)
            .padding(.vertical, 12)
            .frame(maxWidth: .infinity, minHeight: 76)
            .background(HomeInk.raised, in: RoundedRectangle(cornerRadius: skin.inner, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(busy)
    }
}

/// The main PC on one row: ring, name and line, up to three actions as icons (offline: Wake and a refresh that spins
/// while it checks). Tap opens it.
struct PcRow: View {
    @EnvironmentObject var store: Store
    let device: Device
    let cb: HomeCallbacks
    @Environment(\.homeSkin) private var skin

    var body: some View {
        let d = device
        let actions = Array(HomeGlance.heroActions(store.actions(for: d), online: d.isOnline).prefix(3))
        HStack(spacing: 0) {
            Button { cb.open(d) } label: {
                HStack(spacing: 12) {
                    BatteryRing(device: d, size: skin.ring, badge: HomeGlance.badge(d))
                    VStack(alignment: .leading, spacing: 2) {
                        Text(d.name).font(.subheadline.weight(.semibold)).foregroundStyle(d.isOnline ? .primary : .secondary).lineLimit(1)
                        PcMeta(device: d).lineLimit(1)
                    }
                    Spacer(minLength: 4)
                }
                .padding(.leading, skin.pad)
                .padding(.vertical, 8)
                .frame(minHeight: skin.rowMin)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(HomeGlance.describe(d))
            .accessibilityValue(store.isPaired(d) ? SetupFile.count(of: d)?.text ?? "" : "")
            .accessibilityHint("Opens \(d.name)")
            ForEach(actions, id: \.self) { a in
                let label = Actions.label(a, custom: d.customActions)
                Button { cb.act(d, a) } label: {
                    Group {
                        if store.busy.contains("\(d.id)/\(a)") { ProgressView() } else { Image(systemName: Actions.icons[a] ?? "bolt.fill") }
                    }
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(label) \(d.name)")
            }
            if !d.isOnline {
                Button(action: cb.refresh) {
                    Group {
                        if store.refreshing { ProgressView() } else { Image(systemName: "arrow.clockwise") }
                    }
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(store.refreshing)
                .accessibilityLabel("Check again whether \(d.name) is online")
            }
        }
        .padding(.trailing, 4)
        .homePanel()
    }
}

// MARK: shortcuts

/// The PCs' scenes as chips (one scrolling row), tiles or a list. A scene that powers something off asks first
/// (HomeView).
struct ShortcutsView: View {
    let scenes: [SceneItem]
    let style: String
    let run: (SceneItem) -> Void
    @Environment(\.homeSkin) private var skin
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        if style == HomeStyle.grid {
            let cols = typeSize.isAccessibilitySize ? 2 : (typeSize <= .xLarge ? 4 : 3)
            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: cols), spacing: 8) {
                ForEach(scenes) { s in
                    Button { run(s) } label: {
                        VStack(spacing: 6) {
                            Image(systemName: "sparkles.rectangle.stack").font(.title3)
                            Text(s.scene.name).font(.caption.weight(.medium)).lineLimit(2).multilineTextAlignment(.center)
                        }
                        .padding(6)
                        .frame(maxWidth: .infinity, minHeight: 86)
                        .aspectRatio(skin.board ? 1 : nil, contentMode: .fit)
                        .homeTile()
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityHint(steps(s))
                }
            }
        } else if style == HomeStyle.list {
            VStack(spacing: 0) {
                ForEach(Array(scenes.enumerated()), id: \.element.id) { i, s in
                    if i > 0 { RowLine(inset: skin.pad + 34) }
                    Button { run(s) } label: {
                        HStack(spacing: 12) {
                            Image(systemName: "sparkles.rectangle.stack").frame(width: 22).foregroundStyle(.secondary)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(s.scene.name).font(.subheadline.weight(.semibold)).lineLimit(1)
                                Text(steps(s)).font(.caption).foregroundStyle(.secondary)
                            }
                            Spacer(minLength: 0)
                        }
                        .padding(.horizontal, skin.pad)
                        .frame(minHeight: skin.compact ? 48 : 56)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
            }
            .homePanel()
        } else {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(scenes) { s in
                        Button { run(s) } label: {
                            Label(s.scene.name, systemImage: "sparkles.rectangle.stack")
                                .font(.subheadline.weight(.medium))
                                .padding(.horizontal, 14)
                                .frame(minHeight: 44)
                                .background(HomeInk.raised, in: Capsule())
                                .contentShape(Capsule())
                        }
                        .buttonStyle(.plain)
                        .accessibilityHint(steps(s))
                    }
                }
                .padding(.horizontal, 16)
            }
        }
    }

    private func steps(_ s: SceneItem) -> String {
        s.scene.steps.count == 1 ? "Scene · 1 step" : "Scene · \(s.scene.steps.count) steps"
    }
}

// MARK: agents and notes

/// The two newest agent messages, each opening itself.
struct AgentsPanel: View {
    let items: [AgentItem]
    let open: (AgentItem) -> Void
    @Environment(\.homeSkin) private var skin
    @Environment(\.homeAccent) private var accent

    var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(items.prefix(2).enumerated()), id: \.element.id) { i, item in
                if i > 0 { RowLine(inset: skin.pad + 32) }
                Button { open(item) } label: {
                    HStack(spacing: 12) {
                        Image(systemName: item.msg.isOpen ? "questionmark.circle" : "sparkles")
                            .foregroundStyle(item.msg.isOpen ? Color.orange : (Self.unread(item) ? accent : Color.secondary))
                            .frame(width: 20)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(Self.title(item)).font(.subheadline.weight(.semibold)).lineLimit(1)
                            Text(Self.meta(item)).font(.caption.monospacedDigit()).foregroundStyle(.secondary).lineLimit(1)
                        }
                        Spacer(minLength: 0)
                        if Self.unread(item) {
                            Circle().fill(accent).frame(width: 8, height: 8).accessibilityLabel("Unread")
                        }
                    }
                    .padding(.horizontal, skin.pad)
                    .padding(.vertical, 8)
                    .frame(minHeight: skin.rowMin)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityHint("Open message")
            }
        }
        .homePanel()
    }

    /// A message the PC has not marked as read (older PCs say nothing: read).
    static func unread(_ item: AgentItem) -> Bool { item.msg.read == false }

    static func kind(_ m: AgentMsg) -> String {
        switch m.kind {
        case "question": return "Question"
        case "report": return "Report"
        default: return (m.urgent ?? false) ? "Urgent alert" : "Alert"
        }
    }

    static func title(_ item: AgentItem) -> String {
        if let t = item.msg.title, !t.isEmpty { return t }
        if let b = item.msg.body?.split(separator: "\n").first, !b.isEmpty { return String(b) }
        return kind(item.msg)
    }

    static func meta(_ item: AgentItem) -> String {
        var parts = [kind(item.msg), item.agentName]
        if let d = IDs.parseDate(item.msg.created) {
            parts.append(d.formatted(.relative(presentation: .named, unitsStyle: .abbreviated)))
        }
        return parts.filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

/// Notes live on the PCs, so Home doesn't read them (that would ask a PC every time Home opens): one row that opens
/// Notes.
struct NotesPanel: View {
    let open: () -> Void
    @Environment(\.homeSkin) private var skin

    var body: some View {
        Button(action: open) {
            HStack(spacing: 14) {
                Image(systemName: "note.text").foregroundStyle(.secondary).frame(width: 20)
                Text("Open Notes").font(.subheadline.weight(.semibold))
                Spacer(minLength: 0)
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(HomeInk.faint)
            }
            .padding(.horizontal, skin.pad)
            .frame(minHeight: skin.rowMin)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .homePanel()
    }
}

/// Meetings (MEET): one row with Notes that opens the meetings a PC recorded. Only while Home offers it.
struct MeetingsPanel: View {
    let open: () -> Void
    @Environment(\.homeSkin) private var skin

    var body: some View {
        Button(action: open) {
            HStack(spacing: 14) {
                Image(systemName: "person.2").foregroundStyle(.secondary).frame(width: 20)
                VStack(alignment: .leading, spacing: 1) {
                    Text("Meetings").font(.subheadline.weight(.semibold))
                    Text("Your meetings’ notes, from your PCs").font(.caption).foregroundStyle(.secondary).lineLimit(1)
                }
                Spacer(minLength: 0)
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(HomeInk.faint)
            }
            .padding(.horizontal, skin.pad)
            .frame(minHeight: skin.rowMin)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .homePanel()
        .accessibilityHint("Open Meetings")
    }
}

/// A half-width tile (Board: Agents and Notes side by side): symbol, count, title, one line; tap goes there.
struct HalfTile: View {
    let icon: String
    let title: String
    let line: String
    let count: String?
    let tint: Color
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 2) {
                HStack {
                    Image(systemName: icon).font(.body).foregroundStyle(tint)
                    Spacer(minLength: 0)
                    if let count { Text(count).font(.headline.monospacedDigit()) }
                }
                .padding(.bottom, 14)
                Text(title).font(.subheadline.weight(.semibold)).lineLimit(1)
                Text(line).font(.footnote).foregroundStyle(.secondary).lineLimit(2)
            }
            .padding(14)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .homeTile()
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityHint("Open \(title)")
    }
}

// MARK: player

/// What a paired PC is playing, pinned above the bottom edge: previous, play / pause, next. The name opens the PC
/// (its page has the volume).
struct MiniPlayer: View {
    @EnvironmentObject var store: Store
    let device: Device
    let open: () -> Void

    var body: some View {
        if let m = device.media {
            HStack(spacing: 4) {
                Button(action: open) {
                    HStack(spacing: 10) {
                        Image(systemName: "music.note").frame(width: 28, height: 28)
                            .background(HomeInk.raised, in: Circle())
                        VStack(alignment: .leading, spacing: 0) {
                            Text(m.line.isEmpty ? "Playing" : m.line).font(.subheadline.weight(.semibold)).lineLimit(1)
                            Text(device.name).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                        }
                        Spacer(minLength: 0)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityHint("Opens \(device.name)")
                Button { Task { await store.media("previous", on: device) } } label: {
                    Image(systemName: "backward.fill").frame(width: 40, height: 44)
                }
                .disabled(m.canPrev == false)
                .accessibilityLabel("Previous")
                Button { Task { await store.media("play_pause", on: device) } } label: {
                    Image(systemName: m.isPlaying ? "pause.fill" : "play.fill").font(.title3).frame(width: 40, height: 44)
                }
                .accessibilityLabel(m.isPlaying ? "Pause" : "Play")
                Button { Task { await store.media("next", on: device) } } label: {
                    Image(systemName: "forward.fill").frame(width: 40, height: 44)
                }
                .disabled(m.canNext == false)
                .accessibilityLabel("Next")
            }
            .buttonStyle(.borderless)
            .foregroundStyle(.primary)
            .padding(.leading, 10)
            .padding(.trailing, 6)
            .padding(.vertical, 6)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
            .padding(.horizontal, 12)
            .padding(.bottom, 4)
        }
    }
}
