// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// An accessory's picture in a square: the photo chosen for it, else its drawing, else its symbol.
struct AccessoryPicture: View {
    let device: Device

    var body: some View {
        let looks = DeviceLooks.shared
        Color.clear
            .aspectRatio(1, contentMode: .fit)
            .overlay {
                if let photo = looks.image(.picture, of: device) {
                    if photo.cutOut {
                        Image(uiImage: photo.image).resizable().scaledToFit().shadow(color: .black.opacity(0.2), radius: 2, y: 1)
                    } else {
                        Color.clear.overlay { Image(uiImage: photo.image).resizable().scaledToFill() }.clipShape(.rect(cornerRadius: 8))
                    }
                } else if let form = looks.form(of: device) {
                    AccessoryArt(form: form)
                } else {
                    Image(systemName: device.symbol).resizable().scaledToFit().fontWeight(.light).scaleEffect(0.6).foregroundStyle(Palette.muted)
                }
            }
            .opacity(DeviceStatus.here(device) ? 1 : 0.5)
            .accessibilityHidden(true)
    }
}
