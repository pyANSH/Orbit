// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import Foundation

// The buttons of widgets that need no unlocking. Like Lock and Mute they work from a locked iPhone, so they
// also work in StandBy: none of them opens anything or can lose work.

struct MediaIntent: AppIntent {
    static var title: LocalizedStringResource = "Control what a PC plays"
    static var isDiscoverable = false
    static var authenticationPolicy: IntentAuthenticationPolicy = .alwaysAllowed
    @Parameter(title: "PC") var pc: String
    @Parameter(title: "Action") var action: String

    init() {}
    init(pc: String, action: String) { self.pc = pc; self.action = action }

    func perform() async throws -> some IntentResult {
        try await PCActions.perform(on: pc, feature: "media") { client, _ in
            func media() async -> Media? { try? await client.devices().devices.first { $0.id == pc }?.media }
            let before = await media()
            try await client.media(action)
            // The widget redraws as soon as this returns: give the player a moment, or it would show the old song.
            for _ in 0..<4 {
                try await Task.sleep(nanoseconds: 400_000_000)
                let now = await media()
                if now?.track != before?.track || now?.isPlaying != before?.isPlaying { break }
            }
        }
        return .result()
    }
}

struct RingIntent: AppIntent {
    static var title: LocalizedStringResource = "Ring a device"
    static var isDiscoverable = false
    static var authenticationPolicy: IntentAuthenticationPolicy = .alwaysAllowed
    @Parameter(title: "Device") var device: String
    @Parameter(title: "Stop") var stop: Bool

    init() {}
    init(device: String, stop: Bool) { self.device = device; self.stop = stop }

    func perform() async throws -> some IntentResult {
        try await PCActions.ring(device, stop: stop)
        Ringing.set(device, on: !stop)
        return .result()
    }
}

/// Volume, waking a PC, and stopping a shutdown that waits.
struct EasyActionIntent: AppIntent {
    static let allowed: Set<String> = ["volume_up", "volume_down", "wake", "cancel"]
    static var title: LocalizedStringResource = "Run a PC action from a widget"
    static var isDiscoverable = false
    static var authenticationPolicy: IntentAuthenticationPolicy = .alwaysAllowed
    @Parameter(title: "PC") var pc: String
    @Parameter(title: "Action") var action: String

    init() {}
    init(pc: String, action: String) { self.pc = pc; self.action = action }

    func perform() async throws -> some IntentResult {
        guard Self.allowed.contains(action) else { throw IntentFailure("This action is unavailable.") }
        try await PCActions.run(action, on: pc)
        return .result()
    }
}

/// A widget asks the PCs again after each of its buttons, so this one has nothing else to do.
struct RefreshIntent: AppIntent {
    static var title: LocalizedStringResource = "Refresh the widget"
    static var isDiscoverable = false
    static var authenticationPolicy: IntentAuthenticationPolicy = .alwaysAllowed
    func perform() async throws -> some IntentResult { .result() }
}

struct NextCardIntent: AppIntent {
    static var title: LocalizedStringResource = "Show the next card"
    static var isDiscoverable = false
    static var authenticationPolicy: IntentAuthenticationPolicy = .alwaysAllowed
    static let key = "tickerOffset"
    static var offset: Int { AppGroup.defaults?.integer(forKey: key) ?? 0 }

    init() {}

    func perform() async throws -> some IntentResult {
        AppGroup.defaults?.set((Self.offset + 1) % 10_000, forKey: Self.key)
        return .result()
    }
}

/// What the Find widget made ring, so that its button says Stop for as long as a ring lasts.
enum Ringing {
    private static let key = "ringing"
    /// A device rings for 30 s at most (docs/PROTOCOL.md 10).
    static let length: TimeInterval = 30

    static func until(now: Date) -> [String: Date] {
        ((AppGroup.defaults?.dictionary(forKey: key) as? [String: Double]) ?? [:])
            .mapValues(Date.init(timeIntervalSince1970:)).filter { $0.value > now }
    }

    static func set(_ id: String, on: Bool) {
        var all = until(now: Date())
        all[id] = on ? Date().addingTimeInterval(length) : nil
        AppGroup.defaults?.set(all.mapValues(\.timeIntervalSince1970), forKey: key)
    }
}

extension PCActions {
    /// Rings a paired PC itself, and a phone or accessory through the first paired PC that lists it.
    static func ring(_ id: String, stop: Bool) async throws {
        let action = stop ? "ring_stop" : "ring"
        guard !AppGroup.readSwitches() else { throw IntentFailure(OrbitOff.message) }
        guard Features.isOn("find") else { throw IntentFailure("That’s turned off in Features.") }
        guard let snap = AppGroup.load() else { throw IntentFailure("Open Orbithread and pair a PC first.") }
        if snap.agent(id) != nil {
            try await run(action, on: id)
            return
        }
        for pc in snap.agents {
            guard let c = await PCRoute.reach(snap.ways(pc.id)), let list = try? await c.devices().devices,
                  list.contains(where: { $0.id == id }) else { continue }
            let r = try await c.action(action, device: id)
            if r.ok == false { throw IntentFailure(r.message ?? "It didn’t ring.") }
            return
        }
        throw IntentFailure("No PC can reach this device right now.")
    }
}
