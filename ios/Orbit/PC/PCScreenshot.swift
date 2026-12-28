// SPDX-License-Identifier: GPL-3.0-or-later
import Photos
import SwiftUI

struct PCScreenshot: View {
    @EnvironmentObject private var store: Store
    @Environment(\.scenePhase) private var phase
    @Environment(\.isSceneCaptured) private var captured
    let device: Device

    private enum Shot {
        case ready, waiting, failed(String), preview(UIImage, Data)
    }

    @State private var shot = Shot.ready
    @State private var attempt = 0
    @State private var saving = false
    @State private var saved = false
    @State private var saveError: String?

    var body: some View {
        ScrollView {
            VStack(spacing: 16) {
                if captured {
                    NoticeRow("Stop recording or mirroring this iPhone to see the screenshot.", icon: "eye.slash")
                } else if phase == .active && !store.orbitOff && Features.isOn("screen") {
                    switch shot {
                    case .ready, .waiting:
                        Panel {
                            RowLabel(device.name, icon: device.symbol, detail: "Waiting for the screenshot…", emphasised: true) {
                                ProgressView()
                            }
                        }
                        Text("Someone at the PC may need to allow the screenshot.")
                            .font(.subheadline).foregroundStyle(Palette.muted)
                    case .failed(let problem):
                        NoticeRow(problem)
                        Button("Try again") {
                            shot = .ready
                            attempt += 1
                        }
                        .buttonStyle(PillButtonStyle())
                    case .preview(let image, let data):
                        preview(image, data)
                    }
                } else if phase == .active {
                    NoticeRow("Screen control is off.")
                }
            }
            .padding(Metrics.margin)
        }
        .navigationTitle("Screenshot")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: attempt) {
            // Returning from Share or the Photos prompt must never request another capture.
            guard case .ready = shot else { return }
            shot = .waiting
            if attempt > 0 && !store.reachable(device) { await store.refresh(force: true) }
            guard !Task.isCancelled, let a = store.agent(device.id), !store.orbitOff,
                  DeviceOffer.screen(device, paired: true, reachable: store.reachable(device)) else {
                shot = .failed(store.whyNot(device) ?? "Screen control is unavailable on \(device.name).")
                return
            }
            do {
                let data = try await ActionAuthentication.gate.screenshot(on: store.client(a))
                guard !Task.isCancelled, case .waiting = shot else { return }
                guard let image = await UIImage(data: data)?.byPreparingForDisplay() else {
                    shot = .failed("Couldn't read the screenshot from \(device.name).")
                    return
                }
                guard !Task.isCancelled, case .waiting = shot else { return }
                shot = .preview(image, data)
            } catch {
                guard !Task.isCancelled, case .waiting = shot else { return }
                shot = .failed(store.pcError(error, from: a))
            }
        }
        .onChange(of: phase) { _, phase in
            if phase == .background, case .waiting = shot {
                shot = .failed("The screenshot was interrupted.")
                attempt += 1 // cancel the open request without starting another
            }
        }
    }

    @ViewBuilder private func preview(_ image: UIImage, _ data: Data) -> some View {
        let picture = Image(uiImage: image)
        picture.resizable().scaledToFit()
            .accessibilityLabel("Screenshot of \(device.name)")
            .privacySensitive()
        Button {
            saving = true
            Task { await save(data) }
        } label: {
            if saving { ProgressView("Saving…").tint(Tokens.accentText) }
            else { Label(saved ? "Saved to Photos" : "Save to Photos", systemImage: saved ? "checkmark" : "photo") }
        }
        .buttonStyle(.primary)
        .disabled(saving || saved)
        if let saveError { NoticeRow(saveError) }
        Panel {
            Button {
                UIPasteboard.general.image = image
                store.toast = "Screenshot copied"
            } label: {
                RowLabel("Copy screenshot", icon: "doc.on.doc")
            }
            RowDivider()
            ShareLink(item: picture, preview: SharePreview("Screenshot of \(device.name)", image: picture)) {
                RowLabel("Share screenshot", icon: "square.and.arrow.up")
            }
        }
        .buttonStyle(.plain)
    }

    private func save(_ data: Data) async {
        defer { saving = false }
        saveError = nil
        guard await PHPhotoLibrary.requestAuthorization(for: .addOnly) == .authorized else {
            saveError = "Allow Orbithread to add photos in Settings, then try again."
            return
        }
        guard !store.orbitOff, Features.isOn("screen") else { return }
        do {
            try await PHPhotoLibrary.shared().performChanges {
                PHAssetCreationRequest.forAsset().addResource(with: .photo, data: data, options: nil)
            }
            saved = true
        } catch {
            saveError = error.localizedDescription
        }
    }
}
