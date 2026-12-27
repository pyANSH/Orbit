// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The PCs' scenes. One that turns a PC off asks first.
struct ScenesSection: View {
    @EnvironmentObject private var store: Store
    @Environment(\.dynamicTypeSize) private var typeSize
    let scenes: [SceneItem]
    @State private var asking: SceneItem?

    var body: some View {
        SectionHeading("Scenes")
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: typeSize.isAccessibilitySize ? 1 : 2), spacing: 8) {
            ForEach(scenes) { s in
                Button {
                    if s.scene.isDestructive { asking = s } else { Task { await store.runScene(s) } }
                } label: {
                    Text(s.scene.name)
                        .fontWeight(.medium)
                        .multilineTextAlignment(.center)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 8)
                        .frame(maxWidth: .infinity, minHeight: 52, maxHeight: .infinity)
                        .background(Palette.surface, in: .rect(cornerRadius: Metrics.tileRadius))
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Run \(s.scene.name)")
            }
        }
        .confirmationDialog(asking.map { "Run \($0.scene.name)?" } ?? "",
                            isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }),
                            titleVisibility: .visible, presenting: asking) { s in
            Button("Run \(s.scene.name)", role: .destructive) { Task { await store.runScene(s) } }
        } message: { _ in
            Text("It shuts down, restarts or signs out a PC.")
        }
    }
}
