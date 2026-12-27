// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// How one device is drawn in the Devices tab. Only that: its place in the list, its menu, its buttons and what a tap
// does belong to the views around these (DeviceListRow, MainPCPanel).

/// A device in the list: icon, name and state.
struct DeviceFace: View {
    let device: Device

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: device.symbol).font(.title3).frame(width: Metrics.rowIcon)
            VStack(alignment: .leading, spacing: 2) {
                Text(device.name)
                DeviceStateLine(device: device)
            }
            .multilineTextAlignment(.leading)
            Spacer(minLength: 8)
        }
        .foregroundStyle(DeviceStatus.here(device) ? Palette.text : Palette.muted)
    }
}

/// The main PC in its panel: name and state.
struct MainPCFace: View {
    let device: Device

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(device.name).font(.title2.weight(.semibold))
            DeviceStateLine(device: device)
        }
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
