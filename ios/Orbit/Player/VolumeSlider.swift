// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// A paired PC's volume. The PC is asked when the finger lifts.
struct VolumeSlider: View {
    @EnvironmentObject private var store: Store
    let device: Device
    let volume: Volume
    @State private var held: HeldVolume

    init(device: Device, volume: Volume) {
        self.device = device
        self.volume = volume
        _held = State(initialValue: HeldVolume(volume.level))
    }

    /// The volume of `d` when it can be set from here.
    static func volume(of d: Device, paired: Bool) -> Volume? {
        paired && (d.actions ?? []).contains("volume_set") ? d.volume : nil
    }

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: volume.muted == true ? "speaker.slash.fill" : "speaker.wave.2.fill")
                .frame(width: Metrics.rowIcon)
                .accessibilityHidden(true)
            Slider(value: Binding(get: { held.level }, set: { held.drag(to: $0) }), in: 0...100, step: 1) { editing in
                if editing { held.hold() } else { set() }
            }
            .accessibilityLabel(volume.muted == true ? "Volume of \(device.name), muted" : "Volume of \(device.name)")
            Text("\(Int(held.level))")
                .font(.subheadline.monospacedDigit())
                .foregroundStyle(Palette.muted)
                .frame(minWidth: 32, alignment: .trailing)
                .accessibilityHidden(true)
        }
        .onChange(of: volume.level) { _, new in held.heard(new) }
    }

    private func set() {
        let drag = held.released()
        let level = Int(held.level)
        let id = device.id
        Task {
            await store.run("volume_set", on: device, value: level)
            // Store asks the PC again after 1.5 s. Until then its old level may still come in.
            try? await Task.sleep(for: .seconds(3))
            held.settle(drag, at: store.devices.first { $0.id == id }?.volume?.level ?? level)
        }
    }
}
