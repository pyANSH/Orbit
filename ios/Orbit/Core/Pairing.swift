// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// An `orbit://pair?v=3&id=…&name=…&host=…&port=…&code=…` link (docs/PROTOCOL.md 19.2, 20.3) from the PC's QR code.
/// Agents since v2.2 write `v=3` (plus `lan`/`lport`/`pin` for the home network and `bt`, which the iPhone doesn't
/// use); `v=2` is the older form. `host` is a tailnet address, or empty when the PC has no Tailscale: the link then
/// needs the home network part (private addresses and the PC's key pin), and pairing goes over TLS pinned to it.
struct PairLink: Equatable {
    var id: String
    var name: String
    var host: String
    var port: Int
    var code: String
    /// Home network (PROTOCOL 20.3): the PC's private addresses, its port and its key pin; empty / nil without.
    var lanIPs: [String] = []
    var lanPort: Int?
    var pin: String?

    enum Problem: Error, Equatable {
        case notPairing      // not an orbit://pair link at all
        case newerVersion    // a link format this app doesn't know
        case incomplete      // id or code missing or malformed
        case noTailscale     // no tailnet host and no usable home network part
        case notTailnet      // host isn't a Tailscale address
    }

    init?(url: URL) {
        guard case .success(let link) = Self.parse(url) else { return nil }
        self = link
    }

    init(id: String, name: String, host: String, port: Int, code: String) {
        self.id = id; self.name = name; self.host = host; self.port = port; self.code = code
    }

    static func parse(_ url: URL) -> Result<PairLink, Problem> {
        guard url.scheme?.lowercased() == "orbit", url.host?.lowercased() == "pair",
              let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems else { return .failure(.notPairing) }
        func q(_ k: String) -> String? { items.first { $0.name == k }?.value?.trimmingCharacters(in: .whitespaces) }
        guard let v = q("v"), v == "2" || v == "3" else { return .failure(.newerVersion) }
        guard let id = q("id"), validID(id), let code = q("code"), !code.isEmpty, code.count <= 32 else {
            return .failure(.incomplete)
        }
        // The home network part counts only whole: a valid pin and at least one private address.
        var lanIPs: [String] = [], lanPort: Int?, pin: String?
        if let p = q("pin"), Pin.isValid(p) {
            let ips = Lan.privateIPs((q("lan") ?? "").split(separator: ",").map(String.init))
            if !ips.isEmpty {
                guard let lp = Int(q("lport") ?? String(Lan.defaultPort)), (1...65535).contains(lp) else {
                    return .failure(.incomplete)
                }
                lanIPs = ips; lanPort = lp; pin = p
            }
        }
        let host = q("host") ?? ""
        if host.isEmpty {
            guard pin != nil else { return .failure(.noTailscale) }
        } else {
            guard Tailnet.isTailnet(host) else { return .failure(.notTailnet) }
        }
        var port = 17800
        if let p = q("port") {
            guard let n = Int(p), (1...65535).contains(n) else { return .failure(.incomplete) }
            port = n
        }
        let name = q("name").flatMap { $0.isEmpty ? nil : String($0.prefix(64)) } ?? id
        var link = PairLink(id: id, name: name, host: host, port: port, code: code)
        link.lanIPs = lanIPs; link.lanPort = lanPort; link.pin = pin
        return .success(link)
    }

    /// A device id is `[A-Za-z0-9_-]{1,64}` (PROTOCOL 19.7).
    static func validID(_ id: String) -> Bool {
        !id.isEmpty && id.count <= 64 && id.unicodeScalars.allSatisfy {
            $0.isASCII && (CharacterSet.alphanumerics.contains($0) || $0 == "-" || $0 == "_")
        }
    }

    /// What the iPhone says about a link it can't use.
    static func explain(_ p: Problem) -> String {
        switch p {
        case .notPairing, .incomplete: return "That pairing code isn't valid. Show a new code on the PC."
        case .newerVersion: return "That code is from a newer Orbithread. Update Orbithread on this iPhone."
        case .noTailscale: return "That code has no address this iPhone can use. Connect the PC to your home Wi-Fi, then show a new code."
        case .notTailnet: return "That code points outside your Tailscale network, so Orbithread won't use it."
        }
    }
}

enum Tailnet {
    /// 100.64.0.0/10 or fd7a:115c:a1e0::/48 — the only hosts a pairing link may point at (PROTOCOL 19.2).
    /// Address literals only, parsed as addresses: a name, a zone id or anything a URL could read differently
    /// ("fd7a:115c:a1e0:x@other.host", "100.064.0.1") is refused. The request URL is built from the same string, so
    /// the bearer token can only ever go to the address checked here.
    static func isTailnet(_ host: String) -> Bool {
        var h = host
        if h.hasPrefix("[") && h.hasSuffix("]") { h = String(h.dropFirst().dropLast()) }
        guard !h.isEmpty, h.count <= 45, h.allSatisfy({ $0.isASCII && ($0.isHexDigit || $0 == "." || $0 == ":") }) else { return false }
        if h.contains(":") {
            guard let b = ipv6(h) else { return false }
            return Array(b[0..<6]) == [0xfd, 0x7a, 0x11, 0x5c, 0xa1, 0xe0]
        }
        guard let b = ipv4(h) else { return false }
        return b[0] == 100 && (64...127).contains(b[1])
    }

    /// Strict dotted quad: four decimal parts 0–255, no leading zeros (which some parsers read as octal).
    static func ipv4(_ s: String) -> [UInt8]? {
        let parts = s.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 4 else { return nil }
        var out: [UInt8] = []
        for p in parts {
            guard !p.isEmpty, p.count <= 3, p.allSatisfy({ $0 >= "0" && $0 <= "9" }), !(p.count > 1 && p.first == "0"),
                  let n = Int(p), n <= 255 else { return nil }
            out.append(UInt8(n))
        }
        return out
    }

    /// The 16 bytes of an IPv6 literal (no zone id), via inet_pton.
    static func ipv6(_ s: String) -> [UInt8]? {
        guard !s.contains("%") else { return nil }
        var buf = [UInt8](repeating: 0, count: 16)
        return inet_pton(AF_INET6, s, &buf) == 1 ? buf : nil
    }

    /// The Tailscale address (IPv4) PC `pc` gives for itself in its device list.
    static func learned(from devices: [Device], pc: String) -> String? {
        guard let ip = devices.first(where: { $0.id == pc })?.network?.tailscaleIp, ipv4(ip) != nil, isTailnet(ip) else { return nil }
        return ip
    }

    /// The address part of a getaddrinfo / getifaddrs answer is inside the tailnet.
    static func isTailnetAddress(_ literal: String) -> Bool { isTailnet(literal) }
}

/// What the user typed as the PC's address on the manual pairing screen: a Tailscale address, optionally with a
/// port ("100.101.102.103", "100.101.102.103:17800", "[fd7a:115c:a1e0::1]:17800", "fd7a:115c:a1e0::1"), or a
/// MagicDNS name ("desk", "desk.tail1234.ts.net", optionally ":port"). A name is resolved to its addresses first;
/// every one must be a tailnet address, and the app then uses that address, never the name.
struct HostInput: Equatable {
    var host: String
    var port: Int
    var isName: Bool

    static func parse(_ raw: String) -> HostInput? {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        for scheme in ["http://", "https://"] where s.lowercased().hasPrefix(scheme) { s = String(s.dropFirst(scheme.count)) }
        while s.hasSuffix("/") { s.removeLast() }
        guard !s.isEmpty, s.count <= 260 else { return nil }
        var port = 17800
        func takePort(_ p: Substring) -> Bool {
            guard let n = Int(p), (1...65535).contains(n) else { return false }
            port = n
            return true
        }
        if s.hasPrefix("[") { // [v6] or [v6]:port
            guard let end = s.firstIndex(of: "]") else { return nil }
            let h = String(s[s.index(after: s.startIndex)..<end])
            let rest = s[s.index(after: end)...]
            if !rest.isEmpty {
                guard rest.hasPrefix(":"), takePort(rest.dropFirst()) else { return nil }
            }
            return Tailnet.isTailnet(h) ? HostInput(host: h, port: port, isName: false) : nil
        }
        if s.filter({ $0 == ":" }).count > 1 { // a bare IPv6 literal
            return Tailnet.isTailnet(s) ? HostInput(host: s, port: port, isName: false) : nil
        }
        var h = Substring(s)
        if let i = s.firstIndex(of: ":") {
            guard takePort(s[s.index(after: i)...]) else { return nil }
            h = s[..<i]
        }
        let host = String(h).lowercased()
        if Tailnet.ipv4(host) != nil || host.allSatisfy({ $0.isNumber || $0 == "." }) {
            return Tailnet.isTailnet(host) ? HostInput(host: host, port: port, isName: false) : nil
        }
        let name = host.hasSuffix(".") ? String(host.dropLast()) : host
        let labels = name.split(separator: ".", omittingEmptySubsequences: false)
        guard name.count <= 253, labels.allSatisfy({ l in
            !l.isEmpty && l.count <= 63 && !l.hasPrefix("-") && !l.hasSuffix("-") &&
                l.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-") }
        }) else { return nil }
        return HostInput(host: name, port: port, isName: true)
    }

    /// The tailnet address for a name: all answers must be tailnet addresses (IPv4 preferred), else nil.
    static func pick(_ addresses: [String]) -> String? {
        guard !addresses.isEmpty, addresses.allSatisfy(Tailnet.isTailnetAddress) else { return nil }
        return addresses.first { !$0.contains(":") } ?? addresses.first
    }

    /// The addresses a name resolves to (blocking: call off the main thread).
    static func resolve(_ name: String) -> [String] {
        var hints = addrinfo() // any socket type: the same address may come back once per type (deduplicated below)
        hints.ai_family = AF_UNSPEC
        var res: UnsafeMutablePointer<addrinfo>?
        guard getaddrinfo(name, nil, &hints, &res) == 0, let first = res else { return [] }
        defer { freeaddrinfo(first) }
        var out: [String] = []
        var p: UnsafeMutablePointer<addrinfo>? = first
        while let ai = p {
            if let sa = ai.pointee.ai_addr, let s = Interfaces.numericHost(sa) { out.append(s) }
            p = ai.pointee.ai_next
        }
        var seen = Set<String>()
        return out.filter { seen.insert($0).inserted }
    }
}
