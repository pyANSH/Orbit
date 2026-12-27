// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Before the first PC is paired.
struct WelcomeView: View {
    let pair: () -> Void

    var body: some View {
        VStack(spacing: 20) {
            Image(systemName: "circle.circle")
                .font(.system(size: 64, weight: .light))
                .foregroundStyle(.secondary)
            Text("Control your PCs and Macs")
                .font(.title2.weight(.semibold))
            Text("Install Orbithread on a Windows PC or Mac. On the PC, open Orbithread, then **Add a phone**, and scan its code here or with this iPhone's Camera, on the same Wi-Fi.")
                .multilineTextAlignment(.center)
                .foregroundStyle(.secondary)
            Button(action: pair) {
                Text("Connect to your PC").frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .controlSize(.large)
            Text(Privacy.line)
                .font(.footnote)
                .multilineTextAlignment(.center)
                .foregroundStyle(.secondary)
        }
        .padding(32)
    }
}
