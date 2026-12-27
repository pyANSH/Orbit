// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The lowered part of the controls: the first actions, Send, More, the volume and what plays. When this iPhone can't
/// use the device, why, and what can still be done.
struct PCMainControls: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let device: Device
    @State private var asking: AskedAction?

    var body: some View {
        let d = device
        let paired = store.isPaired(d)
        let why = store.whyNot(d)
        let usable = why == nil && d.isOnline
        // Files is also the switch of Send.
        let sends = paired && Features.isOn("files") && (usable || !d.isOnline) && !store.health.needsPair.contains(d.id)
        let media = paired && usable && Features.isOn("media") ? d.media : nil
        let volume = usable ? VolumeSlider.volume(of: d, paired: paired) : nil
        let controls = why != nil && d.isOnline ? DeviceOffer.Controls()
            : DeviceOffer.page(store.actions(for: d), online: d.isOnline, slots: sends ? 2 : 3, player: media != nil, volume: volume != nil)
        let hasMore = !controls.more.isEmpty || !controls.destructive.isEmpty
        let tiles = controls.tiles.count + (sends ? 1 : 0) + (hasMore ? 1 : 0)
        VStack(alignment: .leading, spacing: 16) {
            if let why {
                Text(why).font(.subheadline)
                Button(store.refreshing ? "Trying…" : "Try again") { Task { await store.refresh(force: true) } }
                    .buttonStyle(PillButtonStyle())
                    .disabled(store.refreshing)
            } else if d.isAgent && !paired {
                Text("Pair this iPhone with \(d.name) to control it.").font(.subheadline)
                Button("Pair a PC") { router.sheet = .pair }.buttonStyle(PillButtonStyle())
            } else if tiles == 0 && media == nil && volume == nil {
                Text(d.isOnline ? "\(d.name) has no controls for this iPhone." : "\(d.name) has no controls while it is offline.")
                    .font(.subheadline)
            }
            if tiles > 0 {
                TileGrid(count: tiles) {
                    ForEach(controls.tiles, id: \.self) { DeviceActionTile(action: $0, device: d, asking: $asking) }
                    if sends {
                        ActionTile(label: "Send", icon: "paperplane.fill") { router.pageModal = .send }
                            .accessibilityLabel("Send to \(d.name)")
                    }
                    if hasMore {
                        Menu {
                            ActionMenuItems(device: d, plain: controls.more, destructive: controls.destructive, asking: $asking)
                        } label: {
                            ActionTileFace(label: "More", icon: "ellipsis",
                                           busy: (controls.more + controls.destructive).contains { store.isBusy($0, on: d) })
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("More actions for \(d.name)")
                    }
                }
            }
            if let volume { VolumeSlider(device: d, volume: volume) }
            if let media { NowPlayingRow(device: d, media: media) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .asksFirst($asking)
    }
}

/// What this device plays, with its keys. With large text the keys go under the title.
struct NowPlayingRow: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    let device: Device
    let media: Media

    var body: some View {
        let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
            : AnyLayout(HStackLayout(spacing: 8))
        layout {
            HStack(spacing: 12) {
                Cover(device: device, media: media, size: 44)
                VStack(alignment: .leading, spacing: 1) {
                    Text(media.heading).fontWeight(.semibold)
                    if let artist = media.artist, !artist.isEmpty {
                        Text(artist).font(.subheadline).foregroundStyle(Palette.muted)
                    }
                }
                .lineLimit(typeSize.isAccessibilitySize ? 2 : 1)
                Spacer(minLength: 0)
            }
            .accessibilityElement(children: .combine)
            HStack(spacing: 0) {
                MediaButton(key: .previous, device: device)
                MediaButton(key: .playPause, device: device)
                MediaButton(key: .next, device: device)
            }
        }
    }
}
