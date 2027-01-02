// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

// The agent endpoints for files (PROTOCOL 10, 43) and Orbit Notes (docs/NOTES.md 3). The PC checks the "files"
// permission it gives this iPhone for all of them.

extension AgentClient {
    // MARK: uploads (PROTOCOL 43.1)

    /// Opens a resumable upload of `size` bytes for device `to`. Not retried: a repeat would open a second one.
    func createUpload(name: String, size: Int64, to: String) async throws -> UploadSession {
        try await forPrompt.send("POST", "/api/uploads", body: UploadCreate(name: name, size: size, to: to), retry: false)
    }

    /// How many bytes the PC has of an upload (after a drop).
    func uploadStatus(_ id: String) async throws -> UploadSession {
        try await forPrompt.send("GET", "/api/uploads/\(Self.segment(id))")
    }

    /// Sends `data`, the file's bytes from `offset` on (one part).
    func putUpload(_ id: String, offset: Int64, data: Data) async throws -> UploadSession {
        let body = try await forPrompt.raw("PUT", "/api/uploads/\(Self.segment(id))?offset=\(offset)", body: data)
        return try decode(body)
    }

    /// Finishes an upload; the PC checks `sha256` (422: it arrived damaged). Asking again answers the same.
    func finishUpload(_ id: String, sha256: String?) async throws -> UploadedFile {
        try await forPrompt.send("POST", "/api/uploads/\(Self.segment(id))/done", body: UploadDone(sha256: sha256), retry: true)
    }

    /// Throws an unfinished upload away.
    func cancelUpload(_ id: String) async throws {
        let _: ActionResponse = try await forPrompt.send("DELETE", "/api/uploads/\(Self.segment(id))")
    }

    // MARK: downloads (PROTOCOL 43.2)

    /// `length` bytes of a shared file from `from` on (fewer at its end).
    func fileRange(_ fileId: String, from: Int64, length: Int) async throws -> Data {
        try await forPrompt.raw("GET", "/api/files/\(Self.segment(fileId))", headers: ["Range": Transfers.range(from: from, length: length)], retry: true)
    }

    /// The SHA-256 the PC knows for a shared file; nil from an agent older than 4.9.
    func fileSHA256(_ fileId: String) async throws -> String? {
        do {
            // The PC may have to read the whole file first: the long wait.
            let r: SHA256Reply = try await forPrompt.send("GET", "/api/files/\(Self.segment(fileId))/sha256")
            return Transfers.validSHA(r.sha256) ? r.sha256 : nil
        } catch let e as APIError where e.status == 404 || e.status == 405 {
            return nil
        }
    }

    // MARK: Orbit Notes (docs/NOTES.md 3)

    func vaultTree() async throws -> VaultTree {
        try await send("GET", "/api/vault/tree")
    }

    func vaultNote(_ path: String) async throws -> VaultNote {
        try await send("GET", "/api/vault/note?path=\(Self.query(path))")
    }

    /// `ifHash`: "" overwrites, `Vault.ifNew` must not exist yet, else the hash read (409 when it changed since).
    func vaultWrite(_ path: String, content: String, ifHash: String) async throws -> VaultNote {
        try await send("PUT", "/api/vault/note?path=\(Self.query(path))", body: VaultWriteRequest(content: content, ifHash: ifHash),
                       retry: !ifHash.isEmpty)
    }

    /// Adds text at the end of a note (created when missing). Not retried: a repeat would add it twice.
    func vaultAppend(_ path: String, text: String) async throws -> VaultNote {
        try await send("POST", "/api/vault/append?path=\(Self.query(path))", body: VaultAppendRequest(text: text), retry: false)
    }

    func vaultSearch(_ q: String, limit: Int = 40) async throws -> [VaultHit] {
        let r: VaultHits = try await send("GET", "/api/vault/search?limit=\(limit)&q=\(Self.query(q))")
        return r.hits?.items ?? []
    }

    func vaultRecent(limit: Int = 20) async throws -> [VaultHit] {
        let r: VaultHits = try await send("GET", "/api/vault/recent?limit=\(limit)")
        return r.hits?.items ?? []
    }

    /// Moves a note, file or folder to the vault's trash on the PCs.
    func vaultDelete(_ path: String) async throws {
        let _: ActionResponse = try await send("DELETE", "/api/vault/entry?path=\(Self.query(path))")
    }

    /// Renames or moves (409 when the name is taken).
    func vaultMove(from: String, to: String) async throws {
        let _: ActionResponse = try await send("POST", "/api/vault/move", body: VaultMoveRequest(from: from, to: to), retry: false)
    }

    /// The notes of folder `path` with their properties (a database's rows; any folder works), newest first.
    func vaultQuery(_ path: String, text: String? = nil, limit: Int = 1000) async throws -> [VaultRow] {
        let r: VaultQueryResult = try await send("POST", "/api/vault/query", body: VaultQueryRequest(text: text, path: path, limit: limit), retry: true)
        return r.rows?.items ?? []
    }

    /// `length` bytes of a vault file from `from` on.
    func vaultFileRange(_ path: String, from: Int64, length: Int) async throws -> Data {
        try await raw("GET", "/api/vault/file?download=1&path=\(Self.query(path))",
                      headers: ["Range": Transfers.range(from: from, length: length)], retry: true)
    }

    // MARK: plumbing

    /// Percent-encodes a query value: everything but unreserved characters and "/".
    static func query(_ s: String) -> String {
        var allowed = CharacterSet.alphanumerics.intersection(CharacterSet(charactersIn: Unicode.Scalar(0)..<Unicode.Scalar(128)))
        allowed.insert(charactersIn: "-._~/")
        return s.addingPercentEncoding(withAllowedCharacters: allowed) ?? ""
    }

    /// A request whose body or answer isn't JSON (file bytes), with the same checks and errors as `send`.
    func raw(_ method: String, _ path: String, body: Data? = nil, headers: [String: String] = [:], retry: Bool = false) async throws -> Data {
        try checkRoute() // the home network needs no Tailscale (HOMEFIRST)
        var req = try request(method, path, body: body)
        if body != nil { req.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type") }
        for (k, v) in headers { req.setValue(v, forHTTPHeaderField: k) }
        var attempt = 0
        while true {
            attempt += 1
            let status: Int, data: Data
            do {
                (status, data) = try await transport.send(req)
            } catch {
                let kind = Self.classify(error)
                if kind == .dropped && retry && attempt == 1 { continue }
                throw APIError(message: pin == nil ? Self.networkText(error, kind: kind, pc: name ?? host)
                    : Self.lanText(error, kind: kind, pc: name ?? host), kind: kind)
            }
            guard (200..<300).contains(status) else {
                let msg = (try? JSONDecoder().decode(ErrorReply.self, from: data))?.error
                throw APIError(message: Self.explain(status, msg, pc: name ?? host), kind: .http(status))
            }
            return data
        }
    }

    func decode<Out: Decodable>(_ data: Data) throws -> Out {
        do {
            return try JSONDecoder().decode(Out.self, from: data)
        } catch {
            throw APIError(message: "Orbithread on this iPhone can't read the reply from \(name ?? host). Update Orbithread on both.", kind: .badAnswer)
        }
    }
}

/// An error answer; some (409 on an upload) carry numbers next to the text.
private struct ErrorReply: Decodable {
    var error: String?
}
