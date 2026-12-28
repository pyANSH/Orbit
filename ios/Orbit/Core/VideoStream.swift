// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// The screen streams a PC sends (docs/PROTOCOL.md 15, 20.6): the `application/x-orbit-video` records (H.264 from the
// PC's encoder, Windows) and the MJPEG parts (`multipart/x-mixed-replace`, every PC; Macs and admin sessions send
// only this). Parsers are fed chunks of any size, as they come off the network.

/// What a config record says is shared.
struct VideoTarget: Codable, Hashable {
    var monitor: Int?
    var window: String?
    var title: String?
}

/// Type 1: the picture's size and encoder; a key frame follows.
struct VideoConfig: Codable, Hashable {
    var codec: String?
    var w: Int
    var h: Int
    var fps: Double?
    var kbps: Double?
    var encoder: String?
    var hw: Bool?
    var target: VideoTarget?
}

/// Type 3: the PC's pointer, x / y 0..1 of the picture; on false = hidden or outside it.
struct VideoCursor: Codable, Hashable {
    var x: Double?
    var y: Double?
    var on: Bool?
    var shape: String?
    /// shape "image": the app's own pointer as a PNG data URL (sent once per shape) and its hot spot in pixels.
    var png: String?
    var hx: Double?
    var hy: Double?

    /// Where to draw it (clamped), or nil when it isn't shown.
    var point: (Double, Double)? {
        guard on ?? true, let x, let y, x.isFinite, y.isFinite else { return nil }
        return (min(max(x, 0), 1), min(max(y, 0), 1))
    }
}

extension VideoInfo {
    /// "58 fps, 7.4 Mbit/s, 38 ms"; nil in a record without the numbers. They come from the PC: any number is possible.
    var summary: String? {
        guard let fps else { return nil }
        func n(_ v: Double, _ digits: Int = 0) -> String { String(format: "%.\(digits)f", min(max(v.isFinite ? v : 0, 0), 99_999)) }
        return "\(n(fps)) fps, \(n((kbps ?? 0) / 1000, 1)) Mbit/s" + (lat.map { ", \(n($0)) ms" } ?? "")
    }
}

/// Type 4 (every second): the stream's numbers, or a title / closed / blocked / held / locked note.
struct VideoInfo: Codable, Hashable {
    var fps: Double?
    var kbps: Double?
    var lat: Double?
    var title: String?
    var closed: Bool?
    /// Input was refused there lately: the PC is locked, or an admin window is in front of a non-admin Orbit.
    var blocked: Bool?
    /// Input was refused lately because a program holds the pointer (a full-screen game).
    var held: Bool?
    /// The stream waits for the desktop: the PC is locked or shows an admin prompt.
    var locked: Bool?
}

enum VideoRecord: Equatable {
    case keepAlive
    case config(VideoConfig)
    case cursor(VideoCursor)
    case info(VideoInfo)
    /// One H.264 access unit, Annex B (SPS + PPS in front of key frames).
    case frame(key: Bool, captureMs: UInt32, data: [UInt8])
}

enum StreamError: Error, Equatable {
    case badStream
}

/// Parses the video stream (`"OV"` · u8 type · u8 flags · u32 length · payload, big-endian). Unknown types, short
/// frames, unreadable JSON and configs without a size are skipped; a bad magic or a record over maxRecord throws.
final class VideoParser {
    static let maxRecord = 64 << 20
    private var buf: [UInt8] = []
    private var at = 0
    private let maxRecord: Int

    init(maxRecord: Int = VideoParser.maxRecord) { self.maxRecord = maxRecord }

    func feed(_ data: Data) throws -> [VideoRecord] {
        buf.append(contentsOf: data)
        var out: [VideoRecord] = []
        while buf.count - at >= 8 {
            guard buf[at] == UInt8(ascii: "O"), buf[at + 1] == UInt8(ascii: "V") else { throw StreamError.badStream }
            let type = buf[at + 2], flags = buf[at + 3]
            let length = Int(Self.u32(buf, at + 4))
            guard length <= maxRecord else { throw StreamError.badStream }
            guard buf.count - at - 8 >= length else { break }
            let payload = Array(buf[(at + 8)..<(at + 8 + length)])
            at += 8 + length
            if let r = Self.record(type: type, flags: flags, payload: payload) { out.append(r) }
        }
        // Keep the buffer small: drop what was read once it is most of it.
        if at > 0 && at * 2 >= buf.count {
            buf.removeFirst(at)
            at = 0
        }
        return out
    }

    static func record(type: UInt8, flags: UInt8, payload: [UInt8]) -> VideoRecord? {
        let json = JSONDecoder()
        switch type {
        case 0: return .keepAlive
        case 1:
            guard let c = try? json.decode(VideoConfig.self, from: Data(payload)), c.w > 0, c.h > 0 else { return nil }
            return .config(c)
        case 2:
            guard payload.count >= 4 else { return nil }
            return .frame(key: flags & 1 != 0, captureMs: u32(payload, 0), data: Array(payload[4...]))
        case 3: return (try? json.decode(VideoCursor.self, from: Data(payload))).map { .cursor($0) }
        case 4: return (try? json.decode(VideoInfo.self, from: Data(payload))).map { .info($0) }
        default: return nil
        }
    }

    static func u32(_ b: [UInt8], _ i: Int) -> UInt32 {
        UInt32(b[i]) << 24 | UInt32(b[i + 1]) << 16 | UInt32(b[i + 2]) << 8 | UInt32(b[i + 3])
    }

    /// One record's bytes (tests).
    static func encode(type: UInt8, payload: [UInt8], flags: UInt8 = 0) -> [UInt8] {
        let n = UInt32(payload.count)
        return [UInt8(ascii: "O"), UInt8(ascii: "V"), type, flags,
                UInt8(n >> 24), UInt8((n >> 16) & 0xFF), UInt8((n >> 8) & 0xFF), UInt8(n & 0xFF)] + payload
    }
}

enum CameraCodec {
    case avc, hevc

    init?(_ codec: String?) {
        switch codec?.lowercased().components(separatedBy: ".").first {
        case "avc1", "avc3", "h264": self = .avc
        case "hvc1", "hev1", "h265", "hevc": self = .hevc
        default: return nil
        }
    }
}

/// H.264 and HEVC Annex B helpers for VideoToolbox, which takes parameter sets without start codes and frames as
/// length-prefixed NAL units (AVCC).
enum H264 {
    /// The payload range of every NAL unit (after its 3- or 4-byte start code).
    static func nals(_ b: [UInt8]) -> [Range<Int>] {
        var starts: [Int] = []   // payload starts
        var codeAt: [Int] = []   // where each start code begins
        var i = 0
        while i + 2 < b.count {
            if b[i] == 0 && b[i + 1] == 0 && b[i + 2] == 1 {
                codeAt.append(i > 0 && b[i - 1] == 0 ? i - 1 : i)
                starts.append(i + 3)
                i += 3
            } else {
                i += 1
            }
        }
        return starts.indices.map { k in starts[k]..<(k + 1 < starts.count ? codeAt[k + 1] : b.count) }
    }

    static func type(_ b: [UInt8], _ r: Range<Int>) -> UInt8 { r.isEmpty ? 0 : b[r.lowerBound] & 0x1F }

    /// SPS and PPS of a key frame, without start codes; nil when absent.
    static func parameterSets(_ b: [UInt8]) -> (sps: [UInt8], pps: [UInt8])? {
        var sps: [UInt8]?, pps: [UInt8]?
        for r in nals(b) where !r.isEmpty {
            switch type(b, r) {
            case 7: if sps == nil { sps = Array(b[r]) }
            case 8: if pps == nil { pps = Array(b[r]) }
            default: break
            }
        }
        guard let sps, let pps else { return nil }
        return (sps, pps)
    }

    static func hevcType(_ b: [UInt8], _ r: Range<Int>) -> UInt8 {
        (b[r.lowerBound] >> 1) & 0x3f
    }

    static func hevcSets(_ b: [UInt8]) -> (vps: [UInt8], sps: [UInt8], pps: [UInt8])? {
        var vps: [UInt8]?, sps: [UInt8]?, pps: [UInt8]?
        for r in nals(b) where r.count >= 2 {
            switch hevcType(b, r) {
            case 32: vps = Array(b[r])
            case 33: sps = Array(b[r])
            case 34: pps = Array(b[r])
            default: break
            }
        }
        guard let vps, let sps, let pps else { return nil }
        return (vps, sps, pps)
    }

    /// The access unit holds a slice of a picture (NAL types 1 to 5).
    static func hasPicture(_ b: [UInt8], codec: CameraCodec = .avc) -> Bool {
        nals(b).contains { r in
            if codec == .hevc { return r.count >= 2 && hevcType(b, r) <= 31 }
            return !r.isEmpty && (1...5).contains(type(b, r))
        }
    }

    /// The access unit as AVCC: each NAL unit with a 4-byte big-endian length, without parameter sets and access
    /// unit delimiters (the format description carries the parameter sets). Empty when nothing is left.
    static func avcc(_ b: [UInt8], codec: CameraCodec = .avc) -> [UInt8] {
        var out: [UInt8] = []
        out.reserveCapacity(b.count + 16)
        for r in nals(b) where !r.isEmpty {
            if codec == .hevc {
                if r.count < 2 || (32...35).contains(hevcType(b, r)) { continue }
            } else if (7...9).contains(type(b, r)) { continue }
            let n = UInt32(r.count)
            out += [UInt8(n >> 24), UInt8((n >> 16) & 0xFF), UInt8((n >> 8) & 0xFF), UInt8(n & 0xFF)]
            out += b[r]
        }
        return out
    }
}

/// Reads the parts of a `multipart/x-mixed-replace` body: `--boundary`, headers, a blank line, then Content-Length
/// bytes (Orbit always sends it). A part without a length, or over maxPart, throws.
final class MjpegParser {
    private var buf: [UInt8] = []
    private let maxPart: Int

    init(maxPart: Int = 16 << 20) { self.maxPart = maxPart }

    func feed(_ data: Data) throws -> [Data] {
        buf.append(contentsOf: data)
        var out: [Data] = []
        var at = 0
        while true {
            // Skip the CR/LF between parts.
            while at < buf.count && (buf[at] == 13 || buf[at] == 10) { at += 1 }
            guard let end = Self.find([13, 10, 13, 10], in: buf, from: at) else {
                if buf.count - at > 8192 { throw StreamError.badStream } // headers never get this long
                break
            }
            let head = String(decoding: buf[at..<end], as: UTF8.self)
            let lines = head.components(separatedBy: "\r\n")
            guard let first = lines.first, first.hasPrefix("--") else { throw StreamError.badStream }
            if first.hasSuffix("--") && first.count > 2 && !lines.dropFirst().contains(where: { !$0.isEmpty }) {
                at = buf.count // the closing boundary
                break
            }
            var length = -1
            for l in lines.dropFirst() {
                let p = l.split(separator: ":", maxSplits: 1)
                if p.count == 2, p[0].trimmingCharacters(in: .whitespaces).lowercased() == "content-length" {
                    length = Int(p[1].trimmingCharacters(in: .whitespaces)) ?? -1
                }
            }
            guard length >= 0, length <= maxPart else { throw StreamError.badStream }
            let bodyAt = end + 4
            guard buf.count - bodyAt >= length else { break }
            out.append(Data(buf[bodyAt..<(bodyAt + length)]))
            at = bodyAt + length
        }
        if at > 0 { buf.removeFirst(min(at, buf.count)) }
        return out
    }

    static func find(_ needle: [UInt8], in b: [UInt8], from: Int) -> Int? {
        guard b.count >= needle.count, from <= b.count - needle.count else { return nil }
        var i = from
        while i <= b.count - needle.count {
            if b[i] == needle[0] && Array(b[i..<(i + needle.count)]) == needle { return i }
            i += 1
        }
        return nil
    }
}
