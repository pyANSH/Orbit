// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The main PC: its name and state, what people do with a PC most, and its accessories.
struct MainPCPanel: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let group: DeviceArrangement.Group
    @State private var asking: String?

    var body: some View {
        let d = group.device
        let reachable = store.reachable(d)
        let actions = store.actions(for: d)
        let tiles = DeviceOffer.main(actions, online: d.isOnline, reachable: reachable,
                                     screen: DeviceOffer.screen(d, paired: store.isPaired(d), reachable: reachable))
        Panel {
            VStack(alignment: .leading, spacing: 16) {
                Button { router.showDevice(d.id) } label: {
                    HStack(spacing: 12) {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(d.name).font(.title2.weight(.semibold))
                            DeviceStateLine(device: d)
                        }
                        .multilineTextAlignment(.leading)
                        Spacer(minLength: 0)
                        RowChevron()
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(store.spoken(d))
                .accessibilityHint("Opens its page")
                if !tiles.isEmpty {
                    TileGrid(count: tiles.count) {
                        ForEach(tiles) { tile in
                            switch tile {
                            case .action(let a): DeviceActionTile(action: a, device: d, asking: $asking)
                            case .screen:
                                ActionTile(label: "Control", icon: "cursorarrow.rays") { router.sheet = .screen(d.id) }
                                    .accessibilityLabel("Control the screen of \(d.name)")
                            }
                        }
                    }
                }
            }
            .padding(Metrics.margin)
            .contextMenu {
                ActionMenuItems(device: d, plain: actions.filter { !Actions.destructive.contains($0) },
                                destructive: actions.filter(Actions.destructive.contains), asking: $asking)
            }
            ForEach(group.accessories) { a in
                RowDivider()
                DeviceListRow(device: a)
            }
        }
        .asksFirst($asking, on: d)
    }
}
