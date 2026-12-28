// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Before the first PC is paired.
struct WelcomeView: View {
    let pair: () -> Void

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                DeviceArt(form: .laptop, finish: .silver)
                    .frame(maxWidth: 240)
                    .frame(maxWidth: .infinity)
                    .accessibilityHidden(true)
                Text("Connect a PC or Mac")
                    .font(.title.weight(.semibold))
                Text("Install Orbithread on your computer. Connect both devices to the same Wi-Fi, then choose **Add a phone** on the computer.")
                    .foregroundStyle(Palette.muted)
                Button(action: pair) {
                    Text("Connect to your PC")
                }
                .buttonStyle(.primary)
                Label(Privacy.line, systemImage: "lock")
                    .font(.footnote)
                    .foregroundStyle(Palette.muted)
            }
            .padding(24)
        }
        .scrollBounceBehavior(.basedOnSize)
        .defaultScrollAnchor(.center, for: .alignment)
        .background(Palette.page)
    }
}
