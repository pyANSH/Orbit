// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

// The iPhone's camera in a PC's camera viewer (docs/PROTOCOL.md 29): only when the person at the PC asked for it
// (a `media_link` with a ticket) and this iPhone's person allowed it, only while Orbit is open (iOS runs the camera
// in the foreground only). H.264 in the 20.6 records, streamed in one POST. The PC can also provide a virtual webcam where supported.

/// What a PC asked of this iPhone's camera (`media_link` kind camera).
struct CameraAsk: Equatable {
    var pc: String
    var pcName: String
    var op: String
    var ticket: String?
    var facing: String?
    var torch: Bool?
    var at: Date
}

/// `config` record (type 1) of the camera stream.
struct CameraConfig: Codable, Equatable {
    var codec: String
    var w: Int
    var h: Int
    var fps: Int
    var kbps: Int
    var encoder: String
    var hw: Bool
    var facing: String
    var torch: Bool
    var rotation: Int
    var torchAvailable: Bool
}

enum CameraLink {
    static let kind = "camera"
    static let contentType = "application/x-orbit-video"
    static let width = 1280, height = 720, fps = 30, kbps = 2500
    /// A media_link waits this long in the inbox (PROTOCOL 29.4): an older one is ignored.
    static let maxAge: TimeInterval = 120
    /// What may wait for the network before frames are dropped to the next key frame.
    static let maxBacklog = 2 << 20

    static func streamPath(_ stream: String) -> String { "/api/phone/link/camera?stream=\(ScreenPaths.q(stream))" }

    /// A camera `media_link` from a paired PC; nil for anything else (another kind, a PC this iPhone isn't paired
    /// with, an old one, a start without a ticket).
    static func ask(_ m: Msg, pairedPCs: Set<String>, now: Date) -> CameraAsk? {
        guard m.type == "media_link", let b = m.body, b.kind == kind, let from = m.from, pairedPCs.contains(from) else { return nil }
        let at = IDs.parseDate(m.time) ?? now
        guard now.timeIntervalSince(at) < maxAge else { return nil }
        let op = b.op ?? "start"
        guard ["start", "stop", "switch", "torch"].contains(op) else { return nil }
        if op == "start" && (b.ticket ?? "").isEmpty { return nil }
        let facing = b.facing == "front" || b.facing == "back" ? b.facing : nil
        return CameraAsk(pc: from, pcName: m.fromName?.isEmpty == false ? m.fromName! : "Your PC", op: op, ticket: b.ticket,
                         facing: facing, torch: b.on, at: at)
    }

    /// One record: "OV" · type · flags · u32 length (big-endian) · payload.
    static func record(type: UInt8, flags: UInt8 = 0, _ payload: Data) -> Data {
        var d = Data([UInt8(ascii: "O"), UInt8(ascii: "V"), type, flags])
        let n = UInt32(payload.count)
        d.append(contentsOf: [UInt8(n >> 24 & 0xFF), UInt8(n >> 16 & 0xFF), UInt8(n >> 8 & 0xFF), UInt8(n & 0xFF)])
        d.append(payload)
        return d
    }

    static func config(_ c: CameraConfig) -> Data {
        record(type: 1, (try? JSONEncoder().encode(c)) ?? Data("{}".utf8))
    }

    static let keepAlive = record(type: 0, Data())

    /// A frame record: u32 capture ms, then the access unit (Annex B).
    static func frame(key: Bool, captureMs: UInt32, _ annexB: Data) -> Data {
        var p = Data([UInt8(captureMs >> 24 & 0xFF), UInt8(captureMs >> 16 & 0xFF), UInt8(captureMs >> 8 & 0xFF), UInt8(captureMs & 0xFF)])
        p.append(annexB)
        return record(type: 2, flags: key ? 1 : 0, p)
    }

    /// The encoder's AVCC access unit (NAL units each behind a big-endian length of `lengthSize` bytes) as Annex B,
    /// with `parameterSets` (SPS, PPS) in front of a key frame. nil when the lengths don't add up.
    static func annexB(_ avcc: Data, lengthSize: Int = 4, parameterSets: [Data] = []) -> Data? {
        let start = Data([0, 0, 0, 1])
        var out = Data()
        for ps in parameterSets { out.append(start); out.append(ps) }
        let b = [UInt8](avcc)
        var i = 0
        while i < b.count {
            guard i + lengthSize <= b.count else { return nil }
            var n = 0
            for k in 0..<lengthSize { n = n << 8 | Int(b[i + k]) }
            i += lengthSize
            guard n > 0, i + n <= b.count else { return nil }
            out.append(start)
            out.append(contentsOf: b[i..<(i + n)])
            i += n
        }
        return out
    }

    /// The codec string for an SPS (avc1.PPCCLL from its profile, constraints and level bytes).
    static func codec(sps: Data) -> String {
        let b = [UInt8](sps)
        guard b.count >= 4 else { return "avc1.42e01f" }
        return String(format: "avc1.%02x%02x%02x", b[1], b[2], b[3])
    }

    static func explain(_ e: Error, pc: String) -> String {
        if let a = e as? APIError {
            switch a.status {
            case 403: return "\(pc) didn’t allow the camera. Start it again from Orbithread on \(pc)."
            case 404: return "Update Orbithread on \(pc) to show this iPhone’s camera there."
            default: return a.message
            }
        }
        return e.localizedDescription
    }
}

/// Records waiting for the network. The PC reads each record by its declared length, so when they are dropped, one that
/// is already partly on its way keeps its rest: without it everything after would be read as that record's bytes.
struct RecordBacklog {
    private(set) var records: [Data] = []
    private(set) var bytes = 0
    /// The first record is the rest of one that is partly sent.
    private var begun = false
    let max: Int

    init(max: Int = CameraLink.maxBacklog) { self.max = max }

    var isEmpty: Bool { records.isEmpty }
    var first: Data? { records.first }

    /// Queues `d`; false when that would pass the limit: `d` and everything not begun are dropped.
    mutating func add(_ d: Data) -> Bool {
        if bytes + d.count > max {
            records.removeSubrange((begun ? 1 : 0)...)
            bytes = records.first?.count ?? 0
            return false
        }
        records.append(d)
        bytes += d.count
        return true
    }

    /// The network took `n` bytes of the first record.
    mutating func wrote(_ n: Int) {
        guard let f = records.first, n > 0 else { return }
        bytes -= min(n, f.count)
        if n < f.count {
            records[0] = Data(f.dropFirst(n))
            begun = true
        } else {
            records.removeFirst()
            begun = false
        }
    }
}

extension AgentClient {
    /// Asks for a camera stream with the PC's ticket.
    func startCamera(ticket: String) async throws -> PhoneLinkStream {
        try await send("POST", "/api/phone/link", body: PhoneLinkRequest(kind: CameraLink.kind, ticket: ticket), retry: false)
    }

    /// This iPhone's Stop or No: the PC shows it at once.
    func stopCamera(reason: String? = nil) async throws {
        let query = reason.map { "?reason=" + ScreenPaths.q($0) } ?? ""
        let _: ActionResponse = try await send("DELETE", "/api/phone/link/\(CameraLink.kind)" + query, retry: true)
    }

    func cameraUploadRequest(stream: String) throws -> URLRequest {
        try checkRoute()
        var req = try request("POST", CameraLink.streamPath(stream), body: nil)
        req.setValue(CameraLink.contentType, forHTTPHeaderField: "Content-Type")
        return req
    }
}
