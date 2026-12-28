// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// The parts every tab is made of: a panel of rows, the line between two rows, a section's heading, a row's label and
// the square action button.

enum Metrics {
    /// The page's side margin.
    static let margin: CGFloat = 16
    static let panelRadius: CGFloat = 20
    /// Tiles inside a panel or a sheet.
    static let tileRadius: CGFloat = 16
    /// Between two panels, and between a heading and its panel.
    static let gap: CGFloat = 12
    static let rowIcon: CGFloat = 32
}

/// What a panel sits on: the page, or a glass sheet.
enum PanelGround {
    case page, glass

    var panel: Color { self == .page ? Palette.surface : Palette.onGlass }
    var tile: Color { self == .page ? Palette.raised : Palette.onGlass }
    var action: Color { self == .page ? Palette.action : Palette.onGlass }
}

extension EnvironmentValues {
    /// Set to `.glass` on the content of a glass sheet; panels and tiles inside follow.
    @Entry var panelGround: PanelGround = .page
}

/// A group of rows, or one piece of content, on a solid rounded surface.
struct Panel<Content: View>: View {
    @Environment(\.panelGround) private var ground
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 0) { content }
            .frame(maxWidth: .infinity, alignment: .leading)
            .card(ground.panel, edge: ground == .page)
    }
}

extension View {
    /// The surface of a card, with its faint edge.
    func card(_ fill: Color = Palette.surface, radius: CGFloat = Metrics.panelRadius, edge: Bool = true) -> some View {
        background(fill, in: .rect(cornerRadius: radius))
            .overlay {
                if edge { RoundedRectangle(cornerRadius: radius).strokeBorder(Palette.edge).allowsHitTesting(false) }
            }
    }
}

/// Rows with a line between each two.
struct PanelRows<Item: Identifiable, Row: View>: View {
    let items: [Item]
    @ViewBuilder var row: (Item) -> Row

    var body: some View {
        ForEach(items) { item in
            if item.id != items.first?.id { RowDivider() }
            row(item)
        }
    }
}

/// The line between two rows, starting where their text does.
struct RowDivider: View {
    var body: some View {
        Rectangle().fill(Palette.line).frame(height: 0.5).padding(.leading, Metrics.margin + Metrics.rowIcon + 12)
    }
}

/// A section's title, with an optional button at its end.
struct SectionHeading<Trailing: View>: View {
    let title: String
    @ViewBuilder var trailing: Trailing

    init(_ title: String, @ViewBuilder trailing: () -> Trailing = { EmptyView() }) {
        self.title = title
        self.trailing = trailing()
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline) {
            Text(title).font(.title3.weight(.semibold)).accessibilityAddTraits(.isHeader)
            Spacer(minLength: 8)
            trailing
        }
        .padding(.horizontal, 4)
        .padding(.top, 12)
    }
}

/// A row's icon, title and second line. The row's own button or badge goes in `trailing`.
struct RowLabel<Trailing: View>: View {
    let icon: String
    let title: String
    var detail: String?
    var emphasised: Bool
    @ViewBuilder var trailing: Trailing

    init(_ title: String, icon: String, detail: String? = nil, emphasised: Bool = false,
         @ViewBuilder trailing: () -> Trailing = { EmptyView() }) {
        self.title = title
        self.icon = icon
        self.detail = detail
        self.emphasised = emphasised
        self.trailing = trailing()
    }

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: icon).font(.title3).frame(width: Metrics.rowIcon).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).fontWeight(emphasised ? .semibold : .regular)
                if let detail, !detail.isEmpty { Text(detail).font(.subheadline).foregroundStyle(Palette.muted) }
            }
            .multilineTextAlignment(.leading)
            Spacer(minLength: 8)
            trailing
        }
        .padding(.horizontal, Metrics.margin)
        .padding(.vertical, 12)
        .frame(minHeight: 52)
        .contentShape(.rect)
    }
}

/// The mark at the end of a row that opens something.
struct RowChevron: View {
    var body: some View {
        Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary).accessibilityHidden(true)
    }
}

/// The face of an action button: a tile with its icon, and its name under it. Also a Menu's label.
struct ActionTileFace: View {
    @Environment(\.panelGround) private var ground
    @Environment(\.isEnabled) private var enabled
    let label: String
    let icon: String
    var busy = false

    var body: some View {
        VStack(spacing: 6) {
            Group {
                if busy { ProgressView() } else { Image(systemName: icon).font(.title3) }
            }
            .frame(maxWidth: .infinity, minHeight: 56)
            .background(ground.action, in: .rect(cornerRadius: Metrics.tileRadius))
            .overlay { RoundedRectangle(cornerRadius: Metrics.tileRadius).strokeBorder(Palette.actionEdge) }
            Text(label).font(.footnote.weight(.medium)).lineLimit(2).multilineTextAlignment(.center)
        }
        .opacity(enabled ? 1 : 0.5)
        .contentShape(.rect)
    }
}

/// One of a row of equal action buttons.
struct ActionTile: View {
    let label: String
    let icon: String
    var busy = false
    let run: () -> Void

    var body: some View {
        Button(action: run) { ActionTileFace(label: label, icon: icon, busy: busy) }
            .buttonStyle(.plain)
            .disabled(busy)
            .accessibilityLabel(label)
    }
}

/// A tab's scrolling page of panels.
struct PanelPage<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Metrics.gap) { content }
                .padding(.horizontal, Metrics.margin)
                .padding(.vertical, 8)
        }
        .background(Palette.page)
    }
}

/// A row of equal tiles; with large text two in a row, so their names stay readable.
struct TileGrid<Content: View>: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    let count: Int
    @ViewBuilder var content: Content

    var body: some View {
        let perRow = typeSize.isAccessibilitySize ? min(count, 2) : count
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8, alignment: .top), count: max(perRow, 1)), spacing: 12) {
            content
        }
    }
}

/// A small button on a panel. It looks 36 pt high and takes touches over 44.
struct PillButtonStyle: ButtonStyle {
    @Environment(\.panelGround) private var ground

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.subheadline.weight(.medium))
            .foregroundStyle(configuration.role == .destructive ? Palette.danger : Palette.text)
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
            .frame(minWidth: 72, minHeight: 36)
            .background(ground.tile, in: .capsule)
            .opacity(configuration.isPressed ? 0.6 : 1)
            .padding(.vertical, 4)
            .contentShape(.rect)
    }
}
