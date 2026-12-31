// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// The home network link (docs/PROTOCOL.md 20.1, 20.3, 20.4): HTTPS to the PC's private address with TLS 1.3, the
// PC's key pinned at pairing, no CA and no host name. The rules live here so they are tested; the TLS check itself
// (Orbit/HomeNetwork.swift) needs Security and CryptoKit.
//
// What the iPhone can't do like Android: it can't tell Wi-Fi networks apart without the Wi-Fi name, which needs the
// "Access Wi-Fi Information" entitlement plus location access, and a name proves nothing anyway (any router can use
// it). Sending UDP broadcasts for discovery needs Apple's multicast entitlement, which Apple grants on request only.
// So the iPhone trusts the PC's pinned key alone: the token is written only into a TLS connection whose
// certificate has the pin stored at pairing, and the home network is tried only while this iPhone has an address in
// the same subnet as one the PC gave (a cheap "we're on the same network" check, not a security boundary).

/// TLS key pin: base64url without padding of SHA-256(certificate DER), 43 characters (PROTOCOL 20.1).
enum Pin {
    static func isValid(_ pin: String?) -> Bool {
        guard let pin, pin.count == 43 else { return false }
        return pin.unicodeScalars.allSatisfy { $0.isASCII && (CharacterSet.alphanumerics.contains($0) || $0 == "-" || $0 == "_") }
    }

    /// base64url without padding (the pin's text form) of `digest`.
    static func encode(_ digest: Data) -> String {
        digest.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    /// Constant-time comparison of two pins (a mismatch takes as long wherever it is).
    static func same(_ a: String, _ b: String) -> Bool {
        let x = Array(a.utf8), y = Array(b.utf8)
        guard x.count == y.count else { return false }
        var diff: UInt8 = 0
        for i in 0..<x.count { diff |= x[i] ^ y[i] }
        return diff == 0
    }
}

enum Lan {
    static let defaultPort = 17801

    /// 10/8, 172.16/12, 192.168/16, fc00::/7, fe80::/10 — address literals only, never a name.
    static func isPrivateLiteral(_ ip: String) -> Bool {
        var h = ip.trimmingCharacters(in: .whitespaces)
        if h.hasPrefix("[") && h.hasSuffix("]") { h = String(h.dropFirst().dropLast()) }
        if h.contains(":") {
            guard let b = Tailnet.ipv6(h) else { return false }
            return (b[0] & 0xFE) == 0xFC || (b[0] == 0xFE && (b[1] & 0xC0) == 0x80)
        }
        guard let b = Tailnet.ipv4(h) else { return false }
        return b[0] == 10 || (b[0] == 172 && (16...31).contains(b[1])) || (b[0] == 192 && b[1] == 168)
    }

    /// Private literals only, deduplicated, at most 4.
    static func privateIPs(_ ips: [String]) -> [String] {
        var seen = Set<String>()
        return ips.map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { isPrivateLiteral($0) && seen.insert($0).inserted }
            .prefix(4).map { $0 }
    }

    /// One IPv4 network this iPhone is on: its address and netmask, both dotted quads.
    struct Net: Equatable {
        var name: String
        var address: String
        var netmask: String
    }

    /// `ip` is inside one of `nets` (IPv4 only: the PC lists its IPv4 addresses first, and link-local IPv6 has no
    /// subnet to compare).
    static func sameSubnet(_ ip: String, _ nets: [Net]) -> Bool {
        guard let a = Tailnet.ipv4(ip) else { return false }
        return nets.contains { n in
            guard let b = Tailnet.ipv4(n.address), let m = Tailnet.ipv4(n.netmask), m != [0, 0, 0, 0] else { return false }
            return (0..<4).allSatisfy { a[$0] & m[$0] == b[$0] & m[$0] }
        }
    }

    /// HOMEFIRST: the Home network switch is on unless the person turned it off (`stored`: what was saved, nil =
    /// never touched, also after an update).
    static func switchOn(stored: Bool?) -> Bool { stored ?? true }

    /// How a refresh tries one PC (PROTOCOL 20.4, HOMEFIRST).
    enum Order: Equatable {
        /// The home network, then Tailscale.
        case homeFirst
        /// Tailscale, then the home network.
        case tailscaleFirst
        /// Both at once; the first answer wins (no wait for the other's timeout).
        case race
    }

    /// `home`: a home network client exists (switch on, key known, this iPhone is in a subnet of the PC's address,
    /// so most likely at home); `tailscale`: the PC has a tailnet address and Tailscale is connected here;
    /// `answeredHome`: the PC answered on the home network in the last minute. At home the home network comes first;
    /// when Tailscale could answer too and the home network hasn't answered lately, both are asked at once, so a
    /// PC that is away (or a café on the same address range) costs no more time than before.
    static func order(home: Bool, tailscale: Bool, answeredHome: Bool) -> Order {
        if !home { return .tailscaleFirst }
        if !tailscale || answeredHome { return .homeFirst }
        return .race
    }

    /// The addresses to try, in the PC's order: those in a subnet this iPhone is on.
    static func reachable(_ ips: [String], _ nets: [Net]) -> [String] {
        ips.filter { sameSubnet($0, nets) }
    }

    /// Interfaces that are this iPhone's own network (Wi-Fi `en…`, a USB or Thunderbolt adapter `en…` too), never
    /// mobile data, a VPN tunnel or the peer-to-peer links.
    static func isHomeInterface(_ name: String) -> Bool { name.hasPrefix("en") }

    /// The private IPv4 networks this iPhone is on now (Wi-Fi or a wired adapter), from getifaddrs.
    static func currentNets() -> [Net] {
        var list: UnsafeMutablePointer<ifaddrs>?
        guard getifaddrs(&list) == 0, let first = list else { return [] }
        defer { freeifaddrs(first) }
        var out: [Net] = []
        var p: UnsafeMutablePointer<ifaddrs>? = first
        while let ifa = p {
            let flags = Int32(ifa.pointee.ifa_flags)
            let name = String(cString: ifa.pointee.ifa_name)
            if (flags & Int32(IFF_UP)) != 0, (flags & Int32(IFF_RUNNING)) != 0, isHomeInterface(name),
               let sa = ifa.pointee.ifa_addr, Int32(sa.pointee.sa_family) == AF_INET,
               let addr = Interfaces.numericHost(sa), isPrivateLiteral(addr),
               let nm = ifa.pointee.ifa_netmask, let mask = maskText(nm) {
                out.append(Net(name: name, address: addr, netmask: mask))
            }
            p = ifa.pointee.ifa_next
        }
        return out
    }

    /// The dotted quad of an IPv4 netmask sockaddr (its family is not always set, so the bytes are read directly).
    private static func maskText(_ sa: UnsafeMutablePointer<sockaddr>) -> String? {
        sa.withMemoryRebound(to: sockaddr_in.self, capacity: 1) { v4 in
            let v = UInt32(bigEndian: v4.pointee.sin_addr.s_addr)
            return "\(v >> 24 & 0xFF).\(v >> 16 & 0xFF).\(v >> 8 & 0xFF).\(v & 0xFF)"
        }
    }
}

/// `connect` of `GET /api/status` (PROTOCOL 20.3): how else the PC can be reached. Only `lan` matters here.
struct ConnectInfo: Codable, Equatable {
    var lan: LanConnect?
}

struct LanConnect: Codable, Equatable {
    var on: Bool?
    var port: Int?
    var ips: [String]?
    var pin: String?
}

/// The part of `GET /api/status` the iPhone reads (every other field is ignored).
struct StatusConnect: Codable {
    var connect: ConnectInfo?
}

/// What this iPhone knows about reaching one paired PC on the home network: its private addresses, port and key pin.
struct LanLinks: Codable, Equatable {
    var ips: [String] = []
    var port: Int?
    var pin: String?
    /// The address the PC last answered on: a PC can list some that lead nowhere (a virtual machine's, an old one).
    var good: String?

    /// The addresses, `good` first.
    var inOrder: [String] {
        guard let good, ips.contains(good) else { return ips }
        return [good] + ips.filter { $0 != good }
    }

    /// Enough to try the home network.
    var usable: Bool { Pin.isValid(pin) && port != nil && !ips.isEmpty }

    /// Applies a status' `connect`. A different pin replaces the stored one only when `trusted` (the status came
    /// over Tailscale, PROTOCOL 20.3) or none is stored yet; over the pinned home network channel only the
    /// addresses and port change. `lan` omitted or off: addresses dropped, pin kept.
    func merge(_ c: ConnectInfo?, trusted: Bool) -> LanLinks {
        guard let c else { return self }
        guard let lan = c.lan, lan.on ?? false else { return LanLinks(ips: [], port: nil, pin: pin) }
        let newPin = Pin.isValid(lan.pin) ? lan.pin : nil
        let pinOK = newPin != nil && (pin == nil || newPin == pin || trusted)
        let p = lan.port.flatMap { (1...65535).contains($0) ? $0 : nil } ?? Lan.defaultPort
        return LanLinks(ips: Lan.privateIPs(lan.ips ?? []), port: p, pin: pinOK ? newPin : pin, good: good)
    }

    /// Applies a pairing link's `lan` / `lport` / `pin` (trusted: the user scanned it at the PC).
    func merge(_ link: PairLink) -> LanLinks {
        guard let p = link.pin else { return self }
        return LanLinks(ips: link.lanIPs.isEmpty ? ips : link.lanIPs, port: link.lanPort ?? Lan.defaultPort, pin: p, good: good)
    }
}

extension AgentClient {
    /// `GET /api/status`, read only for its `connect` (any paired device may read it).
    func connectInfo() async throws -> StatusConnect {
        try await send("GET", "/api/status")
    }
}

/// Home first (HOMEFIRST): the home network is how Orbit works, Tailscale only adds "Away from home". Without it a
/// PC this iPhone can't reach from where it is says "Not at home", never that Tailscale is missing.
enum Away {
    /// The one "has Tailscale" rule on the iPhone: Tailscale's tunnel is up here (`Interfaces.tailscaleUp`).
    static func available(tailscaleUp: Bool) -> Bool { tailscaleUp }

    /// Settings → Connections, "Away from home".
    static func rowText(available: Bool) -> String {
        available ? "On · through Tailscale" : "Off · Add Tailscale to use Orbithread anywhere"
    }

    static let how = "Install Tailscale on this iPhone and on your PCs, and sign in with the same account on each. Orbithread then uses it by itself when a device isn't at home."

    /// A PC this iPhone can't reach from where it is, without Tailscale.
    static let notHome = "Not at home"
    static let notHomeNote = "Works at home. Add Tailscale to reach it from anywhere"

    /// What a PC that can't be reached away from home says (also the error of a request that needed Tailscale).
    static func notHomeText(_ pc: String) -> String { "\(pc) is \(notHome.lowercased()). \(notHomeNote)." }
}
