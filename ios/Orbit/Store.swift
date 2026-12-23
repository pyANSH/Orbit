// SPDX-License-Identifier: GPL-3.0-or-later
import CryptoKit
import Foundation
import Security
import SwiftUI
import UIKit

/// Device tokens, one per paired agent, in the Keychain (this device only, after first unlock).
enum TokenStore {
    private static let service = "dev.orbit.ios.token"

    /// Stores the token; false when the Keychain refused it (the pairing is then not kept).
    static func set(_ token: String, for agentId: String) -> Bool {
        delete(agentId)
        let q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: agentId,
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
            kSecValueData as String: Data(token.utf8),
        ]
        return SecItemAdd(q as CFDictionary, nil) == errSecSuccess
    }

    static func get(_ agentId: String) -> String? {
        let q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: agentId,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data else { return nil }
        return String(data: d, encoding: .utf8)
    }

    static func delete(_ agentId: String) {
        let q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: agentId,
        ]
        SecItemDelete(q as CFDictionary)
    }
}

/// A scene with the paired PC that listed it (the one asked to run it).
struct SceneItem: Identifiable, Hashable {
    var scene: SceneInfo
    var agentId: String
    var id: String { scene.id }
}

/// An AI agent's message with the paired PC that owns it (ids are only unique per PC).
struct AgentItem: Identifiable, Hashable, Codable {
    var msg: AgentMsg
    var agentId: String
    var agentName: String
    var id: String { agentId + "/" + msg.id }
}

/// App state: paired agents, the merged device list, scenes, agent messages and what PCs sent this iPhone.
@MainActor
final class Store: ObservableObject {
    @Published private(set) var agents: [PairedAgent] = []
    @Published private(set) var devices: [Device] = []
    @Published private(set) var lastError: String?
    @Published private(set) var refreshing = false
    @Published private(set) var tailscaleUp = true
    @Published private(set) var health = AgentHealth()
    @Published private(set) var scenes: [SceneItem] = []
    @Published private(set) var agentItems: [AgentItem] = []
    /// Turn Orbit off (OrbitPower.swift): mirrors OrbitOff, read at start.
    @Published var orbitOff = false
    @Published private(set) var inbox = InboxState()
    @Published var toast: String?
    @Published var pendingLink: PairLink?
    @Published var busy: Set<String> = [] // "<deviceId>/<action>"
    /// The home network link (PROTOCOL 20.1): its switch, each PC's address and key, where PCs answered.
    let home = HomeNetwork()
    /// The first page (permissions and privacy) has been seen.
    @Published var welcomeDone: Bool {
        didSet { defaults.set(welcomeDone, forKey: "welcomeDone") }
    }

    /// Paired PCs that didn't answer the last time they were asked, and what that try ended with.
    @Published private(set) var unreached: [String: String] = [:]
    /// PCs that answer but don't let this iPhone read agent messages, and what they said.
    @Published private(set) var agentsRefused: [String: String] = [:]
    /// The device list is current: some PC was asked in the last minute. Until then Home says it is checking.
    @Published private(set) var checked = false
    private var checkedAt = Date.distantPast
    /// PC id → when it last answered (seconds since 1970).
    private var seenAt: [String: Double] = [:]
    /// An agent is calling and Orbit is open: AgentRingView. Its question, and the rings already heard.
    @Published var agentRing: AgentItem?
    private var rung = AgentCalls.Rung()

    /// Which paired agent listed each device (the one asked to run its actions).
    private var via: [String: String] = [:]
    private var agentMsgsAt = Date.distantPast
    private var acks = AckLog()
    private let defaults = UserDefaults.standard

    /// This iPhone's Orbit id, generated once: "ios-" + 16 hex.
    let phoneId: String

    init() {
        // Turn Orbit off and Features live in the App Group, so the widgets and extensions read the same switches.
        OrbitOff.store = AppGroup.defaults ?? .standard
        orbitOff = OrbitOff.isOff
        if let id = defaults.string(forKey: "phoneId") {
            phoneId = id
        } else {
            phoneId = "ios-" + IDs.hex(8)
            defaults.set(phoneId, forKey: "phoneId")
        }
        welcomeDone = defaults.bool(forKey: "welcomeDone")
        if let d = defaults.data(forKey: "agents"), let a = try? JSONDecoder().decode([PairedAgent].self, from: d) {
            agents = a
        }
        if let d = defaults.data(forKey: "devicesCache"), let c = try? JSONDecoder().decode([Device].self, from: d) {
            devices = c
        }
        via = defaults.dictionary(forKey: "devicesVia") as? [String: String] ?? [:]
        seenAt = defaults.dictionary(forKey: "seenAt") as? [String: Double] ?? [:]
        if let d = defaults.data(forKey: "agentItems"), let i = try? JSONDecoder().decode([AgentItem].self, from: d) {
            agentItems = i
        }
        if let d = defaults.data(forKey: "health"), let h = try? JSONDecoder().decode(AgentHealth.self, from: d) {
            health = h
        }
        UIDevice.current.isBatteryMonitoringEnabled = true
        defaults.removeObject(forKey: "settingsAdvanced") // Settings' Simple / Advanced view is gone
    }

    var phoneName: String { UIDevice.current.name }

    /// The version and build number from the app bundle (MARKETING_VERSION / CURRENT_PROJECT_VERSION in project.yml).
    static var version: String {
        let v = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "?"
        let b = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "?"
        return "\(v) (\(b))"
    }

    private func save() {
        defaults.set(try? JSONEncoder().encode(agents), forKey: "agents")
        defaults.set(try? JSONEncoder().encode(health), forKey: "health")
    }

    /// The client for a paired PC: over the home network when it answered there in the last minute, when Tailscale
    /// is off or when it was paired without Tailscale (and the home network can reach it now); else over Tailscale.
    func client(_ a: PairedAgent) -> AgentClient {
        if home.preferred(a.id) || !tailscaleUp || !Tailnet.isTailnet(a.host), let c = homeClient(a) { return c }
        return tailscaleClient(a)
    }

    func tailscaleClient(_ a: PairedAgent) -> AgentClient {
        AgentClient(host: a.host, port: a.port, token: TokenStore.get(a.id), name: a.name)
    }

    func homeClient(_ a: PairedAgent) -> AgentClient? {
        home.client(for: a, token: TokenStore.get(a.id))
    }

    func agent(_ id: String) -> PairedAgent? { agents.first { $0.id == id } }

    /// PCs that removed this iPhone and must be paired again.
    var needsPair: [PairedAgent] { agents.filter { health.needsPair.contains($0.id) } }

    func checkTailscale() {
        tailscaleUp = Interfaces.tailscaleUp()
    }

    // MARK: pairing

    /// Manual entry: ask the PC who it is, then show the same confirmation as a scanned link.
    func lookup(host: String, code: String) async throws -> PairLink {
        guard let input = HostInput.parse(host) else {
            throw APIError(message: "Type the PC's Tailscale address (100.x.y.z) or its Tailscale name.", kind: .badAddress)
        }
        var h = input.host
        if input.isName {
            let addrs = await Task.detached { HostInput.resolve(input.host) }.value
            guard !addrs.isEmpty else {
                throw APIError(message: "\(input.host) wasn't found. Check that Tailscale is connected on this iPhone.", kind: .badAddress)
            }
            guard let ip = HostInput.pick(addrs) else {
                throw APIError(message: "\(input.host) isn't a device in your Tailscale network.", kind: .badAddress)
            }
            h = ip
        }
        let ping = try await AgentClient(host: h, port: input.port).ping()
        guard ping.app == "orbit", PairLink.validID(ping.id) else {
            throw APIError(message: "That address isn't running Orbithread.", kind: .badAnswer)
        }
        return PairLink(id: ping.id, name: ping.name ?? ping.id, host: h, port: input.port,
                        code: code.trimmingCharacters(in: .whitespaces))
    }

    /// Redeems the code at the PC: over Tailscale when the link has a tailnet address, else (or when Tailscale can't
    /// reach it) over the home network, TLS pinned to the key in the link (PROTOCOL 20.3), so the code and the
    /// answer's token never go to another device.
    func pair(_ link: PairLink) async throws {
        let req = PairRequest(code: link.code, id: phoneId, name: phoneName, kind: "phone", os: "ios")
        var res: PairResponse?
        var overHome = false
        var failure: Error?
        if Tailnet.isTailnet(link.host) {
            do {
                res = try await AgentClient(host: link.host, port: link.port, name: link.name).pair(req)
            } catch {
                // The PC answered (wrong code, refused): don't try it again another way.
                if let e = error as? APIError, e.status != nil { throw e }
                failure = error
            }
        }
        if res == nil, let pin = link.pin, let lport = link.lanPort {
            let ips = Lan.reachable(link.lanIPs, Lan.currentNets())
            if ips.isEmpty && failure == nil {
                failure = APIError(message: "Connect this iPhone to the same Wi-Fi as \(link.name), then scan the code again.", kind: .unreachable)
            }
            for ip in ips where res == nil {
                do {
                    res = try await HomeNetwork.client(ip: ip, port: lport, pin: pin, token: nil, name: link.name).pair(req)
                    overHome = true
                } catch {
                    if let e = error as? APIError, e.status != nil { throw e }
                    failure = error
                }
            }
        }
        guard let res else {
            throw failure ?? APIError(message: PairLink.explain(.noTailscale), kind: .badAddress)
        }
        guard res.agentId == link.id else {
            throw APIError(message: "\(link.name) answered as a different device. Show a new code on the PC.", kind: .badAnswer)
        }
        guard PairLink.validID(res.agentId), TokenStore.set(res.token, for: res.agentId) else {
            throw APIError(message: "This iPhone couldn't save the pairing. Try again.", kind: .badAnswer)
        }
        // A code without a Tailscale address (home network pairing) keeps the Tailscale address already known.
        let old = agent(res.agentId)
        let keep = link.host.isEmpty ? old.flatMap { Tailnet.isTailnet($0.host) ? $0 : nil } : nil
        let a = PairedAgent(id: res.agentId, name: res.agentName, host: keep?.host ?? link.host, port: keep?.port ?? link.port)
        agents.removeAll { $0.id == a.id }
        agents.append(a)
        health.paired(a.id)
        home.learn(a.id, from: link)
        // Paired over the home network without a Tailscale address: that is the only way to reach it, so turn it on.
        let homeOn = overHome && !Tailnet.isTailnet(a.host) && !home.enabled
        if homeOn { home.enabled = true }
        if overHome { home.remember(a.id, overHome: true) }
        save()
        PushCenter.shared.paired()
        toast = homeOn ? "Paired with \(a.name) · Home network turned on" : "Paired with \(a.name)"
        await refresh(force: true)
    }

    func unpair(_ a: PairedAgent) {
        // While the token is still here: the PC forgets where to push, the relay forgets the pair's address.
        PushCenter.shared.forget(a, client: client(a))
        TokenStore.delete(a.id)
        agents.removeAll { $0.id == a.id }
        devices.removeAll { via[$0.id] == a.id || $0.id == a.id }
        scenes.removeAll { $0.agentId == a.id }
        agentItems.removeAll { $0.agentId == a.id }
        health.forget(a.id)
        home.forget(a.id)
        unreached[a.id] = nil
        agentsRefused[a.id] = nil
        seenAt[a.id] = nil
        if agentRing?.agentId == a.id { agentRing = nil }
        saveDevices()
        saveAgentItems()
        save()
    }

    private func saveDevices() {
        defaults.set(try? JSONEncoder().encode(devices), forKey: "devicesCache")
        defaults.set(via, forKey: "devicesVia")
        defaults.set(seenAt, forKey: "seenAt")
    }

    /// The newest messages stay for the next start, so a question is there before the first PC answers.
    private func saveAgentItems() {
        defaults.set(try? JSONEncoder().encode(Array(agentItems.prefix(50))), forKey: "agentItems")
    }

    /// Why this iPhone can't use PC `d` right now (DevicePage); nil when it can.
    func whyNot(_ d: Device) -> String? {
        guard isPaired(d) else { return nil }
        let seen = seenAt[d.id].map { Date(timeIntervalSince1970: $0).formatted(.relative(presentation: .named)) }
        return Reach.why(d.name, failed: unreached[d.id], online: d.isOnline, needsPair: health.needsPair.contains(d.id), seen: seen)
    }

    // MARK: sync (docs/PROTOCOL.md 8)

    private struct Fetched {
        var agent: PairedAgent
        var devices: Result<[Device], Error>
        var msgs: [Msg] = []
        var scenes: [SceneInfo]?
        var agentMsgs: [AgentMsg]?
        /// The PC refused this iPhone its agent messages.
        var agentRefused: String?
        /// The devices came over the home network (nil: no step answered).
        var overHome: Bool?
        /// The PC's `connect` (PROTOCOL 20.3) and whether it was asked for this time.
        var connect: ConnectInfo?
        var statusRead = false
    }

    /// force: a pull to refresh or a new pairing — PCs that answered 429 are asked again and agent messages are
    /// read now, not on their turn. now: the same without asking the 429 PCs (Orbit was just opened). Both wait for a
    /// refresh that is still running, which may be stuck on a network this iPhone has left, instead of giving up.
    func refresh(force: Bool = false, now urgent: Bool = false) async {
        if OrbitOff.isOff { return } // Turn Orbit off: nothing is fetched or reported
        checkTailscale()
        guard !agents.isEmpty else { return }
        while refreshing {
            guard force || urgent else { return }
            try? await Task.sleep(nanoseconds: 100_000_000)
            if Task.isCancelled { return }
        }
        // HOMEFIRST: a refresh stops only when neither way can be tried (the Home network switch turned off and no
        // Tailscale); it never stops because Tailscale is down while the home network is on.
        guard tailscaleUp || home.enabled else {
            lastError = "Home network is off. Turn it on in Settings → Connections to reach your PCs on your Wi-Fi."
            return
        }
        refreshing = true
        defer { refreshing = false }
        if force { health.clearBackoff() }
        let now = Date()
        if now.timeIntervalSince(checkedAt) > 60 { checked = false }
        // Every turn while a question waits, so an answer given elsewhere closes it here.
        let wantAgentMsgs = force || urgent || openQuestions > 0 || now.timeIntervalSince(agentMsgsAt) >= 30
        if wantAgentMsgs { agentMsgsAt = now }
        let rep = currentReport()
        let paired = agents.filter { health.shouldAsk($0.id, now: now) }
        var results: [Fetched] = []
        await withTaskGroup(of: Fetched.self) { g in
            for a in paired {
                // HOMEFIRST (PROTOCOL 20.4, Lan.order): at home the home network first; while Tailscale could answer
                // too and the home network hasn't lately, both are asked at once and the first answer wins; away,
                // Tailscale.
                let ts = Tailnet.isTailnet(a.host) ? tailscaleClient(a) : nil
                let lan = homeClient(a)
                let order = Lan.order(home: lan != nil, tailscale: ts != nil && tailscaleUp, answeredHome: home.preferred(a.id))
                let steps = (order == .tailscaleFirst ? [ts, lan] : [lan, ts]).compactMap { $0 }
                let race = order == .race && steps.count == 2
                let noRoute = APIError(message: home.enabled ? Away.notHomeText(a.name)
                                       : "Turn on Home network in Settings → Connections to reach \(a.name).", kind: .unreachable)
                let wantStatus = home.statusDue(a.id, now: now)
                g.addTask {
                    var f = Fetched(agent: a, devices: .failure(noRoute))
                    var shown: Error?
                    var c = steps.first ?? AgentClient(host: a.host, port: a.port)
                    if race {
                        let (won, failed) = await Self.firstAnswer(steps, rep)
                        if let won {
                            c = won.0
                            switch won.1 {
                            case .success(let list):
                                f.devices = .success(list)
                                f.overHome = c.pin != nil
                            case .failure(let e):
                                shown = e
                            }
                        } else {
                            // Neither answered: Tailscale's failure is the one shown (it is on: that's why it raced).
                            shown = failed.first { $0.0.pin == nil }?.1 ?? failed.first?.1
                        }
                    }
                    for step in steps where !race {
                        c = step
                        try? await c.report(rep)
                        do {
                            f.devices = .success(try await c.devices().devices)
                            f.overHome = c.pin != nil
                            shown = nil
                            break
                        } catch {
                            // The PC answered (refused, unpaired): that is the answer, whichever way it came.
                            if let e = error as? APIError, e.status != nil { shown = e; break }
                            // Otherwise Tailscale's failure is the one shown when it was tried and is on (PROTOCOL 20.4).
                            let tsOn = c.pin == nil && (error as? APIError)?.kind != .tailscaleOff
                            if shown == nil || tsOn || (shown as? APIError)?.kind == .tailscaleOff { shown = error }
                        }
                    }
                    if let shown { f.devices = .failure(shown) }
                    guard case .success = f.devices else { return f }
                    if wantStatus {
                        f.statusRead = true
                        f.connect = (try? await c.connectInfo())?.connect
                    }
                    // Optional parts: a PC that denies this iPhone "scenes" or "notify" just has none.
                    f.msgs = (try? await c.inbox()) ?? []
                    f.scenes = try? await c.scenes()
                    if wantAgentMsgs {
                        do { f.agentMsgs = try await c.agentMessages().messages } catch {
                            if (error as? APIError)?.status == 403 { f.agentRefused = error.localizedDescription }
                        }
                    }
                    return f
                }
            }
            for await r in g { results.append(r) }
        }
        // Orbit left the screen while it asked: what failed says nothing about the PCs.
        if Task.isCancelled { results.removeAll { if case .failure = $0.devices { return true } else { return false } } }
        merge(results, now: now)
    }

    /// HOMEFIRST: asks both clients at once (report, then devices: both harmless twice) and returns the first that
    /// the PC answered on (a list, or an HTTP error, which is the PC's answer), the other one cancelled; when neither
    /// answered, nil and every failure.
    private nonisolated static func firstAnswer(_ steps: [AgentClient], _ rep: Report) async
        -> ((AgentClient, Result<[Device], Error>)?, [(AgentClient, Error)]) {
        await withTaskGroup(of: (AgentClient, Result<[Device], Error>).self,
                            returning: ((AgentClient, Result<[Device], Error>)?, [(AgentClient, Error)]).self) { g in
            for c in steps {
                g.addTask {
                    try? await c.report(rep)
                    do { return (c, .success(try await c.devices().devices)) } catch { return (c, .failure(error)) }
                }
            }
            var failed: [(AgentClient, Error)] = []
            for await r in g {
                if answered(r.1) {
                    g.cancelAll()
                    return (r, [])
                }
                if case .failure(let e) = r.1 { failed.append((r.0, e)) }
            }
            return (nil, failed)
        }
    }

    /// The PC answered: a device list, or an HTTP status.
    private nonisolated static func answered(_ r: Result<[Device], Error>) -> Bool {
        switch r {
        case .success: return true
        case .failure(let e): return (e as? APIError)?.status != nil
        }
    }

    private func merge(_ results: [Fetched], now: Date) {
        var byId: [String: Device] = [:]
        var order: [String] = []
        var newVia: [String: String] = [:]
        var errors: [String] = []
        var answered = Set<String>()
        var silent = health.needsPair
        var sceneList: [SceneItem] = []
        var items = agentItems
        // Paired agents in pairing order, so the first PC's view wins ties.
        let ranked = results.sorted { a, b in
            (agents.firstIndex(of: a.agent) ?? 0) < (agents.firstIndex(of: b.agent) ?? 0)
        }
        for f in ranked {
            let agent = f.agent
            switch f.devices {
            case .failure(let e):
                health.record(agent.id, e, now: now)
                // An HTTP error is an answer: the PC is there.
                if (e as? APIError)?.status == nil || health.needsPair.contains(agent.id) {
                    silent.insert(agent.id)
                    unreached[agent.id] = e.localizedDescription
                }
                if !health.needsPair.contains(agent.id) { errors.append(e.localizedDescription) }
            case .success(let list):
                health.record(agent.id, nil, now: now)
                answered.insert(agent.id)
                unreached[agent.id] = nil
                seenAt[agent.id] = now.timeIntervalSince1970
                if let overHome = f.overHome { home.remember(agent.id, overHome: overHome, now: now) }
                // Only a status over Tailscale may change the PC's key; over the home network only its addresses.
                if f.statusRead { home.learn(agent.id, f.connect, trusted: f.overHome == false, now: now) }
                for d in list where d.id != phoneId && !(d.hidden ?? false) {
                    if let old = byId[d.id] {
                        // An agent describes itself best; otherwise prefer the copy that is online.
                        if d.id == agent.id || (!old.isOnline && d.isOnline) { byId[d.id] = d; newVia[d.id] = agent.id }
                    } else {
                        byId[d.id] = d; order.append(d.id); newVia[d.id] = agent.id
                    }
                }
                inbox.apply(f.msgs, now: now)
                for s in f.scenes ?? [] where !sceneList.contains(where: { $0.scene.id == s.id }) {
                    sceneList.append(SceneItem(scene: s, agentId: agent.id))
                }
                if let no = f.agentRefused {
                    agentsRefused[agent.id] = no
                    items.removeAll { $0.agentId == agent.id }
                }
                if let msgs = f.agentMsgs {
                    agentsRefused[agent.id] = nil
                    items.removeAll { $0.agentId == agent.id }
                    items += msgs.map { AgentItem(msg: $0, agentId: agent.id, agentName: agent.name) }
                }
            }
        }
        if !results.isEmpty {
            // A PC that didn't answer isn't shown as online from last time (Core/Reach.swift).
            let list = Reach.merge(fresh: order.compactMap { id in byId[id].map { Reach.Listed(device: $0, via: newVia[id] ?? "") } },
                                   old: devices.map { Reach.Listed(device: $0, via: via[$0.id] ?? "") },
                                   silent: silent, paired: Set(agents.map(\.id)), answered: answered)
            devices = list.map(\.device)
            via = Dictionary(list.map { ($0.device.id, $0.via) }, uniquingKeysWith: { a, _ in a }).filter { !$0.value.isEmpty }
            saveDevices()
            checked = true
            checkedAt = now
        }
        if !answered.isEmpty {
            scenes = sceneList
        }
        // A PC unpaired while it was being asked leaves nothing behind.
        items.removeAll { i in !agents.contains { $0.id == i.agentId } }
        agentItems = items.sorted { (IDs.parseDate($0.msg.created) ?? .distantPast) > (IDs.parseDate($1.msg.created) ?? .distantPast) }
        saveAgentItems()
        lastError = errors.isEmpty ? nil : errors.joined(separator: "\n")
        save()
        if inbox.takeAgentCallChange() { Task { await loadAgentMessages() } }
        ringForAgent(now)
        applyAutoClip()
        // A PC's camera viewer (PROTOCOL 29.4): only from a paired PC.
        let paired = Set(agents.map(\.id))
        for m in inbox.takeMediaLinks() {
            if let a = CameraLink.ask(m, pairedPCs: paired, now: now) {
                CameraCenter.shared.store = self
                CameraCenter.shared.handle(a)
            }
        }
    }

    private func currentReport() -> Report {
        let lvl = UIDevice.current.batteryLevel
        let st = UIDevice.current.batteryState
        let battery: Battery? = lvl < 0 ? nil : Battery(level: Int((lvl * 100).rounded()),
                                                       charging: st == .charging,
                                                       plugged: st == .charging || st == .full)
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        return Report(id: phoneId, name: phoneName, kind: "phone", os: "ios", version: version, battery: battery,
                      time: IDs.iso(Date()))
    }

    // MARK: actions

    func isPaired(_ d: Device) -> Bool { agents.contains { $0.id == d.id } }

    /// The actions this app offers for a device. PCs the iPhone isn't paired with get only wake (any paired PC
    /// sends the magic packet); everything else is what the device itself lists.
    func actions(for d: Device) -> [String] {
        let list = Actions.buttons(for: d)
        if d.isAgent && !isPaired(d) { return list.filter { $0 == "wake" } }
        return list.filter { $0 != "cancel" || isPaired(d) }
    }

    /// The paired PC that runs an action on d, and the device id to name in the request (nil: the PC itself).
    private func route(_ d: Device) -> (PairedAgent, String?)? {
        if let self_ = agent(d.id) { return (self_, nil) } // the PC runs it on itself
        guard let a = agents.first(where: { $0.id == via[d.id] }) ?? agents.first else { return nil }
        return (a, d.id)
    }

    func run(_ action: String, on d: Device, value: Int? = nil) async {
        let key = "\(d.id)/\(action)"
        guard !busy.contains(key) else { return }
        busy.insert(key)
        defer { busy.remove(key) }
        guard let r = route(d) else { toast = "Pair a PC first"; return }
        let (target, device) = r
        do {
            let res = try await client(target).action(action, device: device, value: value)
            if value == nil { toast = res.message ?? "\(Actions.label(action, custom: d.customActions)) sent" }
            UINotificationFeedbackGenerator().notificationOccurred(.success)
        } catch {
            show(error, from: target)
        }
        Task { try? await Task.sleep(nanoseconds: 1_500_000_000); await refresh() }
    }

    /// Media keys on a paired PC (PROTOCOL 22.2).
    func media(_ action: String, on d: Device) async {
        guard let a = agent(d.id) else { return }
        do {
            try await client(a).media(action)
        } catch {
            show(error, from: a)
        }
        Task { try? await Task.sleep(nanoseconds: 800_000_000); await refresh() }
    }

    func runScene(_ s: SceneItem) async {
        guard let a = agent(s.agentId) else { return }
        do {
            try await client(a).runScene(s.scene.id)
            toast = "\(s.scene.name) started"
            UINotificationFeedbackGenerator().notificationOccurred(.success)
        } catch {
            show(error, from: a)
        }
    }

    /// Sends text to one PC (`to` = its id) or to every device ("*"), as clipboard text or, for a web link, as a
    /// link the PC offers to open (PROTOCOL 10). "*" goes through the first paired PC that answers, which passes it
    /// on to your other devices.
    func send(_ text: String, to: String) async -> Bool {
        guard !text.isEmpty else { return false }
        let m = InboxState.outgoingText(text, to: to, from: phoneId, now: Date())
        let targets = to == "*" ? agents.filter { !health.needsPair.contains($0.id) } : agents.filter { $0.id == to }
        var last: Error?
        for a in targets {
            do {
                try await client(a).post(m)
                toast = to == "*" ? "Sent to your devices" : "Sent to \(a.name)"
                return true
            } catch {
                last = error
                // Refused by this PC (permission, pairing): don't try to get around it through another one.
                if let e = error as? APIError, e.status != nil { break }
            }
        }
        if let last, let a = targets.first { show(last, from: a) } else if targets.isEmpty { toast = "Pair a PC first" }
        return false
    }

    /// Sends the answer; nil when the PC took it, else what went wrong.
    func answer(_ item: AgentItem, _ text: String) async -> AnswerFailure? {
        guard let a = agent(item.agentId) else { return .gone }
        do {
            replace(item, with: try await client(a).answer(item.msg.id, text))
            toast = "Answer sent"
            return nil
        } catch {
            return failed(error, item, a)
        }
    }

    func dismiss(_ item: AgentItem) async -> AnswerFailure? {
        guard let a = agent(item.agentId) else { return .gone }
        do {
            replace(item, with: try await client(a).dismiss(item.msg.id))
            return nil
        } catch {
            return failed(error, item, a)
        }
    }

    private func failed(_ error: Error, _ item: AgentItem, _ a: PairedAgent) -> AnswerFailure {
        let f = AnswerFailure.of(error, pc: a.name)
        if case .notSent = f { show(error, from: a) }
        if f == .gone { agentItems.removeAll { $0.id == item.id } }
        if f.closed { Task { await loadAgentMessages() } }
        return f
    }

    /// Orbit is open and an agent calls: the call screen, once for each time it rings. CallKit rings by itself.
    private func ringForAgent(_ now: Date) {
        if let r = agentRing, !(agentItems.first { $0.id == r.id }?.msg.canAnswer(now) ?? false) { agentRing = nil }
        guard agentRing == nil, Features.isOn("agents"), UIApplication.shared.applicationState == .active else { return }
        for i in agentItems where AgentCalls.shouldRing(i.msg, now: now) && !AgentCallCenter.shared.has(pc: i.agentId, id: i.msg.id) {
            guard rung.take(i.id, ring: i.msg.rings ?? 1) else { continue }
            agentRing = i
            return
        }
    }

    /// CallKit rings for this question: the call screen isn't needed too.
    func callKitRings(_ c: AgentCall) {
        if agentRing?.id == c.key { agentRing = nil }
        _ = rung.take(c.key, ring: c.ring)
    }

    /// Delete all (the inbox): every PC deletes its messages, the open questions stay.
    func clearAgentMessages() async {
        var failed: (Error, PairedAgent)?
        for a in agents where agentItems.contains(where: { $0.agentId == a.id && !$0.msg.isOpen }) {
            do {
                try await client(a).clearAgentMessages()
                agentItems.removeAll { $0.agentId == a.id && !$0.msg.isOpen }
            } catch { failed = (error, a) }
        }
        saveAgentItems()
        if let (e, a) = failed { show(e, from: a) }
    }

    func loadAgentMessages() async {
        await refresh(now: true)
    }

    private func replace(_ item: AgentItem, with m: AgentMsg) {
        if let i = agentItems.firstIndex(where: { $0.id == item.id }) { agentItems[i].msg = m }
        if !m.isOpen {
            if agentRing?.id == item.id { agentRing = nil }
            AgentCallCenter.shared.closed(pc: item.agentId, id: item.msg.id)
        }
        saveAgentItems()
    }

    var openQuestions: Int { agentItems.filter { $0.msg.isOpen }.count }

    // MARK: received

    func copy(_ r: Received) {
        if r.sensitive {
            // A code: kept on this iPhone only (not Handoff's universal clipboard) and gone after a minute.
            UIPasteboard.general.setItems([["public.utf8-plain-text": r.text]],
                                          options: [.localOnly: true, .expirationDate: Date().addingTimeInterval(60)])
        } else {
            UIPasteboard.general.string = r.text
        }
        inbox.remove(r.id)
        toast = "Copied"
        // PROTOCOL 50: the PC that sent this clipboard learns it's on this iPhone's clipboard now.
        if r.kind == .clipboard, let m = r.source, let at = r.arrived { sendAck(m, at: at) }
    }

    func discard(_ r: Received) { inbox.remove(r.id) }

    // MARK: clipboard sync (Core/ClipSync.swift, PROTOCOL 15)

    private var clip = ClipSync(lastChange: UserDefaults.standard.object(forKey: "clipChange") as? Int)

    /// Clipboard sync while Orbit is open: when the clipboard changed since Orbit last looked (copied in another app,
    /// or here), its text goes to your devices. iOS shows "Allow Paste" unless Settings → Orbit → Paste from Other Apps
    /// is Allow; reading the change count and the types never asks.
    func checkClipboard() {
        guard Features.isOn("clipboard"), !OrbitOff.isOff, !agents.isEmpty else { return }
        let pb = UIPasteboard.general
        let changed = clip.changed(pb.changeCount)
        defaults.set(pb.changeCount, forKey: "clipChange")
        guard changed, pb.hasStrings, !pb.types.contains(ClipSync.concealedType) else { return }
        guard let text = pb.string else { return }
        let hash = Self.sha256(text)
        guard clip.shouldSend(text, hash: hash, types: pb.types) else { return }
        let m = ClipSync.message(text, hash: hash, from: phoneId, now: Date())
        Task { _ = await postToPCs(m) }
    }

    /// A device's automatic clip: on the clipboard at once, never sent back, confirmed to the PC (PROTOCOL 50).
    private func applyAutoClip() {
        guard let a = inbox.takeAutoClip() else { return }
        UIPasteboard.general.string = a.text
        let pb = UIPasteboard.general
        clip.received(hash: a.hash ?? Self.sha256(a.text), changeCount: pb.changeCount)
        defaults.set(pb.changeCount, forKey: "clipChange")
        sendAck(a.msg, at: a.arrived)
    }

    static func sha256(_ s: String) -> String {
        SHA256.hash(data: Data(s.utf8)).map { String(format: "%02x", $0) }.joined()
    }

    /// Posts a message of this iPhone's to every device through the first paired PC that takes it (it passes it on).
    /// Quiet: no toast; false when none took it.
    func postToPCs(_ m: Msg) async -> Bool {
        for a in agents where !health.needsPair.contains(a.id) {
            do {
                try await client(a).post(m)
                return true
            } catch {
                if let e = error as? APIError, e.status != nil { return false } // refused there: not around it
            }
        }
        return false
    }

    func stopRinging() {
        inbox.stopRinging()
        PushNotification.clearRingRepeats() // a ring pushed while Orbit was closed: its repeats stop too
    }

    /// RingView: the ring sound has started. The PC that rang learns it (PROTOCOL 50), once.
    func rang() {
        if let r = inbox.takeRing() { sendAck(r.msg, at: r.at) }
    }

    /// PROTOCOL 50: confirms `m` (a ring or clipboard this iPhone acted on, at `at`) straight to the paired PC that
    /// sent it: once, never to "*" or through another PC, and not after 30 s. An answer from the PC ends it.
    private func sendAck(_ m: Msg, at: Date) {
        guard Ack.fresh(at, now: Date()),
              let ack = Ack.make(answering: m, phoneId: phoneId, pairedPCs: Set(agents.map(\.id)), now: Date()),
              let a = agent(ack.to), acks.first(m.type, m.id) else { return }
        let c = client(a)
        Task {
            _ = await Ack.deliver(ack, at: at, post: { try await c.post($0) },
                                  answered: { ($0 as? APIError)?.status != nil }, now: { Date() },
                                  sleep: { s in _ = try? await Task.sleep(nanoseconds: UInt64(s * 1_000_000_000)) })
        }
    }

    private func show(_ error: Error, from a: PairedAgent) {
        if let e = error as? APIError, e.kind == .http(401) {
            health.record(a.id, e, now: Date())
            save()
        }
        toast = error.localizedDescription
        UINotificationFeedbackGenerator().notificationOccurred(.error)
    }
}
