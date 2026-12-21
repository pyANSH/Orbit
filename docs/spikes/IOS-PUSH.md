# iPhone push: how AI agents reach an iPhone that isn't open

Status: **decision proposed; phases 1 and 2 written, never run on an iPhone** (2026-12-22). Owner review needed on the items in
[Decisions for the owner](#decisions-for-the-owner).

Builds on the iOS research tickets in [../wayfinder/ios-app/](../wayfinder/ios-app/MAP.md): 02 (background budget),
03 (APNs without a hosted server), 04 (PC-side Bluetooth bridge), and answers the open ticket 10 (push decision).

## The problem

Orbithread's iPhone app works only while it is open. iOS suspends it seconds after it leaves the screen, and a suspended
app can't hold a socket, poll `/api/inbox` (PROTOCOL 11) or be reached over Tailscale. So an AI agent's `ask`,
`reach_me` or `call_me` never reaches an iPhone, and neither do phone notifications from other devices. Orbithread's
audience (developers running AI agents) is mostly iPhone and Mac, so this is the biggest gap in the product.

Since 4.8, agents ask their questions through Forge when it is installed, and Orbithread's `call_me` rings as a priority
call. Orbithread still carries every call and the questions that come to it ("Always Orbithread", or no Forge), so the iPhone
gap is mostly about calls; Forge reaching an iPhone is Forge's own problem and out of scope here.

The only way to wake a suspended iPhone app over the network is Apple's push service (APNs). APNs needs:

- an Apple Developer Program membership ($99 a year): free Apple IDs can't add the Push Notifications capability
  (ticket 03), and
- a sender that holds an APNs auth key (`.p8`) of the team that owns the app's bundle id. Only that team's key can
  push to the app ([token-based connection][apns-token]).

That is at odds with Orbithread's "no cloud, no account" model. This document picks the smallest server that keeps the
model honest: one that can't read anything, can't tell who you are, and that anyone can run.

## What Apple's documentation says (the facts the plan rests on)

| Fact | Source |
|---|---|
| Providers talk to `api.push.apple.com` (or `api.sandbox.push.apple.com`) over HTTP/2 and TLS 1.2+, `POST /3/device/<hex token>` | [Sending notification requests][apns-send] |
| Headers: `authorization: bearer <JWT>`, `apns-topic` (bundle id; `.voip` / `.push-type.liveactivity` suffix by type), `apns-push-type` (must match the payload), `apns-priority` 10 / 5 / 1, `apns-expiration` (0 = deliver once or never), `apns-collapse-id` ≤ 64 bytes | [Sending notification requests][apns-send] |
| Payload ≤ 4096 bytes; VoIP ≤ 5120 bytes | [Generating a remote notification][apns-payload] |
| JWT: header `{alg: ES256, kid}`, claims `{iss: team id, iat}`; refresh no more than every 20 and no less than every 60 minutes; older than an hour → 403 `ExpiredProviderToken`; too often → 429 `TooManyProviderTokenUpdates` | [Token-based connection][apns-token] |
| 410 `Unregistered` (with a `timestamp`) = stop sending to that token; 400 `BadDeviceToken`; 429 `TooManyRequests` = too many to one device; retry 5xx with back-off | [Handling responses][apns-resp] |
| A Notification Service Extension runs only for a push with a visible alert and `mutable-content: 1`, has about 30 seconds, and Apple's own example decrypts a secret message in it | [Modifying content][apns-nse] |
| Silencing a push in the extension needs the `com.apple.developer.usernotifications.filtering` entitlement, granted on request | [Filtering entitlement][filtering] |
| Since the iOS 13 SDK, PushKit VoIP pushes must be reported to CallKit as calls; an app that doesn't is terminated, and repeated failures stop VoIP delivery. Apple points apps that only need to decrypt to a Notification Service Extension instead | [Responding to VoIP notifications][pushkit], [pushRegistry(_:didReceiveIncomingPushWith:for:completion:)][pushkit-delegate] |
| Live Activity pushes use `<bundle>.push-type.liveactivity`, a per-activity push token (push-to-start tokens exist too), `content-state` matching the app's Codable type, decoded by the system, with an hourly budget for priority 10 | [ActivityKit push notifications][activitykit] |

Not verified here: whether CryptoKit runs comfortably inside a widget extension's view (needed for encrypted
Live Activity text, below), and whether Cloudflare Workers can reach APNs over HTTP/2 (ticket 03's open question).

## Options

| | (a) Own relay, E2E encrypted | (b) ntfy / third-party push | (c) No push: local notifications, background refresh | (d) PushKit + CallKit for `call_me` | (e) Live Activities |
|---|---|---|---|---|---|
| Reaches a suspended app | yes | into **their** app, not Orbithread's | no | yes, and launches the app | updates an activity the app started |
| Answer buttons, reply | yes (notification actions) | no (a link into Orbithread at best) | — | yes (the call UI, then the app) | no (tap opens the app) |
| Who can read it | only the phone | the service, unless the sender encrypts and their app can't decrypt anyway | — | only the phone (with (a)'s box) | the relay, unless the widget decrypts |
| Needs Apple membership | yes | no (their app's) | no | yes | yes |
| Fits "no cloud" | a server that sees nothing, self-hostable | a third party sees every message | fully | rides on (a) | rides on (a) |
| Verdict | **base layer** | fallback for self-builders without a paid account | insufficient | **phase 2, for calls only** | **phase 3** |

### (a) A tiny self-hostable relay ("orbit-relay")

Every sender of an APNs push to the official app needs the maintainer's key, so the key can't go on users' PCs
(a leaked key pushes to every Orbithread user; a topic-specific key limits it to Orbithread's topics but not to one user,
ticket 03). A relay holds the key and forwards only what it can't read:

- The **phone** keeps an X25519 "box" key and, per paired PC, an Ed25519 "pair" key. It registers its APNs tokens
  on the relay under the pair key's address and gives the PC the pair key and the box public key over the paired
  Tailscale link.
- The **PC** seals each message to the box key (HPKE) and posts it, signed with the pair key.
- The **relay** checks the signature, rate-limits, wraps the ciphertext in a fixed placeholder notification and
  sends it to APNs.
- The **Notification Service Extension** opens the box and replaces the placeholder with the real title, text and
  buttons.

The relay sees an opaque 22-character address, the APNs token, the ciphertext's length, the kind (alert / call /
update) and timing. It never sees the text, the agent, the PC's name or address, or the user's name. Answers don't
touch it: the phone answers the PC directly over Tailscale (`POST /api/agent/messages/{id}/answer`).

The proposal: the maintainer runs one relay for the official TestFlight / App Store build (decided 2026-12-22: none
runs for now, see [Decisions for the owner](#decisions-for-the-owner)). Anyone who builds the app under their
own team runs `orbit-relay` with their own key and bundle id; the phone tells each PC which relay it uses.

### (b) ntfy or another third-party push service

ntfy, Pushover and Bark deliver into **their own** app; only the bundle owner's key can wake Orbithread's app (ticket 03).
So an ntfy message can't show Orbithread's answer buttons, can't run Orbithread's extension and can't decrypt anything.
ntfy's self-hosted mode for iOS still forwards a "poll request" through ntfy.sh to wake its app, then the app polls
your server ([ntfy: iOS instant notifications][ntfy]); its docs don't mention end-to-end encryption.

Useful only as a **fallback for self-builders without a paid Apple account**: a PC could post "Claude asks: Deploy
now? — open Orbithread" to the user's own ntfy topic with an `orbit://agent/<id>` link. Not built; low priority.

### (c) Time-sensitive local notifications and background refresh only

Local notifications have to be scheduled by the app while it runs; it can't learn about a new question while
suspended. `BGAppRefreshTask` runs when iOS decides (up to 30 s, maybe never), background pushes are throttled to
a few an hour, and a Bluetooth LE link from the PC works only in range and dies with a force quit (ticket 02). A
question that waits minutes to hours, or never shows, defeats "reach me while I'm away". Keep background refresh
as a catch-up (fetch missed messages when iOS allows), never as the delivery path.

### (d) PushKit VoIP pushes + CallKit for `call_me`

Apple's rule fits `call_me` unusually well: a VoIP push **must** become a CallKit call ([pushkit-delegate]), and
`call_me` is literally "ring my phone with this question". CallKit gives the full-screen ringing UI on the lock
screen, which a notification can't, and respects the user's Do Not Disturb / Focus settings for calls.

Risks:

- **App Review**: guideline 2.5.4 limits background modes to their purpose (VoIP). A call with no audio may be
  rejected. Make it a real call: when the user answers, the app speaks the question (`AVSpeechSynthesizer`), lists
  the options and listens for the answer (Speech framework), with the full question on screen. "Your agent is
  calling" then is a voice call.
- Every VoIP push must ring. "Stop ringing" (answered on the PC) can't be a second VoIP push; the app, which
  PushKit launched, keeps a connection to the PC while ringing and ends the CallKit call itself.
- Apps sold in China have had to switch CallKit off since 2018 (Apple's notice to developers; check the current
  rule before submitting); there a call falls back to a time-sensitive alert.
- The ring still follows the silent switch. Breaking through Silent needs Critical Alerts (granted only for
  medical, home security and public safety, ticket 02); not pursued.

Ticket 03 ruled VoIP pushes out because Orbithread's *other* pushes aren't calls. That stays true: only `call_me` /
escalated questions use PushKit; everything else is an alert.

### (e) Live Activities / Dynamic Island for "agent working / needs you"

A Live Activity started by the app (or by push-to-start, iOS 17.2+) can show "Claude Code is working — 12 min" on
the lock screen and Dynamic Island and flip to "needs you" with a push-to-update. The system decodes the
`content-state` itself, so the relay would see it in plain text unless the widget decrypts it. Plan: send
`content-state: {"o": <box>}` and decrypt in the widget view with the same box key from the shared keychain; if
that proves unreliable, fall back to a content-state that holds only a state enum and a count (the relay then
sees "working → needs you" flips, never text). Use priority 5 for progress (no budget) and 10 only for "needs
you". The relay already supports `kind: "update"`; the PC side isn't wired.

## Recommendation

Build (a) as the base, add (d) for calls and (e) for agent status, and keep Android exactly as it is.

### Phases

1. **Relay + encrypted alerts** (this branch built the server side). `orbit-relay`, the box format, PC pushes for
   questions (when away) and calls (as time-sensitive alerts until phase 2). iOS: register for remote
   notifications, Notification Service Extension that decrypts, notification category with up to 4 answer
   buttons + text reply, answer over Tailscale from the notification action. TestFlight only.
2. **Calls through CallKit.** PushKit registration, VoIP token on the relay, `kind: "call"` already routed. The
   spoken question / spoken answer above. App Review submission decides whether this ships in the App Store build.
3. **Live Activities** for long agent runs (`report` progress, "needs you"), push-to-update through the relay.
4. **Nice to have:** Communication Notifications (agents shown as senders with an avatar, Focus "allowed people"),
   background refresh catch-up, ntfy fallback for unpaid self-builds, App Attest on registration (below).

### Entitlements and capabilities (iOS app)

| Capability / entitlement | Phase | Approval |
|---|---|---|
| Push Notifications (`aps-environment`) | 1 | automatic with a paid membership |
| Notification Service Extension target + App Group / keychain access group shared with the app | 1 | — |
| Time Sensitive Notifications (`com.apple.developer.usernotifications.time-sensitive`) | 1 | capability, no request |
| Background Modes: Voice over IP (+ PushKit, CallKit) | 2 | capability; App Review judges the use |
| Live Activities (`NSSupportsLiveActivities`, optionally frequent updates) | 3 | — |
| Communication Notifications | 4 | capability |
| Notification filtering (`com.apple.developer.usernotifications.filtering`) | not needed | on request; would let a "stop" push stay silent |
| Critical Alerts | not pursued | on request, narrow use cases |

### Costs

- Apple Developer Program: $99 a year (the maintainer's existing team for the official build; each self-builder
  who wants push pays their own).
- Relay: one small Go binary with a JSON file. A $4–6/month VPS, a free-tier VM or a home server behind HTTPS is
  plenty; the per-push cost is effectively zero (APNs itself is free).
- No database, no accounts, no email, no analytics.

### Pairing: how a PC learns where to push

The PC never sees the APNs token. At pairing, right after `POST /api/pair` succeeds, the app does, per PC:

```
phone                                   relay                         PC (over Tailscale, paired token)
  | pair key K = Ed25519.generate()       |                              |
  | PUT /v1/devices {pub(K), env, token,  |                              |
  |   voipToken?} signed with K --------> | to = H(pub(K))[:16] -> {to}  |
  | PUT /api/push {relay, seed(K), pub(box key)} ----------------------> | stores push target, key DPAPI'd
  |                                       |                              | -> {to, on}
```

When APNs hands the app a new token (reinstall, restore), it repeats `PUT /v1/devices` for each pair key; the PCs
need nothing new. Unpairing deletes the target on the PC (it lives on the paired device record) and the app calls
`DELETE /v1/devices/{to}`. `on: false` tells the app that the PC's Labs switch is off, so it can say "Turn on
iPhone push in Orbithread on <PC>".

### Privacy analysis

- **Content**: end-to-end encrypted with HPKE to a key that never leaves the phone's keychain. The relay and Apple
  see ciphertext and a fixed placeholder ("Orbithread / New message"). The push kind and the pair address are bound as
  associated data, so a relay can't pass an alert off as a call or one PC's push off as another's; the phone also
  checks the sender PC, freshness and duplicates (PROTOCOL 44.5). Plaintext is padded to 512 / 1024 / 2600
  bytes, and the collapse id is a keyed hash of the message id, so neither length nor collapse id identifies a
  message.
- **Identity**: the relay stores pair addresses, Ed25519 public keys and APNs tokens. It doesn't know the user's
  name, Apple ID, Tailscale identity or PC. One phone with three PCs has three addresses; the relay can link them
  only through the shared APNs token.
- **Metadata the relay does see**: when pushes happen, their size, kind and priority, the PC's IP address (it can
  sit behind Tailscale exit nodes or a proxy; nothing in Orbithread needs it), and the phone's IP when it registers.
  The prototype logs no IP addresses and no content: only APNs error statuses with a shortened address (and, in
  `-dry-run`, the size and a token prefix of each push).
- **Apple** sees the same as for any app: that the Orbithread app got a push.
- **Compromised relay**: it can drop, delay or replay-within-APNs pushes and learn timing; it can't read or forge
  content (it lacks the box key) and can't push to a pair without the pair key except by sending garbage the
  extension rejects (shown as the placeholder). A stolen APNs key lets the thief push placeholders to any Orbithread
  user: revoke the key in the developer portal, publish a new relay build.
- **Compromised PC**: holds its own pair key, so it can push to that phone only, and is rate-limited.

### Abuse limits (as built)

- Per pair: 20 pushes in a burst, then 1 a minute; calls 3, then 1 per 10 minutes.
- Per phone (APNs token, all its pairs together): 40, then 1 per 30 s; 4 new pairs, then 1 per 15 minutes; at
  most 8 pairs, a new one pushing out the least used (no "phone is full" answer that would reveal the count, and
  someone holding a stolen token can't lock the phone out of new pairs, only churn them slowly).
- Per client address: 10 registrations, then 1 per 2 minutes; 120 signed requests, then 4 a second, checked
  before the (more expensive) signature. At most 100 000 pairs per relay.
- Every request signed (Ed25519, per pair), time within 5 minutes, random nonce, signatures of accepted requests
  remembered 10 minutes (no replays; at most 200 000). The cache is memory only, so after a restart requests
  signed before the start are refused. Old entries are forgotten a few per request, never by walking the whole
  table under the lock. Bodies ≤ 8 KB, ciphertext ≤ the largest valid box.
- When APNs rejects a token only that token goes: a dead PushKit token turns a call into an alert; a dead alert
  token deletes the pair, and the PC drops its target when the relay answers 410.
- The `.p8` key file must not be readable by other users (the relay refuses to start), and a burst of
  `ExpiredProviderToken` answers makes one new JWT, not one per request.
- PC side: at most 8 pushes in flight (more are dropped, the inboxes have them), retries only when they can't
  deliver twice, all cancelled at shutdown; `PUT /api/push` takes the phone's `notify` permission and is refused
  while the Labs switch is off.
- Later: App Attest on `PUT /v1/devices` for the official relay, so only the genuine app can register (self-hosted
  relays leave it off). Per-pair limits already stop a registered phone from being flooded by anyone but its own
  PCs.

### When the relay is unreachable

- The PC tries three times (now, +3 s, +15 s), skips a push rate-limited for more than a minute (it would be stale)
  and records the outcome (`GET /api/push`).
- Nothing else changes: the question is in the Agent inbox and the phone's inbox; the island card and toast on the
  PC still show; `reach_me` still escalates by its own rules; the app shows everything when it next opens, and
  background refresh (phase 4) catches up opportunistically.
- An Android phone is never affected. A Mac or another PC still gets its own island card.
- Self-hosters can point their app at their own relay; the official app could also accept a second relay URL as
  a fallback (open question).

### What the user sees

Settings → Labs → **iPhone push** on the PC (off by default). On the iPhone: allow notifications once (in phase 2,
calls ring like a phone call). A question while you're away: a time-sensitive notification "Claude Code asks:
Deploy now?" with Yes / No / Reply; answering doesn't open the app.

## Swift sketch: the Notification Service Extension

The sketch the app started from, **not compiled or run**. The code is now in `ios/OrbitPush` and `ios/Orbit/Push`. It needs iOS 17 (CryptoKit HPKE) and a
keychain access group shared by the app and the extension.

```swift
// SPDX-License-Identifier: GPL-3.0-or-later
// OrbitNotificationService/NotificationService.swift — UNBUILT SKETCH (docs/spikes/IOS-PUSH.md)
import CryptoKit
import Foundation
import UserNotifications

/// The phone's box key (PROTOCOL 44.4), stored by the app in the shared keychain group.
enum BoxKey {
    static let group = "<TEAMID>.dev.orbit.shared"
    static func load() -> Curve25519.KeyAgreement.PrivateKey? {
        let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword,
                                kSecAttrService as String: "dev.orbit.push.box",
                                kSecAttrAccessGroup as String: group,
                                kSecReturnData as String: true]
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let raw = out as? Data else { return nil }
        return try? Curve25519.KeyAgreement.PrivateKey(rawRepresentation: raw)
    }
}

/// PROTOCOL 44.5
struct PushMessage: Decodable {
    let v: Int; let k: String; let id: String; let pc: String
    let pn: String?; let a: String?; let t: String; let b: String?
    let o: [String]?; let x: Bool?; let r: String?; let p: Bool?
    let e: Int64?; let s: Int64; let n: Int?
}

// Pairs.byAddress(to) → the paired PC whose relay address is `to` (kept by the app in the shared App Group).
// Freshness.accept(...) → false when `expires` passed, `sent` is in the future or over a day old, or this
// (id, kind, ring) was shown already (a small seen-set in the App Group). Both are left to the iOS work.

enum Box {
    static let info = Data("orbit-push v1".utf8)

    /// base64url-nopad(0x01 || enc(32) || ciphertext) → plaintext (padding stripped), for a push of `kind` that
    /// arrived under pair address `to`.
    static func open(_ box: String, kind: String, to: String, key: Curve25519.KeyAgreement.PrivateKey) throws -> Data {
        var s = box.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        s += String(repeating: "=", count: (4 - s.count % 4) % 4)
        guard let raw = Data(base64Encoded: s), raw.count > 49, raw.first == 0x01 else { throw CryptoKitError.incorrectParameterSize }
        let enc = raw.subdata(in: 1..<33), ct = raw.subdata(in: 33..<raw.count)
        var r = try HPKE.Recipient(privateKey: key, ciphersuite: .Curve25519_SHA256_ChachaPoly, info: info, encapsulatedKey: enc)
        var plain = try r.open(ct, authenticating: Data((kind + "\n" + to).utf8))
        while plain.last == 0x20 { plain.removeLast() } // the padding (PROTOCOL 44.4)
        return plain
    }
}

final class NotificationService: UNNotificationServiceExtension {
    private var handler: ((UNNotificationContent) -> Void)?
    private var best: UNMutableNotificationContent?

    override func didReceive(_ request: UNNotificationRequest, withContentHandler handler: @escaping (UNNotificationContent) -> Void) {
        self.handler = handler
        let content = (request.content.mutableCopy() as? UNMutableNotificationContent) ?? UNMutableNotificationContent()
        best = content
        guard let box = content.userInfo["o"] as? String, let to = content.userInfo["t"] as? String,
              let pair = Pairs.byAddress(to), let key = BoxKey.load(),
              let plain = try? Box.open(box, kind: "alert", to: to, key: key),
              let m = try? JSONDecoder().decode(PushMessage.self, from: plain),
              m.pc == pair.pcId,                                // a PC can't speak for another
              Freshness.accept(id: m.id, kind: m.k, ring: m.n ?? 0, sent: m.s, expires: m.e) else {
            handler(content) // the placeholder: "Orbithread / New message"; opening the app fetches it
            return
        }
        content.title = m.a.map { "\($0) asks" } ?? "Question"
        content.subtitle = m.pn.map { "on \($0)" } ?? ""
        content.body = [m.t, m.b].compactMap { $0 }.joined(separator: "\n")
        content.threadIdentifier = m.pc
        content.categoryIdentifier = AgentCategory.register(options: m.o ?? [], text: m.x ?? false)
        content.userInfo = ["id": m.id, "pc": m.pc] // what the answer action needs; drop the ciphertext
        handler(content)
    }

    override func serviceExtensionTimeWillExpire() {
        if let handler, let best { handler(best) }
    }
}

/// One notification category per answer set ("Yes|No", text reply); the app's delegate answers over Tailscale with
/// POST /api/agent/messages/{id}/answer on PC `pc`.
enum AgentCategory {
    static func register(options: [String], text: Bool) -> String {
        let id = "agent." + options.joined(separator: "|") + (text ? "+text" : "")
        var actions: [UNNotificationAction] = options.prefix(4).enumerated().map { i, o in
            UNNotificationAction(identifier: "a\(i)", title: o, options: [])
        }
        if text { actions.append(UNTextInputNotificationAction(identifier: "text", title: "Reply", options: [])) }
        let center = UNUserNotificationCenter.current()
        center.getNotificationCategories { cats in
            var all = cats
            all.insert(UNNotificationCategory(identifier: id, actions: actions, intentIdentifiers: []))
            center.setNotificationCategories(all)
        }
        return id
    }
}
```

Caveats for the iOS work: registering categories from the extension is asynchronous, so a brand-new option set
may show without buttons the first time (pre-register common ones like Yes/No in the app); the answer action runs
the app in the background briefly and needs Tailscale's VPN on (on-demand); PushKit calls are handled in the app,
not the extension (`kind: "call"` boxes use associated data `"call\n" + to`).

## iPhone notifications on a PC over Bluetooth (ANCS)

The other direction: getting an iPhone's own notifications (texts, WhatsApp, calls) onto a PC without any Orbithread
app running on the phone, the way Microsoft Phone Link and Intel Unison do.

### What ANCS is

The Apple Notification Center Service is a GATT service the iPhone (the "Notification Provider") publishes to
Bluetooth LE accessories ("Notification Consumers"). Service `7905F431-B5CE-4E99-A40F-4B1E122D00D0` with Notification
Source `9FBF120D-…` (notify), Control Point `69D1D8F3-…` (write with response) and Data Source `22EAC6E9-…`
(notify); **all characteristics require authorization**, i.e. an encrypted link with a bonded device, and the
service may come and go, so a consumer watches Service Changed ([ANCS specification][ancs]). The consumer gets an
event per notification (added / modified / removed, category, count), asks for attributes (app, title, message,
date) through the Control Point and can trigger a positive or negative action (answer / decline a call, clear).
No reply text. AMS (Apple Media Service) is the sibling for now playing.

### Windows

- The PC is the **GATT client** (`Windows.Devices.Bluetooth.BluetoothLEDevice` →
  `GetGattServicesForUuidAsync(ANCS)` → subscribe to Notification Source / Data Source, write the Control Point).
  These WinRT APIs are usable from a desktop (unpackaged) process.
- The usual way an accessory gets the iPhone to connect and offer ANCS is a connectable advertisement that
  **solicits** the ANCS UUID. Windows' public API forbids that: `BluetoothLEAdvertisementPublisher` rejects the
  128-bit Service Solicitation type (0x15) along with flags, names and service lists
  ([BluetoothLEAdvertisementPublisher][win-adv]); `GattServiceProvider` advertises only its own service UUID
  ([Windows GATT server][win-gatt]). Phone Link is first-party and not bound by this (ticket 04).
- Workaround found in ticket 04: since iOS 13 an iPhone app that connects to an accessory over Core Bluetooth lets
  iOS ask the user to share system notifications with it ("Share System Notifications" in that device's Bluetooth
  settings). So the Orbithread iOS app would, once, connect to a small GATT service the PC publishes (custom UUID,
  `GattServiceProvider`, connectable), pair/bond, and the user turns sharing on. After that the PC, as a central,
  reconnects to the bonded iPhone and reads ANCS; the Orbithread app plays no further part.
- Constraints: pairing must be LE Secure Connections with bonding; the bond survives reboots, but reconnection
  after the iPhone's address rotates relies on the stored IRK; only one Bluetooth radio, shared with Phone Link
  (both subscribing to the same characteristics works at the GATT level, but both see each other's Data Source
  replies); range is a room.
- Untested on hardware (ticket 04's open questions remain: whether Windows can read ANCS over a connection the
  iPhone opened, and whether one bond covers Classic and LE). The only open-source Windows client found (ImBridge)
  has never run against a real iPhone.

**Verdict, Windows: feasible, with a one-time step in the Orbithread iOS app; worth a hardware spike after push phase
1.** It's the only path to *all* iPhone notifications (not just Orbithread's) on a PC, and needs no relay, no Apple
account and no network. Push (this document) is still needed for agents, because it works anywhere, not just
within Bluetooth range.

### macOS

Apple doesn't expose ANCS to Mac apps (ticket 04), a Mac can't send the solicitation either, and the iOS opt-in
works only for iOS-to-accessory. It also isn't needed: since macOS 15, iPhone Mirroring brings iPhone
notifications to the Mac natively. **Verdict, macOS: not allowed and not needed.** Orbithread on a Mac shows its own
agent messages; the iPhone's notifications come from Apple.

### Linux

BlueZ allows the solicitation advertisement, and open-source ANCS clients exist for Linux. Out of scope for now;
noted for the Linux build.

## What this branch built

- `agent/cmd/orbit-relay`: the relay (registration, signatures, replay and rate limits, APNs HTTP/2 client with
  ES256 JWT, `-dry-run` without a key). Tested against a fake APNs server over TLS + HTTP/2 that verifies the JWT:
  `go test ./cmd/orbit-relay/`.
- `agent/internal/pushrelay`: HPKE box, Ed25519 request signatures, message format, relay client. Tests include a
  fixed vector for the address derivation and an independent HPKE open: `go test ./internal/pushrelay/`.
- PC side (`agent/internal/server/iospush.go`), off by default: `PUT/DELETE /api/push` for phones, `GET /api/push`,
  pushes for questions while away and for calls, retries, drop on 410. Settings → Labs → iPhone push. Tested with
  a fake relay that verifies signatures and the phone's key opening the box: `go test -run TestIOSPush
  ./internal/server/`. Android phones are excluded explicitly and untouched.

Built in 5.0.0, never compiled with Xcode or run against Apple: the iOS side (`ios/Orbit/Push`, the extension
`ios/OrbitPush`; PROTOCOL 44.7) and pushes for links, text, files and Find my phone a PC sends one iPhone
(`agent/internal/server/iospush_msgs.go`). Written on 2026-12-22, never compiled either: calls through PushKit and
CallKit (`ios/Orbit/Push/AgentCallCenter.swift`), with the question spoken and the answer given on the screen. Not
built: answering a call by voice, Live Activities, a deployed relay, the ntfy fallback, App Attest, a dashboard view of `GET /api/push`, the Windows ANCS spike.

### Building with push

Push stays off in every build until these steps are done (they need a paid Apple developer team):

1. In the Apple developer portal, turn on **Push Notifications** and **Time Sensitive Notifications** for the App
   ID `dev.orbit.ios` (or your `ORBIT_IOS_BUNDLE_ID`), and register `<that id>.push` (the extension). Make an APNs key (.p8).
2. Build with `ORBIT_IOS_PUSH=1 ORBIT_IOS_TEAM_ID=<team> ios/build.sh`. That uses `ios/project-push.yml`: `project.yml`
   plus the push entitlements, the shared keychain group and the `voip` and `audio` background modes. In GitHub
   Actions, set the repository variable `ORBIT_IOS_PUSH` to `1`. The archive says `aps-environment: development`;
   Xcode's export changes it to `production` for TestFlight, ad hoc and the App Store.
3. Run a relay: `agent/cmd/orbit-relay` with the .p8 key, the team id and the topic `dev.orbit.ios`, behind HTTPS.
4. Install the build on the iPhone.
5. On each PC: Settings → Labs → *iPhone push* on. On the iPhone: Settings → *Notifications while closed*, type
   the relay's address, turn it on and allow notifications. Settings shows "On for N PCs" or what is missing.
   For calls that ring, also turn on *Agent calls ring like a phone call*.

## Decisions for the owner

1. **Decided 2026-12-22: the maintainer runs no relay.** Still open for later: an official relay for the TestFlight /
   App Store build, on which host and domain, and which `.p8` (a topic-specific, production-only key is the safer
   choice). Starting one means updating PRIVACY.md, TERMS.md, TRANSPARENCY.md, DATA-DELETION.md and APP_PRIVACY.md.
2. Accept the TRANSPARENCY change: "no server of its own" now has one exception, opt-in, open source and blind.
3. Try CallKit for `call_me` in an App Review submission (written: the question is spoken, the answer is a tap), or
   keep calls as time-sensitive alerts. Apple doesn't allow CallKit in China: the app turns it off by the iPhone's
   region, which review may not accept; not offering the app there is the safe choice.
4. Whether the official app may use a self-hosted relay (a field in the app's settings) or only self-builds do.

[apns-send]: https://developer.apple.com/documentation/usernotifications/sending-notification-requests-to-apns
[apns-payload]: https://developer.apple.com/documentation/usernotifications/generating-a-remote-notification
[apns-token]: https://developer.apple.com/documentation/usernotifications/establishing-a-token-based-connection-to-apns
[apns-resp]: https://developer.apple.com/documentation/usernotifications/handling-notification-responses-from-apns
[apns-nse]: https://developer.apple.com/documentation/usernotifications/modifying-content-in-newly-delivered-notifications
[filtering]: https://developer.apple.com/documentation/bundleresources/entitlements/com.apple.developer.usernotifications.filtering
[pushkit]: https://developer.apple.com/documentation/pushkit/responding-to-voip-notifications-from-pushkit
[pushkit-delegate]: https://developer.apple.com/documentation/pushkit/pkpushregistrydelegate/pushregistry(_:didreceiveincomingpushwith:for:completion:)
[activitykit]: https://developer.apple.com/documentation/activitykit/starting-and-updating-live-activities-with-activitykit-push-notifications
[ancs]: https://developer.apple.com/library/archive/documentation/CoreBluetooth/Reference/AppleNotificationCenterServiceSpecification/Specification/Specification.html
[win-adv]: https://learn.microsoft.com/en-us/uwp/api/windows.devices.bluetooth.advertisement.bluetoothleadvertisementpublisher
[win-gatt]: https://learn.microsoft.com/en-us/windows/apps/develop/devices-sensors/gatt-server
[ntfy]: https://docs.ntfy.sh/config/
