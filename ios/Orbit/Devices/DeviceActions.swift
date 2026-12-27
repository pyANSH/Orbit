// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// Running a device's action from a tile, a row's button or a menu. The ones that end someone's work ask first.

/// A destructive action waiting for a yes. It keeps its device: the view that asks may show another one by then.
struct AskedAction: Equatable {
    let action: String
    let device: Device
}

extension Store {
    /// Runs `action`, or puts it in `asking` for the question of `asksFirst`.
    func start(_ action: String, on d: Device, asking: Binding<AskedAction?>) {
        if Actions.destructive.contains(action) {
            asking.wrappedValue = AskedAction(action: action, device: d)
        } else {
            Task { await run(action, on: d) }
        }
    }

    func isBusy(_ action: String, on d: Device) -> Bool { busy.contains("\(d.id)/\(action)") }
}

extension View {
    /// The question before a destructive action.
    func asksFirst(_ asking: Binding<AskedAction?>) -> some View { modifier(ActionQuestion(asking: asking)) }
}

private struct ActionQuestion: ViewModifier {
    @EnvironmentObject private var store: Store
    @Binding var asking: AskedAction?

    func body(content: Content) -> some View {
        content.confirmationDialog(asking.map { "\(label($0)) \($0.device.name)?" } ?? "",
                                   isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }),
                                   titleVisibility: .visible, presenting: asking) { asked in
            Button(label(asked), role: .destructive) { Task { await store.run(asked.action, on: asked.device) } }
        }
    }

    private func label(_ a: AskedAction) -> String { Actions.label(a.action, custom: a.device.customActions) }
}

/// Menu entries for `plain`, and the ones that ask first apart under them.
struct ActionMenuItems: View {
    @EnvironmentObject private var store: Store
    let device: Device
    let plain: [String]
    let destructive: [String]
    @Binding var asking: AskedAction?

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
    @Binding var asking: AskedAction?

    var body: some View {
        let label = Actions.label(action, custom: device.customActions)
        ActionTile(label: label, icon: Actions.symbol(action), busy: store.isBusy(action, on: device)) {
            store.start(action, on: device, asking: $asking)
        }
        .accessibilityLabel("\(label) \(device.name)")
    }
}
