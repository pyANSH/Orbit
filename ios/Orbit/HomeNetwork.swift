// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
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

    /// `ip`: the home network address it answered on.
    func remember(_ agentId: String, overHome: Bool, ip: String? = nil, now: Date = Date()) {
        if overHome, let ip, links[agentId] != nil, links[agentId]?.good != ip {
            links[agentId]?.good = ip
            save()
        }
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

    /// Clients for the PC's home network addresses (the one it last answered on first), when the switch is on, its key
    /// is known and this iPhone is on a network with one of them; none otherwise.
    func clients(for a: PairedAgent, token: String?, nets: [Lan.Net] = Lan.currentNets()) -> [AgentClient] {
        PCRoute.homes(a, token: token, links: enabled ? links[a.id] : nil, nets: nets)
    }

    static func client(ip: String, port: Int, pin: String, token: String?, name: String) -> AgentClient {
        PCRoute.home(ip: ip, port: port, pin: pin, token: token, name: name)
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
            .onChange(of: home.enabled) { _, _ in
                // Home shows the change at once, and a PC is tried there now rather than on the next turn.
                store.objectWillChange.send()
                Task { await store.refresh(force: true) } // off: what only it reached isn't shown as online any more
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
