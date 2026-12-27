// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import Observation

/// What was opened or run last, kept on this iPhone (Core/SearchRecents.swift says what of it).
@MainActor
@Observable
final class SearchHistory {
    private static let key = "search.recents"
    private(set) var list: SearchRecents

    init() {
        list = UserDefaults.standard.data(forKey: Self.key).map { SearchRecents(stored: $0, now: Date()) } ?? SearchRecents()
    }

    func add(_ t: SearchTarget) {
        list.add(t, now: Date())
        UserDefaults.standard.set(try? list.data(), forKey: Self.key)
    }

    func clear() {
        list.clear()
        UserDefaults.standard.removeObject(forKey: Self.key)
    }
}
