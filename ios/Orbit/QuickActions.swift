// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit

/// Quick actions on the app icon (long press): iOS hands them to a scene delegate, which SwiftUI apps get through
/// an app delegate. The app sets the list itself (WidgetBridge): Notes, Send, Lock the first PC, scenes.
/// The same app delegate handles iPhone push: the notification delegate at launch and the APNs token
/// (Push/PushCenter.swift).
final class OrbitAppDelegate: NSObject, UIApplicationDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        MainActor.assumeIsolated { PushCenter.shared.launch() }
        return true
    }

    /// Portrait, except while a PC's screen is open (Screen/ScreenOrientation.swift).
    func application(_ application: UIApplication, supportedInterfaceOrientationsFor window: UIWindow?) -> UIInterfaceOrientationMask {
        MainActor.assumeIsolated { ScreenOrientation.allowed }
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        Task { @MainActor in PushCenter.shared.gotToken(deviceToken) }
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        Task { @MainActor in PushCenter.shared.failedToken(error) }
    }

    func application(_ application: UIApplication, configurationForConnecting connectingSceneSession: UISceneSession,
                     options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        // Opened from a quick action while Orbit wasn't running.
        if let item = options.shortcutItem {
            Task { @MainActor in QuickActionRouter.shared.pending = item.type }
        }
        let config = UISceneConfiguration(name: nil, sessionRole: connectingSceneSession.role)
        config.delegateClass = OrbitSceneDelegate.self
        return config
    }
}

final class OrbitSceneDelegate: NSObject, UIWindowSceneDelegate {
    func windowScene(_ windowScene: UIWindowScene, performActionFor shortcutItem: UIApplicationShortcutItem,
                     completionHandler: @escaping (Bool) -> Void) {
        Task { @MainActor in QuickActionRouter.shared.pending = shortcutItem.type }
        completionHandler(true)
    }
}

/// The quick action waiting to be done once Home is on screen.
@MainActor
final class QuickActionRouter: ObservableObject {
    static let shared = QuickActionRouter()

    /// The item's type: "notes", "send", "lock:<PC id>" or "scene:<scene id>".
    @Published var pending: String?

    static func type(_ item: QuickMenu.Item) -> String {
        item.target.map { "\(item.kind.rawValue):\($0)" } ?? item.kind.rawValue
    }

    static func shortcutItems(_ items: [QuickMenu.Item]) -> [UIApplicationShortcutItem] {
        items.map { i in
            let icon: String
            switch i.kind {
            case .notes: icon = "note.text"
            case .send: icon = "paperplane"
            case .lock: icon = "lock.fill"
            case .scene: icon = "sparkles"
            }
            return UIApplicationShortcutItem(type: Self.type(i), localizedTitle: i.title, localizedSubtitle: nil,
                                             icon: UIApplicationShortcutIcon(systemImageName: icon), userInfo: nil)
        }
    }
}
