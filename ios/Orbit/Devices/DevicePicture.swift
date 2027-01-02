// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// A device's picture: the one chosen for it, else the drawing of its form with its wallpaper on the screen, else its
/// symbol. All stand on the same line in the same box.
struct DevicePicture: View {
    let device: Device
    /// Shown on the drawn screen in place of the wallpaper: the last picture of the PC's screen.
    var screen: UIImage?

    var body: some View {
        let looks = DeviceLooks.shared
        let look = looks.look(of: device)
        let here = DeviceStatus.here(device)
        Group {
            if let picture = looks.image(.picture, of: device) {
                ChosenPicture(image: picture).saturation(here ? 1 : 0).opacity(here ? 1 : 0.6)
            } else if device.isAccessory {
                AccessoryPicture(device: device, large: true).frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let form = DeviceForm.of(kind: device.kind, look: look) {
                let wallpaper = screen ?? looks.image(.wallpaper, of: device)?.image
                // A phone is often out of reach in a pocket. That says nothing about its screen, so it keeps its wallpaper.
                let away = !here && wallpaper != nil && (form == .phone || form == .tablet)
                DeviceArt(form: form, finish: .of(os: device.os, look: look), wallpaper: wallpaper.map(Image.init), on: here || away)
                    .equatable()
                    .opacity(away ? 0.65 : 1)
            } else {
                Color.clear.overlay { Image(systemName: device.symbol).resizable().scaledToFit().fontWeight(.ultraLight).padding(.vertical, 24) }
                    .foregroundStyle(here ? Palette.text : Palette.muted)
            }
        }
        .aspectRatio(DeviceArt.ratio, contentMode: .fit)
        .accessibilityHidden(true)
    }
}

/// One without a background stands where the drawing would; a whole photo gets rounded corners.
struct ChosenPicture: View {
    let image: LookImage

    var body: some View {
        if image.cutOut {
            CutOutPicture(image: image.image)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottom)
        } else {
            Color.clear.overlay { Image(uiImage: image.image).resizable().scaledToFill() }.clipShape(.rect(cornerRadius: Metrics.tileRadius))
        }
    }
}

/// A cut out picture with the shadow drawn into it: the device itself fills the frame, its shadow falls outside.
struct CutOutPicture: View {
    let image: UIImage

    var body: some View {
        Image(uiImage: image).resizable().scaledToFit().scaleEffect(1 + 2 * PictureBake.shadowRoom)
    }
}
