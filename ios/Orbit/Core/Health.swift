// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Per paired PC: whether the app should talk to it now. A PC that answered 401 doesn't know this iPhone any more
/// (it was removed there): asking again every 10 seconds would only count failed logins on the PC, which blocks the
/// address and warns "Orbit blocked <iPhone>" after 10 a minute (PROTOCOL 19.3), so it waits for a new pairing.
/// A PC that answered 429 is left alone for a minute.
struct AgentHealth: Equatable, Codable {
    /// PC ids that must be paired again.
    private(set) var needsPair: Set<String> = []
    /// PC id → not before this time (seconds since 1970).
    private(set) var backoff: [String: Double] = [:]

    static let backoffFor: TimeInterval = 60

    func shouldAsk(_ id: String, now: Date) -> Bool {
        !needsPair.contains(id) && (backoff[id].map { now.timeIntervalSince1970 >= $0 } ?? true)
    }

    /// Records what a request to PC `id` ended with (nil = it worked).
    mutating func record(_ id: String, _ error: Error?, now: Date) {
        guard let e = error as? APIError else {
            if error == nil { backoff[id] = nil }
            return
        }
        switch e.kind {
        case .http(401): needsPair.insert(id)
        case .http(429): backoff[id] = now.addingTimeInterval(Self.backoffFor).timeIntervalSince1970
        default: break
        }
    }

    mutating func paired(_ id: String) {
        needsPair.remove(id)
        backoff[id] = nil
    }

    mutating func forget(_ id: String) { paired(id) }

    /// A manual refresh tries the PCs that were only waiting out a 429 again.
    mutating func clearBackoff() { backoff = [:] }
}

/// The privacy line on the first page (docs/TRANSPARENCY.md): what the iPhone app sends where.
enum Privacy {
    static let line = "Your data stays on your own devices: on your home Wi-Fi, or over Tailscale if you add it for away from home. Nothing is sent to us or shared with anyone else."

    struct Item: Identifiable, Hashable {
        var title: String
        var text: String
        var id: String { title }
    }

    /// "What leaves this device": every exception, plainly.
    static let details: [Item] = [
        Item(title: "Your PCs and Macs", text: "Orbithread talks only to the PCs and Macs you pair it with: over your Wi-Fi, encrypted and only to the key the PC showed at pairing, or, if you add it for away from home, over Tailscale's encrypted connection. It has no server of its own, no account, no analytics and no ads."),
        Item(title: "Tailscale (optional)", text: "Only if you add it for away from home: Tailscale's service keeps your devices connected: it knows their names and addresses, but it can't read what Orbithread sends between them."),
        Item(title: "Apple", text: "If you turned on sharing with app developers in iOS Settings, or test Orbithread in TestFlight, Apple can pass crash reports to the developer. Orbithread adds nothing to them."),
        Item(title: "Links you open", text: "A link a PC sends you opens in your browser only when you tap it."),
        Item(title: "Camera", text: "The pairing scanner reads the code on this iPhone and sends no picture. If a PC asks for this iPhone's camera and you allow it, the video goes to that PC alone, while Orbithread is open and until you stop."),
        Item(title: "Microphone", text: "While you use this iPhone as a PC's microphone, the sound goes to that PC alone. It stops when you leave Orbithread, unless you allow it in the background. A meeting you record stays on this iPhone until the PC you chose has it."),
        Item(title: "Clipboard", text: "What you paste goes to the PCs you send it to. With Clipboard sync on, text and pictures you copied go to your devices while Orbithread is open."),
        Item(title: "Notes", text: "This iPhone keeps a copy of your notes, outside its backup. What you change goes to one of your PCs when it answers."),
        Item(title: "Calendar", text: "Off unless you turn it on. Then your next 24 hours of events go to your PCs while Orbithread is open."),
        Item(title: "Photos", text: "Off unless you turn on Screenshots to your PCs. Then new screenshots go to the PC you chose. Other photos go only when you share or send them, or add them to a note or a meeting."),
        Item(title: "Home and away", text: "Orbithread never reads your location. Only the Shortcuts actions you add tell your PCs that you arrived or left."),
        Item(title: "Notifications while closed", text: "Off unless you turn it on. Then what your PCs send this iPhone goes through the relay whose address you typed and Apple's push service, sealed to a key only this iPhone holds: neither can read it. The relay sees this iPhone's push address, one made-up address per PC, your PCs' and this iPhone's internet addresses, and each message's time, size and whether it is a call. Apple sees that Orbithread on this iPhone got a notification or a call, when, and its size. Orbithread runs no relay."),
    ]
}
