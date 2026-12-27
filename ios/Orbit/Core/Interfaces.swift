// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// This iPhone's network interfaces, to tell whether Tailscale is connected before a request goes to a tailnet
/// address (docs/PROTOCOL.md 19.3). Without Tailscale a 100.64.0.0/10 address would be sent over Wi-Fi or mobile
/// data, where carriers use the same range (CGNAT): the bearer token must never go there. Tailscale on iOS is a VPN
/// (a `utun` interface) holding the iPhone's tailnet address; a tailnet-range address on the Wi-Fi (`en…`) or
/// mobile-data (`pdp_ip…`) interface is a carrier's or hotspot's, not Tailscale's.
enum Interfaces {
    struct Addr: Equatable {
        var name: String
        var address: String
    }

    /// Interfaces that are a physical network, never Tailscale's tunnel.
    static let physicalPrefixes = ["en", "pdp_ip", "bridge", "ap", "awdl", "llw", "lo", "eth", "wlan"]

    /// True when some non-physical interface (the VPN tunnel) holds a tailnet address.
    static func tailscaleUp(_ addrs: [Addr]) -> Bool { !tailnet(addrs).isEmpty }

    private static func tailnet(_ addrs: [Addr]) -> [String] {
        addrs.filter { a in Tailnet.isTailnetAddress(a.address) && !physicalPrefixes.contains { a.name.hasPrefix($0) } }.map(\.address)
    }

    /// This iPhone's Tailscale address (IPv4), or `last`, the one it had, while Tailscale is off. Its report names it: a PC
    /// that hears from it over the home network would list the tailnet's "phone" as another device.
    static func tailnetAddress(_ addrs: [Addr], last: String?) -> String? { tailnet(addrs).first { Tailnet.ipv4($0) != nil } ?? last }

    static func tailnetAddress(_ store: UserDefaults = .standard) -> String? {
        let last = store.string(forKey: "tailnetAddress"), now = tailnetAddress(current(), last: last)
        if now != last { store.set(now, forKey: "tailnetAddress") }
        return now
    }

    static func tailscaleUp() -> Bool { tailscaleUp(current()) }

    /// Every IPv4 / IPv6 address of every interface that is up.
    static func current() -> [Addr] {
        var list: UnsafeMutablePointer<ifaddrs>?
        guard getifaddrs(&list) == 0, let first = list else { return [] }
        defer { freeifaddrs(first) }
        var out: [Addr] = []
        var p: UnsafeMutablePointer<ifaddrs>? = first
        while let ifa = p {
            let up = (Int32(ifa.pointee.ifa_flags) & Int32(IFF_UP)) != 0
            if up, let sa = ifa.pointee.ifa_addr, let s = numericHost(sa) {
                out.append(Addr(name: String(cString: ifa.pointee.ifa_name), address: s))
            }
            p = ifa.pointee.ifa_next
        }
        return out
    }

    /// The numeric address of an IPv4 / IPv6 socket address (IPv6 without its zone id); nil for other families.
    static func numericHost(_ sa: UnsafeMutablePointer<sockaddr>) -> String? {
        let family = Int32(sa.pointee.sa_family)
        let len: Int
        switch family {
        case AF_INET: len = MemoryLayout<sockaddr_in>.size
        case AF_INET6: len = MemoryLayout<sockaddr_in6>.size
        default: return nil
        }
        var host = [CChar](repeating: 0, count: 1025)
        guard getnameinfo(sa, socklen_t(len), &host, socklen_t(host.count), nil, 0, NI_NUMERICHOST) == 0 else { return nil }
        let s = String(cString: host)
        return s.split(separator: "%", maxSplits: 1).first.map(String.init)
    }
}
