// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// A media key of a paired PC (PROTOCOL 22.2).
struct MediaButton: View {
    enum Key: String {
        case previous, next
        case playPause = "play_pause"
    }

    @EnvironmentObject private var store: Store
    let key: Key
    let device: Device
    var font: Font = .title3

    var body: some View {
        let playing = device.media?.isPlaying ?? false
        Button(label(playing), systemImage: icon(playing)) { Task { await store.media(key.rawValue, on: device) } }
            .labelStyle(.iconOnly)
            .font(font)
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(.rect)
            .buttonStyle(.plain)
            .disabled((key == .previous && device.media?.canPrev == false) || (key == .next && device.media?.canNext == false))
    }

    private func label(_ playing: Bool) -> String {
        switch key {
        case .previous: return "Previous"
        case .next: return "Next"
        case .playPause: return playing ? "Pause" : "Play"
        }
    }

    private func icon(_ playing: Bool) -> String {
        switch key {
        case .previous: return "backward.fill"
        case .next: return "forward.fill"
        case .playPause: return playing ? "pause.fill" : "play.fill"
        }
    }
}
