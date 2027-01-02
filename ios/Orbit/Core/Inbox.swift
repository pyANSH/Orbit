// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Something a PC sent this iPhone (PROTOCOL 10), kept in the Inbox (InboxHistory). Nothing is applied by itself: a clip
/// is copied, a link opened, only when the user taps it.
struct Received: Identifiable, Equatable {
    enum Kind: String, Codable { case clipboard, link, text, alert, file }
    var id: String
    var kind: Kind
    var from: String
    var title: String
    var text: String
    /// A one-time code or other secret: no preview, the copy expires, and it leaves the list once copied.
    var sensitive: Bool
    var time: Date
    /// The device that sent it.
    var fromId: String? = nil
    var read = false
    /// A file: where it was saved.
    var file: SavedFile? = nil
    /// The message it came in (a clipboard's), and when it arrived here: its `ack` (PROTOCOL 50) goes out on Copy. Only
    /// while the app runs: the `ack` counts for some seconds.
    var source: Msg? = nil
    var arrived: Date? = nil
}

extension Received: Codable {
    private enum CodingKeys: String, CodingKey { case id, kind, from, title, text, sensitive, time, fromId, read, file }

    init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        self.init(id: try c.decode(String.self, forKey: .id), kind: try c.decode(Kind.self, forKey: .kind),
                  from: try c.decode(String.self, forKey: .from), title: try c.decode(String.self, forKey: .title),
                  text: try c.decode(String.self, forKey: .text), sensitive: try c.decode(Bool.self, forKey: .sensitive),
                  time: try c.decode(Date.self, forKey: .time), fromId: try c.decodeIfPresent(String.self, forKey: .fromId),
                  read: try c.decodeIfPresent(Bool.self, forKey: .read) ?? false,
                  file: try c.decodeIfPresent(SavedFile.self, forKey: .file))
    }
}

/// The iPhone's side of the PCs' message queue. iOS suspends the app in the background, so it reads the queue
/// (`GET /api/inbox`) only while it is open; messages wait on the PC for up to 10 minutes (ring: 2 minutes).
struct InboxState: Equatable {
    /// What PCs sent, kept for the next start.
    var history: InboxHistory
    private(set) var ringingFrom: String?
    private(set) var ringUntil: Date?
    /// The `ring` that started the current ring and when it arrived: its `ack` goes out once the sound plays.
    private(set) var ringMsg: Msg?
    private(set) var ringAt: Date?
    /// Files PCs sent (newest last); the app fetches them (TransferCenter), and they are in `history` once saved.
    private(set) var files: [IncomingShare] = []
    private var seen: [String] = []
    /// The newest automatic clip not yet put on the clipboard (ClipSync); Store takes it.
    private(set) var autoClip: AutoClip?
    private var picture: SharedPicture?

    mutating func takePicture() -> SharedPicture? {
        defer { picture = nil }
        return picture
    }

    init(history: InboxHistory = InboxHistory()) {
        self.history = history
    }

    var received: [Received] { history.items }

    static let ringFor: TimeInterval = 30

    /// Applies new messages (several PCs may deliver the same one: deduplicated by id).
    mutating func apply(_ msgs: [Msg], now: Date, pc: String? = nil) {
        for m in msgs where !seen.contains(m.id) && !history.has(m.id) {
            seen.append(m.id)
            if seen.count > 500 { seen.removeFirst(seen.count - 500) }
            let from = m.fromName?.isEmpty == false ? m.fromName! : "Your PC"
            let time = min(IDs.parseDate(m.time) ?? now, now) // a PC whose clock is ahead doesn't stay on top
            let b = m.body ?? MsgBody()
            switch m.type {
            case "pc_shot",
                 "clipboard" where b.image != nil:
                guard let p = SharedPicture(m, now: now), p.enabled else { continue }
                if p.screenshot {
                    history.queueShot(p, now: now)
                } else {
                    history.handled(m.id, now: now)
                    autoClip = nil
                    picture = p
                }
            case "clipboard":
                guard let t = b.text, !t.isEmpty else { continue }
                // Clipboard sync on: a device's automatic clip goes on the clipboard by itself (no item, no toast).
                if b.auto == true, b.sensitive != true, Features.isOn("clipboard"), !OrbitOff.isOff {
                    picture = nil
                    autoClip = AutoClip(text: t, hash: b.hash, msg: m, arrived: now)
                    history.handled(m.id, now: now)
                    continue
                }
                history.add(Received(id: m.id, kind: .clipboard, from: from, title: "Clipboard", text: t, sensitive: b.sensitive ?? false, time: time,
                             fromId: m.from, source: m, arrived: now), now: now)
            case "share":
                switch b.kind {
                case "url":
                    guard let u = b.url, Self.isWebLink(u) else { continue }
                    history.add(Received(id: m.id, kind: .link, from: from, title: b.title ?? "Link", text: u, sensitive: false, time: time, fromId: m.from), now: now)
                case "text":
                    guard let t = b.text, !t.isEmpty else { continue }
                    history.add(Received(id: m.id, kind: .text, from: from, title: "Text", text: t, sensitive: false, time: time, fromId: m.from), now: now)
                case "file":
                    guard let f = IncomingShare.parse(m), !history.refused(f) else { continue }
                    history.handled(f.id, now: now)
                    files.append(f)
                    if files.count > 200 { files.removeFirst(files.count - 200) }
                default:
                    continue
                }
            case "left_behind":
                guard !OrbitOff.isOff, Features.isOn("alerts"), b.on == true, let item = b.item, !item.isEmpty else { continue }
                history.add(Received(id: m.id, kind: .alert, from: from, title: "Left behind", text: String(item.prefix(80)),
                                     sensitive: false, time: time, fromId: m.from), now: now)
            case "notification":
                // A PC notification, never another phone's notification mirror.
                guard !OrbitOff.isOff, let pc, pc == m.from, m.relayedBy?.isEmpty != false, b.live != true,
                      b.title != nil || b.text != nil else { continue }
                history.add(Received(id: m.id, kind: .alert, from: from, title: b.title ?? "Orbithread activity", text: b.text ?? "",
                                     sensitive: b.sensitive ?? false, time: time, fromId: m.from), now: now)
            case "alert":
                let title = b.title ?? "Alert"
                history.add(Received(id: m.id, kind: .alert, from: from, title: title, text: b.text ?? "", sensitive: false, time: time, fromId: m.from), now: now)
            case "ring":
                guard b.target == nil, now.timeIntervalSince(time) < 120 else { continue } // an accessory's ring isn't ours
                guard Features.isOn("find"), !OrbitOff.isOff else { continue } // Features: Find off doesn't ring
                ringingFrom = from
                ringUntil = now.addingTimeInterval(Self.ringFor)
                ringMsg = m
                ringAt = now
            case "media_link":
                // The PC's camera viewer asks for this iPhone's camera (CameraLink); Store checks the PC is paired.
                guard !OrbitOff.isOff else { continue } // CameraCenter tells the PC if the feature is off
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

    /// Links open only http(s) (PROTOCOL 19.6), and only when the user taps them.
    static func isWebLink(_ s: String) -> Bool {
        guard s.count <= 4096, let u = URL(string: s), let scheme = u.scheme?.lowercased(), let host = u.host, !host.isEmpty else { return false }
        return scheme == "https" || scheme == "http"
    }

    /// A message from this iPhone (the agent fills in `from` and `fromName`; PROTOCOL 19.3).
    static func outgoing(type: String, to: String, body: MsgBody, from: String, now: Date) -> Msg {
        Msg(id: IDs.hex(8), type: type, from: from, fromName: nil, to: to, time: IDs.iso(now), body: body)
    }

    /// Send clipboard preserves even a URL as copied text. Send and the share extension offer links to open.
    static func outgoingText(_ text: String, to: String, from: String, now: Date, clipboard: Bool = false) -> Msg {
        if clipboard {
            return outgoing(type: "clipboard", to: to, body: MsgBody(text: text), from: from, now: now)
        }
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if !t.contains(where: { $0.isWhitespace }), isWebLink(t) {
            return outgoing(type: "share", to: to, body: MsgBody(kind: "url", url: t), from: from, now: now)
        }
        return outgoing(type: "share", to: to, body: MsgBody(text: t, kind: "text"), from: from, now: now)
    }
}

extension Msg {
    var extraPush: ExtraPush? {
        switch type {
        case "alert": return body?.kind == "app" ? .notification : .alert
        case "left_behind": return body?.on == true ? .leftBehind : nil
        case "notification": return body?.live == true ? nil : .notification
        default: return nil
        }
    }
}
