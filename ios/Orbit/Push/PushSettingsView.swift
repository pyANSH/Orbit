// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Settings → "Notifications while closed": iPhone push through a relay (docs/PROTOCOL.md 44), a preview, off by
/// default. It needs a relay someone runs (orbit-relay, agent/cmd/orbit-relay) and a build signed for push.
/// It is the page of the feature "Notifications while closed" (Settings → Features → its row): its switch is the
/// feature's switch, and while it is off the relay's address is typed here, before it can turn on.
@MainActor
struct PushSettingsSection: View {
    @ObservedObject private var push = PushCenter.shared
    @ObservedObject private var calls = AgentCallCenter.shared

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
                if let why = AgentCallCenter.unavailable {
                    Text(why).font(.footnote).foregroundStyle(.secondary)
                } else {
                    Toggle("Agent calls ring like a phone call", isOn: Binding(get: { calls.on }, set: { on in
                        Task { await calls.set(on) }
                    }))
                    .disabled(push.working)
                }
                ForEach(ExtraPush.allCases, id: \.rawValue) { kind in
                    Toggle(kind.label, isOn: Binding(get: { push.kinds.contains(kind.rawValue) }, set: { push.set(kind, on: $0) }))
                        .disabled(push.working || (kind != .notification && !Features.isOn("alerts")))
                }
                if !Features.isOn("alerts") {
                    Text("Turn on Battery alerts in Features to receive device and left-behind alerts.").font(.footnote)
                }
                Button("Register again") { Task { await push.sync(force: true) } }
                    .disabled(push.working)
            }
        } header: {
            Text("Notifications while closed (preview)")
        } footer: {
            Text("Your PCs send the alerts you choose, agent questions, links, text, files and Find my phone through a relay to Apple’s push service, end-to-end encrypted: only this iPhone can read them. The relay and Apple see that something came, when, how big and whether it is a call. Orbithread runs no relay: use one you or someone you trust runs. Turn on iPhone push in Orbithread on each PC too (Settings → Labs). An agent’s call speaks its question; you answer on the screen. Calls and Find my phone follow the silent switch and Focus.")
        }
    }
}
