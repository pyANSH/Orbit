// SPDX-License-Identifier: GPL-3.0-or-later
import CoreImage
import UIKit

/// Blurs and shadows drawn once into a picture. As view effects iOS works them out again for every frame of a scroll, and
/// blurring a whole wallpaper takes longer than a frame lasts. Runs on any thread.
enum PictureBake {
    /// How far a wallpaper's light spreads on a card, as a share of the picture's longer side.
    static let glow: CGFloat = 0.08
    /// The same for a page's backdrop, which keeps more of the picture's shapes.
    static let backdrop: CGFloat = 0.03
    /// Room for the shadow on each side of a cut out picture, as a share of that side.
    static let shadowRoom: CGFloat = 0.08

    /// Nothing sharp is left in a blurred picture, so it needs few pixels at any size.
    private static let blurredSide: CGFloat = 160
    /// Without colour management the colours mix as they do in a view's own blur.
    private static let context = CIContext(options: [.cacheIntermediates: false, .workingColorSpace: NSNull()])

    static func blurred(_ image: UIImage, spread: CGFloat) -> UIImage? {
        let side = max(image.size.width, image.size.height)
        guard side > 0 else { return nil }
        let scale = min(1, blurredSide / side)
        let size = CGSize(width: max(1, (image.size.width * scale).rounded()), height: max(1, (image.size.height * scale).rounded()))
        guard let small = draw(size, opaque: true, { image.draw(in: CGRect(origin: .zero, size: size)) }).cgImage else { return nil }
        let picture = CIImage(cgImage: small)
        let soft = picture.clampedToExtent().applyingGaussianBlur(sigma: spread * max(size.width, size.height)).cropped(to: picture.extent)
        return context.createCGImage(soft, from: picture.extent, format: .RGBA8, colorSpace: small.colorSpace).map { UIImage(cgImage: $0) }
    }

    /// A cut out picture with its shadow, in a canvas that is larger by `shadowRoom` on every side.
    static func shaded(_ image: UIImage) -> UIImage {
        let size = image.size, side = max(size.width, size.height)
        let canvas = CGSize(width: size.width * (1 + 2 * shadowRoom), height: size.height * (1 + 2 * shadowRoom))
        return draw(canvas, opaque: false) {
            UIGraphicsGetCurrentContext()?.setShadow(offset: CGSize(width: 0, height: side * 0.014), blur: side * 0.045,
                                                     color: UIColor.black.withAlphaComponent(0.28).cgColor)
            image.draw(in: CGRect(x: size.width * shadowRoom, y: size.height * shadowRoom, width: size.width, height: size.height))
        }
    }

    /// No larger than `side` pixels, for a picture that shows small.
    static func small(_ image: UIImage, side: CGFloat) -> UIImage {
        let scale = side / max(image.size.width, image.size.height, 1)
        guard scale < 1 else { return image }
        let size = CGSize(width: max(1, image.size.width * scale), height: max(1, image.size.height * scale))
        return draw(size, opaque: false) { image.draw(in: CGRect(origin: .zero, size: size)) }
    }

    private static func draw(_ size: CGSize, opaque: Bool, _ content: () -> Void) -> UIImage {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = opaque
        format.preferredRange = .standard
        return UIGraphicsImageRenderer(size: size, format: format).image { _ in content() }
    }
}
