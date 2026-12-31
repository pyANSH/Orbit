// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

enum PhoneName {
    private static let key = "phone.name"

    static func read(_ defaults: UserDefaults, fallback: String) -> String {
        defaults.string(forKey: key) ?? fallback
    }

    // Pairing counts Unicode code points, including those in a composed character.
    static func valid(_ name: String) -> Bool {
        name.trimmingCharacters(in: .whitespacesAndNewlines).unicodeScalars.count <= 64
    }

    static func save(_ name: String, in defaults: UserDefaults) {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { defaults.removeObject(forKey: key) }
        else if valid(trimmed) { defaults.set(trimmed, forKey: key) }
    }
}
