// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit

// The colours of content. Glass belongs to what floats over it: bars, sheets, the player and floating buttons, which
// the system draws. A panel of content is never glass, and nothing inside a glass sheet is glass again (Kit/Panel).

extension Color {
    /// 0xRRGGBB for each appearance.
    init(dark: UInt32, light: UInt32) {
        self.init(uiColor: UIColor { $0.userInterfaceStyle == .dark ? UIColor(rgb: dark) : UIColor(rgb: light) })
    }
}

extension UIColor {
    convenience init(rgb: UInt32) {
        self.init(red: CGFloat(rgb >> 16 & 0xFF) / 255, green: CGFloat(rgb >> 8 & 0xFF) / 255, blue: CGFloat(rgb & 0xFF) / 255, alpha: 1)
    }
}

/// What each token of design/tokens.json is for on the iPhone. Views use these, not Tokens.
enum Palette {
    /// Behind the panels. Light mode takes the greyer token, so white panels stand out without a shadow.
    static let page = Color(uiColor: UIColor { UIColor($0.userInterfaceStyle == .dark ? Tokens.bg : Tokens.raised).resolvedColor(with: $0) })
    static let surface = Tokens.surface
    /// A button or tile on a panel.
    static let raised = Color(uiColor: UIColor { UIColor($0.userInterfaceStyle == .dark ? Tokens.raised : Tokens.raisedHover).resolvedColor(with: $0) })
    /// The same inside a glass sheet, where a solid fill would hide the glass.
    static let onGlass = Color.primary.opacity(0.08)
    /// An action tile and its outline. A wallpaper tints the card behind it, so it can't rely on its fill to stand out:
    /// the outline has 3:1 against the fill.
    static let action = Color(dark: 0x242428, light: 0xFFFFFF)
    static let actionEdge = Color(dark: 0x74747C, light: 0x909097)
    static let line = Tokens.line
    /// The edge of a card on the page: just enough to end one whose colour comes close to the page's.
    static let edge = Color.primary.opacity(0.07)
    static let text = Tokens.text
    static let muted = Tokens.muted
    /// Online, unread, and a switch that is on.
    static let live = Tokens.live
    static let warn = Tokens.bad
    static let danger = Tokens.danger
}
