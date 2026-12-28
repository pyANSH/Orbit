// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Pairing: scan the PC's QR code in Orbit (works on the home network, no Tailscale), or, for a PC that isn't on
/// this Wi-Fi, type its Tailscale address and the code from its *Add a phone* screen. (No typed code over the home
/// network: finding the PC on the Wi-Fi needs UDP broadcast, which iOS allows only with Apple's multicast entitlement.)
struct PairView: View {
    @EnvironmentObject var store: Store
    @Environment(AppRouter.self) private var router
    @Environment(\.dismiss) private var dismiss
    @State private var host = ""
    @State private var code = ""
    @State private var working = false
    @State private var error: String?
    @State private var showScan = false
    @State private var scanned: PairLink?
    @FocusState private var field: Field?

    private enum Field { case host, code }
    private var ready: Bool { !working && !host.isEmpty && !code.isEmpty }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    VStack(alignment: .leading, spacing: 16) {
                        Text("On the same Wi-Fi, scan the code under **Add a phone** in Orbithread on your computer. You can also use the iPhone Camera app.")
                        Button { showScan = true } label: { Label("Scan the QR code", systemImage: "qrcode.viewfinder") }
                            .buttonStyle(.primary)
                    }
                    .padding(.vertical, 6)
                }
                Section {
                    TextField("Address (100.x.y.z) or name", text: $host)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.next)
                        .focused($field, equals: .host)
                        .onSubmit { field = .code }
                    TextField("Pairing code (ABCD-EFGH)", text: $code)
                        .textInputAutocapitalization(.characters)
                        .autocorrectionDisabled()
                        .submitLabel(.continue)
                        .focused($field, equals: .code)
                        .onSubmit { if ready { Task { await lookup() } } }
                    Button { Task { await lookup() } } label: {
                        HStack {
                            Text("Find this PC")
                            Spacer()
                            if working { ProgressView() }
                        }
                    }
                    .disabled(!ready)
                } header: {
                    Text("Connect with Tailscale")
                } footer: {
                    VStack(alignment: .leading, spacing: 8) {
                        if let error {
                            Label(error, systemImage: "exclamationmark.circle.fill").foregroundStyle(Palette.danger)
                        }
                        Text("The Tailscale app on this iPhone shows the PC’s address and name. The code is under **Add a phone** on the PC.")
                    }
                }
            }
            .panelList()
            .scrollDismissesKeyboard(.interactively)
            .navigationTitle("Connect to your PC")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            }
            // The question comes once the scanner has left the screen: iOS can drop a sheet that opens while it closes.
            .fullScreenCover(isPresented: $showScan, onDismiss: { if let scanned { router.sheet = .confirmPair(scanned) } }) {
                ScanView { link in
                    scanned = link
                    showScan = false
                }
            }
        }
    }

    @MainActor private func lookup() async {
        working = true
        defer { working = false }
        error = nil
        do {
            router.sheet = .confirmPair(try await store.lookup(host: host, code: code))
        } catch {
            self.error = error.localizedDescription
        }
    }
}

/// "Pair with Desk PC (100.x.y.z)?" — shown for every pairing, scanned or typed.
struct ConfirmPairView: View {
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    let link: PairLink
    @State private var working = false
    @State private var error: String?

    var body: some View {
        ScrollView {
            VStack(spacing: 12) {
                Image(systemName: "desktopcomputer").font(.largeTitle).accessibilityHidden(true)
                Text("Pair with \(link.name)?").font(.title2.weight(.semibold))
                Text(link.host.isEmpty ? "On your home network, at \(link.lanIPs.first ?? "an unknown address")" : "Over Tailscale, at \(link.host)")
                    .foregroundStyle(Palette.muted)
                if store.agents.contains(where: { $0.id == link.id }) {
                    Text("This iPhone is already paired with \(link.name). Pairing again replaces the old pairing.").font(.callout)
                }
                if let error {
                    Label(error, systemImage: "exclamationmark.circle.fill").font(.callout).foregroundStyle(Palette.danger)
                }
            }
            .multilineTextAlignment(.center)
            .frame(maxWidth: .infinity)
            .padding(.horizontal, 24)
            .padding(.top, 36)
        }
        .scrollBounceBehavior(.basedOnSize)
        .safeAreaBar(edge: .bottom) {
            VStack(spacing: 4) {
                Button {
                    Task {
                        working = true
                        defer { working = false }
                        do { try await store.pair(link); dismiss() } catch { self.error = error.localizedDescription }
                    }
                } label: {
                    HStack(spacing: 8) {
                        if working { ProgressView().tint(Tokens.accentText) }
                        Text("Pair")
                    }
                }
                .buttonStyle(.primary)
                .disabled(working)
                Button("Cancel", role: .cancel) { dismiss() }.frame(minHeight: 44)
            }
            .padding(.horizontal, 24)
        }
        .presentationDetents([.medium, .large])
    }
}
