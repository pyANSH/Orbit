// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// PROTOCOL 66.7 accepts up to 24 hours. RIFF's size field also includes 36 bytes of header.
final class MeetingAudio {
    static let bytesPerSecond = MicLink.rate * 2
    static let limit = min((Int(UInt32.max) - 36) & ~1, 86_400 * bytesPerSecond)
    static let reserve = 16 * 1024 * 1024
    private let file: FileHandle
    private var bytes = 0
    private var synced = 0
    var milliseconds: Int { bytes * 1000 / Self.bytesPerSecond }

    enum Failure: LocalizedError {
        case full, limit, empty
        var errorDescription: String? {
            switch self {
            case .full: return "Recording stopped. Free up space on this iPhone."
            case .limit: return "Recording stopped at the file limit. Start another recording to continue."
            case .empty: return "The microphone didn't record any sound."
            }
        }
    }

    static func header(_ size: Int) -> Data {
        var data = Data()
        func write(_ value: Int, width: Int = 4) {
            for i in 0..<width { data.append(UInt8(truncatingIfNeeded: value >> (8 * i))) }
        }
        data.append(contentsOf: "RIFF".utf8)
        write(size + 36)
        data.append(contentsOf: "WAVEfmt ".utf8)
        write(16)
        write(1, width: 2)
        write(1, width: 2)
        write(MicLink.rate)
        write(bytesPerSecond)
        write(2, width: 2)
        write(16, width: 2)
        data.append(contentsOf: "data".utf8)
        write(size)
        return data
    }

    init(_ url: URL) throws {
        try Self.header(0).write(to: url, options: .withoutOverwriting)
        file = try FileHandle(forWritingTo: url)
        try file.seekToEnd()
    }

    func append(_ pcm: Data, freeSpace: () -> Int?) throws {
        guard bytes + pcm.count <= Self.limit else { throw Failure.limit }
        try file.write(contentsOf: pcm)
        bytes += pcm.count
        if bytes - synced >= 5 * Self.bytesPerSecond {
            try patch()
            if let free = freeSpace(), free < Self.reserve { throw Failure.full }
        }
    }

    private func patch() throws {
        try file.seek(toOffset: 0)
        try file.write(contentsOf: Self.header(bytes))
        try file.seekToEnd()
        try file.synchronize()
        synced = bytes
    }

    func close() throws {
        defer { try? file.close() }
        try patch()
    }

    /// The file length survives a crash between header updates. Drop only an incomplete final sample.
    static func repair(_ url: URL) throws -> Int {
        let handle = try FileHandle(forUpdating: url)
        defer { try? handle.close() }
        let count = (Int(try handle.seekToEnd()) - 44) & ~1
        guard count >= bytesPerSecond / 1000 else { throw Failure.empty }
        guard count <= limit else { throw Failure.limit }
        try handle.truncate(atOffset: UInt64(44 + count))
        try handle.seek(toOffset: 0)
        try handle.write(contentsOf: header(count))
        try handle.synchronize()
        return count * 1000 / bytesPerSecond
    }
}
