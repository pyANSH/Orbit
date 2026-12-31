// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The player in full, as high as what is in it. It closes when nothing plays any more.
struct PlayerSheet: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    @State private var outputs: Device?
    @State private var height: CGFloat = 560

    var body: some View {
        ScrollView {
            if let d = store.player, let m = d.media {
                content(d, m)
                    .padding(24)
                    .padding(.top, 16)
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
                    .id(d.id) // another PC's player: its own volume
            }
        }
        .scrollBounceBehavior(.basedOnSize)
        .sheet(item: $outputs) { pc in
            NavigationStack {
                SoundOutputs(device: pc)
                    .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { outputs = nil } } }
            }
        }
        .environment(\.panelGround, .glass)
        .presentationDetents([.height(height)])
        .presentationDragIndicator(.visible)
        .onChange(of: store.player == nil) { _, gone in
            if gone && router.sheet == .player { router.sheet = nil }
        }
    }

    private func content(_ d: Device, _ m: Media) -> some View {
        VStack(spacing: 16) {
            Cover(device: d, media: m, size: 200)
            VStack(spacing: 4) {
                Text(m.heading).font(.title2.weight(.semibold))
                if let artist = m.artist, !artist.isEmpty { Text(artist).foregroundStyle(Palette.muted) }
            }
            .multilineTextAlignment(.center)
            .accessibilityElement(children: .combine)
            if let duration = m.durationMs, duration > 0 {
                SongProgress(device: d, media: m, duration: duration)
                    .id(m.track)
            }
            HStack(spacing: 32) {
                MediaButton(key: .previous, device: d, font: .title)
                MediaButton(key: .playPause, device: d, font: .largeTitle)
                MediaButton(key: .next, device: d, font: .title)
            }
            if let v = VolumeSlider.volume(of: d, paired: store.isPaired(d)) { VolumeSlider(device: d, volume: v) }
            Button {
                outputs = d
            } label: {
                RowLabel(m.output.flatMap { $0.isEmpty ? nil : $0 } ?? "Sound output", icon: "hifispeaker", detail: source(d, m)) {
                    RowChevron()
                }
                .background(Palette.onGlass, in: .rect(cornerRadius: Metrics.tileRadius))
            }
            .buttonStyle(.plain)
            .accessibilityHint("Choose sound output on \(d.name)")
        }
        .frame(maxWidth: .infinity)
    }

    /// "Music on Studio PC". The app is left out where the title already says it.
    private func source(_ d: Device, _ m: Media) -> String {
        guard let app = m.app, !app.isEmpty, app != m.heading else { return "Playing on \(d.name)" }
        return "\(app) on \(d.name)"
    }
}
