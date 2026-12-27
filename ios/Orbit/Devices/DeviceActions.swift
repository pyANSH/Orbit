// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// Running a device's action from a tile, a row's button or a menu. The ones that end someone's work ask first.

extension Store {
    /// Runs `action`, or puts it in `asking` for the question of `asksFirst`.
    func start(_ action: String, on d: Device, asking: Binding<String?>) {
        if Actions.destructive.contains(action) {
            asking.wrappedValue = action
        } else {
            Task { await run(action, on: d) }
        }
    }

    func isBusy(_ action: String, on d: Device) -> Bool { busy.contains("\(d.id)/\(action)") }
}

extension View {
    /// The question before a destructive action on `d`.
    func asksFirst(_ asking: Binding<String?>, on d: Device) -> some View { modifier(ActionQuestion(asking: asking, device: d)) }
}

private struct ActionQuestion: ViewModifier {
    @EnvironmentObject private var store: Store
    @Binding var asking: String?
    let device: Device

    func body(content: Content) -> some View {
        content.confirmationDialog(asking.map { "\(Actions.label($0, custom: device.customActions)) \(device.name)?" } ?? "",
                                   isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }),
                                   titleVisibility: .visible, presenting: asking) { action in
            Button(Actions.label(action, custom: device.customActions), role: .destructive) {
                Task { await store.run(action, on: device) }
            }
        }
    }
}

/// Menu entries for `plain`, and the ones that ask first apart under them.
struct ActionMenuItems: View {
    @EnvironmentObject private var store: Store
    let device: Device
    let plain: [String]
    let destructive: [String]
    @Binding var asking: String?

    var body: some View {
        ForEach(plain, id: \.self) { item($0) }
        if !destructive.isEmpty {
            Section { ForEach(destructive, id: \.self) { item($0) } }
        }
    }

    private func item(_ action: String) -> some View {
        Button(Actions.label(action, custom: device.customActions), systemImage: Actions.symbol(action),
               role: Actions.destructive.contains(action) ? .destructive : nil) {
            store.start(action, on: device, asking: $asking)
        }
    }
}

/// An action as a tile.
struct DeviceActionTile: View {
    @EnvironmentObject private var store: Store
    let action: String
    let device: Device
    @Binding var asking: String?

    var body: some View {
        let label = Actions.label(action, custom: device.customActions)
        ActionTile(label: label, icon: Actions.symbol(action), busy: store.isBusy(action, on: device)) {
            store.start(action, on: device, asking: $asking)
        }
        .accessibilityLabel("\(label) \(device.name)")
    }
}
