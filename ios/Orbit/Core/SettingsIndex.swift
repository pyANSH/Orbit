// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// The iPhone's Settings (SettingsView), as an index: each section and the settings in it, with a stable `id` (the
/// same ids as Android's index where it is the same setting). Only what the iPhone has is here.
/// Feature pages: a setting that names a feature lives on that feature's page (Settings → Features → its row), whose
/// section id is `page(feature)`; the index decides (CoreTests check every item with a feature is on its page).
enum SettingsIndex {
    struct Item: Equatable {
        let id: String
        let section: String
        let label: String
        /// The Features switch it belongs to (features.json id), or nil: off hides it.
        var feature: String? = nil
    }

    static let items: [Item] = [
        // The first rows of Settings (OrbitPower.swift); never a feature's.
        Item(id: "orbit-off", section: "power", label: "Turn Orbithread off"),
        Item(id: "features", section: "features", label: "Features"),
        Item(id: "paired-pcs", section: "pcs", label: "Paired PCs"),
        Item(id: "home-look", section: "home", label: "Home look"),
        Item(id: "home-network", section: "connections", label: "Home network"),
        Item(id: "permissions", section: "privacy", label: "Permissions and privacy"),
        Item(id: "push", section: SettingsIndex.page("push"), label: "Notifications while closed", feature: "push"),
        Item(id: "name", section: "phone", label: "Name"),
        Item(id: "orbit-id", section: "phone", label: "Orbithread ID"),
        Item(id: "version", section: "phone", label: "Version"),
        Item(id: "tour", section: "about", label: "Take the tour"),
        Item(id: "licences", section: "about", label: "Licence"),
        Item(id: "privacy-page", section: "about", label: "Privacy"),
        Item(id: "source", section: "about", label: "Source code"),
    ]

    /// A feature's page: its switch, its line and the settings whose item names it.
    static func page(_ feature: String) -> String { "feature:" + feature }

    /// The feature of page `section`, or nil when it is a section of Settings' list.
    static func feature(ofPage section: String) -> String? {
        section.hasPrefix("feature:") ? String(section.dropFirst("feature:".count)) : nil
    }

    /// The sections whose rows all moved to a feature's page, and where they went: Settings no longer draws them.
    static let moved: [String: String] = ["push": SettingsIndex.page("push")]

    /// Where a section id opens now: itself, or the page that took its rows.
    static func resolve(_ section: String) -> String { moved[section] ?? section }

    /// The settings of `section` showing now, in index order: all of them, except those of a feature that is `off`
    /// (Features).
    static func shown(_ section: String, off: Set<String> = []) -> [Item] {
        items.filter { $0.section == section && !($0.feature.map(off.contains) ?? false) }
    }
}
