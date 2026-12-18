// SPDX-License-Identifier: GPL-3.0-or-later
import CryptoKit
import Foundation
import Security

// iPhone push (docs/PROTOCOL.md 44): the crypto and the keychain items the app and the Notification Service
// Extension share. Built into both targets (project.yml). The shared items live in the keychain access group
// `<team>.dev.orbit.shared` (Info.plist key OrbitKeychainGroup), which only exists in a build signed with
// Push.entitlements; without it every write here fails and push stays off.

enum PushKeychain {
    private static let service = "dev.orbit.push"

    /// "<team prefix>dev.orbit.shared" from Info.plist; nil in an unsigned build.
    static var group: String? {
        guard let g = Bundle.main.object(forInfoDictionaryKey: "OrbitKeychainGroup") as? String,
              !g.hasPrefix("."), g.contains(".") else { return nil }
        return g
    }

    private static func base(_ account: String) -> [String: Any]? {
        guard let group else { return nil }
        return [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecAttrAccessGroup as String: group,
        ]
    }

    static func get(_ account: String) -> Data? {
        guard var q = base(account) else { return nil }
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess else { return nil }
        return out as? Data
    }

    /// Stores d (this device only, readable after the first unlock, so a push on a locked iPhone can be opened).
    @discardableResult
    static func set(_ d: Data, for account: String) -> Bool {
        guard var q = base(account) else { return false }
        SecItemDelete(q as CFDictionary)
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        q[kSecValueData as String] = d
        return SecItemAdd(q as CFDictionary, nil) == errSecSuccess
    }

    static func delete(_ account: String) {
        guard let q = base(account) else { return }
        SecItemDelete(q as CFDictionary)
    }
}

/// The phone's box key (X25519): PCs seal pushes to its public half; the private half never leaves this iPhone.
enum PushBoxKey {
    private static let account = "box"

    static func load() -> Curve25519.KeyAgreement.PrivateKey? {
        guard let raw = PushKeychain.get(account) else { return nil }
        return try? Curve25519.KeyAgreement.PrivateKey(rawRepresentation: raw)
    }

    /// The stored key, or a new one; nil when the keychain group isn't there.
    static func loadOrCreate() -> Curve25519.KeyAgreement.PrivateKey? {
        if let k = load() { return k }
        let k = Curve25519.KeyAgreement.PrivateKey()
        return PushKeychain.set(k.rawRepresentation, for: account) ? k : nil
    }

    static func delete() { PushKeychain.delete(account) }
}

/// Which PC each relay address belongs to (PROTOCOL 44.5: a push under address `to` must come from that PC), and
/// the pushes shown already.
enum PushPairs {
    private static let pairsAccount = "pairs"
    private static let seenAccount = "seen"

    /// to → PC device id.
    static func all() -> [String: String] {
        guard let d = PushKeychain.get(pairsAccount), let m = try? JSONDecoder().decode([String: String].self, from: d) else { return [:] }
        return m
    }

    static func save(_ m: [String: String]) {
        if m.isEmpty {
            PushKeychain.delete(pairsAccount)
        } else if let d = try? JSONEncoder().encode(m) {
            PushKeychain.set(d, for: pairsAccount)
        }
    }

    static func seen() -> [String] {
        guard let d = PushKeychain.get(seenAccount), let s = try? JSONDecoder().decode([String].self, from: d) else { return [] }
        return s
    }

    static func remember(_ key: String) {
        if let d = try? JSONEncoder().encode(PushRules.remember(key, in: seen())) { PushKeychain.set(d, for: seenAccount) }
    }

    static func clear() {
        PushKeychain.delete(pairsAccount)
        PushKeychain.delete(seenAccount)
    }
}

enum PushBox {
    static let info = Data("orbit-push v1".utf8)

    /// base64url(0x01 || enc (32) || ciphertext + tag) → the plaintext without its padding, for a push of kind
    /// ("alert") that arrived under pair address `to` (PROTOCOL 44.4).
    static func open(_ box: String, kind: String, to: String, key: Curve25519.KeyAgreement.PrivateKey) throws -> Data {
        guard let raw = Base64URL.decode(box), raw.count > 49, raw.first == 0x01 else { throw CryptoKitError.incorrectParameterSize }
        let enc = raw.subdata(in: raw.startIndex + 1..<raw.startIndex + 33)
        let ct = raw.subdata(in: raw.startIndex + 33..<raw.endIndex)
        var r = try HPKE.Recipient(privateKey: key, ciphersuite: .Curve25519_SHA256_ChachaPoly, info: info, encapsulatedKey: enc)
        var plain = try r.open(ct, authenticating: Data((kind + "\n" + to).utf8))
        while plain.last == 0x20 { plain.removeLast() }
        return plain
    }

    /// The pushed message, checked (PROTOCOL 44.5), or nil: then the placeholder stays and opening Orbit shows it.
    static func message(userInfo: [AnyHashable: Any], now: Date = Date()) -> PushMessage? {
        guard let box = userInfo["o"] as? String, let to = userInfo["t"] as? String, let key = PushBoxKey.load(),
              let plain = try? open(box, kind: "alert", to: to, key: key), let m = PushRules.decode(plain),
              PushRules.accept(m, pairPC: PushPairs.all()[to], now: now, seen: PushPairs.seen()) else { return nil }
        PushPairs.remember(m.seenKey)
        return m
    }

    /// The message a delivered notification came from, opened again when it is tapped or answered: from the PC of
    /// its pair and not expired (shown once already, so no seen check). nil for a notification without a box that
    /// opens; the plain "id", "pc", "k" and "url" keys a relay can set are never used.
    static func opened(userInfo: [AnyHashable: Any], now: Date = Date()) -> PushMessage? {
        guard let box = userInfo["o"] as? String, let to = userInfo["t"] as? String, let key = PushBoxKey.load(),
              let plain = try? open(box, kind: "alert", to: to, key: key), let m = PushRules.decode(plain),
              let pairPC = PushPairs.all()[to], m.pc == pairPC else { return nil }
        if let e = m.e, e > 0, e < Int64(now.timeIntervalSince1970) { return nil }
        return m
    }
}
