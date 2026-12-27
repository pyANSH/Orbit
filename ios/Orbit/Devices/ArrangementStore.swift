// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import Observation

/// The arrangement of the Devices tab, saved with every change (Core/DeviceArrangement has the rules).
@MainActor
@Observable
final class ArrangementStore {
    private(set) var current: DeviceArrangement
    @ObservationIgnored private let defaults: UserDefaults

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        current = .load(from: defaults)
    }

    func change(_ edit: (inout DeviceArrangement) -> Void) {
        var next = current
        edit(&next)
        guard next != current else { return }
        current = next
        next.save(to: defaults)
    }
}
