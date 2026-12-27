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

/// The last picture of the PC's screen with the button that opens the screen itself, or the device's icon while there
/// is none.
private struct PCScreenPreview: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    @ScaledMetric(relativeTo: .largeTitle) private var iconSize = 88
    let device: Device
    let picture: ScreenPictures.Picture?

    var body: some View {
        let controls = DeviceOffer.screen(device, paired: store.isPaired(device), reachable: store.reachable(device))
        if let picture {
            VStack(spacing: 8) {
                Image(uiImage: picture.image)
                    .resizable()
                    .scaledToFit()
                    .saturation(device.isOnline ? 1 : 0)
                    .clipShape(.rect(cornerRadius: 24))
                    .accessibilityLabel("The screen of \(device.name)")
                    .overlay(alignment: .bottom) { if controls { button.padding(.bottom, 14) } }
                Text("Taken \(picture.taken.formatted(.relative(presentation: .named)))").font(.footnote)
            }
        } else {
            VStack(spacing: 24) {
                Image(systemName: device.symbol)
                    .font(.system(size: min(iconSize, 140), weight: .ultraLight))
                    .foregroundStyle(DeviceStatus.here(device) ? Palette.text : Palette.muted)
                    .accessibilityHidden(true)
                if controls { button }
            }
            .padding(.vertical, 32)
        }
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
            .padding(.horizontal, 16)
            .frame(minHeight: 44)
            .glassEffect(.regular.interactive(), in: .capsule)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(store.spoken(device))
        .accessibilityHint("Shows another device in its place")
    }

    private func open(_ id: String) {
        var still = Transaction()
        still.disablesAnimations = true // in place, not a new page sliding in
        withTransaction(still) { router.switchDevice(id) }
    }
}
