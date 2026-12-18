// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit

// How the current look draws Home's sections (HomeLayout, Core/HomeLayout.swift): the panel (filled, outlined or
// flat with hairlines), corners, gaps and row sizes, the accent, and where the layout is stored. The colours are
// iOS's own grouped colours, so light and dark follow the system; the accent is Home's only (rings, charging,
// unread and what is selected), warnings keep orange and red.

/// What a look draws with. Read with `@Environment(\.homeSkin)`.
struct HomeSkin {
    var surface: HomeSurface = .filled
    var compact = false
    var board = false
    /// A section's panel corner.
    var radius: CGFloat = 16
    /// Tiles and buttons inside a section: 4 pt tighter than the panel, so nested corners stay concentric.
    var inner: CGFloat = 12
    /// Space between two sections. Focus leaves the most air, Console the least.
    var gap: CGFloat = 24
    var rowMin: CGFloat = 64
    /// A device ring in a row or card.
    var ring: CGFloat = 44
    /// Padding inside a panel.
    var pad: CGFloat = 16

    init() {}

    init(_ look: HomeLook) {
        surface = look.surface
        compact = look.isCompact
        board = look.isBoard
        radius = CGFloat(look.radius)
        inner = CGFloat(max(look.radius - 4, 6))
        gap = look.isCompact ? 16 : (look == .focus ? 32 : 24)
        rowMin = look.isCompact ? 52 : 64
        ring = look.isCompact ? 36 : 44
        pad = look.isCompact ? 12 : 16
    }
}

private struct HomeSkinKey: EnvironmentKey {
    static let defaultValue = HomeSkin()
}

private struct HomeAccentKey: EnvironmentKey {
    static let defaultValue: Color = HomeAccent.mint.color
}

extension EnvironmentValues {
    var homeSkin: HomeSkin {
        get { self[HomeSkinKey.self] }
        set { self[HomeSkinKey.self] = newValue }
    }

    /// The accent colour of Home (the user's choice in Customise Home).
    var homeAccent: Color {
        get { self[HomeAccentKey.self] }
        set { self[HomeAccentKey.self] = newValue }
    }
}

extension HomeAccent {
    /// The accent for the current appearance: the brighter shade on dark, the deeper one on light.
    var color: Color {
        let d = dark, l = light
        return Color(UIColor(dynamicProvider: { traits in
            HomeInk.rgb(traits.userInterfaceStyle == .dark ? d : l)
        }))
    }
}

/// Home's colours beyond the system's text styles.
enum HomeInk {
    static let page = Color(UIColor.systemGroupedBackground)
    static let surface = Color(UIColor.secondarySystemGroupedBackground)
    static let raised = Color(UIColor.tertiarySystemFill)
    static let line = Color(UIColor.separator)
    static let faint = Color(UIColor.tertiaryLabel)
    /// Text on an accent fill: dark on the bright dark-mode accents, white on the deep light-mode ones.
    static let onAccent = Color(UIColor(dynamicProvider: { $0.userInterfaceStyle == .dark ? .black : .white }))

    static func rgb(_ v: UInt32) -> UIColor {
        UIColor(red: CGFloat((v >> 16) & 0xFF) / 255, green: CGFloat((v >> 8) & 0xFF) / 255,
                blue: CGFloat(v & 0xFF) / 255, alpha: 1)
    }
}

/// Reads and writes Home's layout (UserDefaults `home_layout`, the same JSON as on Android).
enum HomePrefs {
    /// The 4.x / early 5.0 Settings → Home view value ("simple" or "rings"), read once to pick the first look.
    static let legacyKey = "homeStyle"

    static func read(_ json: String) -> HomeLayout {
        let rings = UserDefaults.standard.string(forKey: legacyKey) == "rings"
        return HomeLayout.read(json.isEmpty ? nil : json, legacyStyle: rings ? HomeLayout.legacyRing : nil)
    }

    /// The JSON to store for `layout`; the old setting goes with the first write.
    static func write(_ layout: HomeLayout) -> String {
        UserDefaults.standard.removeObject(forKey: legacyKey)
        return layout.toJson()
    }

    /// Settings → Home look: "Overview · Mint", "Overview (changed) · Mint".
    static func summary(_ l: HomeLayout) -> String {
        "\(l.look.label)\(l.customised ? " (changed)" : "") · \(l.accent.label)"
    }
}

/// A section's panel in the current look: a filled surface, a 1 pt outline, or (flat) hairlines above and below.
struct HomePanel: ViewModifier {
    @Environment(\.homeSkin) private var skin

    @ViewBuilder func body(content: Content) -> some View {
        switch skin.surface {
        case .filled:
            content.background(HomeInk.surface, in: RoundedRectangle(cornerRadius: skin.radius, style: .continuous))
        case .outlined:
            content.overlay(RoundedRectangle(cornerRadius: skin.radius, style: .continuous).stroke(HomeInk.line, lineWidth: 1))
        case .flat:
            content
                .overlay(alignment: .top) { HomeInk.line.frame(height: 1) }
                .overlay(alignment: .bottom) { HomeInk.line.frame(height: 1) }
        }
    }
}

/// A tile inside a section (glance numbers, shortcut tiles, device cards): filled looks fill it, the others outline it.
struct HomeTile: ViewModifier {
    @Environment(\.homeSkin) private var skin

    @ViewBuilder func body(content: Content) -> some View {
        if skin.surface == .filled {
            content.background(HomeInk.surface, in: RoundedRectangle(cornerRadius: skin.inner, style: .continuous))
        } else {
            content.overlay(RoundedRectangle(cornerRadius: skin.inner, style: .continuous).stroke(HomeInk.line, lineWidth: 1))
        }
    }
}

extension View {
    func homePanel() -> some View { modifier(HomePanel()) }
    func homeTile() -> some View { modifier(HomeTile()) }

    /// Fades and lifts in the part at `order` of Home's opening (40 ms apart), once per app start, never with
    /// Reduce Motion (`play` false).
    func settleIn(_ play: Bool, _ order: Int) -> some View { modifier(SettleIn(play: play, order: order)) }
}

struct SettleIn: ViewModifier {
    let play: Bool
    let order: Int
    @State private var shown = false

    func body(content: Content) -> some View {
        let visible = shown || !play
        return content
            .opacity(visible ? 1 : 0)
            .offset(y: visible ? 0 : 12)
            .onAppear {
                guard play, !shown else { return }
                withAnimation(.spring(response: 0.45, dampingFraction: 0.9).delay(Double(order) * 0.04)) { shown = true }
            }
    }
}

/// The hairline between two rows of a panel, from `inset` to the edge.
struct RowLine: View {
    var inset: CGFloat = 0

    var body: some View {
        HomeInk.line.frame(height: 1).padding(.leading, inset)
    }
}

/// A section: its title row (a heading for VoiceOver; `meta` a number or a word after it; `action` a way to where
/// it leads) over the content, with the page's 16 pt side margin unless `edgeToEdge`.
struct HomeSection<Content: View>: View {
    let title: String
    var meta: String? = nil
    var action: String? = nil
    var onAction: (() -> Void)? = nil
    var edgeToEdge = false
    @ViewBuilder let content: () -> Content
    @Environment(\.homeSkin) private var skin

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                HStack(spacing: 8) {
                    Text(title)
                        .font(skin.compact ? .subheadline.weight(.medium) : .headline)
                        .foregroundStyle(skin.compact ? Color.secondary : Color.primary)
                        .lineLimit(1)
                    if let meta {
                        Text(meta).font(.subheadline.monospacedDigit()).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
                .accessibilityElement(children: .combine)
                .accessibilityAddTraits(.isHeader)
                Spacer(minLength: 0)
                if let action, let onAction {
                    Button(action: onAction) {
                        HStack(spacing: 2) {
                            Text(action).font(.subheadline)
                            Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(HomeInk.faint)
                        }
                        .foregroundStyle(.secondary)
                        .frame(minHeight: 44)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.leading, 20)
            .padding(.trailing, 16)
            .frame(minHeight: skin.compact ? 40 : 44)
            content()
                .padding(.horizontal, edgeToEdge ? 0 : 16)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// A ring without an icon: `fraction` filled in `color` over a faint track (the glance numbers, the devices line).
struct ArcRing: View {
    let fraction: Double
    let color: Color
    var size: CGFloat = 28

    var body: some View {
        ZStack {
            Circle().stroke(HomeInk.line, lineWidth: 3)
            Circle()
                .trim(from: 0, to: CGFloat(min(max(fraction, 0), 1)))
                .stroke(color, style: StrokeStyle(lineWidth: 3, lineCap: .round))
                .rotationEffect(.degrees(-90))
        }
        .padding(1.5)
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

/// A thin battery bar (`level` 0–100) in `color` on the line colour.
struct BatteryBar: View {
    let level: Int
    let color: Color
    var width: CGFloat = 40

    var body: some View {
        ZStack(alignment: .leading) {
            Capsule().fill(HomeInk.line)
            Capsule().fill(color).frame(width: max(width * CGFloat(min(max(level, 0), 100)) / 100, width * 0.03))
        }
        .frame(width: width, height: 4)
        .accessibilityHidden(true)
    }
}
