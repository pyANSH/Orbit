// SPDX-License-Identifier: GPL-3.0-or-later
import CryptoKit
import Foundation
import Security
import SwiftUI
import UIKit
import UserNotifications

// iPhone push while Orbit is closed (docs/PROTOCOL.md 44, docs/spikes/IOS-PUSH.md), a preview and off by default.
// Turned on in Settings with the address of a relay. Then, for each paired PC, this iPhone makes a pair key, gives
// the relay its APNs token under that key (PUT /v1/devices) and gives the PC the key and this iPhone's box key
// (PUT /api/push). The PC seals each push to the box key, so the relay and Apple only carry ciphertext; the
// Notification Service Extension (OrbitPush) opens it on the phone.

/// The pair keys (Ed25519 seeds), one per paired PC: in this app's own keychain, this device only.
enum PushSeeds {
    private static let service = "dev.orbit.push.seed"

    private static func query(_ pc: String) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: pc]
    }

    static func get(_ pc: String) -> Curve25519.Signing.PrivateKey? {
        var q = query(pc)
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data else { return nil }
        return try? Curve25519.Signing.PrivateKey(rawRepresentation: d)
    }

    static func loadOrCreate(_ pc: String) -> Curve25519.Signing.PrivateKey? {
        if let k = get(pc) { return k }
        let k = Curve25519.Signing.PrivateKey()
        var q = query(pc)
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        q[kSecValueData as String] = k.rawRepresentation
        return SecItemAdd(q as CFDictionary, nil) == errSecSuccess ? k : nil
    }

    static func delete(_ pc: String) { SecItemDelete(query(pc) as CFDictionary) }

    /// The relay address of a pair key.
    static func to(_ k: Curve25519.Signing.PrivateKey) -> String {
        RelaySigning.address(publicKeySHA256: Array(SHA256.hash(data: k.publicKey.rawRepresentation)))
    }
}

/// Signed requests to the relay (PROTOCOL 44.2, 44.3).
struct RelayClient {
    let base: URL
    let key: Curve25519.Signing.PrivateKey

    func send(_ method: String, _ path: String, body: Data?) async throws -> Data {
        guard let url = URL(string: base.absoluteString + path) else { throw APIError(message: "Bad relay address", kind: .badAddress) }
        var req = URLRequest(url: url, timeoutInterval: 20)
        req.httpMethod = method
        let b = body ?? Data()
        if body != nil {
            req.httpBody = b
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        let time = Int64(Date().timeIntervalSince1970)
        var nonce = [UInt8](repeating: 0, count: 16)
        guard SecRandomCopyBytes(kSecRandomDefault, nonce.count, &nonce) == errSecSuccess else {
            throw APIError(message: "No random bytes", kind: .badAnswer)
        }
        let n = Base64URL.encode(Data(nonce))
        let signedPath = URLComponents(url: url, resolvingAgainstBaseURL: false)?.percentEncodedPath ?? path
        let msg = RelaySigning.message(method: method, path: signedPath, time: time, nonce: n, bodySHA256: Array(SHA256.hash(data: b)))
        req.setValue(String(time), forHTTPHeaderField: RelaySigning.timeHeader)
        req.setValue(n, forHTTPHeaderField: RelaySigning.nonceHeader)
        req.setValue(Base64URL.encode(try key.signature(for: msg)), forHTTPHeaderField: RelaySigning.signatureHeader)
        let (data, resp) = try await URLSession.shared.data(for: req)
        let status = (resp as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            let e = (try? JSONDecoder().decode([String: String].self, from: data))?["error"] ?? "HTTP \(status)"
            throw APIError(message: "The relay said: \(e)", kind: .http(status))
        }
        return data
    }

    func register(token: String, voip: String?, env: String) async throws {
        let r = RelayRegistration(key: Base64URL.encode(key.publicKey.rawRepresentation), env: env, token: token, voipToken: voip)
        _ = try await send("PUT", "/v1/devices", body: try JSONEncoder().encode(r))
    }

    func unregister() async throws {
        _ = try await send("DELETE", "/v1/devices/\(PushSeeds.to(key))", body: nil)
    }
}

@MainActor
final class PushCenter: NSObject, ObservableObject, UNUserNotificationCenterDelegate {
    static let shared = PushCenter()
    static let available = Bundle.main.object(forInfoDictionaryKey: "OrbitPushEnabled") as? Bool == true

    private let defaults = UserDefaults.standard
    /// The PCs' Labs switches, or what went wrong, for Settings.
    @Published private(set) var status: String?
    @Published private(set) var working = false
    @Published private(set) var on: Bool
    @Published var relay: String
    @Published private(set) var kinds = Set(UserDefaults.standard.stringArray(forKey: "push.kinds") ?? [])

    private var enabledKinds: [String] {
        ExtraPush.allCases.filter { kinds.contains($0.rawValue) && ($0 == .notification || Features.isOn("alerts")) }
            .map(\.rawValue)
    }

    func set(_ kind: ExtraPush, on: Bool) {
        if on { kinds.insert(kind.rawValue) } else { kinds.remove(kind.rawValue) }
        defaults.set(kinds.sorted(), forKey: "push.kinds")
        updateKinds()
    }

    private func updateKinds() {
        guard on, !OrbitOff.isOff else { return }
        PushPairs.saveKinds(enabledKinds)
        defaults.removeObject(forKey: "push.synced")
        Task { await sync(force: true) }
    }

    /// The ordinary Inbox can win the race with APNs. A late push must not announce it again.
    func received(_ messages: [Msg], history: InboxHistory) {
        guard on, !kinds.isEmpty else { return }
        let keys = messages.compactMap { m in history.has(m.id) ? m.extraPush?.seenKey(m.id) : nil }
        if !keys.isEmpty { PushPairs.remember(keys) }
    }
    private var token: String?
    /// Set by OrbitApp: the paired PCs and how to reach them.
    weak var store: Store?
    /// The question a notification or a call was opened for ("<PC id>/<question id>"); Home shows it and clears this.
    @Published var opened: String?
    /// Something changed while a sync was running: it runs once more.
    private var again = false

    override init() {
        on = Self.available && defaults.bool(forKey: "push.on")
        relay = defaults.string(forKey: "push.relay") ?? ""
        super.init()
        Features.changed.append { [weak self] id in
            if id == "alerts" { Task { @MainActor in self?.updateKinds() } }
        }
    }

    /// Called at launch, before the app finishes launching, so answers and taps reach the app even when iOS started it
    /// in the background for one; the APNs token is asked for again (iOS hands out a new one now and then, and the
    /// relay must have the current one).
    func launch() {
        AppGroup.readSwitches() // iOS may start Orbithread for a push before Store exists
        UNUserNotificationCenter.current().delegate = self
        guard on else { return }
        UIApplication.shared.registerForRemoteNotifications()
        AgentCallCenter.shared.start()
    }

    func open(pc: String, id: String) { opened = pc + "/" + id }

    /// A client for the paired PC with this id over the way it answers on (home network or Tailscale), also before the
    /// home screen has made the store (a background launch).
    func reach(_ pc: String) async -> AgentClient? {
        let agents = store?.agents ?? defaults.data(forKey: "agents").flatMap { try? JSONDecoder().decode([PairedAgent].self, from: $0) } ?? []
        guard let a = agents.first(where: { $0.id == pc }) else { return nil }
        let home = store?.home ?? HomeNetwork()
        return await PCRoute.reach(PCRoute.ways(a, token: TokenStore.get(a.id), links: home.enabled ? home.links[a.id] : nil))
    }

    /// A PC removed from this iPhone: it stops pushing and the relay forgets the pair's address. What fails here is
    /// tried again by the next sync.
    func forget(_ a: PairedAgent, client: AgentClient) {
        guard on else { return }
        if let base = RelayURL.check(relay), PushSeeds.get(a.id) != nil { leftAtRelay[a.id] = base.absoluteString }
        PushPairs.save(PushPairs.all().filter { $0.value != a.id })
        Task {
            try? await client.deletePush()
            await cleanUp()
        }
    }

    // MARK: what is still registered somewhere

    /// PC id → the relay that still has the address this iPhone made with it. Its key stays in the Keychain until the
    /// relay forgot the address: only that key can ask it to.
    private var leftAtRelay: [String: String] {
        get { defaults.dictionary(forKey: "push.leftAtRelay") as? [String: String] ?? [:] }
        set { defaults.set(newValue, forKey: "push.leftAtRelay") }
    }

    /// Paired PCs that still have this iPhone's push key though push was turned off (they didn't answer then).
    private var leftAtPCs: Set<String> {
        get { Set(defaults.stringArray(forKey: "push.leftAtPCs") ?? []) }
        set { defaults.set(newValue.sorted(), forKey: "push.leftAtPCs") }
    }

    /// Takes this iPhone off the relays and PCs it is still on; what fails stays for the next sync.
    private func cleanUp() async {
        guard let store else { return } // which PCs are paired isn't known yet
        for (pc, base) in leftAtRelay {
            guard let url = RelayURL.check(base), let k = PushSeeds.get(pc) else {
                leftAtRelay[pc] = nil
                continue
            }
            if inUse(pc, at: base) { continue } // sync registers it there again
            do { try await RelayClient(base: url, key: k).unregister() } catch {
                guard (error as? APIError)?.status == 404 else { continue } // 404: gone already
            }
            guard !inUse(pc, at: base) else { continue } // paired or turned on again meanwhile
            leftAtRelay[pc] = nil
            if !on || store.agent(pc) == nil { PushSeeds.delete(pc) }
        }
        guard !on else { return }
        for pc in leftAtPCs {
            guard let a = store.agent(pc) else {
                leftAtPCs.remove(pc)
                continue
            }
            if await Self.leave(store.client(a)), !on { leftAtPCs.remove(pc) }
        }
    }

    private func inUse(_ pc: String, at base: String) -> Bool {
        on && store?.agent(pc) != nil && RelayURL.check(relay)?.absoluteString == base
    }

    /// The PC forgot this iPhone's push key, or never had one, or doesn't know this iPhone.
    private static func leave(_ c: AgentClient) async -> Bool {
        do {
            try await c.deletePush()
            return true
        } catch {
            return [401, 403, 404].contains((error as? APIError)?.status)
        }
    }

    /// Paired (again): the PC starts without this iPhone's push key, even if nothing else changed.
    func paired() {
        guard on else { return }
        defaults.removeObject(forKey: "push.synced")
        Task { await sync(force: true) }
    }

    // MARK: switching

    func turnOn() async {
        guard Self.available else { status = "This build has no push notifications."; return }
        guard let url = RelayURL.check(relay) else {
            status = "Type the relay's https:// address."
            return
        }
        guard PushBoxKey.loadOrCreate() != nil else {
            status = "This build of Orbithread can't use push: it must be signed with push turned on (docs/spikes/IOS-PUSH.md)."
            return
        }
        let granted = (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])) ?? false
        guard granted else {
            status = "Allow notifications for Orbithread in iPhone Settings first."
            return
        }
        relay = url.absoluteString
        defaults.set(relay, forKey: "push.relay")
        on = true
        defaults.set(true, forKey: "push.on")
        status = "Waiting for Apple…"
        UIApplication.shared.registerForRemoteNotifications()
        AgentCallCenter.shared.start()
    }

    func turnOff() async {
        on = false
        defaults.set(false, forKey: "push.on")
        UIApplication.shared.unregisterForRemoteNotifications()
        AgentCallCenter.shared.stop()
        working = true
        if let base = RelayURL.check(relay) {
            // Registered with the relay but refused by the PC: it isn't in the pairs, its key is there all the same.
            for pc in Set(PushPairs.all().values).union(store?.agents.map(\.id) ?? []) where PushSeeds.get(pc) != nil {
                leftAtRelay[pc] = base.absoluteString
            }
        }
        leftAtPCs = Set(store?.agents.map(\.id) ?? [])
        // From here on nothing that still arrives can be read or shown.
        PushPairs.clear()
        PushBoxKey.delete()
        defaults.removeObject(forKey: "push.synced")
        await cleanUp()
        working = false
        status = nil
    }

    // MARK: registration

    func gotToken(_ d: Data) {
        token = d.map { String(format: "%02x", $0) }.joined()
        Task { await sync(force: false) }
    }

    func failedToken(_ e: Error) {
        status = "Apple didn't give Orbithread a push address: \(e.localizedDescription)"
    }

    /// Registers this iPhone with the relay and every paired PC, and forgets PCs that were unpaired. Skipped when
    /// nothing changed since the last time (the same token, relay and PCs, under a day ago).
    func sync(force: Bool) async {
        if !working, !leftAtRelay.isEmpty || (!on && !leftAtPCs.isEmpty) { await cleanUp() }
        guard on, let token, let store, let base = RelayURL.check(relay), let box = PushBoxKey.loadOrCreate() else { return }
        guard !working else {
            again = true
            return
        }
        let voip = AgentCallCenter.shared.token
        let pcs = store.agents.map(\.id).sorted()
        let extra = enabledKinds
        PushPairs.saveKinds(extra)
        let stamp = ([token, voip ?? "-", base.absoluteString, extra.joined(separator: "|")] + pcs).joined(separator: ",")
        if !force, defaults.string(forKey: "push.synced") == stamp,
           Date().timeIntervalSince1970 - defaults.double(forKey: "push.syncedAt") < 86400 { return }
        working = true
        defer {
            working = false
            if again {
                again = false
                Task { await sync(force: false) }
            }
        }
        let env = APNsEnvironment.from(provision: Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision").flatMap { try? Data(contentsOf: $0) })
        var pairs = PushPairs.all()
        var problems: [String] = []
        // PCs removed from this iPhone: their relay address goes.
        for (to, pc) in pairs where !pcs.contains(pc) {
            if PushSeeds.get(pc) != nil { leftAtRelay[pc] = base.absoluteString }
            pairs[to] = nil
        }
        await cleanUp()
        for a in store.agents {
            guard let k = PushSeeds.loadOrCreate(a.id) else { problems.append("\(a.name): the keychain refused the key"); continue }
            do {
                try await RelayClient(base: base, key: k).register(token: token, voip: voip, env: env)
                if leftAtRelay[a.id] == base.absoluteString { leftAtRelay[a.id] = nil }
                leftAtPCs.remove(a.id)
                let r = try await store.client(a).putPush(PushRegisterRequest(relay: base.absoluteString, key: Base64URL.encode(k.rawRepresentation),
                                                                              box: Base64URL.encode(box.publicKey.rawRepresentation), kinds: extra))
                pairs[r.to] = a.id
                if !extra.isEmpty && r.extraKinds != true {
                    problems.append("Update Orbithread on \(a.name) for the new alerts.")
                }
                if r.on == false { problems.append("Turn on iPhone push in Orbithread on \(a.name) (Settings → Labs)") }
            } catch let e as APIError where e.status == 409 {
                problems.append("Turn on iPhone push in Orbithread on \(a.name) (Settings → Labs)")
            } catch {
                problems.append("\(a.name): \(error.localizedDescription)")
            }
        }
        PushPairs.save(pairs)
        status = problems.isEmpty ? "On for \(store.agents.count == 1 ? "1 PC" : "\(store.agents.count) PCs")" : problems.joined(separator: "\n")
        if problems.isEmpty {
            defaults.set(stamp, forKey: "push.synced")
            defaults.set(Date().timeIntervalSince1970, forKey: "push.syncedAt")
        }
    }

    // MARK: UNUserNotificationCenterDelegate

    /// While Orbit is open its own inbox shows what PCs send; a push still shows, and a ring plays.
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        // Turn Orbit off: a push that still arrives (its relay didn't hear the unregister) shows nothing while open.
        guard !OrbitOff.isOff else { return [] }
        if let m = PushBox.opened(userInfo: notification.request.content.userInfo), ExtraPush(rawValue: m.k) != nil {
            if !PushPairs.allows(m) || notification.request.content.interruptionLevel == .passive { return [] }
            if await store?.inbox.history.has(m.id) == true { return [] }
        }
        return [.banner, .list, .sound]
    }

    /// An answer button or Reply: the answer goes to the PC that asked (iOS keeps Orbit running until it is sent), and
    /// one that didn't get there says so. A tapped question opens, a tapped link opens in the browser. Only what the
    /// sealed box says counts (PushBox.opened): a notification whose box doesn't open (a relay's own, or one the
    /// extension didn't fill in) opens Orbit and nothing else.
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        let content = response.notification.request.content
        guard let m = PushBox.opened(userInfo: content.userInfo) else { return }
        if let p = PushContent.of(m), let answer = PushNotification.answer(response, to: p) {
            // the buttons must be this question's own (its category is made from its options)
            guard !p.category.isEmpty, content.categoryIdentifier == p.category else { return }
            await send(answer, to: m, content: content)
            return
        }
        guard response.actionIdentifier == UNNotificationDefaultActionIdentifier else { return }
        if m.k == "question" || m.k == "call" {
            await open(pc: m.pc, id: m.id)
        } else if m.k == "link", let link = m.b.flatMap(URL.init(string:)), ["http", "https"].contains(link.scheme?.lowercased() ?? "") {
            _ = await UIApplication.shared.open(link)
        }
    }

    private func send(_ answer: String, to m: PushMessage, content: UNNotificationContent) async {
        guard !AppGroup.readSwitches() else { return }
        let pc = m.pn ?? "Your PC"
        let failure: AnswerFailure
        if let c = await reach(m.pc) {
            do {
                _ = try await c.answer(m.id, answer)
                AgentCallCenter.shared.closed(pc: m.pc, id: m.id)
                await store?.loadAgentMessages()
                return
            } catch { failure = AnswerFailure.of(error, pc: pc) }
        } else {
            failure = .notSent(Away.notHomeText(pc))
        }
        // The same question again with what went wrong; its buttons only while it can still be answered.
        guard let n = content.mutableCopy() as? UNMutableNotificationContent else { return }
        n.title = failure.closed ? "Too late to answer" : "Your answer wasn’t sent"
        n.subtitle = m.t
        n.body = failure.text(pc: pc)
        if failure.closed { n.categoryIdentifier = "" }
        try? await UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "answer." + m.id, content: n, trigger: nil))
    }
}
