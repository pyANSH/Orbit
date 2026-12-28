// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

extension Media {
    struct Track: Hashable {
        let app, title, artist, album: String?
        let duration: Int?
    }

    var track: Track { Track(app: app, title: title, artist: artist, album: album, duration: durationMs) }
}

/// One track. The PC can still return the old position after accepting a seek.
struct Playback {
    private var position: Int
    private var sampled: Date
    private var playing: Bool
    private var seek: (position: Int, time: Date)?
    private(set) var sending = false

    init(_ media: Media, now: Date) {
        position = media.positionMs ?? 0 // zero is omitted on the wire
        sampled = IDs.parseDate(media.at) ?? now
        playing = media.isPlaying
    }

    func milliseconds(now: Date, duration: Int) -> Int {
        let elapsed = playing ? max(0, now.timeIntervalSince(seek?.time ?? sampled)) : 0
        let ms = Double(seek?.position ?? position) + elapsed * 1000
        return Int(min(Double(duration), max(0, ms)))
    }

    mutating func begin(_ target: Int, now: Date) {
        seek = (target, now)
        sending = true
    }

    mutating func finish(success: Bool) {
        sending = false
        if !success { seek = nil }
    }

    mutating func heard(_ media: Media, now: Date) {
        let stamp = IDs.parseDate(media.at)
        if let stamp, stamp < sampled { return }
        if let seek, !sending {
            // Old versions without a timestamp can confirm only by changing their reading.
            let fresh = stamp.map { $0 > seek.time } ?? ((media.positionMs ?? 0) != position)
            if fresh { self.seek = nil }
        }
        position = media.positionMs ?? 0
        sampled = stamp ?? now
        playing = media.isPlaying
    }
}

struct SoundOutput: Decodable, Identifiable {
    let id: String
    let name: String
    let selected: Bool?
    enum CodingKeys: String, CodingKey { case id, name, selected = "default" }
}

extension AgentClient {
    func outputs() async throws -> [SoundOutput] {
        struct Reply: Decodable { let outputs: Lenient<SoundOutput>? }
        let reply: Reply = try await forPrompt.send("GET", "/api/audio/outputs", retry: false)
        return reply.outputs?.items.filter { !$0.id.isEmpty && !$0.name.isEmpty } ?? []
    }

    func setOutput(_ id: String) async throws {
        let _: ActionResponse = try await forPrompt.send("PUT", "/api/audio/output", body: ["id": id])
    }

    func seek(_ milliseconds: Int) async throws {
        struct Seek: Encodable { let action = "seek"; let positionMs: Int }
        let _: ActionResponse = try await forPrompt.send("POST", "/api/media", body: Seek(positionMs: milliseconds))
    }
}
