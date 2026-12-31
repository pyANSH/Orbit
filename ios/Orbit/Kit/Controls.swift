// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The one filled button of a screen. The system's prominent style writes white on its tint, and Orbithread's accent
/// is white in dark mode, so the label's colour comes from the tokens too.
struct PrimaryButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var enabled
    /// Ends something that is running, such as the camera.
    var stops = false
    /// As wide as its label, beside other buttons.
    var inline = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font((inline ? Font.subheadline : .body).weight(.semibold))
            .foregroundStyle(stops ? Color.white : Tokens.accentText)
            .padding(.horizontal, inline ? 14 : 20)
            .padding(.vertical, inline ? 8 : 12)
            .frame(maxWidth: inline ? nil : .infinity, minHeight: inline ? 36 : 50)
            .background(stops ? Palette.danger : Tokens.accent, in: .capsule)
            .opacity(!enabled ? 0.4 : configuration.isPressed ? 0.75 : 1)
            .contentShape(.capsule)
    }
}

extension ButtonStyle where Self == PrimaryButtonStyle {
    static var primary: PrimaryButtonStyle { PrimaryButtonStyle() }
    static var primaryInline: PrimaryButtonStyle { PrimaryButtonStyle(inline: true) }
    static var primaryStop: PrimaryButtonStyle { PrimaryButtonStyle(stops: true) }
}

extension View {
    /// Orbithread's colour on the system's controls. Every window's root needs it, and
    /// every sheet: a toggle style doesn't reach into one. The tint is black on light and white
    /// on dark, which a switch can't use: its knob is white.
    func orbitControls() -> some View {
        tint(Tokens.accent).toggleStyle(SwitchToggleStyle(tint: Palette.live))
    }
}
