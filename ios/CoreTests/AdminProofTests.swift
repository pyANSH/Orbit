// SPDX-License-Identifier: GPL-3.0-or-later
// AdminProof uses Apple's crypto, so it is in the app and not in OrbitCore: this runs with `ios/build.sh test` only.
#if !canImport(OrbitCore)
import XCTest
@testable import Orbit

final class AdminProofTests: XCTestCase {
    /// The agent makes the same proof from the same password (PROTOCOL 48.4).
    func testProof() throws {
        let salt = try XCTUnwrap(Data(base64Encoded: "AAECAwQFBgcICQoLDA0ODw=="))
        let nonce = try XCTUnwrap(Data(base64Encoded: "ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="))
        let key = try XCTUnwrap(AdminProof.key("orbit admin password", salt: salt, iter: 1000))
        XCTAssertEqual(key.map { String(format: "%02x", $0) }.joined(), "c0a72925968f91f52e60ca67901730693c8f82655e41560f64c548942fea908f")
        XCTAssertEqual(AdminProof.proof(key: key, nonce: nonce), "etoM65kBVvCwKIWMawOs42qdXKhtTEmdIVwxSG9zlqM=")
        XCTAssertNil(AdminProof.prove("orbit admin password", AdminChallenge(salt: "AAEC", iter: 1000, nonce: "ICEi")), "too few rounds")
    }
}
#endif
