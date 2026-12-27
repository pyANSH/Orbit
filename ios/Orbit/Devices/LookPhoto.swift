// SPDX-License-Identifier: GPL-3.0-or-later
import CoreImage
import ImageIO
import UniformTypeIdentifiers
import Vision

/// Makes a device's picture out of a photo: the device cut out of its background when iOS finds one, and small enough to send.
enum LookPhoto {
    struct Ready {
        let data: Data
        let type: String
    }

    static func prepare(_ data: Data) async -> Ready? {
        guard let photo = scaled(data) else { return nil }
        // One that has no background already, such as a maker's picture, is used as it is.
        let cut = hasAlpha(photo) ? photo : cutOut(photo)
        let image = cut ?? photo
        let type: UTType = cut == nil ? .jpeg : .png
        let out = NSMutableData()
        guard let to = CGImageDestinationCreateWithData(out, type.identifier as CFString, 1, nil) else { return nil }
        CGImageDestinationAddImage(to, image, [kCGImageDestinationLossyCompressionQuality: 0.85] as CFDictionary)
        guard CGImageDestinationFinalize(to) else { return nil }
        return Ready(data: out as Data, type: cut == nil ? "image/jpeg" : "image/png")
    }

    static func hasAlpha(_ image: CGImage?) -> Bool {
        switch image?.alphaInfo {
        case .first, .last, .premultipliedFirst, .premultipliedLast: true
        default: false
        }
    }

    /// Upright and at most 1600 px, read without decoding the whole photo first.
    private static func scaled(_ data: Data) -> CGImage? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
        return CGImageSourceCreateThumbnailAtIndex(source, 0, [
            kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: 1600
        ] as CFDictionary)
    }

    private static func cutOut(_ photo: CGImage) -> CGImage? {
        let handler = VNImageRequestHandler(cgImage: photo)
        let request = VNGenerateForegroundInstanceMaskRequest()
        guard (try? handler.perform([request])) != nil, let found = request.results?.first, !found.allInstances.isEmpty,
              let buffer = try? found.generateMaskedImage(ofInstances: found.allInstances, from: handler, croppedToInstancesExtent: true)
        else { return nil }
        let image = CIImage(cvPixelBuffer: buffer)
        return CIContext().createCGImage(image, from: image.extent, format: .RGBA8, colorSpace: CGColorSpace(name: CGColorSpace.sRGB))
    }
}
