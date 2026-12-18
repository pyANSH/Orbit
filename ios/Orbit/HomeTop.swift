// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// Home's devices section in the style chosen in Customise Home: a list, cards, rings around Orbit, batteries or one
// line. The choices are in Core/HomeGlance.swift. A tap opens a device, a hold shows its actions (a context menu).
// Motion is gentle (the battery arcs draw in, the orbit turns slowly) and stops when iOS asks for reduced motion.

/// Where a tap on a device goes: its page (DevicePage).
struct DeviceRoute: Hashable {
    var id: String
}

/// What Home's sections ask of the page: open a device, run one of its actions (destructive ones are confirmed
/// first), go to a section or a screen.
struct HomeCallbacks {
    var open: (Device) -> Void
    var act: (Device, String) -> Void
    var go: (HomeRoute) -> Void
    var scrollTo: (HomeBlock) -> Void
    var refresh: () -> Void
    var pair: () -> Void
    var runScene: (SceneItem) -> Void
    /// What this iPhone may run on a device (Store.actions), for its hold menu.
    var actions: (Device) -> [String]
}

/// Screens Home opens besides a device's page.
enum HomeRoute: Hashable {
    case agents
    case agent(AgentItem)
    case notes
    /// Meetings (MEET): the meetings a PC recorded, read from Orbit Notes.
    case meetings
}

/// A device's icon inside its battery ring: the level as an arc (a full thin ring without a battery, dashed when
/// offline), a bolt while charging and a count of what needs you.
struct BatteryRing: View {
    let device: Device
    let size: CGFloat
    var badge = 0
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.homeAccent) private var accent
    @State private var shown: Double = 0

    var body: some View {
        let ring = HomeGlance.ring(device)
        let line = max(3, size * 0.07)
        ZStack {
            if ring.tone == .offline && ring.thin {
                Circle().stroke(Color.secondary.opacity(0.5), style: StrokeStyle(lineWidth: 1.5, dash: [3, 4]))
            } else {
                Circle().stroke(tint(ring.tone).opacity(0.16), lineWidth: line)
                Circle()
                    .trim(from: 0, to: CGFloat(shown))
                    .stroke(tint(ring.tone), style: StrokeStyle(lineWidth: ring.thin ? line / 2 : line, lineCap: .round))
                    .rotationEffect(.degrees(-90))
            }
            Image(systemName: DeviceRow.icon(device.kind))
                .font(.system(size: size * 0.34))
                .foregroundStyle(HomeGlance.here(device) ? .primary : .secondary)
        }
        .padding(line / 2)
        .frame(width: size, height: size)
        .overlay(alignment: .bottomTrailing) {
            if HomeGlance.charging(device) {
                Image(systemName: "bolt.fill")
                    .font(.system(size: max(9, size * 0.18), weight: .bold))
                    .foregroundStyle(HomeInk.onAccent)
                    .padding(max(3, size * 0.06))
                    .background(Circle().fill(accent))
                    .offset(x: size * 0.04, y: size * 0.04)
            }
        }
        .overlay(alignment: .topTrailing) {
            if badge > 0 {
                Text("\(badge)")
                    .font(.system(size: max(9, size * 0.2), weight: .bold).monospacedDigit())
                    .foregroundStyle(.black)
                    .frame(minWidth: max(14, size * 0.3), minHeight: max(14, size * 0.3))
                    .background(Circle().fill(Color.orange))
                    .offset(x: size * 0.04, y: -size * 0.04)
            }
        }
        .onAppear { draw(ring.fraction, first: true) }
        .onChange(of: ring.fraction) { _, new in draw(new, first: false) }
        .accessibilityHidden(true)
    }

    private func draw(_ to: Double, first: Bool) {
        guard !reduceMotion else { shown = to; return }
        withAnimation(first ? .spring(response: 0.9, dampingFraction: 0.85).delay(0.12) : .easeInOut(duration: 0.5)) {
            shown = to
        }
    }

    func tint(_ t: HomeGlance.RingTone) -> Color {
        switch t {
        case .live: return accent
        case .warn: return .orange
        case .bad: return .red
        case .offline: return .secondary
        }
    }
}

/// A device's actions on a hold (the iPhone's way of Android's radial menu): open it, then what it can run.
struct DeviceMenu: View {
    let device: Device
    let cb: HomeCallbacks

    var body: some View {
        Button { cb.open(device) } label: { Label("Open \(device.name)", systemImage: "arrow.up.forward.app") }
        ForEach(cb.actions(device), id: \.self) { a in
            Button(role: Actions.destructive.contains(a) ? .destructive : nil) { cb.act(device, a) } label: {
                Label(Actions.label(a, custom: device.customActions), systemImage: Actions.icons[a] ?? "bolt.fill")
            }
        }
    }
}

/// The colour of a battery number: red at or under 15 %, orange at or under 30 %, else `normal`.
func batteryTint(_ level: Int?, normal: Color) -> Color {
    guard let level else { return normal }
    if level <= HomeGlance.lowBattery { return .red }
    if level <= HomeGlance.warnBattery { return .orange }
    return normal
}

// MARK: the section

/// The devices section in `style`. `listed`: the list, batteries and one line (without the main PC when its own
/// section shows it); `top`: the cards and the rings (every device, accessories last).
struct HomeDevices: View {
    @EnvironmentObject var store: Store
    let style: String
    let listed: [Device]
    let top: [Device]
    let loading: Bool
    let play: Bool
    let cb: HomeCallbacks
    @AppStorage("homeHoldHint") private var tipClosed = false
    @State private var open = false

    var body: some View {
        let all = store.devices.filter { !($0.hidden ?? false) }
        let title = style == HomeStyle.list && listed.count != all.count ? "Other devices" : "Devices"
        let wide = style == HomeStyle.cards || style == HomeStyle.rings
        let count = wide ? top.count : listed.count
        let empty = wide ? top.isEmpty : listed.isEmpty
        VStack(alignment: .leading, spacing: 8) {
            HomeSection(title: title, meta: count > 0 && !loading ? "\(count)" : nil) {
                if loading {
                    SkeletonRows(count: style == HomeStyle.line ? 1 : 3)
                } else if empty {
                    HomeNotice(text: "No devices to show yet. Pair a PC or add a device.", action: "Add", onAction: cb.pair)
                } else if style == HomeStyle.cards {
                    DeviceCards(devices: top, play: play, cb: cb)
                } else if style == HomeStyle.rings {
                    DeviceRings(devices: top, play: play, cb: cb)
                } else if style == HomeStyle.batteries {
                    DeviceBatteries(devices: listed, cb: cb)
                } else if style == HomeStyle.line {
                    VStack(spacing: 8) {
                        DevicesLine(devices: listed, open: open) { withAnimation(.easeInOut(duration: 0.2)) { open.toggle() } }
                        if open { DeviceList(devices: listed, cb: cb) }
                    }
                } else {
                    DeviceList(devices: listed, cb: cb)
                }
            }
            if !tipClosed && !loading && !top.isEmpty && (style != HomeStyle.line || open) {
                HoldTip { tipClosed = true }
                    .padding(.horizontal, 16)
            }
        }
    }
}

/// The one-time tip under the devices.
struct HoldTip: View {
    let close: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "questionmark.circle").foregroundStyle(.secondary).accessibilityHidden(true)
            Text("Tap a device to open it. Hold it for quick actions.")
                .font(.footnote).foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .leading)
            Button(action: close) {
                Image(systemName: "xmark").font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Hide tip")
        }
        .padding(.leading, 14)
        .background(HomeInk.surface, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
}

/// A short notice in a panel with one button ("No devices to show yet …" / "Add").
struct HomeNotice: View {
    let text: String
    let action: String
    let onAction: () -> Void
    @Environment(\.homeSkin) private var skin

    var body: some View {
        HStack(spacing: 12) {
            Text(text).font(.subheadline).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading)
            Button(action: onAction) { Label(action, systemImage: "plus") }
                .buttonStyle(.bordered)
                .buttonBorderShape(.capsule)
        }
        .padding(skin.pad)
        .homePanel()
    }
}

/// Static placeholder rows while the first refresh runs (no shimmer loop).
struct SkeletonRows: View {
    let count: Int
    @Environment(\.homeSkin) private var skin

    var body: some View {
        VStack(spacing: 0) {
            ForEach(0..<count, id: \.self) { i in
                if i > 0 { RowLine(inset: skin.pad + skin.ring + 12) }
                HStack(spacing: 12) {
                    Circle().stroke(Color.secondary.opacity(0.4), style: StrokeStyle(lineWidth: 1.5, dash: [3, 4]))
                        .frame(width: skin.ring, height: skin.ring)
                    VStack(alignment: .leading, spacing: 6) {
                        Capsule().fill(HomeInk.raised).frame(width: 96, height: 12)
                        Capsule().fill(HomeInk.raised).frame(width: 64, height: 10)
                    }
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, skin.pad)
                .frame(minHeight: skin.rowMin)
            }
        }
        .homePanel()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Checking your devices…")
    }
}

// MARK: list

/// Every device in `devices` as one row, in a panel.
struct DeviceList: View {
    let devices: [Device]
    let cb: HomeCallbacks
    @Environment(\.homeSkin) private var skin

    var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(devices.enumerated()), id: \.element.id) { i, d in
                if i > 0 { RowLine(inset: skin.pad + skin.ring + 14) }
                HomeDeviceRow(device: d, cb: cb)
            }
        }
        .homePanel()
    }
}

/// One line of the devices list: ring, name and line, the battery as a number over a short bar, its main action.
/// Tap opens it, a hold shows its actions.
struct HomeDeviceRow: View {
    @EnvironmentObject var store: Store
    let device: Device
    let cb: HomeCallbacks
    @Environment(\.homeSkin) private var skin
    @Environment(\.homeAccent) private var accent

    var body: some View {
        let d = device
        let here = HomeGlance.here(d)
        let primary = d.primary.flatMap { p in store.actions(for: d).contains(p) ? p : nil }
        HStack(spacing: 0) {
            Button { cb.open(d) } label: {
                HStack(spacing: 14) {
                    BatteryRing(device: d, size: skin.ring, badge: HomeGlance.badge(d))
                    VStack(alignment: .leading, spacing: 2) {
                        Text(d.name).font(.subheadline.weight(.semibold)).foregroundStyle(here ? .primary : .secondary).lineLimit(1)
                        Text(DeviceRow.meta(d, store: store)).font(.caption.monospacedDigit()).foregroundStyle(.secondary).lineLimit(1)
                    }
                    Spacer(minLength: 8)
                    if let level = HomeGlance.level(d) {
                        let color = !here ? HomeInk.faint : (HomeGlance.charging(d) ? accent : batteryTint(level, normal: .primary))
                        VStack(alignment: .trailing, spacing: 4) {
                            Text("\(level)%").font(.caption.weight(.medium).monospacedDigit()).foregroundStyle(color)
                            BatteryBar(level: level, color: !here ? Color.secondary : (color == .primary ? accent : color))
                        }
                    }
                }
                .padding(.leading, skin.pad)
                .padding(.vertical, 8)
                .frame(minHeight: skin.rowMin + 8)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(HomeGlance.describe(d))
            .accessibilityValue(store.isPaired(d) ? SetupFile.count(of: d)?.text ?? "" : "")
            .accessibilityHint("Opens \(d.name)")
            if let primary {
                Button { cb.act(d, primary) } label: {
                    Group {
                        if store.busy.contains("\(d.id)/\(primary)") {
                            ProgressView()
                        } else {
                            Image(systemName: Actions.icons[primary] ?? "bolt.fill")
                        }
                    }
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(Actions.label(primary, custom: d.customActions)) \(d.name)")
            } else {
                Spacer().frame(width: 12)
            }
        }
        .padding(.trailing, 4)
        .contextMenu { DeviceMenu(device: d, cb: cb) }
    }
}

// MARK: cards

/// One card per device (ring, name, one short line), two per row (one with large text or a single device), "+N
/// more" past `HomeGlance.topMax` (tap: all of them).
struct DeviceCards: View {
    let devices: [Device]
    let play: Bool
    let cb: HomeCallbacks
    @State private var all = false
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.homeSkin) private var skin

    var body: some View {
        let ov = all ? HomeGlance.Overflow(shown: devices.count, more: 0) : HomeGlance.overflow(devices.count)
        let cols = typeSize >= .xxxLarge || devices.count == 1 ? 1 : 2
        let columns = Array(repeating: GridItem(.flexible(), spacing: 8), count: cols)
        LazyVGrid(columns: columns, spacing: 8) {
            ForEach(Array(devices.prefix(ov.shown).enumerated()), id: \.element.id) { i, d in
                DeviceCard(device: d, cb: cb)
                    .settleIn(play, i)
            }
            if ov.more > 0 {
                Button { withAnimation(.easeInOut(duration: 0.2)) { all = true } } label: {
                    Text("+\(ov.more) more")
                        .font(.subheadline.weight(.semibold))
                        .frame(maxWidth: .infinity, minHeight: skin.rowMin)
                        .background(HomeInk.raised, in: RoundedRectangle(cornerRadius: skin.inner, style: .continuous))
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(ov.more) more devices")
                .accessibilityHint("Shows all devices")
            }
        }
    }
}

struct DeviceCard: View {
    let device: Device
    let cb: HomeCallbacks
    @Environment(\.homeSkin) private var skin
    @Environment(\.homeAccent) private var accent

    var body: some View {
        let d = device
        Button { cb.open(d) } label: {
            HStack(spacing: 12) {
                BatteryRing(device: d, size: skin.ring, badge: HomeGlance.badge(d))
                VStack(alignment: .leading, spacing: 2) {
                    Text(d.name).font(.subheadline.weight(.semibold)).foregroundStyle(HomeGlance.here(d) ? .primary : .secondary).lineLimit(1)
                    Text(HomeGlance.line(d)).font(.caption.monospacedDigit()).foregroundStyle(lineColor).lineLimit(1)
                }
                Spacer(minLength: 0)
            }
            .padding(.leading, 10)
            .padding(.trailing, 12)
            .padding(.vertical, 10)
            .frame(maxWidth: .infinity, minHeight: skin.rowMin, alignment: .leading)
            .homeTile()
            .contentShape(RoundedRectangle(cornerRadius: skin.inner, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(HomeGlance.describe(d))
        .accessibilityHint("Opens \(d.name)")
        .contextMenu { DeviceMenu(device: d, cb: cb) }
    }

    private var lineColor: Color {
        let d = device
        if d.isOnline, !(d.pending?.action ?? "").isEmpty { return .orange }
        if !HomeGlance.here(d) { return HomeInk.faint }
        if HomeGlance.charging(d) { return accent }
        return batteryTint(HomeGlance.level(d), normal: .secondary)
    }
}

// MARK: rings

/// The rings style: Orbit in the middle (a ring of how many devices are online), the devices evenly around it from
/// 12 o'clock clockwise. With accessibility text sizes, or when they don't fit, the cards instead. Past the ring's
/// room a "+N" bubble lists the rest under it.
struct DeviceRings: View {
    @EnvironmentObject var store: Store
    let devices: [Device]
    let play: Bool
    let cb: HomeCallbacks
    /// Where the list of the devices the ring has no room for starts, while it is open.
    @State private var restFrom: Int?
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        if typeSize.isAccessibilitySize {
            DeviceCards(devices: devices, play: play, cb: cb)
        } else {
            let main = HomeGlance.main(store.devices)
            VStack(spacing: 8) {
                RingsView(devices: devices,
                          centre: HomeGlance.centre(store.devices, noPCs: store.agents.isEmpty, loading: store.refreshing),
                          online: main.isEmpty ? 0 : Double(main.filter(\.isOnline).count) / Double(main.count),
                          cb: cb,
                          more: { shown in withAnimation(.easeInOut(duration: 0.2)) { restFrom = restFrom == nil ? shown : nil } })
                    .frame(maxWidth: 420)
                    .frame(maxWidth: .infinity)
                if let restFrom, restFrom < devices.count {
                    DeviceList(devices: Array(devices.dropFirst(restFrom)), cb: cb)
                }
            }
        }
    }
}

/// The devices as bubbles on a slowly turning orbit around the online count.
struct RingsView: View {
    let devices: [Device]
    let centre: String
    let online: Double
    let cb: HomeCallbacks
    /// The "+N" bubble: shows or hides the devices from this index on.
    let more: (Int) -> Void
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.homeAccent) private var accent
    @State private var turn = false

    var body: some View {
        GeometryReader { geo in
            let side = min(geo.size.width, geo.size.height)
            let size = Double(side) - 32
            let ov = HomeGlance.ringOverflow(devices.count, size: size)
            let g = HomeGlance.geometry(size: size, slots: ov.slots)
            let pts = HomeGlance.ringPoints(ov.slots)
            let c = CGPoint(x: geo.size.width / 2, y: geo.size.height / 2)
            let r = CGFloat(g.radius)
            ZStack {
                Circle()
                    .stroke(Color.secondary.opacity(0.18), style: StrokeStyle(lineWidth: 1, dash: [2, 7]))
                    .frame(width: r * 2, height: r * 2)
                    .rotationEffect(.degrees(turn ? 360 : 0))
                    .position(c)
                    .accessibilityHidden(true)
                centreView(CGFloat(g.centre))
                    .position(c)
                ForEach(0..<ov.shown, id: \.self) { i in
                    bubble(devices[i], size: CGFloat(g.bubble))
                        .position(x: c.x + CGFloat(pts[i].x) * r, y: c.y + CGFloat(pts[i].y) * r)
                }
                if ov.more > 0, let last = pts.last {
                    moreBubble(ov.more, from: ov.shown, size: CGFloat(g.bubble))
                        .position(x: c.x + CGFloat(last.x) * r, y: c.y + CGFloat(last.y) * r)
                }
            }
        }
        .aspectRatio(1, contentMode: .fit)
        .onAppear {
            guard !reduceMotion else { return }
            withAnimation(.linear(duration: 120).repeatForever(autoreverses: false)) { turn = true }
        }
        .onChange(of: reduceMotion) { _, reduce in
            if reduce { withAnimation(nil) { turn = false } }
        }
    }

    private func centreView(_ d: CGFloat) -> some View {
        ZStack {
            Circle().fill(HomeInk.surface)
            Circle().stroke(accent.opacity(0.16), lineWidth: 6).padding(3)
            Circle()
                .trim(from: 0, to: CGFloat(online))
                .stroke(accent, style: StrokeStyle(lineWidth: 6, lineCap: .round))
                .rotationEffect(.degrees(-90))
                .padding(3)
                .animation(reduceMotion ? nil : .easeInOut(duration: 0.6), value: online)
            VStack(spacing: 8) {
                Image(systemName: "circle.circle").font(.title2).foregroundStyle(.secondary)
                Text(centre)
                    .font(.headline.monospacedDigit())
                    .multilineTextAlignment(.center)
                    .minimumScaleFactor(0.7)
                    .padding(.horizontal, 12)
            }
        }
        .frame(width: d, height: d)
        .accessibilityElement(children: .combine)
    }

    private func bubble(_ d: Device, size: CGFloat) -> some View {
        Button { cb.open(d) } label: {
            VStack(spacing: 2) {
                BatteryRing(device: d, size: size, badge: HomeGlance.badge(d))
                Text(d.name)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(HomeGlance.here(d) ? .primary : .secondary)
                    .lineLimit(1)
                    .frame(width: size + 24, height: CGFloat(HomeGlance.label))
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(HomeGlance.describe(d))
        .accessibilityHint("Opens \(d.name)")
        .contextMenu { DeviceMenu(device: d, cb: cb) }
    }

    private func moreBubble(_ n: Int, from: Int, size: CGFloat) -> some View {
        Button { more(from) } label: {
            VStack(spacing: 2) {
                Text("+\(n)")
                    .font(.headline.monospacedDigit())
                    .frame(width: size, height: size)
                    .background(Circle().fill(HomeInk.raised))
                Color.clear.frame(height: CGFloat(HomeGlance.label))
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(n) more devices")
        .accessibilityHint("Shows all devices")
    }
}

// MARK: batteries

/// A bar per device that reports a battery, lowest first; the rest are counted on one line under them.
struct DeviceBatteries: View {
    let devices: [Device]
    let cb: HomeCallbacks
    @Environment(\.homeSkin) private var skin

    var body: some View {
        let list = HomeGlance.byBattery(devices)
        let without = devices.count - list.count
        VStack(spacing: 0) {
            ForEach(Array(list.enumerated()), id: \.element.id) { i, d in
                if i > 0 { RowLine(inset: skin.pad) }
                BatteryLine(device: d, cb: cb)
            }
            if without > 0 {
                if !list.isEmpty { RowLine() }
                Text(without == 1 ? "1 device without a battery" : "\(without) devices without a battery")
                    .font(.footnote).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, skin.pad)
                    .padding(.vertical, 12)
            }
        }
        .homePanel()
    }
}

struct BatteryLine: View {
    let device: Device
    let cb: HomeCallbacks
    @Environment(\.homeSkin) private var skin
    @Environment(\.homeAccent) private var accent

    var body: some View {
        let d = device
        let here = HomeGlance.here(d)
        let level = HomeGlance.level(d) ?? 0
        let charging = HomeGlance.charging(d)
        let color: Color = !here ? .secondary : (charging ? accent : batteryTint(level, normal: accent))
        Button { cb.open(d) } label: {
            HStack(spacing: 12) {
                Text(d.name).font(.subheadline.weight(.semibold)).foregroundStyle(here ? .primary : .secondary).lineLimit(1)
                    .frame(width: 110, alignment: .leading)
                GeometryReader { geo in
                    BatteryBar(level: level, color: color, width: geo.size.width)
                        .frame(maxHeight: .infinity)
                }
                .frame(height: 12)
                HStack(spacing: 2) {
                    if charging { Image(systemName: "bolt.fill").font(.caption2).foregroundStyle(accent) }
                    Text(here ? "\(level)%" : "Offline")
                        .font(.caption.weight(.medium).monospacedDigit())
                        .foregroundStyle(!here ? HomeInk.faint : (charging ? accent : batteryTint(level, normal: .primary)))
                        .lineLimit(1)
                }
                .frame(width: 56, alignment: .trailing)
            }
            .padding(.horizontal, skin.pad)
            .frame(minHeight: skin.compact ? 44 : 52)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(HomeGlance.describe(d))
        .accessibilityHint("Opens \(d.name)")
        .contextMenu { DeviceMenu(device: d, cb: cb) }
    }
}

// MARK: one line

/// "6 devices · Buds at 12%" with a ring of how many are online; tap shows them all (`open` under it).
struct DevicesLine: View {
    let devices: [Device]
    let open: Bool
    let toggle: () -> Void
    @Environment(\.homeSkin) private var skin
    @Environment(\.homeAccent) private var accent

    var body: some View {
        let main = devices.filter { !$0.isAccessory }
        let online = main.filter(\.isOnline).count
        Button(action: toggle) {
            HStack(spacing: 12) {
                ArcRing(fraction: main.isEmpty ? 1 : max(Double(online) / Double(main.count), 0.02),
                        color: online > 0 ? accent : .secondary)
                Text(HomeGlance.devicesLine(devices))
                    .font(.subheadline.monospacedDigit())
                    .lineLimit(2)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Image(systemName: "chevron.down")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(HomeInk.faint)
                    .rotationEffect(.degrees(open ? 180 : 0))
            }
            .padding(.leading, skin.pad)
            .padding(.trailing, 12)
            .frame(minHeight: skin.rowMin)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .homePanel()
        .accessibilityHint(open ? "Hide devices" : "Show devices")
    }
}
