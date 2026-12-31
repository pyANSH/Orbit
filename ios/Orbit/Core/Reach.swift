// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Which PCs this iPhone can reach now, and what the device list may still claim about those it can't.
enum Reach {
    /// A device and the paired PC that listed it.
    struct Listed: Equatable {
        var device: Device
        var via: String
    }

    /// The device list after a refresh: what the PCs that answered said (`fresh`), then what is only known from PCs
    /// that didn't. Of those, a PC in `silent` (asked, no answer) and everything it listed is shown as offline: the
    /// last "Online" would be a guess. A PC that wasn't asked this time (it said to wait a minute) keeps what it said.
    static func merge(fresh: [Listed], old: [Listed], silent: Set<String>, paired: Set<String>, answered: Set<String>) -> [Listed] {
        let have = Set(fresh.map(\.device.id))
        return fresh + old.compactMap { l in
            // `via` is empty for a list kept from an older version: a paired PC speaks for itself.
            let from = l.via.isEmpty ? l.device.id : l.via
            guard !have.contains(l.device.id), !answered.contains(from) else { return nil }
            guard paired.contains(from) || (l.via.isEmpty && answered.isEmpty) else { return nil }
            guard silent.contains(from) || (l.via.isEmpty && !silent.isEmpty) else { return l }
            return Listed(device: offline(l.device), via: l.via)
        }
    }

    /// `d` as it is shown while nothing says it is on: nothing that is only true of a running device.
    static func offline(_ d: Device) -> Device {
        var o = d
        o.online = false
        if o.isAccessory { o.connected = false }
        o.media = nil
        o.volume = nil
        o.pending = nil
        o.network = nil
        o.codingMode = nil
        return o
    }

    /// The paired PC that can wake `device`: one that answers this iPhone, not the sleeping PC itself. The one that
    /// listed it (`via`) knows its network address, so it goes first. nil: nobody can send the signal now.
    static func waker(of device: String, via: String?, paired: [String], silent: Set<String>) -> String? {
        let awake = paired.filter { $0 != device && !silent.contains($0) }
        return awake.first { $0 == via } ?? awake.first
    }

    /// Why a paired PC's page offers nothing right now; nil when this iPhone reaches it. `failed`: what the last try
    /// ended with. `online`: another PC of yours says it is on.
    static func why(_ pc: String, failed: String?, online: Bool, needsPair: Bool, seen: String?) -> String? {
        if needsPair { return "\(pc) removed this iPhone. Pair it again: choose Add a phone there and scan the code." }
        guard let failed else { return nil }
        if online { return "\(pc) is on, but this iPhone can’t reach it. \(failed)" }
        let last = seen.map { " Last reached \($0)." } ?? ""
        return "\(pc) doesn’t answer. It may be off, asleep or on another network.\(last)"
    }
}
