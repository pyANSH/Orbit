// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The player in full.
struct PlayerSheet: View {
    @EnvironmentObject private var store: Store

    var body: some View {
        if let d = store.player { PlayerRow(device: d).padding(24).presentationDetents([.medium]) }
    }
}
