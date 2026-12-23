# Phone ↔ phone link and tags (v3.1 spec)

Decisions 2026-11-04: phones control each other **directly** (no PC needed); controls = media + volume, sound
mode + Do Not Disturb, find with location (+ left-behind between phones), flashlight. Tags: Find Hub tags (e.g.
JioTag Go) as shortcut tiles; plain Bluetooth tags fully supported. Wear OS dropped.

## 1. Transport

- Each phone runs a small HTTPS server **only while Orbithread's foreground service runs** (it already does for the
  inbox long-poll). Port 17802, bound to the phone's Tailscale IP and, on a trusted Wi-Fi, its LAN IP.
- Trusted Wi-Fi = the networks the user's PCs are on: with the "Home network" switch on, one of the phone's home
  Wi-Fi networks (learnt when a paired PC answered over the home network, or "This Wi-Fi is home" in Settings), and
  any Wi-Fi only while this phone shows a pairing code (5 min). On any other Wi-Fi (a café's) the LAN listener is
  closed and nothing is advertised or looked up over mDNS (`PhoneLan`). A phone that never learnt a home Wi-Fi
  (no PC reached over the home network yet) reaches its phones over Tailscale or the relay until it has one.
- TLS 1.3 with a self-signed key generated on the phone (Android Keystore), **pinned at pairing** (same model as
  the PC home-network transport, PROTOCOL 20). No plaintext fallback.
- Discovery: Tailscale IP from pairing + mDNS/NSD `_orbit._tcp` on a trusted Wi-Fi (re-resolve when the IP changes).
- The phone-side server implements the **same API subset** as the agent so clients reuse their code:
  `GET /api/status`, `GET /api/devices` (itself + its accessories), `POST /api/devices/{id}/action` (with
  `actionId`), `GET /api/events` (SSE: hello/devices/action), `POST /api/msg`, `POST /api/pair`.
  `GET /api/ping` is open but, like the PC's on the home network, answers only `{"app":"orbit","proto":3,"id"}`
  unless it carries a paired phone's token (then also name, kind, OS and version); a wrong token counts as a bad one.
- Fallback when the direct path fails: the existing relay through any online PC (`to:` messages).
- Implementation: no heavy server framework; a minimal HTTP/1.1 handler over `SSLServerSocket` (or a tiny
  embedded library ≤ 200 kB) in the `shared` module, fully unit-tested (parsing, auth, limits: 64 KB bodies,
  10 bad tokens/min/IP, idle timeouts).
- Back-pressure, never a reset (`MiniHttpServer`): up to 64 sockets (more wait in the listen backlog, not closed),
  16 requests running at once (more queue ≤ 5 s, then `503` + `Retry-After: 1`), 8 event streams with their own
  slots; unread input is drained before a close. Kept-alive connections live 6 min idle (`Keep-Alive: timeout`),
  longer than the client pool, so the client reuses one TLS connection for rapid taps.
- Client (`OrbitApi`): retries once on a dropped connection only when it carries an `actionId` (the server replays
  the first answer, `ReplayCache`), and once after a `503`. A superseded / cancelled request shows nothing; errors are
  human text. Rapid taps on one setting (DND, sound mode, flashlight) settle for 200 ms and send only the last value;
  one control's requests go out in order.

## 2. Pairing

- Phone A: Settings → Paired devices → **Pair a phone** shows a QR: `{v:1, name, id, tsIp, lanIp?, port, pin
  (SHA-256 of cert), code (8 chars, 5 min, single use, 5 wrong tries per sender address, 30 in total)}`.
- Phone B scans → confirms "Pair with Pixel 8?" → `POST /api/pair {code, name, id, pin}` over pinned TLS →
  both store a per-device token (hashed incoming, encrypted outgoing, like the PC). One pairing works both ways.
- Paired phones show in the paired list with the same **trust levels** (full / control / ask) as PCs; "ask" =
  a notification with Allow / Deny (30 s, default Deny).

## 3. Controls: none between phones

One phone never controls another. `POST /api/devices/{id}/action` on the phone link answers **403**
(`PhoneScope.NO_CONTROL`), relayed `phone_action` messages are dropped, and `ring` / `dnd_set` are accepted only from
a PC (a paired one, or one delivered by a paired PC as itself). Phone rows on the phone link carry `caps: ["none"]`.
Paired phones still exchange clipboard, files, screenshots and sync messages (§1, SYNC.md). Earlier versions (up to
4.6) had ring, media, volume, sound mode, Do Not Disturb, flashlight and locate actions here behind "Let my other
phones control this phone"; that switch and those actions are gone.

## 4. Left-behind between phones

- Each phone shares coarse location with its paired phones only (opt-in switch, exists for accessories).
- Alert on phone A: "Pixel 8 left behind?" when phone B was with A (same Wi-Fi / within 100 m) in the last
  30 min and A is now > 200 m from B's last fix, or B became unreachable while A moved > 200 m. Actions: Ring,
  Map, Snooze. Per-phone switch; same rules as accessory left-behind (find/LastSeen.kt).

## 5. Tags

- **Find Hub tags** (Fast Pair Find Hub Network, e.g. JioTag Go, Chipolo/Pebblebee in Find Hub mode): Orbithread cannot
  ring, locate or detect them (ring key held encrypted in the Google account; rotating unlinkable IDs). They are
  added manually (Add → Tag → "Find Hub tag": name + icon) and shown as tiles; **Find / Ring** opens Find Hub on
  the phone (`com.google.android.apps.adm` launch intent; Play Store link if missing) and on PCs opens
  `https://www.google.com/android/find`. Tile meta: "In Find Hub". No battery, no left-behind from Orbithread.
- **Plain Bluetooth tags** (standard GATT): Add → Tag → scan; supported when the tag exposes **Immediate Alert
  (0x1802)** (ring: write alert level 2 / 0 to stop) and optionally **Link Loss (0x1803)** + **Battery (0x180F)**.
  The phone keeps a background-friendly connection via `CompanionDeviceManager` association (no wake locks;
  presence via `CompanionDeviceService` on Android 12+), reports the tag as an accessory of the phone (battery,
  connected, lastConnected, location at disconnect), and left-behind uses the existing accessory rules. Tags
  with proprietary protocols (e.g. JioThings mode) are listed as "not supported" unless they expose 0x1802.
- PCs show both kinds under the phone like other accessories; ring on a plain tag relays to the phone.
- As built (wire: V3-API 8 "Tags of a phone"): tags live in the phone's own store (`app/tags/TagStore.kt`); a plain
  tag is picked in the system CompanionDeviceManager dialog (filter: advertises 0x1802, or "My tag isn't listed" =
  any BLE device), then one GATT connection checks for 0x1802 before it is saved (else "This tag uses its own app
  and can't be controlled by Orbithread" and the association is dropped). The phone holds an `autoConnect` GATT link per
  tag (Android 12+ also `startObservingDevicePresence` → `TagPresenceService` re-arms it); connect = battery read +
  Link Loss level (high if the user asked for "Tag beeps when out of range", else 0); drop = `LastSeen` spot and
  left-behind (switch offered at add time, default on). Ring = Alert Level 2, stop = 0, 30 s max with a Stop
  notification. Codec + UUIDs: `shared/Tags.kt` (`TagsTest`).
