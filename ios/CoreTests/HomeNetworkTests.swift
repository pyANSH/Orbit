// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// A transport that claims to check `pin` (the real one is Orbit/HomeNetwork.swift) and records what was sent.
final class FakePinned: PinnedHTTPTransport, @unchecked Sendable {
    let pin: String
    let inner: FakeTransport

    init(pin: String, _ answers: [Result<(Int, String), Error>]) {
        self.pin = pin
        inner = FakeTransport(answers)
    }

    func send(_ req: URLRequest) async throws -> (Int, Data) { try await inner.send(req) }
}

final class HomeNetworkTests: XCTestCase {
    static let pin = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
    static let other = "__________________________________________8"

    func testPinFormat() {
        XCTAssertTrue(Pin.isValid(Self.pin))
        XCTAssertTrue(Pin.isValid(Self.other))
        XCTAssertFalse(Pin.isValid(nil))
        XCTAssertFalse(Pin.isValid("abcdEFGH_-123"))
        XCTAssertFalse(Pin.isValid(String(Self.pin.dropLast()) + "="))
        XCTAssertEqual(Pin.encode(Data(count: 32)), Self.pin)
        XCTAssertEqual(Pin.encode(Data(repeating: 0xFF, count: 32)), Self.other)
        XCTAssertTrue(Pin.same(Self.pin, Self.pin))
        XCTAssertFalse(Pin.same(Self.pin, Self.other))
        XCTAssertFalse(Pin.same(Self.pin, ""))
    }

    func testPrivateAddresses() {
        for ip in ["10.0.0.5", "172.16.1.1", "172.31.255.1", "192.168.1.20", "fd00::1", "fe80::1", "[fd12::3]"] {
            XCTAssertTrue(Lan.isPrivateLiteral(ip), ip)
        }
        for ip in ["100.64.0.1", "172.32.0.1", "8.8.8.8", "192.169.0.1", "desk.local", "192.168.01.2", "fe80::1%en0", ""] {
            XCTAssertFalse(Lan.isPrivateLiteral(ip), ip)
        }
        XCTAssertEqual(Lan.privateIPs(["192.168.1.2", " 192.168.1.2", "8.8.8.8", "10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4"]),
                       ["192.168.1.2", "10.0.0.1", "10.0.0.2", "10.0.0.3"])
    }

    func testSameSubnet() {
        let nets = [Lan.Net(name: "en0", address: "192.168.1.34", netmask: "255.255.255.0")]
        XCTAssertTrue(Lan.sameSubnet("192.168.1.20", nets))
        XCTAssertFalse(Lan.sameSubnet("192.168.2.20", nets))
        XCTAssertFalse(Lan.sameSubnet("fd00::1", nets))
        XCTAssertFalse(Lan.sameSubnet("192.168.1.20", []))
        XCTAssertFalse(Lan.sameSubnet("192.168.1.20", [Lan.Net(name: "en0", address: "192.168.1.34", netmask: "0.0.0.0")]))
        XCTAssertEqual(Lan.reachable(["10.0.0.9", "192.168.1.20"], nets), ["192.168.1.20"])
        XCTAssertTrue(Lan.isHomeInterface("en0"))
        XCTAssertFalse(Lan.isHomeInterface("pdp_ip0"))
        XCTAssertFalse(Lan.isHomeInterface("utun3"))
        // Whatever this machine has: only private IPv4 networks on `en…` interfaces, each with a netmask.
        for n in Lan.currentNets() {
            XCTAssertTrue(Lan.isHomeInterface(n.name) && Lan.isPrivateLiteral(n.address) && Tailnet.ipv4(n.netmask) != nil, "\(n)")
        }
    }

    /// A PC without Tailscale: its code carries only the home network part (PROTOCOL 20.3).
    func testPairLinkHomeNetworkOnly() throws {
        let url = URL(string: "orbit://pair?v=3&id=0f1e2d3c4b5a6978&name=Desk&host=&port=17800&code=K7M2PQ9X&lan=192.168.1.20%2C10.0.0.4&lport=17801&pin=\(Self.pin)")!
        let link = try XCTUnwrap(PairLink(url: url))
        XCTAssertEqual(link.host, "")
        XCTAssertEqual(link.lanIPs, ["192.168.1.20", "10.0.0.4"])
        XCTAssertEqual(link.lanPort, 17801)
        XCTAssertEqual(link.pin, Self.pin)
        // Both: Tailscale address and the home network part.
        let both = try XCTUnwrap(PairLink(url: URL(string: "orbit://pair?v=3&id=x&host=100.64.0.1&code=C&lan=192.168.1.20&pin=\(Self.pin)")!))
        XCTAssertEqual(both.host, "100.64.0.1")
        XCTAssertEqual(both.lanPort, Lan.defaultPort)
        // Public addresses never count as the home network part.
        if case .failure(let p) = PairLink.parse(URL(string: "orbit://pair?v=3&id=x&host=&code=C&lan=8.8.8.8&lport=17801&pin=\(Self.pin)")!) {
            XCTAssertEqual(p, .noTailscale)
        } else {
            XCTFail("a public address was accepted")
        }
        if case .failure(let p) = PairLink.parse(URL(string: "orbit://pair?v=3&id=x&host=&code=C&lan=192.168.1.2&lport=0&pin=\(Self.pin)")!) {
            XCTAssertEqual(p, .incomplete)
        } else {
            XCTFail("port 0 was accepted")
        }
    }

    func testLinksMerge() {
        var l = LanLinks()
        XCTAssertFalse(l.usable)
        let on = ConnectInfo(lan: LanConnect(on: true, port: 17801, ips: ["192.168.1.20", "8.8.8.8"], pin: Self.pin))
        l = l.merge(on, trusted: false) // the first key is taken from either channel
        XCTAssertEqual(l, LanLinks(ips: ["192.168.1.20"], port: 17801, pin: Self.pin))
        XCTAssertTrue(l.usable)
        // A different key over the home network itself is not taken; over Tailscale it is.
        let changed = ConnectInfo(lan: LanConnect(on: true, port: 17802, ips: ["192.168.1.21"], pin: Self.other))
        XCTAssertEqual(l.merge(changed, trusted: false).pin, Self.pin)
        XCTAssertEqual(l.merge(changed, trusted: false).ips, ["192.168.1.21"])
        XCTAssertEqual(l.merge(changed, trusted: true).pin, Self.other)
        // Off on the PC: addresses dropped, key kept; no connect at all: unchanged.
        let off = l.merge(ConnectInfo(lan: nil), trusted: true)
        XCTAssertEqual(off, LanLinks(ips: [], port: nil, pin: Self.pin))
        XCTAssertFalse(off.usable)
        XCTAssertEqual(l.merge(nil, trusted: true), l)
        // From a scanned code.
        var link = PairLink(id: "x", name: "Desk", host: "", port: 17800, code: "C")
        link.lanIPs = ["10.0.0.4"]; link.lanPort = 17805; link.pin = Self.other
        XCTAssertEqual(l.merge(link), LanLinks(ips: ["10.0.0.4"], port: 17805, pin: Self.other))
        XCTAssertEqual(l.merge(PairLink(id: "x", name: "Desk", host: "100.64.0.1", port: 17800, code: "C")), l)
    }

    func testStatusConnectDecodes() throws {
        let json = #"{"id":"a","name":"Desk","connect":{"lan":{"on":true,"port":17801,"ips":["192.168.1.20"],"pin":"\#(Self.pin)"},"bt":{"on":false,"state":"off"}},"future":1}"#
        let s = try JSONDecoder().decode(StatusConnect.self, from: Data(json.utf8))
        XCTAssertEqual(s.connect?.lan?.ips, ["192.168.1.20"])
        XCTAssertNil(try JSONDecoder().decode(StatusConnect.self, from: Data(#"{"id":"a"}"#.utf8)).connect)
    }

    func homeClient(_ t: HTTPTransport, pin: String = HomeNetworkTests.pin, host: String = "192.168.1.20") -> AgentClient {
        var c = AgentClient(host: host, port: 17801, token: "tok", name: "Desk")
        c.pin = pin
        c.transport = t
        c.tailscaleUp = { false } // the home network doesn't need Tailscale
        return c
    }

    func testHomeNetworkRequest() async throws {
        let t = FakePinned(pin: Self.pin, [.success((200, #"{"devices":[]}"#))])
        _ = try await homeClient(t).devices()
        let req = try XCTUnwrap(t.inner.sent.first)
        XCTAssertEqual(req.url?.absoluteString, "https://192.168.1.20:17801/api/devices")
        XCTAssertEqual(req.value(forHTTPHeaderField: "Authorization"), "Bearer tok")
        XCTAssertEqual(homeClient(t, host: "fd00::5").url("/api/ping")?.absoluteString, "https://[fd00::5]:17801/api/ping")
    }

    /// The token never leaves without a transport that checks the PC's pinned key, or to a public address.
    func testHomeNetworkNeverSendsUnpinned() async {
        let plain = FakeTransport([])
        let wrong = FakePinned(pin: Self.other, [])
        let public_ = FakePinned(pin: Self.pin, [])
        for c in [homeClient(plain), homeClient(wrong), homeClient(public_, host: "8.8.8.8"), homeClient(public_, host: "100.64.0.1"),
                  homeClient(FakePinned(pin: "short", []), pin: "short")] {
            do {
                _ = try await c.devices()
                XCTFail("expected an error")
            } catch let e as APIError {
                XCTAssertEqual(e.kind, .badAddress)
            } catch {
                XCTFail("unexpected \(error)")
            }
        }
        XCTAssertEqual(plain.count + wrong.inner.count + public_.inner.count, 0)
    }

    // MARK: HOMEFIRST

    /// The Home network switch is on for fresh installs and updates that never touched it; an Off is kept.
    func testHomeNetworkSwitchDefaultsOn() {
        XCTAssertTrue(Lan.switchOn(stored: nil))
        XCTAssertTrue(Lan.switchOn(stored: true))
        XCTAssertFalse(Lan.switchOn(stored: false))
    }

    /// At home the home network goes first; with Tailscale able to answer too, both are asked at once.
    func testTransportOrder() {
        XCTAssertEqual(Lan.order(home: false, tailscale: true, answeredHome: false), .tailscaleFirst)
        XCTAssertEqual(Lan.order(home: false, tailscale: false, answeredHome: false), .tailscaleFirst) // nothing else to try
        XCTAssertEqual(Lan.order(home: true, tailscale: false, answeredHome: false), .homeFirst)
        XCTAssertEqual(Lan.order(home: true, tailscale: true, answeredHome: true), .homeFirst)
        XCTAssertEqual(Lan.order(home: true, tailscale: true, answeredHome: false), .race)
    }

    /// The one "has Tailscale" rule, and its words: never "required" or "missing".
    func testAwayFromHome() {
        XCTAssertTrue(Away.available(tailscaleUp: true))
        XCTAssertFalse(Away.available(tailscaleUp: false))
        XCTAssertEqual(Away.rowText(available: true), "On · through Tailscale")
        XCTAssertEqual(Away.rowText(available: false), "Off · Add Tailscale to use Orbithread anywhere")
        XCTAssertEqual(Away.notHomeText("Desk"), "Desk is not at home. Works at home. Add Tailscale to reach it from anywhere.")
        for t in [Away.rowText(available: false), Away.notHomeText("Desk"), AgentClient.tailscaleOffText] {
            XCTAssertFalse(t.localizedCaseInsensitiveContains("required") || t.localizedCaseInsensitiveContains("isn't connected"), t)
        }
    }

    /// Files, the screen stream and the microphone go over the home network with Tailscale down, like every other
    /// request (the guards that refused them are gone); a Tailscale client still sends nothing without Tailscale.
    func testFilesScreenAndMicWorkAtHomeWithoutTailscale() async throws {
        let t = FakePinned(pin: Self.pin, [.success((200, "file bytes"))])
        let c = homeClient(t)
        let data = try await c.raw("GET", "/api/files/a.txt")
        XCTAssertEqual(String(decoding: data, as: UTF8.self), "file bytes")
        XCTAssertEqual(t.inner.sent.first?.url?.absoluteString, "https://192.168.1.20:17801/api/files/a.txt")
        let stream = try c.streamRequest("/api/screen/x/video", from: "iPhone", accept: "application/x-orbit-video")
        XCTAssertEqual(stream.url?.host, "192.168.1.20")
        XCTAssertEqual(stream.value(forHTTPHeaderField: "Authorization"), "Bearer tok")
        XCTAssertNoThrow(try c.micUploadRequest(stream: "s1"))
        // An unpinned client is still refused before anything is built.
        XCTAssertThrowsError(try homeClient(FakeTransport([])).streamRequest("/x", from: "iPhone", accept: "a"))
        var ts = AgentClient(host: "100.64.0.7", port: 17800, token: "tok", name: "Desk")
        ts.tailscaleUp = { false }
        XCTAssertThrowsError(try ts.micUploadRequest(stream: "s1")) { e in
            XCTAssertEqual((e as? APIError)?.kind, .tailscaleOff)
        }
    }

    func testHomeNetworkErrorTexts() {
        let key = AgentClient.lanText(URLError(.cancelled), kind: .unreachable, pc: "Desk")
        XCTAssertTrue(key.contains("key"), key)
        XCTAssertFalse(AgentClient.lanText(URLError(.timedOut), kind: .unreachable, pc: "Desk").contains("Tailscale"))
    }
}
