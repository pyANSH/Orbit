// SPDX-License-Identifier: GPL-3.0-or-later
import Observation
import UIKit

struct LookImage {
    /// A cut out one has its shadow drawn in, with room around it (CutOutPicture).
    let image: UIImage
    /// It has transparent parts: a device cut out of its background.
    let cutOut: Bool
    /// The same picture for a row or a tile.
    let small: UIImage
    /// A wallpaper's light on a card, and the backdrop of its device's page (PictureBake).
    var glow: UIImage?
    var backdrop: UIImage?
}

/// How each paired PC looks, and its wallpaper and picture (PROTOCOL 69), and the pictures and drawings chosen for other
/// devices, which the PCs keep. Kept from the last time it answered, so a PC
/// that is off still looks like itself. The images are in Caches, unreadable while this iPhone is locked.
@MainActor
@Observable
final class DeviceLooks {
    static let shared = DeviceLooks()

    private(set) var looks: [String: DeviceLook]
    private var images: [String: LookImage] = [:]
    @ObservationIgnored private var asking: Set<String> = []
    /// When an image couldn't be had: not asked again with every refresh.
    @ObservationIgnored private var failed: [String: Date] = [:]
    @ObservationIgnored private let folder = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("DeviceLooks", isDirectory: true)
    private static let key = "deviceLooks"

    private init() {
        looks = UserDefaults.standard.data(forKey: Self.key).flatMap { try? JSONDecoder().decode([String: DeviceLook].self, from: $0) } ?? [:]
    }

    func look(of d: Device) -> DeviceLook? { looks[d.id] ?? d.look }

    func image(_ image: DeviceLook.Image, of d: Device) -> LookImage? { file(image, d.id).flatMap { images[$0] } }

    /// The drawing of an accessory: the one chosen for it, else what its name and kind say.
    func form(of accessory: Device) -> AccessoryForm? {
        look(of: accessory)?.form.flatMap(AccessoryForm.init) ?? AccessoryForm.of(kind: accessory.kind, name: accessory.name)
    }

    /// What a PC says about itself or about another device: remembers it and gets the images that changed.
    func heard(_ look: DeviceLook, of d: Device, client: AgentClient) {
        let old = looks[d.id]
        guard old?.givesWay(to: look) != false else { return }
        // Two PCs that keep the same look give its picture ids of their own.
        if old != look, look.at == nil || old?.at != look.at {
            looks[d.id] = look
            save()
            clean() // the image before, or one that is no longer shared
        }
        for i in DeviceLook.Image.allCases { load(i, of: d.id, from: (client, d.isAgent ? nil : d.id)) }
    }

    /// Reads what is kept for the devices still `listed`, and deletes the rest.
    func sweep(listed: Set<String>) {
        let known = looks.filter { listed.contains($0.key) }
        if known != looks {
            looks = known
            save()
        }
        clean()
        for id in looks.keys { for i in DeviceLook.Image.allCases { load(i, of: id, from: nil) } }
    }

    // MARK: images

    private func file(_ image: DeviceLook.Image, _ device: String) -> String? {
        looks[device]?.id(of: image).map { DeviceLookFiles.name(device: device, image: image, id: $0) }
    }

    /// From this iPhone, else from the PC to ask, which knows the device by `id` (nil: the PC itself).
    private func load(_ image: DeviceLook.Image, of device: String, from pc: (client: AgentClient, id: String?)?) {
        guard let name = file(image, device), images[name] == nil, !asking.contains(name),
              pc == nil || Date().timeIntervalSince(failed[name] ?? .distantPast) > 20 else { return }
        asking.insert(name)
        let url = folder.appendingPathComponent(name)
        Task {
            var found = await Self.read(url, as: image)
            if found == nil, let pc, let data = try? await pc.client.lookImage(image, of: pc.id) {
                found = await Self.decode(data, as: image)
                if found != nil { try? keep(data, at: url) }
            }
            asking.remove(name)
            if let found {
                images[name] = found
                failed[name] = nil
            } else if pc != nil {
                failed[name] = Date()
            }
            clean()
        }
    }

    private func keep(_ data: Data, at url: URL) throws {
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true, attributes: [.protectionKey: FileProtectionType.complete])
        try data.write(to: url, options: [.atomic, .completeFileProtection])
    }

    private nonisolated static func read(_ url: URL, as kind: DeviceLook.Image) async -> LookImage? {
        guard let data = try? Data(contentsOf: url) else { return nil }
        return await decode(data, as: kind)
    }

    /// Decoded here, away from the main thread, no bigger than it can be shown and with its blurs and shadow made.
    private nonisolated static func decode(_ data: Data, as kind: DeviceLook.Image) async -> LookImage? {
        guard let full = UIImage(data: data), full.size.width > 0, full.size.height > 0 else { return nil }
        let scale = min(1, 1600 / max(full.size.width, full.size.height))
        let size = CGSize(width: max(1, full.size.width * scale), height: max(1, full.size.height * scale))
        guard let shown = await full.byPreparingThumbnail(ofSize: size) else { return nil }
        if kind == .wallpaper {
            return LookImage(image: shown, cutOut: false, small: shown, glow: PictureBake.blurred(shown, spread: PictureBake.glow),
                             backdrop: PictureBake.blurred(shown, spread: PictureBake.backdrop))
        }
        let cutOut = LookPhoto.hasAlpha(full.cgImage)
        let picture = cutOut ? PictureBake.shaded(shown) : shown
        return LookImage(image: picture, cutOut: cutOut, small: PictureBake.small(picture, side: 320))
    }

    private func clean() {
        for name in DeviceLookFiles.stale(Array(images.keys), looks: looks) { images[name] = nil }
        let kept = (try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? []
        for name in DeviceLookFiles.stale(kept, looks: looks) { try? FileManager.default.removeItem(at: folder.appendingPathComponent(name)) }
    }

    private func save() { UserDefaults.standard.set(try? JSONEncoder().encode(looks), forKey: Self.key) }
}
