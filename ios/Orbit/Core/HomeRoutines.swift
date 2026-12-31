// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

struct HomeRoutine: Identifiable {
    let id: String
    let name: String
    let enabled: Bool
    let trigger: String
    let stepCount: Int?
    let triggerType: String
    let triggerDevice: String?

    init?(_ item: Any) {
        guard let rule = item as? [String: Any], let id = rule["id"] as? String, !id.isEmpty else { return nil }
        self.id = id
        name = rule["name"] as? String ?? "Routine"
        enabled = rule["enabled"] as? Bool ?? false
        let when = rule["trigger"] as? [String: Any]
        let type = when?["type"] as? String ?? ""
        let kind = when?["kind"] as? String ?? ""
        let percent = when?["percent"] as? Int
        triggerType = type
        triggerDevice = when?["device"] as? String
        stepCount = (rule["actions"] as? [Any])?.count
        switch type {
        case "leave_home": trigger = "When I leave home"
        case "arrive_home": trigger = "When I get home"
        case "camera_motion": trigger = "When a camera detects motion"
        case "active_on": trigger = "When I start using this PC"
        case "battery_below": trigger = "When a battery drops below \(percent ?? 20)%"
        case "battery_full": trigger = "When a battery reaches \(percent ?? 100)%"
        case "accessory_connected": trigger = "When an accessory connects"
        case "accessory_disconnected": trigger = "When an accessory disconnects"
        case "time": trigger = (when?["at"] as? String).map { "At \($0)" } ?? "At a set time"
        case "device_state": trigger = kind.isEmpty ? "When a device is switched" : "When a device turns \(kind)"
        case "sensor": trigger = kind.isEmpty ? "When a sensor changes" : "When a sensor reports \(SmartHome.sensorLabel(kind).lowercased())"
        case "inverter":
            switch kind {
            case "on_mains": trigger = "When mains power returns"
            case "battery_below": trigger = "When the inverter battery drops below \(percent ?? 30)%"
            default: trigger = "When the inverter switches to battery"
            }
        default: trigger = SmartHome.words(type)
        }
    }
}

/// The phone only projects the rows it knows how to show. PUT must also carry every other entry and field,
/// including integers too large to round-trip through JSONValue.number(Double).
struct HomeRules {
    let data: Data
    let rows: [HomeRoutine]

    private static func document(_ data: Data) throws -> [String: Any] {
        guard let root = try JSONSerialization.jsonObject(with: data) as? [String: Any], root["rules"] is [Any] else {
            throw APIError(message: "This iPhone couldn't read the routines. Update Orbithread on both devices.", kind: .badAnswer)
        }
        return root
    }

    init(_ data: Data) throws {
        let root = try Self.document(data)
        self.data = data
        rows = (root["rules"] as? [Any] ?? []).compactMap(HomeRoutine.init)
    }

    enum Change {
        case toggle(String, Bool)
        case save(RoutineDraft)
        case delete(RoutineDraft)
    }

    private func index(_ id: String, in rules: [Any]) throws -> Int {
        guard !id.isEmpty, rows.filter({ $0.id == id }).count == 1,
              let index = rules.firstIndex(where: { ($0 as? [String: Any])?["id"] as? String == id }) else { throw Self.changed }
        return index
    }

    func draft(_ id: String) throws -> RoutineDraft {
        guard let list = try Self.document(data)["rules"] as? [Any],
              let rule = list[try index(id, in: list)] as? [String: Any] else { throw Self.changed }
        return RoutineDraft(rule)
    }

    func applying(_ change: Change, current: Data) throws -> Data {
        // The agent emits a stable list. It checks for changes inside PUT but offers no ETag or revision.
        guard current == data else { throw Self.changed }
        var root = try Self.document(current)
        guard var rules = root["rules"] as? [Any] else { throw Self.changed }
        switch change {
        case .toggle(let id, let enabled):
            let i = try index(id, in: rules)
            guard var rule = rules[i] as? [String: Any] else { throw Self.changed }
            rule["enabled"] = enabled
            rules[i] = rule
        case .save(let draft):
            if draft.isNew {
                guard rules.count < 32 else { throw APIError(message: "This PC already has 32 routines.", kind: .badAnswer) }
                rules.append(try draft.saved())
            } else {
                let i = try index(draft.id, in: rules)
                guard draft.matches(rules[i]) else { throw Self.changed }
                rules[i] = try draft.saved()
            }
        case .delete(let draft):
            let i = try index(draft.id, in: rules)
            guard draft.matches(rules[i]) else { throw Self.changed }
            rules.remove(at: i)
        }
        root["rules"] = rules
        return try JSONSerialization.data(withJSONObject: root)
    }

    static let changed = APIError(message: "Routines changed on the PC. Reload them before trying again.", kind: .http(409))

    static func explain(_ error: Error, pc: String) -> String {
        guard let e = error as? APIError else { return error.localizedDescription }
        switch e.status {
        case 404, 405: return "Update Orbithread on \(pc) to use routines."
        case 409: return changed.message
        case 403 where e.message.localizedCaseInsensitiveContains("only available on this PC"):
            return "Update Orbithread on \(pc) to change routines."
        case 403: return "Check Scenes permission and Smart triggers on \(pc). \(e.message)"
        default: return e.message
        }
    }
}

struct HomeRun: Decodable {
    let time: String?
    let name: String?
    let trigger: String?
    let ok: Bool
    let message: String?
}

extension AgentClient {
    func homeRules() async throws -> HomeRules {
        try HomeRules(await forPrompt.raw("GET", "/api/rules"))
    }

    func setHomeRule(_ id: String, enabled: Bool, in rules: HomeRules) async throws -> HomeRules {
        try await changeHomeRules(.toggle(id, enabled), in: rules)
    }

    func changeHomeRules(_ change: HomeRules.Change, in rules: HomeRules) async throws -> HomeRules {
        let client = forPrompt
        let current = try await client.raw("GET", "/api/rules")
        let body = try rules.applying(change, current: current)
        try Task.checkCancellation()
        return try HomeRules(await client.raw("PUT", "/api/rules", body: body, headers: ["Content-Type": "application/json"]))
    }

    func homeRuns() async throws -> [HomeRun] {
        struct Log: Decodable { let runs: Lenient<HomeRun>? }
        let log: Log = try await send("GET", "/api/rules/log")
        return log.runs?.items ?? []
    }
}
