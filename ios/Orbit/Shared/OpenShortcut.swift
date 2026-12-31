// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import Combine
import Foundation

/// Only the foreground app consumes requests. No URL or persisted clipboard content.
@MainActor
final class QuickActionRouter: ObservableObject {
    static let shared = QuickActionRouter()
    @Published var pending: String?
}

struct PCControlTarget: AppEntity {
    static var typeDisplayRepresentation: TypeDisplayRepresentation = "PC control"
    static var defaultQuery = PCControlQuery()
    var pc: PCEntity
    var clipboard: Bool
    var id: String { (clipboard ? "clipboard:" : "shot:") + pc.id }
    var displayRepresentation: DisplayRepresentation {
        DisplayRepresentation(title: "\(pc.name)", subtitle: clipboard ? "Send clipboard" : "Screenshot")
    }
}

struct PCControlQuery: EntityQuery {
    func entities(for identifiers: [String]) async throws -> [PCControlTarget] {
        try await PCQuery().suggestedEntities().flatMap { pc in
            [PCControlTarget(pc: pc, clipboard: true), PCControlTarget(pc: pc, clipboard: false)]
        }.filter { identifiers.contains($0.id) }
    }
}

struct OpenPCControlIntent: OpenIntent {
    static var title: LocalizedStringResource = "Open a PC control"
    static var isDiscoverable = false
    static var authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication
    @Parameter(title: "Control") var target: PCControlTarget
    init() {}
    init(pc: PCEntity, clipboard: Bool) { target = PCControlTarget(pc: pc, clipboard: clipboard) }

    @MainActor func perform() async throws -> some IntentResult {
        _ = try PCActions.snapshot(target.pc.id, feature: target.clipboard ? "files" : "screen")
        QuickActionRouter.shared.pending = target.id
        return .result()
    }
}

struct OpenShortcutIntent: AppIntent {
    static var title: LocalizedStringResource = "Open a shortcut"
    static var isDiscoverable = false
    static var supportedModes: IntentModes { .foreground(.immediate) }
    static var authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication
    @Parameter(title: "Shortcut") var item: String
    init() {}
    init(_ item: String) { self.item = item }

    @MainActor func perform() async throws -> some IntentResult {
        guard !AppGroup.readSwitches() else { throw IntentFailure(OrbitOff.message) }
        QuickActionRouter.shared.pending = item
        return .result()
    }
}
