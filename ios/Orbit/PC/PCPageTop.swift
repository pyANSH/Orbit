// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The top of a device's page: its picture and its state. The name is in the bar (DeviceSwitcher).
struct PCPageTop: View {
    @EnvironmentObject private var store: Store
    let device: Device
    let picture: ScreenPictures.Picture?

    var body: some View {
        VStack(spacing: 16) {
            PCScreenPreview(device: device, picture: picture)
            Text(store.facts(device))
                .font(.subheadline.weight(.medium))
                .multilineTextAlignment(.center)
        }
    }
}

/// The device, with the last picture of its screen or its wallpaper on it, and the button that opens the screen itself.
private struct PCScreenPreview: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let device: Device
    let picture: ScreenPictures.Picture?

    var body: some View {
        VStack(spacing: 20) {
            DevicePicture(device: device, screen: picture?.image)
                .frame(maxWidth: 420)
                .padding(.horizontal, 8)
            if DeviceOffer.screen(device, paired: store.isPaired(device), reachable: store.reachable(device)) { button }
        }
        .padding(.top, 8)
    }

    private var button: some View {
        Button { router.pageModal = .screen } label: {
            Label("Control the screen", systemImage: "cursorarrow.rays")
                .fontWeight(.semibold)
                .padding(.horizontal, 8)
                .frame(minHeight: 32)
        }
        .buttonStyle(.glass)
    }
}

/// The page's title: the device's state and name, and a menu that puts another device in its place.
struct DeviceSwitcher: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    @Environment(ArrangementStore.self) private var arrangement
    let device: Device

    var body: some View {
        let (main, others) = arrangement.current.split(store.devices, paired: Set(store.agents.map(\.id)))
        let listed = ([main].compactMap { $0 } + others).map(\.device)
        // Opened from a widget or a search, or an accessory: a device that isn't in the list is still the one chosen.
        let devices = listed.contains { $0.id == device.id } ? listed : [device] + listed
        Menu {
            Picker("Device", selection: Binding(get: { device.id }, set: open)) {
                ForEach(devices) { Label($0.name, systemImage: $0.symbol).tag($0.id) }
            }
            .pickerStyle(.inline)
            .labelsHidden()
        } label: {
            HStack(spacing: 6) {
                StateDot(color: store.stateColor(device))
                Text(device.name).fontWeight(.semibold).lineLimit(1)
                Image(systemName: "chevron.down").font(.caption.weight(.bold)).foregroundStyle(Palette.muted)
            }
            .foregroundStyle(Palette.text)
            .padding(.horizontal, 14)
            .frame(minHeight: 44) // as high as the Back button beside it
            .contentShape(.capsule)
        }
        .frame(height: 44) // the bar offers its title less
        // On the menu, not in its label: iOS then lets the open menu flow out of this glass and back into it. Glass in the
        // label is cut off while the menu closes, and a glass button style isn't drawn in the title's place.
        .glassEffect(.regular.interactive(), in: .capsule)
        .accessibilityLabel(store.spoken(device))
        .accessibilityHint("Shows another device in its place")
    }

    private func open(_ id: String) {
        var still = Transaction()
        still.disablesAnimations = true // in place, not a new page sliding in
        withTransaction(still) { router.switchDevice(id) }
    }
}
