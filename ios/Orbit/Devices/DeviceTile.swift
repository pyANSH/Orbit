// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// A PC, phone or tablet in the grid: a tap opens its page, a hold shows its actions, and Lock or Wake has a button.
struct DeviceTile: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let device: Device
    @State private var asking: AskedAction?

    var body: some View {
        let d = device
        let actions = store.actions(for: d)
        let quick = DeviceOffer.row(actions, online: d.isOnline, reachable: store.reachable(d))
        Button { router.pushDevice(d.id) } label: {
            VStack(alignment: .leading, spacing: 12) {
                DevicePicture(device: d)
                VStack(alignment: .leading, spacing: 2) {
                    Text(d.name).fontWeight(.semibold).foregroundStyle(DeviceStatus.here(d) ? Palette.text : Palette.muted)
                    DeviceStateLine(device: d).padding(.trailing, quick == nil ? 0 : 36)
                }
                .multilineTextAlignment(.leading)
                Spacer(minLength: 0)
            }
            .padding(14)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background { WallpaperGlow(device: d).clipShape(.rect(cornerRadius: Metrics.panelRadius)) }
            .card()
            .contentShape(.rect(cornerRadius: Metrics.panelRadius))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(store.spoken(d))
        .accessibilityHint("Opens its page")
        .overlay(alignment: .bottomTrailing) {
            if let quick {
                Button { store.start(quick, on: d, asking: $asking) } label: {
                    Group {
                        if store.isBusy(quick, on: d) { ProgressView() } else { Image(systemName: Actions.symbol(quick)).font(.subheadline.weight(.semibold)) }
                    }
                    .frame(width: 36, height: 36)
                    .background(Palette.onGlass, in: .circle)
                    .frame(width: 44, height: 44)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .disabled(store.isBusy(quick, on: d))
                .accessibilityLabel("\(Actions.label(quick)) \(d.name)")
                .padding(8)
            }
        }
        .contextMenu {
            ActionMenuItems(device: d, plain: actions.filter { !Actions.destructive.contains($0) },
                            destructive: actions.filter(Actions.destructive.contains), asking: $asking)
        }
        .asksFirst($asking)
    }
}

/// The devices that aren't the main PC: those with a picture as tiles, two in a row, the others in rows, then the
/// accessories of all of them.
struct DeviceGrid: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    let groups: [DeviceArrangement.Group]

    var body: some View {
        let (tiles, rows) = splitDevices()
        let accessories = groups.flatMap(\.accessories)
        if !tiles.isEmpty {
            Columns(count: typeSize.isAccessibilitySize ? 1 : 2, spacing: Metrics.gap, rowSpacing: Metrics.gap) {
                ForEach(tiles) { DeviceTile(device: $0) }
            }
        }
        if !rows.isEmpty { Panel { PanelRows(items: rows) { DeviceListRow(device: $0) } } }
        if !accessories.isEmpty { Panel { AccessoryShelfView(devices: accessories) } }
    }

    /// Preserve arrangement order without comparing every device to every tile, including its media.
    private func splitDevices() -> ([Device], [Device]) {
        var tiles: [Device] = [], rows: [Device] = []
        for group in groups {
            let device = group.device
            if DeviceForm.of(kind: device.kind, look: nil) != nil { tiles.append(device) }
            else { rows.append(device) }
        }
        return (tiles, rows)
    }
}
