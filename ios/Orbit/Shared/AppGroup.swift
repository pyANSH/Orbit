// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import Security

// What the app shares with its widgets and its share extension (an app group): which PCs are paired and the last
// device list, never more. Their tokens are copied into a Keychain group the extensions can read, so a widget's
// Lock button or "Share → Orbit" can talk to a PC without the app open. Everything stays on this iPhone.

enum AppGroup {
    /// The app group's id, from the target's Info.plist ("OrbitAppGroup", set in project.yml); nil when missing.
    static var id: String? {
        (Bundle.main.object(forInfoDictionaryKey: "OrbitAppGroup") as? String).flatMap { $0.isEmpty ? nil : $0 }
    }

    /// The defaults the app and its extensions share; nil without the app group (an unsigned or re-signed build
    /// that lost it), and then widgets and the share extension say "Open Orbit".
    static var defaults: UserDefaults? { id.flatMap { UserDefaults(suiteName: $0) } }

    /// Turn Orbit off and Features read the App Group's defaults in every process (the app, widgets, shortcuts, the
    /// share extension): each calls this before it acts. True while Orbit is off.
    @discardableResult
    static func readSwitches() -> Bool {
        OrbitOff.store = defaults ?? .standard
        return OrbitOff.isOff
    }

    private static let snapshotKey = "snapshot"

    static func load() -> SharedSnapshot? {
        guard let d = defaults?.data(forKey: snapshotKey) else { return nil }
        return try? JSONDecoder().decode(SharedSnapshot.self, from: d)
    }

    static func save(_ s: SharedSnapshot) {
        guard let d = try? JSONEncoder().encode(s) else { return }
        defaults?.set(d, forKey: snapshotKey)
    }

    /// The PC the share extension sent to last.
    static var lastShareTarget: String? {
        get { defaults?.string(forKey: "shareTarget") }
        set { defaults?.set(newValue, forKey: "shareTarget") }
    }
}

/// What the app last knew: paired PCs, devices, scenes (written by the app while it is open).
struct SharedSnapshot: Codable, Equatable {
    var phoneId: String
    var agents: [PairedAgent]
    var devices: [Device]
    var scenes: [SharedScene]
    var at: Date
    /// Each PC's home network address and key; nil while Home network is off (and in a list an older version wrote).
    var lan: [String: LanLinks]?
    /// Saving cached devices at launch must not make an offline PC's battery look fresh.
    var seenAt: [String: Double]?

    func agent(_ id: String) -> PairedAgent? { agents.first { $0.id == id } }
    func device(_ id: String) -> Device? { devices.first { $0.id == id } }

    /// The ways to a paired PC now, with its token from the shared Keychain group: over the home network, over
    /// Tailscale, or none.
    func ways(_ id: String) -> [AgentClient] {
        guard let a = agent(id), let token = SharedTokens.get(a.id) else { return [] }
        return PCRoute.ways(a, token: token, links: lan?[id])
    }

    /// A client for a paired PC over the way it answers on; throws what to tell the user.
    func reach(_ id: String) async throws -> AgentClient {
        guard let a = agent(id), SharedTokens.get(a.id) != nil else {
            throw APIError(message: "Open Orbithread once, then try again.", kind: .badAddress)
        }
        guard let c = await PCRoute.reach(ways(id)) else { throw APIError(message: Away.notHomeText(a.name), kind: .unreachable) }
        return c
    }
}

/// Copies of the device tokens in the app group's Keychain group (this device only, after first unlock, like the
/// app's own), so the extensions can use them. The app keeps them in step with its pairings.
enum SharedTokens {
    private static let service = "dev.orbit.ios.token.shared"

    private static func base(_ account: String? = nil) -> [String: Any]? {
        guard let group = AppGroup.id else { return nil }
        var q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccessGroup as String: group,
        ]
        if let account { q[kSecAttrAccount as String] = account }
        return q
    }

    static func get(_ agentId: String) -> String? {
        guard var q = base(agentId) else { return nil }
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data else { return nil }
        return String(data: d, encoding: .utf8)
    }

    /// Stores (or replaces) the copy; false when the Keychain refused it (no app group).
    @discardableResult
    static func set(_ token: String, for agentId: String) -> Bool {
        guard var q = base(agentId) else { return false }
        SecItemDelete(q as CFDictionary)
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        q[kSecValueData as String] = Data(token.utf8)
        return SecItemAdd(q as CFDictionary, nil) == errSecSuccess
    }

    static func delete(_ agentId: String) {
        guard let q = base(agentId) else { return }
        SecItemDelete(q as CFDictionary)
    }

    /// The PC ids that have a copy.
    static func accounts() -> [String] {
        guard var q = base() else { return [] }
        q[kSecReturnAttributes as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitAll
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let items = out as? [[String: Any]] else { return [] }
        return items.compactMap { $0[kSecAttrAccount as String] as? String }
    }
}
