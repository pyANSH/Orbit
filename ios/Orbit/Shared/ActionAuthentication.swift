// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import LocalAuthentication

enum ActionAuthentication {
    static var selection: Set<String> {
        get { Set(OrbitOff.store.stringArray(forKey: ActionGate.key) ?? []) }
        set { OrbitOff.store.set(newValue.sorted(), forKey: ActionGate.key) }
    }

    static func verify() async throws {
        let context = LAContext()
        guard try await context.evaluatePolicy(.deviceOwnerAuthentication,
                                               localizedReason: "Confirm this Orbithread action.") else {
            throw CancellationError()
        }
    }

    static func authorize(_ actions: [String]) async throws {
        try await ActionGate(protected: selection, check: verify).authorize(actions)
    }
}
