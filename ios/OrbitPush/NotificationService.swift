// SPDX-License-Identifier: GPL-3.0-or-later
import UserNotifications

/// Opens each push on the iPhone (docs/PROTOCOL.md 44): the relay and Apple only carry ciphertext and the
/// placeholder "Orbit / New message". Anything that doesn't open, isn't from the PC of its pair, is stale or was
/// shown already keeps the placeholder; opening Orbit then fetches the real message from the PC.
final class NotificationService: UNNotificationServiceExtension {
    private var handler: ((UNNotificationContent) -> Void)?
    private var content: UNMutableNotificationContent?

    override func didReceive(_ request: UNNotificationRequest, withContentHandler handler: @escaping (UNNotificationContent) -> Void) {
        self.handler = handler
        let c = (request.content.mutableCopy() as? UNMutableNotificationContent) ?? UNMutableNotificationContent()
        content = c
        guard let m = PushBox.message(userInfo: request.content.userInfo), PushNotification.apply(m, to: c) else {
            finish()
            return
        }
        // The sealed box stays with the notification: a tap or an answer opens it again (PushBox.opened).
        var info = c.userInfo
        info["o"] = request.content.userInfo["o"]
        info["t"] = request.content.userInfo["t"]
        c.userInfo = info
        if m.k == "ring" {
            PushNotification.scheduleRingRepeats(m, like: c) { [weak self] in self?.finish() }
            return
        }
        guard let p = PushContent.of(m), let category = PushNotification.category(p) else {
            finish()
            return
        }
        // The answer buttons: this question's category joins the ones already registered.
        let center = UNUserNotificationCenter.current()
        center.getNotificationCategories { have in
            var all = have.filter { $0.identifier != category.identifier }
            if all.count >= 32 { all = Set(all.prefix(31)) } // keep the list small; old questions lose their buttons
            all.insert(category)
            center.setNotificationCategories(all)
            self.finish()
        }
    }

    /// iOS is about to give up on the extension: show what there is (the placeholder, or the text without buttons).
    override func serviceExtensionTimeWillExpire() { finish() }

    private func finish() {
        guard let h = handler, let c = content else { return }
        handler = nil
        h(c)
    }
}
