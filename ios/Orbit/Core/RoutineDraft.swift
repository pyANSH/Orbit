// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Only the forms the phone can write. Unsupported objects stay in the draft as their original JSON.
enum RoutineTrigger: String, CaseIterable {
    case leave = "leave_home", arrive = "arrive_home", motion = "camera_motion"
    case sensor, device = "device_state", inverter

    var label: String {
        switch self {
        case .leave: return "I leave home"
        case .arrive: return "I get home"
        case .motion: return "A camera sees motion"
        case .sensor: return "A sensor changes"
        case .device: return "A device is switched"
        case .inverter: return "Power cut or low battery"
        }
    }

    var states: [(String, String)] {
        switch self {
        case .sensor: return [("", "Any change"), ("motion", "Motion"), ("open", "Open"), ("closed", "Closed"), ("alarm", "Alarm"), ("clear", "Clear")]
        case .device: return [("", "On or off"), ("on", "Turns on"), ("off", "Turns off")]
        case .inverter: return [("on_battery", "Power cut"), ("on_mains", "Power back"), ("battery_below", "Battery low")]
        default: return []
        }
    }

    func targets(_ home: HomeState?) -> [(String, String)] {
        switch self {
        case .motion: return home?.cameraNames ?? []
        case .sensor: return home?.sensorNames ?? []
        case .device: return home?.switchNames ?? []
        case .inverter: return home?.devices?.filter { $0.kind == SmartHome.inverter }.map { ($0.id, $0.title) } ?? []
        default: return []
        }
    }
}

extension HomeState {
    var cameraNames: [(String, String)] { (cameras ?? []).map { ($0.id, $0.title) } }
    var sensorNames: [(String, String)] { (devices ?? []).filter { $0.kind == SmartHome.sensor }.map { ($0.id, $0.title) } }
    var switchNames: [(String, String)] { (devices ?? []).filter(SmartHome.switchable).map { ($0.id, $0.title) } }
    var sceneNames: [(String, String)] { (scenes ?? []).map { ($0.id, $0.name ?? "Scene") } }
}

enum RoutineCondition: String, CaseIterable {
    case nobody = "nobody_home", someone = "someone_home", dark = "after_dark", coding = "coding_on"

    var label: String {
        switch self {
        case .nobody: return "Nobody is home"
        case .someone: return "Someone is home"
        case .dark: return "After dark"
        case .coding: return "Coding mode is on"
        }
    }
}

struct RoutineStep: Equatable {
    enum Kind: String, CaseIterable, Identifiable {
        case camera = "camera_arm", sensor = "sensor_arm", device = "home_device", scene = "home_scene"
        case wait, notify = "notify_phone"
        var id: String { rawValue }

        var label: String {
            switch self {
            case .camera: return "Arm or disarm cameras"
            case .sensor: return "Arm or disarm sensors"
            case .device: return "Switch a device"
            case .scene: return "Run a Home scene"
            case .wait: return "Wait"
            case .notify: return "Notify phones"
            }
        }

        func targets(_ home: HomeState?) -> [(String, String)] {
            switch self {
            case .camera: return [("", "Every camera")] + (home?.cameraNames ?? [])
            case .sensor: return [("", "Every sensor")] + (home?.sensorNames ?? [])
            case .device: return home?.switchNames ?? []
            case .scene: return home?.sceneNames ?? []
            case .notify: return [("", "Opens nothing")] + (home?.cameraNames ?? [])
            case .wait: return []
            }
        }

        func offered(_ home: HomeState?) -> Bool {
            switch self {
            case .device, .scene: return !targets(home).isEmpty
            case .sensor: return home?.sensorNames.isEmpty == false
            default: return true
            }
        }
    }

    let kind: Kind
    var target = ""
    var on = true
    var text = ""

    var json: [String: Any]? {
        var object: [String: Any] = ["type": kind.rawValue]
        switch kind {
        case .camera, .sensor:
            object["deviceId"] = target
            object["on"] = on
        case .device, .scene:
            guard !target.isEmpty else { return nil }
            if kind == .device {
                object["deviceId"] = target
                object["set"] = ["on": on]
            } else { object["sceneId"] = target }
        case .wait:
            guard let seconds = Int(text), (1...3600).contains(seconds) else { return nil }
            object["delaySec"] = seconds
        case .notify:
            let message = text.trimmingCharacters(in: .whitespacesAndNewlines)
            guard (1...200).contains(message.unicodeScalars.count) else { return nil }
            object["text"] = message
            if !target.isEmpty { object["deviceId"] = target }
        }
        return object
    }

    static func label(_ value: Any, home: HomeState?) -> String? {
        guard let object = value as? [String: Any], let type = object["type"] as? String, let kind = Kind(rawValue: type) else { return nil }
        let id = object[kind == .scene ? "sceneId" : "deviceId"] as? String ?? ""
        let title = kind.targets(home).first { $0.0 == id }?.1
        func only(_ keys: String...) -> Bool { Set(object.keys).isSubset(of: ["type"] + keys) }
        switch kind {
        case .camera, .sensor:
            guard only("deviceId", "on"), let on = object["on"] as? Bool, let title else { return nil }
            return (on ? "Arm " : "Disarm ") + (id.isEmpty ? title.lowercased() : title)
        case .device:
            guard only("deviceId", "set"), let set = object["set"] as? [String: Any], set.count == 1,
                  let on = set["on"] as? Bool, let title else { return nil }
            return (on ? "Turn on " : "Turn off ") + title
        case .scene:
            guard only("sceneId"), let title else { return nil }
            return "Run \(title)"
        case .wait:
            guard only("delaySec"), let seconds = object["delaySec"] as? Int else { return nil }
            return "Wait \(seconds) s"
        case .notify:
            guard only("deviceId", "text"), let text = object["text"] as? String, let title else { return nil }
            return "Notify phones: \(text)" + (id.isEmpty ? "" : ". Opens \(title)")
        }
    }
}

/// The edited object stays separate from the list until save. Even an unreadable array element occupies its
/// original slot, so moving a step across it never removes it or changes another step by mistake.
struct RoutineDraft: Identifiable {
    let id: String
    private let original: [String: Any]
    private var rule: [String: Any]

    init(_ existing: [String: Any]? = nil) {
        id = existing?["id"] as? String ?? ""
        original = existing ?? ["id": "", "name": "", "enabled": true, "trigger": ["type": "leave_home"],
                                "conditions": [Any](), "actions": [Any]()]
        rule = original
    }

    var isNew: Bool { id.isEmpty }
    func matches(_ value: Any) -> Bool {
        guard let object = value as? [String: Any] else { return false }
        return NSDictionary(dictionary: original).isEqual(to: object)
    }
    var dirty: Bool { !matches(rule) }
    var hasOtherFields: Bool { !Set(rule.keys).isSubset(of: ["id", "name", "enabled", "trigger", "conditions", "actions"]) }
    var name: String {
        get { rule["name"] as? String ?? "" }
        set { rule["name"] = newValue }
    }
    private var when: [String: Any] { rule["trigger"] as? [String: Any] ?? [:] }
    var target: String { when["device"] as? String ?? "" }
    var state: String { when["kind"] as? String ?? "" }
    var percent: Int { when["percent"] as? Int ?? 30 }

    var trigger: RoutineTrigger? {
        guard let type = when["type"] as? String, let trigger = RoutineTrigger(rawValue: type) else { return nil }
        var keys = ["type"]
        if trigger != .arrive && trigger != .leave { keys.append("device") }
        if !trigger.states.isEmpty {
            guard trigger.states.contains(where: { $0.0 == state }) else { return nil }
            keys.append("kind")
        }
        if trigger == .inverter && state == "battery_below" { keys.append("percent") }
        return Set(when.keys).isSubset(of: keys) ? trigger : nil
    }

    mutating func choose(_ new: RoutineTrigger, device: String = "", kind: String = "", percent: Int = 30) {
        guard trigger != nil else { return }
        var next = [String: Any]()
        next["type"] = new.rawValue
        if !device.isEmpty && new != .arrive && new != .leave { next["device"] = device }
        let selected = new.states.contains { $0.0 == kind } ? kind : new.states.first?.0 ?? ""
        if !selected.isEmpty { next["kind"] = selected }
        if new == .inverter && selected == "battery_below" { next["percent"] = min(95, max(5, percent)) }
        rule["trigger"] = next
    }

    var conditions: [Any] { rule["conditions"] as? [Any] ?? [] }
    var steps: [Any] { rule["actions"] as? [Any] ?? [] }

    func readableList(_ field: String) -> Bool {
        rule[field] == nil || rule[field] is NSNull || rule[field] is [Any]
    }

    var canAddStep: Bool { readableList("actions") && steps.count < 20 }

    var available: [RoutineCondition] {
        guard readableList("conditions"), conditions.count < 8 else { return [] }
        let used = Set(conditions.compactMap { ($0 as? [String: Any])?["type"] as? String })
        return RoutineCondition.allCases.filter { kind in
            // All conditions must match. The two occupancy checks are mutually exclusive.
            switch kind {
            case .someone, .nobody:
                return !used.contains(RoutineCondition.someone.rawValue) && !used.contains(RoutineCondition.nobody.rawValue)
            default: return !used.contains(kind.rawValue)
            }
        }
    }

    func conditionLabel(_ index: Int) -> String? {
        guard let object = conditions[index] as? [String: Any], let type = object["type"] as? String,
              let condition = RoutineCondition(rawValue: type) else { return nil }
        if condition == .dark, object.count == 3, let from = object["from"] as? String, let to = object["to"] as? String {
            return "\(condition.label), \(from) to \(to)"
        }
        return object.count == 1 ? condition.label : nil
    }

    mutating func add(_ condition: RoutineCondition) {
        guard available.contains(condition) else { return }
        rule["conditions"] = conditions + [["type": condition.rawValue]]
    }

    mutating func removeCondition(_ index: Int) {
        guard conditionLabel(index) != nil else { return }
        var list = conditions
        list.remove(at: index)
        rule["conditions"] = list
    }

    mutating func add(_ step: RoutineStep) {
        guard canAddStep, let item = step.json else { return }
        rule["actions"] = steps + [item]
    }

    mutating func removeStep(_ index: Int, home: HomeState?) {
        var list = steps
        guard RoutineStep.label(list[index], home: home) != nil else { return }
        list.remove(at: index)
        rule["actions"] = list
    }

    mutating func moveUp(_ index: Int) {
        guard index > 0, index < steps.count else { return }
        var list = steps
        list.swapAt(index, index - 1)
        rule["actions"] = list
    }

    var savedName: String {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? trigger?.label ?? "" : trimmed
    }

    var problem: String? {
        if !(1...64).contains(savedName.unicodeScalars.count) { return "Use 1 to 64 characters for the name." }
        if readableList("actions") && steps.isEmpty { return "Add at least one step." }
        if steps.count > 20 || conditions.count > 8 { return "Use up to 20 steps and 8 conditions." }
        return nil
    }

    func saved() throws -> [String: Any] {
        if let problem { throw APIError(message: problem, kind: .badAnswer) }
        var result = rule
        result["name"] = savedName
        return result
    }
}
