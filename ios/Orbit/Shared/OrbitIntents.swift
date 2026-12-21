// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import Foundation

// App Intents for the widgets' buttons, Shortcuts and Siri: lock or mute a paired PC, run a scene. They run in the
// widget extension or the app, read the paired PCs the app shared (AppGroup) and talk to the PC over Tailscale with
// the shared token. Scenes that shut down, restart or sign out a PC aren't offered: those ask first, in the app.

struct PCEntity: AppEntity {
    static var typeDisplayRepresentation: TypeDisplayRepresentation = "PC"
    static var defaultQuery = PCQuery()

    var id: String
    var name: String

    var displayRepresentation: DisplayRepresentation { DisplayRepresentation(title: "\(name)") }
}

struct PCQuery: EntityQuery {
    func entities(for identifiers: [String]) async throws -> [PCEntity] {
        (AppGroup.load()?.agents ?? []).filter { identifiers.contains($0.id) }.map { PCEntity(id: $0.id, name: $0.name) }
    }

    func suggestedEntities() async throws -> [PCEntity] {
        (AppGroup.load()?.agents ?? []).map { PCEntity(id: $0.id, name: $0.name) }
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
        (AppGroup.load()?.scenes ?? []).filter { !$0.destructive }.map { SceneEntity(id: $0.id, name: $0.name) }
    }
}

/// What an intent says when it can't do it.
struct IntentFailure: Error, CustomLocalizedStringResourceConvertible {
    var message: String

    init(_ message: String) { self.message = message }

    var localizedStringResource: LocalizedStringResource { LocalizedStringResource(stringLiteral: message) }
}

enum PCActions {
    /// Runs `action` on paired PC `pcId` itself (POST /api/action).
    static func run(_ action: String, on pcId: String) async throws {
        if AppGroup.readSwitches() { throw IntentFailure("\(OrbitOff.message). Turn it on in Orbithread first.") }
        if let f = Features.of(action: action), !Features.isOn(f) { throw IntentFailure("That’s turned off in Features.") }
        guard let snap = AppGroup.load(), snap.agent(pcId) != nil else {
            throw IntentFailure("Open Orbithread and pair this PC first.")
        }
        guard let c = snap.client(pcId) else { throw IntentFailure("Open Orbithread once, then try again.") }
        do {
            _ = try await c.action(action)
        } catch {
            throw IntentFailure(error.localizedDescription)
        }
    }

    static func runScene(_ id: String) async throws {
        if AppGroup.readSwitches() { throw IntentFailure("\(OrbitOff.message). Turn it on in Orbithread first.") }
        guard let snap = AppGroup.load(), let s = snap.scenes.first(where: { $0.id == id }) else {
            throw IntentFailure("Open Orbithread to load your scenes.")
        }
        guard !s.destructive else { throw IntentFailure("\(s.name) shuts down, restarts or signs out a PC. Run it in Orbithread.") }
        guard let c = snap.client(s.agentId) else { throw IntentFailure("Open Orbithread once, then try again.") }
        do {
            try await c.runScene(s.id)
        } catch {
            throw IntentFailure(error.localizedDescription)
        }
    }
}

struct LockPCIntent: AppIntent {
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
    static var title: LocalizedStringResource = "Mute or unmute a PC"
    static var description = IntentDescription("Mutes a paired PC's sound, or turns it back on.")

    @Parameter(title: "PC") var pc: PCEntity

    init() {}

    init(pc: PCEntity) { self.pc = pc }

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let action = QuickMenu.muteAction(for: AppGroup.load()?.device(pc.id))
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
    static var title: LocalizedStringResource = "Run a scene"
    static var description = IntentDescription("Runs one of your Orbithread scenes.")

    @Parameter(title: "Scene") var scene: SceneEntity

    init() {}

    init(scene: SceneEntity) { self.scene = scene }

    func perform() async throws -> some IntentResult & ProvidesDialog {
        try await PCActions.runScene(scene.id)
        return .result(dialog: "\(scene.name) started.")
    }
}
