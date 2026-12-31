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
                    Toggle(isOn: Binding(get: { selected.contains(id) }, set: { on in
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
                    })) {
                        Label(label(id), systemImage: id == "screen" ? "display" : id == "commands" ? "terminal" : Actions.symbol(id))
                            .frame(minHeight: 36)
                    }
                    .disabled(checking)
                }
            } header: {
                ListHeading("Require authentication")
            } footer: {
                Text("Use Face ID or your passcode before these actions, including in scenes and shortcuts.")
            }
            if let error { NoticeRow(error).panelRow() }
        }
        .panelList()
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
    /// The viewer exists. It stays, covered, while its picture floats over other apps.
    @State private var opened = false
    @State private var unlocked = false
    @State private var floats = false
    @State private var error: String?

    var body: some View {
        ZStack {
            if opened {
                PCScreenView(device: device, remote: remote, covered: !unlocked, floats: $floats)
                    .accessibilityHidden(!unlocked)
            }
            if !unlocked {
                lock
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(Color(uiColor: .systemBackground).ignoresSafeArea())
            }
        }
        .onChange(of: phase) { _, next in
            if next == .background, ActionAuthentication.selection.contains("screen") {
                unlocked = false
                if !floats { opened = false }
                error = "Unlock to resume control."
            }
        }
        // The picture was closed from outside the app: nothing shows the PC any more.
        .onChange(of: floats) { _, on in
            if !on, !unlocked, phase == .background { opened = false }
        }
    }

    @ViewBuilder private var lock: some View {
        if let error {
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
                    if phase != .background {
                        opened = true
                        unlocked = true
                    }
                } catch { self.error = error.localizedDescription }
            }
        }
    }
}
