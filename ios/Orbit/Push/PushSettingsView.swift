// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Settings → "Notifications while closed": iPhone push through a relay (docs/PROTOCOL.md 44), a preview, off by
/// default. It needs a relay someone runs (orbit-relay, agent/cmd/orbit-relay) and a build signed for push.
/// It is the page of the feature "Notifications while closed" (Settings → Features → its row): its switch is the
/// feature's switch, and while it is off the relay's address is typed here, before it can turn on.
@MainActor
struct PushSettingsSection: View {
    @ObservedObject private var push = PushCenter.shared

    var body: some View {
        Section {
            Toggle("Notifications while closed", isOn: Binding(get: { push.on }, set: { on in
                Task {
                    if on { await push.turnOn() } else { await push.turnOff() }
                }
            }))
            .disabled(push.working)
            if !push.on {
                TextField("Relay address (https://…)", text: $push.relay)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)
            }
            if let s = push.status {
                Text(s).font(.footnote).foregroundStyle(.secondary)
            }
            if push.on {
                Button("Register again") { Task { await push.sync(force: true) } }
                    .disabled(push.working)
            }
        } header: {
            Text("Notifications while closed (preview)")
        } footer: {
            Text("Your PCs send agent questions, links, text, files and Find my phone through a relay to Apple’s push service, end-to-end encrypted: only this iPhone can read them. Turn on iPhone push in Orbithread on each PC too (Settings → Labs). Find my phone can’t ring through the silent switch.")
        }
    }
}
