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
        let offer = store.pageOffer(d)
        let (why, sends, media, volume, controls) = (offer.why, offer.sends, offer.media, offer.volume, offer.controls)
        let hasMore = offer.hasMore
        let tiles = offer.tiles
        VStack(alignment: .leading, spacing: 16) {
            if let why {
                Text(why).font(.subheadline)
                Button(store.refreshing ? "Trying…" : "Try again") { Task { await store.refresh(force: true) } }
                    .buttonStyle(PillButtonStyle())
                    .disabled(store.refreshing)
            } else if d.isAgent && !paired {
                Text("Pair this iPhone with \(d.name) to control it.").font(.subheadline)
                Button("Pair a PC") { router.sheet = .pair }.buttonStyle(PillButtonStyle())
            } else if offer.empty && d.isAgent {
                Text(d.isOnline ? "\(d.name) has no controls for this iPhone." : "\(d.name) has no controls while it is offline.")
                    .font(.subheadline)
            } else if offer.empty {
                PlainDeviceRows(device: d)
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

/// What a device's page offers now, worked out once for the panel's content and for its height.
struct PageOffer {
    var why: String?
    var sends = false
    var media: Media?
    var volume: Volume?
    var controls = DeviceOffer.Controls()

    var hasMore: Bool { !controls.more.isEmpty || !controls.destructive.isEmpty }
    var tiles: Int { controls.tiles.count + (sends ? 1 : 0) + (hasMore ? 1 : 0) }
    /// Nothing to control.
    var empty: Bool { why == nil && tiles == 0 && media == nil && volume == nil }
}

extension Store {
    func pageOffer(_ d: Device) -> PageOffer {
        let paired = isPaired(d)
        var o = PageOffer(why: whyNot(d))
        let usable = o.why == nil && d.isOnline
        // Files is also the switch of Send.
        o.sends = paired && Features.isOn("files") && (usable || !d.isOnline) && !health.needsPair.contains(d.id)
        o.media = paired && usable && Features.isOn("media") ? d.media : nil
        o.volume = usable ? VolumeSlider.volume(of: d, paired: paired) : nil
        if o.why == nil || !d.isOnline {
            o.controls = DeviceOffer.page(actions(for: d), online: d.isOnline, slots: o.sends ? 2 : 3,
                                          player: o.media != nil, volume: o.volume != nil)
        }
        return o
    }

    /// A mouse, a controller, a phone that is off: its few rows are all there is, so the panel isn't pulled up.
    func plainPage(_ d: Device) -> Bool { !d.isAgent && pageOffer(d).empty }
}

/// The panel of a device without controls: the PC it is paired with, and its picture.
private struct PlainDeviceRows: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let device: Device

    var body: some View {
        let pc = store.devices.first { $0.id == device.parentId }
        let looks = store.lookKeeper(of: device) != nil
        if pc == nil && !looks {
            Text("Nothing to control from this iPhone.").font(.subheadline).frame(minHeight: 44)
        } else {
            VStack(spacing: 0) { // straight on the glass: the panel is already a card
                if let pc {
                    Button { router.switchDevice(pc.id) } label: {
                        RowLabel("Paired with \(pc.name)", icon: pc.symbol, detail: DeviceStatus.lastConnected(device, now: Date())) { RowChevron() }
                    }
                    .buttonStyle(.plain)
                    .accessibilityHint("Opens its page")
                }
                if pc != nil && looks { RowDivider() }
                if looks {
                    NavigationLink(value: DeviceOffer.Link.look) { RowLabel("Change device picture", icon: "photo") { RowChevron() } }
                        .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, -8) // a row brings its own margin
        }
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
