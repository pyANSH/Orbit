// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Something a PC sent this iPhone (PROTOCOL 10), shown in the Inbox and on the PC's page until the user acts on it.
/// Nothing is applied by itself: a clip is copied, a link opened, only when the user taps it.
struct Received: Identifiable, Equatable, Codable {
    enum Kind: String, Codable { case clipboard, link, text, alert, file }
    var id: String
    var kind: Kind
    var from: String
    var title: String
    var text: String
    /// A one-time code or other secret: no preview, and the copy expires.
    var sensitive: Bool
    var time: Date
    /// The message it came in (a clipboard's), and when it arrived here: its `ack` (PROTOCOL 50) goes out on Copy.
    var source: Msg? = nil
    var arrived: Date? = nil

    /// What `device` sent. The sender's id is only known until the next start; after that its name has to do.
    static func sent(by device: Device, in list: [Received]) -> [Received] {
        list.filter { $0.source?.from.map { $0 == device.id } ?? ($0.from == device.name) }
    }

    /// What is written for the next start: nothing secret, nothing older than a day, and without the message it came
    /// in (its `ack` only counts for some seconds).
    static func kept(_ list: [Received], now: Date) -> [Received] {
        list.filter { !$0.sensitive && now.timeIntervalSince($0.time) < Transfers.keepPart }.map {
            var r = $0
            r.source = nil
            r.arrived = nil
            return r
        }
    }
}

/// The iPhone's side of the PCs' message queue. iOS suspends the app in the background, so it reads the queue
/// (`GET /api/inbox`) only while it is open; messages wait on the PC for up to 10 minutes (ring: 2 minutes).
struct InboxState: Equatable {
    private(set) var received: [Received] = []
    private(set) var ringingFrom: String?
    private(set) var ringUntil: Date?
    /// The `ring` that started the current ring and when it arrived: its `ack` goes out once the sound plays.
    private(set) var ringMsg: Msg?
    private(set) var ringAt: Date?
    /// Files PCs sent (newest last); the app fetches them (TransferCenter), so they aren't in `received`.
    private(set) var files: [IncomingShare] = []
    private var seen: [String] = []
    /// The newest automatic clip not yet put on the clipboard (ClipSync); Store takes it.
    private(set) var autoClip: AutoClip?

    /// `received`: what was still there when Orbit last ran. The PCs don't have it any more.
    init(received: [Received] = []) {
        self.received = received
        seen = received.map(\.id)
    }

    static let keep = 20
    static let ringFor: TimeInterval = 30

    /// Applies new messages (several PCs may deliver the same one: deduplicated by id).
    mutating func apply(_ msgs: [Msg], now: Date) {
        for m in msgs where !seen.contains(m.id) {
            seen.append(m.id)
            if seen.count > 500 { seen.removeFirst(seen.count - 500) }
            let from = m.fromName?.isEmpty == false ? m.fromName! : "Your PC"
            let time = IDs.parseDate(m.time) ?? now
            let b = m.body ?? MsgBody()
            switch m.type {
            case "clipboard":
                guard let t = b.text, !t.isEmpty else { continue }
                // Clipboard sync on: a device's automatic clip goes on the clipboard by itself (no item, no toast).
                if b.auto == true, b.sensitive != true, Features.isOn("clipboard"), !OrbitOff.isOff {
                    autoClip = AutoClip(text: t, hash: b.hash, msg: m, arrived: now)
                    continue
                }
                add(Received(id: m.id, kind: .clipboard, from: from, title: "Clipboard", text: t, sensitive: b.sensitive ?? false, time: time,
                             source: m, arrived: now))
            case "share":
                switch b.kind {
                case "url":
                    guard let u = b.url, Self.isWebLink(u) else { continue }
                    add(Received(id: m.id, kind: .link, from: from, title: b.title ?? "Link", text: u, sensitive: false, time: time))
                case "text":
                    guard let t = b.text, !t.isEmpty else { continue }
                    add(Received(id: m.id, kind: .text, from: from, title: "Text", text: t, sensitive: false, time: time))
                case "file":
                    guard let f = IncomingShare.parse(m) else { continue }
                    files.append(f)
                    if files.count > 200 { files.removeFirst(files.count - 200) }
                default:
                    continue
                }
            case "alert":
                let title = b.title ?? "Alert"
                add(Received(id: m.id, kind: .alert, from: from, title: title, text: b.text ?? "", sensitive: false, time: time))
            case "ring":
                guard b.target == nil, now.timeIntervalSince(time) < 120 else { continue } // an accessory's ring isn't ours
                guard Features.isOn("find"), !OrbitOff.isOff else { continue } // Features: Find off doesn't ring
                ringingFrom = from
                ringUntil = now.addingTimeInterval(Self.ringFor)
                ringMsg = m
                ringAt = now
            case "media_link":
                // The PC's camera viewer asks for this iPhone's camera (CameraLink); Store checks the PC is paired.
                guard Features.isOn("phone-mic"), !OrbitOff.isOff else { continue }
                mediaLinks.append(m)
                if mediaLinks.count > 8 { mediaLinks.removeFirst(mediaLinks.count - 8) }
            case "agent_call", "agent_call_end":
                // The agent messages say which question it is and whether it is still open (AgentCalls): read them now.
                agentCallChanged = true
            case "ring_stop":
                guard b.target == nil else { continue }
                stopRinging()
            default:
                continue
            }
        }
    }

    /// `media_link` messages not yet handled (CameraLink); Store takes them.
    private(set) var mediaLinks: [Msg] = []

    mutating func takeMediaLinks() -> [Msg] {
        defer { mediaLinks = [] }
        return mediaLinks
    }

    /// An agent's call started or ended since this was last asked.
    private(set) var agentCallChanged = false

    mutating func takeAgentCallChange() -> Bool {
        defer { agentCallChanged = false }
        return agentCallChanged
    }

    /// The automatic clip to put on the clipboard, once.
    mutating func takeAutoClip() -> AutoClip? {
        defer { autoClip = nil }
        return autoClip
    }

    mutating func stopRinging() {
        ringingFrom = nil
        ringUntil = nil
        ringMsg = nil
        ringAt = nil
    }

    /// The ring to confirm, once: the sound has started (RingView). Nil when there is none or it was taken.
    mutating func takeRing() -> (msg: Msg, at: Date)? {
        guard let m = ringMsg, let at = ringAt else { return nil }
        ringMsg = nil
        ringAt = nil
        return (m, at)
    }

    /// Whether the ring is still on at `now` (it stops by itself after 30 s, like on Android).
    func isRinging(_ now: Date) -> Bool {
        guard let u = ringUntil else { return false }
        return now < u
    }

    mutating func remove(_ id: String) {
        received.removeAll { $0.id == id }
    }

    private mutating func add(_ r: Received) {
        received.insert(r, at: 0)
        if received.count > Self.keep { received.removeLast(received.count - Self.keep) }
    }

    /// Links open only http(s) (PROTOCOL 19.6), and only when the user taps them.
    static func isWebLink(_ s: String) -> Bool {
        guard s.count <= 4096, let u = URL(string: s), let scheme = u.scheme?.lowercased(), let host = u.host, !host.isEmpty else { return false }
        return scheme == "https" || scheme == "http"
    }

    /// A message from this iPhone (the agent fills in `from` and `fromName`; PROTOCOL 19.3).
    static func outgoing(type: String, to: String, body: MsgBody, from: String, now: Date) -> Msg {
        Msg(id: IDs.hex(8), type: type, from: from, fromName: nil, to: to, time: IDs.iso(now), body: body)
    }

    /// What the iPhone sends for a piece of text: a web link goes as a link (the PC offers to open it), anything
    /// else as clipboard text.
    static func outgoingText(_ text: String, to: String, from: String, now: Date) -> Msg {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if !t.contains(where: { $0.isWhitespace }), isWebLink(t) {
            return outgoing(type: "share", to: to, body: MsgBody(kind: "url", url: t), from: from, now: now)
        }
        return outgoing(type: "clipboard", to: to, body: MsgBody(text: text), from: from, now: now)
    }
}
