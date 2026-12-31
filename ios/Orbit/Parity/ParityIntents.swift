// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import Foundation
import UIKit

// What iOS lets Orbit do while it is closed, through the system: a Shortcuts action that reports this iPhone's
// battery to its PCs (for a Battery Level or Charger automation), and a Focus filter that turns Do Not Disturb on
// and off on the PCs with a Focus (docs/SYNC.md 3, one way). Both run in the app's process without opening it, read
// the paired PCs the app shared (AppGroup) and talk to them over the home network or Tailscale with the shared tokens.

enum ParityIntentsSend {
    /// The paired PCs this process can reach, after the switches allow it.
    static func snapshot(feature: String) throws -> SharedSnapshot {
        if AppGroup.readSwitches() { throw IntentFailure("\(OrbitOff.message). Turn it on in Orbithread first.") }
        guard Features.isOn(feature) else { throw IntentFailure("That’s turned off in Orbithread’s Features.") }
        guard let snap = AppGroup.load(), !snap.agents.isEmpty else { throw IntentFailure("Open Orbithread and pair a PC first.") }
        return snap
    }

    /// Posts `m` through the first paired PC that takes it (it passes it on to the others).
    static func post(_ m: Msg, _ snap: SharedSnapshot) async -> Bool {
        for a in snap.agents {
            guard let c = await PCRoute.reach(snap.ways(a.id)) else { continue }
            if (try? await c.post(m)) != nil { return true }
        }
        return false
    }
}

struct ReportBatteryIntent: AppIntent {
    static var title: LocalizedStringResource = "Report battery to my PCs"
    static var description = IntentDescription("Tells your paired PCs this iPhone’s battery level. Run it from a Shortcuts automation (Battery Level or Charger) to keep them up to date while Orbithread is closed.")
    static var openAppWhenRun = false

    @Parameter(title: "Battery level", description: "0 to 100. Empty: this iPhone’s level now.")
    var level: Int?

    @Parameter(title: "Charging", description: "Empty: whether this iPhone is charging now.")
    var charging: Bool?

    init() {}

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let snap = try ParityIntentsSend.snapshot(feature: "alerts")
        let (now, name) = await MainActor.run { () -> ((Int?, Bool), String) in
            UIDevice.current.isBatteryMonitoringEnabled = true
            let l = UIDevice.current.batteryLevel
            let s = UIDevice.current.batteryState
            return ((l < 0 ? nil : Int((l * 100).rounded()), s == .charging || s == .full), PhoneName.read(OrbitOff.store, fallback: UIDevice.current.name))
        }
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        let rep = PhoneBattery.report(id: snap.phoneId, name: name, version: version, level: level ?? now.0,
                                      charging: charging ?? now.1, now: Date())
        guard rep.battery != nil else { throw IntentFailure("iOS didn’t give the battery level. Pass it from Get Battery Level.") }
        var told = 0
        for a in snap.agents {
            guard let c = await PCRoute.reach(snap.ways(a.id)) else { continue }
            if (try? await c.report(rep)) != nil { told += 1 }
        }
        guard told > 0 else { throw IntentFailure("None of your PCs answered.") }
        return .result(dialog: "Battery \(rep.battery?.level ?? 0)% sent to \(told == 1 ? "your PC" : "\(told) PCs").")
    }
}

/// The Focus filter (Settings → Focus → a Focus → Add Filter → Orbit). iOS runs it when that Focus turns on, with the
/// values set here, and when it turns off, with the default ones: so "Do Not Disturb on my PCs" on means the PCs follow
/// the Focus on and off.
struct OrbitFocusFilter: SetFocusFilterIntent {
    static var title: LocalizedStringResource = "Orbithread"
    static var description = IntentDescription("Turns on Do Not Disturb on your PCs while this Focus is on.")

    @Parameter(title: "Do Not Disturb on my PCs", default: false)
    var dnd: Bool

    var displayRepresentation: DisplayRepresentation {
        DisplayRepresentation(title: dnd ? "Do Not Disturb on my PCs" : "PCs unchanged")
    }

    init() {}

    func perform() async throws -> some IntentResult {
        let snap = try ParityIntentsSend.snapshot(feature: "sync")
        _ = await ParityIntentsSend.post(DndSync.message(on: dnd, phoneId: snap.phoneId, now: Date()), snap)
        return .result()
    }
}
