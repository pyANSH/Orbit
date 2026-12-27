// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// What a paired PC is playing, in the bar above the tabs. A tap opens the player.
struct MiniPlayer: View {
    @Environment(\.tabViewBottomAccessoryPlacement) private var placement
    let device: Device
    let open: () -> Void

    var body: some View {
        if let m = device.media {
            HStack(spacing: 4) {
                Button(action: open) {
                    HStack(spacing: 10) {
                        Cover(media: m, size: 30)
                        VStack(alignment: .leading, spacing: 0) {
                            Text(m.heading).font(.subheadline.weight(.semibold))
                            // Beside the shrunken tab bar there is room for one line.
                            if placement != .inline {
                                Text("on \(device.name)").font(.caption).foregroundStyle(Palette.muted)
                            }
                        }
                        .lineLimit(1)
                        Spacer(minLength: 0)
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(m.line.isEmpty ? m.heading : m.line), on \(device.name)")
                .accessibilityHint("Opens the player")
                MediaButton(key: .playPause, device: device)
                MediaButton(key: .next, device: device)
            }
            .padding(.leading, 12)
            .padding(.trailing, 4)
        }
    }
}
