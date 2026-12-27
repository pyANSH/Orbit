// SPDX-License-Identifier: GPL-3.0-or-later
import Observation
import UIKit

struct LookImage {
    let image: UIImage
    /// It has transparent parts: a device cut out of its background.
    let cutOut: Bool
}

/// How each paired PC looks, and its wallpaper and picture (PROTOCOL 69). Kept from the last time it answered, so a PC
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

    /// What a PC says about itself: remembers it and gets the images that changed.
    func heard(_ look: DeviceLook, from pc: String, client: AgentClient) {
        if looks[pc] != look {
            looks[pc] = look
            save()
            clean() // the image before, or one that is no longer shared
        }
        for i in DeviceLook.Image.allCases { load(i, of: pc, client: client) }
    }

    func forget(_ pc: String) {
        looks[pc] = nil
        save()
        clean()
    }

    /// Reads what is kept, and deletes what no PC names any more.
    func sweep(paired: Set<String>) {
        let known = looks.filter { paired.contains($0.key) }
        if known != looks {
            looks = known
            save()
        }
        clean()
        for pc in looks.keys { for i in DeviceLook.Image.allCases { load(i, of: pc, client: nil) } }
    }

    // MARK: images

    private func file(_ image: DeviceLook.Image, _ pc: String) -> String? {
        looks[pc]?.id(of: image).map { DeviceLookFiles.name(device: pc, image: image, id: $0) }
    }

    /// From this iPhone, else from the PC when there is a client to ask it with.
    private func load(_ image: DeviceLook.Image, of pc: String, client: AgentClient?) {
        guard let name = file(image, pc), images[name] == nil, !asking.contains(name),
              client == nil || Date().timeIntervalSince(failed[name] ?? .distantPast) > 20 else { return }
        asking.insert(name)
        let url = folder.appendingPathComponent(name)
        Task {
            var found = await Self.read(url)
            if found == nil, let client, let data = try? await client.lookImage(image) {
                found = await Self.decode(data)
                if found != nil { try? keep(data, at: url) }
            }
            asking.remove(name)
            if let found {
                images[name] = found
                failed[name] = nil
            } else if client != nil {
                failed[name] = Date()
            }
            clean()
        }
    }

    private func keep(_ data: Data, at url: URL) throws {
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true, attributes: [.protectionKey: FileProtectionType.complete])
        try data.write(to: url, options: [.atomic, .completeFileProtection])
    }

    private nonisolated static func read(_ url: URL) async -> LookImage? {
        guard let data = try? Data(contentsOf: url) else { return nil }
        return await decode(data)
    }

    /// Decoded here, away from the main thread, and no bigger than it can be shown.
    private nonisolated static func decode(_ data: Data) async -> LookImage? {
        guard let full = UIImage(data: data), full.size.width > 0, full.size.height > 0 else { return nil }
        let scale = min(1, 1600 / max(full.size.width, full.size.height))
        let size = CGSize(width: max(1, full.size.width * scale), height: max(1, full.size.height * scale))
        guard let small = await full.byPreparingThumbnail(ofSize: size) else { return nil }
        return LookImage(image: small, cutOut: LookPhoto.hasAlpha(full.cgImage))
    }

    private func clean() {
        for name in DeviceLookFiles.stale(Array(images.keys), looks: looks) { images[name] = nil }
        let kept = (try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? []
        for name in DeviceLookFiles.stale(kept, looks: looks) { try? FileManager.default.removeItem(at: folder.appendingPathComponent(name)) }
    }

    private func save() { UserDefaults.standard.set(try? JSONEncoder().encode(looks), forKey: Self.key) }
}
