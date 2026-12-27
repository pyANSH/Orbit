// SPDX-License-Identifier: GPL-3.0-or-later
import PhotosUI
import SwiftUI

/// Changes how a PC looks: a photo, or the drawing's form and finish. It is kept on the PC, so all your devices show it.
struct DeviceLookView: View {
    @EnvironmentObject private var store: Store
    let device: Device
    @State private var photo: PhotosPickerItem?
    @State private var busy = false
    @State private var problem: String?

    var body: some View {
        let looks = DeviceLooks.shared
        let look = looks.look(of: device)
        let chosen = look?.id(of: .picture) != nil
        ScrollView {
            VStack(alignment: .leading, spacing: Metrics.gap) {
                DevicePicture(device: device)
                    .padding(.horizontal, 40)
                    .padding(.vertical, 8)
                    .opacity(busy ? 0.4 : 1)
                    .overlay { if busy { ProgressView().controlSize(.large) } }
                if let model = name(look) { Text(model).font(.headline).frame(maxWidth: .infinity).padding(.bottom, 8) }
                PhotosPicker(selection: $photo, matching: .images) { Text("Choose a photo") }
                    .buttonStyle(.primary)
                    .disabled(busy)
                if let problem { Text(problem).font(.subheadline).foregroundStyle(Palette.danger) }
                if chosen {
                    Button("Use the drawing instead") { change { try await $0.removeLookPicture() } }
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .disabled(busy)
                } else {
                    SectionHeading("Drawing")
                    TileGrid(count: DeviceForm.ofPCs.count) {
                        ForEach(DeviceForm.ofPCs) { form in choice(form, look) }
                    }
                    Picker("Colour", selection: Binding(get: { DeviceFinish.of(os: device.os, look: look) },
                                                        set: { f in change { try await $0.setLook(finish: f.rawValue) } })) {
                        ForEach(DeviceFinish.allCases) { Text($0.label).tag($0) }
                    }
                    .pickerStyle(.segmented)
                    .disabled(busy)
                }
                Text("An AI agent on \(device.name) can set the picture too. Ask it for one of this model.")
                    .font(.subheadline).foregroundStyle(Palette.muted).padding(.top, 12)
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

    private func name(_ look: DeviceLook?) -> String? {
        guard let model = look?.model, !model.isEmpty else { return nil }
        guard let maker = look?.maker, !maker.isEmpty, !model.localizedCaseInsensitiveContains(maker) else { return model }
        return "\(maker) \(model)"
    }

    private func choice(_ form: DeviceForm, _ look: DeviceLook?) -> some View {
        let on = DeviceForm.of(kind: device.kind, look: look) == form
        return Button { change { try await $0.setLook(form: form.rawValue) } } label: {
            VStack(spacing: 6) {
                DeviceArt(form: form, finish: .of(os: device.os, look: look),
                          wallpaper: DeviceLooks.shared.image(.wallpaper, of: device).map { Image(uiImage: $0.image) })
                    .padding(6)
                    .background(Palette.onGlass, in: .rect(cornerRadius: 12))
                    .overlay { if on { RoundedRectangle(cornerRadius: 12).strokeBorder(Palette.text, lineWidth: 2) } }
                Text(form.label).font(.caption).lineLimit(1).minimumScaleFactor(0.8)
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .disabled(busy)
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
        _ = await store.changeLook(of: device) { try await $0.setLookPicture(ready.data, type: ready.type) }
    }

    private func change(_ run: @escaping (AgentClient) async throws -> DeviceLook) {
        Task {
            busy = true
            defer { busy = false }
            problem = nil
            _ = await store.changeLook(of: device, run)
        }
    }
}
