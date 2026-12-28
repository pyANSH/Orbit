// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

extension AgentClient {
    func eventRequest() throws -> URLRequest {
        try checkRoute()
        var req = try request("GET", "/api/events", body: nil)
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        return req
    }
}

struct LiveEvent: Equatable {
    enum Kind: String {
        case hello, devices, action, config, home, vault, notify, call, calls
        case agentmsg, agentsessions, agenttalk
    }
    let kind: Kind
    let data: Data
}

// The PC sends SSE with UTF-8 JSON, including "null" for a change without a payload.
// Keep bytes across reads since even one character can span two chunks.
struct EventParser {
    private var line = Data()
    private var kind: LiveEvent.Kind?
    private var data: Data?
    private var afterCR = false

    mutating func feed(_ bytes: Data) -> [LiveEvent] {
        var events: [LiveEvent] = []
        for byte in bytes {
            let skip = afterCR && byte == 10
            afterCR = byte == 13
            if skip { continue }
            if byte != 10 && byte != 13 {
                line.append(byte)
                continue
            }
            defer { line.removeAll(keepingCapacity: true) }
            if line.isEmpty {
                if let kind, let data { events.append(LiveEvent(kind: kind, data: data)) }
                kind = nil
                data = nil
            } else if line.first != 58, let colon = line.firstIndex(of: 58) {
                let value = line.dropFirst(colon + 1)
                let content = value.first == 32 ? value.dropFirst() : value
                switch String(decoding: line.prefix(colon), as: UTF8.self) {
                case "event": kind = LiveEvent.Kind(rawValue: String(decoding: content, as: UTF8.self))
                case "data":
                    if data == nil { data = Data() } else { data?.append(10) }
                    data?.append(contentsOf: content)
                default: break
                }
            }
        }
        return events
    }
}

struct LiveRetry {
    private var index = 0

    mutating func delay(status: Int?, connected: Bool) -> Int {
        if connected { index = 0 }
        if let status, (400...499).contains(status) { return 60 }
        let seconds = [1, 2, 5, 10]
        defer { index = min(index + 1, seconds.count - 1) }
        return seconds[index]
    }
}

struct LiveConnectionsState {
    private var paired = Set<String>()
    private(set) var connected = Set<String>()
    private var retries = [String: LiveRetry]()

    var refreshSeconds: Int { !paired.isEmpty && connected == paired ? 30 : 10 }

    mutating func follow(_ ids: Set<String>) {
        paired = ids
        connected.formIntersection(ids)
        retries = retries.filter { ids.contains($0.key) }
    }

    mutating func hello(_ pc: String) {
        if paired.contains(pc) { connected.insert(pc) }
    }

    mutating func ended(_ pc: String, status: Int?) -> Int {
        retries[pc, default: LiveRetry()].delay(status: status, connected: connected.remove(pc) != nil)
    }
}

/// No event announces clipboard, files or Find my phone. The full refresh
/// includes the same inbox read, so only poll separately between full reads.
struct ForegroundSchedule {
    enum Work { case full, inbox, none }

    static let interval: Duration = .seconds(10)
    private var lastFull: ContinuousClock.Instant?
    private var lastInbox: ContinuousClock.Instant?

    mutating func due(at now: ContinuousClock.Instant, refreshSeconds: Int) -> Work {
        if let lastInbox, now - lastInbox < Self.interval { return .none }
        lastInbox = now
        if let lastFull, now - lastFull < .seconds(refreshSeconds) { return .inbox }
        lastFull = now
        return .full
    }
}

extension Reach {
    /// One PC's full snapshot replaces only its own rows. A second PC listing
    /// the first must not redirect its controls or override its own report.
    static func snapshot(_ devices: [Device], from pc: String, phone: String, old: [Listed]) -> [Listed] {
        var fresh = [String: Device]()
        var ids = [String]()
        for d in devices where d.id != phone && d.hidden != true {
            if fresh.updateValue(d, forKey: d.id) == nil { ids.append(d.id) }
        }
        var result = old.compactMap { row -> Listed? in
            let id = row.device.id
            guard let d = fresh.removeValue(forKey: id) else { return row.via == pc ? nil : row }
            if id == pc || row.via == pc || (row.via != id && !row.device.isOnline && d.isOnline) {
                return Listed(device: d, via: pc)
            }
            return row
        }
        result += ids.compactMap { fresh[$0].map { Listed(device: $0, via: pc) } }
        return result
    }
}
