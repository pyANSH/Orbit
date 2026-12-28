// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct SongProgress: View {
    @EnvironmentObject private var store: Store
    let device: Device
    let media: Media
    let duration: Int
    @State private var playback: Playback
    @State private var drag: Double?

    init(device: Device, media: Media, duration: Int) {
        self.device = device
        self.media = media
        self.duration = duration
        _playback = State(initialValue: Playback(media, now: Date()))
    }

    var body: some View {
        TimelineView(.animation(minimumInterval: 0.2, paused: !media.isPlaying || drag != nil)) { tick in
            let ms = drag.map(Int.init) ?? playback.milliseconds(now: tick.date, duration: duration)
            let elapsed = ActionTimes.clock(seconds: ms / 1000)
            let total = ActionTimes.clock(seconds: duration / 1000)
            VStack(spacing: 4) {
                if media.canSeek == true {
                    Slider(value: Binding(get: { drag ?? Double(ms) }, set: { drag = $0 }), in: 0...Double(duration)) { editing in
                        if !editing, let target = drag {
                            drag = nil
                            seek(Int(target))
                        }
                    }
                    .frame(minHeight: 44)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel("Playback position")
                    .accessibilityValue("\(elapsed) of \(total)")
                    .accessibilityAdjustableAction { direction in
                        seek(direction == .increment ? ms + 10_000 : ms - 10_000)
                    }
                    .disabled(playback.sending)
                } else {
                    ProgressView(value: Double(ms), total: Double(duration))
                        .accessibilityLabel("Playback position")
                        .accessibilityValue("\(elapsed) of \(total)")
                }
                HStack {
                    Text(elapsed)
                    Spacer()
                    Text(total)
                }
                .font(.caption.monospacedDigit())
                .foregroundStyle(Palette.muted)
                .accessibilityHidden(true)
            }
        }
        .onChange(of: media) { _, new in
            playback.heard(new, now: Date())
            if new.canSeek != true { drag = nil }
        }
    }

    private func seek(_ ms: Int) {
        guard !playback.sending, media.canSeek == true, Features.isOn("media"),
              let a = store.agent(device.id), store.reachable(device) else { return }
        let target = min(duration, max(0, ms))
        playback.begin(target, now: Date())
        Task {
            do {
                try await store.client(a).seek(target)
                playback.finish(success: true)
                try? await Task.sleep(for: .seconds(1))
                await store.refresh()
            } catch {
                playback.finish(success: false)
                store.toast = store.pcError(error, from: a)
            }
        }
    }
}
