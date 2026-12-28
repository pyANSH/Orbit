// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Check once for a scene, even if it contains several protected steps.
struct ActionGate {
    static let key = "lockedActions"
    static let choices = ["shutdown", "restart", "logoff", "hibernate", "sleep", "screen", "commands"]

    var protected: Set<String>
    var check: () async throws -> Void

    static func category(_ action: String) -> String {
        if action.hasPrefix("custom:") { return "commands" }
        if action == "touchpad" { return "screen" }
        return action
    }

    func authorize(_ actions: [String]) async throws {
        if actions.contains(where: { protected.contains(Self.category($0)) }) {
            try await check()
        }
        try Task.checkCancellation()
    }
}
