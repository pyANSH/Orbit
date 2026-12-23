// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Turn Orbit off (docs/FEATURES.md, PROTOCOL 11.1): one switch on this iPhone, kept in the App Group's defaults so the
/// widgets, the shortcuts and the share extension see it too. It stays off over a restart, with no timer. While off,
/// every request to a PC is refused where it is built (AgentClient.request), the 10 s refresh doesn't run, the mic and
/// screen sessions are closed, nothing received is shown and nothing rings; push is unregistered. The goodbye report
/// (one per PC, at most `goodbyeSeconds`) is the only request let through, inside `$bypass`.
enum OrbitOff {
    static let key = "orbit.off"
    static let message = "Orbithread is off"
    static let goodbyeSeconds: Double = 2
    /// Push was on when Orbit went off: it is registered again when Orbit comes back on.
    static let pushKey = "orbit.off.push"

    /// Where the switch lives: each process sets the App Group's defaults at start (Store, the widgets, the share
    /// extension); tests use their own.
    static var store: UserDefaults = .standard
    private static let lock = NSLock()

    /// Set while the goodbye is being sent: only its own requests pass.
    @TaskLocal static var bypass = false

    static var isOff: Bool { store.bool(forKey: key) }

    /// Whether a request may go out now.
    static func allows() -> Bool { !isOff || bypass }

    /// Sets the switch; false when it already was (turning off twice tells the PCs once).
    @discardableResult
    static func set(_ off: Bool) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        if store.bool(forKey: key) == off { return false }
        store.set(off, forKey: key)
        return true
    }

    /// The goodbye: this iPhone's report with `off`, nothing else in it.
    static func goodbye(id: String, name: String, version: String, time: String) -> Report {
        Report(id: id, name: name, kind: "phone", os: "ios", version: version, battery: nil, time: time, off: true)
    }
}
