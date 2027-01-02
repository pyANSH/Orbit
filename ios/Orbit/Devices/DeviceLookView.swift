// SPDX-License-Identifier: GPL-3.0-or-later
import PhotosUI
import SwiftUI

/// Changes how a device looks: a photo, or the drawing. A PC keeps it, its own and that of what isn't a PC, so all your
/// devices show it.
struct DeviceLookView: View {
    @EnvironmentObject private var store: Store
    @Environment(\.dynamicTypeSize) private var typeSize
    let device: Device
    @State private var photo: PhotosPickerItem?
    @State private var wallpaper: PhotosPickerItem?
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
                    .disabled(busy || store.lookKeeper(of: device) == nil)
                if !device.isAccessory && (device.kind == "phone" || device.kind == "tablet") {
                    if store.lookKeeper(of: device, wallpaper: true) != nil {
                        PhotosPicker(selection: $wallpaper, matching: .images) { Text("Choose wallpaper") }
                            .buttonStyle(.bordered).disabled(busy)
                        if device.os == "ios" {
                            Text("A Mac that this iPhone trusts shows its Home Screen here by itself. You can choose a wallpaper instead.")
                                .font(.subheadline).foregroundStyle(Palette.muted)
                        }
                        if look?.id(of: .wallpaper) != nil {
                            Button("Remove wallpaper") {
                                change(wallpaper: true) { try await $0.removeLookPicture(of: other, image: .wallpaper) }
                            }.disabled(busy)
                        }
                    } else {
                        Text("Connect to a PC with the latest Orbithread to choose a wallpaper.")
                            .font(.subheadline).foregroundStyle(Palette.muted)
                    }
                }
                if let problem { Text(problem).font(.subheadline).foregroundStyle(Palette.danger) }
                if chosen {
                    Button("Use drawing") { change { try await $0.removeLookPicture(of: other) } }
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .disabled(busy)
                } else if device.isAccessory {
                    SectionHeading("Drawing")
                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: Metrics.gap, alignment: .top), count: typeSize.isAccessibilitySize ? 2 : 3),
                              spacing: 16) {
                        ForEach(AccessoryForm.allCases) { form in
                            let own = form == AccessoryForm.of(kind: device.kind, name: device.name)
                            tile(form.label, on: form == looks.form(of: device), padding: 12) { try await $0.setLook(form: own ? "" : form.rawValue, of: other) } art: {
                                AccessoryArt(form: form)
                            }
                        }
                    }
                } else if device.isAgent {
                    SectionHeading("Drawing")
                    TileGrid(count: DeviceForm.ofPCs.count) {
                        ForEach(DeviceForm.ofPCs) { form in choice(form, look) }
                    }
                    Picker("Colour", selection: Binding(get: { DeviceFinish.of(os: device.os, look: look) },
                                                        set: { f in change { try await $0.setLook(finish: f.rawValue, of: nil) } })) {
                        ForEach(DeviceFinish.allCases) { Text($0.label).tag($0) }
                    }
                    .pickerStyle(.segmented)
                    .disabled(busy)
                }
                if let pc = store.lookKeeper(of: device) {
                    Text("You can also ask an AI agent on \(pc.name) to set this picture.")
                        .font(.subheadline).foregroundStyle(Palette.muted).padding(.top, 12)
                }
            }
            .padding(Metrics.margin)
        }
        .navigationTitle("Picture")
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: wallpaper) { _, item in
            guard let item else { return }
            wallpaper = nil
            Task { await use(item, wallpaper: true) }
        }
        .onChange(of: photo) { _, item in
            guard let item else { return }
            photo = nil
            Task { await use(item) }
        }
    }

    /// Its ID, unless it is the PC itself.
    private var other: String? { device.isAgent ? nil : device.id }

    private func name(_ look: DeviceLook?) -> String? {
        guard let model = look?.model, !model.isEmpty else { return nil }
        guard let maker = look?.maker, !maker.isEmpty, !model.localizedCaseInsensitiveContains(maker) else { return model }
        return "\(maker) \(model)"
    }

    private func choice(_ form: DeviceForm, _ look: DeviceLook?) -> some View {
        tile(form.label, on: DeviceForm.of(kind: device.kind, look: look) == form, padding: 6) { try await $0.setLook(form: form.rawValue, of: nil) } art: {
            DeviceArt(form: form, finish: .of(os: device.os, look: look),
                      wallpaper: DeviceLooks.shared.image(.wallpaper, of: device).map { Image(uiImage: $0.image) })
                .equatable()
        }
    }

    private func tile(_ label: String, on: Bool, padding: CGFloat, choose: @escaping (AgentClient) async throws -> DeviceLook,
                      @ViewBuilder art: () -> some View) -> some View {
        let art = art()
        return Button { change(choose) } label: {
            VStack(spacing: 6) {
                art.padding(padding)
                    .background(Palette.onGlass, in: .rect(cornerRadius: 12))
                    .overlay { if on { RoundedRectangle(cornerRadius: 12).strokeBorder(Palette.text, lineWidth: 2) } }
                Text(label).font(.caption).lineLimit(2).minimumScaleFactor(0.8).multilineTextAlignment(.center)
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .disabled(busy)
        .accessibilityLabel(label)
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    private func use(_ item: PhotosPickerItem, wallpaper: Bool = false) async {
        busy = true
        defer { busy = false }
        problem = nil
        guard let data = try? await item.loadTransferable(type: Data.self),
              let ready = await Task.detached(operation: { await LookPhoto.prepare(data, wallpaper: wallpaper) }).value else {
            problem = "This photo can’t be read. Choose another one."
            return
        }
        _ = await store.changeLook(of: device, wallpaper: wallpaper) {
            try await $0.setLookPicture(ready.data, type: ready.type, of: other, image: wallpaper ? .wallpaper : .picture)
        }
    }

    private func change(wallpaper: Bool = false, _ run: @escaping (AgentClient) async throws -> DeviceLook) {
        Task {
            busy = true
            defer { busy = false }
            problem = nil
            _ = await store.changeLook(of: device, wallpaper: wallpaper, run)
        }
    }
}
