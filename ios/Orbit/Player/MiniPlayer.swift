// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// What a paired PC is playing, in the bar above the tabs. A tap opens the player.
struct MiniPlayer: View {
    @Environment(\.tabViewBottomAccessoryPlacement) private var placement
    let device: Device
    let open: () -> Void

    var body: some View {
        if let m = device.media {
            // Beside the shrunken tab bar the title gets the whole width and both lines.
            let inline = placement == .inline
            HStack(spacing: 4) {
                Button(action: open) {
                    HStack(spacing: 10) {
                        Cover(device: device, media: m, size: 30)
                        VStack(alignment: .leading, spacing: 0) {
                            if inline {
                                Text(m.heading).font(.footnote.weight(.semibold)).lineLimit(2).minimumScaleFactor(0.8)
                            } else {
                                Text(m.heading).font(.subheadline.weight(.semibold)).lineLimit(1).minimumScaleFactor(0.8)
                                Text("on \(device.name)").font(.caption).foregroundStyle(Palette.muted).lineLimit(1)
                            }
                        }
                        Spacer(minLength: 0)
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(m.line.isEmpty ? m.heading : m.line), on \(device.name)")
                .accessibilityHint("Opens the player")
                if !inline {
                    MediaButton(key: .playPause, device: device)
                    MediaButton(key: .next, device: device)
                }
            }
            .padding(.leading, 12)
            .padding(.trailing, inline ? 12 : 4)
        }
    }
}
