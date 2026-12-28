// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Cancel acts on the PC's one pending timer. Replace the offer when this phone replaces that timer.
@MainActor @Observable
final class PowerUndo {
    struct Offer: Identifiable {
        let id = UUID()
        let deviceID: String
        let action: String
        let expires: Date
    }

    private(set) var offers: [Offer] = []

    func accepted(_ action: String, on device: Device, undo: Bool, started: Date) {
        guard action == "cancel" || ActionTimes.timers.contains(action) else { return }
        offers.removeAll { $0.deviceID == device.id }
        guard undo else { return }
        let expires = min(Date().addingTimeInterval(ActionTimes.undoWindow),
                          started.addingTimeInterval(Double(ActionTimes.undoDelay)))
        let offer = Offer(deviceID: device.id, action: action, expires: expires)
        offers.append(offer)
        Task {
            try? await Task.sleep(for: .seconds(max(0, expires.timeIntervalSinceNow)))
            offers.removeAll { $0.id == offer.id }
        }
    }
}

struct PowerUndoBar: View {
    @EnvironmentObject private var store: Store

    var body: some View {
        if !store.orbitOff {
            ForEach(store.powerUndo.offers) { offer in
                if let d = store.devices.first(where: { $0.id == offer.deviceID }), store.isPaired(d),
                   d.pending == nil || d.pending?.action == offer.action {
                    HStack {
                        Text("\(DeviceStatus.pendingVerb(offer.action)) \(d.name)")
                        Button("Undo") {
                            guard Date() < offer.expires else { return }
                            Task { await store.run("cancel", on: d) }
                        }
                        .buttonStyle(PillButtonStyle())
                        .disabled(store.isBusy("cancel", on: d))
                        .accessibilityLabel("Undo \(Actions.label(offer.action)) on \(d.name)")
                    }
                    .padding(8)
                    .glassEffect(.regular, in: .rect(cornerRadius: 22))
                    .padding(.horizontal, Metrics.margin)
                }
            }
        }
    }
}
