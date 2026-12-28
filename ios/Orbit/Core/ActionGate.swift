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

extension ActionGate {
    static func needsConfirmation(_ action: String) -> Bool {
        Actions.destructive.contains(action) || action.hasPrefix("custom:")
    }

    static func requiresApp(_ action: String, protected: Set<String>) -> Bool {
        needsConfirmation(action) || protected.contains(category(action))
    }

    func startCommand(_ id: String, on client: AgentClient) async throws -> CommandRun {
        try await authorize(["commands"])
        return try await client.startCommand(id)
    }

    func runScene(_ scene: SceneInfo, on client: AgentClient, confirmed: Bool = false) async throws {
        try await authorize(scene.steps.map(\.action))
        try await client.runScene(scene.id, known: scene.steps, confirmed: confirmed)
    }

    func screenshot(on client: AgentClient) async throws -> Data {
        try await authorize(["screen"])
        return try await client.screenshot()
    }
}
