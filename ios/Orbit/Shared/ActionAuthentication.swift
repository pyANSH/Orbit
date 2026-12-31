// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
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

    static var gate: ActionGate { ActionGate(protected: selection, check: verify) }
}

extension AppIntent {
    /// A widget extension or a background automation may not be able to present Local Authentication.
    func foregroundForAction() async throws {
        let mode = systemContext.currentMode
        guard mode != .foreground else { return }
        let unavailable = IntentFailure("Run this action in Orbithread to confirm it.")
        guard mode.canContinueInForeground else { throw unavailable }
        do { try await continueInForeground("Confirm this action in Orbithread.", alwaysConfirm: false) }
        catch { throw unavailable }
    }

    /// Call after reading the app group's switches. Unprotected actions stay in the background.
    var intentGate: ActionGate {
        ActionGate(protected: ActionAuthentication.selection) {
            try await foregroundForAction()
            do { try await ActionAuthentication.verify() }
            catch { throw IntentFailure("Authentication failed. Run this action in Orbithread to try again.") }
        }
    }
}
