// SPDX-License-Identifier: GPL-3.0-or-later
import CryptoKit
import Foundation
import Security
import SwiftUI

/// The home network link (docs/PROTOCOL.md 20.1, 20.4): the "Home network" switch (on by default, HOMEFIRST), what this iPhone
/// knows about each paired PC's home network address and key, and which PCs answered there lately. The rules are in
/// Core/Lan.swift; why the iPhone trusts the pinned key alone (no Wi-Fi names, no broadcast discovery) is written there.
@MainActor
final class HomeNetwork: ObservableObject {
    /// A PC that answered on the home network is asked there first for this long (PROTOCOL 20.4).
    static let rememberFor: TimeInterval = 60
    /// How often a PC's `connect` (its home network addresses and key) is read again.
    static let statusEvery: TimeInterval = 120

    static let warning = "Encrypted and paired-only: Orbithread sends nothing until the PC proves the key it showed at pairing. Never forward its port on your router."

    @Published var enabled: Bool {
        didSet { defaults.set(enabled, forKey: "lanEnabled") }
    }
    @Published private(set) var links: [String: LanLinks] = [:]
    /// agentId → until when requests go to the home network first.
    @Published private(set) var answered: [String: Date] = [:]
    private var statusAt: [String: Date] = [:]
    private let defaults = UserDefaults.standard

    init() {
        enabled = Lan.switchOn(stored: defaults.object(forKey: "lanEnabled") as? Bool)
        if let d = defaults.data(forKey: "lanLinks"), let l = try? JSONDecoder().decode([String: LanLinks].self, from: d) {
            links = l
        }
    }

    private func save() {
        defaults.set(try? JSONEncoder().encode(links), forKey: "lanLinks")
    }

    /// The PC answered on the home network within the last minute.
    func preferred(_ agentId: String, now: Date = Date()) -> Bool {
        (answered[agentId] ?? .distantPast) > now
    }

    func remember(_ agentId: String, overHome: Bool, now: Date = Date()) {
        if overHome { answered[agentId] = now.addingTimeInterval(Self.rememberFor) } else { answered[agentId] = nil }
    }

    /// Time to read this PC's `connect` again.
    func statusDue(_ agentId: String, now: Date = Date()) -> Bool {
        now.timeIntervalSince(statusAt[agentId] ?? .distantPast) >= Self.statusEvery
    }

    /// A status' `connect`: `trusted` only when it came over Tailscale (a new key is accepted only then).
    func learn(_ agentId: String, _ c: ConnectInfo?, trusted: Bool, now: Date = Date()) {
        statusAt[agentId] = now
        let next = (links[agentId] ?? LanLinks()).merge(c, trusted: trusted)
        if next != links[agentId] {
            links[agentId] = next
            save()
        }
    }

    /// The home network part of a scanned pairing code (trusted: scanned at the PC).
    func learn(_ agentId: String, from link: PairLink) {
        guard link.pin != nil else { return }
        links[agentId] = (links[agentId] ?? LanLinks()).merge(link)
        save()
    }

    func forget(_ agentId: String) {
        links[agentId] = nil
        answered[agentId] = nil
        statusAt[agentId] = nil
        save()
    }

    /// The PC has a home network address and key on record.
    func known(_ agentId: String) -> Bool { links[agentId]?.usable ?? false }

    /// A client for the PC's home network address, when the switch is on, its key is known and this iPhone is on a
    /// network with one of its addresses; nil otherwise.
    func client(for a: PairedAgent, token: String?, nets: [Lan.Net] = Lan.currentNets()) -> AgentClient? {
        guard enabled, let l = links[a.id], l.usable, let pin = l.pin, let port = l.port,
              let ip = Lan.reachable(l.ips, nets).first else { return nil }
        return Self.client(ip: ip, port: port, pin: pin, token: token, name: a.name)
    }

    static func client(ip: String, port: Int, pin: String, token: String?, name: String) -> AgentClient {
        var c = AgentClient(host: ip, port: port, token: token, name: name)
        c.pin = pin
        c.transport = PinnedTransport(pin: pin)
        return c
    }
}

/// HTTPS to one PC's home network address: TLS 1.3 only, and the handshake finishes only when the PC's certificate
/// has the pin stored at pairing (no CA, no host name, PROTOCOL 20.1). The bearer token is inside the request, which
/// URLSession writes only after the handshake, so it never reaches a device without that key.
struct PinnedTransport: PinnedHTTPTransport {
    let pin: String

    func send(_ req: URLRequest) async throws -> (Int, Data) {
        let (data, resp) = try await PinnedSessions.shared.session(for: pin).data(for: req)
        return ((resp as? HTTPURLResponse)?.statusCode ?? 0, data)
    }
}

/// One URLSession per pin (each PC has its own key), kept for the app's life.
final class PinnedSessions: @unchecked Sendable {
    static let shared = PinnedSessions()
    private let lock = NSLock()
    private var sessions: [String: URLSession] = [:]

    func session(for pin: String) -> URLSession {
        lock.lock()
        defer { lock.unlock() }
        if let s = sessions[pin] { return s }
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = 8
        c.timeoutIntervalForResource = 20
        c.waitsForConnectivity = false
        c.httpShouldSetCookies = false
        c.urlCache = nil
        c.tlsMinimumSupportedProtocolVersion = .TLSv13
        let s = URLSession(configuration: c, delegate: PinCheck(pin: pin), delegateQueue: nil)
        sessions[pin] = s
        return s
    }
}

/// Accepts exactly the server certificate whose pin is `pin`, and refuses every redirect (like NoRedirects).
final class PinCheck: NSObject, URLSessionTaskDelegate {
    let pin: String

    init(pin: String) { self.pin = pin }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        Self.answer(challenge, pin: pin, completionHandler: completionHandler)
    }

    /// The pinned-key answer to a TLS challenge, for every session that may carry a home network request (the
    /// stream reader and the microphone upload too). `pin` nil: a Tailscale request, the system's own handling.
    static func answer(_ challenge: URLAuthenticationChallenge, pin: String?,
                       completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        guard let pin else {
            completionHandler(.performDefaultHandling, nil)
            return
        }
        let space = challenge.protectionSpace
        switch space.authenticationMethod {
        case NSURLAuthenticationMethodServerTrust:
            guard let trust = space.serverTrust, let got = Self.leafPin(trust), Pin.same(got, pin) else {
                completionHandler(.cancelAuthenticationChallenge, nil)
                return
            }
            completionHandler(.useCredential, URLCredential(trust: trust))
        case NSURLAuthenticationMethodClientCertificate:
            // The PC asks for a client certificate but never requires one from a phone (only PCs send theirs).
            // Default handling goes on without a certificate.
            completionHandler(.performDefaultHandling, nil)
        default:
            completionHandler(.cancelAuthenticationChallenge, nil)
        }
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }

    /// The pin of the certificate the server showed first (its own).
    static func leafPin(_ trust: SecTrust) -> String? {
        guard let chain = SecTrustCopyCertificateChain(trust) as? [SecCertificate], let leaf = chain.first else { return nil }
        let der = SecCertificateCopyData(leaf) as Data
        return Pin.encode(Data(SHA256.hash(data: der)))
    }
}

/// Settings → Home network: the switch, its warning, and each paired PC's state.
struct HomeNetworkSection: View {
    @EnvironmentObject var store: Store
    @ObservedObject var home: HomeNetwork

    var body: some View {
        Section {
            Toggle(isOn: $home.enabled) {
                Label("Home network", systemImage: "wifi")
            }
            .onChange(of: home.enabled) { _, on in
                // Home shows the change at once, and a PC is tried there now rather than on the next turn.
                store.objectWillChange.send()
                if on { Task { await store.refresh(force: true) } }
            }
            if home.enabled {
                ForEach(store.agents) { a in
                    LabeledContent(a.name, value: state(a))
                        .font(.footnote)
                }
            }
            // HOMEFIRST: the one place that says what Tailscale adds.
            VStack(alignment: .leading, spacing: 4) {
                LabeledContent("Away from home", value: Away.rowText(available: Away.available(tailscaleUp: store.tailscaleUp)))
                if !Away.available(tailscaleUp: store.tailscaleUp) {
                    Text(Away.how).font(.footnote).foregroundStyle(.secondary)
                    Link("Get Tailscale", destination: PermissionsView.tailscaleURL).font(.footnote.weight(.semibold))
                }
            }
        } header: {
            Text("Connections")
        } footer: {
            Text("Home network reaches your PCs over your Wi-Fi, first when you're at home. \(HomeNetwork.warning)")
        }
    }

    @MainActor private func state(_ a: PairedAgent) -> String {
        if home.preferred(a.id) { return "In use" }
        guard home.known(a.id) else { return "Scan \(a.name)'s code again on your Wi-Fi" }
        let ips = home.links[a.id]?.ips ?? []
        return Lan.reachable(ips, Lan.currentNets()).isEmpty ? "Not on this network" : "Ready"
    }
}
