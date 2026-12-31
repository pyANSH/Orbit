// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import SwiftUI
import UIKit

/// The first page (and Settings → Permissions and privacy): everything the iPhone app needs, in one place, with
/// what it is for and its state, and the privacy promise. Nothing is forced: Continue is always there.
///
/// On iPhone, Orbit needs nothing up front (HOMEFIRST): it reaches your PCs on your home Wi-Fi, shows nothing while
/// closed unless you turn on push, and reads the clipboard only through the system Paste button (so no paste
/// prompt) or with Clipboard sync on. Permissions are asked only when a feature needs them: the camera when the pairing scanner opens, Local
/// Network the first time Orbit connects on your Wi-Fi, the microphone when the iPhone is used as a PC's microphone,
/// and notifications when push is turned on. Tailscale is the optional "Away from home" line.
struct PermissionsView: View {
    /// The Tailscale app on the App Store (it shows Open when it is installed).
    static let tailscaleURL = URL(string: "https://apps.apple.com/app/tailscale/id1470499037")!

    let firstRun: Bool
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var phase
    @State private var showDetails = false

    var body: some View {
        NavigationStack {
            List {
                Section {
                    VStack(alignment: .leading, spacing: 10) {
                        Label("Private by design", systemImage: "lock.shield").font(.headline)
                        Text(Privacy.line).font(.subheadline)
                        Button("What leaves this device") { showDetails = true }
                            .font(.subheadline.weight(.semibold))
                            .buttonStyle(.borderless)
                    }
                    .padding(.vertical, 4)
                }
                Section("Asked only when you use them") {
                    PermissionRow(icon: "camera", title: "Camera",
                                  why: "Scan a pairing code or use this iPhone as a webcam when you approve a PC's request.",
                                  state: cameraState)
                    PermissionRow(icon: "wifi", title: "Local Network",
                                  why: "Connect to PCs on your Wi-Fi. iOS asks the first time you connect.",
                                  state: .init(store.home.enabled ? "Home network on" : "Home network off"))
                    MicPushPermissionRows()
                    if Features.isOn("clipboard") {
                        PermissionRow(icon: "doc.on.clipboard", title: "Paste from other apps",
                                      why: "For Clipboard sync. Set it to Allow and iOS stops asking each time.",
                                      state: .init(store.pasteAsks ? "Asks each time" : "In iPhone Settings"),
                                      action: ("Open iPhone Settings", openSettings))
                    }
                }
                Section("Optional") {
                    // HOMEFIRST: the only place that says what Tailscale adds.
                    let away = Away.available(tailscaleUp: store.tailscaleUp)
                    PermissionRow(icon: "globe", title: "Away from home", why: Away.how,
                                  state: away ? .init("On", .good) : .init("Off"),
                                  action: away ? nil : ("Get Tailscale", { openURL(Self.tailscaleURL) }))
                }
                Section {
                    Text("Orbithread for iPhone doesn’t ask for location, contacts or Bluetooth. It asks for your calendar only if you turn on Calendar, for photos only if you send screenshots to your PCs or save theirs, and for Face ID only if you lock actions. It reads your clipboard only when you tap Paste or turn on Clipboard sync.")
                        .font(.subheadline)
                    if !firstRun { Button("Open Orbithread in iPhone Settings") { openSettings() } }
                } header: {
                    Text("Other permissions")
                }
            }
            .panelList()
            // Always in reach: the list is longer than the screen.
            .safeAreaBar(edge: .bottom) {
                if firstRun {
                    Button("Continue", action: finish)
                        .buttonStyle(.primary)
                        .padding(.horizontal, Metrics.margin)
                        .padding(.vertical, 8)
                }
            }
            .toolbar {
                if !firstRun { ToolbarItem(placement: .confirmationAction) { Button("Done", action: finish) } }
            }
            .navigationTitle(firstRun ? "Welcome to Orbithread" : "Permissions and privacy")
            .navigationBarTitleDisplayMode(.inline)
            .sheet(isPresented: $showDetails) { PrivacyDetailsView() }
            .task(id: phase) {
                // Coming back from the Tailscale app: show the Away from home line's new state at once, then keep it current.
                guard phase == .active else { return }
                while !Task.isCancelled {
                    await store.checkTailscale()
                    try? await Task.sleep(nanoseconds: 2_000_000_000)
                }
            }
        }
    }
}

extension PermissionsView {
    private func finish() {
        store.welcomeDone = true
        dismiss()
    }

    private func openSettings() {
        if let u = URL(string: UIApplication.openSettingsURLString) { openURL(u) }
    }

    private var cameraState: PermissionRow.Status {
        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized: .allowed
        case .denied, .restricted: .refused
        default: .notAsked
        }
    }
}

/// One permission: what it is for, where it stands, and a button when there is something to do. Only a permission that
/// was refused stands out; one that iOS hasn't asked for yet is as it should be. (iOS doesn't tell apps whether Local
/// Network was allowed, so that row says what Orbithread knows.)
struct PermissionRow: View {
    struct Status: Equatable {
        enum Tone { case quiet, good, refused }
        let text: String
        let tone: Tone

        init(_ text: String, _ tone: Tone = .quiet) {
            self.text = text
            self.tone = tone
        }

        static let allowed = Status("Allowed", .good)
        static let refused = Status("Not allowed", .refused)
        static let notAsked = Status("Not asked yet")
    }

    let icon: String
    let title: String
    let why: String
    let state: Status
    /// Without one, a refused permission offers iPhone Settings, the only place to allow it again.
    var action: (title: String, run: () -> Void)?
    @Environment(\.openURL) private var openURL

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            VStack(alignment: .leading, spacing: 6) {
                ViewThatFits(in: .horizontal) {
                    HStack {
                        name
                        Spacer(minLength: 8)
                        status
                    }
                    VStack(alignment: .leading, spacing: 4) {
                        name
                        status
                    }
                }
                Text(why).font(.subheadline).foregroundStyle(Palette.muted)
            }
            .accessibilityElement(children: .combine)
            if let action {
                button(action.title, run: action.run)
            } else if state.tone == .refused {
                button("Open iPhone Settings") {
                    if let u = URL(string: UIApplication.openSettingsURLString) { openURL(u) }
                }
            }
        }
        .padding(.vertical, 4)
    }

    private var name: some View { Label(title, systemImage: icon).font(.body.weight(.semibold)) }

    @ViewBuilder private var status: some View {
        switch state.tone {
        case .quiet: Text(state.text).font(.footnote).foregroundStyle(Palette.muted)
        case .good: Label(state.text, systemImage: "checkmark.circle.fill").font(.footnote.weight(.semibold)).foregroundStyle(Palette.live)
        case .refused: Label(state.text, systemImage: "exclamationmark.circle.fill").font(.footnote.weight(.semibold)).foregroundStyle(Palette.warn)
        }
    }

    private func button(_ title: String, run: @escaping () -> Void) -> some View {
        Button(title, action: run).font(.subheadline.weight(.semibold)).buttonStyle(.borderless)
    }
}

/// "What leaves this device" (docs/TRANSPARENCY.md, iPhone).
struct PrivacyDetailsView: View {
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List {
                Section {
                    Text(Privacy.line).font(.subheadline)
                }
                ForEach(Privacy.details) { d in
                    Section(d.title) {
                        Text(d.text).font(.footnote)
                    }
                }
            }
            .panelList()
            .navigationTitle("What leaves this device")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
    }
}
