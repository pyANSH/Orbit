// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// What plays, as a picture: the player's cover, or a note when it gave none.
struct Cover: View {
    @Environment(\.panelGround) private var ground
    let media: Media
    let size: CGFloat

    var body: some View {
        Group {
            if let image = media.artData.flatMap(UIImage.init(data:)) {
                Image(uiImage: image).resizable().scaledToFill()
            } else {
                Image(systemName: "music.note")
                    .font(.system(size: size * 0.4))
                    .foregroundStyle(Palette.muted)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(ground.tile)
            }
        }
        .frame(width: size, height: size)
        .clipShape(.rect(cornerRadius: max(size * 0.12, 6)))
        .accessibilityHidden(true)
    }
}

extension Media {
    /// The track, or the app's name when it has no title.
    var heading: String { [title, app].compactMap { $0 }.first { !$0.isEmpty } ?? "Playing" }
}
