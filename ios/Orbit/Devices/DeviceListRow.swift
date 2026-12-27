// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// A device on one row: a tap opens its page, a hold shows its actions, and Lock or Wake has a button.
struct DeviceListRow: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    @Environment(\.dynamicTypeSize) private var typeSize
    let device: Device
    @State private var asking: String?

    var body: some View {
        let d = device
        let actions = store.actions(for: d)
        let quick = DeviceOffer.row(actions, online: d.isOnline, reachable: store.reachable(d))
        let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 0))
            : AnyLayout(HStackLayout(spacing: 0))
        layout {
            Button { router.pushDevice(d.id) } label: {
                HStack(spacing: 12) {
                    Image(systemName: d.symbol).font(.title3).frame(width: Metrics.rowIcon)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(d.name)
                        DeviceStateLine(device: d)
                    }
                    .multilineTextAlignment(.leading)
                    Spacer(minLength: 8)
                }
                .foregroundStyle(DeviceStatus.here(d) ? Palette.text : Palette.muted)
                .padding(.leading, Metrics.margin)
                .padding(.vertical, 12)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(store.spoken(d))
            .accessibilityHint("Opens its page")
            if let quick {
                Button { store.start(quick, on: d, asking: $asking) } label: {
                    if store.isBusy(quick, on: d) { ProgressView() } else { Text(Actions.label(quick)) }
                }
                .buttonStyle(PillButtonStyle())
                .disabled(store.isBusy(quick, on: d))
                .accessibilityLabel("\(Actions.label(quick)) \(d.name)")
                .padding(.leading, typeSize.isAccessibilitySize ? Metrics.margin + Metrics.rowIcon + 12 : 0)
                .padding(.trailing, Metrics.margin)
                .padding(.bottom, typeSize.isAccessibilitySize ? 12 : 0)
            }
        }
        .contextMenu {
            ActionMenuItems(device: d, plain: actions.filter { !Actions.destructive.contains($0) },
                            destructive: actions.filter(Actions.destructive.contains), asking: $asking)
        }
        .asksFirst($asking, on: d)
    }
}
