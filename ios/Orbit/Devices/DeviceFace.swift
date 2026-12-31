// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// How one device is drawn in the Devices tab. Only that: its place in the list, its menu, its buttons and what a tap
// does belong to the views around these (DeviceTile, DeviceListRow, MainPCPanel).

/// A device in a row: icon, name and state.
struct DeviceFace: View {
    let device: Device

    var body: some View {
        HStack(spacing: 12) {
            if device.isAccessory {
                AccessoryPicture(device: device).frame(width: Metrics.rowIcon)
            } else {
                Image(systemName: device.symbol).font(.title3).frame(width: Metrics.rowIcon)
            }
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

/// The main PC in its panel: its picture, name and state.
struct MainPCFace: View {
    let device: Device

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            DevicePicture(device: device)
                .frame(maxWidth: 270)
                .frame(maxWidth: .infinity)
            HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(device.name).font(.title2.weight(.semibold))
                    DeviceStateLine(device: device)
                }
                .multilineTextAlignment(.leading)
                Spacer(minLength: 0)
                RowChevron()
            }
        }
        .contentShape(.rect)
    }
}

/// The light a device's wallpaper throws on its card, fading into the card's own colour. Nothing while the device is off:
/// its screen is dark.
struct WallpaperGlow: View {
    let device: Device

    var body: some View {
        if DeviceStatus.here(device), let glow = DeviceLooks.shared.image(.wallpaper, of: device)?.glow {
            Color.clear
                .overlay { Image(uiImage: glow).resizable().scaledToFill() }
                // Over the light, not a mask on it: a mask is worked out again for every frame of a scroll.
                .overlay { LinearGradient(colors: [Palette.surface.opacity(0.45), Palette.surface], startPoint: .top, endPoint: .bottom) }
                .accessibilityHidden(true)
        }
    }
}
