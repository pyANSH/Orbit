// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

struct HomeMove: Encodable, Equatable {
    var pan: Double?
    var tilt: Double?
    var zoom: Double?
    var stop: Bool?

    static let left = HomeMove(pan: -0.5), right = HomeMove(pan: 0.5)
    static let up = HomeMove(tilt: 0.5), down = HomeMove(tilt: -0.5)
    static let closer = HomeMove(zoom: 0.5), farther = HomeMove(zoom: -0.5)
}

/// A release can arrive before the move reply. Send stop after the reply, even when the move timed out:
/// it may have reached the camera. The task outlives the view so closing it can't cancel the stop.
@MainActor
final class CameraMotion {
    private var release: AsyncStream<Void>.Continuation?
    private(set) var pending: Task<Void, Never>?
    private var sequence = 0
    private var left = false

    func press(_ move: HomeMove, send: @escaping (HomeMove) async throws -> Void, failed: @escaping (String) -> Void) {
        stop()
        let (held, end) = AsyncStream<Void>.makeStream()
        release = end
        sequence += 1
        left = false
        let turn = sequence
        let before = pending
        pending = Task { [weak self] in
            defer { if self?.sequence == turn { self?.pending = nil } }
            await before?.value
            // A press queued behind a slow stop may already have ended.
            guard self?.sequence == turn, self?.left == false, before == nil || self?.release != nil else { return }
            do {
                try await send(move)
                for await _ in held {}
            } catch {
                failed(error.localizedDescription)
            }
            do { try await send(HomeMove(stop: true)) }
            catch { failed("Couldn't stop the camera. \(error.localizedDescription)") }
        }
    }

    func stop() {
        release?.finish()
        release = nil
    }

    func leave() -> Task<Void, Never>? {
        guard !left else { return nil }
        left = true
        stop()
        return pending
    }
}

struct CameraRecovery {
    let retry: Bool
    let snapshot: Bool

    init(_ error: Error, camera: HomeCamera) {
        let api = error as? APIError
        let refused = api?.status == 401 || api?.status == 403
        snapshot = camera.snapshot == true && !refused
        retry = !refused && api?.status != 404 && api?.status != 409 && api?.kind != .badAnswer
    }
}

struct HomeClip: Decodable, Identifiable {
    let id: String
    let name: String?
    let start: String?
    let seconds: Double?
    let bytes: Int64?
    let live: Bool?

    // name is the camera's display name at recording time. Only id contains the file name.
    var path: String? {
        let parts = id.components(separatedBy: "/")
        guard parts.count == 2, parts.allSatisfy({ !$0.isEmpty && $0 != "." && $0 != ".." }) else { return nil }
        return "/api/home/clips/" + parts.map(AgentClient.segment).joined(separator: "/")
    }

    var title: String { (name?.isEmpty == false ? name : nil) ?? "Camera" }
    var recorded: String { IDs.parseDate(start)?.formatted(date: .abbreviated, time: .shortened) ?? "Unknown date" }
    var details: String {
        var parts = [recorded]
        if let seconds, seconds > 0, seconds < 1e9 {
            parts.append(Duration.seconds(seconds).formatted(.units(allowed: [.hours, .minutes, .seconds], width: .abbreviated)))
        }
        if let bytes, bytes > 0 { parts.append(ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file)) }
        if live == true { parts.append("Recording") }
        return parts.joined(separator: " · ")
    }

    static func explain(_ error: Error, pc: String) -> String {
        if (error as? APIError)?.status == 404 { return "This clip is no longer on \(pc). Refresh the list." }
        return SmartHome.explain(error, pc: pc)
    }
}

extension AgentClient {
    func cameraRequest(_ id: String) throws -> URLRequest {
        try streamRequest("/api/home/cameras/\(Self.segment(id))/live", from: "iPhone", accept: "application/x-orbit-video")
    }

    func cameraMove(_ id: String, _ move: HomeMove) async throws {
        let _: ActionResponse = try await send("POST", "/api/home/cameras/\(Self.segment(id))/ptz", body: move, retry: false)
    }

    func homeClips() async throws -> [HomeClip] {
        struct List: Decodable { let clips: Lenient<HomeClip>? }
        let page: List = try await forPrompt.send("GET", "/api/home/clips")
        return page.clips?.items.filter { $0.path != nil } ?? []
    }

    func clipRange(_ clip: HomeClip, from: Int64, length: Int) async throws -> Data {
        guard let path = clip.path, let size = clip.bytes, from >= 0, length > 0, size > from, length <= size - from else {
            throw APIError(message: "This clip has no video here.", kind: .badAnswer)
        }
        let data = try await raw("GET", path, headers: ["Range": Transfers.range(from: from, length: length)], retry: true)
        guard data.count == length else { throw APIError(message: "The PC sent an incomplete clip.", kind: .badAnswer) }
        return data
    }

    func deleteClip(_ clip: HomeClip) async throws {
        guard let path = clip.path, clip.live != true else {
            throw APIError(message: "This clip can't be deleted now.", kind: .badAnswer)
        }
        let _: ActionResponse = try await forPrompt.send("DELETE", path, retry: false)
    }
}
