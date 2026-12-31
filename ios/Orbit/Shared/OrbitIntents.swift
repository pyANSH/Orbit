// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import Foundation

// App Intents for the widgets' buttons, Shortcuts and Siri: lock or mute a paired PC, run a scene. They run in the
// widget extension or the app, read the paired PCs the app shared (AppGroup) and talk to the PC over
// the home network or Tailscale with the shared token. Scenes that shut down, restart or sign out a PC aren't offered: those ask first, in the app.

struct PCEntity: AppEntity {
    static var typeDisplayRepresentation: TypeDisplayRepresentation = "PC"
    static var defaultQuery = PCQuery()

    var id: String
    var name: String

    var displayRepresentation: DisplayRepresentation { DisplayRepresentation(title: "\(name)") }
}

struct PCQuery: EntityQuery {
    func entities(for identifiers: [String]) async throws -> [PCEntity] {
        try await suggestedEntities().filter { identifiers.contains($0.id) }
    }

    func suggestedEntities() async throws -> [PCEntity] {
        guard !AppGroup.readSwitches() else { return [] }
        return (AppGroup.load()?.agents ?? []).map { PCEntity(id: $0.id, name: $0.name) }
    }
}

struct SceneEntity: AppEntity {
    static var typeDisplayRepresentation: TypeDisplayRepresentation = "Scene"
    static var defaultQuery = SceneQuery()

    var id: String
    var name: String

    var displayRepresentation: DisplayRepresentation { DisplayRepresentation(title: "\(name)") }
}

struct SceneQuery: EntityQuery {
    func entities(for identifiers: [String]) async throws -> [SceneEntity] {
        try await suggestedEntities().filter { identifiers.contains($0.id) }
    }

    func suggestedEntities() async throws -> [SceneEntity] {
        guard !AppGroup.readSwitches() else { return [] }
        return (AppGroup.load()?.scenes ?? []).filter { !$0.destructive }.map { SceneEntity(id: $0.id, name: $0.name) }
    }
}

/// What an intent says when it can't do it.
struct IntentFailure: Error, CustomLocalizedStringResourceConvertible {
    var message: String

    init(_ message: String) { self.message = message }

    var localizedStringResource: LocalizedStringResource { LocalizedStringResource(stringLiteral: message) }
}

enum PCActions {
    static func snapshot(_ id: String, feature: String? = nil) throws -> SharedSnapshot {
        if AppGroup.readSwitches() { throw IntentFailure("\(OrbitOff.message). Turn it on in Orbithread first.") }
        if let feature, !Features.isOn(feature) { throw IntentFailure("That’s turned off in Features.") }
        guard let snap = AppGroup.load(), snap.agent(id) != nil else {
            throw IntentFailure("Open Orbithread and pair this PC first.")
        }
        return snap
    }

    static func perform<T>(on pc: String, feature: String? = nil,
                           _ body: (AgentClient, SharedSnapshot) async throws -> T) async throws -> T {
        let snap = try snapshot(pc, feature: feature)
        do {
            return try await body(snap.reach(pc), snap)
        } catch let error as APIError where error.status == 404 {
            throw IntentFailure("Update Orbithread on the PC or check that the item still exists.")
        } catch let error as IntentFailure { throw error }
        catch { throw IntentFailure(error.localizedDescription) }
    }

    static func run(_ action: String, on pcId: String, value: Int? = nil, confirmed: Bool = false) async throws {
        let snap = try snapshot(pcId)
        guard QuickMenu.enabled(action), !Actions.notButtons.contains(action) || action == "volume_set" else {
            throw IntentFailure("This action is unavailable.")
        }
        guard confirmed || !ActionGate.needsConfirmation(action) else { throw IntentFailure("Confirm this action first.") }
        do { try await ActionAuthentication.gate.authorize([action]) }
        catch { throw IntentFailure("Authentication failed. Run this action in Orbithread to try again.") }
        // Wake the display directly when possible. Otherwise only ask a reachable peer that lists this target.
        if action == "wake" {
            if let direct = await PCRoute.reach(snap.ways(pcId)) {
                try await send(action, client: direct, device: nil, value: nil)
                return
            }
            for peer in snap.agents where peer.id != pcId {
                guard let c = await PCRoute.reach(snap.ways(peer.id)),
                      let list = try? await c.devices().devices,
                      list.contains(where: { $0.id == pcId && $0.actions?.contains("wake") == true }) else { continue }
                try await send(action, client: c, device: pcId, value: nil)
                return
            }
            throw IntentFailure("No other PC can send a wake signal right now.")
        }
        try await perform(on: pcId) { c, _ in
            try await send(action, client: c, device: nil, value: value)
        }
    }

    private static func send(_ action: String, client: AgentClient, device: String?, value: Int?) async throws {
        let result = try await client.action(action, device: device, value: value)
        if result.ok == false { throw IntentFailure(result.message ?? "The PC refused the action.") }
    }

    static func runScene(_ id: String, gate: ActionGate) async throws {
        guard !AppGroup.readSwitches(), let s = AppGroup.load()?.scenes.first(where: { $0.id == id }) else {
            throw IntentFailure("Open Orbithread to load your scenes.")
        }
        try await perform(on: s.agentId) { client, _ in
            guard let scene = try await client.scenes().first(where: { $0.id == id }), !scene.isDestructive else {
                throw IntentFailure("Check this scene in Orbithread and confirm it there.")
            }
            try await gate.runScene(scene, on: client)
        }
    }
}

struct LockPCIntent: AppIntent {
    static var authenticationPolicy: IntentAuthenticationPolicy = .alwaysAllowed
    static var title: LocalizedStringResource = "Lock a PC"
    static var description = IntentDescription("Locks one of your paired PCs.")

    @Parameter(title: "PC") var pc: PCEntity

    init() {}

    init(pc: PCEntity) { self.pc = pc }

    func perform() async throws -> some IntentResult & ProvidesDialog {
        try await PCActions.run("lock", on: pc.id)
        return .result(dialog: "Locked \(pc.name).")
    }
}

struct MutePCIntent: AppIntent {
    static var authenticationPolicy: IntentAuthenticationPolicy = .alwaysAllowed
    static var title: LocalizedStringResource = "Mute or unmute a PC"
    static var description = IntentDescription("Mutes a paired PC's sound, or turns it back on.")

    @Parameter(title: "PC") var pc: PCEntity

    init() {}

    init(pc: PCEntity) { self.pc = pc }

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let action = try await PCActions.perform(on: pc.id) { client, _ in
            QuickMenu.muteAction(for: try await client.devices().devices.first { $0.id == pc.id })
        }
        try await PCActions.run(action, on: pc.id)
        let text: String
        switch action {
        case "mute_on": text = "Muted \(pc.name)."
        case "mute_off": text = "Sound on for \(pc.name)."
        default: text = "Mute switched on \(pc.name)."
        }
        return .result(dialog: "\(text)")
    }
}

struct RunSceneIntent: AppIntent {
    static var supportedModes: IntentModes { [.background, .foreground(.dynamic)] }
    static var authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication
    static var title: LocalizedStringResource = "Run a scene"
    static var description = IntentDescription("Runs one of your Orbithread scenes.")

    @Parameter(title: "Scene") var scene: SceneEntity

    init() {}

    init(scene: SceneEntity) { self.scene = scene }

    func perform() async throws -> some IntentResult & ProvidesDialog {
        guard !AppGroup.readSwitches() else { throw IntentFailure(OrbitOff.message) }
        try await PCActions.runScene(scene.id, gate: intentGate)
        return .result(dialog: "\(scene.name) started.")
    }
}
