// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import Network
import Photos
import SwiftUI
import UIKit

/// First launch and Settings share these optional permission checks.
struct PermissionsView: View {
    /// The Tailscale app on the App Store (it shows Open when it is installed).
    static let tailscaleURL = URL(string: "https://apps.apple.com/app/tailscale/id1470499037")!

    let firstRun: Bool
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var phase
    @State private var showDetails = false
    @State private var camera = AVCaptureDevice.authorizationStatus(for: .video)
    @State private var readPhotos = PHPhotoLibrary.authorizationStatus(for: .readWrite)
    @State private var addPhotos = PHPhotoLibrary.authorizationStatus(for: .addOnly)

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
                Section("Connect to your PCs") {
                    LocalNetworkRow(home: store.home)
                    PermissionRow(icon: "camera", title: "Camera",
                                  why: "Scan a pairing code or share this camera with a PC. Approve each camera request here on your iPhone.",
                                  state: cameraState,
                                  action: camera == .notDetermined ? ("Allow camera", askCamera) : nil)
                    MicPushPermissionRows()
                }
                Section("Files and screenshots") {
                    Text("Keep Orbithread open to receive files and links. Files go to On My iPhone in the Files app. Large transfers wait for you to tap Save.")
                        .font(.subheadline)
                    PermissionRow(icon: "photo", title: "Add to Photos",
                                  why: "Save screenshots from your PCs.",
                                  state: photoState(addPhotos),
                                  action: addPhotos == .notDetermined ? ("Allow saving photos", { askPhotos(.addOnly) }) : nil)
                    PermissionRow(icon: "photo.on.rectangle", title: "Full Photos access",
                                  why: "Send new screenshots to a PC when you turn on Screenshots to your PCs. This needs full access.",
                                  state: photoState(readPhotos),
                                  action: readPhotos == .notDetermined ? ("Allow photo access", { askPhotos(.readWrite) }) : nil)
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
                    Text("Orbithread doesn't use location, contacts or Bluetooth on iPhone. It asks for your calendar when you turn on Calendar and for Face ID when you lock actions. It reads your clipboard when you tap Paste or turn on Clipboard sync.")
                        .font(.subheadline)
                    Button("Open Orbithread in iPhone Settings") { openSettings() }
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
                camera = AVCaptureDevice.authorizationStatus(for: .video)
                refreshPhotos()
                while !Task.isCancelled {
                    store.checkTailscale()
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

    private func askCamera() {
        Task {
            _ = await AVCaptureDevice.requestAccess(for: .video)
            camera = AVCaptureDevice.authorizationStatus(for: .video)
        }
    }

    private func refreshPhotos() {
        readPhotos = PHPhotoLibrary.authorizationStatus(for: .readWrite)
        addPhotos = PHPhotoLibrary.authorizationStatus(for: .addOnly)
    }

    private func askPhotos(_ access: PHAccessLevel) {
        Task {
            _ = await PHPhotoLibrary.requestAuthorization(for: access)
            refreshPhotos()
        }
    }

    private func photoState(_ value: PHAuthorizationStatus) -> PermissionRow.Status {
        switch value {
        case .authorized: .allowed
        case .notDetermined: .notAsked
        case .limited: .init("Limited access", .refused)
        default: .refused
        }
    }

    private var cameraState: PermissionRow.Status {
        switch camera {
        case .authorized: .allowed
        case .denied, .restricted: .refused
        default: .notAsked
        }
    }
}

/// iOS has no Local Network authorization getter. Check only on a tap, using a declared
/// Bonjour service type. Never use discovery results to select or trust a PC.
private struct LocalNetworkRow: View {
    @ObservedObject var home: HomeNetwork
    @State private var browser: NWBrowser?
    @State private var result = PermissionRow.Status("Not checked")
    @Environment(\.scenePhase) private var phase

    var body: some View {
        let connected = home.enabled && home.answered.values.contains { $0 > Date() }
        let state: PermissionRow.Status = connected ? .allowed : result
        PermissionRow(icon: "wifi", title: "Local network",
                      why: home.enabled ? "Connect to paired PCs on Wi-Fi. iOS also asks the first time you connect."
                                        : "Home network is off. Turn it on in Connections to use Wi-Fi.",
                      state: state,
                      action: state.tone == .quiet && browser == nil ? ("Check local network", check) : nil)
            .onDisappear { browser?.cancel(); browser = nil }
            .onChange(of: phase) { previous, _ in
                if previous == .background {
                    browser?.cancel()
                    browser = nil
                    result = .init("Not checked")
                }
            }
    }

    private func check() {
        let probe = NWBrowser(for: .bonjour(type: "_orbithread._tcp", domain: "local."), using: .tcp)
        result = .init("Checking…")
        browser = probe
        probe.stateUpdateHandler = { [weak probe] state in
            Task { @MainActor in
                guard let probe, browser === probe else { return }
                switch state {
                case .waiting(.dns(let code)), .failed(.dns(let code)):
                    result = code == Int32(kDNSServiceErr_PolicyDenied) ? .refused : .init("Check your Wi-Fi")
                case .ready:
                    // Policy errors may follow readiness. Keep listening while this row is visible.
                    result = .init("Ready", .good)
                    return
                case .waiting, .failed:
                    result = .init("Check your Wi-Fi")
                default: return
                }
                probe.cancel()
                browser = nil
            }
        }
        probe.start(queue: .main)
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
