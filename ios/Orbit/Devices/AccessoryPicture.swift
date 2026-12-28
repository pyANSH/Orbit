// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// An accessory's picture in a square: the photo chosen for it, else its drawing, else its symbol.
struct AccessoryPicture: View {
    let device: Device
    /// On the accessory's own page.
    var large = false

    var body: some View {
        let looks = DeviceLooks.shared
        Color.clear
            .aspectRatio(1, contentMode: .fit)
            .overlay {
                if let photo = looks.image(.picture, of: device) {
                    if photo.cutOut {
                        CutOutPicture(image: large ? photo.image : photo.small)
                    } else {
                        Color.clear.overlay { Image(uiImage: large ? photo.image : photo.small).resizable().scaledToFill() }.clipShape(.rect(cornerRadius: 8))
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
