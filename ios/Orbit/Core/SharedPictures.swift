// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// The PNG reference in a clipboard message, never the bytes (PROTOCOL 41).
struct ClipImage: Codable, Hashable {
    static let maxBytes = 8 << 20
    static let maxSource = 40 << 20
    static let maxPixels = 16 << 20

    var fileId: String
    var via: String
    var size: Int
    var sha256: String
    var width: Int
    var height: Int

    static func fits(_ width: Int, _ height: Int) -> Bool {
        width > 0 && height > 0 && width <= maxPixels / height
    }

    static func sampleSide(width: Int, height: Int) -> Int {
        var w = width, h = height
        while !fits(w, h) {
            w = max(1, w / 2)
            h = max(1, h / 2)
        }
        return max(w, h)
    }

    var valid: Bool {
        Transfers.validFileId(fileId) && PairLink.validID(via) && Transfers.validSHA(sha256)
            && (1...Self.maxBytes).contains(size) && Self.fits(width, height)
    }

    func message(from: String, now: Date) -> Msg {
        InboxState.outgoing(type: "clipboard", to: "*", body: MsgBody(auto: true, image: self), from: from, now: now)
    }
}

struct SharedPicture: Equatable, Codable {
    let msg: Msg
    let arrived: Date
    let file: IncomingShare

    static let receiveKey = "receivePCShots"
    static var clipsOn: Bool { Features.isOn("clipboard") && !OrbitOff.isOff }
    static var shotsOn: Bool { clipsOn && Features.isOn("files") && OrbitOff.store.bool(forKey: receiveKey) }

    var screenshot: Bool { msg.type == "pc_shot" }
    var enabled: Bool { screenshot ? Self.shotsOn : Self.clipsOn }

    init?(_ m: Msg, now: Date) {
        guard m.relayedBy?.isEmpty != false, let b = m.body, b.sensitive != true, let sender = m.from, PairLink.validID(sender) else { return nil }
        let from = m.fromName ?? "Your PC"
        switch m.type {
        case "clipboard":
            guard let ref = b.image, ref.valid, ref.via == sender, b.text?.isEmpty != false else { return nil }
            file = IncomingShare(id: m.id, from: from, fromId: sender, name: "Clipboard.png", size: Int64(ref.size),
                                 fileId: ref.fileId, via: sender, sha256: ref.sha256)
        case "pc_shot":
            guard b.via == sender, let id = b.fileId, Transfers.validFileId(id), Transfers.validSHA(b.sha256),
                  let size = b.size, size > 0, size <= ScreenshotWatch.maxBytes,
                  b.mime == "image/png" || b.mime == "image/jpeg" else { return nil }
            let name = ScreenshotWatch.name(IDs.parseDate(m.time) ?? now, ext: b.mime == "image/png" ? "png" : "jpg")
            file = IncomingShare(id: m.id, from: from, fromId: sender, name: name, size: size,
                                 fileId: id, via: sender, sha256: b.sha256)
        default:
            return nil
        }
        msg = m
        arrived = now
    }

    /// The PC stages the file for 15 minutes starting at send time. A fast PC clock can't extend the window.
    func expired(_ now: Date) -> Bool {
        now.timeIntervalSince(min(arrived, IDs.parseDate(msg.time) ?? arrived)) >= 15 * 60
    }

    // Only screenshot references go to disk. Do not keep arbitrary message fields or a second copy of the file data.
    private enum CodingKeys: CodingKey { case msg, arrived }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        var reference = msg
        reference.body = MsgBody(size: file.size, fileId: file.fileId, via: file.via, sha256: file.sha256, mime: msg.body?.mime)
        try c.encode(reference, forKey: .msg)
        try c.encode(arrived, forKey: .arrived)
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let m = try c.decode(Msg.self, forKey: .msg)
        guard m.type == "pc_shot", let shot = SharedPicture(m, now: try c.decode(Date.self, forKey: .arrived)) else {
            throw DecodingError.dataCorruptedError(forKey: .msg, in: c, debugDescription: "Invalid screenshot reference")
        }
        self = shot
    }

    func matches(bytes: Int, digest: String, width: Int, height: Int, mime: String, depth: Int) -> Bool {
        guard bytes == file.size, digest == file.sha256, ClipImage.fits(width, height) else { return false }
        if screenshot { return mime == msg.body?.mime }
        return mime == "image/png" && depth <= 8 && width == msg.body?.image?.width && height == msg.body?.image?.height
    }
}

extension AgentClient {
    /// The upload and the announcement have to reach the same PC. A lost upload reply must not stage a second copy.
    func stageClip(_ png: Data, digest: String, width: Int, height: Int, via: String) async throws -> ClipImage {
        let invalid = APIError(message: "Couldn't send the clipboard picture.", kind: .badAnswer)
        guard !png.isEmpty, png.count <= ClipImage.maxBytes, ClipImage.fits(width, height),
              Transfers.validSHA(digest), PairLink.validID(via) else { throw invalid }
        let data = try await raw("POST", "/api/files", body: png, headers: ["X-Orbit-Name": "Clipboard.png"])
        let uploaded: UploadedFile = try decode(data)
        let image = ClipImage(fileId: uploaded.fileId, via: via, size: png.count, sha256: digest, width: width, height: height)
        guard image.valid, uploaded.size == png.count, uploaded.sha256 == nil || uploaded.sha256 == digest else { throw invalid }
        return image
    }
}
