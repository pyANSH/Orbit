// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Automatic clipboard sync on the iPhone (PROTOCOL 15), while Orbit is open: iOS lets an app read the clipboard
/// only while it is in front, so text copied elsewhere goes to your devices when you come back to Orbit (and as you
/// copy while it is open), and a device's automatic clip lands on this iPhone's clipboard without a tap. Echo
/// suppression: a text whose hash is the last one this iPhone received or sent is never sent again.
struct ClipSync: Equatable {
    static let maxBytes = 1 << 20
    /// The pasteboard type password managers mark a secret with (nspasteboard.org): never sent.
    static let concealedType = "org.nspasteboard.ConcealedType"

    /// Marks a clip that comes from another Apple device: reading it waits for that device.
    static let remoteType = "com.apple.is-remote-clipboard"

    /// Whether iOS asked the person before a read that took `waited`. Nobody answers in under 0.4 s. Nil for a clip
    /// from another Apple device, where the time says nothing.
    static func asked(waited: Duration, types: [String]) -> Bool? {
        types.contains(remoteType) ? nil : waited > .milliseconds(400)
    }

    /// The last picture's PNG digest shares the text slot. A received picture also records the pasteboard
    /// change count, in case iOS re-encodes it.
    mutating func shouldSendPicture(_ digest: String, changeCount: Int) -> Bool {
        guard changeCount == lastChange, digest != lastHash else { return false }
        lastHash = digest
        return true
    }

    /// The hash of the last text or picture received or sent.
    private(set) var lastHash: String?
    /// The pasteboard's change count when Orbit last looked (nil: never, so the first look only records it).
    private(set) var lastChange: Int?

    init(lastHash: String? = nil, lastChange: Int? = nil) {
        self.lastHash = lastHash
        self.lastChange = lastChange
    }

    /// Whether the pasteboard changed since Orbit last looked; records `changeCount` either way. The first look
    /// ever only records it, so turning the feature on never sends what was copied long ago.
    mutating func changed(_ changeCount: Int) -> Bool {
        defer { lastChange = changeCount }
        guard let last = lastChange else { return false }
        return last != changeCount
    }

    /// Whether to send this text (read after `changed` said yes): text only, ≤ 1 MB, not marked secret, and not the
    /// text this iPhone just received or sent. A yes records its hash.
    mutating func shouldSend(_ text: String?, hash: String, types: [String]) -> Bool {
        guard let text, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              text.utf8.count <= Self.maxBytes, !types.contains(Self.concealedType), hash != lastHash else { return false }
        lastHash = hash
        return true
    }

    /// A text from a device was put on this iPhone's clipboard (at `changeCount`), by itself or with Copy: not sent back.
    mutating func received(hash: String, changeCount: Int) {
        lastHash = hash
        lastChange = changeCount
    }

    /// The message for an automatic clip: to every device, through a paired PC.
    static func message(_ text: String, hash: String, from: String, now: Date) -> Msg {
        InboxState.outgoing(type: "clipboard", to: "*", body: MsgBody(text: text, auto: true, hash: hash), from: from, now: now)
    }
}

/// A device's automatic clip waiting to be put on the clipboard (Store applies it, PROTOCOL 15 "Receiver").
struct AutoClip: Equatable {
    var text: String
    var hash: String?
    var msg: Msg
    var arrived: Date
}
