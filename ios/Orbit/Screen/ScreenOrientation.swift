// SPDX-License-Identifier: GPL-3.0-or-later
import UIKit

/// Which way up Orbit may be. Every screen is made for portrait; only the PC screen viewer turns, and it lets go of
/// that when it closes. The app delegate answers iOS from here (QuickActions.swift).
@MainActor
enum ScreenOrientation {
    private(set) static var allowed: UIInterfaceOrientationMask = .portrait

    /// The viewer opened: it follows the iPhone.
    static func viewerOpened() {
        allowed = .allButUpsideDown
        update()
    }

    static func viewerClosed() {
        allowed = .portrait
        update()
        request(.portrait)
    }

    /// The Rotate button. Landscape also with the iPhone's rotation lock on, until the button is pressed again.
    static func turn(toLandscape: Bool) {
        allowed = toLandscape ? .landscape : .allButUpsideDown
        update()
        request(toLandscape ? .landscape : .portrait)
    }

    private static var scene: UIWindowScene? {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        return scenes.first { $0.activationState == .foregroundActive } ?? scenes.first
    }

    /// iOS asks each view controller again.
    private static func update() {
        for w in scene?.windows ?? [] {
            var c = w.rootViewController
            while let at = c {
                at.setNeedsUpdateOfSupportedInterfaceOrientations()
                c = at.presentedViewController
            }
        }
    }

    private static func request(_ m: UIInterfaceOrientationMask) {
        scene?.requestGeometryUpdate(.iOS(interfaceOrientations: m)) { _ in }
    }
}
