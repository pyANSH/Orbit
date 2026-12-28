// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

struct VaultImport: Decodable {
    let imported: Int
    let folder: String
    let skipped: [JSONValue]?

    var message: String {
        let count = skipped?.count ?? 0
        return "Imported \(imported) into \(folder)" + (count == 0 ? "" : ". Skipped \(count).")
    }
}

extension Vault {
    static let maxFile: Int64 = 512 << 20
    static let maxNote = 4 << 20

    static func attachment(_ path: String) -> String {
        (isImage(path) ? "!" : "") + "[[\(path)]]"
    }

    static func appended(_ text: String, to content: String) -> String {
        content + (content.isEmpty || content.hasSuffix("\n") ? "" : "\n") + text + (text.hasSuffix("\n") ? "" : "\n")
    }

    static func requireNotes() throws {
        try Task.checkCancellation()
        guard !OrbitOff.isOff, Features.isOn("notes") else {
            throw APIError(message: OrbitOff.isOff ? OrbitOff.message : "Notes is turned off in Features.", kind: .unreachable)
        }
    }
}

extension AgentClient {
    func vaultUploadRequest(name: String, size: Int64, unpack: Bool, folder: String) throws -> URLRequest {
        try Vault.requireNotes()
        guard size >= 0, size <= Vault.maxFile else {
            throw APIError(message: "Choose a file of 512 MB or less.", kind: .badAnswer)
        }
        try checkRoute()
        let route = unpack ? "import" : "upload"
        var req = try request("POST", "/api/vault/\(route)?folder=\(Self.query(folder))", body: nil)
        req.setValue(Self.query(name), forHTTPHeaderField: "X-Orbit-Name")
        req.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
        return req
    }

    #if os(iOS) && !SWIFT_PACKAGE
    /// Both routes choose free names. Never retry after a drop, even if nothing came back.
    func uploadToVault(_ url: URL, name: String, unpack: Bool = false, folder: String = "",
                       progress: @escaping @Sendable (Int64) -> Void) async throws -> VaultUploadResult {
        let size = try FileSender.size(of: url)
        let req = try vaultUploadRequest(name: name, size: size, unpack: unpack, folder: folder)
        let config = URLSessionConfiguration.ephemeral
        config.httpShouldSetCookies = false
        config.urlCache = nil
        config.timeoutIntervalForResource = 3600
        config.tlsMinimumSupportedProtocolVersion = .TLSv13
        let delegate = VaultUploadDelegate(pin: pin, progress: progress)
        let session = URLSession(configuration: config, delegate: delegate, delegateQueue: nil)
        defer { session.invalidateAndCancel() }
        let (body, response) = try await session.upload(for: req, fromFile: url)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            let reason = (try? JSONDecoder().decode([String: String].self, from: body))?["error"]
            throw APIError(message: Self.explain(status, reason, pc: self.name ?? host), kind: .http(status))
        }
        if unpack { return .imported(try decode(body)) }
        return .file(try decode(body))
    }
    #endif
}

enum VaultUploadResult {
    case file(VaultEntry)
    case imported(VaultImport)
}

#if os(iOS) && !SWIFT_PACKAGE
private final class VaultUploadDelegate: NSObject, URLSessionTaskDelegate {
    let pin: String?
    let progress: @Sendable (Int64) -> Void

    init(pin: String?, progress: @escaping @Sendable (Int64) -> Void) {
        self.pin = pin
        self.progress = progress
    }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        PinCheck.answer(challenge, pin: pin, completionHandler: completionHandler)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didSendBodyData bytesSent: Int64,
                    totalBytesSent: Int64, totalBytesExpectedToSend: Int64) {
        if OrbitOff.isOff || !Features.isOn("notes") { task.cancel() }
        progress(totalBytesSent)
    }
}
#endif

extension Vault {
    static func importFiles(in folder: URL) async throws -> [URL] {
        let keys: [URLResourceKey] = [.isRegularFileKey, .isSymbolicLinkKey]
        var failure: Error?
        guard let files = FileManager.default.enumerator(at: folder, includingPropertiesForKeys: keys,
            options: [.skipsHiddenFiles, .skipsPackageDescendants], errorHandler: { _, error in failure = error; return false }) else {
            throw CocoaError(.fileReadNoPermission)
        }
        var out = [URL]()
        while let url = files.nextObject() as? URL {
            try Task.checkCancellation()
            let values = try url.resourceValues(forKeys: Set(keys))
            if values.isSymbolicLink != true && values.isRegularFile == true { out.append(url) }
        }
        if let failure { throw failure }
        return out
    }
}
