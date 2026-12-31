// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// What plays, as a picture: the player's cover, or a note when it gave none. The small one that comes with the device
/// list shows at once; where it would be blurred, the full one takes its place.
struct Cover: View {
    @EnvironmentObject private var store: Store
    @Environment(\.panelGround) private var ground
    @State private var full: FullCover?
    @State private var small: (art: String, image: UIImage)?
    let device: Device
    let media: Media
    let size: CGFloat

    var body: some View {
        let thumbnail = small?.art == media.art ? small?.image : nil
        Group {
            if let image = full?.id == media.cover ? full?.image ?? thumbnail : thumbnail {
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
        // Position and volume updates don't change the artwork.
        .task(id: media.art) {
            guard let art = media.art else { small = nil; return }
            guard small?.art != art, let bytes = media.artData,
                  let image = await UIImage(data: bytes)?.byPreparingForDisplay(), !Task.isCancelled else { return }
            small = (art, image)
        }
        .task(id: media.cover) {
            guard size > 32, let id = media.cover, let pc = store.agent(device.id) else { return }
            if FullCover.last?.id != id, let data = try? await store.client(pc).mediaCover(), let image = await UIImage(data: data)?.byPreparingForDisplay() {
                guard !Task.isCancelled else { return }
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
