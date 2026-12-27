// SPDX-License-Identifier: GPL-3.0-or-later
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore // `swift test` (Linux or macOS, ios/Package.swift)
#else
@testable import Orbit // Xcode: these files are part of the OrbitTests target (project.yml)
#endif

final class PairingTests: XCTestCase {
    func testPairLinkParsesV2() throws {
        let url = URL(string: "orbit://pair?v=2&id=a1b2c3d4e5f60718&name=Desk%20PC&host=100.64.100.16&port=17800&code=ABCD2345")!
        let link = try XCTUnwrap(PairLink(url: url))
        XCTAssertEqual(link, PairLink(id: "a1b2c3d4e5f60718", name: "Desk PC", host: "100.64.100.16", port: 17800, code: "ABCD2345"))
    }

    /// Agents since v2.2 write v=3 with the home-network and Bluetooth extras (PROTOCOL 20.3); the iPhone used to
    /// refuse every such code as "isn't valid".
    func testPairLinkParsesV3FromTheAgent() throws {
        // Exactly what agent/internal/server PairURI writes for a Mac with the home network and Bluetooth on.
        let url = URL(string: "orbit://pair?v=3&id=0f1e2d3c4b5a6978&name=Sam%E2%80%99s%20MacBook&host=100.101.102.103&port=17800&code=K7M2PQ9X&lan=192.168.1.20&lport=17801&pin=abcdEFGH_-123&bt=AA%3ABB%3ACC%3ADD%3AEE%3AFF")!
        let link = try XCTUnwrap(PairLink(url: url))
        XCTAssertEqual(link.id, "0f1e2d3c4b5a6978")
        XCTAssertEqual(link.name, "Sam’s MacBook")
        XCTAssertEqual(link.host, "100.101.102.103")
        XCTAssertEqual(link.port, 17800)
        XCTAssertEqual(link.code, "K7M2PQ9X")
    }

    func testPairLinkProblems() {
        func problem(_ s: String) -> PairLink.Problem? {
            if case .failure(let p) = PairLink.parse(URL(string: s)!) { return p }
            return nil
        }
        XCTAssertEqual(problem("orbit://pair?v=3&id=x&host=&port=17800&code=ABCD2345&lan=192.168.1.2&lport=17801&pin=p"), .noTailscale)
        XCTAssertEqual(problem("orbit://pair?v=3&id=x&host=192.168.1.2&code=ABCD2345"), .notTailnet)
        XCTAssertEqual(problem("orbit://pair?v=3&id=x&host=evil.example&code=ABCD2345"), .notTailnet)
        XCTAssertEqual(problem("orbit://pair?v=4&id=x&host=100.64.0.1&code=ABCD2345"), .newerVersion)
        XCTAssertEqual(problem("orbit://pair?v=1&id=x&host=100.64.0.1&key=K"), .newerVersion)
        XCTAssertEqual(problem("orbit://pair?v=3&host=100.64.0.1&code=ABCD2345"), .incomplete)
        XCTAssertEqual(problem("orbit://pair?v=3&id=a%2Fb&host=100.64.0.1&code=ABCD2345"), .incomplete)
        XCTAssertEqual(problem("orbit://pair?v=3&id=x&host=100.64.0.1"), .incomplete)
        XCTAssertEqual(problem("orbit://pair?v=3&id=x&host=100.64.0.1&code=C&port=99999"), .incomplete)
        XCTAssertEqual(problem("orbit://other?v=3"), .notPairing)
        XCTAssertEqual(problem("https://pair?v=3"), .notPairing)
        XCTAssertNil(problem("orbit://pair?v=3&id=x&host=%5Bfd7a:115c:a1e0::1%5D&code=ABCD2345"))
        XCTAssertNil(PairLink(url: URL(string: "orbit://pair?v=2&id=x&host=192.168.1.2&code=ABCD2345")!))
    }

    func testPairLinkDefaults() throws {
        let link = try XCTUnwrap(PairLink(url: URL(string: "orbit://pair?v=3&id=abc&host=100.64.0.1&code=ABCD2345")!))
        XCTAssertEqual(link.port, 17800)
        XCTAssertEqual(link.name, "abc")
        XCTAssertFalse(PairLink.explain(.noTailscale).isEmpty)
    }

    func testTailnetRanges() {
        XCTAssertTrue(Tailnet.isTailnet("100.64.0.1"))
        XCTAssertTrue(Tailnet.isTailnet("100.127.255.255"))
        XCTAssertFalse(Tailnet.isTailnet("100.128.0.1"))
        XCTAssertFalse(Tailnet.isTailnet("100.63.0.1"))
        XCTAssertTrue(Tailnet.isTailnet("fd7a:115c:a1e0::1"))
        XCTAssertTrue(Tailnet.isTailnet("[fd7a:115c:a1e0::1]"))
        XCTAssertTrue(Tailnet.isTailnet("fd7a:115c:a1e0:ab12:4843:cd96:6258:b240"))
        // Parsed as addresses, never matched as text.
        XCTAssertFalse(Tailnet.isTailnet("fd7a:115c:a1e0:x@evil.example"))
        XCTAssertFalse(Tailnet.isTailnet("fd7a:115c:a1e0::1%en0"))
        XCTAssertFalse(Tailnet.isTailnet("fd7a:115c:a1e1::1"))
        XCTAssertFalse(Tailnet.isTailnet("100.64.0.1@evil.example"))
        XCTAssertFalse(Tailnet.isTailnet("100.64.0.1.evil.example"))
        XCTAssertFalse(Tailnet.isTailnet("100.64.1"))
        XCTAssertFalse(Tailnet.isTailnet("100.64.0.1/x"))
        XCTAssertFalse(Tailnet.isTailnet(""))
        // Leading zeros read as octal by some parsers: 100.064.0.1 could mean 100.52.0.1.
        XCTAssertFalse(Tailnet.isTailnet("100.064.0.1"))
        XCTAssertFalse(Tailnet.isTailnet("100.64.0.256"))
        XCTAssertFalse(Tailnet.isTailnet("::ffff:100.64.0.1"))
    }

    func testHostInput() {
        XCTAssertEqual(HostInput.parse(" 100.101.102.103 "), HostInput(host: "100.101.102.103", port: 17800, isName: false))
        XCTAssertEqual(HostInput.parse("100.101.102.103:17900"), HostInput(host: "100.101.102.103", port: 17900, isName: false))
        XCTAssertEqual(HostInput.parse("http://100.101.102.103:17800/"), HostInput(host: "100.101.102.103", port: 17800, isName: false))
        XCTAssertEqual(HostInput.parse("[fd7a:115c:a1e0::5]:17800"), HostInput(host: "fd7a:115c:a1e0::5", port: 17800, isName: false))
        XCTAssertEqual(HostInput.parse("fd7a:115c:a1e0::5"), HostInput(host: "fd7a:115c:a1e0::5", port: 17800, isName: false))
        XCTAssertEqual(HostInput.parse("MacBook.tail1234.ts.net"), HostInput(host: "macbook.tail1234.ts.net", port: 17800, isName: true))
        XCTAssertEqual(HostInput.parse("desk:17801"), HostInput(host: "desk", port: 17801, isName: true))
        XCTAssertNil(HostInput.parse("192.168.1.20"))
        XCTAssertNil(HostInput.parse("100.64.0"))
        XCTAssertNil(HostInput.parse("100.64.0.1:0"))
        XCTAssertNil(HostInput.parse("100.64.0.1:x"))
        XCTAssertNil(HostInput.parse("desk@evil.example"))
        XCTAssertNil(HostInput.parse("de sk"))
        XCTAssertNil(HostInput.parse("-desk"))
        XCTAssertNil(HostInput.parse("[fe80::1]:17800"))
        XCTAssertNil(HostInput.parse(""))
    }

    /// A MagicDNS name is used only when every address it resolves to is a tailnet address.
    func testHostPick() {
        XCTAssertEqual(HostInput.pick(["fd7a:115c:a1e0::5", "100.101.102.103"]), "100.101.102.103")
        XCTAssertEqual(HostInput.pick(["fd7a:115c:a1e0::5"]), "fd7a:115c:a1e0::5")
        XCTAssertNil(HostInput.pick(["100.101.102.103", "203.0.113.9"]))
        XCTAssertNil(HostInput.pick([]))
    }

    func testResolveLocalhost() {
        let got = HostInput.resolve("localhost")
        XCTAssertTrue(got.contains("127.0.0.1") || got.contains("::1"), "\(got)")
        XCTAssertNil(HostInput.pick(got))
    }

    func testTailscaleUp() {
        typealias A = Interfaces.Addr
        XCTAssertTrue(Interfaces.tailscaleUp([A(name: "en0", address: "192.168.1.5"), A(name: "utun4", address: "100.101.1.2")]))
        XCTAssertTrue(Interfaces.tailscaleUp([A(name: "utun2", address: "fd7a:115c:a1e0::9")]))
        // Carrier-grade NAT uses 100.64/10 too: on the mobile-data or Wi-Fi interface it isn't Tailscale.
        XCTAssertFalse(Interfaces.tailscaleUp([A(name: "pdp_ip0", address: "100.72.3.4")]))
        XCTAssertFalse(Interfaces.tailscaleUp([A(name: "en0", address: "100.72.3.4")]))
        XCTAssertFalse(Interfaces.tailscaleUp([A(name: "utun0", address: "fe80::1"), A(name: "lo0", address: "127.0.0.1")]))
        XCTAssertFalse(Interfaces.tailscaleUp([]))
        // Reading the real interfaces works (whatever this machine has).
        XCTAssertFalse(Interfaces.current().isEmpty)
    }

    func testTailnetAddress() {
        typealias A = Interfaces.Addr
        let on = [A(name: "pdp_ip0", address: "100.72.3.4"), A(name: "utun4", address: "fd7a:115c:a1e0::9"), A(name: "utun4", address: "100.101.1.2")]
        XCTAssertEqual(Interfaces.tailnetAddress(on, last: "100.101.1.9"), "100.101.1.2")
        XCTAssertEqual(Interfaces.tailnetAddress([A(name: "en0", address: "192.168.1.5")], last: "100.101.1.2"), "100.101.1.2")
        XCTAssertNil(Interfaces.tailnetAddress([], last: nil))
    }
}
