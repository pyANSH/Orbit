// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// A device's page: its picture, its state and its accessories, over a blurred copy of what is on its screen.
/// Its controls are in a sheet that is always up (PCControlsPresenter).
struct PCPage: View {
    @EnvironmentObject private var store: Store
    @Environment(\.controlsHeight) private var controlsHeight
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.isSceneCaptured) private var captured
    let id: String

    var body: some View {
        let device = store.devices.first { $0.id == id }
        // Like the screen itself (PCScreenView): not in the app switcher's picture, a recording or a mirrored screen.
        let hidden = scenePhase != .active || captured
        let picture = device.flatMap { store.isPaired($0) && !hidden ? ScreenPictures.shared.picture(for: $0.id) : nil }
        ScrollView {
            if let device { content(device, picture) }
        }
        .contentMargins(.bottom, controlsHeight + 16, for: .scrollContent)
        .background { backdrop(device.flatMap { d in
            DeviceStatus.here(d) ? picture?.backdrop ?? DeviceLooks.shared.image(.wallpaper, of: d)?.backdrop : nil
        }) }
        .navigationTitle(device?.name ?? "")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar { ToolbarItem(placement: .principal) { if let device { DeviceSwitcher(device: device) } } }
        .toolbarVisibility(.hidden, for: .tabBar)
        .refreshable { await store.refresh(force: true) }
    }

    private func content(_ d: Device, _ picture: ScreenPictures.Picture?) -> some View {
        let accessories = store.devices.filter { $0.parentId == d.id && !($0.hidden ?? false) }
        return VStack(spacing: 16) {
            PCPageTop(device: d, picture: picture)
            if DeviceStatus.pending(d) != nil { AttentionPanel(item: .pending(d)) }
            if !accessories.isEmpty {
                Panel { AccessoryShelfView(devices: accessories) }
            }
        }
        .padding(.horizontal, Metrics.margin)
        .padding(.top, 12)
        .frame(maxWidth: .infinity)
    }

    /// `picture` is blurred already (PictureBake).
    private func backdrop(_ picture: UIImage?) -> some View {
        Palette.page
            .overlay {
                if let picture {
                    Image(uiImage: picture)
                        .resizable()
                        .scaledToFill()
                        .overlay(Palette.page.opacity(0.6)) // the text over it stays readable
                }
            }
            .clipped()
            .ignoresSafeArea()
            .accessibilityHidden(true)
    }
}
