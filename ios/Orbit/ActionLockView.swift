// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct ActionLockView: View {
    @State private var selected = ActionAuthentication.selection
    @State private var checking = false
    @State private var error: String?

    var body: some View {
        List {
            Section {
                ForEach(ActionGate.choices, id: \.self) { id in
                    Toggle(label(id), isOn: Binding(get: { selected.contains(id) }, set: { on in
                        checking = true
                        Task {
                            defer { checking = false }
                            do {
                                try await ActionAuthentication.verify()
                                if on { selected.insert(id) } else { selected.remove(id) }
                                ActionAuthentication.selection = selected
                                error = nil
                            } catch { self.error = error.localizedDescription }
                        }
                    }))
                    .disabled(checking)
                }
            } footer: {
                Text("Use Face ID or your passcode before these actions, including in scenes and shortcuts.")
            }
            if let error { Text(error).foregroundStyle(.secondary) }
        }
        .navigationTitle("Action lock")
    }

    private func label(_ id: String) -> String {
        switch id {
        case "screen": return "Screen and remote control"
        case "commands": return "Saved commands"
        default: return Actions.label(id)
        }
    }
}

/// Destroy the viewer on background so it cannot resume a protected session before the next check.
struct ScreenAccess: View {
    let device: Device
    var remote = false
    @Environment(\.scenePhase) private var phase
    @Environment(\.dismiss) private var dismiss
    @State private var authorized = false
    @State private var error: String?

    var body: some View {
        Group {
            if authorized { PCScreenView(device: device, remote: remote) }
            else if let error {
                ContentUnavailableView {
                    Label("Screen locked", systemImage: "lock")
                } description: { Text(error) } actions: {
                    Button("Try again") { self.error = nil }
                    Button("Close") { dismiss() }
                }
            } else {
                ProgressView().task {
                    guard phase != .background else { return }
                    do {
                        try await ActionAuthentication.gate.authorize(["screen"])
                        if phase != .background { authorized = true }
                    } catch { self.error = error.localizedDescription }
                }
            }
        }
        .onChange(of: phase) { _, next in
            if next == .background, ActionAuthentication.selection.contains("screen") {
                authorized = false
                error = "Unlock to resume control."
            }
        }
    }
}
