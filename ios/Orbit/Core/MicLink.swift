// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

// The iPhone as a PC's microphone (docs/PROTOCOL.md 29): `POST /api/phone/link {"kind":"mic"}` asks the PC (it may
// ask its user), then the phone streams 16 kHz mono PCM16LE to `POST /api/phone/link/mic?stream=…`, which the PC
// plays into its virtual cable (VB-CABLE "CABLE Input"); apps there pick "CABLE Output" as their microphone.

struct PhoneLinkRequest: Codable {
    var kind: String
    /// The PC's ticket from `media_link` (PROTOCOL 29.4): the person at the PC asked for this link.
    var ticket: String? = nil
    var low: Bool? = nil
    var mute: Bool? = nil
}

/// `POST /api/phone/link` reply: a single-use stream id (30 s) and the PCM format.
struct PhoneLinkStream: Codable {
    var stream: String
    var rate: Int?
    var channels: Int?
    var mic: String?
}

enum MicLink {
    static let kind = "mic"
    static let rate = 16000
    static let contentType = "audio/L16; rate=16000; channels=1"
    /// What is kept when the network can't take the audio right away; older audio is dropped first.
    static let maxBacklogBytes = rate // 0.5 s of 16-bit samples

    /// The PC's answer when it has no virtual cable (409).
    static func noCableHint(_ pc: String) -> String {
        "Install VB-CABLE on \(pc) (free, vb-audio.com/Cable), then pick “CABLE Output” as the microphone in your call app."
    }

    static func streamPath(_ stream: String) -> String { "/api/phone/link/mic?stream=\(ScreenPaths.q(stream))" }

    /// Float samples (-1…1) as PCM16 little-endian, clipped.
    static func pcm16(_ samples: UnsafeBufferPointer<Float>) -> Data {
        var d = Data(count: samples.count * 2)
        d.withUnsafeMutableBytes { raw in
            guard let p = raw.baseAddress?.assumingMemoryBound(to: UInt8.self) else { return }
            for (i, f) in samples.enumerated() {
                let c = f.isFinite ? min(max(f, -1), 1) : 0
                let v = UInt16(bitPattern: Int16((c * 32767).rounded()))
                p[2 * i] = UInt8(v & 0xFF)
                p[2 * i + 1] = UInt8(v >> 8)
            }
        }
        return d
    }

    static func pcm16(_ samples: [Float]) -> Data { samples.withUnsafeBufferPointer { pcm16($0) } }

    /// What the iPhone says when the PC refused or couldn't start the mic.
    static func explain(_ e: Error, pc: String) -> String {
        if let a = e as? APIError {
            switch a.status {
            case 409: return a.message.lowercased().contains("cable") || a.message.lowercased().contains("vb-") ? noCableHint(pc) : a.message
            case 403: return "\(pc) didn't allow the microphone."
            case 404: return "Update Orbithread on \(pc) to use this iPhone as its microphone."
            default: return a.message
            }
        }
        return e.localizedDescription
    }
}

/// Audio waiting for the network: whole 16-bit samples only, at most `max` bytes (the oldest go first).
struct AudioBacklog {
    private(set) var data = Data()
    let max: Int

    init(max: Int = MicLink.maxBacklogBytes) { self.max = max - max % 2 }

    mutating func append(_ d: Data) {
        data.append(d)
        if data.count > max {
            let drop = (data.count - max + 1) & ~1
            data = Data(data.dropFirst(drop))
        }
    }

    /// Takes up to n bytes (an even number) from the front.
    mutating func take(_ n: Int) -> Data {
        let k = Swift.min(n & ~1, data.count & ~1)
        let out = Data(data.prefix(k))
        data = Data(data.dropFirst(k))
        return out
    }

    /// Puts back what couldn't be written (in front), keeping samples whole.
    mutating func putBack(_ d: Data) {
        data = d + data
        if data.count % 2 == 1 { data.removeLast() }
    }

    var isEmpty: Bool { data.isEmpty }
}

extension AgentClient {
    /// Asks the PC for a mic stream; it may ask its user first (30 s). 409 = no virtual cable there.
    func startMic() async throws -> PhoneLinkStream {
        try await forPrompt.send("POST", "/api/phone/link", body: PhoneLinkRequest(kind: MicLink.kind))
    }

    /// This iPhone's own Stop: the PC ends the link at once.
    func stopMic() async throws {
        let _: ActionResponse = try await send("DELETE", "/api/phone/link/\(MicLink.kind)", retry: false)
    }

    /// The streamed upload's request (its body comes from a stream, sent chunked).
    func micUploadRequest(stream: String) throws -> URLRequest {
        try checkRoute() // the home network needs no Tailscale; the streamer checks the pinned key (HOMEFIRST)
        var req = try request("POST", MicLink.streamPath(stream), body: nil)
        req.setValue(MicLink.contentType, forHTTPHeaderField: "Content-Type")
        return req
    }
}
