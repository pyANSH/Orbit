// SPDX-License-Identifier: GPL-3.0-or-later
import CryptoKit
import ImageIO
import Photos
import SwiftUI
import UniformTypeIdentifiers

struct PCShotSettings: View {
    @ObservedObject private var sync = PhoneSyncCenter.shared
    @AppStorage(SharedPicture.receiveKey, store: OrbitOff.store) private var receive = false
    @EnvironmentObject private var store: Store

    var body: some View {
        Section {
            Toggle("Receive PC screenshots", isOn: $receive)
                .disabled(!Features.isOn("files"))
                .onChange(of: receive) { _, on in
                    if on {
                        Task { _ = await PHPhotoLibrary.requestAuthorization(for: .addOnly) }
                    } else {
                        sync.pendingShots.removeAll()
                        sync.shotFailure = nil
                    }
                }
            if let why = sync.shotFailure, receive {
                Text(why).foregroundStyle(.secondary)
                Button("Try again") { sync.resumeShots(store) }
            }
        } footer: {
            Text("Turn on Files and Clipboard sync here and screenshot sharing on your PC. Orbithread saves new PC screenshots to Photos. If it can't, you'll find them in the Inbox.")
        }
    }
}

private enum PictureBytes {
    static let invalid = APIError(message: "The picture is damaged or too large.", kind: .badAnswer)

    static func digest(_ data: Data) -> String {
        RelaySigning.hex(Array(SHA256.hash(data: data)))
    }

    // ImageIO samples before decoding. A very large source must never become a full-size bitmap.
    static func prepare(_ data: Data) async throws -> (Data, Int, Int, String) {
        guard data.count <= ClipImage.maxSource, let source = CGImageSourceCreateWithData(data as CFData, nil),
              let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let w = props[kCGImagePropertyPixelWidth] as? Int, let h = props[kCGImagePropertyPixelHeight] as? Int,
              w > 0, h > 0 else { throw invalid }
        var side = ClipImage.sampleSide(width: w, height: h)
        for _ in 0...3 {
            try Task.checkCancellation()
            let options: [CFString: Any] = [kCGImageSourceCreateThumbnailFromImageAlways: true,
                                            kCGImageSourceCreateThumbnailWithTransform: true,
                                            kCGImageSourceThumbnailMaxPixelSize: side]
            guard let image = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary),
                  ClipImage.fits(image.width, image.height),
                  let ctx = CGContext(data: nil, width: image.width, height: image.height, bitsPerComponent: 8,
                                      bytesPerRow: 0, space: CGColorSpaceCreateDeviceRGB(),
                                      bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { throw invalid }
            ctx.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: image.height))
            guard let rgb = ctx.makeImage(), let png = UIImage(cgImage: rgb).pngData() else { throw invalid }
            if png.count <= ClipImage.maxBytes { return (png, image.width, image.height, digest(png)) }
            side /= 2
        }
        throw invalid
    }

    static func check(_ data: Data, for picture: SharedPicture) throws {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil), CGImageSourceGetCount(source) == 1,
              let type = CGImageSourceGetType(source), let mime = UTType(type as String)?.preferredMIMEType,
              let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let w = props[kCGImagePropertyPixelWidth] as? Int, let h = props[kCGImagePropertyPixelHeight] as? Int,
              let depth = props[kCGImagePropertyDepth] as? Int,
              picture.matches(bytes: data.count, digest: digest(data), width: w, height: h, mime: mime, depth: depth),
              CGImageSourceCreateImageAtIndex(source, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary) != nil,
              CGImageSourceGetStatusAtIndex(source, 0) == .statusComplete else { throw invalid }
    }
}

extension AgentClient {
    /// A staged file can be much larger than the reference claims. Stop at the announced size even without Content-Length.
    func picture(_ p: SharedPicture) async throws -> Data {
        try checkRoute()
        let req = try request("GET", "/api/files/\(Self.segment(p.file.fileId))", body: nil)
        let session = pin.map { PinnedSessions.shared.session(for: $0) } ?? URLSessionTransport.session
        let (bytes, response) = try await session.bytes(for: req)
        defer { bytes.task.cancel() }
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard status == 200 else {
            throw APIError(message: status == 404 ? "The picture is no longer on the PC." : Self.explain(status, nil, pc: p.file.from),
                           kind: .http(status))
        }
        guard response.expectedContentLength < 0 || response.expectedContentLength == p.file.size else { throw PictureBytes.invalid }
        var data = Data(capacity: Int(p.file.size))
        for try await byte in bytes {
            guard data.count < p.file.size else { throw PictureBytes.invalid }
            data.append(byte)
        }
        try PictureBytes.check(data, for: p)
        return data
    }
}

extension PhoneSyncCenter {
    func sendPicture(_ pb: UIPasteboard, store: Store) {
        let change = pb.changeCount
        guard let type = pb.types.first(where: { UTType($0)?.conforms(to: .image) == true }),
              let data = pb.data(forPasteboardType: type), pb.changeCount == change else { return }
        outgoingClip?.cancel()
        outgoingClip = Task {
            do {
                let (png, w, h, digest) = try await PictureBytes.prepare(data)
                guard !Task.isCancelled, SharedPicture.clipsOn, UIApplication.shared.applicationState == .active,
                      pb.changeCount == change, store.clip.lastHash != digest else { return }
                guard let pc = store.agents.first(where: { a in store.devices.contains { $0.id == a.id && $0.isOnline } })
                    ?? store.agents.first(where: { !store.health.needsPair.contains($0.id) }) else { return }
                let client = store.client(pc)
                let ref = try await client.stageClip(png, digest: digest, width: w, height: h, via: pc.id)
                guard !Task.isCancelled, SharedPicture.clipsOn, UIApplication.shared.applicationState == .active,
                      store.agent(pc.id) != nil, pb.changeCount == change,
                      store.clip.shouldSendPicture(digest, changeCount: change) else { return }
                try await client.post(ref.message(from: store.phoneId, now: Date()))
            } catch {
                if !Task.isCancelled && SharedPicture.clipsOn {
                    store.toast = "Couldn't send the picture. \(error.localizedDescription)"
                }
            }
        }
    }

    func receive(_ batch: (clip: SharedPicture?, shots: [SharedPicture]), store: Store) {
        if !batch.shots.isEmpty {
            pendingShots.append(contentsOf: batch.shots)
            resumeShots(store)
        }
        guard let p = batch.clip, let pc = store.agent(p.file.via), p.enabled else { return }
        incomingClip?.cancel()
        let pb = UIPasteboard.general
        let change = pb.changeCount
        incomingClip = Task {
            do {
                let data = try await store.client(pc).picture(p)
                guard !Task.isCancelled, p.enabled, store.agent(pc.id) != nil, pb.changeCount == change,
                      UIApplication.shared.applicationState == .active, let digest = p.file.sha256 else { return }
                pb.setItems([[UTType.png.identifier: data]], options: [.localOnly: true, .expirationDate: Date().addingTimeInterval(900)])
                store.clip.received(hash: digest, changeCount: pb.changeCount)
                UserDefaults.standard.set(pb.changeCount, forKey: "clipChange")
                store.sendAck(p.msg, at: p.arrived)
                if p.msg.body?.auto != true { store.toast = "Picture copied from \(pc.name)" }
            } catch {
                if !Task.isCancelled && p.enabled { store.show(error, from: pc) }
            }
        }
    }

    func resumeShots(_ store: Store) {
        guard !savingShots, !pendingShots.isEmpty else { return }
        savingShots = true
        Task {
            defer { savingShots = false }
            shotFailure = nil
            while let p = pendingShots.first {
                guard p.enabled, let pc = store.agent(p.file.via), Date().timeIntervalSince(p.arrived) < 900 else {
                    pendingShots.removeFirst()
                    continue
                }
                guard UIApplication.shared.applicationState == .active else { return }
                do {
                    let data = try await store.client(pc).picture(p)
                    guard p.enabled, store.agent(pc.id) != nil, pendingShots.first == p,
                          UIApplication.shared.applicationState == .active else { return }
                    if await saveToPhotos(data) {
                        store.toast = "Screenshot saved to Photos"
                    } else if p.enabled, store.agent(pc.id) != nil {
                        let dir = TransferCenter.saveFolder
                        let name = Transfers.freeName(p.file.name) { FileManager.default.fileExists(atPath: dir.appendingPathComponent($0).path) }
                        try data.write(to: dir.appendingPathComponent(name), options: .withoutOverwriting)
                        store.saved(p.file, path: name)
                        store.toast = "Screenshot saved to the Inbox"
                    }
                    if pendingShots.first == p { pendingShots.removeFirst() }
                } catch {
                    guard p.enabled else { return }
                    store.show(error, from: pc)
                    if (error as? APIError)?.kind == .badAnswer || (error as? APIError)?.status == 404 {
                        if pendingShots.first == p { pendingShots.removeFirst() }
                        continue
                    }
                    shotFailure = error.localizedDescription
                    return
                }
            }
        }
    }

    private func saveToPhotos(_ data: Data) async -> Bool {
        guard PHPhotoLibrary.authorizationStatus(for: .addOnly) == .authorized else { return false }
        do {
            let library = PHPhotoLibrary.shared()
            try await library.performChanges {
                let request = PHAssetCreationRequest.forAsset()
                request.addResource(with: .photo, data: data, options: nil)
                if let id = request.placeholderForCreatedAsset?.localIdentifier {
                    Task { @MainActor in self.imported(id) }
                }
            }
            return true
        } catch {
            return false
        }
    }
}
