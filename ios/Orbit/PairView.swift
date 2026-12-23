// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Pairing: scan the PC's QR code in Orbit (works on the home network, no Tailscale), or, for a PC that isn't on
/// this Wi-Fi, type its Tailscale address and the code from its *Add a phone* screen. (No typed code over the home
/// network: finding the PC on the Wi-Fi needs UDP broadcast, which iOS allows only with Apple's multicast entitlement.)
struct PairView: View {
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    @State private var host = ""
    @State private var code = ""
    @State private var working = false
    @State private var error: String?
    @State private var showScan = false

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Button { showScan = true } label: {
                        Label("Scan the QR code", systemImage: "qrcode.viewfinder")
                    }
                } footer: {
                    Text("On your PC, open Orbithread, then **Add a phone**, and scan its code here or with this iPhone's Camera, on the same Wi-Fi. No account needed.")
                }
                Section {
                    TextField("Tailscale address or name", text: $host)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("Pairing code (ABCD-EFGH)", text: $code)
                        .textInputAutocapitalization(.characters)
                        .autocorrectionDisabled()
                } header: {
                    Text("Or, away from home: a Tailscale address")
                } footer: {
                    Text("The PC's address (100.x.y.z) or name is in the Tailscale app on this iPhone, under the PC.")
                }
                if let error {
                    Section { Text(error).foregroundStyle(.red).font(.callout) }
                }
                Section {
                    Button {
                        Task { await lookup() }
                    } label: {
                        HStack {
                            Text("Continue")
                            if working { Spacer(); ProgressView() }
                        }
                    }
                    .disabled(working || host.isEmpty || code.isEmpty)
                }
            }
            .navigationTitle("Connect to your PC")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            }
            .fullScreenCover(isPresented: $showScan) {
                ScanView { link in
                    showScan = false
                    dismiss()
                    Task { @MainActor in
                        // Let the scanner and this sheet finish closing before the confirmation sheet opens.
                        try? await Task.sleep(nanoseconds: 700_000_000)
                        store.pendingLink = link
                    }
                }
            }
        }
    }

    @MainActor private func lookup() async {
        working = true
        defer { working = false }
        error = nil
        do {
            let link = try await store.lookup(host: host, code: code)
            dismiss()
            // Let this sheet finish closing before the confirmation sheet opens.
            try? await Task.sleep(nanoseconds: 600_000_000)
            store.pendingLink = link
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
        VStack(spacing: 18) {
            Image(systemName: "desktopcomputer").font(.system(size: 44)).padding(.top, 28)
            Text("Pair with \(link.name)?").font(.title2.weight(.semibold)).multilineTextAlignment(.center)
            Text(link.host.isEmpty ? "\(link.lanIPs.first ?? "") · Home network" : link.host)
                .font(.body.monospaced()).foregroundStyle(.secondary)
            if store.agents.contains(where: { $0.id == link.id }) {
                Text("This iPhone is already paired with \(link.name). Pairing again replaces the old pairing.")
                    .font(.callout).foregroundStyle(.orange).multilineTextAlignment(.center)
            }
            if let error { Text(error).font(.callout).foregroundStyle(.red).multilineTextAlignment(.center) }
            Spacer()
            Button {
                Task {
                    working = true
                    defer { working = false }
                    do { try await store.pair(link); dismiss() } catch { self.error = error.localizedDescription }
                }
            } label: {
                HStack {
                    if working { ProgressView() }
                    Text("Pair")
                }
                .frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent).controlSize(.large).disabled(working)
            Button("Cancel", role: .cancel) { dismiss() }
        }
        .padding(24)
        .presentationDetents([.medium])
    }
}

