// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import Foundation
import UniformTypeIdentifiers

struct PCActionEntity: AppEntity {
    static var typeDisplayRepresentation: TypeDisplayRepresentation = "PC action"
    static var defaultQuery = PCActionQuery()
    var id: String
    var name: String
    var displayRepresentation: DisplayRepresentation { DisplayRepresentation(title: "\(name)") }
}

struct PCActionQuery: EntityQuery {
    func entities(for identifiers: [String]) async throws -> [PCActionEntity] {
        try await suggestedEntities().filter { identifiers.contains($0.id) }
    }

    func suggestedEntities() async throws -> [PCActionEntity] {
        guard !AppGroup.readSwitches(), let snap = AppGroup.load() else { return [] }
        var names = ["wake": "Wake"]
        for pc in snap.agents {
            guard let d = snap.device(pc.id) else { continue }
            for id in QuickMenu.options(d) { names[id] = Actions.label(id, custom: d.customActions) }
        }
        return Actions.sorted(Array(names.keys)).map { PCActionEntity(id: $0, name: names[$0]!) }
    }
}

struct PCActionIntent: AppIntent {
    static var supportedModes: IntentModes { [.background, .foreground(.dynamic)] }
    static var title: LocalizedStringResource = "Run a PC action"
    static var authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication
    @Parameter(title: "PC") var pc: PCEntity
    @Parameter(title: "Action") var action: PCActionEntity

    init() {}
    init(pc: PCEntity, action: PCActionEntity) { self.pc = pc; self.action = action }

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let snap = try PCActions.snapshot(pc.id)
        let id = action.id
        guard id == "wake" || snap.device(pc.id)?.actions?.contains(id) == true else {
            throw IntentFailure("Open Orbithread to check which actions this PC offers.")
        }
        let label = Actions.label(id, custom: snap.device(pc.id)?.customActions)
        if ActionGate.requiresApp(id, protected: ActionAuthentication.selection) { try await foregroundForAction() }
        if ActionGate.needsConfirmation(id) {
            try await requestConfirmation(dialog: "\(label) on \(pc.name)?")
        }
        try await PCActions.run(id, on: pc.id, confirmed: true)
        return .result(dialog: "Sent \(label) to \(pc.name).")
    }
}

struct PCVolumeIntent: AppIntent {
    static var title: LocalizedStringResource = "Set PC volume"
    static var authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication
    @Parameter(title: "PC") var pc: PCEntity
    @Parameter(title: "Volume", inclusiveRange: (0, 100)) var level: Int

    func perform() async throws -> some IntentResult {
        try await PCActions.run("volume_set", on: pc.id, value: level)
        return .result()
    }
}

struct PCTextIntent: AppIntent {
    static var title: LocalizedStringResource = "Send text to a PC"
    static var authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication
    @Parameter(title: "PC") var pc: PCEntity
    @Parameter(title: "Text") var text: String

    func perform() async throws -> some IntentResult {
        try await PCActions.perform(on: pc.id, feature: "files") { client, snap in
            try await client.post(InboxState.outgoing(type: "share", to: pc.id, body: MsgBody(text: text, kind: "text"),
                                                      from: snap.phoneId, now: Date()))
        }
        return .result()
    }
}

struct PCScreenshotIntent: AppIntent {
    static var supportedModes: IntentModes { [.background, .foreground(.dynamic)] }
    static var title: LocalizedStringResource = "Take a PC screenshot"
    static var authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication
    @Parameter(title: "PC") var pc: PCEntity

    func perform() async throws -> some IntentResult & ReturnsValue<IntentFile> {
        let png = try await PCActions.perform(on: pc.id, feature: "screen") { client, _ in
            try await intentGate.screenshot(on: client)
        }
        return .result(value: IntentFile(data: png, filename: "Screenshot.png", type: .png))
    }
}

struct PCAppendIntent: AppIntent {
    static var title: LocalizedStringResource = "Add text to a note"
    static var authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication
    @Parameter(title: "PC") var pc: PCEntity
    @Parameter(title: "Note path", description: "For example, Ideas.md or Work/Ideas.md. Creates the note if missing.") var path: String
    @Parameter(title: "Text") var text: String

    func perform() async throws -> some IntentResult {
        _ = try await PCActions.perform(on: pc.id, feature: "notes") { client, _ in
            try await client.vaultAppend(path, text: text)
        }
        return .result()
    }
}

struct CommandEntity: AppEntity {
    static var typeDisplayRepresentation: TypeDisplayRepresentation = "Saved command"
    static var defaultQuery = CommandQuery()
    var pc: PCEntity
    var command: String
    var name: String
    var id: String { command + ":" + pc.id }
    var displayRepresentation: DisplayRepresentation { DisplayRepresentation(title: "\(name)", subtitle: "\(pc.name)") }
}

struct CommandQuery: EntityQuery {
    func entities(for identifiers: [String]) async throws -> [CommandEntity] {
        try await suggestedEntities().filter { identifiers.contains($0.id) }
    }

    func suggestedEntities() async throws -> [CommandEntity] {
        guard !AppGroup.readSwitches(), Features.isOn("commands"), let snap = AppGroup.load() else { return [] }
        var results: [CommandEntity] = []
        for a in snap.agents where RunCommands.offered(snap.device(a.id)?.features) {
            guard let c = try? await snap.reach(a.id), let commands = try? await c.commands().commands else { continue }
            results += commands.map { CommandEntity(pc: PCEntity(id: a.id, name: a.name), command: $0.id, name: $0.title) }
        }
        return results
    }
}

struct PCCommandIntent: AppIntent {
    static var supportedModes: IntentModes { [.background, .foreground(.dynamic)] }
    static var title: LocalizedStringResource = "Run a saved command"
    static var authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication
    @Parameter(title: "Command") var command: CommandEntity

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let pc = command.pc
        try await PCActions.perform(on: pc.id, feature: "commands") { client, _ in
            guard let current = try await client.commands().commands?.first(where: { $0.id == command.command }) else {
                throw IntentFailure("This command is no longer available.")
            }
            if current.oneTap != true {
                try await requestConfirmation(dialog: "Run \(current.title) on \(pc.name)?")
            }
            _ = try await intentGate.startCommand(current.id, on: client)
        }
        return .result(dialog: "Started \(command.name) on \(pc.name).")
    }
}

struct CodingControlIntent: AppIntent {
    static var title: LocalizedStringResource = "Toggle coding mode"
    static var authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication
    @Parameter(title: "PC") var pc: PCEntity
    init() {}
    init(pc: PCEntity) { self.pc = pc }

    func perform() async throws -> some IntentResult {
        let id = try await PCActions.perform(on: pc.id) { client, _ in
            guard let mode = try await client.devices().devices.first(where: { $0.id == pc.id })?.codingMode else {
                throw IntentFailure("Turn on Coding mode in Features on the PC.")
            }
            return mode.isOn ? "coding_off" : "coding_on"
        }
        try await PCActions.run(id, on: pc.id)
        return .result()
    }
}
