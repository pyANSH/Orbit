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

    static func get(_ agentId: String) -> String? { read(agentId).token }

    /// The token, or `locked`: there may be one, but the Keychain can't be read now. Neither: the PC must be paired again.
    static func read(_ agentId: String) -> (token: String?, locked: Bool) {
        let q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: agentId,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var out: CFTypeRef?
        switch SecItemCopyMatching(q as CFDictionary, &out) {
        case errSecSuccess: return ((out as? Data).flatMap { String(data: $0, encoding: .utf8) }, false)
        case errSecItemNotFound: return (nil, false)
        default: return (nil, true)
        }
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

/// App state: paired agents, the merged device list, scenes, agent messages and what PCs sent this iPhone.
@MainActor
final class Store: ObservableObject {
    @PublishedChange private(set) var agents: [PairedAgent] = []
    @PublishedChange private(set) var devices: [Device] = []
    @PublishedChange private(set) var lastError: String?
    /// The devices are being asked for.
    @PublishedChange private(set) var refreshing = false
    /// One full refresh at a time. Inbox reads are serialized per PC.
    private var asking = false
    private var readingInbox = Set<String>()
    @PublishedChange private(set) var tailscaleUp = true
    @PublishedChange private(set) var health = AgentHealth()
    /// Kept between starts, so a scene's quick action, widget and shortcut last while its PC is off.
    @PublishedChange private(set) var scenes: [SceneItem] = []
    @PublishedChange private(set) var agentItems: [AgentItem] = []
    /// Turn Orbit off (OrbitPower.swift): mirrors OrbitOff, read at start.
    @Published var orbitOff = false
    @PublishedChange private(set) var inbox = InboxState()
    /// The Inbox's stored history is in `inbox`. Until it could be read, nothing is written over it.
    private var inboxRead = false
    /// The newest value of an action whose last one is still being sent, by its key in `busy`.
    private var nextValue: [String: Int] = [:]
    private var inboxSaving: Task<Void, Never>?
    /// What was opened or run last, for Search.
    let recents = SearchHistory()
    let powerUndo = PowerUndo()
    @Published var toast: String?
    @Published var busy: Set<String> = [] // "<deviceId>/<action>"
    /// The home network link (PROTOCOL 20.1): its switch, each PC's address and key, where PCs answered.
    let home = HomeNetwork()
    let live = LiveUpdates()
    let agentDrafts = AgentDrafts()
    let mornings = MorningSummaries()
    /// The first page (permissions and privacy) has been seen.
    @Published var welcomeDone: Bool {
        didSet { defaults.set(welcomeDone, forKey: "welcomeDone") }
    }

    /// Paired PCs that didn't answer the last time they were asked, and what that try ended with.
    @PublishedChange private(set) var unreached: [String: String] = [:]
    /// PCs that answer but don't let this iPhone read agent messages, and what they said.
    @PublishedChange private(set) var agentsRefused: [String: String] = [:]
    /// The device list is current: some PC was asked in the last minute. Until then Home says it is checking.
    @PublishedChange private(set) var checked = false
    private var checkedAt = Date.distantPast
    /// PC id → when it last answered (seconds since 1970).
    private(set) var seenAt: [String: Double] = [:]
    /// An agent is calling and Orbit is open: AgentRingView. Its question, and the rings already heard.
    @Published var agentRing: AgentItem?
    private var rung = AgentCalls.Rung()
    /// Agents' messages read on this iPhone, and whether their PC knows: it is told again until it does.
    private var readHere: [String: Bool] = [:]

    /// Which paired agent listed each device (the one asked to run its actions).
    private var via: [String: String] = [:]
    private var agentMsgsAt = Date.distantPast
    private var acks = AckLog()
    /// Goes up when a PC is paired or removed: what it answered before says nothing about it now.
    private var pairing: [String: Int] = [:]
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
        agentItems = InboxFile.loadMessages()
        if let d = defaults.data(forKey: "agentItems") { // where they were before, in the iPhone's backup
            if agentItems.isEmpty { agentItems = (try? JSONDecoder().decode([AgentItem].self, from: d)) ?? [] }
            saveAgentItems()
            defaults.removeObject(forKey: "agentItems")
        }
        if let d = defaults.data(forKey: "scenes"), let s = try? JSONDecoder().decode([SceneItem].self, from: d) {
            scenes = s
        }
        if let d = defaults.data(forKey: "health"), let h = try? JSONDecoder().decode(AgentHealth.self, from: d) {
            health = h
        }
        Features.changed.append { [weak self] feature in
            guard feature == "find" || feature == "phone-mic" else { return }
            Task { @MainActor in await self?.refresh(now: true) }
        }
        readInbox()
        UIDevice.current.isBatteryMonitoringEnabled = true
        defaults.removeObject(forKey: "settingsAdvanced") // Settings' Simple / Advanced view is gone
    }

    var phoneName: String { PhoneName.read(OrbitOff.store, fallback: UIDevice.current.name) }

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
        if home.preferred(a.id) || !tailscaleUp || !Tailnet.isTailnet(a.host), let c = homeClients(a).first { return c }
        return tailscaleClient(a)
    }

    func tailscaleClient(_ a: PairedAgent) -> AgentClient {
        let t = TokenStore.read(a.id)
        return AgentClient(host: a.host, port: a.port, token: t.token, locked: t.locked, name: a.name)
    }

    /// One for each home network address of the PC this iPhone can reach, the one it last answered on first.
    func homeClients(_ a: PairedAgent) -> [AgentClient] {
        let t = TokenStore.read(a.id)
        return home.clients(for: a, token: t.token).map {
            var c = $0
            c.locked = t.locked
            return c
        }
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
        var homeIP: String?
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
                    homeIP = ip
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
        pairing[a.id, default: 0] += 1
        home.learn(a.id, from: link)
        // Paired over the home network without a Tailscale address: that is the only way to reach it, so turn it on.
        let homeOn = homeIP != nil && !Tailnet.isTailnet(a.host) && !home.enabled
        if homeOn { home.enabled = true }
        if let homeIP { home.remember(a.id, overHome: true, ip: homeIP) }
        save()
        PushCenter.shared.paired()
        toast = homeOn ? "Paired with \(a.name) · Home network turned on" : "Paired with \(a.name)"
        await refresh(force: true)
    }

    func unpair(_ a: PairedAgent) {
        // While the token is still here: the PC forgets where to push, the relay forgets the pair's address.
        PushCenter.shared.forget(a, client: client(a))
        TokenStore.delete(a.id)
        VaultDisk.retire(a.id)
        agents.removeAll { $0.id == a.id }
        devices.removeAll { via[$0.id] == a.id || $0.id == a.id }
        scenes.removeAll { $0.agentId == a.id }
        agentItems.removeAll { $0.agentId == a.id }
        mornings.prune(agents)
        agentDrafts.keepSessions([], on: a.id)
        health.forget(a.id)
        pairing[a.id, default: 0] += 1
        home.forget(a.id)
        ScreenPictures.shared.remove(for: a.id)
        readInbox() // what is stored too
        inbox.history.removeAll(from: a.id)
        saveInbox()
        DeviceLooks.shared.sweep(listed: looksKept)
        unreached[a.id] = nil
        agentsRefused[a.id] = nil
        seenAt[a.id] = nil
        if agentRing?.agentId == a.id { agentRing = nil }
        saveDevices()
        saveAgentItems()
        saveScenes()
        save()
    }

    private func saveScenes() {
        defaults.set(try? JSONEncoder().encode(scenes), forKey: "scenes")
    }

    private func saveDevices() {
        defaults.set(try? JSONEncoder().encode(devices), forKey: "devicesCache")
        defaults.set(via, forKey: "devicesVia")
        defaults.set(seenAt, forKey: "seenAt")
    }

    /// The newest messages stay for the next start, so a question is there before the first PC answers.
    private func saveAgentItems() {
        agentDrafts.keepOpen(agentItems)
        InboxFile.save(messages: Array(agentItems.prefix(50)))
    }

    /// Why this iPhone can't use PC `d` right now (its page says so); nil when it can.
    func whyNot(_ d: Device) -> String? {
        guard isPaired(d) else { return nil }
        let seen = seenAt[d.id].map { Date(timeIntervalSince1970: $0).formatted(.relative(presentation: .named)) }
        return Reach.why(d.name, failed: unreached[d.id], online: d.isOnline, needsPair: health.needsPair.contains(d.id), seen: seen)
    }

    // MARK: sync (docs/PROTOCOL.md 8)

    private struct Fetched {
        var agent: PairedAgent
        var devices: Result<[Device], Error>
        var scenes: [SceneInfo]?
        var agentMsgs: [AgentMsg]?
        /// The PC refused this iPhone its agent messages.
        var agentRefused: String?
        /// The devices came over the home network (nil: no step answered), and from which address there.
        var overHome: Bool?
        var homeIP: String?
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
        while asking {
            guard force || urgent else { return }
            try? await Task.sleep(nanoseconds: 100_000_000)
            if Task.isCancelled { return }
        }
        // HOMEFIRST: a refresh stops only when neither way can be tried (the Home network switch turned off and no
        // Tailscale); it never stops because Tailscale is down while the home network is on.
        guard tailscaleUp || home.enabled else {
            let off = "Home network is off. Turn it on in Settings → Connections to reach your PCs on your Wi-Fi."
            lastError = off
            for a in agents { unreached[a.id] = off }
            listDevices([], silent: Set(agents.map(\.id)), answered: [], now: Date())
            return
        }
        asking = true
        refreshing = true
        defer {
            asking = false
            refreshing = false
        }
        if force { health.clearBackoff() }
        let now = Date()
        if now.timeIntervalSince(checkedAt) > 60 { checked = false }
        // Every turn while a question waits, so an answer given elsewhere closes it here.
        let wantAgentMsgs = Features.isOn("agents") && (force || urgent || openQuestions > 0 || now.timeIntervalSince(agentMsgsAt) >= 30)
        if wantAgentMsgs { agentMsgsAt = now }
        let rep = await currentReport()
        let pairedAs = pairing
        let paired = agents.filter { health.shouldAsk($0.id, now: now) }
        var results: [Fetched] = []
        await withTaskGroup(of: Fetched.self) { g in
            for a in paired {
                // HOMEFIRST (PROTOCOL 20.4, Lan.order): at home the home network first; while Tailscale could answer
                // too and the home network hasn't lately, both are asked at once and the first answer wins; away,
                // Tailscale.
                let ts = Tailnet.isTailnet(a.host) ? tailscaleClient(a) : nil
                let lan = homeClients(a)
                let preferred = home.preferred(a.id)
                let order = Lan.order(home: !lan.isEmpty, tailscale: ts != nil && tailscaleUp, answeredHome: preferred)
                // A PC can list addresses that lead nowhere: until one answered, all are asked at once too.
                let race = order == .race || (order == .homeFirst && !preferred && lan.count > 1)
                let away = order == .tailscaleFirst || tailscaleUp ? ts : nil
                let steps = race ? lan + [away].compactMap { $0 }
                    : [lan.first, away].compactMap { $0 } + lan.dropFirst()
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
                                f.homeIP = c.pin != nil ? c.host : nil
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
                            f.homeIP = c.pin != nil ? c.host : nil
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
                    await self.pollInbox(a.id, client: c, generation: pairedAs[a.id])
                    do { f.scenes = try await c.scenes() } catch {
                        // Refused: this iPhone gets none. Anything else says nothing about them.
                        if [401, 403, 404].contains((error as? APIError)?.status) { f.scenes = [] }
                    }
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
        // Removed or paired again while it was asked: its answer is about the old pairing.
        results.removeAll { agent($0.agent.id) == nil || pairing[$0.agent.id] != pairedAs[$0.agent.id] }
        merge(results, now: now)
    }

    // Reading consumes the messages. Finish a started read even on backgrounding.
    // A slow or sleeping PC must not hold back a ring from a different PC.
    private func pollInbox(_ id: String, client: AgentClient, generation: Int?) {
        guard !orbitOff, agent(id) != nil, pairing[id] == generation,
              UIApplication.shared.applicationState == .active, readingInbox.insert(id).inserted else { return }
        Task {
            defer { readingInbox.remove(id) }
            guard let messages = try? await client.inbox(screen: Features.isOn("agents")),
                  !messages.isEmpty, !orbitOff, agent(id) != nil, pairing[id] == generation else { return }
            let now = Date()
            receiveInbox(messages, from: id, now: now)
            finishInbox(now)
        }
    }

    func refreshInbox() {
        guard !OrbitOff.isOff, !agents.isEmpty else { return }
        checkTailscale()
        let now = Date()
        for pc in agents where !readingInbox.contains(pc.id) && health.shouldAsk(pc.id, now: now) {
            pollInbox(pc.id, client: client(pc), generation: pairing[pc.id])
        }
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
            (agents.firstIndex { $0.id == a.agent.id } ?? 0) < (agents.firstIndex { $0.id == b.agent.id } ?? 0)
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
                if let overHome = f.overHome { home.remember(agent.id, overHome: overHome, ip: f.homeIP, now: now) }
                // Its Tailscale address, from the PC itself over its pinned key: paired at home, it works away too.
                if f.overHome == true, let ip = Tailnet.learned(from: list, pc: agent.id),
                   let i = agents.firstIndex(where: { $0.id == agent.id }), agents[i].host != ip { agents[i].host = ip }
                // Only a status over Tailscale may change the PC's key; over the home network only its addresses.
                if f.statusRead { home.learn(agent.id, f.connect, trusted: f.overHome == false, now: now) }
                hearPhoneLooks(list, from: agent)
                for d in list where d.id != phoneId && !(d.hidden ?? false) {
                    if let old = byId[d.id] {
                        // An agent describes itself best; otherwise prefer the copy that is online.
                        if d.id == agent.id || (!old.isOnline && d.isOnline) { byId[d.id] = d; newVia[d.id] = agent.id }
                    } else {
                        byId[d.id] = d; order.append(d.id); newVia[d.id] = agent.id
                    }
                }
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
            listDevices(order.compactMap { id in byId[id].map { Reach.Listed(device: $0, via: newVia[id] ?? "") } },
                        silent: silent, answered: answered, now: now)
        }
        // A PC that didn't list its scenes this time keeps the ones it had.
        let listed = Set(ranked.filter { $0.scenes != nil }.map(\.agent.id))
        for s in scenes where !listed.contains(s.agentId) && agent(s.agentId) != nil && !sceneList.contains(where: { $0.id == s.id }) {
            sceneList.append(s)
        }
        if sceneList != scenes {
            scenes = sceneList
            saveScenes()
        }
        // A PC unpaired while it was being asked leaves nothing behind.
        items.removeAll { i in !agents.contains { $0.id == i.agentId } }
        readHere = readHere.filter { id, _ in items.contains { $0.id == id } }
        for i in items.indices where readHere[items[i].id] != nil { items[i].msg.read = true }
        agentItems = items.sorted { (IDs.parseDate($0.msg.created) ?? .distantPast) > (IDs.parseDate($1.msg.created) ?? .distantPast) }
        saveAgentItems()
        tellRead()
        lastError = errors.isEmpty ? nil : errors.joined(separator: "\n")
        save()
        finishInbox(now)
    }

    private func receiveInbox(_ messages: [Msg], from id: String, now: Date) {
        guard !messages.isEmpty else { return }
        readInbox() // before new messages: it knows which ones were here already
        let history = inbox.history
        inbox.apply(messages, now: now, pc: id)
        PushCenter.shared.received(messages, history: inbox.history)
        mornings.receive(messages, from: id, now: now)
        if inbox.history != history { saveInbox() }
    }

    private func finishInbox(_ now: Date) {
        mornings.prune(agents)
        readInbox()
        let history = inbox.history
        inbox.history.trim(now)
        if inbox.history != history { saveInbox() }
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

    // A PC lists this phone even though the Devices tab deliberately omits it.
    private func hearPhoneLooks(_ list: [Device], from pc: PairedAgent) {
        for d in list where !d.isAgent && !d.isAccessory && (d.kind == "phone" || d.kind == "tablet") {
            if let look = d.look { DeviceLooks.shared.heard(look, of: d, client: client(pc)) }
        }
    }

    func liveDevices(_ list: [Device], from pc: String) {
        if let a = agent(pc) { hearPhoneLooks(list, from: a) }
        let old = devices.map { Reach.Listed(device: $0, via: via[$0.id] ?? "") }
        let rows = Reach.snapshot(list, from: pc, phone: phoneId, old: old)
        guard rows != old else { return }
        devices = rows.map(\.device)
        via = Dictionary(rows.map { ($0.device.id, $0.via) }, uniquingKeysWith: { a, _ in a })
    }

    private func listDevices(_ fresh: [Reach.Listed], silent: Set<String>, answered: Set<String>, now: Date) {
        let list = Reach.merge(fresh: fresh, old: devices.map { Reach.Listed(device: $0, via: via[$0.id] ?? "") },
                               silent: silent, paired: Set(agents.map(\.id)), answered: answered)
        devices = list.map(\.device)
        via = Dictionary(list.map { ($0.device.id, $0.via) }, uniquingKeysWith: { a, _ in a }).filter { !$0.value.isEmpty }
        saveDevices()
        checked = true
        checkedAt = now
        // The PCs' images come after the list, and hold it up for nothing.
        for l in fresh {
            // A PC speaks for itself only; the PC that listed another device has its look.
            if let look = l.device.look, let a = agent(l.device.isAgent ? l.device.id : l.via), !l.device.isAgent || l.device.isOnline {
                DeviceLooks.shared.heard(look, of: l.device, client: client(a))
            }
        }
    }

    private func currentReport() async -> Report {
        let lvl = UIDevice.current.batteryLevel
        let st = UIDevice.current.batteryState
        let battery: Battery? = lvl < 0 ? nil : Battery(level: Int((lvl * 100).rounded()),
                                                       charging: st == .charging,
                                                       plugged: st == .charging || st == .full)
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        return Report(id: phoneId, name: phoneName, kind: "phone", os: "ios", version: version, battery: battery,
                      time: IDs.iso(Date()), ios: await IOSStatus.current())
    }

    // MARK: actions

    func isPaired(_ d: Device) -> Bool { agents.contains { $0.id == d.id } }

    /// The actions this app offers for a device. PCs the iPhone isn't paired with get only wake (any paired PC
    /// sends the magic packet); everything else is what the device itself lists.
    func actions(for d: Device) -> [String] {
        let list = Actions.buttons(for: d).filter { QuickMenu.enabled($0) && ($0 != "wake" || d.isOnline || waker(of: d) != nil) }
        if d.isAgent && !isPaired(d) { return list.filter { $0 == "wake" } }
        return list.filter { $0 != "cancel" || isPaired(d) }
    }

    /// The paired PC that can wake `d` now.
    private func waker(of d: Device) -> PairedAgent? {
        Reach.waker(of: d.id, via: via[d.id], paired: agents.map(\.id), silent: health.needsPair.union(unreached.keys)).flatMap(agent)
    }

    /// The paired PC that runs an action on d, and the device id to name in the request (nil: the PC itself).
    private func route(_ action: String, _ d: Device) -> (PairedAgent, String?)? {
        // A PC that is off can't be asked to wake itself: another one sends it the signal.
        if action == "wake", !d.isOnline { return waker(of: d).map { ($0, d.id) } }
        if let self_ = agent(d.id) { return (self_, nil) } // the PC runs it on itself
        guard let a = agents.first(where: { $0.id == via[d.id] }) ?? agents.first else { return nil }
        return (a, d.id)
    }

    func run(_ action: String, on d: Device, value: Int? = nil, delaySec: Int? = nil, until: String? = nil) async {
        let key = "\(d.id)/\(action)"
        guard !busy.contains(key) else {
            if action == "volume_set", let value { nextValue[key] = value } // the volume moved again: sent after the one on its way
            return
        }
        busy.insert(key)
        defer {
            busy.remove(key)
            nextValue[key] = nil
        }
        guard let r = route(action, d) else {
            toast = agents.isEmpty ? "Pair a PC first" : "None of your other PCs is on to wake \(d.name)"
            return
        }
        if value == nil { recents.add(.action(device: d.id, action: action)) }
        let (target, device) = r
        do {
            try await ActionAuthentication.gate.authorize([action])
            let undo = delaySec == nil && device == nil && ActionTimes.undoable(action, on: d)
            let started = Date()
            var res = try await client(target).action(action, device: device, value: value,
                                                      delaySec: undo ? ActionTimes.undoDelay : delaySec, until: until)
            powerUndo.accepted(action, on: d, undo: undo, started: started)
            while let next = nextValue.removeValue(forKey: key) {
                res = try await client(target).action(action, device: device, value: next)
            }
            if until == "auto" { toast = "Coding mode follows its schedule again" }
            else if action != "volume_set" && !undo { toast = res.message ?? "\(Actions.label(action, custom: d.customActions)) sent" }
            UINotificationFeedbackGenerator().notificationOccurred(.success)
        } catch {
            show(error, from: target)
        }
        Task { try? await Task.sleep(nanoseconds: 1_500_000_000); await refresh() }
    }

    /// The devices whose looks this iPhone keeps: the paired PCs, and everything that isn't a PC.
    var looksKept: Set<String> {
        Set(agents.map(\.id)).union(devices.filter { !$0.isAgent }.map(\.id)).union(agents.isEmpty ? [] : [phoneId])
    }

    var thisPhone: Device { Device(id: phoneId, name: phoneName, kind: "phone", os: "ios", source: "report", online: true) }

    /// The PC that keeps how `d` looks: a PC its own, and for another device the one that listed it, else any that can
    /// (they tell each other).
    func lookKeeper(of d: Device, wallpaper: Bool = false) -> PairedAgent? {
        if d.isAgent { return agent(d.id) }
        let able = agents.filter { a in
            guard let pc = devices.first(where: { $0.id == a.id }) else { return false }
            let look = DeviceLooks.shared.look(of: pc)
            return pc.isOnline && reachable(pc) && look?.devices == true && (!wallpaper || look?.phoneWallpapers == true)
        }
        return able.first { $0.id == via[d.id] } ?? able.first { $0.id == d.parentId } ?? able.first
    }

    /// Changes how a device looks, on the PC that keeps it, so it looks the same everywhere (PROTOCOL 69). True when it did.
    func changeLook(of d: Device, wallpaper: Bool = false, _ change: (AgentClient) async throws -> DeviceLook) async -> Bool {
        guard let a = lookKeeper(of: d, wallpaper: wallpaper) else { return false }
        let c = client(a)
        do {
            DeviceLooks.shared.heard(try await change(c), of: d, client: c)
            return true
        } catch {
            show(error, from: a)
            return false
        }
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
        recents.add(.scene(pc: a.id, id: s.scene.id))
        do {
            // A scene that powers a PC off was agreed to before this (Home asks), as this iPhone knew it.
            try await ActionAuthentication.gate.runScene(s.scene, on: client(a), confirmed: s.scene.isDestructive)
            toast = "\(s.scene.name) started"
            UINotificationFeedbackGenerator().notificationOccurred(.success)
        } catch {
            show(error, from: a)
            if error is SceneChanged { await refresh(now: true) } // the next tap asks about what it does now
        }
    }

    /// Sends text to one PC (`to` = its id) or to every device ("*"), as a message or, for a web link, as a
    /// link the PC offers to open (PROTOCOL 10). "*" goes through the first paired PC that answers, which passes it
    /// on to your other devices.
    func send(_ text: String, to: String, clipboard: Bool = false) async -> Bool {
        guard !text.isEmpty else { return false }
        let m = InboxState.outgoingText(text, to: to, from: phoneId, now: Date(), clipboard: clipboard)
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
    func answer(_ item: AgentItem, _ text: String, form: [String]? = nil) async -> AnswerFailure? {
        guard let a = agent(item.agentId) else { return .gone }
        do {
            if item.msg.isForm {
                guard let answers = item.msg.validAnswers(form ?? [], now: Date()) else { return .notSent("Check each answer.") }
                replace(item, with: try await client(a).answerForm(item.msg.id, answers))
            } else {
                replace(item, with: try await client(a).answer(item.msg.id, text))
            }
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

    /// Opened, or marked as read: on all of the user's devices.
    func markRead(_ items: [AgentItem]) {
        let unread = Set(items.filter(\.msg.isUnread).map(\.id))
        guard !unread.isEmpty else { return }
        for i in agentItems.indices where unread.contains(agentItems[i].id) {
            agentItems[i].msg.read = true
            readHere[agentItems[i].id] = false
        }
        saveAgentItems()
        tellRead()
    }

    private func tellRead() {
        for a in agents where unreached[a.id] == nil {
            let items = agentItems.filter { $0.agentId == a.id && readHere[$0.id] == false }
            guard !items.isEmpty else { continue }
            Task {
                do {
                    try await client(a).markAgentMessagesRead(items.map(\.msg.id))
                } catch {
                    // Not reached: the next refresh tries again. An answer from the PC, even a refusal, ends it.
                    guard (error as? APIError)?.status != nil else { return }
                }
                for i in items { readHere[i.id] = true }
            }
        }
    }

    /// Deletes one message from all of the user's devices.
    func delete(_ item: AgentItem) async {
        guard let a = agent(item.agentId) else { return }
        do {
            try await client(a).deleteAgentMessage(item.msg.id)
            agentItems.removeAll { $0.id == item.id }
            saveAgentItems()
        } catch {
            show(error, from: a)
        }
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

    /// Reads the stored history. iOS may start Orbithread before the iPhone is first unlocked after a restart (for an
    /// agent's call); the file can't be read then, and is read at a later refresh.
    @discardableResult
    private func readInbox() -> Bool {
        if !inboxRead, let stored = InboxFile.load() {
            inbox.history.merge(stored, now: Date())
            inboxRead = true
            saveInboxSoon() // what got too old since goes from the file too
        }
        return inboxRead
    }

    private func saveInbox() {
        inboxSaving?.cancel()
        inboxSaving = nil
        if readInbox() { InboxFile.save(inbox.history) }
    }

    /// The same in a moment: a folder of many small files finishes several a second.
    private func saveInboxSoon() {
        guard inboxSaving == nil else { return }
        inboxSaving = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(500))
            if !Task.isCancelled { self?.saveInbox() }
        }
    }

    /// Copies it and keeps it as read. A secret leaves the list instead.
    func copy(_ r: Received) {
        let pb = UIPasteboard.general
        if r.sensitive {
            // A code: kept on this iPhone only (not Handoff's universal clipboard), marked as a secret so clipboard
            // sync never sends it, and gone after a minute.
            pb.setItems([["public.utf8-plain-text": r.text, ClipSync.concealedType: Data("1".utf8)]],
                        options: [.localOnly: true, .expirationDate: Date().addingTimeInterval(60)])
        } else {
            pb.string = r.text
        }
        clip.received(hash: Self.sha256(r.text), changeCount: pb.changeCount) // it came from your devices: not sent back
        defaults.set(pb.changeCount, forKey: "clipChange")
        if r.sensitive { discard(r) } else { setRead(r) }
        toast = "Copied"
        // PROTOCOL 50: the PC that sent this clipboard learns it's on this iPhone's clipboard now.
        if r.kind == .clipboard, let m = r.source, let at = r.arrived { sendAck(m, at: at) }
    }

    func discard(_ r: Received) {
        inbox.history.remove(r.id, now: Date())
        saveInbox()
    }

    func setRead(_ r: Received, _ read: Bool = true) {
        inbox.history.setRead(r.id, read)
        saveInbox()
    }

    func markAllRead() {
        inbox.history.markAllRead()
        saveInbox()
        if Features.isOn("agents") { markRead(agentItems) }
    }

    func finishShot(_ id: String) {
        inbox.history.finishShot(id)
        saveInbox()
    }

    func clearPendingShots() {
        inbox.history.clearShots()
        saveInbox()
    }

    /// TransferCenter saved a file, at `path` in Orbithread's folder in Files.
    func saved(_ s: IncomingShare, path: String) {
        inbox.history.saved(s, path: path, now: Date())
        saveInboxSoon()
    }

    /// The user doesn't want folder send `batch`: files of it still to be announced are left out.
    func refuse(_ batch: String) {
        inbox.history.refuse(batch, now: Date())
        saveInbox()
    }

    // MARK: clipboard sync (Core/ClipSync.swift, PROTOCOL 15)

    /// iOS asked before the last clipboard read.
    @Published private(set) var pasteAsks = UserDefaults.standard.bool(forKey: "pasteAsks") {
        didSet { defaults.set(pasteAsks, forKey: "pasteAsks") }
    }

    var clip = ClipSync(lastChange: UserDefaults.standard.object(forKey: "clipChange") as? Int)

    /// Clipboard sync while Orbit is open: when the clipboard changed since Orbit last looked (copied in another app,
    /// or here), its text goes to your devices. iOS shows "Allow Paste" unless Settings → Orbit → Paste from Other Apps
    /// is Allow; reading the change count and the types never asks.
    func checkClipboard() {
        guard SharedPicture.clipsOn, UIApplication.shared.applicationState == .active, !agents.isEmpty else { return }
        let pb = UIPasteboard.general
        let changed = clip.changed(pb.changeCount)
        defaults.set(pb.changeCount, forKey: "clipChange")
        guard changed, !pb.types.contains(ClipSync.concealedType) else { return }
        if !pb.hasStrings {
            if pb.hasImages { PhoneSyncCenter.shared.sendPicture(pb, store: self) }
            return
        }
        guard let text = readingClipboard(pb, { pb.string }) else { return }
        let hash = Self.sha256(text)
        guard clip.shouldSend(text, hash: hash, types: pb.types) else { return }
        let m = ClipSync.message(text, hash: hash, from: phoneId, now: Date())
        Task { _ = await postToPCs(m) }
    }

    /// Reads the clipboard, and notes whether iOS asked first. No app can read that setting, but a read waits for the
    /// person's answer, and is over at once when Paste from Other Apps is Allow.
    func readingClipboard<T>(_ pb: UIPasteboard, _ read: () -> T) -> T {
        let types = pb.types
        let start = ContinuousClock.now
        let out = read()
        if let asked = ClipSync.asked(waited: ContinuousClock.now - start, types: types), asked != pasteAsks { pasteAsks = asked }
        return out
    }

    /// The Devices tab offers the way to iPhone Settings, until the person dismisses it.
    var showsPasteHelp: Bool { pasteAsks && Features.isOn("clipboard") && !defaults.bool(forKey: "pasteHelpDismissed") }

    func dismissPasteHelp() {
        objectWillChange.send()
        defaults.set(true, forKey: "pasteHelpDismissed")
    }

    /// A device's automatic clip: on the clipboard at once, never sent back, confirmed to the PC (PROTOCOL 50).
    private func applyAutoClip() {
        PhoneSyncCenter.shared.receive(inbox.takePicture(), store: self)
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
    func sendAck(_ m: Msg, at: Date) {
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

    /// Says what went wrong with a request to `a`, and notes when it no longer knows this iPhone.
    func show(_ error: Error, from a: PairedAgent) {
        if let e = error as? APIError, e.kind == .http(401) {
            health.record(a.id, e, now: Date())
            save()
        }
        toast = error.localizedDescription
        UINotificationFeedbackGenerator().notificationOccurred(.error)
    }
}
