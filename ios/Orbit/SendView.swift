// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Send text or a link to one PC or to every device (PROTOCOL 10): text arrives as a shared message, a link is
/// offered there with Open. The clipboard is read only through the system Paste button, so iOS never asks.
struct SendView: View {
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var to: String
    @State private var sending = false

    /// `to`: a PC's id, or nil for every device.
    init(to: String? = nil) { _to = State(initialValue: to ?? "*") }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Text or a link", text: $text, axis: .vertical)
                        .lineLimit(3...10)
                        .autocorrectionDisabled()
                    PasteButton(payloadType: String.self) { strings in
                        let s = strings.first ?? ""
                        Task { @MainActor in text = s }
                    }
                } footer: {
                    Text("Shared text leaves the PC clipboard unchanged. Links open on the PC when you choose.")
                }
                Section("Send to") {
                    Picker("Send to", selection: $to) {
                        Text("All your devices").tag("*")
                        ForEach(store.agents) { a in Text(a.name).tag(a.id) }
                    }
                    .pickerStyle(.inline)
                    .labelsHidden()
                }
            }
            .panelList()
            .scrollDismissesKeyboard(.interactively)
            .disabled(sending)
            .navigationTitle("Send")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    if sending {
                        ProgressView()
                    } else {
                        Button("Send") {
                            Task {
                                sending = true
                                defer { sending = false }
                                if await store.send(text, to: to, clipboard: false) { dismiss() }
                            }
                        }
                        .disabled(text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }
            }
        }
    }
}

/// A PC is ringing this iPhone (PROTOCOL 10 `ring`, Find my phone): only while the app is open, for up to 30 s.
struct RingView: View {
    @EnvironmentObject var store: Store

    var body: some View {
        VStack(spacing: 24) {
            Spacer()
            Image(systemName: "bell.and.waves.left.and.right.fill")
                .font(.system(size: 72))
                .foregroundStyle(.orange)
            Text("\(store.inbox.ringingFrom ?? "Your PC") is ringing this iPhone")
                .font(.title2.weight(.semibold))
                .multilineTextAlignment(.center)
            Spacer()
            Button {
                store.stopRinging()
            } label: {
                Text("Stop")
            }
            .buttonStyle(.primary)
        }
        .padding(32)
        .task {
            // A system alert sound with vibration every 2 s (it follows the ring / silent switch), until Stop,
            // ring_stop or 30 s.
            while !Task.isCancelled, store.inbox.isRinging(Date()) {
                Ringer.play()
                store.rang() // the sound plays: the PC that rang hears so once (PROTOCOL 50)
                try? await Task.sleep(nanoseconds: 2_000_000_000)
            }
            store.stopRinging()
        }
    }
}
