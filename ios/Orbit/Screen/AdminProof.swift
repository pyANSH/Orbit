// SPDX-License-Identifier: GPL-3.0-or-later
import CommonCrypto
import CryptoKit
import Foundation

/// The answer to a PC's admin password challenge (PROTOCOL 48.4): HMAC-SHA256(key, "orbit-admin-v1" || nonce) with
/// key = PBKDF2-HMAC-SHA256(the password in Unicode NFC as UTF-8, salt, iter, 32 bytes). The password and the key
/// never leave the iPhone and aren't stored; a proof is good for its one nonce only.
enum AdminProof {
    /// Iteration counts this iPhone computes (the PC uses 600000); outside, the challenge isn't answered.
    static let iterations = 100_000...2_000_000

    /// The proof in base64; nil when the challenge can't be answered here. Takes a moment: call it off the main thread.
    static func prove(_ password: String, _ c: AdminChallenge) -> String? {
        guard iterations.contains(c.iter), !password.isEmpty, let salt = Data(base64Encoded: c.salt), !salt.isEmpty,
              let nonce = Data(base64Encoded: c.nonce), !nonce.isEmpty, let key = key(password, salt: salt, iter: c.iter) else { return nil }
        return proof(key: key, nonce: nonce)
    }

    static func proof(key: Data, nonce: Data) -> String {
        let mac = HMAC<SHA256>.authenticationCode(for: Data("orbit-admin-v1".utf8) + nonce, using: SymmetricKey(data: key))
        return Data(mac).base64EncodedString()
    }

    static func key(_ password: String, salt: Data, iter: Int) -> Data? {
        let pw = Array(password.precomposedStringWithCanonicalMapping.utf8)
        var out = [UInt8](repeating: 0, count: 32)
        let ok = pw.withUnsafeBytes { p in
            CCKeyDerivationPBKDF(CCPBKDFAlgorithm(kCCPBKDF2), p.bindMemory(to: CChar.self).baseAddress, pw.count, Array(salt), salt.count,
                                 CCPseudoRandomAlgorithm(kCCPRFHmacAlgSHA256), UInt32(iter), &out, out.count)
        }
        return ok == kCCSuccess ? Data(out) : nil
    }
}
