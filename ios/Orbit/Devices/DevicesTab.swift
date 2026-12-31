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
            ForEach(Attention.list(shown, needsPair: store.needsPair, homeNetworkOff: !store.tailscaleUp && !store.home.enabled,
                                   error: store.lastError, pasteAsks: store.showsPasteHelp)) { AttentionPanel(item: $0) }
            PinnedShortcuts()
            if let main { MainPCPanel(group: main) }
            DeviceGrid(groups: others)
            if store.devices.isEmpty {
                empty
            } else if shown.isEmpty {
                Panel {
                    Button { router.sheet = .arrangeDevices } label: {
                        RowLabel("All devices are hidden", icon: "eye.slash", detail: "Choose which devices to show") { RowChevron() }
                    }
                    .buttonStyle(.plain)
                }
            }
            if !scenes.isEmpty { ScenesSection(scenes: scenes) }
            SetupSection()
        }
        .refreshable { await store.refresh(force: true) }
    }

    @ViewBuilder private var empty: some View {
        if store.refreshing {
            WaitingRow("Checking your devices…")
        } else if store.agents.isEmpty {
            Panel {
                Button { router.sheet = .pair } label: {
                    RowLabel("Pair a PC", icon: "qrcode.viewfinder", detail: "Scan the code in Orbithread on your PC", emphasised: true) {
                        RowChevron()
                    }
                }
                .buttonStyle(.plain)
            }
        } else {
            Panel {
                Button { Task { await store.refresh(force: true) } } label: {
                    RowLabel("Check again", icon: "arrow.clockwise", detail: "No devices found")
                }
                .buttonStyle(.plain)
            }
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
