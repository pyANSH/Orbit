// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import UserNotifications

// How a pushed message is shown (docs/PROTOCOL.md 44): used by the Notification Service Extension, which turns the
// relay's placeholder "Orbit / New message" into the real text, and by the app for its answer buttons.

enum PushNotification {
    /// Fills c from m. False when m is nothing to show (the placeholder then stays).
    static func apply(_ m: PushMessage, to c: UNMutableNotificationContent) -> Bool {
        guard let p = PushContent.of(m) else { return false }
        c.title = p.title
        c.subtitle = p.subtitle
        c.body = p.body
        c.threadIdentifier = m.pc
        // Only what the app needs when the notification is opened or answered. The extension keeps the sealed box
        // ("o", "t") too: the app opens it again and acts only on what is inside (PushBox.opened).
        var info: [String: Any] = ["id": m.id, "pc": m.pc, "k": m.k]
        if m.k == "link", let b = m.b { info["url"] = b }
        c.userInfo = info
        if p.timeSensitive { c.interruptionLevel = .timeSensitive }
        // Without the Critical Alerts entitlement nothing rings through the silent switch or a Focus that silences
        // Orbit; time-sensitive breaks through a Focus that allows it.
        c.sound = p.ring ? UNNotificationSound.defaultRingtone : UNNotificationSound.default
        c.categoryIdentifier = p.category
        return true
    }

    static let ringRepeatPrefix = "orbit.ring."
    /// Seconds after the first ring that the ringtone sounds again.
    static let ringRepeats: [TimeInterval] = [10, 20]

    /// Find my iPhone while Orbit is closed: iOS plays a notification's sound once, so the ringtone sounds again 10
    /// and 20 s later (time-sensitive, like the first), about as long as a ring on Android. Opening Orbit or Stop
    /// takes back what hasn't sounded (clearRingRepeats). `done` runs once iOS has them.
    static func scheduleRingRepeats(_ m: PushMessage, like c: UNNotificationContent, done: @escaping () -> Void) {
        let center = UNUserNotificationCenter.current()
        let group = DispatchGroup()
        for (i, after) in ringRepeats.enumerated() {
            guard let r = c.mutableCopy() as? UNMutableNotificationContent else { continue }
            r.userInfo = [:] // a tap on a repeat only opens Orbit, which reads the ring from the PC
            r.threadIdentifier = m.pc
            let req = UNNotificationRequest(identifier: "\(ringRepeatPrefix)\(m.id).\(i)", content: r,
                                            trigger: UNTimeIntervalNotificationTrigger(timeInterval: after, repeats: false))
            group.enter()
            center.add(req) { _ in group.leave() }
        }
        group.notify(queue: .main, execute: done)
    }

    /// Takes back the ring's repeats, those waiting and those shown.
    static func clearRingRepeats() {
        let center = UNUserNotificationCenter.current()
        center.getPendingNotificationRequests { reqs in
            center.removePendingNotificationRequests(withIdentifiers: reqs.map(\.identifier).filter { $0.hasPrefix(ringRepeatPrefix) })
        }
        center.getDeliveredNotifications { list in
            center.removeDeliveredNotifications(withIdentifiers: list.map(\.request.identifier).filter { $0.hasPrefix(ringRepeatPrefix) })
        }
    }

    static let textAction = "text"
    static let optionPrefix = "o:"

    /// The category for p's answer buttons (an option tapped sends its text; "Reply" sends what was typed).
    /// Answering asks to unlock the iPhone first: an agent may be asking something that matters.
    static func category(_ p: PushContent) -> UNNotificationCategory? {
        guard !p.category.isEmpty else { return nil }
        var actions: [UNNotificationAction] = p.options.enumerated().map { i, o in
            UNNotificationAction(identifier: "\(optionPrefix)\(i)", title: o, options: [.authenticationRequired])
        }
        if p.allowText {
            actions.append(UNTextInputNotificationAction(identifier: textAction, title: "Reply", options: [.authenticationRequired],
                                                         textInputButtonTitle: "Send", textInputPlaceholder: "Your answer"))
        }
        return UNNotificationCategory(identifier: p.category, actions: actions, intentIdentifiers: [], options: [])
    }

    /// The answer a response carries: the option of `p` (the question in the box) or the typed text; nil for a plain
    /// tap or a dismissal.
    static func answer(_ r: UNNotificationResponse, to p: PushContent) -> String? {
        if let t = r as? UNTextInputNotificationResponse {
            guard p.allowText else { return nil }
            let s = t.userText.trimmingCharacters(in: .whitespacesAndNewlines)
            return s.isEmpty ? nil : s
        }
        return p.option(r.actionIdentifier, prefix: optionPrefix)
    }

    /// Adds p's answer buttons to the ones registered already; `done` runs once iOS has them.
    static func register(_ p: PushContent, done: @escaping () -> Void) {
        guard let category = category(p) else {
            done()
            return
        }
        let center = UNUserNotificationCenter.current()
        center.getNotificationCategories { have in
            var all = have.filter { $0.identifier != category.identifier }
            if all.count >= 32 { all = Set(all.prefix(31)) } // keep the list small; old questions lose their buttons
            all.insert(category)
            center.setNotificationCategories(all)
            done()
        }
    }
}
