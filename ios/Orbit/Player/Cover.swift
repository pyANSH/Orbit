// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// What plays, as a picture: the player's cover, or a note when it gave none. The small one that comes with the device
/// list shows at once; where it would be blurred, the full one takes its place.
struct Cover: View {
    @EnvironmentObject private var store: Store
    @Environment(\.panelGround) private var ground
    @State private var full: FullCover?
    let device: Device
    let media: Media
    let size: CGFloat

    var body: some View {
        Group {
            if let image = full?.id == media.cover ? full?.image : media.artData.flatMap(UIImage.init(data:)) {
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
        .task(id: media.cover) {
            guard size > 32, let id = media.cover, let pc = store.agent(device.id) else { return }
            if FullCover.last?.id != id, let data = try? await store.client(pc).mediaCover(), let image = await UIImage(data: data)?.byPreparingForDisplay() {
                FullCover.last = FullCover(id: id, image: image)
            }
            if FullCover.last?.id == id { full = FullCover.last }
        }
    }
}

private struct FullCover {
    let id: String
    let image: UIImage
    /// Kept for the next view that shows it.
    @MainActor static var last: FullCover?
}

extension Media {
    /// The track, or the app's name when it has no title.
    var heading: String { [title, app].compactMap { $0 }.first { !$0.isEmpty } ?? "Playing" }
}
