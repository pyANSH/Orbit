// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Accessories inside a panel: the connected ones side by side, each with its drawing, and the others behind one row.
struct AccessoryShelfView: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let devices: [Device]
    @State private var showsAway = false

    var body: some View {
        let shelf = AccessoryShelf(devices)
        if typeSize.isAccessibilitySize {
            PanelRows(items: (shelf.here + shelf.away).map(\.device)) { DeviceListRow(device: $0) }
        } else {
            group(shelf.here)
            if !shelf.here.isEmpty && !shelf.away.isEmpty { Rectangle().fill(Palette.line).frame(height: 0.5).padding(.horizontal, Metrics.margin) }
            if shelf.away.count > 1 {
                away(shelf.away)
                if showsAway { group(shelf.away) }
            } else {
                group(shelf.away)
            }
        }
    }

    /// One alone is a row: it would look lost in a grid.
    @ViewBuilder private func group(_ items: [AccessoryShelf.Item]) -> some View {
        if items.count == 1 {
            DeviceListRow(device: items[0].device)
        } else if !items.isEmpty {
            let perRow = items.count == 2 || items.count == 4 ? 2 : 3
            Columns(count: perRow, rowSpacing: 16) {
                ForEach(items) { AccessoryTile(item: $0) }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 16)
        }
    }

    private func away(_ items: [AccessoryShelf.Item]) -> some View {
        Button {
            withAnimation(reduceMotion ? nil : .snappy(duration: 0.25)) { showsAway.toggle() }
        } label: {
            HStack(spacing: 10) {
                Text("\(items.count) not connected").foregroundStyle(Palette.muted).layoutPriority(1)
                Spacer(minLength: 8)
                if !showsAway {
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 8) {
                            ForEach(items.prefix(4)) { AccessoryPicture(device: $0.device).frame(width: 28) }
                        }
                        EmptyView()
                    }
                }
                Image(systemName: "chevron.down").font(.footnote.weight(.semibold)).foregroundStyle(Palette.muted)
                    .rotationEffect(.degrees(showsAway ? 180 : 0))
            }
            .padding(.horizontal, Metrics.margin)
            .frame(minHeight: 52)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(items.count) accessories not connected")
        .accessibilityValue(showsAway ? "Shown" : "Hidden")
    }
}

/// One accessory: a tap opens its page, a hold shows its actions.
private struct AccessoryTile: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let item: AccessoryShelf.Item
    @State private var asking: AskedAction?

    var body: some View {
        let d = item.device
        let actions = store.actions(for: d)
        Button { router.pushDevice(d.id) } label: {
            VStack(spacing: 4) {
                AccessoryPicture(device: d).frame(width: 72).padding(.bottom, 4)
                Text(item.name).font(.subheadline).lineLimit(2)
                    .foregroundStyle(DeviceStatus.here(d) ? Palette.text : Palette.muted)
                if let battery = DeviceStateLine.battery(d) { battery.font(.footnote) }
            }
            .multilineTextAlignment(.center)
            .padding(.vertical, 4)
            .frame(maxWidth: .infinity)
            .contentShape(.rect(cornerRadius: Metrics.tileRadius))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(store.spoken(d))
        .accessibilityHint("Opens its page")
        .contextMenu {
            ActionMenuItems(device: d, plain: actions.filter { !Actions.destructive.contains($0) },
                            destructive: actions.filter(Actions.destructive.contains), asking: $asking)
        }
        .asksFirst($asking)
    }
}
