// SPDX-License-Identifier: GPL-3.0-or-later
import PhotosUI
import SwiftUI

/// Chooses an accessory's picture: a photo, or another drawing.
struct AccessoryLookView: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    let device: Device
    @State private var photo: PhotosPickerItem?
    @State private var busy = false
    @State private var problem: String?

    var body: some View {
        let looks = AccessoryLooks.shared
        ScrollView {
            VStack(alignment: .leading, spacing: Metrics.gap) {
                AccessoryPicture(device: device)
                    .frame(maxWidth: 200)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 8)
                    .opacity(busy ? 0.4 : 1)
                    .overlay { if busy { ProgressView().controlSize(.large) } }
                PhotosPicker(selection: $photo, matching: .images) { Text("Choose a photo") }
                    .buttonStyle(.primary)
                    .disabled(busy)
                if let problem { Text(problem).font(.subheadline).foregroundStyle(Palette.danger) }
                if looks.photo(of: device) != nil {
                    Button("Use the drawing instead") { looks.removePhoto(of: device) }
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .disabled(busy)
                } else {
                    SectionHeading("Drawing")
                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: Metrics.gap, alignment: .top), count: typeSize.isAccessibilitySize ? 2 : 3),
                              spacing: 16) {
                        ForEach(AccessoryForm.allCases) { choice($0, on: $0 == looks.form(of: device)) }
                    }
                }
            }
            .padding(Metrics.margin)
        }
        .navigationTitle("Picture")
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: photo) { _, item in
            guard let item else { return }
            photo = nil
            Task { await use(item) }
        }
    }

    private func choice(_ form: AccessoryForm, on: Bool) -> some View {
        Button { AccessoryLooks.shared.choose(form, for: device) } label: {
            VStack(spacing: 6) {
                AccessoryArt(form: form)
                    .padding(12)
                    .background(Palette.onGlass, in: .rect(cornerRadius: Metrics.tileRadius))
                    .overlay { if on { RoundedRectangle(cornerRadius: Metrics.tileRadius).strokeBorder(Palette.text, lineWidth: 2) } }
                Text(form.label).font(.caption).multilineTextAlignment(.center)
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(form.label)
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    private func use(_ item: PhotosPickerItem) async {
        busy = true
        defer { busy = false }
        problem = nil
        guard let data = try? await item.loadTransferable(type: Data.self),
              let ready = await Task.detached(operation: { await LookPhoto.prepare(data) }).value else {
            problem = "This photo can’t be read. Choose another one."
            return
        }
        do { try await AccessoryLooks.shared.use(ready, for: device) } catch { problem = "The photo couldn’t be saved on this iPhone." }
    }
}
