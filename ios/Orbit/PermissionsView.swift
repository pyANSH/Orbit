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
                        Label("Private by design", systemImage: "lock.shield.fill")
                            .font(.headline)
                            .foregroundStyle(.green)
                        Text(Privacy.line)
                            .font(.subheadline)
                        Button("What leaves this device") { showDetails = true }
                            .font(.footnote.weight(.semibold))
                            .buttonStyle(.borderless)
                    }
                    .padding(.vertical, 4)
                }
                Section {
                    MicPushPermissionRows()
                } header: {
                    Text("What Orbithread can use")
                }
                Section {
                    AskedRow(icon: "camera", title: "Camera",
                             why: "To scan the pairing code your PC shows, and as a PC’s camera when that PC asks and you allow it. Asked the first time.",
                             state: cameraState)
                    AskedRow(icon: "wifi", title: "Local Network",
                             why: "To reach your PCs over your home Wi-Fi. Asked the first time Orbithread connects there.",
                             state: store.home.enabled ? "Home network on" : "Home network off")
                } header: {
                    Text("Asked when needed")
                }
                Section {
                    // HOMEFIRST: optional, the only place that says what Tailscale adds.
                    AskedRow(icon: "globe", title: "Away from home",
                             why: Away.how,
                             state: Away.available(tailscaleUp: store.tailscaleUp) ? "On" : "Off")
                    if !Away.available(tailscaleUp: store.tailscaleUp) {
                        Button("Get Tailscale") { openURL(Self.tailscaleURL) }
                            .font(.footnote.weight(.semibold))
                    }
                } header: {
                    Text("Optional")
                }
                Section {
                    VStack(alignment: .leading, spacing: 8) {
                        Text("No other permissions")
                            .font(.subheadline.weight(.semibold))
                        Text("Orbithread for iPhone doesn’t ask for location, contacts or Bluetooth. It asks for your calendar and photos only if you turn on Calendar or Screenshots to your PCs, and reads your clipboard only when you tap Paste or turn on Clipboard sync.")
                            .font(.footnote).foregroundStyle(.secondary)
                    }
                    .padding(.vertical, 2)
                    Button("Orbithread in iPhone Settings") {
                        if let u = URL(string: UIApplication.openSettingsURLString) { openURL(u) }
                    }
                    .font(.footnote)
                }
                Section {
                    Button {
                        store.welcomeDone = true
                        dismiss()
                    } label: {
                        Text(firstRun ? "Continue" : "Done").frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
                }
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

/// A permission iOS asks for only when its feature is used: what it is for and where it stands (iOS doesn't tell
/// apps whether Local Network was allowed, so that row says what Orbit knows).
struct AskedRow: View {
    let icon: String
    let title: String
    let why: String
    let state: String

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Label(title, systemImage: icon).font(.body.weight(.semibold))
                Spacer()
                Text(state).font(.caption.weight(.semibold)).foregroundStyle(.secondary)
            }
            Text(why).font(.footnote).foregroundStyle(.secondary)
        }
        .padding(.vertical, 4)
    }
}

extension PermissionsView {
    var cameraState: String {
        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized: return "Allowed"
        case .denied, .restricted: return "Not allowed"
        default: return "Not asked"
        }
    }
}

/// One row: what it is, what it is for, its state, and a button when there is something to do.
struct PermissionRow: View {
    enum Status: Equatable {
        case on
        case off(onText: String)
        case allowed
    }

    let icon: String
    let title: String
    let why: String
    let state: Status
    let action: () -> Void
    let actionTitle: () -> String?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Label(title, systemImage: icon).font(.body.weight(.semibold))
                Spacer()
                switch state {
                case .on:
                    Label("Connected", systemImage: "checkmark.circle.fill")
                        .font(.caption.weight(.semibold)).foregroundStyle(.green)
                case .off(let text):
                    Label(text, systemImage: "exclamationmark.circle.fill")
                        .font(.caption.weight(.semibold)).foregroundStyle(.orange)
                case .allowed:
                    Label("Allowed", systemImage: "checkmark.circle.fill")
                        .font(.caption.weight(.semibold)).foregroundStyle(.green)
                }
            }
            Text(why).font(.footnote).foregroundStyle(.secondary)
            if let t = actionTitle() {
                Button(t, action: action)
                    .font(.footnote.weight(.semibold))
                    .buttonStyle(.borderless)
            }
        }
        .padding(.vertical, 4)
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
            .navigationTitle("What leaves this device")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
    }
}
