// SPDX-License-Identifier: GPL-3.0-or-later
import CryptoKit
import Foundation

/// Sends files to one paired PC (PROTOCOL 43.1): each goes in parts into a resumable upload on that PC, which then
/// gets a `share` message naming it (`via` = the PC itself, so it moves the file instead of fetching it). A dropped
/// connection goes on from the bytes the PC has, up to 8 tries; the PC checks the SHA-256 at the end. Used by the app
/// and by the share extension.
struct FileSender {
    var client: AgentClient
    /// The PC the files go to (its device id).
    var pcId: String
    var pcName: String
    /// This iPhone's Orbit id (the agent fills in `from` itself; this is for its records).
    var phoneId: String

    /// Sends one file and announces it. `progress` gets the bytes the PC has so far.
    func send(_ url: URL, name: String, progress: @escaping (Int64) -> Void) async throws {
        let size = try Self.size(of: url)
        let f = try await upload(url, name: name, size: size, progress: progress)
        let body = MsgBody(kind: "file", name: f.name.isEmpty ? name : f.name, size: f.size, fileId: f.fileId, via: pcId,
                           sha256: Transfers.validSHA(f.sha256) ? f.sha256 : nil)
        try await client.post(InboxState.outgoing(type: "share", to: pcId, body: body, from: phoneId, now: Date()))
    }

    static func size(of url: URL) throws -> Int64 {
        let v = try url.resourceValues(forKeys: [.fileSizeKey, .isDirectoryKey])
        if v.isDirectory == true { throw FileSendError.folder }
        return Int64(v.fileSize ?? 0)
    }

    private func upload(_ url: URL, name: String, size: Int64, progress: @escaping (Int64) -> Void) async throws -> UploadedFile {
        guard size <= Transfers.maxFile else { throw APIError(message: "\(name) is over 8 GB, the most a PC takes.", kind: .http(413)) }
        let up: UploadSession
        do {
            up = try await client.createUpload(name: name, size: size, to: pcId)
        } catch {
            throw APIError(message: Transfers.explain(error, pc: pcName), kind: (error as? APIError)?.kind ?? .unreachable)
        }
        do {
            return try await sendParts(up, url, name: name, size: size, progress: progress)
        } catch {
            // Stopped or given up: throw away what the PC has of it (best effort, not tied to this cancelled task).
            let c = client, id = up.uploadId
            Task.detached { try? await c.cancelUpload(id) }
            throw error
        }
    }

    func sendParts(_ up: UploadSession, _ url: URL, name: String, size: Int64, progress: @escaping (Int64) -> Void) async throws -> UploadedFile {
        let fh: FileHandle
        do { fh = try FileHandle(forReadingFrom: url) } catch { throw FileSendError.unreadable(name) }
        defer { try? fh.close() }

        var hasher = SHA256()
        var hashed: Int64 = 0
        /// Feeds the file's bytes up to `offset` to the hash (from the start again when the PC has fewer).
        func hashUp(to offset: Int64) throws {
            if offset < hashed {
                hasher = SHA256()
                hashed = 0
            }
            while hashed < offset {
                try Task.checkCancellation()
                try fh.seek(toOffset: UInt64(hashed))
                let n = Int(min(Int64(1 << 20), offset - hashed))
                guard let d = try fh.read(upToCount: n), d.count == n else { throw FileSendError.changed(name) }
                hasher.update(data: d)
                hashed += Int64(n)
            }
        }

        var off = up.offset
        var part = Transfers.firstPart
        var fails = 0
        var conflicts = 0
        progress(off)
        while off < size {
            try Task.checkCancellation()
            try hashUp(to: off)
            let n = Int(min(Int64(part), size - off))
            try fh.seek(toOffset: UInt64(off))
            guard let data = try fh.read(upToCount: n), data.count == n else { throw FileSendError.changed(name) }
            let started = Date()
            do {
                let r = try await client.putUpload(up.uploadId, offset: off, data: data)
                if r.offset == off + Int64(n) {
                    hasher.update(data: data)
                    hashed = r.offset
                }
                off = r.fileId != nil ? size : r.offset
                fails = 0
                part = Transfers.nextPart(after: n, seconds: Date().timeIntervalSince(started))
                progress(off)
                continue
            } catch let e as APIError {
                switch e.kind {
                case .http(404):
                    throw APIError(message: "The upload to \(pcName) stopped. Send it again.", kind: e.kind)
                case .http(413), .http(422), .http(429), .http(507), .tailscaleOff:
                    throw APIError(message: Transfers.explain(e, pc: pcName), kind: e.kind)
                case .http(409):
                    conflicts += 1 // another part is still being written, or our offset was off: ask where to go on
                    if conflicts > 20 { throw e }
                default:
                    fails += 1
                    if fails > Transfers.maxTries { throw e }
                    part = max(Transfers.minPart, part / 2)
                }
            }
            try await Task.sleep(nanoseconds: UInt64(Transfers.backoff(max(fails, 1)) * 1e9))
            do {
                let st = try await client.uploadStatus(up.uploadId)
                off = st.fileId != nil ? size : st.offset
            } catch let e as APIError where e.status == 404 {
                throw APIError(message: "The upload to \(pcName) stopped. Send it again.", kind: e.kind)
            } catch {
                // Still unreachable: the next try (or the give-up above) decides.
            }
        }
        try hashUp(to: size)
        let sum = hasher.finalize().map { String(format: "%02x", $0) }.joined()
        var lastError: Error = APIError(message: "Couldn't reach \(pcName) to finish sending \(name).", kind: .unreachable)
        for n in 1...4 {
            try Task.checkCancellation()
            do {
                return try await client.finishUpload(up.uploadId, sha256: sum)
            } catch let e as APIError {
                if e.status != nil { throw APIError(message: Transfers.explain(e, pc: pcName), kind: e.kind) }
                lastError = e
            }
            try await Task.sleep(nanoseconds: UInt64(Transfers.backoff(n) * 1e9))
        }
        throw lastError
    }
}

enum FileSendError: LocalizedError {
    case folder
    case unreadable(String)
    case changed(String)

    var errorDescription: String? {
        switch self {
        case .folder: return "Folders can't be sent from iPhone yet. Send the files in it."
        case .unreadable(let n): return "Orbithread can't read \(n). If it's in iCloud, download it in Files first."
        case .changed(let n): return "\(n) changed while it was being sent. Send it again."
        }
    }
}
