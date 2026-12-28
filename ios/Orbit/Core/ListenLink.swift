// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

struct ListenFormat: Equatable {
    let rate: Int
    let channels: Int
    var frame: Int { 2 * channels }
    var second: Int { rate * frame }

    init(_ stream: PhoneLinkStream, low: Bool, header: String? = nil) {
        var hz = stream.rate, count = stream.channels
        for field in (header ?? "").lowercased().split(separator: ";") {
            let pair = field.split(separator: "=").map { $0.trimmingCharacters(in: .whitespaces) }
            guard pair.count == 2 else { continue }
            if pair[0] == "rate" { hz = Int(pair[1]) }
            if pair[0] == "channels" { count = Int(pair[1]) }
        }
        if let hz, let count, (8000...96000).contains(hz), (1...2).contains(count) {
            rate = hz
            channels = count
        } else {
            rate = low ? 24000 : 48000
            channels = low ? 1 : 2
        }
    }
}

/// The network can split a frame at any byte. Only consume or discard whole interleaved PCM frames.
/// Prime with 100 ms after an underrun and skip stale sound above 250 ms, as on Android.
final class ListenBuffer: @unchecked Sendable {
    let format: ListenFormat
    private let lock = NSLock()
    private var bytes = Data()
    private var priming = true
    private var silence = 0
    private var watching: Bool

    init(_ format: ListenFormat, muted: Bool) {
        self.format = format
        watching = muted
    }

    /// True once if the driver seems to have muted its own capture.
    func append(_ data: Data) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        // Data.removeFirst advances the slice. Compact on the producer so a long stream
        // never keeps extending the allocation on the render thread.
        if bytes.startIndex >= format.second / 4 { bytes = Data(bytes) }
        bytes.append(data)
        if bytes.count > format.second / 4 {
            let frames = (bytes.count - format.second / 10) / format.frame
            bytes.removeFirst(frames * format.frame)
        }
        guard watching else { return false }
        if data.contains(where: { $0 != 0 }) { watching = false; return false }
        silence += data.count
        if silence >= format.second * 3 { watching = false; return true }
        return false
    }

    /// The audio thread never waits on the network. The caller fills the rest with silence.
    func read(frames: Int, render: (UnsafeRawBufferPointer, Int) -> Void) -> Int {
        guard lock.try() else { return 0 }
        defer { lock.unlock() }
        if priming && bytes.count < format.second / 10 { return 0 }
        let n = min(frames, bytes.count / format.frame)
        priming = n < frames
        bytes.withUnsafeBytes { render($0, n) }
        bytes.removeFirst(n * format.frame)
        return n
    }
}

extension AgentClient {
    func startListening(low: Bool, mute: Bool) async throws -> PhoneLinkStream {
        try await forPrompt.send("POST", "/api/phone/link", body: PhoneLinkRequest(kind: "listen", low: low, mute: mute))
    }

    func listenRequest(_ stream: String) throws -> URLRequest {
        try checkRoute()
        var req = try request("GET", "/api/phone/link/listen?stream=\(ScreenPaths.q(stream))", body: nil)
        req.setValue("audio/L16", forHTTPHeaderField: "Accept")
        return req
    }

    func muteListening(_ on: Bool) async throws -> Bool {
        struct Reply: Decodable { let muted: Bool }
        let result: Reply = try await send("POST", "/api/phone/link/listen/mute", body: ["on": on])
        return result.muted
    }

    func stopListening() async throws {
        let _: ActionResponse = try await send("DELETE", "/api/phone/link/listen")
    }
}
