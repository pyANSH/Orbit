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

    func register(token: String, env: String) async throws {
        let r = RelayRegistration(key: Base64URL.encode(key.publicKey.rawRepresentation), env: env, token: token)
        _ = try await send("PUT", "/v1/devices", body: try JSONEncoder().encode(r))
    }

    func unregister() async throws {
        _ = try await send("DELETE", "/v1/devices/\(PushSeeds.to(key))", body: nil)
    }
}

@MainActor
final class PushCenter: NSObject, ObservableObject, UNUserNotificationCenterDelegate {
    static let shared = PushCenter()

    private let defaults = UserDefaults.standard
    /// The PCs' Labs switches, or what went wrong, for Settings.
    @Published private(set) var status: String?
    @Published private(set) var working = false
    @Published private(set) var on: Bool
    @Published var relay: String
    private var token: String?
    /// Set by OrbitApp: the paired PCs and how to reach them.
    weak var store: Store?

    override init() {
        on = defaults.bool(forKey: "push.on")
        relay = defaults.string(forKey: "push.relay") ?? ""
        super.init()
    }

    /// Called at launch, before the app finishes launching, so answers and taps reach the app even when iOS started it
    /// in the background for one; the APNs token is asked for again (iOS hands out a new one now and then, and the
    /// relay must have the current one).
    func launch() {
        UNUserNotificationCenter.current().delegate = self
        if on { UIApplication.shared.registerForRemoteNotifications() }
    }

    /// The paired PC with this id, also before the home screen has made the store (a background launch).
    private func client(_ pc: String) -> AgentClient? {
        if let store, let a = store.agent(pc) { return store.client(a) }
        guard let d = defaults.data(forKey: "agents"), let all = try? JSONDecoder().decode([PairedAgent].self, from: d),
              let a = all.first(where: { $0.id == pc }) else { return nil }
        return AgentClient(host: a.host, port: a.port, token: TokenStore.get(a.id), name: a.name)
    }

    // MARK: switching

    func turnOn() async {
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
    }

    func turnOff() async {
        on = false
        defaults.set(false, forKey: "push.on")
        UIApplication.shared.unregisterForRemoteNotifications()
        working = true
        if let store {
            for a in store.agents { try? await store.client(a).deletePush() }
        }
        if let base = RelayURL.check(relay) {
            for pc in Set(PushPairs.all().values) {
                if let k = PushSeeds.get(pc) { try? await RelayClient(base: base, key: k).unregister() }
                PushSeeds.delete(pc)
            }
        }
        PushPairs.clear()
        PushBoxKey.delete()
        defaults.removeObject(forKey: "push.synced")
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
        guard on, let token, let store, let base = RelayURL.check(relay), let box = PushBoxKey.loadOrCreate(), !working else { return }
        let pcs = store.agents.map(\.id).sorted()
        let stamp = ([token, base.absoluteString] + pcs).joined(separator: ",")
        if !force, defaults.string(forKey: "push.synced") == stamp,
           Date().timeIntervalSince1970 - defaults.double(forKey: "push.syncedAt") < 86400 { return }
        working = true
        defer { working = false }
        let env = APNsEnvironment.from(provision: Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision").flatMap { try? Data(contentsOf: $0) })
        var pairs = PushPairs.all()
        var problems: [String] = []
        // PCs removed from this iPhone: their relay address goes.
        for (to, pc) in pairs where !pcs.contains(pc) {
            if let k = PushSeeds.get(pc) { try? await RelayClient(base: base, key: k).unregister() }
            PushSeeds.delete(pc)
            pairs[to] = nil
        }
        for a in store.agents {
            guard let k = PushSeeds.loadOrCreate(a.id) else { problems.append("\(a.name): the keychain refused the key"); continue }
            do {
                try await RelayClient(base: base, key: k).register(token: token, env: env)
                let r = try await store.client(a).putPush(PushRegisterRequest(relay: base.absoluteString, key: Base64URL.encode(k.rawRepresentation),
                                                                              box: Base64URL.encode(box.publicKey.rawRepresentation)))
                pairs[r.to] = a.id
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
        OrbitOff.isOff ? [] : [.banner, .list, .sound]
    }

    /// An answer button or Reply: the answer goes to the PC that asked (iOS keeps Orbit running until it is sent).
    /// A tapped link opens in the browser. Only what the sealed box says counts (PushBox.opened): a notification
    /// whose box doesn't open (a relay's own, or one the extension didn't fill in) opens Orbit and nothing else.
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        let content = response.notification.request.content
        guard let m = PushBox.opened(userInfo: content.userInfo) else { return }
        if let answer = PushNotification.answer(response) {
            // the buttons must be this question's own (its category is made from its options)
            guard let p = PushContent.of(m), !p.category.isEmpty, content.categoryIdentifier == p.category else { return }
            if let c = await client(m.pc) { _ = try? await c.answer(m.id, answer) }
            return
        }
        let link = m.k == "link" ? m.b.flatMap(URL.init(string:)) : nil
        if response.actionIdentifier == UNNotificationDefaultActionIdentifier, let link,
           ["http", "https"].contains(link.scheme?.lowercased() ?? "") {
            _ = await UIApplication.shared.open(link)
        }
    }
}
