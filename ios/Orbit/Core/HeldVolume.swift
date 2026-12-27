// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// A volume slider's value. A refresh every few seconds brings the PC's own level, which must not move the slider
/// under a finger, nor take it back to the old level before the PC has done what was asked.
struct HeldVolume: Equatable {
    private(set) var level: Double
    /// Goes up with every drag, so the end of an earlier one doesn't let go of a later one.
    private var drags = 0
    private var held = false

    init(_ level: Int) { self.level = Double(level) }

    mutating func hold() {
        drags += 1
        held = true
    }

    mutating func drag(to value: Double) { level = min(max(value, 0), 100) }

    /// The finger is up. Pass what this returns to `settle` once the PC has answered and was asked again.
    func released() -> Int { drags }

    mutating func settle(_ drag: Int, at reported: Int) {
        guard drag == drags else { return }
        held = false
        level = Double(reported)
    }

    mutating func heard(_ reported: Int) {
        if !held { level = Double(reported) }
    }
}
