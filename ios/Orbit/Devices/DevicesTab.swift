// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The Devices tab: what can't wait, the main PC, the other devices and the scenes. Pull down to ask the PCs again.
struct DevicesTab: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    @Environment(ArrangementStore.self) private var arrangement

    var body: some View {
        @Bindable var router = router
        NavigationStack(path: $router.devicesPath) {
            page
                .navigationTitle("Devices")
                .toolbar { bar }
                .navigationDestination(for: AppRouter.DevicePageRoute.self) { PCPage(id: $0.id) }
        }
        .onChange(of: store.devices.map(\.id), initial: true) {
            arrangement.change { $0.note(store.devices) }
        }
    }

    private var page: some View {
        let now = arrangement.current
        let (main, others) = now.split(store.devices, paired: Set(store.agents.map(\.id)))
        let shown = ([main].compactMap { $0 } + others).flatMap { [$0.device] + $0.accessories }
        let scenes = now.scenes(store.scenes) { $0.id }
        return PanelPage {
            SetupSection()
            ForEach(Attention.list(shown, needsPair: store.needsPair, homeNetworkOff: !store.tailscaleUp && !store.home.enabled,
                                   error: store.lastError)) { AttentionPanel(item: $0) }
            if let main { MainPCPanel(group: main) }
            if !others.isEmpty {
                Panel {
                    PanelRows(items: others) { g in
                        DeviceListRow(device: g.device)
                        ForEach(g.accessories) { a in
                            RowDivider()
                            DeviceListRow(device: a)
                        }
                    }
                }
            }
            if store.devices.isEmpty {
                empty
            } else if shown.isEmpty {
                Text("All your devices are hidden.").foregroundStyle(Palette.muted).padding(4)
            }
            if !scenes.isEmpty { ScenesSection(scenes: scenes) }
        }
        .refreshable { await store.refresh(force: true) }
    }

    @ViewBuilder private var empty: some View {
        if store.refreshing {
            HStack(spacing: 12) {
                ProgressView()
                Text("Checking your devices…")
            }
            .padding(4)
            .accessibilityElement(children: .combine)
        } else {
            Text("No devices to show yet. Pull down to check again.").foregroundStyle(Palette.muted).padding(4)
        }
    }

    @ToolbarContentBuilder private var bar: some ToolbarContent {
        ToolbarItemGroup(placement: .topBarLeading) {
            Button("Settings", systemImage: "gearshape") { router.sheet = .settings(feature: nil) }
            Button("Arrange devices", systemImage: "arrow.up.arrow.down") { router.sheet = .arrangeDevices }
        }
        ToolbarItem(placement: .topBarTrailing) {
            Button("Pair a PC", systemImage: "plus") { router.sheet = .pair }
        }
        if Features.isOn("files") {
            ToolbarSpacer(.fixed, placement: .topBarTrailing)
            ToolbarItem(placement: .topBarTrailing) {
                Button("Send to your PCs", systemImage: "paperplane") { router.sheet = .send(to: nil) }
            }
        }
    }
}
