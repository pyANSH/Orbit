// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// What an accessory looks like. The PC tells its kind; the name often tells which one it is.
enum AccessoryForm: String, CaseIterable, Identifiable {
    case airPods, airPodsPro, earbuds, airPodsMax, headphones
    case mouse, ergonomicMouse, flatMouse, trackpad, keyboard, controller
    case speaker, watch, phone, tag

    var id: Self { self }

    var label: String {
        switch self {
        case .airPods: return "AirPods"
        case .airPodsPro: return "AirPods Pro"
        case .earbuds: return "Earbuds"
        case .airPodsMax: return "AirPods Max"
        case .headphones: return "Headphones"
        case .mouse: return "Mouse"
        case .ergonomicMouse: return "Mouse with thumb rest"
        case .flatMouse: return "Flat mouse"
        case .trackpad: return "Trackpad"
        case .keyboard: return "Keyboard"
        case .controller: return "Controller"
        case .speaker: return "Speaker"
        case .watch: return "Watch"
        case .phone: return "Phone"
        case .tag: return "Tag"
        }
    }

    /// Nil: nothing says what it is.
    static func of(kind: String?, name: String) -> AccessoryForm? {
        let n = name.lowercased()
        func has(_ words: String...) -> Bool { words.contains { n.contains($0) } }
        if has("airpods max") { return .airPodsMax }
        if has("airpods pro") { return .airPodsPro }
        if has("airpods") { return .airPods }
        if has("trackpad", "touchpad") { return .trackpad }
        if has("magic mouse") { return .flatMouse }
        if has("mx master", "mx ergo", "mx vertical") { return .ergonomicMouse }
        switch kind {
        case "earbuds": return .earbuds
        case "headphones": return .headphones
        case "mouse": return .mouse
        case "keyboard": return .keyboard
        case "controller": return .controller
        case "speaker": return .speaker
        case "watch": return .watch
        case "phone": return .phone
        case "tag": return .tag
        default: break
        }
        // Keyboards for several computers name themselves after the slot in use ("Play 75 BT1"), which no other accessory does.
        return n.range(of: #"\bbt[ -]?[1-5]$"#, options: .regularExpression) == nil ? nil : .keyboard
    }
}

/// Accessories where there is little room: those here now, then the others.
struct AccessoryShelf: Equatable {
    struct Item: Equatable, Identifiable {
        let device: Device
        let name: String
        var id: String { device.id }
    }

    let here: [Item]
    let away: [Item]

    init(_ devices: [Device]) {
        let short = devices.map { Self.short($0.name) }
        let items = devices.enumerated().map { i, d in
            Item(device: d, name: short.filter { $0 == short[i] }.count > 1 ? d.name : short[i])
        }
        here = items.filter { DeviceStatus.here($0.device) }
        away = items.filter { !DeviceStatus.here($0.device) }
    }

    /// "Alex’s AirPods Pro" without its owner.
    static func short(_ name: String) -> String {
        guard let r = name.range(of: #"^\S+[’']s\s+(?=\S)"#, options: .regularExpression) else { return name }
        return String(name[r.upperBound...])
    }
}
