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
    private struct Position {
        var ms: Double
        var since: Date

        func value(at now: Date, playing: Bool) -> Double {
            ms + (playing ? max(0, now.timeIntervalSince(since)) * 1000 : 0)
        }
    }

    private var position: Position
    private var playing: Bool
    private var pcStamp: Date?
    private var received: Date
    private var seek: (target: Position, started: Date)?
    private(set) var sending = false

    init(_ media: Media, now: Date) {
        position = Position(ms: Double(media.positionMs ?? 0), since: now)
        received = now
        pcStamp = IDs.parseDate(media.at)
        playing = media.isPlaying
    }

    func milliseconds(now: Date, duration: Int) -> Int {
        let ms = (seek?.target ?? position).value(at: now, playing: playing)
        return Int(min(Double(duration), max(0, ms)))
    }

    mutating func begin(_ target: Int, now: Date) {
        seek = (Position(ms: Double(target), since: now), now)
        sending = true
    }

    mutating func finish(success: Bool) {
        sending = false
        if !success { seek = nil }
    }

    mutating func heard(_ media: Media, now: Date) {
        // A pause or resume applies even when the PC repeats an old position.
        if playing != media.isPlaying {
            position = Position(ms: position.value(at: now, playing: playing), since: now)
            if let target = seek?.target {
                seek?.target = Position(ms: target.value(at: now, playing: playing), since: now)
            }
            playing = media.isPlaying
        }

        let stamp = IDs.parseDate(media.at)
        let ms = Double(media.positionMs ?? 0)
        if let stamp, let pcStamp, stamp <= pcStamp { return }
        if let seek {
            // Compare intervals, never the clocks. A newer sample can still predate the seek
            // or describe the old position for one PC media cache interval.
            let age: TimeInterval
            if let stamp, let pcStamp {
                age = stamp.timeIntervalSince(pcStamp) - seek.started.timeIntervalSince(received)
            } else {
                guard ms != position.ms else { return }
                age = now.timeIntervalSince(seek.started)
            }
            let expected = seek.target.value(at: now, playing: playing)
            guard abs(ms - expected) <= 1000 || (!sending && age >= 2) else { return }
            self.seek = nil
        }
        position = Position(ms: ms, since: now)
        received = now
        pcStamp = stamp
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
