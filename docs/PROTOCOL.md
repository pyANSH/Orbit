# Orbithread protocol v1

Single source of truth for every Orbithread component: the Windows app (`agent/`), its dashboard (`agent/web/`),
and the Android phone app (`android/app`). (The Wear OS app was dropped on 2026-11-04; its sections are marked
removed.) If code disagrees with this file,
the code is wrong.

## 1. Topology

```
 Android phone ──HTTP over Tailscale──▶ Orbit.exe (PC)      ◀──HTTP──▶ Orbit.exe (laptop)
   │  ▲  widgets, app                    tray + window, autorun, power actions, WoL relay
   └── UDP magic packet on the LAN (Wake) when the phone is at home
```

- Every Windows machine runs `Orbit.exe` (the "agent"). Agents serve the HTTP API below.
- Phones never serve anything. They **pull** from agents and **push** their own status (`POST /api/report`).
- Agents find each other and the phones through `tailscale status --json` (section 6).

## 2. Transport and security

- HTTP/1.1, JSON UTF-8, TCP port **17800** (config `port`). Agent binds `0.0.0.0` and `[::]`.
- Tailscale's WireGuard tunnel encrypts traffic, so plain HTTP is used inside the tailnet.
- **Source filter** (before anything else): allowed remote IPs are loopback, Tailscale `100.64.0.0/10`, Tailscale
  `fd7a:115c:a1e0::/48`; plus RFC1918 / link-local / `fc00::/7` only when config `allowLan` is true.
  Anything else: close with `403 {"error":"forbidden"}`.
- **Auth**: every `/api/*` route except `GET /api/ping` requires `Authorization: Bearer <networkKey>`.
  Missing/wrong: `401 {"error":"unauthorized"}` after a 250 ms delay. Compare with constant-time compare after
  normalising both sides (strip `-` and spaces, uppercase).
- **Network key**: 20 random chars from `ABCDEFGHJKLMNPQRSTUVWXYZ23456789`, displayed as `XXXXX-XXXXX-XXXXX-XXXXX`.
  Generated on first run. All agents of one user should share the same key (dashboard → Settings → Network key → paste).
- **No CORS** headers are ever sent. Browsers can therefore only reach the API from the dashboard's own origin.
- **Local-only routes** (marked 🔒): additionally require the remote IP to be loopback. They change config.
- **Dashboard HTML** (`GET /`): if remote IP is loopback **and** `Host` is `127.0.0.1:<port>` or `localhost:<port>`
  (anti DNS-rebinding), the server replaces the literal `__ORBIT_BOOT__` in `index.html` with
  base64(JSON `{"key":"…","id":"…","port":17800,"version":"…"}`). Otherwise it is replaced with an empty string
  and the dashboard shows a "Enter network key" screen (key kept in `localStorage`).
- Errors: any non-2xx carries `{"error":"human readable message"}`.
- Times: RFC3339 UTC strings. Missing/unknown values are omitted (`omitempty`), never `""` or `-1`.

## 3. Models

```jsonc
// Battery — omitted entirely for devices without a battery (desktop PC) or when unknown
{ "level": 83,            // 0..100
  "charging": true,       // actively charging
  "plugged": true }       // on external power (true + level 100 + !charging = full on AC)

// Network
{ "type": "wifi",         // wifi | ethernet | cellular | vpn | none | unknown
  "ssid": "Home",         // optional
  "signal": 78,           // optional, 0..100
  "lanIp": "192.168.1.20",// optional
  "tailscaleIp": "100.64.100.16", // optional
  "latencyMs": 34 }       // optional; set by the OBSERVER (agent/phone that measured it), never self-reported

// WakeInfo — what is needed to Wake-on-LAN a machine
{ "mac": "AA:BB:CC:DD:EE:FF",     // uppercase, colon separated
  "broadcast": "192.168.1.255",   // optional directed broadcast of that NIC's LAN
  "iface": "Ethernet" }           // optional NIC name (ethernet NICs listed first)

// Accessory — a Bluetooth device paired with a host (phone or PC), connected or not
{ "id": "bt:AABBCCDDEEFF",        // bt:<12 hex, uppercase, no colons>  (wear:<nodeId> ids came from the removed watch app)
  "name": "Galaxy Buds2 Pro",
  "kind": "earbuds",              // earbuds | headphones | speaker | mouse | keyboard | controller | phone | watch | tag | other
  "battery": { "level": 70, "charging": false, "plugged": false },   // optional, only while connected
  "connected": true,
  "ring": true,                   // optional (v3): the host can ring it now (agents: connected + an active audio output there;
                                  //   phones: also a plain Bluetooth tag in range, PHONE-LINK 5)
  "source": "findhub" }           // optional (v3.1): a Find Hub tag the phone only lists (id "fh:<8 hex>", kind tag, never
                                  //   connected) → Device caps ["findhub"], primary "find" (UIs open Find Hub), no ring

// Status — GET /api/status, an agent describing itself
{ "id": "a1b2c3d4e5f60718",       // agent id: 16 hex chars, generated once, stored in config
  "name": "Desk PC",              // user-editable display name (defaults to hostname)
  "hostname": "DESK-PC",
  "kind": "pc",                   // pc | laptop   (default: laptop if a battery is present, else pc)
  "os": "windows",
  "version": "1.0.0",
  "battery": { … },               // optional
  "network": { … },
  "wake": [ { "mac": "…", "broadcast": "…", "iface": "Ethernet" } ],
  "accessories": [ … ],           // every Bluetooth device paired with this PC, connected or not (section 12, "PC accessories")
  "uptimeSec": 5231,
  "actions": ["shutdown","restart","sleep","hibernate","lock","logoff","screen_off","cancel",
              "mute","volume_down","volume_up","play_pause","next","previous","custom:steam"],
  "customActions": [ { "id": "steam", "label": "Open Steam" } ],
  "dryRun": false,
  "time": "2026-11-01T10:00:00Z" }

// Report — POST /api/report, a phone (or tablet) describing itself
{ "id": "android-3f2a9c…",        // "android-" + random hex, generated once on the phone
  "name": "Pixel 8",
  "kind": "phone",                // phone | tablet
  "os": "android",
  "version": "1.0.0",
  "battery": { … },
  "network": { … },               // includes tailscaleIp when the phone has one
  "accessories": [ … ],           // the phone's bonded Bluetooth devices: earbuds, a watch, …
  "liveCalls": true,              // optional: this app has the live call screen (71)
  "time": "2026-11-01T10:00:00Z" }

// Device — one row of GET /api/devices
{ "id": "a1b2c3d4e5f60718",
  "name": "Desk PC",
  "kind": "pc",                   // pc | laptop | server | phone | tablet | watch | earbuds | headphones |
                                  // mouse | keyboard | controller | speaker | tag | other
  "os": "windows",                // optional
  "source": "agent",              // self | agent | report | tailscale | manual | accessory
  "agent": true,                  // runs Orbit.exe → can receive actions
  "online": true,
  "lastSeen": "2026-11-01T09:59:40Z",   // optional
  "host": "100.64.100.16",         // optional, address to reach it (tailscale IP for agents/peers)
  "dns": "desk-pc.tail0000aa.ts.net", // optional, MagicDNS name without trailing dot
  "port": 17800,                  // agents only
  "battery": { … },               // optional
  "network": { … },               // optional
  "parentId": "android-3f2a9c…",  // accessories only: the host device id
  "connected": true,              // accessories only
  "wake": { "mac": "…", "broadcast": "…" },   // optional; primary WakeInfo (first ethernet NIC)
  "actions": ["shutdown", "…", "wake"],       // what a client may request for this device (see 4.1)
  "customActions": [ { "id": "steam", "label": "Open Steam" } ],
  "via": "bt",                    // phones only, optional: transport of their last report, "lan" | "bt" (omitted = Tailscale; set by the agent, 20.3)
  "note": "key mismatch",         // optional short problem text shown under the name
  "hidden": false,
  "updatedAt": "2026-11-01T09:59:40Z" }
```

### Device ids and merging (agent side, `GET /api/devices`)

| source      | id                                  | where it comes from |
|-------------|-------------------------------------|---------------------|
| `self`      | own agent id                        | live `Status` |
| `agent`     | that agent's id                     | polling its `GET /api/status` every 20 s |
| `report`    | phone id (`android-…`)              | last `POST /api/report` (persisted to disk) |
| `tailscale` | `ts:<tailscale StableID or NodeID>` | `tailscale status --json` peers not matched to anything above |
| `manual`    | `m:<8 hex>`                         | user-added in dashboard (name, host, optional MAC) |
| `accessory` | `acc:<accessory.id>`                | flattened from Status/Report `accessories`, `parentId` = host id |

- A tailscale peer whose IP equals an agent's or a report's `tailscaleIp` is merged into that device (it then
  provides `online`, `host`, `dns`, `lastSeen`); it is not listed separately. The agent itself merges with Tailscale `Self`.
- The same accessory reported by several hosts (earbuds paired to phone and PC) appears once: prefer
  `connected:true` on an online host, then `connected:true`, then (connected nowhere) the copy with the newest
  `lastConnected`, then the most recent report. Its `parentId` is that host.
- Accessories that are the user's own Orbithread phones (Bluetooth address learnt for a paired phone, or — kind `phone`/
  `other` — the Bluetooth name of a reporting phone or an agent's hostname) are left out: they are devices already.
- `online`: self → true. agent → last poll succeeded (and on 401: online true, `note:"key mismatch"`, no actions).
  report → matched tailscale peer `Online` if matched, else report younger than 20 min. tailscale → peer `Online`.
  manual → TCP probe of ports 17800, 445, 3389, 22, 80 with 1 s timeout; *connection refused counts as online*.
  accessory → parent online && connected.
- Kind guess for tailscale peers: `android`/`iOS` → phone, `windows` → pc, `macOS` → laptop, `linux` → server, else other.
- User overrides (dashboard 🔒 `PATCH`) for name, kind, hidden and wake are applied last.
- Sorted: self first, then agents, phones/tablets, watches, other accessories (each after its parent), servers, others;
  online before offline inside each group; then by name. (The dashboard regroups: charging → online → offline.)
- Hidden devices are omitted unless `?all=1` (then present with `"hidden": true`).

## 4. Endpoints

| Method & path | Auth | Purpose |
|---|---|---|
| `GET /health` | none | `200 ok` (plain text) |
| `GET /api/ping` | none | `{"app":"orbit","proto":1,"id","name","kind","os","version"}` — used for discovery; an optional device token authenticates a home network / Bluetooth link (20.2). Over the home network or Bluetooth **without** a token only `{"app","proto","id"}` (20.1) |
| `GET /api/status` | key | own `Status` |
| `GET /api/devices[?all=1][&refresh=1]` | key | `{"self":"<id>","devices":[Device…],"time":"…"}`; `refresh=1` re-polls peers first (max 3 s) |
| `POST /api/action` | key | run an action **on this machine**: `{"action":"shutdown","delaySec":0}` |
| `POST /api/devices/{id}/action` | key | run an action on any device through this agent (see 4.1) |
| `POST /api/wol` | key | `{"mac":"AA:BB:…","broadcast":"192.168.1.255"}` → send magic packets from this machine |
| `POST /api/report` | key | phone pushes its `Report` → `{"ok":true}` |
| `GET /api/config` | key 🔒 | full config (see 5) |
| `PUT /api/config` | key 🔒 | partial update `{name?, kind?, autostart?, allowLan?, key?}` → full config |
| `PATCH /api/devices/{id}` | key 🔒 | `{name?, kind?, hidden?, wake?:{mac,broadcast}}` (null field = clear override) |
| `POST /api/devices/manual` | key 🔒 | `{name, host, kind?, mac?, broadcast?}` → `Device` |
| `DELETE /api/devices/manual/{id}` | key 🔒 | remove a manual device |
| `GET /api/pair` | key 🔒 | `{"uri":"orbit://pair?…","qr":"data:image/png;base64,…"}` |
| `POST /api/app/show` | key 🔒 | open/focus the dashboard window (a second `Orbit.exe` launch calls this, reading the key from config) |
| `POST /api/app/quit` | key 🔒 | exit the app (used by the installer to replace a running copy) |
| `GET /` and static files | none | dashboard (see section 2 for key injection) |

### 4.1 Actions

Action result body (both action endpoints): `200 {"ok":true,"action":"sleep","message":"Going to sleep"}`.
Unknown action `400`; action not supported here `501`; execution failed `500 {"error":"…"}`.
`delaySec` (0..3600, default 0) applies to shutdown/restart/logoff/hibernate only.
**Respond first, act after**: the agent writes the HTTP response, then runs power actions ~300 ms later.

| id | meaning (Windows) | destructive |
|---|---|---|
| `shutdown` | `shutdown.exe /s /f /t <delay>` | yes |
| `restart` | `shutdown.exe /r /f /t <delay>` | yes |
| `sleep` | `SetSuspendState(FALSE, FALSE, FALSE)` (powrprof) | no |
| `hibernate` | `SetSuspendState(TRUE, FALSE, FALSE)`; only listed when hibernation is available | yes |
| `lock` | `LockWorkStation()` | no |
| `logoff` | `ExitWindowsEx(EWX_LOGOFF)` | yes |
| `screen_off` | `SendMessage(HWND_BROADCAST, WM_SYSCOMMAND, SC_MONITORPOWER, 2)` | no |
| `cancel` | `shutdown.exe /a` (abort a delayed shutdown/restart) | no |
| `mute` `volume_down` `volume_up` `play_pause` `next` `previous` | media virtual keys via `SendInput` | no |
| `custom:<id>` | user-defined command from config `commands` (never from the network) | no |
| `wake` | **client-side**: Wake-on-LAN magic packet (see 4.2). Sent to the PC itself: its screen turns on | no |
| `coding_on` `coding_off` | Coding mode on or off by hand (53.2); `value` minutes (1–1440) or `until` `"HH:MM"`; Windows and macOS, only while the feature `coding` is on | no |

Clients MUST confirm destructive actions (dialog, "tap again", or hold) before sending.

`POST /api/devices/{id}/action` routing on the agent:
- id = self → same as `POST /api/action`.
- device with `agent:true` → forward `POST http://<host>:<port>/api/action` with the same key (timeout 5 s); relay status and body.
- action `wake` for any device with `wake` info → send magic packets locally (4.2), `200 {"ok":true,"action":"wake","message":"Wake signal sent"}`.
- otherwise `400 {"error":"device cannot run this action"}`.

### 4.2 Wake-on-LAN

Magic packet = 6×`0xFF` + 16× MAC (102 bytes), UDP. A sender transmits it to ports 9 **and** 7 of: the device's
`broadcast` (if any), `255.255.255.255`, and the directed broadcast of every up, non-loopback IPv4 interface
of the sender. (Tailscale cannot carry broadcasts, so a machine on the target's LAN must send it.)

Client wake strategy (phone, dashboard):
1. Phone: send the packets itself (works when it is on the home Wi-Fi).
2. Ask **every online agent** in parallel: `POST /api/wol {mac, broadcast}`.
3. Report success if at least one path sent. Message e.g. "Wake sent via Wi-Fi + Laptop".

### 4.3 Pairing URI (QR)

`orbit://pair?v=1&id=<agentId>&name=<urlenc name>&host=<tailscale IPv4>&dns=<magicdns>&port=17800&key=<key without dashes>`

The phone app scans it (Orbithread's own scanner, `ui/QrScanner.kt`: CameraX + ZXing, QR codes only, needs the camera
permission; a QR code that isn't an Orbithread pairing link is named as such and scanning goes on), stores the agent + key, then calls `GET /api/devices` on it and
automatically adds every other device with `agent:true` (same key).

## 5. Agent config (`%APPDATA%\Orbit\config.json`)

```jsonc
{ "id": "a1b2c3d4e5f60718", "name": "Desk PC", "kind": "pc", "port": 17800,
  "key": "ABCDE-FGHJK-LMNPQ-RSTUV", "autostart": true, "allowLan": false,
  "overrides": { "<deviceId>": { "name": "…", "kind": "…", "hidden": true, "wake": { "mac": "…", "broadcast": "…" } } },
  "manual": [ { "id": "m:1a2b3c4d", "name": "NAS", "host": "192.168.1.50", "kind": "server", "mac": "…", "broadcast": "…" } ],
  "commands": [ { "id": "steam", "label": "Open Steam", "run": "C:\\Program Files (x86)\\Steam\\steam.exe", "args": [] } ],
  "tailscale": "" }   // optional path to tailscale.exe
```
`GET /api/config` returns this object (including `key`). Reports from phones are stored separately in
`%APPDATA%\Orbit\reports.json`, this PC's accessory memory in `%APPDATA%\Orbit\accessories.json` (12, "PC accessories"). Log: `%LOCALAPPDATA%\Orbit\orbit.log` (rotated at 1 MB).

## 6. Discovery (agent)

Every 30 s: run `tailscale status --json` (`C:\Program Files\Tailscale\tailscale.exe`, else `tailscale` on PATH,
else config `tailscale`), hidden window, 5 s timeout. Use `Self` and `Peer` entries: `ID`/`NodeID`, `HostName`,
`DNSName` (strip trailing dot), `OS`, `TailscaleIPs` (first IPv4 = host), `Online`, `LastSeen`.
For each **online** peer not yet known as an agent: `GET http://<ip>:17800/api/ping` (1.5 s timeout); if it answers
`app:"orbit"` it becomes an agent and is polled with `GET /api/status` every 20 s (latency = round-trip ms of that poll).

## 7. Phone ↔ watch — removed

The Wear OS app and its Wearable Data Layer protocol were dropped on 2026-11-04 (docs/REDESIGN.md 9.6).

## 8. Phone sync cadence

### iPhone availability

While Orbithread is active, the iPhone checks each paired PC's inbox every two seconds, independently of the
device refresh. A full refresh also sends this optional field in the phone's `POST /api/report`.

```json
{"ios":{"find":true,"cameraEnabled":true,"camera":"ask","microphone":"allowed","notifications":"denied","push":"unavailable"}}
```

- `find` and `cameraEnabled` reflect Find my devices and Phone microphone and camera. Permissions are
  `ask`, `allowed` or `denied`. The push setting is `unavailable` in a build without push, otherwise `on` or `off`.
  Delivery also needs a registered relay and iPhone push enabled on the PC.
- The local dashboard's device list and events add `foreground` inside `ios`. The PC sets it while an inbox read
  is pending and for five seconds after it ends. It is a recent activity signal. Neither Tailscale presence nor
  a battery report from Shortcuts proves the app can respond. Other peers don't receive this object.
- With this field, `POST /api/devices/{id}/action` for `ring` returns `canStop:true` for the open app or
  `canStop:false` for a push alert. Acceptance alone does not confirm playback. Section 50 describes the ring
  acknowledgement. The open app plays a system alert without notification permission. A push alert can only
  be silenced on the phone. A missing route or notification permission returns HTTP 409 with instructions.
  If the app stops polling immediately after a read, the PC withdraws unread foreground ring and camera
  requests after five seconds. A tracked ring emits a failed action event. A camera prompt already shown
  to the user keeps its normal approval window.
- Builds that omit `ios` keep the earlier behavior. The app's optional local network check browses
  `_orbithread._tcp` only on request. It never uses a browse result for pairing or connection.

### Android refresh

- App in foreground: refresh every 10 s. Widgets: refresh button + WorkManager every 15 min (network constraint).
- Each refresh: collect own status → `POST /api/report` to every known agent (parallel, 3 s timeout) →
  `GET /api/devices` from every reachable agent → merge by id (newest `updatedAt` wins; own phone + its
  accessories always from live local data) → cache JSON → update widgets.
- Known agents = paired agents + any `agent:true` device seen in a `/api/devices` reply.

---

# v1.1 additions: find, left-behind, messaging, notifications, background

Everything above still holds. `proto` stays 1; new fields are optional, so old clients keep working.

## 9. New model fields

```jsonc
// Location
{ "lat": 12.9716, "lon": 77.5946, "accuracyM": 25,
  "time": "2026-11-01T10:00:00Z",
  "source": "gps" }            // gps | network | windows | disconnect (= the phone's position when an accessory dropped)
                               // | nearby (= a laptop borrowing a paired phone's fix, see below)

Status.location       // optional; laptops only, when Windows location is on and config "location" is true. A laptop
                      // with a paired phone next to it (phone connected to it over Bluetooth, or same Wi-Fi SSID and
                      // /24) and a phone fix ≤ 15 min old uses that fix (source "nearby") and skips its own Windows fix
Report.location       // optional; phone's last known location (only if permission granted)
Accessory.location    // optional; where the host was when this accessory last disconnected (phone: its fix; a laptop
                      // with location on: its Windows fix or a nearby phone's, ≤ 10 min old, else a fresh one)
Accessory.lastConnected  // optional RFC3339; last time it was seen connected
Device.location, Device.lastConnected   // copied from the above when merging
```

`Device.actions` gains:
- `ring` / `ring_stop` for: every agent, every `report` device (phones), every accessory of a phone that is earbuds
  or headphones (by kind) or says `ring:true`, and every accessory of an agent that says `ring:true` and is
  connected (v3; older agents' accessories get no ring). Agents also list `pause_media`.

## 10. Messages

Envelope `Msg`:
```jsonc
{ "id": "1a2b3c4d5e6f7081",       // 16 hex, random, set by the sender; used for dedupe everywhere
  "type": "notification",          // see table
  "from": "android-3f2a…",         // sender device id
  "fromName": "Pixel 8",
  "to": "*",                       // a device id, or "*" = every phone and agent except the sender
  "time": "2026-11-01T10:00:00Z",
  "body": { … } }
```

| type | body | sent by | receiver does |
|---|---|---|---|
| `notification` | `{key, pkg, app, title, text, category?}` | phone (listener) | agent: Windows toast "app · fromName" + feed (`key` > 256 bytes: ignored; `pkg` and `app` capped at 256 bytes, `title` and `text` at 4 KiB each); phone: post mirrored notification (channel "Other devices") |
| `notification_removed` | `{key}` | phone | agent: drop from feed; phone: cancel mirrored one |
| `notification_dismiss` | `{key}` | agent/dashboard → the phone that owns `key` | phone: `cancelNotification(key)` (dismiss on the real phone) |
| `notification_action` / `notification_action_result` | see 41 | PC ↔ the phone that owns `key` | reply to it or press one of its buttons (`notification` then carries `actions`, 41.1) |
| `ring` | `{target?}` (`target` = accessory device id, e.g. `acc:bt:AABB…`) | anyone | ring this device (or that accessory: a phone plays on its A2DP output, an agent on the accessory's own render endpoint — section 12), 30 s max, until `ring_stop` |
| `ring_stop` | `{target?}` | anyone | stop ringing |
| `clipboard` | `{text, sensitive?}` (≤ 1 MB) | anyone | set the system clipboard; quiet toast/notification "Clipboard from fromName". `sensitive: true` = a one-time code or other secret (agents set it for a lone 4–8 digit code or a code from the notification feed): the receiver marks the clip private, keeps it out of clipboard history and sync, shows no preview (agents also clear it after 60 s) |
| `share` | `{kind:"url"\|"text"\|"file", url?, text?, name?, size?, fileId?, via?}` | anyone | url: agent opens default browser + toast; phone: notification, tap opens. text: like clipboard. file: download `GET /api/files/{fileId}` from agent `via` (agent id; look its host up in the device list), save to `Downloads\Orbit\` (Windows: `%USERPROFILE%\Downloads\Orbit`; Android: MediaStore Downloads/Orbit), toast/notification that opens it |
| `alert` | `{title, text, deviceId?, kind?, app?, note?}` (`kind` "app": In Orbithread only applies, 33; `note`: a vault note it opens, below) | phone/agent | toast / notification (used for left-behind, low battery, AI agents' notifications sent to all devices — 40) |
| `sync_settings` | `{media, dnd, at}` | any device whose user changed a sync switch (`to:"*"`) | store the switches if `at` is newer (docs/SYNC.md 3) |
| `media_sync` | `{device, app?, title?, at}` | a device where the user started playing, `sync.media` on (`to:"*"`) | pause own media if playing and started before `at` |
| `dnd_sync` | `{on, device, at}` | a device where the user switched DND, `sync.dnd` on (`to:"*"`) | follow (switch DND, or — Windows — keep Orbithread's toasts quiet) |
| `dnd_set` | `{on}` | a PC's dashboard → one device with `dndSettable` | switch own DND |
| `ack` | `{of, id?}` | phone → the PC that sent the `ring` or `clipboard` | agent: the `ack` event (50); never relayed |

### Delivery (agent side)

`POST /api/msg` (key) with a `Msg`:
1. Drop if `id` was seen in the last 10 min (LRU 1024). Reply `{"ok":true}` either way.
2. If `to` is this agent's id or `*` and `from` ≠ self → handle locally (table above).
3. If `to` is a phone (`report` device) or `*` → enqueue in that phone's inbox (for `*`: every known phone except `from`).
   If `to` is an accessory id → re-target to its parent (`to` = parentId, `body.target` = accessory id) and continue.
4. Unless the request carries `X-Orbit-Hop: 1`: forward to every other **online** agent (`POST /api/msg`, same body,
   `X-Orbit-Hop: 1`, 3 s timeout, in parallel, errors ignored). If `to` is one specific agent, forward only to it.
   A message that waits less than its type's time in this agent's inboxes (22.2: the media islands' presses)
   is forwarded with `X-Orbit-TTL: <seconds>`, and waits that long in the next agent's inboxes. An agent honours
   `X-Orbit-TTL` only with `X-Orbit-Hop: 1`, only to shorten the time, and an older agent ignores it.

`POST /api/devices/{id}/action` with `ring` / `ring_stop`: agent target → forward as today (agents implement
`ring`/`ring_stop` in `POST /api/action`); phone or accessory target → build a `Msg` (`from` = this agent) and deliver
as above. `pause_media` = media Stop key (`VK_MEDIA_STOP`) on agents.

`GET /api/inbox?device=<phoneId>&wait=25` (key) — long poll. Returns at once if the inbox has messages, else
waits up to `wait` s (max 25): `{"msgs":[Msg…]}` (possibly empty). Returned messages are removed. Inbox: max 200
per phone, TTL 10 min (`ring`: 2 min). Phones dedupe by `id` (they may see a message twice after switching agent).

`POST /api/files` (key), raw request body, header `X-Orbit-Name: <url-encoded file name>` →
`{"fileId":"<16 hex>","name":"…","size":123,"sha256":"…"}`. Max 8 GB (512 MB before 4.9). Stored in
`%LOCALAPPDATA%\Orbit\files\`, deleted after 24 h (2 h before 4.9). Resumable uploads, folders, the offline queue: 43.
`GET /api/files/{fileId}` (key) → the bytes, `Content-Disposition: attachment; filename*=UTF-8''…`; answers `Range`
(206) and names the file's SHA-256 in `X-Orbit-SHA256` when known (43.2).
Sending a file = upload to one agent (yours, or the phone's home agent), then `share` Msg with `fileId` and `via`.
If the receiver is that agent itself it moves the local file instead of downloading.

`GET /api/notifications` (key) → `{"items":[{"id","from","fromName","time","key","pkg","app","title","text"}…]}`
(newest first, last 100, in memory). `DELETE /api/notifications` (key 🔒) clears; `DELETE /api/notifications/{id}`
(key 🔒) removes one and sends `notification_dismiss` to its phone.
`POST /api/notifications/seen` (local) `{"time":"<RFC 3339>"}` → the dashboard has shown everything up to `time` (never
moves back); items newer than that are the tray's unread count, "Notifications (3)".
`POST /api/notifications/{id}/action` (local) `{"index","text"?}` → reply or press a button on the phone (41.4).
`POST /api/notifications/{id}/copy-code` (local) → `{"ok":true}`: the agent copies that item's one-time code itself, as
the toast's "Copy code" does — private (Windows clipboard history and cloud sync excluded, no clip sync to phones) and
cleared after 60 s if still there; 404 when the item is gone or carries no code. The dashboard uses it instead of the
browser's clipboard API, which can't mark a copy private.

Toasts for mirrored notifications (title "<device>: <app>", 19.6): clicking opens the dashboard's notification centre
(`orbit:notifs`); buttons "Copy code" (only when title/text carry a one-time code: an Otp keyword plus a 4–8 digit code,
not an amount or part of a longer number) → `orbit:notif:code:<feed id>`, and "Dismiss" → `orbit:notif:dismiss:<feed id>`
(same as `DELETE /api/notifications/{id}`, origin local). The arguments carry only the feed id: the agent copies the code
from its own feed, so another local process activating the toast COM server can't put text on the clipboard; unknown ids
are ignored.

`POST /api/app/open` (key 🔒) `{"url":"https://…"}` → opens an http(s) URL in the default browser (dashboard map links);
`{"intent":"…"}` instead shows the Orbithread window with that window intent (the quick launcher's hand-offs, 23.4).

`GET /api/app/licences` (local only) → `{"notices":"…","licence":"…"}`: THIRD_PARTY_NOTICES.md and LICENSE as embedded
in the agent (internal/notices), for Settings → About → Open-source licences.

`POST /api/clipboard` (key 🔒) `{"to":"*"|"<id>"}` → reads this PC's clipboard text and sends it as a `clipboard` Msg.

Agent config additions: `"notify": true` (toast phone notifications), `"location": true` (laptops: report location).
`PUT /api/config` accepts both.

## 11. Phone background

- Foreground service `OrbitService` (type `specialUse`, plus `connectedDevice` for the warm Bluetooth links of 20.4 on
  Android 14+ only while `BLUETOOTH_CONNECT` — that type's prerequisite — is granted; if refused, `specialUse` alone), started on app launch, `BOOT_COMPLETED`, `MY_PACKAGE_REPLACED`.
  Low-importance ongoing notification "Orbithread · 3 of 6 online". Setting "Run in background" (default on).
- **Home agent**: first reachable known agent (sticky; on error try the next). The service long-polls its inbox
  (`wait=25`; backoff 5 s → 60 s on errors; paused while there is no network) and posts a `Report` to all agents every
  5 min. WorkManager 15-min sync stays as a fallback.
- Settings show: battery optimisation (request "unrestricted"), notification access, location, and a hint for
  sideloaded apps: *App info → ⋮ → Allow restricted settings* (Android 13+) before notification access can be granted.

### 11.1 Turn Orbithread off (phones, 5.x)

- One switch on the phone ("Turn Orbithread off" / "Turn Orbithread on"), kept on the phone only, no timer. While off the phone
  sends nothing and handles nothing it receives (Android: one gate in front of every request, `OrbitOff`; the service,
  the phone-link server, the event streams and the periodic sync stop, received messages are dropped. iPhone: the
  same gate where every request is built; the 10 s refresh stops).
- **Going off, once:** before it stops, the phone posts one `POST /api/report` to each paired PC, in parallel, at most
  2 s in all, not over Bluetooth, never retried:
  `{"id","name","kind","os","version","time","network":{"type":"unknown"},"off":true}` — who it is and `off`, nothing
  about it (no battery, location, media, accessories, Do Not Disturb). A PC that knows `off` shows the phone as
  **Off** (offline, not an error) from that report until a report without `off` arrives (the phone was turned on).
  An older PC ignores the unknown field: it keeps the phone's report as the newest one (no battery) and shows it online
  until the report goes stale (`reportFresh`, 20 min) or Tailscale says the node is offline.
- **The iPhone** sends the same goodbye from its own report (`{"id","name","kind":"phone","os":"ios","version","time",
  "off":true}`, no battery), the same way: once, in parallel, 2 s at most, its one request let through the gate
  (`OrbitOff` in Core/OrbitOff.swift, checked where AgentClient builds every request). Its push is unregistered first
  (`DELETE /api/push` on each PC, the relay's unregister), while requests still go out.
- **Turning on:** the next refresh posts an ordinary report (no `off`), then everything catches up as after being
  offline.

What a PC does with it (`model.Report.Off`, `registry/merge.go`, `server/msg.go`, `server/actions.go`):

- A report with `"off":true` is stored as that phone's newest report, as any report (it survives a restart in
  `reports.json`), keeping the last known location for Find. From then on the phone is **Off**: `online` false
  whatever Tailscale says, no battery, no media or Do Not Disturb, no actions, and `"off":true` on its device
  (`GET /api/devices`, the `devices` event and what other devices fetch; left out otherwise, so an older phone or PC
  just sees it offline). It doesn't go stale: Off lasts until a report without `off` arrives.
- Nothing is kept to ring it: `ring`, `ring_stop`, `agent_call` and `agent_call_end` aren't put in its inbox, and
  the `ring` action on it answers `409 {"error":"Orbithread is off on <name>."}`. Other messages wait in the inbox as for
  any offline phone, so it catches up when it's back.
- Going off raises nothing on the PC: battery triggers see no battery, left-behind and "left the home network" come
  from the phone itself, and a device that is off isn't shown as unreachable. The dashboard shows "Off" on its tile
  and device page where an offline device shows "Seen … ago".
- **A PC turned off** (48.2) says it the same way to its paired PCs without a new request: they already poll its
  `GET /api/status`, which answers the `503` with `"off":true`. The poller (`registry.go`, `statusReply`) marks that PC
  Off (offline, seen now, only waking left among its actions) until it answers `200` again; a timed pause's `503` (no
  `off`), an error or no answer is offline as before.

## 12. Find, left-behind, alerts (phone)

- **Ring this phone**: `USAGE_ALARM` sound at max alarm volume (restore afterwards), vibration, high-priority
  notification with *Stop*, 30 s max. **Ring an earbud/headphone accessory**: play a loud tone on `STREAM_MUSIC`
  while it is the connected A2DP output.
- **Last seen**: on Bluetooth `ACL_DISCONNECTED` of a bonded accessory, store
  `location` (source `disconnect`, a current balanced-power fix from Android's `LocationManager` if permission:
  its fused provider on Android 12+, else the network provider, GPS only when nothing else is on) + `lastConnected`. Shown as
  "Last seen 10:42 · map" (opens `geo:` / `https://maps.google.com/?q=lat,lon`).
- **Left-behind alert** (per accessory toggle, default on for earbuds/headphones): on a watched accessory's
  disconnect the phone stores the spot and its Wi-Fi BSSID and starts a location watch (`LeftBehindWatch`: Android's
  own location updates to a PendingIntent from the fused provider on 12+, else the network provider, never GPS; one
  balanced-power fix about every 2 min, handed over after 50 m of movement, for 2 h). An exit is a fix farther than
  200 m + the spot's accuracy + the fix's own (each capped at 100 m). Android delivers these fixes every 2 min only
  while Orbithread counts as in the foreground (its background service running); otherwise at most every 30 min, so the
  5-min check below runs as well. On exit it decides with free signals first, then that exit fix:
  reconnected / muted / older than 2 h → done; phone still on the same BSSID → not left (drift); accessory now
  connected to another Orbithread device (merged list: a laptop, the other phone) → done; phone > 200 m (+ accuracy) from
  the spot → notification "Realme Buds left behind?" with *Map* and *They're with me* (mute until next connect).
  An undecided exit, and phones without fine + background location or without a fused / network provider (no
  watch), fall back to a check every 5 min for 30 min that skips the fix while on the same BSSID. The watch ends on
  reconnect, mute, the alert turned off, a decision, or after 2 h.
  Still on the Wi-Fi of the disconnect no fix can raise the alert, so while the background service runs (it hears
  network changes) the watch waits: it starts when the phone leaves that Wi-Fi, for the rest of the 2 h, and pauses
  when the phone is back on it. Without the service (or without a known Wi-Fi) it starts at the disconnect as above;
  when the service stops, waiting watches start then (a check every 15 min also catches a service Android ended
  without notice), and when it starts it catches up with the Wi-Fi at once.
- One fresh fix is shared by everything asking within 60 s (two accessories dropping together cost one fix).
- **Low battery**: when any device in the list crosses ≤ 15 % (not charging) → notification once per crossing;
  optional "Fully charged" at 100 % while plugged. Setting toggles.
- **Calls**: optional (default off) "Pause PC media on incoming call" → on a `CATEGORY_CALL` notification send
  `pause_media` to every online agent.
- **Notification sync** (listener): skip own package, ongoing, group summaries, `com.android.systemui`,
  `com.tailscale.ipn`, user-excluded apps, and unchanged repeats (same key + title + text). Toggles: "Send my
  notifications", "Show other devices' notifications".
- **Companion app** (earbuds/headphones): button "Open companion app" launching the first installed of
  `com.realme.link`, `com.heytap.headset`, `com.oplus.melody`, else the Play Store search. (Noise-cancelling modes
  use realme's closed protocol, so Orbithread does not switch them.)
- **Share target**: Android share sheet → "Orbithread" (text, links, files) → pick a device or "All" → `share` Msg.
  Quick Settings tile "Send clipboard" (opens a transparent activity to read the clipboard, then finishes).

### PC accessories (v3, 2026-11-04)

- **What a PC lists** (`Status.accessories`, refreshed every 90 s, never on a request path): every Bluetooth device
  paired with it, connected or not — one read-only SetupAPI pass over the Bluetooth device class (`BTHENUM\`,
  `BTHLE\`, `BTHLEDEVICE\` nodes; paired devices keep their nodes present). Nodes are joined by the MAC in their
  instance id; a device needs its `…\DEV_` node (lone service nodes are noise). The BLE half of a dual-mode device that
  pairs under its own address with the same name ("Buds" / "LE-Buds") folds into the classic one. Names lose Windows'
  service suffixes (" Hands-Free AG", " Stereo", " Avrcp Transport", " LE", "LE-").
- **Kind**: name words first (buds → earbuds, WH-/headset → headphones, keys → keyboard, MX/mouse, controller/xbox/
  dualsense, speaker/JBL, tile/airtag/smarttag → tag, watch), else the classic Class of Device (`DEVPKEY` {2BD67D8B…},10:
  phone, headset/headphones, loudspeaker, keyboard/mouse/gamepad, wristwatch), else the BLE appearance
  (PKEY_Devices_Aep_Bluetooth_Le_Appearance {995EF0B0…},1: phone, watch, tag/keyring, HID keyboard/mouse/gamepad, audio
  sink → speaker, wearable audio → earbuds/headphones), else its services (HFP AG / PBAP / MAP → phone, A2DP sink /
  Hands-Free → headphones), else `other`.
- **battery** only while connected; **lastConnected** = the last 90 s scan that saw it connected, or Windows'
  last connected time (PKEY_DeviceInterface_Bluetooth_LastConnectedTime {2BD67D8B…},11) when newer; **location** (laptops
  with config `location` on): where the laptop was when it dropped (its fix or a nearby phone's, ≤ 10 min old; else
  one fresh Windows fix), source `disconnect`, only while disconnected. Both are kept in `%APPDATA%\Orbit\accessories.json`
  (written on a disconnect, entries of devices unpaired for 180 days dropped).
- **ring:true** when connected and one of this PC's active, pickable render endpoints (no Hands-Free, no virtual cable)
  belongs to it: the endpoint's PnP devnode carries the device's address, or its `PKEY_Device_ContainerId` equals the
  device's `DEVPKEY_Device_ContainerId` (never the built-in-device container `{00000000-0000-0000-FFFF-FFFFFFFFFFFF}`).
- **Ring**: `ring` with `target` = one of this PC's accessories plays a find tone on that endpoint only (WASAPI shared
  mode, 16 kHz mono PCM with AUTOCONVERTPCM): three rising beeps (2.0 / 2.5 / 3.15 kHz, 150 ms, 60 ms apart, 6 ms
  raised-cosine edges) then 650 ms quiet, looped; level ramps from ≈ -24 dBFS to ≈ -8 dBFS over 12 s; at most 30 s,
  `ring_stop` with the same target ends it. The default output, endpoint volume and mute are never touched. Without a
  target the PC rings itself as before.
- **Routing**: `POST /api/devices/acc:bt:…/action {"action":"ring"}` on the accessory's own PC rings at once and answers
  `200`, or `409 {"error":"WH-1000XM5 isn't connected to this PC as a speaker"}`; any other agent or phone sends the
  `ring` Msg to the accessory id and delivery re-targets it to the parent agent (section 10) — the same path as a
  phone's accessories. `ring_stop` is accepted for this PC's accessories even after they lost `ring`.
- **No left-behind** for PC accessories (the phone keeps its own alerts); UIs show "Last connected 10:42 · this PC"
  and, when known, a map link.
- **Not listed**: the user's own Orbithread phones (section 3), wired USB devices.

### Find my devices (Android)

- **What it shows**: one row per device with a valid `location` (not `0,0`, lat/lon in range; this phone itself left
  out): the haversine distance from this phone's own fix ("45 m", "1.2 km", "320 km"; "nearby (within ±X m)" when the
  device's `accuracyM` plus this phone's is at least the distance, and then no direction), the initial bearing in words
  ("NE · 42°") and an arrow toward it that turns with the phone (`TYPE_ROTATION_VECTOR`, else accelerometer +
  magnetometer; corrected to true north with Android's `GeomagneticField`, low-pass filtered; sensors registered only
  while the screen is shown; no compass → no arrow, the bearing is from north), the fix's age, source in words (GPS,
  network, Windows location, Mac location, where it was dropped, from a nearby phone) and accuracy ("±30 m"), dimmed
  when more than 24 h old. Tapping a row shows that device full screen: a big arrow and the distance, updating as the
  user walks. **Navigate**: `google.navigation:q=<lat>,<lon>` for `com.google.android.apps.maps`, else
  `geo:<lat>,<lon>?q=<lat>,<lon>(<name>)` for any maps app, else
  `https://www.google.com/maps/dir/?api=1&destination=<lat>,<lon>` in the browser. Orbithread's own PCs and phones without
  a position are listed under "No location" with the reason when it can be told (desktop and Linux PCs report none).
  Reached from a device's page ("Find my devices", opened on that device when it has a position) and from search.
- **Data**: nothing new on the wire. Opening the screen (and pull to refresh) runs the phone's normal refresh
  (`GET /api/devices` on every paired PC over whatever transport reaches it: home Wi-Fi, Tailscale, Bluetooth). Rows
  come from the phone's merged list; each device's position is the newest `location.time` any paired PC's own list has
  for it, so one PC that may not send positions doesn't hide another's. The last list is kept in memory and in
  `find-devices.json` in the app's no-backup folder: with no PC reachable the screen shows it, filled in from that copy,
  with "PC not reachable: showing positions from <time>". This phone's own position comes from Android's location
  service while the screen is shown (one fix at once, then updates every few seconds) and never leaves the phone; without
  the location permission the screen offers to ask for it (its prominent disclosure first).
- **Permission**: a PC sends positions only to phones it allows `location` (section 19.5). That is the default for a
  paired phone (trust "full"); trust "control" denies it and "ask" never prompts for it, so then no position arrives.
  When no PC sends a single position (other than this phone's own accessories'), the screen says to set Location to
  Allow for this phone in the PC dashboard's Settings → Permissions. Nothing changed on the PC side.

## 13. Wear additions — removed

The watch app's messages (`/orbit/ring`, `/orbit/find-phone`, `/orbit/quick`, watch left-behind) were dropped with
the Wear OS app on 2026-11-04.

## 14. SMS, calls, audio (v1.2)

Control travels as `Msg`s over Tailscale (section 10). **Calls always stay on the phone**: a PC (or a second
phone) shows the call and can answer, decline, hang up or dial, but the call is always carried by the calling phone.

### Messages

| type | body | direction | receiver does |
|---|---|---|---|
| `sms` | `{threadId, address, name?, body, time, inbound}` | phone → `*` on every received/sent SMS (once the phone stores a read list, 19.6: one Msg to each PC on it instead) | agent: store in that phone's cache, toast for inbound; phones: nothing (notification sync covers it) |
| `sms_sync` | `{threads:[{threadId, address, name?, messages:[{body,time,inbound}]}]}` (≤ 40 threads × last 30 msgs, newest first) | phone → agent that asked | agent: replace that phone's cache |
| `sms_request` | `{}` | agent → phone | phone: reply `sms_sync` to `from` |
| `sms_send` | `{requestId, address, body}` | anyone → phone | phone: SmsManager (multipart), then `sms` (outbound) or `alert` on failure |
| `call` | `{callId, state:"ringing"\|"offhook"\|"idle", number?, name?, incoming, time}` | phone → `*` on every state change (once the phone stores a read list, 19.6: one Msg to each PC on it and each other phone instead) | agent: toast with Answer on phone/Decline while ringing, call bar in dashboard; phone: notification with Answer/Decline |
| `call_action` | `{callId?, action:"answer"\|"decline"\|"hangup"\|"dial", number?}` | anyone → phone | phone: `TelecomManager.acceptRingingCall` / `endCall` / `placeCall(tel:)` |

Phone `Report` adds `"btName"` (its Bluetooth name, used to tell whether the phone is connected to a PC over
Bluetooth) and `"telephony": true` when it can do SMS/calls. Its Device then
lists actions `call` and `sms` (client-side meaning: open dialer / messages UI).

### Agent endpoints

| Method & path | Auth | Purpose |
|---|---|---|
| `GET /api/sms/{phoneId}` | key | `{"threads":[…], "syncedAt"}` from the in-memory cache; if empty or older than 10 min, also sends `sms_request` (client polls again) |
| `POST /api/sms/{phoneId}` | key | `{address, body}` → sends `sms_send` to that phone |
| `GET /api/calls` | key | `{"calls":[{phoneId, phoneName, callId, state, number, name, incoming, since}]}` active/ringing calls |
| `POST /api/calls/{phoneId}/answer` | key | no body; sends `call_action answer`: the call is answered on the phone and its audio stays there. `409` when the phone has no call (any more): a late toast / popup click opens nothing |
| `POST /api/calls/{phoneId}/{decline\|hangup}` | key | relays `call_action` |
| `POST /api/calls/{phoneId}/dial` | key | `{"number"}` → `call_action dial`; the call starts on the phone |
| `GET /api/audio` | key | `{"groups":[{"id","name","devices":[{"id","name","flow":"render"\|"capture","default","defaultComm"}]}]}` — endpoints grouped by physical device (container id) |
| `PUT /api/audio/default` | key | `{"id"}` → make it the Windows default (console + communications) |

**Call popup (Windows app).** Incoming ringing calls also show in a native topmost card at the bottom-right of the
primary work area, above the taskbar, that does not take the focus: caller (contact name, else number), "Incoming call
· <phone>", Answer on phone / Decline, and × to hide it for that call. Answered or ended, it closes. Several calls stack. Its buttons run the same flow as the endpoints above (origin `local`, paired
phones with the `call` action only). While the popup shows a call, that call gets no toast; the toast is the fallback
when the popup can't be created. The popup is hidden from screen capture, like the share banner (19.6).

## 15. Clipboard sync, screen control, app lock (v1.3)

### Automatic clipboard sync
- Reuses `clipboard` Msg; body adds `"auto": true` and `"hash"` (hex sha256 of the text). Text only, ≤ 1 MB, to `*`.
  Images: section 41 (v4.9, a reference to a staged PNG, `hash` = its pixel key).
- Sender: on local clipboard change (debounce 300 ms) send unless the text's hash equals the last hash this device
  *received* or *sent* (echo suppression). Skip sensitive clips: Windows formats `ExcludeClipboardContentFromMonitorProcessing`,
  `Clipboard Viewer Ignore`, or `CanIncludeInClipboardHistory` = 0; Android `ClipDescription.EXTRA_IS_SENSITIVE`.
- Receiver of an `auto` clip: set the clipboard silently (no toast), remember its hash.
- Toggles: agent config `"clipboardSync": true`; phone setting "Clipboard sync" (default on).
- Windows: `AddClipboardFormatListener` on a message-only window.
- Android: incoming always works. Outgoing: automatically while any Orbithread UI is visible; in the background Android 10+
  blocks reading, so a "Send clipboard" button on the ongoing notification + the QS tile. (The old "Automatic in
  background (advanced)" mode, which needed `adb shell pm grant … READ_LOGS` and "Display over other apps", was
  removed in Orbithread 3.)

### Screen control (control a PC from a phone or from another PC's dashboard)
- Agent config `"screen": true`; when on, agents list action `screen`.
- On a Mac whose display sleeps, `info`, `session` and `stream` first turn it on (≤ 5 s). A locked Mac stays locked.
- `GET /api/screen/info` (key) → `{"enabled":true,"monitors":[{"index":0,"width":2560,"height":1440,"primary":true}]}`
- `GET /api/screen/stream?monitor=0&fps=10&scale=0.5&q=60` (key) → `multipart/x-mixed-replace; boundary=frame`,
  each part `Content-Type: image/jpeg`. fps 1–20, scale 0.2–1, q 30–90. Header `X-Orbit-From: <name>` from the viewer;
  the agent toasts "<name> is viewing this screen" on session start and shows "Screen shared" in the tray tooltip
  while any stream is open. Max 2 concurrent streams. Frames skipped when unchanged.
- `POST /api/screen/input` (key) `{"monitor":0,"events":[…]}`; events:
  `{"t":"move","x":0.5,"y":0.5}` (0..1 of the monitor) · `{"t":"rel","dx":12,"dy":-4}` · `{"t":"down"|"up","b":"left"|"right"|"middle"}`
  · `{"t":"click","b":"left","n":1|2}` · `{"t":"scroll","dy":-3,"dx":0}` · `{"t":"text","s":"héllo"}` (unicode SendInput)
  · `{"t":"key","k":"enter"|"backspace"|"esc"|"tab"|"win"|"up"|"down"|"left"|"right"|"ctrl+c"|"alt+tab"|…}`.
- Dashboard proxy (to view another PC): `GET /api/devices/{id}/screen/stream`, `POST /api/devices/{id}/screen/input`,
  `GET /api/devices/{id}/screen/info` → forwarded to that agent with the same key.
- Phone UI: full-screen viewer (pinch zoom, tap = click, long-press = right click, two-finger drag = scroll,
  keyboard button for text/keys) and a "Touchpad" mode (relative moves, no video — cheap on battery/data).
- Controlling a phone from a PC: section 24 (over ADB, v3.7).
- More input events (v2.1): `{"t":"keydown"|"keyup","k":"ctrl"}` hold / release keys (combos allowed; keys still
  held when the session ends are released by the agent) · `{"t":"paste","s":"…"}` (≤ 1 MB): the agent puts the text on
  its clipboard (not synced back out) and presses Ctrl+V, so editors get it in one piece. `/screen/input` bodies may be
  2 MB. Key names add US-layout OEM keys: `backquote` `` ` ``, `slash` `/`, `backslash` `\`, `bracketleft` `[`,
  `bracketright` `]`, `semicolon` `;`, `quote` `'`.
- Smooth scrolling: `GET /api/screen/info` adds `"wheel": <units to one notch>` where the PC can scroll by less than a
  notch (120 on Windows, 40 on a Mac; absent = notches only). Then `{"t":"wheel","dy":15,"dx":0}` scrolls by that many
  units, at most 100 notches in one event, with the directions of `scroll`. A viewer sends it only when `wheel` is there
  and not in an admin session (48.4): the helper takes notches. An older agent refuses the whole batch (400).
- Mouse buttons still down when the session ends (`down` without `up`) are released by the agent, like held keys.
- Clicks close together on a Mac count up: two `click` events within 500 ms and 5 points of each other are a double
  click there, three a triple click, as Windows and Linux do by themselves.
- Remote mic (v2.1): `GET /api/screen/info` adds `"mic"`: the name of a virtual cable render endpoint
  (VB-CABLE "CABLE Input", VoiceMeeter, …) or `""`. `POST /api/screen/mic?session=…` (screen_control, a control
  session with an open stream), `Content-Type: audio/L16; rate=16000; channels=1`, body = 16 kHz mono PCM16LE,
  streamed (chunked). The agent answers `200 {"ok":true,"mic":"<cable>"}` at once (full duplex) and plays the audio
  into the cable until the body ends or the session ends; apps on that PC use the cable's capture side ("CABLE Output")
  as their microphone. `409` = no virtual cable. The banner adds "· their mic is on".
  Dashboard (local): `POST /api/devices/{id}/screen/mic?session=…` `{"mic"?: capture endpoint id}` captures this PC's
  default recording device and uploads it → `{"on":true,"mic":"<name>"}`; `GET` → `{"on","mic"?,"error"}`; `DELETE` stops.

### App lock (optional)
- Android: setting "Lock Orbithread" (default off): `BiometricPrompt` with `BIOMETRIC_STRONG | DEVICE_CREDENTIAL`
  (fingerprint, face or phone PIN) when the app opens (re-lock after 1 min in background). Sub-option "Also for
  power actions & screen control": widget/notification-triggered destructive actions open a small auth activity first.
- Windows dashboard: config `"lock": {"mode":"off"|"hello"|"pin", "pinHash":"pbkdf2-sha256$iter$salt$hash"}`.
  When not `off`, `GET /` does **not** inject the key; the dashboard shows a lock screen and calls
  `POST /api/app/unlock` (loopback + Host check only, no key) `{"pin":"1234"}` or `{"hello":true}` (Windows Hello via
  `UserConsentVerifier`, falls back to PIN when unavailable) → `{"key":"…"}`. 5 failed PINs → 30 s lockout.
  Dashboard re-locks after 5 min hidden. `PUT /api/app/lock` (key 🔒) `{"mode","pin?"}` sets it (PIN 4–8 digits).

Notes (v1.3 as built): `X-Orbit-From` is percent-encoded UTF-8 (agent accepts plain too). Each MJPEG part carries
`Content-Length`; a repeat frame is sent at least every 3 s. Scroll `dy` > 0 = wheel up. Screen off → `403`, third
viewer → `429`, info `{"enabled":false,"monitors":[]}`. When the dashboard is locked the boot JSON carries
`"lock":"pin"|"hello"` instead of `key`; `/api/app/unlock` also requires `Content-Type: application/json` and a matching `Origin`.

## 16. Scenes, timers, keep-awake, volume, charge limit, walk-away lock (v1.4)

- **Scenes**: agent config `"scenes":[{"id":"s:1a2b","name":"Goodnight","icon":"moon","steps":[{"deviceId":"…","action":"shutdown","delaySec":60}]}]`.
  `GET /api/scenes` (key) → `{"scenes":[…]}` merged from every online agent (dedupe by id, newest wins; another
  agent's scene with a step whose action this agent doesn't know is left out);
  `PUT /api/scenes` (key 🔒) replaces this agent's list; `POST /api/scenes/{id}/run` (key) → runs steps in order
  through the existing device-action routing (wake included), result `{"ok":true,"results":[{"deviceId","ok","message"}]}`.
  Destructive steps need the client's usual confirm on the scene as a whole. Phone app and widget list scenes;
  tray "Scenes" submenu.
- **Sleep timer**: UI only — `shutdown`/`sleep`… with `delaySec` (existing). Sleep/hibernate with delay: agent schedules
  internally (cancellable by `cancel`). `Status.pending` = `{"action","at"}` when a delayed action is scheduled.
- **Keep awake**: actions `keep_awake_on` / `keep_awake_off` (SetThreadExecutionState ES_CONTINUOUS|ES_SYSTEM_REQUIRED|
  ES_DISPLAY_REQUIRED on a dedicated thread; not persisted across restarts). `Status.keepAwake` bool.
- **Away rule** (always on, no setting; `server/awaypower.go`): the agent holds the system awake (display may sleep;
  Windows ES_SYSTEM_REQUIRED on the same thread as keep awake, macOS `caffeinate -s`, Linux not yet) so the PC can be
  reached. Once a minute it reads: an AI agent at work (the deck's count), the screen in use (a remote viewer, or
  media playing), Coding mode on, and — only when none of those and input stopped ≥ 2 min — presence at this PC (not
  at another computer, docs/PRESENCE.md 5). Away with nothing going on for 10 minutes releases the hold, so the OS's own sleep timer may
  sleep the PC; anything else holds it again and restarts the 10 minutes. Orbit never sleeps or shuts down the PC for
  it. Not in `Status.keepAwake` (that is the user's switch only).
- **Volume**: `POST /api/action {"action":"volume_set","value":0..100}`, `mute_on`/`mute_off` (IAudioEndpointVolume on the
  default render endpoint). `Status.volume` = `{"level":40,"muted":false}`. Device actions list them.
- **Charge limit** (phone): per device (phones, laptops) optional limit 50–100 %; when a charging device reaches it →
  notification "Unplug Pixel 8 — 80 %" once per charge session. Laptops' own Orbithread also toasts it.
- **Walk-away lock** (agent, opt-in): config `"walkAwayLock":{"enabled":false,"btName":"<phone BT name>","graceSec":60}`;
  when that Bluetooth device (paired to this PC) has been disconnected for `graceSec` after being connected, run `lock`.
  Settings picks the phone from paired BT devices.
  Optional `"minRssi": -75` (dBm, −110…−30; 0/absent = off; Windows only, `platform.BLERSSI`): each check (every 10 s)
  also listens to BLE advertisements for 4 s; when the device is heard, it counts as present only at `minRssi` or
  stronger (median of the scan), so walking away locks while the link still holds, and a BLE device that advertises
  without staying connected (watch, tag) arms it too. Not heard: the connection alone decides. Not in the dashboard
  yet (config / `PUT /api/config` only).

## 17. Contacts & recent calls (v1.5)

| type | body | direction |
|---|---|---|
| `contacts_request` | `{}` | agent → phone |
| `contacts_sync` | `{contacts:[{id, name, starred, numbers:[{number, label}]}], recents:[{number, name?, type:"in"\|"out"\|"missed", time, durationSec}]}` (all contacts with a number, ≤ 3000; recents ≤ 50) | phone → agent that asked |

- Phone: needs READ_CONTACTS (+ READ_CALL_LOG for recents, already requested in "Calls & SMS"). Also pushes
  `contacts_sync` to `*` after a call ends (fresh recents) at most once a minute.
- Agent: memory-only cache per phone. `GET /api/contacts/{phoneId}?q=` (key) → `{"contacts":[…],"recents":[…],"syncedAt"}`;
  `q` filters by name/number (case/accents-insensitive, digits-only match for numbers). Empty or older than 30 min →
  also sends `contacts_request` (client polls again).
- Dashboard: in the phone panel and the call bar area a "Contacts" view: search box (type-to-filter), Favourites,
  Recents (missed in red), all contacts A–Z; each row → Call (PC/phone audio, as in section 14) and Message.
  SMS threads show contact names from this cache.

## 18. Orbithread power saver

Orbithread's own low-resource mode. Whatever Orbithread does, it does with the least: the voice model is unloaded, the clock has
no seconds, nothing animates, scans run less often. Its only tie to the system's power settings is the link below;
otherwise the system power plan (18.0 below) is Coding mode's (53).

**Link with the system's battery saver** (`orbitsaver.Link`, `server/saverlink.go`, always on): turning either on
turns the other on, whichever is first. The system's side is the agent's PowerSaver (18.0, the same switch Coding
mode uses), read every 30 s and right after Orbithread power saver changes: on when powersave.json exists or the OS says
so (Windows `GetSystemPowerStatus` SystemStatusFlag 1 = battery / energy saver; macOS Low Power Mode on every power
source; Linux power-profiles-daemon `power-saver`). Orbithread power saver turned on this way has `why: "system"` and goes
off when the system's saver does; the system's saver the link turned on goes off with Orbithread power saver (not while
Coding mode is on, which switches it itself). One turned on by hand stays on when the other goes off. Only changes
between two readings count, and what the link switches counts as seen, so it never answers itself.

**Migration (6.x):** the old Power saver button switched the system's power plan. `power_saver_on` / `power_saver_off`
now switch Orbithread power saver; Coding mode is the only thing that still switches the system's power saver.

- Actions `orbit_saver_on` / `orbit_saver_off`, on every agent (all platforms, also in demo and dry-run). The old ids
  `power_saver_on` / `power_saver_off` stay listed and do the same (scenes, Smart triggers and phones that know only
  them keep working). Messages: "Orbithread power saver on for <name>" / "… off …".
- Status: `orbitSaver` (bool, only while on) and `orbitSaverWhy` (`"hand"`, `"battery"` or `"system"`); `powerSaver` mirrors
  `orbitSaver` for older clients. Device carries the same fields (registry merge).
- State: `orbit-saver.json` in the config dir (`{on, since, why, autoBelow}`; removed when all zero). Survives restarts.
- Battery rule (Settings → Orbithread power saver, off by default): `autoBelow` N (10..80 %, 0 off). On battery at or below
  N it turns on once (`why: "battery"`); on the charger it turns off, only if the battery turned it on. Turned off by
  hand below N, it stays off until the next charge. Turning it on by hand makes it `hand` (the charger leaves it on).
- What it does while on:
  - Voice: the speech and wake-word models unload; wake word, voice commands and dictation pause. Voice status
    `saver: true`, shown as "Paused by Orbithread power saver".
  - Meetings and recordings keep recording sound (a level check, no model, finds speech) but nothing reads it: the
    transcript, Claude's notes and the screenshots wait. The meeting goes in `orbit-saver-queue.json` (data dir,
    `[{kind: "meeting", key: <folder>, title, at, tries}]`); when the mode turns off (or 1 min after start when off)
    each is read again from its sound (49.x "Read again") and written up, at most 3 tries each. Meeting screenshots
    are taken 6 times less often; Claude doesn't answer meeting questions.
  - Screenshots to the phone (`pcshots`) stop; media cover art isn't fetched (`art` is left out).
  - Scans run less often: discovery ×4, battery ×5, Bluetooth ×4, walk-away ×3, Coding mode's power hogs ×3,
    location ×2.
  - Windows: hidden dashboard windows give back their memory (gaming mode's free), a minimised WebView2 is suspended.
  - Island: chip `{id: "saver", icon: "eco", words: "Orbithread power saver is on"}`; tray: an "Orbithread power saver" check.
  - Dashboard: no seconds on clocks (one tick a minute), reduced motion forced, no blur, polls 4
    times slower, media visualizer and cover art off.
- Phones: a PC's `orbitSaver` makes the phone go easy too (refresh 4 times less often, no moving animations). The phone
  has its own Orbithread power saver switch (Settings → General), optionally on with Android's Battery Saver. The phone's
  toggle sends `orbit_saver_on/off` when the PC lists them, else the old ids.
- Local API: `GET /api/saver` → `{on, why, since, autoBelow, hasBattery, waiting: [{kind, key, title, at, tries}],
  scans: [{id, every, saver}]}` (seconds); `PUT /api/saver {on?, autoBelow?}` → the same. Home shortcut `saver`
  toggles it. CLI: `orbit saver on | off | toggle | status`. Quick search: "power saver", "eco", "save power".

### 18.0 System power saver (Coding mode only)

No action switches this any more: Coding mode (53) uses it through the agent's PowerSaver. What it does:
- On: remember current scheme GUID, overlay (power mode) and energy-saver values in `%APPDATA%\Orbit\powersave.json`;
  then `PowerSetActiveScheme(Power saver a1841308-3541-4fab-bc81-f71556f20b4a)` if that plan exists (else keep the
  current plan); `PowerSetActiveOverlayScheme(Best power efficiency 961cc777-2547-4f9d-8174-7d86181b8a7a)`;
  Energy saver always on: set the energy-saver battery threshold (subgroup `de830923-a562-41af-a086-e3a2c6bad2da`,
  setting `e69653ca-cf7f-4f05-aa73-cb833fa90ad4`) to 100 for DC, and the Windows 11 24H2 "energy saver on AC" policy
  if present, on the active scheme, then re-apply the scheme.
- Off: restore exactly the remembered values (delete the file). Survives restarts (state read from the file).
- No admin required (per-user power APIs); if a step fails, apply the rest and report which parts failed in `message`.
- **macOS**: Low Power Mode (`powersave_darwin.go`, `lowpower.go`). Listed (`power_saver_on/off` in `actions`) only
  when `pmset -g custom` has `lowpowermode` (or `powermode` on Macs with High Power Mode: 0 automatic, 1 low, 2 high).
  On: the value per power source is saved in `powersave.json` as `scheme` (`"lowpowermode b=0 c=1"`), then
  `pmset -a <key> 1`; Off: each source back to its saved value (sources already there are left alone). Writing needs
  root: `sudo -n /usr/bin/pmset …` through `/etc/sudoers.d/orbit-power` (only `pmset -a|-b|-c|-u
  lowpowermode|powermode 0|1|2` for the user, `visudo`-checked); when the rule is missing, one `osascript … with
  administrator privileges` prompt installs it and runs the change, only if the Mac had input in the last 2 minutes
  (else the action fails: "needs a one-time approval on the Mac"). The failed part is named "Low Power Mode". No
  power mode or energy saver parts. Hibernate stays off the list: macOS owns `hibernatemode`.
- Clients: Coding mode's "System power saver" setting (53); no toggle of its own.

### 18.1 Gaming mode as an action

Actions `gaming_on` / `gaming_off` on every agent that runs built-ins (Windows, macOS, Linux; demo and dry-run too,
since they only change Orbithread's own setting): gaming mode (docs/NOTES.md 6, `agents.gaming` in config) on by hand for
3 hours (the Settings row's default; `PUT /api/agent/settings` `{"gaming":{"on":true}}` is the same), or off. Off
ends only the hand-set time; while `auto` is on, a full-screen game still turns it on. Permission: `power`, like keep
awake and power saver. `Status.gaming` (bool, on right now) and `Status.gamingUntil` (RFC3339, only while it is on by
hand) → Device `gaming` / `gamingUntil`; `gaming` without `gamingUntil` = on because a full-screen game runs.
- What it turns off on that PC besides the agents (docs/NOTES.md 6, `agent/internal/server/gaming.go`): meetings
  (none starts, 49.8; a meeting on when it is switched on by hand stops the normal way and its recording is saved, one
  on when a full-screen game turns it on is left alone until it ends) and voice (49.2: the speech models, the voice
  detector, the natural voice and Claude Code are freed, the microphone is let go); hidden web views and the photo
  thumbnails are freed and the memory given back to the system. Everything comes back when it ends. Phones' calls,
  messages, priority calls and actions are unchanged.
- Clients: a toggle, never a grid tile. Dashboard: built-in shortcut `gaming` for this PC (Home's shortcuts, the
  island runs it by the same id, SYNC.md 2b), and the quick launcher. Android: the client-side pin
  `dev:gaming:<pcId>` (Shortcuts "+" sheet, launcher shortcuts) sends `gaming_off` when it is on by hand, else
  `gaming_on`. iPhone: the device's button that changes it. Older clients ignore the two ids or show them as plain
  buttons.

Notes (v1.4 as built): `GET /api/bluetooth` (key 🔒) lists this PC's paired BT devices (walk-away picker); agents fetch
each other's own scenes with `GET /api/scenes?local=1`. Scenes carry `updatedAt`; icons `moon sun power film gamepad
briefcase home coffee`; a step's `delaySec` is that action's own delay. Run results add `name`, `message`, per-step
`action`. Only one delayed action can be pending (a new one replaces it); `delaySec` also applies to sleep and lock.
`PUT /api/config` accepts `chargeLimit` and `walkAwayLock`.

## 19. Security v2 (supersedes sections 2, 4.3, 6, 10, 14, 15 wherever they conflict)

The shared network key is **removed**. Every device pairs with every PC it talks to and gets its own token.
Existing installs must re-pair once.

### 19.1 Identity
- **Tailscale WhoIs** on every non-loopback connection: `tailscale whois --json <ip>` (cache per IP 10 min, drop on
  error). Accept only nodes owned by the same login as this PC's Tailscale user, not tagged (unless config
  `trustTags:[…]`), not shared-in. Everything else: `403` before any other handling (including `/api/ping`, `/`).
- **Listen** only on 127.0.0.1 and this PC's Tailscale IPs (re-bind when they change: checked every 30 s, every 5 s
  until one is bound, and at once when the tailnet-range addresses on this PC's interfaces change, which asks
  Tailscale again; a listener whose `accept` failed, or that doesn't take a TCP connection from this PC itself on
  two tries, is closed and bound again) with
  `SO_EXCLUSIVEADDRUSE`; additionally require the connection's local address to be one of those. `allowLan` removed.
  Demo mode binds 127.0.0.1 only.

### 19.2 Pairing
- PC dashboard → "Pair a device" → one-time code (8 chars, Crockford base32, 5 min, single use; 5 wrong tries per source address lock that address
  out of the code, 20 wrong tries in total burn it — one device on the network can't burn the code the user is typing) shown
  as QR `orbit://pair?v=2&id=<agentId>&name=<n>&host=<tailscale IPv4>&port=<p>&code=<code>` + the code as text.
- Phone: scans → confirm dialog "Pair with Desk PC (100.x.y.z)?" → `POST /api/pair`
  `{"code","id","name","kind","os","token"?}` (no auth; WhoIs must pass; 5/min per IP).
  Agent stores a device record `{id, name, kind, nodeId (WhoIs StableID), tokenHash (sha256), perms, pairedAt}`
  and replies `{"token","agentId","agentName"}` (token = 32 random bytes, base64url). Toast "Pixel 8 paired".
- PC ↔ PC: PC B's dashboard lists Orbithread agents found on the tailnet (WhoIs-verified) with "Pair"; the user types the code
  shown on PC A; B sends `POST A/api/pair` including `"token"` = a token B minted for A (B stores A's record), A
  replies with its token for B → mutual in one step.
- PC ↔ PC without Tailscale (5.0): PC B types the 16-character code PC A shows (`lanCode`); 20.1b.
- Deep links never pair silently; hosts outside the tailnet ranges are refused. Android (5.1.1): an `orbit://pair` link
  from another app only fills in the in-app "Pair a device" screen (PC name, address, key); nothing pairs until the
  user presses its Pair button. That screen and the pairing dialog say what the PC will be able to do: send files and
  messages and, only if left on, read texts, contacts and call log (one switch, off by default) and see notifications.
- Re-pairing (Android): a code for a PC id this phone is already paired with replaces its token and key only after
  an explicit "Replace pairing for <name>?" dialog that lists the old and new address and key fingerprint, and only
  from the in-app QR scanner or manual entry. An `orbit://pair` link from another app for an already-paired id is
  refused ("scan its code in Orbithread"), and while any pairing dialog is open such a link is ignored (it never replaces
  the dialog). Manual entry takes the id from `/api/ping` and refuses a blank or > 64-character one; an answer to
  `POST /api/pair` naming an already-paired id is stored only when the user confirmed "Replace pairing" for that id.
  A code without a Tailscale host (home-network pairing) keeps the stored one.

### 19.3 Requests
- Clients (Android) send anything to a tailnet address — token requests, `/api/ping`, `/api/pair` — only bound to the
  phone's Tailscale network: a network with the VPN transport whose own addresses include 100.64.0.0/10 or
  fd7a:115c:a1e0::/48 (socket and MagicDNS lookup both on it). A 100.64/10 address on Wi-Fi or cellular (carrier
  CGNAT, a hostile hotspot) does not count. No such network → the Tailscale step fails as unreachable and the next
  transport is tried; the token never goes over a network that is neither that VPN nor the pinned home-network TLS
  channel (or bonded Bluetooth, 20.2).
- `Authorization: Bearer <device token>`; the agent looks up the record by token hash **and** requires the WhoIs StableID of
  the remote IP to equal the record's `nodeId`. Failure → 401 after 250 ms; per-IP limit 10 failures/min, toast after
  10 failures. The authenticated peer `{deviceId, name, kind, perms, local}` is attached to the request context.
- Outgoing tokens (this PC → other agents) are stored DPAPI-encrypted (user scope); incoming only as hashes. Config and
  data move to `%LOCALAPPDATA%\Orbit` (migrated once from `%APPDATA%`).
- `from` / `fromName` of every Msg posted directly are **set by the agent** from the peer. Msgs relayed by a paired
  agent (perm `relay`) keep their `from`, but the receiving agent sets `origin:"remote"` and `relayedBy` = the
  authenticated relaying PC (any client-sent `relayedBy` is dropped). A PC can't relay as a PC the agent knows
  (paired or on the tailnet) → 403. Phones never apply PC trust (telephony without asking, media control, clipboard
  sync …) to the `from` of a message with `relayedBy` ≠ `from`. `origin` = `"local"` only when created by the local
  dashboard session of a PC (the user is at that PC), else `"remote"`.
- `GET /api/inbox` takes no `device` parameter: it is the peer's own inbox. Only paired phones have inboxes.
- Client timestamps are clamped to receipt time ± 5 min. Scenes are accepted only from the agent that owns them,
  `updatedAt` clamped to now.

### 19.4 Local dashboard
- No key in the page. The agent opens the window at `http://127.0.0.1:<port>/#launch=<one-time token, 60 s>`;
  the page calls `POST /api/app/session {"launch"}` → `Set-Cookie: orbit_session=…; HttpOnly; SameSite=Strict; Path=/`
  (12 h, cleared on lock). Session creation also requires that the loopback peer process runs as the same Windows user
  (GetExtendedTcpTable → PID → token SID). Local session = all permissions, `origin:"local"`.
- "This PC" (local session, `local` routes, `/` and the dashboard files) means a loopback source on the plain
  listener only: requests over the home network or Bluetooth transports never count, whatever address they claim.
- Browser access from other devices is removed. Second-launch "show" and installer "quit" use a named pipe
  `\\.\pipe\orbit-<userSID>` with a current-user-only DACL instead of HTTP. The agent creates its first instance
  with `FILE_FLAG_FIRST_PIPE_INSTANCE` (a name someone else took first is logged, not shared), and a client sends
  nothing until `GetNamedPipeServerProcessId` → process token shows the server runs as the same user.
- App lock: PIN ≥ 6 digits; failed attempts back off exponentially (persisted); in Hello mode the PIN is accepted only
  when Hello is unavailable; relock after 5 min idle or hidden (input in any Orbithread window counts: the windows share the
  last input time through localStorage, since a relock locks every session).
- WebView2: only navigations to the dashboard origin; new windows denied (external links go through `/api/app/open`);
  no context menu, autofill, host objects or devtools in release; ignore `WEBVIEW2_*` env overrides;
  `SetDefaultDllDirectories(LOAD_LIBRARY_SEARCH_SYSTEM32)` at start.

### 19.5 Permissions (per paired device, editable in the dashboard; values allow | ask | deny)
`power, media, ring, wake, notify, clipboard, files, telephony, location, scenes, relay, screen_view, screen_control`.
Defaults: phones → allow, except `screen_view`/`screen_control` = ask, `relay` = deny. PCs → allow, except
`screen_*` = ask. `ask` = consent prompt on the PC (topmost dialog, 30 s, default Deny, "Always allow this device").
Every route checks its permission; local session bypasses.
- `approve` (5.1.1): answering an AI agent's request to run a tool (`POST /api/agent/messages/{id}/answer` on a
  message with `tool`, such as "Allow once"). Default: allow for phones and tablets, ask for PCs; a device paired
  before 5.1.1 gets the default for its kind when the config loads (a device whose every permission is `ask` gets
  `ask`). A plain question still needs only `notify`. Refused: 403 `{"error":"<name> isn't allowed approving what
  AI agents ask to run on this PC"}`; `ask` holds the request up to 30 s while this PC asks.
- `run_saved` (after v5.2): starting a command from this PC's *Commands* page (section 57). Default: **deny** for every
  device, also one paired before it existed and whatever `commands` says there (only a device whose every permission is
  `ask` gets `ask`). It means nothing for PCs, which are refused anyway. "Everything on the home network" (20.8) never
  raises it, and `allow` or `ask` here doesn't change the device's trust level.
- `heavy_work` (61): a paired PC may have its dictations, meetings and Claude prompts done here. Default: **deny** for
  every device and at every trust level, "Ask about everything" too; `allow` or `ask` here doesn't change the level.
  `ask` brings the consent prompt up once: a yes counts for 12 hours, a no for 10 minutes, and the other PC does the
  work itself meanwhile. It means nothing for phones, which are refused.
- `agent_jobs` (64): AI agents on a paired PC may start the commands marked for agents here. Default, levels and phones
  as for `heavy_work`; `ask` prompts before each start, naming the command.
- `agent_prompt`: writing to an AI agent's session (section 62). Default: **deny** for every device, phones and PCs,
  also one paired before it existed. No trust level turns it on, `ask` neither, and a `PATCH /api/paired/{id}` that
  sets `trust` ignores an `agent_prompt` in the same request: it takes a request of its own. Setting a level turns it
  off again. `allow` or `ask` here doesn't change the device's trust level.
- A consent prompt covers one request: a second request with a different detail (another action, command or port)
  gets its own prompt, also while the first is still open. A device has at most 3 prompts waiting (shown or queued);
  a request past that is refused at once.
- `location`: without it (allow; `ask` never prompts here) `GET /api/devices`, `GET /api/status`, the hello snapshot
  and the `devices` event carry no `location` at all (phones, this laptop, accessories' last-seen place). Clients
  must treat `location` as optional.
- `scenes` starts a scene; each step also needs the permission the same action on that device needs on
  `POST /api/devices/{id}/action` (relay for a step on another PC, wake for a magic packet; an `ask` prompt names
  the scene; each permission is asked once per run). Without it the whole scene is refused (403)
  before any step runs.
- A message one phone sends to `"*"` reaches another phone's inbox only if that phone holds the message's
  permission here (`telephony` for `sms`/`call`, `notify` for notifications and alerts…). A PC's own broadcasts
  (agent alerts, sync) and a message addressed to the phone are not filtered.

### 19.6 Feature hardening
- **Screen**: `POST /api/screen/session {"monitor","control"}` → consent per perm → `{"session"}`; stream and input
  require `?session=`; input without an active stream is rejected; session ends with the stream (60 s idle).
  Topmost banner "Screen shared with <device> · Open Orbithread · Stop" while any session is active (Open Orbithread shows the
  dashboard, Windows). Viewer name = paired device name.
- **Files**: write `Zone.Identifier` (ZoneId=3); strip Unicode Cf/bidi characters; reserved names checked on the first
  dot segment (+ `CONIN$`, `CONOUT$`); dangerous extensions (exe, msi, bat, cmd, ps1, vbs, js, jse, hta, scr, lnk, url,
  library-ms, searchConnector-ms, reg, dll, cpl, msc, jar, appx, msix; as built also theme, themepack, rdp, inf, xll,
  diagcab, jnlp and the like, macOS command/terminal/app/workflow/scpt, Linux desktop/sh/AppImage/deb/rpm: the
  list is `dangerousExt` in files.go; v5.1.1 adds py, pyw, pyz, pyzw and wsb) get `.download` appended; quotas: per device 16 GB
  per 2 h, total 32 GB (1 GB and 4 GB before 4.9, when files were ≤ 512 MB), keep ≥ 2 GB free. At most 4 uploads (`POST /api/files`) per device at once (→ 429; the local
  session has no cap); an upload must average ≥ 16 KB/s after its first 20 s and no read may stall > 20 s (→ 408),
  like phone screenshots — a stalled upload can't hold its slot for the 2 h transfer deadline.
- **Links**: never auto-open; toast/notification with an Open button; PC refuses loopback/private/link-local hosts;
  phone accepts only http(s), without URI grant flags.
- **Clipboard**: sync only between paired devices with `clipboard`; check privacy formats while the clipboard is open,
  honour `CanUploadToCloudClipboard`=0; remote clips have trailing newlines stripped.
- **Telephony** (phone side): `sms_send` and `call_action dial/answer` run without asking only for a paired PC the
  user let do that on the phone ("Let <PC> send texts, make calls and reply to notifications without asking": one
  switch per PC in Settings → Paired devices, set also by "Always allow from <PC>" on the confirm; off by default, also
  for PCs paired before 5.1.1), never for a relayed Msg, and only for a Msg that PC delivered itself (the phone got it
  from that PC's own inbox: a PC can write any `from` into its own inbox; a request another PC delivered asks, and its
  confirm offers no "Always allow"); otherwise the phone asks (full-screen confirm). `origin` alone
  never skips the confirm (5.1.1: the PC sets it itself). Numbers: digits and leading `+`
  only (no `*`/`#`). `sms_request`/`contacts_request` answered only for paired PCs allowed to read texts, contacts and
  call log on the phone (per PC: PCs paired before 5.1.1 keep what *Share calls & SMS* says; a PC paired later gets it
  only when the user leaves it on while pairing, off by default). A request another PC delivered in that PC's name is
  answered only straight to that PC, never through another one. Once that list is stored, `sms`, `call` and recent
  calls go only to the PCs on it (one Msg each; `call` also to each other phone), no longer to `*`. SMS/notification bodies matching
  one-time-code patterns are redacted unless "Forward one-time codes" is on (default off). `notification_dismiss` only for
  keys this phone sent in the last 24 h, never for system/security/banking apps.
- **Audio routes** (`/api/audio/*` writes) local-only, IDs must be enumerated endpoints — except
  `PUT /api/audio/output` (22.3, perm media) so a phone can switch a PC's speakers.
- **Toasts / mirrored notifications**: title always prefixed with the authenticated device name.
- **Caps**: ≤ 32 paired devices; inbox 8 MB per phone, 64 MB total; SMS/contacts caches only for paired phones;
  a mirrored notification keeps ≤ 4 KB of title and ≤ 4 KB of text (UTF-8 safe; app name ≤ 256 B), and the
  one-time-code search runs on at most that (linear time);
  logs never contain tokens, numbers or message text.
- Transport: plain HTTP only ever travels inside WireGuard (tailnet IPs + loopback) or, when the user turns Bluetooth on,
  over encrypted RFCOMM links to bonded devices; the optional home network transport is TLS 1.3 with a pinned key (20).

### 19.7 Endpoints as built
Auth column: **open** = no token (WhoIs gate still applies off-loopback); **dev(perm)** = device token pinned to its
node, or the local session; **local** = dashboard session cookie on this PC only. Errors are `{"error"}`;
401 = bad/revoked token (after 250 ms), 403 = WhoIs refused / permission denied / not local, 429 = rate limited.

Pairing and devices (dashboard: local):
- `POST /api/pair/code` → `{"code","display":"ABCD-EFGH","uri","qr":"data:image/png;base64,…","expiresAt","host","dns","port"}`
  (replaces any previous code; 503 without Tailscale). `DELETE /api/pair/code` cancels it.
- `GET /api/paired` → `{"devices":[{"id","name","kind","os","nodeId","host","agent","mutual","perms":{perm:decision},
  "pairedAt","lastSeen"?}],"max":32,"perms":[…all perm names in order]}`. Never tokens or hashes.
- `PATCH /api/paired/{id}` `{"name"?, "perms"?: {perm: "allow"|"ask"|"deny"}}` → the device as above. `perms` may
  name one permission (Settings → Permissions); the others keep their values.
- `GET /api/os/perms` → `{"perms":[{"id":"accessibility"|"screen"|"notifications"|"automation"|"bluetooth"|"localnet"|"mic","label","why","granted","unknown"?,"optional"?}]}`:
  this computer's OS privacy permissions (macOS Accessibility, Screen Recording, Notifications, Automation of System
  Events, Bluetooth, Microphone, and from macOS 15 Local Network; Windows microphone access for desktop apps, notifications
  (4.1.7); `[]` elsewhere). Checking never prompts. `unknown`: the OS doesn't let Orbithread read it (macOS Local Network;
  Automation while System Events isn't running); `optional`: only extras need it. First-run setup shows the list on
  its first page.
  `POST /api/os/perms/{id}/open` shows the OS's own prompt for a macOS Notifications, Automation, Bluetooth or
  Microphone permission that was never asked (Automation also while unknown), else opens its System Settings / Settings page
  (404 for an unknown id or elsewhere).
- `DELETE /api/paired/{id}` → `{"ok":true}`; its token stops at once; a phone's report, inbox and caches are dropped.
- `GET /api/pair/agents` → `{"agents":[{"id","name","kind","os","version","host","port","online"}]}` (agents found
  on the tailnet that this PC holds no token for).
- `POST /api/pair/agent` `{"id","code"}` → mutual pairing with that agent (B → `POST A/api/pair` with its token) →
  the new device as above. 401 wrong/expired code, 409 full, 502 unreachable.

Pairing (the other device: open, WhoIs must pass, 5/min per IP, loopback refused):
- `POST /api/pair` `{"code","id","name","kind":"phone|tablet|watch|pc|laptop|server","os","token"?,"port"?}` →
  `{"token","agentId","agentName"}`. `token`/`port` only from PCs (the token this agent then uses towards them).
  Codes are case-insensitive, `-`/spaces ignored, O→0, I/L→1. 401 wrong/expired/used code (5 wrong tries lock the
  source address out of it, 20 in total burn it),
  409 = 1000 devices already (an abuse bound; no person reaches it); re-pairing the same node replaces its old record. `id` is `[A-Za-z0-9_-]{1,64}`
  (not `__proto__`/`constructor`/`prototype`, not this agent's id; 400 otherwise); 409 when a paired device of the
  other kind (phone vs PC) already has it, when its record is pinned to another Tailscale node, or when a known
  agent of the other kind uses it.

Local session: `POST /api/app/session {"launch"}` (open, loopback + same Windows user) → cookie `orbit_session`,
`{"ok","locked","lock"}`. Boot JSON in `index.html`: `{"id","port","version","lock"?,"mustChangePin"?,"onboarded"?}` (`onboarded`: setup was finished on this PC, set with `PUT /api/config {"onboarded":true}`).
`POST /api/app/relock`, `POST /api/app/unlock`, `POST /api/app/hello` accept a locked session.

Permission per route (local session: everything):
- none (any paired device): `GET /api/status`, `GET /api/devices`. Open: `GET /api/ping`, `GET /health`. Over
  Tailscale `GET /api/ping` needs a Host that is an IP address or this PC's MagicDNS name (whole or its first
  label); any other name gets 403 (DNS rebinding).
- `POST /api/action`: power (shutdown…cancel, keep-awake, saver), commands (saved commands, `custom:*`; since
  5.1.1, before that power), media (volume/mute/playback), ring (`ring`, `ring_stop`). `POST /api/devices/{id}/action`: same for this PC, wake (magic packet), ring
  (phones/accessories), relay (forwarded to another agent).
- wake: `POST /api/wol`. scenes: `GET /api/scenes`, `POST /api/scenes/{id}/run` (devices: this agent's own scenes only).
- notify: `GET /api/notifications` and the `notify` event on `GET /api/events` (a phone or tablet gets only the
  items it mirrored itself; PCs and the local session get every phone's). files: `POST /api/files`, `GET /api/files/{id}`. media: `GET /api/audio`.
- telephony (paired PCs only, not phones or watches — 403): `GET|POST /api/sms/{phoneId}`, `GET /api/contacts/{phoneId}`,
  `GET /api/calls`, `POST /api/calls/{phoneId}/{action}`.
- screen_view / screen_control: `POST /api/screen/session`, `GET /api/screen/info|stream`, `POST /api/screen/input`.
  While Settings → Features → Remote control (`modules.remote`) is off, a phone's mouse and keyboard input there
  (and `pipe=1`) answers 403 `{"error":"module off"}`; the stream's control events (`ack`…) still pass.
- `POST /api/msg`: per type — ring/ring_stop → ring; clipboard → clipboard; share file → files, text → clipboard,
  url → notify; sms*/call*/contacts* → telephony; anything else → notify. A PC posting a `from` other than itself
  needs relay. `POST /api/report` and `GET /api/inbox[?wait=s]`: paired phones only, about/for themselves.
- local only: `GET|PUT /api/config` (`trustTags` editable; `key`/`allowLan` gone), `PATCH /api/devices/{id}`,
  `POST /api/devices/manual`, `DELETE /api/devices/manual/{id}`, `PUT /api/scenes`, `GET /api/bluetooth`,
  `DELETE /api/notifications[/{id}]`, `POST /api/notifications/{id}/action` (41), `POST /api/clipboard`, `POST /api/app/open`, `PUT /api/app/lock`,
  `PUT /api/audio/default` (enumerated endpoint ids only), `/api/devices/{id}/screen/*`, all pairing endpoints,
  `GET /api/connections` (transport state, 20), `GET /api/bluetooth/diag` (Bluetooth diagnostics, 20.2), `POST /api/app/window {"mode":"screen"|"normal"}` (viewer enlarges the window / restores it),
  `GET /api/screen/shares` → `{"shares":[{"device","name","control","streaming"}]}` (other devices holding a screen
  session here; dashboard banner) and `DELETE /api/screen/shares` (= the native banner's Stop),
  `POST /api/notifications/seen {"time"}` (10), `POST /api/app/intent` → `{"open":"notifs"|"screen"|"device:<id>"|""}` (what the
  window shows next, read once: the tray's "Notifications", a notification toast click and the Jump List (23) set it
  and show the window; it expires after 1 min; the page reads it when it starts and whenever it gets the focus).
- Removed: `GET /api/pair` (v1 QR with key), `POST /api/app/show`, `POST /api/app/quit` (named pipe
  `\\.\pipe\orbit-<SID>`: one line `show` / `quit` / `task <name>` (23) → `ok`).

## 20. Connections: Tailscale, home network, Bluetooth (v2.2)

A phone reaches a PC over one of three transports. Same HTTP API, same device tokens and permissions on all of them.
PC ↔ PC traffic (registry, relay, screen proxy, Orbithread Notes sync) uses Tailscale, or the home network with both ends
pinned (20.1b, 5.0); never Bluetooth. AI agent machines (`orba_` tokens) stay Tailscale-only.

| Transport | Default | Encryption | Who gets in |
|---|---|---|---|
| Tailscale ("Away from home", optional) | on when installed | WireGuard | token pinned to the WhoIs node (19.3) |
| Home network | on (5.1: `lanAuto`, on networks the user confirmed) | TLS 1.3, server key pinned at pairing | paired token, private source IP, trusted network only |
| Home network, PC ↔ PC (5.0) | with the home network | TLS 1.3, both keys pinned at pairing (client certificate) | PC token + its pinned client certificate, source in a trusted adapter's subnet |
| Bluetooth | on (v2.7; PC: when it has a radio, phone: with the Nearby devices permission) | Bluetooth link encryption (bonded devices only) | paired token over RFCOMM |

Home first (5.1, 20.9): the home network is the default way in and needs no account; Tailscale is "Away from home",
an option for reaching devices that aren't home, the left-behind alerts and agent machines.

### 20.1 Home network (LAN)
- Agent config `"lan": {"enabled": false, "port": 17801, "networks": ["Home-WiFi"], "anyNetwork": false}`.
  `networks` = trusted network names (Windows: Wi-Fi SSID, or the network profile name for Ethernet; macOS / Linux:
  the gateway identity below; at most 16, each at most 96 characters). `"labels": {"<network>": "Home"}` (5.0,
  optional) names entries for the user (at most 40 characters, only for listed networks; dropped with them). The LAN listener
  runs only while `enabled` and (`anyNetwork` or the PC's active network is in `networks`); it is re-checked every
  10 s and closed as soon as the PC joins another network. `anyNetwork` is shown as "Any network (not recommended)".
- Trust is judged **per adapter**: each connected physical Ethernet / Wi-Fi adapter is named on its own — Wi-Fi by
  its SSID, Ethernet by the network profile Windows identified on it (`IP_ADAPTER_ADDRESSES.NetworkGuid` →
  `HKLM\…\NetworkList\Profiles\{guid}\ProfileName`, e.g. "Network 2"; `"Ethernet {<guid>}"` when the profile
  can't be read or is the generic "Unidentified network"; an adapter with no default gateway is never trusted, since
  every gateway-less network shares that generic profile; not yet identified = untrusted). "Unidentified network" is never trusted
  (`PUT /api/config` refuses it in `lan.networks`). A PC on a trusted Wi-Fi and an untrusted cable at once serves on
  the Wi-Fi's address only. `GET /api/connections` reports the preferred adapter's name as `network`, and as
  `label` what the dashboard shows instead of a `"Ethernet {<guid>}"` name: the adapter's own name ("Ethernet 2") or "Ethernet".
- **Several home networks (5.0)**: `GET /api/connections` lists every trusted entry as `lan.networks`:
  `[{"name","label"?,"current"?,"legacy"?}]` (`current`: a connected adapter is on it). Dashboard: Settings →
  Connections → Home networks (label or name, "On it now", rename, remove; "Trust this network" adds the current
  one), and a Home network switch (`enabled`) that is there whether or not Tailscale runs.
- **Setup without Tailscale (5.0)**: `GET /api/setup`'s `lan` row asks "Is “<network>” your home network?" when the PC
  has no Tailscale and its current network isn't trusted; nothing is trusted until the user answers. Its fix
  `lan.trust.<tag>` (tag = 12 hex characters of SHA-256 of the name) trusts that network only while the PC is still
  on it, and turns `enabled` on.
- **macOS / Linux (4.9+)**: there is no network profile, and an interface name (`en0`, `wlan0`) is the same on every
  network the laptop joins. Each adapter's network is named after its **default gateway's MAC address and its
  subnet**: `"<SSID> · gw 3c:84:6a:12:34:56 · 192.168.1.0/24"`, or `"gw 3c:84:6a:12:34:56 · 192.168.1.0/24"` when
  the OS doesn't give the Wi-Fi name (macOS 14.4+ without location access). The SSID is a label only: an entry
  matches an adapter whose name ends with the same `gw <mac> · <subnet>` part (MAC lowercase, subnet masked), so
  the same SSID on another router (a café, an evil twin) is another network. Sources, no extra permission: Linux
  `/proc/net/route` (each interface's default route with a gateway, lowest metric) and the neighbour cache
  `/proc/net/arp` (complete entries only); macOS `netstat -rn -f inet` (scoped default routes included) and
  `arp -an`, cached 15 s. An adapter without a default gateway (Docker / VM bridges, point-to-point VPNs), or whose
  gateway's MAC isn't in the neighbour cache yet, is unnamed: never trusted. Spoofing the home router's MAC and
  subnet elsewhere gets an attacker only the pinned-TLS, token-protected endpoint, as on the home network itself.
- **Migration from interface names (macOS / Linux)**: versions before 4.9 stored the interface name. Such an entry
  (any entry without a `gw …` part) matches no network from 4.9 on, so the listener and discovery stay off until
  the user trusts the network again; it is never replaced silently, since `en0` never named a network.
  `GET /api/connections` lists them in `lan.legacy`; the dashboard's Settings → Connections then asks "Is this your
  home network?" for the current network (or, on no identified network, says to trust the home network again
  from there), and "Trust this network" sends `lan.networks` without the `legacy` entries plus the current name.
  The agent logs the old entries once per start.
- **Unauthenticated ping**: anyone on a trusted home network can reach the port. Over the home network and
  Bluetooth, `GET /api/ping` without a device token answers only `{"app":"orbit","proto":N,"id":"<agentId>"}`
  (the id is in the discovery answer already); the PC's name, kind, OS and version need a valid device token. Over
  Tailscale (WhoIs gate: the owner's own devices and trusted tags only) and on loopback the full answer is
  unchanged. Clients only test `app == "orbit"` there, and missing fields parse as empty.
- Older configs stored `"Ethernet"` for "any wired network". That entry is migrated the first time the LAN check
  runs while the PC is on a wired network with a real profile name: it is replaced by that name (the first wired
  network seen after the upgrade stays trusted, no other one does; a trust added meanwhile is kept). It is never
  migrated onto an `"Ethernet {<guid>}"` name, nor onto a macOS / Linux gateway name; until then it matches nothing
  (unless a profile really is named "Ethernet"). Nobody confirmed that name, so it is also kept in `lan.carried`:
  the network is served as before, but `lan.full` doesn't apply there and `lan.ask` asks about it; "Yes" takes it out
  of `carried`, "Not here" out of `networks` too. `PUT /api/config` never changes `carried` itself.
- Listener: HTTPS on `port` on each private address of the trusted adapters (RFC1918 IPv4, `fc00::/7`; never a
  wildcard, never Tailscale or loopback). TLS 1.3 only; a client certificate is requested, never required (only PCs
  send one, 20.1b; phones don't). Remote address must be private
  (RFC1918, `fc00::/7`, `fe80::/10`) or the connection is closed before the handshake. At most 64 connections at
  once, 6 per source address; a connection that has not carried a valid device token is closed 15 s after it
  opened (whatever it is doing) and as soon as it goes idle for 15 s (paired devices keep the 2 min keep-alive).
  Non-2xx answers on a home network or Bluetooth connection that never authenticated carry `Connection: close`.
- Server key: ECDSA P-256, self-signed, CN `Orbit <agentId>`, 20 years, created when LAN is first enabled; private key
  stored DPAPI-protected next to the config (`tls.key`, `tls.crt`). **Pin** = base64url without padding of
  SHA-256(certificate DER) (43 chars). Clients compare the pin, never the hostname or a CA.
- Requests: `Authorization: Bearer <device token>` exactly as 19.3 minus the WhoIs node check (there is no WhoIs off
  the tailnet). Failure limits per source IP as 19.3. Loopback-only (`local`) routes answer 403. A device paired over
  LAN has an empty `nodeId`; its first authenticated request over Tailscale pins the node (same-owner gate applies).
- Discovery: UDP port = `lan.port`, bound on each trusted adapter's address (Windows delivers an interface's
  broadcasts to a socket bound to its address; macOS / Linux bind the wildcard, and answer only sources inside a
trusted adapter's subnet). Client sends
  `{"orbit":"discover","v":1}` to `255.255.255.255` and its subnet broadcast; an agent with an active LAN listener
  answers a source inside a trusted adapter's subnet with
  `{"orbit":"here","v":1,"id":"<agentId>","port":17801,"pin":"<pin>"}` (unicast, ≤ 1 reply per source per second).
  Clients use answers only for agent ids they are paired with **and** whose pin equals the stored pin.

### 20.1a Everything on the home network (`lan.full`, on by default since 5.2)
- Config `"lan": {…, "full": true}` (PUT `/api/config` replaces `lan` whole). Default **on** since 5.2 and stored either
  way, without a row in the dashboard. Before 5.2 neither the default (off) nor an off was stored, so the two can't be
  told apart: an older config gets the new default, except where the Home network switch is off.
- The home network listener then runs whenever the PC is on a **trusted** network (`networks`), also while it has
  Tailscale (without it, `lanAuto` starts the listener only on PCs without Tailscale). Switching it on counts as the
  user's OK for the firewall prompt, like `enabled`.
- A paired phone authenticated over the home network gets every permission its table has as `ask` as `allow` (no
  consent prompt: clipboard, power, files, screen, commands, mic, listen…). `deny` stays (relay stays denied
  for phones, `run_saved` unless the person allows it). Tailscale and Bluetooth requests keep the table as it is. PC
  tokens follow 20.1b, never `full`. An unpaired device gets 401 before any of this.
- **Only on a network the person confirmed** (`onConfirmedHome`, asked for every request and not taken from the
  listener): the address the connection came in on belongs now to an adapter whose network is in `lan.networks` and
  not in `lan.carried` (20.1), and the phone's address is in that adapter's subnet. So `lan.anyNetwork` lets a phone
  connect on any network but gives it no more than its table there, and a connection left from the network before
  counts for nothing on the next one (the PC's networks are read again at most every 2 s). A network is confirmed only
  in this PC's dashboard: the answer "Yes" (20.9) or `lan.networks` in `PUT /api/config`, both local only.
- `GET /api/connections` adds `lan.full`.
- The phone still needs its own "Home network" switch on (20.4) and the PC's pin, learnt over Tailscale or pairing.

### 20.1b PCs on the home network (5.0)
- **Keys**: each PC uses its home network key (20.1, `tls.key` / `tls.crt`, stored as the server key) both as server
  and, on its own outgoing connections, as client certificate (`ExtKeyUsageClientAuth` on new certificates). A PC
  record holds one `pin` (config `devices[].pin`, 43 characters): it checks that PC's server key when this PC calls
  it, and its client certificate when it calls this PC.
- **Gate**: over the home network, a PC token (`kind` pc) counts only when the connection's client certificate has the
  record's pin **and** the source is inside a trusted adapter's subnet. No pin on the record, no certificate, another
  certificate, a source outside those subnets: 401, like a wrong token. Phone tokens are unchanged (no certificate).
  Over Bluetooth PC tokens stay refused. `orba_` agent tokens never count off Tailscale.
- **Where pins come from**: home network pairing (below, from the TLS connection itself), or a status read from that
  PC over Tailscale (WhoIs node + token), whose `connect.lan.pin` is stored. Never from a discovery answer alone.
- **Finding paired PCs**: every 30 s with the registry, a PC with an active listener broadcasts `{"orbit":"discover"}`
  from each trusted IPv4 adapter (to `255.255.255.255` and the directed broadcast) and keeps answers only for paired
  PC ids whose answer pin equals the stored pin, from a source in that adapter's subnet. Those PCs are listed with
  `via:"lan"`; a reachable home network copy of the same PC wins over its Tailscale copy (5.1, 20.9; before 5.1 Tailscale won). Forgotten 2 min after the last answer.
- **Outgoing**: requests to such a PC go to `https://<ip>:<port>` with TLS 1.3, `VerifyConnection` comparing the
  server certificate with the record's pin (no CA, no host name), this PC's certificate sent when asked. The token is
  written only after the pin matched. At most 2 connections per PC at once (its limit is 6 per address).
- **Pairing without Tailscale**: `POST /api/pair/code` adds `lanCode` when the listener runs: the 8-character code plus
  8 check characters, shown `ABCD-EFGH-JKMN-PQRS`. Check = Crockford base32 of the first 40 bits of
  SHA-256(`"orbit-pc-pair\0" ‖ code ‖ "\0" ‖ pin`). On PC B, `POST /api/pair/agent {"code":"<16 characters>"}` (no
  `id`) broadcasts, keeps only answers whose pin gives the typed check (none: 404; two different PCs: 409), and
  sends `POST /api/pair {code, id, name, kind, token}` over TLS pinned to that pin with its client certificate.
- **A phone by typed code without Tailscale (Android, 5.x)**: the same 16 characters. The phone sends the
  `{"orbit":"discover","v":1}` broadcast on its Wi-Fi (to `255.255.255.255` and the subnet broadcast, port 17801),
  keeps for 1.5 s every well-formed `here` answer from a private address, keeps only the one whose pin gives the typed
  check (none: "No PC with this code on this Wi-Fi"; two different ids: refused), asks the user to confirm, then pairs
  exactly like a QR without `host` (`POST https://<ip>:<port>/api/pair {code, id, name, kind, os}` over TLS 1.3 pinned to
  that pin; no client certificate: a phone token). The 8-character code alone is never sent on the Wi-Fi. No new
  route or field: the PC's dashboard has to show `lanCode` on its Add-a-phone page as well. The iPhone can't (no UDP
  broadcast without Apple's multicast entitlement): it pairs by QR on the Wi-Fi, or by Tailscale address + code.
  PC A accepts a PC pairing over the home network only with a client certificate, B's token and a source in a
  trusted subnet, and stores B's pin from that connection; B stores A's. The code is never sent to an unchecked key.
  Codes keep 19.2's limits (5 wrong tries per address, 20 in total, single use, 5 min).
- **Older versions**: a 4.x PC sends no client certificate: its token is refused over the home network (fails
  closed) and works over Tailscale as before. A 4.x PC never answers a 16-character code.

### 20.9 Home first (5.1)
- **Listener**: `lanOn` = `lan.enabled` or `lan.full` or `lanAuto` (default true), **with or without Tailscale**
  (before 5.1, `lanAuto` ran it only on PCs without Tailscale). It still binds only the adapters whose network is in
  `lan.networks` (or every private adapter with `anyNetwork`), so a network nobody confirmed is never served and
  discovery never answers there. The Home network switch in Settings → Connections writes `lanAuto` and
  `lan.enabled` together (off: both false, and `lan.full` false); `lanAuto: false` from an older dashboard is kept.
  `lan.full` keeps only its second meaning (every "ask" as allow for phones on the home network).
- **"Is this your home network?" once per network**: config `lan.notHome` (list of network names, at most 16, never
  one that is also in `networks`, kept by `PUT /api/config` when a client leaves it out) records "Not here".
  `GET /api/connections` adds `lan.on` (the switch), `lan.ask` (true while the preferred adapter's named network
  is neither confirmed nor answered, the switch is on, not "Unidentified network", not `anyNetwork`), `lan.askTag`
  (12 hex characters, the answer's id) and `lan.wired` (a cable: "this network"). Answers are the setup fixes
  `POST /api/setup/fix/lan.trust.<tag>` (adds it to `networks`, removes it from `notHome`, sets `enabled` and
  `allowed`: the click is the consent for the firewall prompt) and `POST /api/setup/fix/lan.nothome.<tag>` (adds
  it to `notHome`; serves nothing; a `carried` entry leaves `networks`). Both answer only for the network the PC is on now; local session only.
- **Away from home**: one rule, `hasTailscale` (this PC has a Tailscale address: the listener's, else the adapter's).
  `GET /api/connections`' `tailscale.active` and `GET /api/setup`'s `away` are that rule (`tailscale.ip` only while
  it holds). Without it the dashboard shows, once each and in place: a phone that isn't reachable as "Not at home"
  with its actions off ("Works at home. Add Tailscale to reach it from anywhere"); "Tell me when a device leaves
  home" and the "I leave home" smart trigger as "Needs Tailscale" (the person's choice is kept and comes back with
  Tailscale); agent machines (46) as "Needs Tailscale" (`POST /api/agents/remote/code` answers 503 with that
  sentence).
- **Pairing**: unchanged on the wire. `POST /api/pair/code` answers whenever the home network listener runs or a
  Tailscale address is readable; the QR then carries `host=` (empty without Tailscale) plus `lan`, `lport`, `pin`,
  and the answer carries `lanCode` (20.1b). The dashboard shows `lanCode` under the QR, grouped in fours, as the code
  to type on an Android phone or another PC at home (the phone finds the PC by the `discover` broadcast to UDP 17801,
  keeps only answers whose pin gives the typed check, and posts the first 8 characters over TLS pinned to that pin,
  exactly as 20.1b; the iPhone pairs by QR only). With neither way in it answers 503 "Connect this PC to your home
  Wi-Fi first, …".
- No message, field or route another device reads changed shape: `proto` stays 1. New fields are optional.

### 20.2 Bluetooth (RFCOMM)
- Agent config `"bluetooth": {"enabled": true, "userSet": false}`. **On by default since v2.7.** Configs of older
  versions are migrated once at load: no `"bluetooth"` key, or one without `"userSet"` (versions 2.2–2.6 always
  wrote `{"enabled": false}` as their default, so that false can't be told from "never touched") → enabled, and the
  file is rewritten with `"userSet"`, so the migration never runs again. When it actually flipped an explicit
  `"enabled": false` to on it also stores `"notice": true`: the dashboard then shows a one-time pinned notice
  "Bluetooth connection is now on — phones can reach this PC over Bluetooth when Tailscale is off. Turn off in
  Settings → Connections." with Turn off / OK. `PUT /api/config {"bluetooth":{"enabled":b}}` (that notice, or
  dashboard Settings → Connections) stores the choice with `"userSet": true` and clears `notice`; a config that has
  `"userSet"` (either value) keeps its `enabled` as is.
- While on, the agent registers an RFCOMM service with UUID
  `4f726269-742d-4254-2d48-545450763031` ("Orbit-BT-HTTPv01") that requires an authenticated, encrypted link: only
  devices bonded with this PC in Windows Bluetooth settings can open it (the phone used for calls already is).
- Radio: every check (≤ 10 s, with the LAN check) reads the radio — present, switched on (Windows.Devices.Radios
  `Radio.GetRadiosAsync`, kind Bluetooth, state On) and its address (`BluetoothFindFirstRadio` /
  `BluetoothGetRadioInfo`). WinRT lists a switched-off radio too, so off is "radio_off", not "no_radio". When the
  WinRT query fails (it can time out), the previous answer is kept (no teardown of live links, no "no_radio" for a
  switched-off radio); before any answer a found radio counts as on, and none found is "error" (retried). No adapter
  → not listening ("no_radio"); radio switched off → the listener is closed ("radio_off", last known address kept) and opened again
  on the first check after the radio is back on; a changed radio address (another adapter) restarts the listener.
  Each state change is logged once: `bluetooth: serving RFCOMM (addr AA:BB:…)`, `bluetooth: not serving RFCOMM:
  <reason>`, `bluetooth: can't serve RFCOMM: <error> (retrying every 10s)`, `bluetooth: off (…)`, plus
  `bluetooth: link from <addr> opened / closed`.
- The agent remembers the Bluetooth address an authenticated RFCOMM request of a paired phone came from (config
  `devices[].btAddr`; the link is bonded and encrypted, so it is the phone's own address), so it knows which bonded
  Bluetooth device is that phone. Never learnt from unauthenticated requests or other transports.
- `GET /api/bluetooth/diag` (local only): `{enabled, radio:{present,on,addr,error}, state, listening, addr, error,
  links:{"<addr>":n}, bonded:[{name,addr,connected,orbit}], phones:[{name,btName,btAddr,lastBt}],
  recent:["<time> bluetooth: …"], text}` — `text` is the same as plain text for the
  dashboard's "Copy diagnostics"; it never contains tokens, keys, numbers or contacts. `bonded` = phones (major
  device class "phone") bonded with this PC in Windows; `recent` = the last 60 `bluetooth:` / `call:` / `audio:` log
  lines.
- Each RFCOMM connection carries plain HTTP/1.1 (keep-alive allowed), same API and tokens; token auth as 20.1 (no
  WhoIs). Failure limits per Bluetooth address. Loopback-only routes answer 403. At most 8 connections at once, 4
  per Bluetooth address; each request has 60 s to arrive and 90 s for its answer (file transfers,
  screen streams, the mic and long polls lift these like on the other listeners); idle links close after 2 min.
  Like the home network (20.1), a link that has not carried a valid device token is closed 15 s after it opened and
  after 15 s idle, and at most 3 such links are open at once (more are closed at once), so bonded but unpaired
  devices can't fill the 8 slots. `GET /api/ping` with `Authorization: Bearer <device token>` authenticates the link
  (a wrong token → 401); without a token it is answered but the link stays unauthenticated (older phones' warm
  links are then reopened as needed).
  When the HTTP side closes a connection, the RFCOMM socket is shut down at once (even if the peer stopped reading).
  On quit, home network and Bluetooth requests in flight are waited for like on the main listener (bounded).
- When the RFCOMM listener fails (any accept error ends it on Windows) the agent forgets it and listens again on
  its next check (≤ 10 s); until then `connect.bt` says `"state": "error"` and `/api/connections` shows the error.
- **Mac (5.0, not yet tried on a real Mac)**: the same service UUID, name, limits and handshake, through
  IOBluetooth on the main thread (so the app's event loop must run; `--headless` answers "error"): an SDP record
  (`IOBluetoothSDPServiceRecord publishedServiceRecordWithDictionary:`, RFCOMM on the channel macOS assigns) and
  `registerForChannelOpenNotifications…` on it; a channel whose device `isPaired` is false is closed at once
  (`bluetooth: refused a link from an unpaired device …`). The radio is `IOBluetoothHostController
  defaultController` (`powerState`, `addressAsString`); off → "radio_off" with "System Settings → Bluetooth".
  macOS asks for Bluetooth the first time. Each channel is bridged to a pipe (writes of at most the channel's MTU),
  so the HTTP side is the same code as Windows'.
- **Linux (5.1)**: the same service UUID, name, limits and handshake through BlueZ: Orbithread exports an
  `org.bluez.Profile1` object on a system bus connection of its own and registers it with
  `ProfileManager1.RegisterProfile` (role server, RFCOMM channel 23, `RequireAuthentication` true,
  `RequireAuthorization` false; BlueZ publishes the SDP record). Each link arrives as `NewConnection` with the RFCOMM
  socket, used directly as the connection; a device whose `Device1.Paired` is false is refused at once
  (`bluetooth: refused a link from an unpaired device …`). The radio is the first `Adapter1` (`Powered`, `Address`);
  closing the listener (or Orbithread exiting) unregisters the profile.
- Phone side: only the bonded device at the agent's stored Bluetooth address (from the pairing QR's `bt`, or
  `connect.bt.addr` of a status answered over Tailscale or the pinned home-network channel) is ever sent a token;
  there is no search among bonded computers (an unauthenticated `/api/ping` id proves nothing). The app's loopback
  HTTP↔RFCOMM proxy bridges a local connection only when its first request carries the proxy's random 256-bit secret
  in `X-Orbit-Proxy` (removed before forwarding; later requests on the same kept-alive connection still carry it and
  agents ignore it), so other apps on the phone can't use the link. Once a proxy is closed (idle, failed warm-up,
  Bluetooth off) clients holding it send nothing more to its freed loopback port; long-lived users (the screen
  viewer) pick a transport again after a network error.
- A PC paired before its Bluetooth address was stored is not reachable over Bluetooth until the address is learnt:
  with Bluetooth the only fallback switched on, the phone's error says to re-scan the pairing code or connect once
  over Tailscale / the home network. Since v2.7 every status over Tailscale / the pinned home network carries the
  address (on by default), so existing pairings learn it on their next sync.
- Windows shows the phone as "Connected" only while a Bluetooth link (RFCOMM) is open.
- Throughput is ~100–200 kB/s: fine for calls, SMS, notifications, clipboard, power, media; clients default the screen
  viewer to Touchpad (video off) over Bluetooth and warn before sending files > 5 MB.

### 20.3 What clients learn
- `GET /api/status` (any paired device, any transport) adds
  `"connect": {"lan": {"on": true, "port": 17801, "ips": ["192.168.1.20"], "pin": "<pin>"},
  "bt": {"on": true, "addr": "AA:BB:CC:DD:EE:FF", "state": "on"}}` — `lan` omitted while it is off. `bt` (v2.7) is
  sent whenever the PC has a radio or Orbithread's Bluetooth is on: `on` true only while the RFCOMM listener runs;
  otherwise `state` says why — `"off"` (Orbithread's switch; no `addr`), `"radio_off"` (the PC's radio is switched off;
  last known `addr`), `"no_radio"`, `"error"` (listener failed, or the radio couldn't be read yet; retried every
  10 s). Omitted with no radio and the
  switch off. Older agents omit `bt` whenever it is off and send no `state`.
- `GET /api/devices` rows of phones carry `"via": "lan" | "bt"` when their last report came over the home network or
  Bluetooth (the agent sets it from the connection, never from the report body); omitted = Tailscale. Dashboards show
  it on the network line ("Cellular · via Bluetooth").
  Clients store `ips`, `port`, `pin`, `addr` per agent, only from a status that came over Tailscale (bound to the
  VPN network, 19.3) or the pinned home-network channel — never over Bluetooth. A changed pin is accepted only over
  Tailscale or from a QR.
- Pairing QR v3: `orbit://pair?v=3&id=…&name=…&host=<tailscale IPv4 or empty>&port=17800&code=…`
  `[&lan=<ip>[,<ip>]&lport=17801&pin=<pin>][&bt=<AA:BB:CC:DD:EE:FF>]` — `bt` whenever the PC has a radio and Orbithread's
  Bluetooth is on (also while the radio is switched off: its last known address). With `host` empty the phone pairs over LAN
  (`POST https://<lan>:<lport>/api/pair`, pin checked) — `POST /api/pair/code` no longer needs Tailscale when LAN is on.
  v2 readers ignore unknown parameters.

### 20.4 Client order (phone)
- **Home first (5.x, HOMEFIRST; Android `Steps.order`, iPhone `Lan.order`)**: at home the home network is tried
  first, then Tailscale, then Bluetooth; away, Tailscale first as below. Android counts as "at home" for a PC when it
  is on Wi-Fi / Ethernet and that network is one of its home Wi-Fi networks (the list learnt when a PC answers over
  the home network, or added by the user) or holds one of the PC's stored addresses (same subnet). In the second case
  only (not a known home Wi-Fi) the home step is one 1.5 s try of the first stored address, without UDP
  rediscovery, so a café on the same address range costs no more than before. The iPhone has a home client only on a
  subnet holding the PC's address; while Tailscale could answer too and the home network hasn't answered in the last
  minute it asks both at once (report + devices, both harmless twice) and the first answer wins. What answered is
  remembered for 60 s and goes first (dropped on any network change), so nothing waits for a timeout twice.
  Without Tailscale on the phone and not at home, a PC that answered on no transport is shown as **Not at home**
  ("Works at home. Add Tailscale to reach it from anywhere"), not offline; "Tailscale is off on this phone" is never
  shown as a PC's state.
- **Defaults (5.x)**: the phones' "Home network" switch is on by default, also for updates that never touched it
  (Android: `lan_enabled` absent = on; iPhone: `lanEnabled` absent = on); an explicit Off is kept.
- Before 5.x, per agent: Tailscale (tailnet address, request bound to the phone's Tailscale VPN network, 19.3) → home network (if the phone's "Home network" switch is on and
  the agent's LAN info is known; rediscover by UDP when the stored IP fails) → Bluetooth (if the phone's "Bluetooth"
  switch is on and the PC's Bluetooth address is known and bonded, 20.2). The working transport is remembered for 60 s; connect timeouts 1.5 s per step
  that has another step behind it. The Tailscale step gets the request's full timeout when no later step can answer
  right now (home network set up but the phone is not on Wi-Fi/Ethernet, Bluetooth off or not set up): on mobile data
  a tunnel that just woke up often needs longer than 1.5 s. When every step failed and Tailscale was cut short at
  1.5 s (timed out, not refused), it is tried once more with the full timeout, at most once per 60 s per PC (a PC that
  is off doesn't slow every refresh). The failure shown is Tailscale's when it was tried and is on ("No answer over
  Tailscale"), not the last fallback's. A manual refresh (Retry on Home) forgets the remembered transports and these
  limits, waits for a background refresh already running, and runs a new one.
  A remembered Bluetooth transport is not renewed by its own requests (Tailscale is retried after 60 s), and any
  network change (Tailscale VPN network or Wi-Fi gained / lost, ConnectivityManager callbacks incl. VPNs) drops
  the remembered transports at once and re-checks within ~1 s.
- Stored per agent (`PeerLinks`): `btAddr`, `btOff` (the PC said its listener isn't running) and `btState` (its
  `state`). `bt.on` → the address replaces the stored one (the PC's radio address can change); `bt` off → the
  stored address is kept (a valid `addr` given replaces it) and the state remembered; `bt` omitted → off, address
  kept. A status over Bluetooth never changes them. While `btOff`, the phone still tries RFCOMM to a known, bonded
  address, at most once per 60 s per PC (its radio may be back).
- Phone default (v2.7): the Bluetooth switch is on for new installs and for upgrades that never touched it — but
  only once `BLUETOOTH_CONNECT` ("Nearby devices", Android 12+) is granted; otherwise Home shows a one-time,
  dismissible card "Connect over Bluetooth when Tailscale is off" whose Turn on asks for the permission (dismissed
  = off). An explicit choice is kept.
- **Warm link**: inside the foreground service the phone keeps one RFCOMM connection open to a PC (at most the 2
  most recently used PCs, never phones) while the Bluetooth switch is on, the permission granted, the phone's
  adapter on, the PC's address known and bonded, and requests to the PC actually failed over Tailscale and the home
  network (all of those steps unreachable on the last try, none answered since; or the PC has neither) — a PC not
  tried yet (service start) gets no link;
  keep-alive `GET /api/ping` with the device token (authenticates the link, see above) every 75 s (under the PC's 2 min idle close; longer back-off after failures, up to
  5 min). The keep-alive never sets the remembered transport (requests still try Tailscale / home network first).
  It is torn down as soon as Tailscale / the home network works again or the switch / Bluetooth goes off.
  App requests reuse that link (at most 4 RFCOMM connections per PC, the agent's per-device cap).
- Per-PC state in Settings → Connections (pure `BtStatus.classify`): "Ready (bonded, AA:BB:…)" (+ "In use"),
  "Not bonded — pair this phone with <PC> in Bluetooth settings" (button: Android Bluetooth settings), "Waiting for
  <PC> to share its Bluetooth address — open Orbithread on the PC once while on Tailscale", "Bluetooth is off on <PC>",
  "<PC> has no Bluetooth", and the phone-side states (switch off, permission missing, phone Bluetooth off).
- Phone settings "Connections" (5.x): **Home network** (switch, its state per PC), **Home Wi-Fi** (which networks
  are home; forget one), **Away from home** ("Off · Add Tailscale to use Orbithread anywhere" with Get / Open, a short how
  when tapped; or "On · through Tailscale"), then the warning text below. Before 5.x: Tailscale (status line,
  "Recommended"), Home network switch, Bluetooth switch, each with the warning text below; the device card shows the transport in use ("Wi-Fi · Home network", "Bluetooth").
  "Tailscale on" = the Tailscale VPN network (19.3) is up, also on an IPv6-only tailnet (no IPv4 shown then).
- Warning text (phones, 5.x): Android *"Encrypted and paired-only: Orbithread answers only your paired devices, with a key
  checked on both ends, and only on networks you called home. Never forward its port on your router."*; iPhone
  *"Encrypted and paired-only: Orbithread sends nothing until the PC proves the key it showed at pairing. Never forward its
  port on your router."* (Before 5.x both sides said *"…Turn this on only on networks you trust, never forward the
  port on your router, and prefer Tailscale whenever you can."*) Bluetooth: *"Works when the PC is in Bluetooth range, even with no internet. Slow — screen sharing is limited
  to Touchpad mode."*
- **iPhone (5.0)**: Tailscale → home network only (no Bluetooth: iOS apps can't open RFCOMM to a PC; 5.x: home
  first / both at once, above). The "Home network" switch (Settings, on by default from 5.x) gates the home network
  step. Every request — JSON, files (`raw`), the screen stream and the microphone upload — passes the same route check
  (`AgentClient.checkRoute`): a home client needs its pinned key and never Tailscale, a Tailscale client needs
  Tailscale up; the stream reader and the microphone upload check the pinned key in their own TLS sessions
  (`PinCheck.answer`, TLS 1.3). A refresh stops only when the switch is off and Tailscale is down; pairing from a QR without `host` turns it
  on. The iPhone stores `ips`, `port` and `pin` per PC from the QR and from `GET /api/status` (`connect.lan`; a new
  pin only over Tailscale, read at most every 2 min), and tries an address only while one of its own Wi-Fi / Ethernet
  (`en…`) IPv4 networks contains it. Requests are HTTPS with TLS 1.3, the leaf certificate's SHA-256 compared with
  the pin before anything is written (no CA, no host name); a client certificate is never sent. A PC that answered
  there is asked there first for 60 s. Two differences from Android, both because of iOS: no UDP discovery
  (broadcasts need Apple's multicast entitlement, so a PC whose address changed is found again over Tailscale or by
  scanning its code), and no trusted-network list (the Wi-Fi name needs location access plus an entitlement and
  proves nothing; the pinned key is the trust). The first connection triggers iOS's Local Network prompt.

### 20.5 Screen stream: changed tiles (v2.2)
- `GET /api/screen/stream?…&fmt=tiles` → `200`, `Content-Type: application/x-orbit-tiles`. Without `fmt` the
  MJPEG stream of section 15 is unchanged.
- Body = frames, all integers big-endian:
  `"OT"` · u8 version (1) · u8 flags (bit0 = full frame) · u16 width · u16 height (stream size) · u16 tileCount ·
  u32 captureMs (agent clock, ms, wraps) · then per tile u16 x · u16 y · u16 w · u16 h · u32 len · `len` bytes JPEG.
- The agent compares each 64 × 64 block with the previous frame, merges dirty blocks per block row into runs and
  sends only those; > 55 % dirty → one full frame. First frame and every frame after a resize is full. An empty frame
  (0 tiles) every 2 s keeps the stream alive. After 3 s without change the agent captures at 3 fps until something
  changes or input arrives (then full rate again) — idle screens cost almost nothing.
- `cursor=0` (v3.4, tiles and MJPEG) leaves the pointer out of the picture (a controlling viewer shows its own);
  default `1`.

### 20.6 Video stream, one window, input pipe (v3.4)
PC-to-PC control at up to 60 fps: H.264 from the GPU's encoder, one app window instead of the whole screen, and input
that never waits for a round trip. Windows and macOS agents (macOS: ScreenCaptureKit and VideoToolbox, the same
records). The phone apps use the stream too when the PC lists it, else 20.5
or MJPEG (15).

**Capabilities.** `GET /api/screen/info` adds `"video":["h264"]` (stream formats besides tiles; absent = none),
`"windows":true` (one window can be shared) and `"pipe":true` (input pipe below). A viewer uses each only when listed.

**Windows.** `GET /api/screen/windows?session=…` (any open session of the caller, view or control) →
`{"windows":[{"id":"1a2b3c","title":"orbit — T3 Code","app":"T3 Code","icon":"data:image/png;base64,…"|"",
"w":1600,"h":1000,"min":false}]}` — the windows Alt+Tab shows (visible, not cloaked, not tool windows, not
Orbithread's own), front to back, ≤ 64 (macOS: the apps' normal windows on screen; minimised ones and other Spaces' aren't
listed). `id` = HWND in hex (macOS: the CGWindowID); `w`/`h` = visible frame in physical pixels; `app` = the
exe's product name, else its file name; `icon` = 32 × 32 PNG.

**Stream.** `GET /api/screen/stream?session=…&fmt=h264` with optional
`fps` (5–60, default 60) · `kbps` (300–50000, default 8000) · `auto` (`1` default: adapt the bitrate; `0` fixed) ·
`scale` (0.25–1, default 1) · `monitor` (else the session's) · `window=<id>` (share that window) · `area=work` (the
monitor without its taskbar) · `fitw`/`fith` (window only: resize the window's frame to that many physical pixels,
clamped to its monitor's work area; it is put back when the session ends or its stream shows something else).
`409 {"error"}` when no H.264 encoder works on that PC (the viewer falls back to 20.5); `404` for an unknown or closed
window. → `200`, `Content-Type: application/x-orbit-video`, body = records, integers big-endian:
`"OV"` · u8 type · u8 flags · u32 length · `length` bytes payload. A stream that can't start (404, 409) leaves the session open for another try.
A second stream on a session is refused (409) unless it asks `takeover=1` (4.1.7, any format): the running stream
then ends without ending the session and this one replaces it. `POST /api/screen/release?session=…` (screen_view;
proxied as `POST /api/devices/{id}/screen/release`) → `{"ok":true}` once the session's stream ended, the session kept
(60 s idle expiry): the viewer moving to another window (a pop-out) lets go of its stream and the new window streams
on the same session, so the other PC doesn't ask its user again. An older agent answers 404 (proxy: 501): the new
window asks for a session of its own.
- type 1 **config** (JSON), always first and again whenever the picture changes size or target, each followed by a
  key frame: `{"codec":"avc1.640028","w":1920,"h":1080,"fps":60,"kbps":8000,"encoder":"NVIDIA H.264 Encoder MFT",
  "hw":true,"target":{"monitor":0,"window":"1a2b3c"|"","title":"…","area":"full"|"work"},"color":"bt709"}`
  (`w`/`h` even; `codec` from the SPS, for WebCodecs; colour BT.709 limited range).
- type 2 **frame**: flags bit0 = key frame · payload = u32 captureMs (agent clock, wraps) · one H.264 access unit,
  Annex B, SPS + PPS in front of every key frame. Only changed screens are encoded (nothing is sent while the
  picture stands still, except up to 3 refinement frames 100 ms apart after a change, which sharpen text).
- type 3 **cursor** (JSON), on change, at most once per frame: `{"x":0.41,"y":0.2,"on":true,"shape":"text"}` —
  x/y = 0..1 of the picture, `on:false` = hidden or outside it; `shape` = a CSS cursor keyword (`default`,
  `text`, `pointer`, `wait`, `progress`, `crosshair`, `move`, `not-allowed`, `help`, `ns-resize`, `ew-resize`,
  `nwse-resize`, `nesw-resize`), or `"image"` with `"png":"data:image/png;base64,…","hx":4,"hy":4` for an app's own
  colour pointer (sent once per shape). The picture never contains the pointer: the viewer draws it.
- type 4 **info** (JSON), every second: `{"fps":58,"changes":70,"kbps":7400,"target":8000,"lat":38}` (`kbps` sent, `changes` = desktop updates seen per second, `target` = the
  encoder's bitrate now, `lat` = ms from capture to the viewer's ack of the latest acked frame); `{"title":"…"}` when
  the shared window's title changes; `{"closed":true}` when the shared window closed (the stream goes on with its
  monitor: a config follows). `"blocked":true` in the per-second info (4.1.7) while input was refused in the last 3 s
  (Windows: locked, or an admin window in front of a non-admin Orbithread): the viewer tells the user why clicks do nothing.
  `"held":true` (5.0.0) while input was refused in the last 3 s because a program holds the pointer (Windows: a
  full-screen game whose anti-cheat drops injected input, though `SendInput` succeeds; see 48.4, "Held pointer"): the
  viewer says "A game or another program on <PC> is holding the pointer, so Orbithread can't control it. Close it there to
  go on." at most every 20 s. Older viewers ignore it.
  `{"locked":true}` (4.1.7) while the stream waits for the desktop (the PC is locked, or a UAC prompt / secure desktop
  is up; also a stream started then): once when the wait starts, then about every 2 s with the keep-alives. The viewer
  shows "<name> is locked or showing an admin prompt · waiting for it" until the next config or frame.
- type 0 keep-alive, empty, every 2 s without frames.

**Rate control.** Frames are never queued: the viewer acks each frame as it arrives, and the agent captures a new
frame only while what is out (sent, not acked) stays under one round trip plus 60 ms of what the path delivers
(bytes; ≥ 24 KB) and the oldest frame out is younger than max(120 ms, 2 × round trip + 50 ms) — otherwise the frame is
skipped, so the delay stays even and the frame rate gives instead. The round trip is the lowest of the last 5–10 s,
measured on frames with little ahead of them; every 10 s (and once early) the path is let run empty for one round
trip to re-measure it. With `auto` the bitrate starts at min(`kbps`, 3000) — a relayed tailnet path (DERP) carries a
few Mbit/s — drops to 85 % of what the path delivered (≥ 25 % down, at most every 500 ms) when a frame overstays,
and rises 20 % after 1.5 s without (no further than what the path delivered while it was full; ≤ `kbps` × 1.5).
A viewer that never acks within 3 s (an older one) isn't waited for; one that acked once always is. Hardware encoders
run CBR with a two-frame rate buffer, so a scroll or a key frame can't burst far beyond the bitrate.

**Input pipe.** `POST /api/screen/input?session=…&pipe=1`, `Content-Type: application/x-ndjson`, body = one
`{"events":[…]}` per line, streamed. The agent answers `200 {"ok":true}` at once (full duplex), applies each line as
it arrives and stops at EOF, a bad line or the session's end. View-only sessions may open it for the non-input
events. New events (pipe and plain `/screen/input`):
- `{"t":"ack","ms":captureMs}` — the viewer received that frame (rate control, `lat`); sent on arrival, before decoding.
- `{"t":"idr"}` — send a key frame (the viewer's decoder lost track).
- `{"t":"rate","fps":60,"kbps":8000,"auto":true,"scale":1}` — change quality without reconnecting.
- `{"t":"target","monitor":1,"window":"1a2b3c"|"","area":"full"|"work"}` — switch what is shared without
  reconnecting (a new config + key frame follows; input coordinates follow the target).
- `{"t":"fit","w":1600,"h":1000}` — resize the shared window (as `fitw`/`fith`).
- `{"t":"vk","vk":65,"sc":30,"ext":false,"up":false}` — a raw key by Windows virtual-key and scan code
  (control only; keyboard capture). Keys still down when the session ends are released.
- With a window shared, `move` x/y are 0..1 of the window, and the first input after another window took the front
  brings it back to the front (restored if minimised).
- Dashboard proxy: `POST /api/devices/{id}/screen/input?session=…` answers at once and forwards into one pipe per
  session (opened on first use; plain POSTs to an agent without `pipe`); a broken pipe makes the next POST fail with
  502. `GET /api/devices/{id}/screen/windows` is proxied like `info`.

**A note as a PDF (local dashboard, Windows; docs/NOTES.md 3).** `POST /api/app/pdf {"title"}` →
`{"ok":true,"native":true,"name"}`: the Orbithread window saves its page as it prints (the dashboard's print stylesheet
shows only the note; WebView2 `PrintToPdf`, A4, no print window) to the user's Downloads folder as `<title>.pdf`
(`<title> (2).pdf` when taken); `name` is the file's name. `native:false` (no Orbithread window here, other OSes): the
page prints itself (`window.print()`). `{"show":true}` → shows the last saved PDF in its folder (404 when there is
none). The body takes no path or folder (400): Orbithread chooses where the file goes; the title becomes a file name only.
500 `{"error":"Couldn’t save the PDF: …"}` leaves no file behind.

**Viewer window (local dashboard, Windows).** `POST /api/app/window {"mode":"normal"|"screen"|"full"|"app",
"title"?,"w"?,"h"?}` → `{"ok":true,"native":bool}`: `full` = borderless over the whole monitor (taskbar hidden),
`app` = a normal window titled `title` whose page area is `w`×`h` CSS px (clamped to the work area), for one shared
window. `native:false` (other OSes) = the page uses the DOM Fullscreen API itself.
`POST /api/app/popout {"kind":"screen"|"mirror","device","session"?}` → `{"ok":true,"native":bool}` (4.1.7): the viewer
in a WebView2 window of its own ("Back to Orbithread", Ctrl+Alt+O), opened at a fresh launch URL
`/#launch=…&pop=<kind>&dev=<id>[&ses=<session>]`. The token opens an unlocked session (the caller's is; the windows
share the cookie jar). `session` = the screen session the Orbithread window released: the pop-out streams on it with
`takeover=1`. `{"close":true}` closes it, `{"show":"orbit"}` brings the Orbithread window up. `native:false` (no WebView2,
other OSes): no pop-out; on a Mac "Back to Orbithread" closes the viewer.
Phone app windows (5.0.0): `POST /api/app/popout {"kind":"app","device","pkg","title"?,"w"?,"h"?,"icon"?}` →
`{"ok":true,"native":bool,"win":"<wid>"}` opens a phone app (24) in a native window of its own — any number next to
the single pop-out, at most 8 (409 `{"error":"close a phone app window first"}` past that) — at a fresh launch URL
`/#launch=…&pop=app&dev=<id>&pkg=<pkg>&win=<wid>` (unlocked exactly when the caller is, as above). `pkg` is an
application id, `title` (≤ 256 bytes) the window's title and taskbar name, `w`×`h` (1–16384 each, default 412×915)
its page area in CSS px, made smaller (same proportions) to fit the work area of the monitor the Orbithread window is on;
`icon` the app's PNG in base64 (≤ 60 000 characters: the request is at most 64 KB) for its title bar and taskbar
button (Windows; a Mac window shows Orbithread's). The same `device`+`pkg` again brings that window to the front (restored if minimised) and answers its `win`.
Its size and place are remembered per phone and app (Windows: `app-windows.json` in Orbithread's data folder, keyed by a
hash; Mac: the window's autosave name) and used the next time it opens, unless that place is off every screen.
`native:false` (no WebView2, Linux): no window; `win` is still made and the page shows the app in the Orbithread window.
Then, with `"win":"<wid>"` (`[A-Za-z0-9_-]{4,32}`) and any of: `"aspect":[w,h],"padW"?,"padH"?` — keep
`(clientW − padW) : (clientH − padH) = w : h` (pads in CSS px: the page's toolbar) while an edge or corner is dragged
(a side edge sets the width, the top or bottom the height, a corner whichever grew more; at least 240×320), and
resize now to that shape keeping the height where it can; `"aspect":null` unlocks; `"size":[w,h]` sets the page area
(CSS px, kept on the monitor); `"title"`; `"top":bool` (keep on top, as below); `"close":true`. → `{"ok":true,
"native":true}`; 404 for a window that isn't open; `{"ok":true,"native":false}` where there are none. Maximised or
snapped, the system sets the size and the page letterboxes; restored, the shape holds again. Moved to a monitor with
another scale, the page keeps about its CSS size, and its shape. Closing the window ends its page (and so its stream, 24).
`POST /api/app/ontop {"on":bool,"pop"?:bool}` → `{"ok":true,"native":bool}` (5.0.0): keep on top. The Orbithread window
(`pop`: the pop-out window) stays above other windows without being activated (Windows: `HWND_TOPMOST`, kept when
Orbithread raises the window; Mac: the floating window level), or is a normal window again. Full-screen games, the secure
desktop and Mac apps in full screen may still cover it. `native:false` = no such window, or a browser window (Linux):
the page shows no button. The phone's screen (24) shows the button; the choice is remembered on this PC per kind of
screen (`orbit.onTop` in local storage), applied when the viewer opens, and the Orbithread window goes back to normal when
it closes.
`POST /api/app/keys {"grab":true,"keys":"all"|"win","device":"<id>","session":"…"}` / `{"grab":false}`: while
grabbed and the Orbithread window is in front, keys are sent to that session as `vk` events instead of acting here (a
low-level keyboard hook, installed only then). `all` (default): every key (Win, Alt+Tab, Ctrl+Esc, Alt+F4 … — not
Ctrl+Alt+Del); Ctrl+Alt plus one of `enter home end slash` / a letter / a digit stays here and reaches the page as
`window.orbitScreenKey("<key>")`. `win`: only the Windows keys and whatever is pressed while one is held (Win+E,
Win+D …); every other key reaches the page as usual. Viewer setting per mode (full screen: all keys by default; one
app window: off by default): Keys stay here / Windows key / All keys, Ctrl+Alt+K cycles.
Leaving the window releases every key it sent down.

### 20.7 Copy and paste files between the PCs during a screen session (v4.1.4)

Text already travels with the `paste` input event. Files, folders and images move like this (control sessions only;
a password manager's private clip is never read; Windows only for now — a Mac answers 501 and Ctrl+V falls back):

- Shared PC (`/api/screen/clip…`, the session's device, `screen_control`):
  - `GET /api/screen/clip?session=` → `{seq, kind: files|image|text|own|none, files:[{rel,size}], total, text}`.
    Folders are expanded (symlinks left out, ≤ 5000 files). `own` = what Orbithread itself put there.
  - `GET /api/screen/clip/file?session=&seq=&i=` / `GET /api/screen/clip/image?session=&seq=` — the listed content.
  - `POST /api/screen/clip/file?session=&batch=&rel=` (≤ 512 MB) into `%TEMP%\Orbit-clip\<batch>\…`
    (names cleaned, Mark of the Web, folders older than 24 h pruned), then `POST /api/screen/clip/put?session=`
    `{"batch","roots","paste"}` puts the top-level items on the clipboard as an Explorer copy (CF_HDROP) and,
    unless `paste:false`, presses Ctrl+V. `POST /api/screen/clip/image?session=[&paste=0]` does the same for a PNG.
- Viewing PC (local): `POST /api/devices/{id}/screen/clip/push?session=[&paste=0][&auto=1]` and
  `…/clip/pull?session=[&auto=1][&mark=1]` → `{kind: files|image|text|none|own|same|big, n, names, total}`.
  `auto=1` moves at most 256 MB, else 2 GB. Pulled files land in the same staging folder and on this clipboard.
- The viewer pushes (stage only) when the session starts and whenever the viewer window gets focus, pastes on
  Ctrl+V / ⌘V (push + Ctrl+V there), pulls after Ctrl+C / Ctrl+X in the viewer and whenever the viewer loses focus.
  `mark=1` at session start records what the shared PC already had, so older clips aren't brought over.

## 21. Updates over your own devices (v2.4)

Removed in 4.7: Orbithread doesn't update itself. Each device installs new versions by hand from the release page, the
Microsoft Store or Google Play. Agents no longer serve or fetch `/api/update`, and 4.7 deletes the old update store
(`%LOCALAPPDATA%\Orbit\updates`) on start.

## 22. Now playing, media controls, audio output (v2.5)

### 22.1 Model
```jsonc
// Media — what a device is playing (omitted when nothing has a media session)
{ "app": "Spotify",            // source app display name
  "title": "Song", "artist": "Artist", "album": "Album",   // each optional
  "state": "playing",          // playing | paused | stopped
  "positionMs": 61000, "durationMs": 215000,  // optional; position as of "at"
  "at": "2026-11-02T10:00:00Z",// when position was sampled (clients extrapolate while playing)
  "canPrev": true, "canNext": true, "canSeek": true,
  "art": "data:image/jpeg;base64,…",  // optional thumbnail ≤ 96×96, ≤ 24 KB
  "cover": "1f0c…",            // optional, PCs only: the id of the same picture in full, below
  "output": "Headphones (WH-1000XM4)" }  // current output device name, optional
```
- Agents: `GET /api/status` adds `"media"` (the current Windows media session, GlobalSystemMediaTransportControls).
  Art is read once per track; a track whose art is missing (or failed to read) is asked again up to 3 times,
  ≥ 4 s apart (apps often set the thumbnail late), then not again until the track changes.
  `GET /api/devices` rows of agents and phones carry `"media"` too (phones: from their report).
- Phones: `POST /api/report` adds `"media"` (active MediaSession via the notification listener). Reported again on
  change (state/track/output), at most every 2 s, without art when the art didn't change (`"art"` omitted = keep).
  The agent keeps the stored art only while app/title/artist/album stay the same; a new track without `"art"` has none.

- The whole cover: `GET /api/media/cover` (any paired device) → a square JPEG of at most 640 px a side and 256 KB, without
  metadata; `ETag` is the quoted `cover` id, `If-None-Match` answers 304. Fetch it once per id, and only to show it larger
  than `art`. 404 when the track has none, or when "Send full-size album covers to your other devices" is off on that PC
  (config `look.covers`, off by default; `PUT /api/config {"look":{"covers":true}}` from its dashboard): keep `art` then.
  The PC's own dashboard and island always have it; its dashboard reads another PC's at
  `GET /api/devices/{id}/media/cover`.

### 22.2 Controls
- PC: `POST /api/media {"action":"play_pause|play|pause|next|previous|seek|stop","positionMs"?}` (perm media) → `{"ok"}`.
  Dashboard proxy for another agent: `POST /api/devices/{id}/media` (local; relays with the agent token, perm relay
  not needed — same as device actions).
- Phone: dashboard → `POST /api/devices/{phoneId}/media` (local) → agent queues Msg `media_control`
  `{"action":…,"positionMs"?}` to that phone's inbox; the phone applies it to its active MediaSession
  (TransportControls). Perm: the phone accepts it only from paired PCs (like `ring`).
  The same route also takes a **paired phone's** token (any transport, perm media): that is how the phone app controls
  the *other* phone through a PC. Callers: the local session or a paired phone (paired PCs get 403); the target must be a
  phone paired with this PC, with `media` in its report (409 otherwise; `volume` and `output_picker` work without).
  The agent-relay variant (target = this PC or another agent) stays local-only. `media_control` messages expire from an
  inbox after 2 min (like `ring`), except presses from the media island on a Mac or Windows PC: those expire from
  this PC's inbox for the phone after 10 s, so a press the island has already given up on can't fire later; a copy
  forwarded to another agent carries the 10 s with it (`X-Orbit-TTL`, 10). Presses from the dashboard keep 2 min.
  Both islands send `play` or `pause` (what their button shows); `play_pause` is still accepted (older Windows
  islands send it).
  `POST /api/msg` with `media_control` needs perm media.
- Volume: PC unchanged (`volume_up/down/set`). Phone: `media_control` `{"action":"volume","value":0..100}` sets
  STREAM_MUSIC.

### 22.3 Audio output
- PC: `GET /api/audio/outputs` (perm media) → `{"outputs":[{"id","name","default":true}]}` (active render
  endpoints, friendly names, no Hands-Free/virtual-cable endpoints); `PUT /api/audio/output {"id"}` (perm media; id must
  be enumerated) sets the default console + multimedia endpoint. Dashboard (local) uses the same routes for this PC
  and `/api/devices/{id}/audio/outputs|output` for other agents.
- Phone: Android has no public API to move another app's audio. The phone shows its current output name and an
  "Output" button opening the system media output switcher (`android.settings.panel.action.MEDIA_OUTPUT` with the
  playing package; fallback Bluetooth settings). From a PC, "Output" on a phone's player sends `media_control`
  `{"action":"output_picker"}`, which posts a notification on the phone opening that switcher (Android forbids
  starting activities from the background).

### 22.4 UI
- Dashboard home: a "Now playing" strip above Quick with one compact player per device that has `media` (art, title ·
  artist, app · device, prev / play-pause / next, progress bar with seek on click when `canSeek`, output chip →
  menu of outputs for PCs). Collapses to one line per device; hidden when nothing plays. Tray flyout shows it too.
  Keyboard: Space on a focused player = play/pause.
- Phone app home: same strip (PCs and the other phone), plus a player in each device sheet; Quick Settings tile
  "Media on PC" (play/pause the last PC that played).
- Polling: dashboard refreshes media with its normal device refresh; while a player is visible and playing, position
  is extrapolated locally (no extra requests).

### 22.5 Cider on a Mac
Windows and Linux report Cider like any other player. On a Mac the agent asks Cider (4 or newer) itself, over the API
Cider serves on that Mac (`127.0.0.1:10767`), and only while Cider runs:
- `/ws` (no token) says at once when the song, play / pause or the position changes, a seek included. It doesn't name
  the song that already plays when the agent connects: without a token that song shows from the next change on.
- `/api/v2/playback` (header `apptoken`, scope `playback`) gives the current song and runs the controls. Without it
  `canPrev`, `canNext` and `canSeek` are false and `POST /api/media` answers 502 with what to do.
- The cover is a 640×640 JPEG from Apple's cover servers (`*.mzstatic.com`), downloaded once per song.

Routes, from the local session only:
- `GET /api/cider` → `{"here","running","connected","token"}`: Cider runs or a token is kept; it runs; it takes the
  agent's requests; a token is kept. All false on other systems.
- `POST /api/cider/connect`: Cider shows its own dialog; the answer comes once the user answered there (at most
  2 minutes) → as `GET`, or 502 with the reason. The token is kept encrypted in `data/cider.bin`.
- `DELETE /api/cider`: forgets the token → as `GET`.

## 23. Windows shell integration (v2.6)

- **AppUserModelID** `Orbit` everywhere: toasts (HKCU `Software\Classes\AppUserModelId\Orbit`), the process
  (`SetCurrentProcessExplicitAppUserModelID`, before the first window), the Start menu shortcut
  (`PKEY_AppUserModel_ID` on the IShellLink; description = the Start search subtitle) and the Jump List. On every start
  the installed copy gives the Start menu shortcut and the user's pinned links to `Orbit.exe` (`…\User Pinned\TaskBar`
  and `…\User Pinned\StartMenu`) the id if they lack it, so existing pins keep grouping with the window. Links to
  other programs are never touched. Windows allows no programmatic pinning; the dashboard shows a one-time tip instead.
- **Jump List** (`ICustomDestinationList`, rebuilt only when its content changes, checked every 30 s): Tasks are links
  to `Orbit.exe --task <name>`, Devices (custom category, at most 8 paired PCs and phones, online first, not this PC
  or accessories) are `--task device:<id>`. Entries the user removes from Devices are remembered in
  `%LOCALAPPDATA%\Orbit\shell.json` and not added again.
- **`--task` allowlist**: `open`, `find-phone` (ring every phone), `lock-all` (every online PC that can lock, this PC
  last), `send-clipboard` (clipboard text to every phone), `screen` (intent `screen`: the screen picker, like the S
  key), `notifications` (intent `notifs`), `device:<id>` (id `[A-Za-z0-9._:-]{1,64}`; intent `device:<id>` scrolls to
  and expands that card; unknown ids just show the window). Anything else is ignored. A second launch with `--task`
  sends `task <name>` over the named pipe (19.4); the running copy validates it again and answers `ok` / `unknown` /
  `headless`. Without a running copy Orbithread starts and runs the task itself (actions after 4 s of discovery).
- **Taskbar button** (`ITaskbarList3`, window thread, applied on `TaskbarButtonCreated`): overlay icon with the unread
  notification count (`9+`), thumbnail toolbar previous / play-pause / next for this PC's media session (22, read at
  most every 2 s and only while the window has a taskbar button; hidden without a session).
- **Global hotkey** `Win+Alt+O` (`RegisterHotKey` on a dedicated thread, `MOD_NOREPEAT`): toggles the tray flyout.
  Taken by another app → reported, not retried with another combination. Local endpoints:
  `GET /api/app/shell` → `{"supported","hotkey":"Win+Alt+O","hotkeyOn","hotkeyError"?}`,
  `PUT /api/app/shell {"hotkeyOn":bool}` (stored in `shell.json`), `POST /api/app/shell/open {"page":"taskbar"|"start"}`
  (ShellExecute of `ms-settings:taskbar` / `ms-settings:personalization-start` only).
- Tray tooltip: `Orbithread — 4 of 6 online · 2 charging` (accessories count for charging only; offline devices never).

### 23.4 Quick launcher

A Spotlight / PowerToys Run style search box over whatever app is in front: the dashboard's command palette (Ctrl+K:
`lock laptop`, `shutdown desk in 30`, `call mom`, `do not disturb`, shortcuts, clips …) in a window of its own.
Windows and macOS only (Linux has none; the Android app has nothing like it).
Plain sentences ("put the desk to sleep in half an hour", "pause notifications") work too: 49.11.

- **Hotkey presets** (`platform.LauncherKeys`, in fallback order; the first is the default):
  Windows `alt+space` Alt+Space, `ctrl+alt+space` Ctrl+Alt+Space, `win+shift+k` Win+Shift+K, `ctrl+shift+space`
  Ctrl+Shift+Space (`RegisterHotKey`, `MOD_NOREPEAT`, on the hotkey thread of the Win+Alt+O hotkey, id 2);
  macOS `opt+space` ⌥Space, `cmd+shift+space` ⇧⌘Space, `ctrl+opt+k` ⌃⌥K, `cmd+opt+k` ⌥⌘K (Carbon
  `RegisterEventHotKey`, id 2). Not offered: Win+K / Win+Space and ⌘Space / ⌃Space / ⌃⌥Space (the OS's own), a plain
  Ctrl+K (it would take Ctrl+K away from every other app).
- **Automatic** (key `""`, the default): the preset automatic mode settled on before (`launcherAuto`) is tried first,
  then the presets in order; the first that registers is used and remembered, so the shortcut doesn't change with
  which app happened to start first. It skips presets another launcher holds or is set up for:
  - Windows: one another app registered (`RegisterHotKey` fails), and PowerToys Run's configured activation shortcut
    (`%LOCALAPPDATA%\Microsoft\PowerToys\settings.json` with Run enabled, and `PowerToys Run\settings.json`
    `open_powerlauncher`; Alt+Space when unset) even before PowerToys has started this boot.
  - macOS: an enabled system shortcut (`CopySymbolicHotKeys`: Spotlight, input sources, Mission Control …) and one
    another app registered through Carbon (an exclusive registration probes, then is swapped for a plain one so Orbithread
    never blocks an app started later).
  - Not detectable: apps that read keys through a keyboard hook / `CGEventTap` or (macOS) a plain Carbon registration
    the exclusive probe can't see. If the shortcut doesn't open quick search, pick another in Settings (Settings
    says so).
  A **chosen** preset is the only one tried: taken → not active, reported (`"Alt+Space is used by another app"`),
  never silently replaced. Every change unregisters first, then registers.
- **Window**: borderless, 680 px wide, 64–560 px tall (the page reports its content height; the window grows and
  shrinks downwards, its top edge stays), centred horizontally on the screen the pointer is on with its top 20 % down
  the work area, above all windows (Windows: a topmost tool window; macOS: a non-activating panel at status level, on
  every Space), no taskbar button / Dock icon, not activating Orbithread's main window. The hotkey toggles it; the tray
  item too (a tray / menu bar click that itself just hid it by taking the focus counts as the closing click, a hotkey
  press never does). It hides on Esc, when it loses the focus (macOS: also a click in another app), after running
  something, and on `{"op":"hide"}`. Hidden, the web view stays loaded (the next open is instant) and is freed after
  10 min, at once on `{"op":"reset"}`, and when its web process fails (Windows); the next open loads a fresh launch
  URL. Its web storage is its own (Windows: WebView2 profile `%LOCALAPPDATA%\Orbit\WebView2-launcher`; macOS: a
  non-persistent `WKWebsiteDataStore`), so its session never replaces the Orbithread window's. No launcher window possible
  (no WebView2, or creating it failed within the last minute) → the hotkey shows the Orbithread window with intent
  `palette` instead.
- **Page**: the dashboard bundle at a fresh launch URL (19.4) with `&launcher=1` in the fragment
  (`#launch=<token>&launcher=1`, like the pop-out's `&pop=…`, 20.6). Typing filters, Enter runs (a second Enter for
  what can't be undone), Esc clears the field, then hides.
- **Session and app lock**: the launcher has **one session at a time** — loading a fresh launcher page replaces the
  last launcher session — with a browser-session cookie whose server expiry **slides** with every request (12 h after
  the last use), so a warm page never goes stale. The launch is not unlocked as such: it **follows the Orbithread window's
  unlock** — it starts unlocked, and is unlocked again on its next request, while an Orbithread window (or pop-out)
  session is unlocked and was used within 5 min — and **relocks with it** (idle 5 min, the tray's lock, any relock:
  `LockSessions`). Unlocking the launcher itself never unlocks anything else. Locked, the page's field takes the
  **PIN** (`POST /api/app/unlock {pin}`, as on the lock screen, same wrong-PIN waits); with Windows Hello / Touch ID
  mode a row offers that (`POST /api/app/hello` + `/api/app/unlock {hello,nonce}`, wrapped in `{"op":"hold"}` so the
  window stays up below the system prompt; on Windows the prompt is parented to the held launcher); another row
  hands off to the Orbithread window (`{"op":"open"}`), where a PIN that must be replaced is replaced. Each show asks
  `GET /api/status` first (Enter waits for it), so a session that relocked while hidden shows the PIN field.
- **Session cap**: at 32 sessions the **least recently used** one is evicted (expired ones first), never an arbitrary
  one, so the open Orbithread window's and a warm launcher's sessions are the last to go.
- **Hand-offs**: what needs the full dashboard (a device, a sheet) is opened in the Orbithread window through
  `POST /api/app/open {"intent"}` (an unlocked session), then the launcher hides: it shows the Orbithread window and leaves
  the intent for `POST /api/app/intent`, like the tray's (`{url}` still opens a web link in the browser). Intents
  (also `Show(intent)` in the core): `palette` (the Orbithread window's Ctrl+K palette), `sheet:<name>` and
  `sheet:<name>:<arg>` (name `[a-z]{1,24}`, arg `[A-Za-z0-9._:-]{1,64}`: the page's `openSheet(name, arg)`),
  `device:<id>` (as for the Jump List), and the existing `notifs` / `screen` / `shortcut:<id>`. Anything else → 400
  `unknown intent`.
- **`shell.json`** gains `launcherOff` (bool; absent = the launcher hotkey is on), `launcherKey` (preset id; absent /
  `""` = automatic; an id this OS doesn't know reads as automatic) and `launcherAuto` (the preset automatic mode
  settled on; cleared when the user picks a preset or Automatic again).
- **Endpoints** (local, like the rest of `/api/app/*`):
  - `GET /api/app/shell` → the fields above plus `"launcher": {"supported","on","key","name","error"?,"keys":[{"id",
    "name"}]}`: `supported` = this OS has presets and the shell glue runs (not in demo mode); `key` the chosen preset
    (`""` automatic); `name` the active hotkey's display name (`""` = none registered); `error` why none is active
    although `on`; `keys` this OS's presets in fallback order.
  - `PUT /api/app/shell` takes any of `{"hotkeyOn":bool,"launcherOn":bool,"launcherKey":string}`, at least one (400
    otherwise); `launcherKey` must be `""` or a preset id of this OS (400 otherwise). Answers like `GET`. No shell glue
    → 501.
  - The meeting shortcuts add `"meeting"` and `"record"` to `GET` and `meetingKey` / `recordKey` to `PUT` (49.10).
  - The Ask Claude shortcuts add `"claude"` to `GET` and `claudeKey`, `claudeChatKey`, `claudeNewKey`,
    `claudeTerminalKey`, `claudeLangKey` to `PUT` (49.16).
  - `POST /api/app/launcher` → `{"ok":true}`; any other `op` or a malformed field → 400:
    - `{"op":"hide"}`: hides the window.
    - `{"op":"size","h":<1–16384 CSS px>}`: the page's content height (clamped to 64–560).
    - `{"op":"open"}` (alias `"orbit"`): hides it and shows the Orbithread window with intent `palette` (its lock screen
      first while locked).
    - `{"op":"hold","on":bool}`: on — losing the focus doesn't hide the window and it drops below the system prompt
      (Windows: out of the topmost band; macOS: floating level); off — on top again and, if it still shows, focused.
      A hold lapses after 3 min (then hidden if something else has the focus).
    - `{"op":"reset","open"?:bool}`: the page's session is gone — hides the window and frees its web view so the
      next open loads a fresh launch URL; `open`: opens it right away (no launcher window → intent `palette`).
    All of them work with a **locked** launcher session. **Without a session**
    (expired, evicted) they still work from the dashboard origin for the same OS user (`Origin` / `Sec-Fetch-Site`
    checks and the loopback peer's user, as for `POST /api/app/session`), so Esc, the hand-off and `reset` never fail
    on a dead page: they only move this PC's own launcher window or show the Orbithread window, which the tray does for
    anyone at the PC. Other PCs and the tailnet → 403.
- **Tray**: *Quick search…* (Windows: with the active hotkey right-aligned; macOS: *Quick Search…* in the menu bar
  menu) toggles the launcher like the hotkey.
- **Platform functions** (`platform/launcher.go`; stubs on Linux): `LauncherKeys`, `SetLauncherHotkey(id, onPress)`,
  `OpenLauncher(launch) bool`, `HideLauncher()`, `SizeLauncher(h)`, `HoldLauncher(on)`, `FreeLauncher()`.

## 24. A phone's screen on a PC, over ADB (v3.7)

See and control an Android phone from a PC's dashboard. Needs the phone's *Wireless debugging* (Developer options,
Android 11+) and Google's `adb` from Android platform-tools on the PC — Orbithread never ships or downloads adb.
A phone whose way is *Orbithread app* (52.2) needs neither: its screen and input go through the Orbithread app (52.5).

**adb.** The agent looks for `adb.exe` (Windows) / `adb` in config `"adbPath"`, then `PATH`, then
`%LOCALAPPDATA%\Android\Sdk\platform-tools`, `~/Library/Android/sdk/platform-tools` (Mac) and
`%ProgramFiles%\…\platform-tools`. It runs only these, with fixed arguments: `version`, `pair <host:port> <code>`,
`connect <host:port>`, `disconnect <host:port>`, `devices -l`, `-s <serial> exec-out screenrecord …`,
`-s <serial> shell pm path dev.orbit` (the APK's package), `-s <serial> shell CLASSPATH=<that path> app_process / dev.orbit.app.mirror.Injector`
and `-s <serial> push <temp file in Orbithread's data folder> /sdcard/Download/<name>` (a file dropped on the viewer, below),
plus `-s <serial> shell pkill screenrecord; pkill -f dev.orbit.app.mirror.Captur[e]` (v4.9.1: a recorder left
running by a cut stream holds the phone's encoder and makes the next one crash), Orbithread's own capture
`-s <serial> exec-out CLASSPATH=<that path> app_process / dev.orbit.app.mirror.Capture <kbps> <w> <h> framed max=<px>
fps=<n>` (v4.9.2: whenever the app is on the phone; below), and for the phone's sound `-s <serial> exec-out CLASSPATH=<that path> app_process / dev.orbit.app.mirror.Audio`
with `-s <serial> shell pkill -f dev.orbit.app.mirror.Audi[o]` (below), and for a phone app in its own window (below)
`-s <serial> exec-out CLASSPATH=<that path> app_process / dev.orbit.app.mirror.AppWindow win=<id> <kbps> <w> <h> <dpi>
max=<px> fps=<n> app=<package>`, `-s <serial> shell CLASSPATH=<that path> app_process / dev.orbit.app.mirror.Injector
display=<n>` and `-s <serial> shell "pkill -f 'dev.orbit.app.mirror.AppWindo[w] win=<id> '"`. Nothing else, never an
arbitrary shell command.

**Orbithread's own adb server (v4.9.1).** Every command runs with `ANDROID_ADB_SERVER_PORT=15037`, so Orbithread talks to an
adb server of its own instead of the shared one on 5037. Any other adb client on the PC whose version differs —
Android Studio, an older platform-tools on `PATH`, or an adb inside WSL (mirrored networking shares Windows'
loopback) — kills the 5037 server it finds and starts its own, which dropped the phone's wireless connection right
after it connected ("Connected" for a moment on the phone, then an error on the PC). Pairing is unaffected: both
servers use the same `~/.android/adbkey`. If the connection still drops mid-stream (`device not found`, `daemon not
running`), the stream connects again, up to 3 times in a row, and restarts input before it gives up.

**It runs only while used (v5.1.1).** adb's server has no client check: while it runs, any program on the PC (another
user's on a shared PC too) can reach the connected phone through it. So every adb command Orbithread runs counts while it
lives (a stream's recorder and input helper for the whole stream), and 2 minutes after the last one ends Orbithread runs
`adb kill-server` on 15037 (never on 5037); it does the same when it quits. The next use starts the server again and
connects the phone again from its remembered address (the port search above when it moved). A phone set to *Orbithread
app* (52.5) uses no adb and is unaffected.

**Dashboard (local only).**
- `GET /api/devices/{id}/adb` → `{"adb":"C:\\…\\adb.exe"|"","version":"…","serial":"100.64.100.21:41237"|"",
  "connected":bool,"host":"<phone IP to use>"}` — `host` = the phone's Tailscale IP (else its home-network IP). The
  phone reports them itself, so only a Tailscale address and a private or link-local home-network one count: never
  an address on the internet.
  `serial` is the remembered `config.adb[<deviceId>]` endpoint.
- `POST /api/devices/{id}/adb/pair {"port":37099,"code":"123456"}` → runs `adb pair <host>:<port> <code>` (once per
  phone; the port and six-digit code come from *Wireless debugging → Pair device with pairing code*).
- `POST /api/devices/{id}/adb/connect {"port":41237}` → `adb connect <host>:<port>`; on success the endpoint is
  remembered (`config.adb`). The port is the one *Wireless debugging* shows (it changes when debugging is toggled).
  v4.9.1: `port` may be left out, and a port that refuses isn't the end: the agent looks for the port itself by
  connecting to the phone's TCP ports (30000–65535 first, then 1024–29999, 512 at a time, 25 s at most) and sending
  each open one adb's `CNXN` header; adbd answers `STLS`/`AUTH`/`CNXN`. Found → connected and remembered; none →
  502 "Wireless debugging isn't on…" (Android turns it off when the phone leaves Wi-Fi). `GET …/adb` and the stream do
  the same when the remembered endpoint stops answering. mDNS (adb's own discovery) doesn't cross Tailscale.
- `DELETE /api/devices/{id}/adb` → disconnect and forget.
- `GET /api/devices/{id}/mirror/stream?kbps=6000&max=1600[&fps=60]` → `application/x-orbit-video` records exactly as 20.6
  (config with the phone's size, frames, info; no cursor records): the agent runs `screenrecord --output-format=h264
  --bit-rate <kbps×1000> --size <fit within max, even> --time-limit 0 -` (retried without `--time-limit` on older
  Androids, restarted when it exits — a new config + key frame follows), splits the Annex B stream into access units
  (a slice with first_mb_in_slice = 0 starts one; SPS/PPS go with the next IDR). One mirror per phone; it ends when the
  viewer goes. 409 `{"error"}` = not connected / adb missing. Info records (each second and on change):
  `{"fps","kbps","input":bool,"why"?}` (`why` = why there's no input: Orbithread not on the phone / too old / stopped),
  `{"error":"…"}` (the injector's error lines), `{"error":"…","fatal":true}` (screenrecord wouldn't start; the stream
  ends). The config adds `"rot"` (0–3). `GET …/adb` also returns `"state"` (adb's word: `device` / `unauthorized` /
  `offline` / `""`) and `"mirroring"`; a remembered endpoint adb doesn't list is connected once by that GET.
  The adb path is set with `PUT /api/config {"adbPath":"…"}` (adb itself or its folder; `""` = look for it).
  v4.9.1: when `screenrecord` crashes (some Realme / OPPO builds ship one that segfaults even for `--help`) or isn't
  there, the agent records with the Orbithread app's own capture instead — `app_process / dev.orbit.app.mirror.Capture
  <kbps> <w> <h>` (0 0 = the display's size), run as the shell user like the injector: display 0 mirrored into a
  virtual display (`DisplayManager.createVirtualDisplay(name, w, h, 0, surface)`, else `SurfaceControl`) feeding an
  H.264 `MediaCodec`, the same Annex B stream on stdout. It's remembered per phone until the agent restarts; an app too
  old to have it (`ClassNotFoundException`) ends the stream with "Update the Orbithread app on the phone."
  The capture asks its encoder for real-time priority, no B-frames and low latency, and writes an access unit
  delimiter (`00 00 00 01 09 F0`) after each picture so the agent sends it at once instead of when the next one
  starts. It records at most 1600 px on the long side (phone encoders fall behind on bigger pictures: 150 ms+ of
  delay at 1920 on a Realme RMX3395, 20–30 ms at 1600); `… Capture <kbps> <w> <h> stats` prints the pictures per
  second and the encoder's delay to stderr each second, for tuning. The agent adds a VUI `bitstream_restriction` with `max_num_reorder_frames = 0` to a non-Baseline SPS that
  has none, so hardware decoders don't hold pictures back.
- **Orbithread's capture, framed (v4.9.2).** When the Orbithread app is on the phone the stream records with its capture from
  the start (screenrecord only when the app is missing, or its capture is too old — `ClassNotFoundException` — or
  doesn't start three times; remembered per phone until the agent restarts), with `framed max=<the max above, at most
  1600> fps=<fps>`. An app from before v4.9.2 ignores those words and sends the bare stream as above, which still works.
  The framed stream is `ORBV1\n`, then packets: a 16-byte header (byte 0 type: 1 config = SPS + PPS, 2 frame, 3 key
  frame, 4 info; byte 1 zero; bytes 2–3 for pictures the ms from capture until the capture took it from the encoder —
  encoding plus any wait behind earlier pictures — else zero; bytes 4–7 the payload's length; bytes 8–15 a time in µs on the phone's monotonic
  clock — when the picture was captured, for info when it was written; big-endian) and the payload (Annex B for
  pictures, one whole access unit each). Info (once a second): `{"enc":"c2.mtk.avc.encoder","hw":true,"w","h","fps",
  "kbps","out":<pictures this second>,"lag":<capture → encoded, ms>,"lagMax","block":<ms its writes to the PC
  blocked>,"drop":<late pictures dropped this second>,"made":<kbps the encoder made>,"ctl":<steered by the PC>,"ctlError"?,"mono":<µs>,"wall":<the phone's Unix ms>}`. Whatever follows the
  packets when the capture stops is its error text. The capture: hardware H.264 encoders first (the list's order),
  then software ones, each with and then without the low-latency keys; when every encoder refuses a size, or an encoder
  fails before its first picture, it steps down 1600 → 1280 → 1024 → 800 px. It feeds the encoder at most `fps`
  pictures a second, and no more than the encoder can keep up with at that size (`max-fps-to-encoder` = the geometric
  mean of the maker's measured frame rates for it, never below 30): a 90 or 120 Hz screen otherwise queues pictures in
  front of the encoder. A still screen repeats its picture every 100 ms (`repeat-previous-frame-after`). With `max` it
  follows rotation itself (a new encoder at the new shape, a new config + key frame; no new adb command), so the agent
  doesn't restart it on `size`.
  **Keeping up.** adb carries everything in one TCP connection, so pictures already in its, the phone's or the PC's
  buffers can't be dropped: when the link carries less than the encoder makes, they queue and the picture falls further
  behind (measured on the emulator at 2 Mbit/s: 1.2–2.7 s behind and staying there; most of it pictures waiting inside
  the phone's encoder while its writes block). The agent measures each picture's arrival minus its capture time minus its
  time in the encoder (header bytes 2–3: a slow encoder isn't helped by less bitrate); the lowest of the last 30–60 s is the empty link, anything above it queueing. A queue of 150 ms or more held by every
  picture of a quarter second (one late burst after a hiccup of the phone's encoder doesn't count) cuts the
  bitrate (at most every 700 ms) to 85 % of what arrived in the last half second — 50 % when the queue is over 600 ms,
  so the backlog drains — and never below 400 kbps; two seconds under 60 ms raise it 20 % (at least 200 kbps), up to
  `kbps`. The new bitrate goes to the injector as `capture kbps N`, which passes it to the capture over the control
  socket `@orbit.capture` (abstract namespace; a connection from any other user than the shell user is closed; the
  capture applies it with `MediaCodec.setParameters`). Without the injector the
  capture brakes by itself: a second in which its writes blocked 250 ms or more takes it to 70 %, three calm seconds
  back up 15 %. Since not every encoder keeps to its bitrate (the emulator's software one made 1.8–3.5 Mbit/s when
  given 800 kbps), the capture also bounds the delay itself: a picture that comes out of the encoder 300 ms later than
  the encoder's usual (its lowest capture → out delay of the last 5–10 s) waited behind blocked writes and is dropped, with every picture after it until a key frame, which it asks the encoder for at once
  (again each second until it comes; key frames always go; after one, 1 s passes before pictures count as late again).
  And when the encoder makes over 1.5 × its bitrate for 4 s while the writes block, the capture starts again one size
  smaller (a new config + key frame), and so does an encoder that can't keep up at all (3 s of pictures out over 0.5 s
  after capture while the writes don't block); 20 calm seconds at nearly `kbps` with a quick encoder step it back up
  (40, 80 … 320 s after each further step down). `fixed` turns all of this off
  (the bitrate stays as given; for measuring the old behaviour). `POST /api/devices/{id}/mirror/key` (local only) → `{"ok":true,"sent":bool}` asks the capture for a key
  frame now (`capture key`); the viewer uses it when its decoder falls behind and it skips pictures to the next key
  frame.
  **A quiet phone.** The framed capture sends something at least every 100 ms, so 1.5 s without a packet means the link
  stalled: info `{"stall":true}` (then `{"stall":false}` when packets come again); the viewer dims the picture and says
  it's waiting instead of showing a frozen one. 8 s without one: the agent drops adb's connection (`disconnect` — a
  dead Wi-Fi link can look connected to adb for minutes), connects again, restarts the injector and the capture, up to
  3 times in a row, then ends with a fatal error. The injector's `screen on|off` (below) becomes info
  `{"screen":"on"|"off"}`: the viewer says the phone's screen is off, with a button for Power.
  **Readout.** The once-a-second info record adds `"link":"wifi"|"tailscale"|"usb"|"local"`, `"mode":"framed"|"capture"
  |"screenrecord"` and, framed, `"rate"` (the bitrate it aims at), `"queue"` (the longest queueing delay that second,
  ms), `"e2e"` (capture → arrival by the two wall clocks, ms, when they look in step) and `"phone"` (the capture's info
  without `mono`/`wall`). The viewer's stats (double-click the picture, or More → Show stats; remembered as pref
  `mirStats`) show size, codec and encoder, pictures shown and made, kbps and the aim, the delay split into encode ·
  link queue · phone → PC · decode, the link, the recorder, late pictures the phone dropped, pictures it skipped, and
  input.
- v4.9.1: when the phone's reported Wi-Fi address (`network.lanIp`) is on one of this PC's own networks and the
  remembered endpoint is a Tailscale one, the stream first runs `adb connect <Wi-Fi address>:<same port>` (3 s at
  most) and uses that connection — adb straight over the home network is about twice as quick as through Tailscale.
  The remembered endpoint doesn't change; elsewhere it's used as before. adb only proves the PC to the phone, so before
  using that connection the agent writes a random value to `/data/local/tmp/.orbit-same-device` through the Tailscale
  endpoint and reads (and deletes) it through the Wi-Fi one; any other answer (another device holding that address)
  disconnects the Wi-Fi endpoint and the stream stays on Tailscale.
- `GET /api/devices/{id}/mirror/audio` (local only, v4.9.1) → while the phone's screen is open, its sound:
  `audio/L16;rate=48000;channels=2;endian=little`, raw PCM until the viewer or the screen closes. The Orbithread app's
  `dev.orbit.app.mirror.Audio` (Android 11+, shell user) records the phone's remote submix, which takes the sound off
  the phone's speaker until it stops — the phone goes quiet while the PC plays it. Its stdout starts with `ORBA1\n`;
  anything else is its error (409 not open / app missing, 502 with "Update the Orbithread app…" or "needs Android 11").
  App names and icons (`apps`, `icon`) now load on Android 12+ too: the injector gives its ActivityThread a
  ConfigurationController, bound application and Application; the agent turns a class-name label from an older app
  into a name from the package.
- `POST /api/devices/{id}/mirror/input {"events":[…]}` (only while a mirror stream is open) → the injector, in order.
  Events: `{"t":"down"|"move"|"up","x","y"}` (0..1 of the phone screen, one finger), `{"t":"scroll","x","y","dy","dx"}`,
  `{"t":"key","k":"back"|"home"|"recents"|"power"|"volume_up"|"volume_down"|"enter"|"del"|"tab"|"esc"|"left"|"right"|"up"|"down"|"menu"|"notifications"}`,
  `{"t":"text","s":"…"}` (≤ 4 KB), `{"t":"rotate"}`.

**On the mirror: files and apps (v3.9).** These need the open mirror *and* its injector (409 `{"error"}` with the
reason otherwise: no mirror open / view only / still starting); an injector from an older Orbithread app answers
`error unknown command: <verb>` → 502 "the Orbithread app on the phone is too old for this — update it".
- `POST /api/devices/{id}/mirror/push` — body = the file's bytes (≤ 2 GB; 413 above), header `X-Orbit-Name` = its
  URL-encoded name. The name is made safe (as `/api/files`: no folders, control/format characters or `<>:"/\|?*`,
  no leading `.`/`-`, ≤ 150 bytes, else `file`). The body goes to a temp file in Orbithread's data folder (`adb-push/`,
  deleted afterwards; leftovers older than a day are removed). A free name is found with the injector's `exists`
  (never overwrite: `photo.jpg` → `photo (2).jpg` … `(999)`; `a.tar.gz` → `a (2).tar.gz`), then
  `adb -s <serial> push <temp> /sdcard/Download/<name>` (time limit 2 min + 1 s per 256 KB), then the injector's `scan`
  (best effort). → `{"ok":true,"name":"photo (2).jpg","path":"/sdcard/Download/photo (2).jpg","size":N}`; 502 with
  adb's last line when the copy fails (a cancelled copy may leave a partial file on the phone). One push per phone at a
  time. The viewer: drop files on the phone picture → one by one with a progress line (bytes and percent to Orbithread,
  then "Saving on the phone…"), Cancel; folders and files over 2 GB are refused up front; toast "Saved to Downloads on
  <phone>".
- `GET /api/devices/{id}/mirror/apps` → `{"apps":[{"pkg","label"}]}` — the launchable apps (MAIN/LAUNCHER), each
  package once, sorted by label (case-insensitive); a missing label is the package.
- `POST /api/devices/{id}/mirror/launch {"pkg":"com.android.chrome"}` → the app's launch activity on the phone's default
  display (the mirror shows it). 400 for anything not an application id (`[A-Za-z][A-Za-z0-9_]*` parts, two or more,
  ≤ 255 bytes); 502 `{"error":"couldn't open the app: …"}`.
- `GET /api/devices/{id}/mirror/icon?pkg=…` → `image/png` (48 px), 404 when it has none; kept by the agent while the
  mirror lives (`Cache-Control: private, max-age=3600`).
- The viewer: an *Apps* button (Ctrl+Alt+A) opens a searchable grid (name or package; accents ignored), recently
  launched first (pref `mirApps`, per phone, the last 8, with their names), icons or letter avatars; Enter in the
  search opens the first. A tile's pin makes the Home shortcut `phoneapp:<deviceId>:<base64url package>` (same form
  as `app:`; the agent's island accepts it too): it opens the mirror and launches the app once input is ready.

**Phone apps in their own window.** A phone app runs on a new display Android makes for it on the phone (not on the
phone's own screen, which stays free) and only that display is streamed: the PC shows it in a window of its own.
Several at once, beside the phone's screen; neither ends the other. Needs the Orbithread app on the phone and Android 11+.
- `GET /api/devices/{id}/mirror/stream?win=<wid>&app=<pkg>&w=<px>&h=<px>&dpi=<n>[&kbps=&fps=&max=]` (local only).
  `win` = a window id, `[A-Za-z0-9_-]{4,32}`, chosen by whoever opens the window; `pkg` as `mirror/launch` checks it.
  `w`, `h` even, 240–4096, `dpi` 72–640 (all three required); the size is fitted within `max` (default and at most
  1600, as the phone's screen) keeping its shape, still even, and `dpi` scaled with it (at least 72). Without `win` and `app` the
  route is the phone's screen as above. The agent runs the Orbithread app's `AppWindow` (below), waits for its first info
  (the display is made, 15 s at most) and only then answers 200 with the records of the framed stream above (config
  with the display's size, frames, info). The once-a-second info adds `"win"` and `"display"`; once, after the launch,
  `{"app":"<pkg>","launched":true}` or `{"error":"couldn’t open the app: <why>"}` (not fatal: the window stays, another
  app can be opened in it). Refused before the stream (`{"error"}`): 400 bad `win`/`app`/sizes; 409 adb missing / not
  connected (as today), "Install Orbithread on the phone to open its apps in their own window.", "the Orbithread app on the phone
  is too old for this — update it" (its APK has no `AppWindow`), "Phone app windows need Android 11 or newer on the
  phone.", "close a phone app window first" (more than 4 app windows per phone); 502 when the phone couldn't make the
  display (its reason). Later failures come as info `{"error":"…","fatal":true}` and the stream ends. The same `win`
  again takes over: the old stream ends, its capture stops, the new one makes a fresh display. A link that drops
  reconnects as the phone's screen does (the window's capture is stopped first and starts again with a new display,
  the app opened on it again); a stalled one the same.
- `?win=<wid>` on `mirror/input`, `mirror/key` and `mirror/launch` targets that window (400 bad id, 409 "that phone app
  window isn't open"); without it they mean the phone's screen as before. Input `x`,`y` are 0..1 of the window's
  display; `rotate` answers info `{"error":"an app window turns with its app"}`. `launch` opens another app on the
  window's display.
- `POST /api/devices/{id}/mirror/window?win=<wid> {"w","h","dpi"}` (local only; any may be left out = unchanged) →
  `{"ok":true,"w","h","dpi"}` (the values now in use, fitted as above). Resizes the window's display and/or changes
  its density (zoom: a higher dpi makes everything bigger); the app redraws at the new size (Android may restart its
  activity, as on a folding phone) and the stream sends a new config and key frame. 400 bad sizes; 409 when the window
  isn't open or is still starting.
- `GET …/mirror/apps` and `GET …/mirror/icon?pkg=` no longer need an open stream: with none, the agent starts the
  injector just for questions (once Orbithread is on the phone and adb connected; ended after a minute without questions)
  and keeps a phone's app list 5 min and its icons 10 min. Same shapes and errors as above, plus 409 "Install Orbithread on
  the phone to see its apps here."
- `GET /api/devices/{id}/adb` adds `"windows":[{"win","pkg","display","w","h","dpi"}]` (open app windows, by `win`).
- `GET …/mirror/audio` works while any stream of the phone is open (its screen or an app window) and stops when the
  last one closes; it is the whole phone's sound (Android has one mix). A second listener takes over (the first
  one's capture is stopped, its stream ends).
- When the stream ends, the display is removed and the apps on it are closed (their tasks go with the display). An
  app already open on the phone's screen when its window opens is moved to the window (Android keeps one task per
  app), so it leaves the phone's screen; closing the window closes it.
- The phone's keyboard doesn't show for the window: typing comes from the PC (`text` events). Protected video (apps
  that block screenshots, DRM) shows black, as on the phone's screen recording. The window works while the phone is
  locked or its screen is off.

**App window (phone side, inside the Orbithread APK).** `dev.orbit.app.mirror.AppWindow win=<id> <kbps> <w> <h> <dpi>
[max=N] [fps=N] [app=<package>] [fixed]`, run by adb as the shell user like the capture. It needs Android 11
(API 30); older ones print `app window stopped: phone app windows need Android 11 or newer` and exit. It makes a
display with `DisplayManager.createVirtualDisplay(name, w, h, dpi, null, flags)` (the shell's context), trying these
flag sets in order until one is allowed: public, own content only, supports touch, rotates with content, destroy
content on removal, trusted, own display group (12+), always unlocked (13+), no touch feedback (13+), own focus and
not stealing the phone's focus (14+); then without always unlocked, without not stealing focus, and finally the
untrusted base set (on the Android 16 emulator the first set was allowed). The keyboard is hidden on that display
(`IWindowManager.setDisplayImePolicy(id, HIDE)`, Android 12+; `setShouldShowIme(id, false)` on 11). Then it starts
`app` there (`am start --display <id>`, the launch below) and sends the framed stream above for that display: config,
frames, info — first `{"display","w","h","dpi","flags":"<the set's names>","ime":"hidden"|"default"}`, again on
each change, then `{"app","launched":true}` or `{"app","error":<JSON why>}`, then the once-a-second info with
`"display"` and `"dpi"`. It listens for control lines on `@orbit.capture.<display id>` (as `@orbit.capture`) and
also takes `size W H DPI` there (16–8192 px sides, made even; 72–640 dpi): the display is resized and the encoder made
again (a new config and key frame). It follows the app turning (the display's rotation; a new encoder at the new
shape). A write to the PC that blocks 15 s ends it (exit 3), so a dropped link can't keep the display. On any exit
the display is released, closing its apps; the agent also runs the `pkill` above when a stream ends.


**Injector (phone side, inside the Orbithread APK).** `dev.orbit.app.mirror.Injector`, started by adb as the shell user via
`app_process` (kept by R8). It reads one command per line on stdin and writes events on stdout:
- in: `down X Y` · `move X Y` · `up X Y` (X, Y floats 0..1) · `scroll X Y DX DY` (wheel notches, + = up / right) ·
  `key NAME` (names above) · `text <JSON string>` · `rotate` · `ping` · `capture kbps N` (100–100000) | `capture key`
  (v4.9.2: passed on to the framed capture's control socket, no answer); questions (v3.9; the agent asks one at a time
  and drops late answers): `apps` · `launch <package>` · `icon <package>` · `exists <JSON path>` · `scan <JSON path>`
  (paths only directly in `/sdcard/Download/`, names by the push rules; packages as above — anything else is
  `error bad …`).
- out: `ready` then `size W H ROT` (physical px of the default display, rotation 0–3) at start and whenever it changes,
  `screen on|off` (v4.9.2, the display's state: off, dozing and the always-on display are `off`) at start and on
  change, `pong`, `error <message>`; answers: `app <package> <JSON label>` per app then `apps end` · `launched <package>` or
  `launch-failed <package> <JSON why>` · `icon <package> <base64 PNG>` or `icon <package> -` ·
  `exists yes|no <JSON path>` · `scanned <JSON path>`.
- Apps come from PackageManager on a system Context (an ActivityThread made in the process, as scrcpy does;
  `queryIntentActivities` MAIN/LAUNCHER, `loadLabel`, `getApplicationIcon` drawn at 48 px); without one, from
  IPackageManager with package names as labels. `launch` runs `/system/bin/am start -a MAIN -c LAUNCHER -f 0x10200000
  -n <its launch component>` and `scan` `am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d file://…`
  (argument lists, no shell; Android 11+ indexes pushed files by itself anyway); `exists` is `File.exists()`.
- It injects with the platform's InputManager (reflection, as the shell user may), touch as a single-pointer
  finger, text as key events from the virtual key character map (characters it can't type are skipped and reported).
  It exits when stdin closes.
- `Injector display=<n>` (phone app windows): the same, for display `n` — touches, keys and text go to that display
  (`InputEvent.setDisplayId`), `size W H ROT` is that display's, `launch` adds `--display <n>`, `capture …` goes to
  `@orbit.capture.<n>` and adds `capture size W H DPI` (passed on, no answer); `rotate` is an error. When the display
  is gone it exits with `error the app window closed`. Any other argument: `error usage: Injector [display=N]`, exit 2.
- **Shared mouse and keyboard (phone side).** New lines (nothing above changes; an older injector answers
  `error unknown command: caps`, so the PC knows it must be updated):
  - `caps` → `caps pointer keys clip` (words separated by spaces; more may come later).
  - `pointer X Y B` (X, Y as `move`, slightly outside 0..1 clamped; B = buttons held, 0–7: 1 left, 2 right, 4 middle)
    → nothing, or `error mouse <event> was not injected[: why]` (one line per `pointer` at most). Mouse events
    (`SOURCE_MOUSE`, `TOOL_TYPE_MOUSE`, button state = B, meta state = the modifier keys held through `keydown`), worked
    out from the previous `pointer` as Android's own mouse driver sends them: no button and no hover yet →
    `HOVER_ENTER`; no button → `HOVER_MOVE` (only when it moved); first button(s) → `HOVER_EXIT`, `DOWN` (button state
    B), then one `BUTTON_PRESS` per button (lowest first, action button = that button, button state growing); held →
    `MOVE` when it moved or the buttons changed, released buttons' `BUTTON_RELEASE` before it, newly pressed buttons'
    `BUTTON_PRESS` after it; last button let go → `BUTTON_RELEASE` per button, `UP`, `HOVER_ENTER`. Pressed events
    share the `DOWN`'s down time and have pressure 1. The action button is set with the hidden
    `MotionEvent.setActionButton` (Android 6+; without it the press still goes and the `DOWN`'s button state still
    opens context menus). `scroll` keeps its form and now carries the buttons and modifiers held.
  - `keydown N` / `keyup N` (N = an Android key code, 1 … `KeyEvent.getMaxKeyCode()` of that phone) → nothing, or
    `error key N was not injected`. Real `KeyEvent`s (`SOURCE_KEYBOARD`, the virtual keyboard's device id, so the
    platform's own key character map types them): `keydown` of a key already held is a repeat (same down time,
    repeat count + 1); `keyup` of a key the phone never saw going down is dropped. Meta state: Shift, Ctrl, Alt, Meta
    (left and right bits), Fn and Sym from the modifier keys held (a modifier's own down carries its bit, its up no
    longer does), Caps Lock toggled by its key, Num Lock always on. `key NAME` keeps sending a down and an up at once.
  - `clip get` → `clip <JSON string>`, or `clip -` (no clip, not text, or longer than 16384 characters); `clip set
    <JSON string>` (at most 16384 characters, counted as Unicode code points) → `clip ok`, or `error cannot set the
    phone's clipboard: …`. Through the platform's `IClipboard` as the shell user, every shape of
    `getPrimaryClip` / `setPrimaryClip` tried by its parameter types (package `com.android.shell`, attribution tag
    null, the current user, device 0) until one answers. A set clip is plain text labelled "Orbithread", marked on
    Android 13+ as coming from another device (`ClipDescription` extra `android.content.extra.IS_REMOTE_DEVICE`).
    Lines may now be up to 128 KB long (a clip with every character escaped).
  - When stdin closes, or the process exits normally, every button and key still held is let go (`BUTTON_RELEASE` …
    `UP`, `HOVER_EXIT`, a `keyup` per key, last pressed first). A process killed outright can't do this.
- **The pointer picture (shared mouse).** Android draws no mouse pointer for injected mouse events, so the Orbithread app
  draws one. Whenever its process lives (started with the app's process, and by the broadcast below) it listens on
  the abstract local socket `@dev.orbit.pointer`, takes a connection only from uid 0 or 2000 (peer credentials; others
  are closed) and only one at a time (a new one closes the old and hides the pointer). The PC reaches it with
  `adb forward tcp:0 localabstract:dev.orbit.pointer`. On connect the app writes `orbit-pointer 1\n`; then lines from
  the PC: `m X Y` (show the pointer with its tip at X, Y, 0..1 of the screen as it is turned now, the injector's space),
  `h` (hide) and `s N` (the pointer's size, 0 … 15, until the connection ends: 51.2a); anything else is ignored, a line
  over 256 bytes ends the connection. After the first `m` the app writes one line, `ok` or `error <why>` (not allowed to display over other apps, no window, Orbithread turned off on the
  phone, nothing drawn within 3 s). The end of the connection hides the pointer; so does the end of the app's process.
  - Waking it: `adb shell am broadcast --include-stopped-packages -n dev.orbit/dev.orbit.app.pointer.PointerWake`
    (exported, protected by `android.permission.DUMP`, which adb's shell user holds and apps can't). Granting it:
    `adb shell appops set dev.orbit SYSTEM_ALERT_WINDOW allow` (the manifest declares `SYSTEM_ALERT_WINDOW` for this
    pointer only; the app never asks the person for it).
  - The picture: a 13 × 20 dp arrow, white with a dark border and a soft shadow, in a window of type application
    overlay that is not focusable and not touchable, ignores insets and cutouts (x, y are of the whole screen), has no
    window animation, and sits one pixel right of and below the point given: the pixel under the tip belongs to the app
    below, so a click there is neither blocked (Android 12+ blocks touches through another app's window) nor marked
    obscured (`filterTouchesWhenObscured`). On Android 12+ its opacity is the platform's maximum for touches to pass
    (0.8), so a finger tapping the drawn arrow itself still reaches the app. Moves are coalesced to one window update
    per main-thread turn. An application overlay sits below the status bar, the notification shade and the keyboard,
    and Android hides it over screens that hide overlays (permission dialogs, some Settings pages).
  - While the pointer shows, Android counts Orbithread's process as perceptible (it has an overlay window). Hidden, it
    lives only as long as something else keeps it: Orbithread's background service ("Run in background", on by default).
    Without it the process may be frozen or ended a few seconds after the pointer hides; the next connection then gets
    no `orbit-pointer 1` until the PC sends `PointerWake` again.

## 25. Calendar on the island, Do Not Disturb (v3.8; timers and focus removed in 5.1)

The phones' calendars on the PC's island (docs/SYNC.md 2c: cards), and what still reaches a PC during Do Not
Disturb. The calendar is in memory only, except the two island settings in 25.1.

### 25.1 Calendar (phone → PCs), meeting cards

**Phone.** Opt-in switch *Show my calendar on my PCs* (off by default; asks for `READ_CALENDAR` when turned on). It
reads the event instances of the next 24 h from every calendar the phone shows (`CalendarContract.Instances`,
`VISIBLE = 1`), skipping all-day events, cancelled ones and ones the user declined, at most 100, earliest first, and
sends them to its paired PCs (the same message to each PC it can reach, `to: "*"`; the PCs relay to their paired PCs
and dedupe by id) when the calendar changes (content observer, ≥ 10 s apart), every 15 min while the switch is on,
and once when it is turned on. Turning it off sends one empty list (PCs forget the phone's events).

`calendar_sync`, to `*`, body:

```json
{"events":[{"id":"812:1730800800000","title":"Standup","start":"2026-11-05T10:00:00Z","end":"2026-11-05T10:15:00Z",
            "location":"Room 4","url":"https://meet.google.com/abc-defg-hij","busy":true}],
 "at":"2026-11-05T09:41:07Z"}
```

- `id` ≤ 64 (the event id + its begin: stable while Android rebuilds its instances table), `title` ≤ 200 (empty → "Busy"), `location` ≤ 200, `url` ≤ 500 and `https://`
  only, `busy` = the event shows as busy (`AVAILABILITY_BUSY`). `start` < `end`; at most 100 events.
- Meeting link (phone, `MeetingLinks.find(location, description)`): the first match in the location, then in the
  description, of `https://meet.google.com/…`, `https://*zoom.us/…`, `https://teams.microsoft.com/…` /
  `https://teams.live.com/…`, `https://*.webex.com/…`; else the first other `https://` link; trailing `.,;:)>]"'`
  trimmed. `http://` links are never used.
- Permission: a paired phone only (like `contacts_sync`), trust `notify`. Never put into other phones' inboxes.
- PC: keeps each phone's latest list in memory (replaced by each message, dropped on unpair and 26 h after it
  arrived), merges the phones' lists (same title + start = one event), ignores events that ended.
- Ordering: an `at` ahead of the receiver's clock is taken as now + 2 s; an old `at`
  stays old (not raised to now − 5 min like other messages), so a late message never beats a newer change.

**Meeting card (PC).** `island.meetings` (bool, default true) and `island.meetingLead` (minutes 1–15, default 5) in
`GET/PUT /api/config` (`PUT` partial like the rest of `island`). `island.meetingLead` before an event starts, the
PC shows a `meeting` card (once per event and PC, and once more as "Standup now" at the start; × = not again): title "Standup in 5 min", text "10:00 – 10:15 · Google Meet"
(local times, then the link's service or the location), `Ends` = the start (the island counts down), buttons
**Join** (primary; only with a `url`: opens it in this PC's default browser) and **Snooze 2 min** (the card comes
back 2 min later, while the event hasn't started). The card goes 5 min after the start (or at the end, if sooner).
When the island can't show it (island off or snoozed, no island on this OS) the PC posts a notification instead.

**During a meeting** (start ≤ now < end, with a `url` or `busy`) the call island folds into its bar 5 s after the
calls last changed (`island.callHideAfter` if that is shorter): an incoming phone call doesn't cover the meeting,
the green bar still pulses and the mouse on it (or at the edge) opens it. On the Mac it folds into wings beside the
notch instead, which open when the pointer rests on them. Go: `IslandPrefs.Meeting`.

`GET /api/calendar` (local) → `{"events":[…merged, upcoming…],"next":{…}|null}`; the `calendar` event carries the
same body when it changes; `hello.calendar` too.

### 25.2 Timers and focus timers — removed in 5.1

Removed with focus sessions (25.3). A PC no longer has `/api/timers`, the `timers` event, `hello.timers` or timer
cards. It still accepts a `timer` message from an older phone or PC (`200 {"ok":true}`) and drops it: nothing is
stored, relayed or logged. The island's timer pill switch (`island.timerPill`) stays in the config and in
`IslandPrefs.Mini`; no pill uses it now.

### 25.3 Do Not Disturb and what still gets through (5.1; was Focus)

Since 5.1 a PC has one quiet state, **Do Not Disturb** (Go: `server/dnd.go`). It is on while any of these is true:

- the quiet hours of phone notifications run (`popups.quiet.hours`, `from`, `to`, PROTOCOL 33);
- phone notifications are paused (`popups.quiet.until` in the future);
- Do Not Disturb sync is on (`sync.dnd`, docs/SYNC.md 4) and this PC follows another device's Do Not Disturb, or its
  own Do Not Disturb is on.

While it is on, nothing pops up on this PC (toasts, the call island, AI agents' notifications) except:

- a one-time code (PROTOCOL 27) and a phone's call notification;
- what the exceptions let through (below).

With `sync.dnd` on (the one Do Not Disturb row of the dashboard), it is one switch for all devices: this PC's quiet
hours beginning and ending, a pause and its own Do Not Disturb are all sent as `dnd_sync` (docs/SYNC.md 3), and another
device's on or off counts here whatever this PC's own settings are. An "off" from anywhere also ends this PC's pause and
today's quiet hours; they begin again the next day.

Everything else still lands in Orbithread's Notifications, silently. AI agents keep their own quiet hours
(`agents.quiet`, docs/NOTES.md 6) as before; a priority agent call still rings and an agent's question still shows.

**Exceptions.** Config `dnd` in `GET/PUT /api/config` (PUT partial: absent members stay):

```json
{"dnd":{"allowApps":["com.Slack","sms"],"calls":"starred","repeatCallers":true}}
```

- `allowApps`: ≤ 64 Android package names (`[A-Za-z0-9._]`, ≤ 128 each); `"sms"` = the phones' text messages. Their
  notifications pop up as usual.
- `calls`: `"all"` (default) | `"starred"` | `"none"`. An incoming call shows (call island, toast) when `calls` is
  `all`, or `starred` and the caller is a starred contact (the phone's `call` message carries `"starred": true`, or
  the number matches a starred contact from `contacts_sync`).
- `repeatCallers` (default true): the same number ringing again within 3 min gets through too.
- A held call stays off this PC until it ends.
- 400 for an unknown `calls`, more than 64 apps or a bad package name.

A config from before 5.1 with `focus` (`allowApps`, `calls`, `repeatCallers`: "Allowed during focus") and no `dnd`
moves to `dnd` when the PC loads it; the `focus` key is then gone from the file.

`GET /api/dnd/apps` (local) → `{"apps":[{"pkg","app"}]}`: `sms` ("Text messages") and the apps whose mirrored
notifications reached this PC, for picking the exceptions (Settings → Notifications → Do Not Disturb).

**Turning it on and off.** The quiet hours and the pause are Settings rows (PROTOCOL 33). The Home and island
shortcut id `focus` (kept from Focus, so stored shortcut lists keep working) pauses phone notifications for an hour,
or ends a pause that runs; the quiet hours stay as they are. Voice: `focus_on` ("do not disturb", "focus", "pause
notifications") pauses for an hour, `focus_off` ("do not disturb off", "focus off", "resume notifications") ends
the pause. Sentences (PROTOCOL 49.11): intent kinds `dnd_on` and `dnd_off` (`focus_on`, `focus_off`, `focus_timer`,
`timer`, `timer_stop` and `leave` are gone).

**Removed in 5.1.** Focus sessions: `POST/GET /api/focus`, `/api/focus/apps`, the `focus` event and `hello.focus`.
A PC still accepts a `focus` message from an older phone or PC (`200 {"ok":true}`) and drops it, like `timer`; it no
longer switches its own Do Not Disturb or pauses media for one.

## 26. Smart triggers (rules) (v3.9)

Each PC agent runs its **own** rules (config `rules`, at most 32): when a trigger happens and every condition holds,
the actions run in order, **once per occurrence**. Rules never travel between PCs; "When I sit at my laptop" lives
on the laptop.

### 26.1 Config and API

```jsonc
"rules": [{ "id": "r:1a2b3c4d", "name": "When I leave home", "enabled": true,
  "trigger": { "type": "leave_home", "device": "" },
  "conditions": [ { "type": "pc_idle", "min": 15 } ],
  "actions": [ { "type": "device", "deviceId": "*pc", "action": "lock" },
               { "type": "left_behind_alerts", "on": true },
               { "type": "device", "deviceId": "<desktop id>", "action": "sleep", "delaySec": 600 } ] }]
```

| trigger `type` | fields | fires |
|---|---|---|
| `leave_home` / `arrive_home` | `device` = a phone id, "" any of yours | a paired phone's `home_state` changes (26.2) |
| `active_on` | `idleMin` 1–240 (default 5) | input on **this** PC after ≥ `idleMin` without any (read every 5 s) |
| `battery_below` | `device` ("" = any device or accessory), `percent` 5–95 (default 20) | level < percent, not charging / plugged |
| `battery_full` | `device`, `percent` 50–100 (default 100) | level ≥ percent while plugged or charging |
| `accessory_connected` / `accessory_disconnected` | `device` (accessory id, `acc:` optional), `kind` (earbuds…), "" = any | a paired phone's `accessory_state`, only from the phone the accessory belongs to (its report lists it, or the device list shows it on that phone; an accessory no device reported yet counts for any paired phone) |
| `time` | `at` "HH:MM" (this PC's local time), `days` [0 = Sun … 6] (empty = every day), `windowMin` 0–720 | inside [at, at + max(windowMin, 1 min)), on a day in `days` (the day the window starts; a window may run past midnight) |

Conditions (≤ 8): `{"type":"pc_idle","min":1–1440}` (this PC idle that long), `{"type":"between","from":"HH:MM","to":"HH:MM"}`
(local time in [from, to), may cross midnight; from = to = all day). Actions (1–20), run in order, failures don't stop
the rest, this PC's own power actions last (like scenes):

| action `type` | fields | does |
|---|---|---|
| `device` | `deviceId` (or `"*pc"` = every online PC listing the action, this one last), `action` (any scene step action, 16), `delaySec` 0–3600 (delayable actions only), `value` (volume_set) | the device-action routing of scenes (16) |
| `scene` | `sceneId` | runs that scene: one of this PC's own (a scene that only another PC holds is never run by a rule or an island shortcut, only by hand from the dashboard or tray) |
| `island_alert` | `text` 1–200 chars; `{device}` / `{level}` are filled from the trigger | an `alert` card on this PC's island (id `rule:<rule id>`, 30 min) |
| `pause_media` | `target` `this` (default) / `all` (every PC) | `pause_media` step(s) |
| `notifications_here` | — | this PC's `notify` on + takes notifications (26.4) |
| `left_behind_alerts` | `on` (required), `deviceId` (a phone; "" = every paired phone) | `left_behind_alerts` message (26.3) |

- `GET /api/rules` (local session, or a paired device with **scenes**) → `{"rules":[…]}`.
- `PUT /api/rules` (local session, or a paired device with **scenes**, after v5.2) `{"rules":[…]}` replaces the list:
  validated as above (400 with the reason), new ids `r:<8 hex>`, fields a type doesn't use dropped, defaults filled
  in. Answers the saved list. A config edited by hand is checked again when it runs: invalid or disabled rules are
  skipped. A paired device may only save a rule it could run itself, because rules run later with nobody asked:
  every new or changed rule (also one turned back on) needs each of these set to **allow** on this PC ("ask" isn't
  enough; 403 `"<rule>: <device> isn't allowed <permission> on this PC"`): `scenes`; `home` for the Home triggers
  and actions (54.7); for a `device` action the action's own permission (power for shut down, restart, sleep, lock…,
  commands for `custom:` saved commands, media, ring, wake) and, when another device runs it, what routing needs
  (relay for another PC; `*pc` needs both); a `scene` action every step of that scene the same way; `pause_media`
  media (+ relay for `all`); `island_alert`, `notifications_here`, `left_behind_alerts`, `notify_phone` notify.
  Rules left as they were, renamed, turned off or removed are not checked. The check runs against the list as it was
  read; when the PC's rules or scenes changed before the save, 409 (load and retry). Older PCs answer 403 "only
  available on this PC".
- `GET /api/rules/log` (same as GET) → `{"runs":[{"time","ruleId","name","trigger":"Pixel 8 left home","ok","message":"done" | "1 of 3 done · <first error>"}]}`,
  newest first, the last 20, in memory only. After v5.2 it also carries `"awaySince":"<RFC 3339>"` while every paired
  phone that sent a `home_state` (26.2) since the PC started is away (what `nobody_home` sees): the latest of their
  `since`. Absent while one is home or none reported. The dashboard's Home card shows it as "Away since 18:04".
  It also carries `"routines":<n>`, how many routines are on (the phone's Home block shows itself only when there are
  some). Unlike GET /api/rules, this read never asks the PC's user: a device whose scenes permission is "ask" gets 403
  (a phone's Home screen reads it in the background).

**Once per occurrence**: home and accessory events are keyed by (rule, phone, state, since/at); `active_on` by the
moment of input; `time` by (rule, window start) — inside the window the conditions are checked every 5 s until they
hold once; batteries per (rule, device) with a 5 % hysteresis: after firing, a rule fires again for that device only
once the level was back ≥ percent + 5 (below) or ≤ percent − 5 (full). The first reading of a battery only arms the
latch (a battery already low when Orbithread or the rule starts doesn't alert). For event triggers the occurrence is used
up even when a condition fails. Home / accessory events whose `since` / `at` is more than 10 min old only update the
state (a phone's late retry never locks your PCs hours later). The phone chooses `since` / `at`, so: a home or
accessory event fires only when the state changes (a new `since` / `at` for the same home / connected state is
ignored; a first report counts as a change); one rule runs at most once a minute per phone for these events; at
most 2048 occurrence keys and 256 accessory states are remembered (the oldest dropped first).

### 26.2 Phone → PC messages

Sent by the phone to `"*"` through its home PC (`POST /api/msg`), forwarded to every paired PC as usual and **never
queued in other phones' inboxes**. A PC uses them only when `from` is a paired phone (permission `notify`, like other
phone messages).

| type | body | when |
|---|---|---|
| `home_state` | `{"home":true,"since":"<RFC 3339>"}` | the phone's decision changes; resent (same `since`) until a PC accepted it |
| `accessory_state` | `{"id":"bt:AABB…","name":"Buds","kind":"earbuds","connected":true,"at":"<RFC 3339>"}` | a bonded accessory the phone lists connects / disconnects (ACL) |

Home / away (phone, no location permission): a list of **home Wi-Fi** networks (≤ 8), each a fingerprint of the
network — IPv4 prefix + default gateway (+ DHCP server where Android reports it; it must agree only when both sides
know it). Entries are learnt when a request to a paired PC succeeds over the home-network transport (20.1) on that
Wi-Fi, or added with "This Wi-Fi is home" (phone Settings → Home Wi-Fi; removing a learnt one stops it being learnt
again). **Home** as soon as a connected Wi-Fi matches; **away** after 2 min without a match. No entries → no decision,
nothing sent. The label shows the Wi-Fi name only when the phone already may read it ("Show Wi-Fi name"); otherwise
"Wi-Fi 192.168.1.0/24". Weakness: common router defaults (192.168.1.0/24, gateway .1) look alike.
The same list decides where the phone link (PHONE-LINK 1) listens on Wi-Fi and announces `_orbit._tcp`: only on a
home Wi-Fi (with the "Home network" switch on), or on any Wi-Fi while a pairing code is shown.

### 26.3 PC → phone

`left_behind_alerts` `{"on":bool}` to one phone: its master switch for left-behind alerts (12; default on). Off: no
accessory or other-phone left-behind alert is armed or raised; the per-accessory switches keep their own state. The
phone accepts it only from a paired PC.

### 26.4 Notifications "here"

`notifications_here` switches this PC's existing setting on (`notify`) and makes it the claimant: it sends
`rules_here` `{"what":"notifications","at":"<RFC 3339>"}` to every online paired PC (addressed to each, accepted only
from a paired PC; newest `at` wins). While a claim is less than 12 h old and its PC is online, the other PCs keep
mirrored notifications in their feed but don't toast them.

Claims live in memory (a restart forgets them).

### 26.5 A device left home (optional)

A phone leaving its home Wi-Fi while the rest of the household's devices stay home is not the user leaving, so no
trigger fires and no left-behind alarm sounds. With config `leftHomeNotice` (PUT `/api/config`, local; default off)
each PC shows a notification "<phone>: Left the home network" when a paired phone's `home_state` changes to away
(fresh, as for `leave_home`) and:

- this PC is connected to one of its **trusted home networks** (the `lan.networks` list; `lan.anyNetwork` does not
  count), and
- no other paired phone went away within 10 min of it (phones leaving together = the user left).

Whether the phone was unlocked or locked does not matter: away is decided from its Wi-Fi only. Dashboard: Settings →
Connections → "Tell me when a device leaves home".

### 26.6 Coming up (`Status.upcoming`, after v5.2)

Each PC's `Status` (and its entry in the device list) carries `upcoming`: the routines about to run on that PC,
soonest first, at most 8, absent when none (or Smart triggers are off there):

```jsonc
"upcoming": [ { "rule": "r:1a2b3c4d", "name": "Bedtime", "what": "Sleep Desk PC", "at": "<RFC 3339>", "idle": true },
              { "rule": "r:5e6f7a8b", "name": "Goodnight", "what": "Shut down Laptop", "at": "<RFC 3339>", "pending": "<device id>" } ]
```

- A `time` rule whose window opens within the hour (or is open and hasn't run), when its other conditions hold
  (`between` / `after_dark` checked at `at`, the home and Coding conditions now). With `pc_idle` conditions `at` is
  the later of the window start and last input + the longest `min`, and `idle` is true: any input moves it. A time
  the window ends before is not listed.
- `pending`: a `device` action of a run that is waiting on its `delaySec`. That device's own `Status.pending` is the
  timer (16); the entry names the routine and stays only while the device still shows the same action at about the
  same time, so a cancelled timer drops it. Clients show it on that device once, not twice.
- `what`: "<Shut down | Restart | Sleep | Hibernate | Lock | Sign out of> <device>" for a rule with a single such
  action, the routine's name otherwise.
- `active_on` and the event triggers are not listed: they run when something happens, not at a time.

The list is worked out every 5 s; a status update (`devices` event) goes out only when it names other routines or a
time moved by more than 20 s, so phones count down locally between updates.

## 27. Clipboard history, codes on the island, send to a device (v3.10)

### 27.1 Clipboard history (each PC agent)
- The agent keeps the last **50** clips (text; images since v4.9: section 41), newest first: this PC's own copies (the clipboard listener of 15, which
  now runs while *Clipboard sync* **or** *Clipboard history* is on) and clips received from paired devices
  (`clipboard` Msgs, auto or sent on purpose, once applied; `share` `text`). Each clip ≤ **64 KB** (bigger ones are
  not kept), with `from` (device id; this PC's own id for local copies) and `fromName`. Equal text = one clip: it moves
  to the top, keeps its id and pin, takes the newer source and time. Up to **10** pinned clips are kept beyond the 50.
- Never kept: clips marked private (the privacy formats of 15 / 19.6, `org.nspasteboard.*` on macOS — the text isn't
  even read), Orbithread's own writes (a received clip seen again by the listener, a clip copied from the history, a
  one-time code from 27.2: their hash is remembered as in 15), clips with *Clipboard history* off.
- Storage: `%LOCALAPPDATA%\Orbit\clips.bin` (macOS `…/Orbit/data/clips.bin`) = `platform.ProtectSecret(JSON
  {"v":1,"items":[ClipItem]})` — DPAPI (current user) on Windows, the Keychain AES-256-GCM key on macOS (same as
  pairing tokens), written 2 s after a change (tmp + rename, 0600), deleted when empty. Other OSes: memory only.
  An unreadable file is ignored (a new history starts). Turning the history off forgets every clip (pins included)
  and deletes the file. Clips are never logged and never leave the PC except by an explicit send.
- Config: `clipHistoryOff` (default false = on), changed only through this API. (`otpIslandOff` is gone, 27.2;
  an old config's value is ignored.)

Local endpoints (dashboard session only, 19.7 **local**):
- `GET /api/clips?q=` → `{"on","images","stored":bool,"max":50,"pinMax":10,"items":[{"id","text","from","fromName",
  "time","pinned"?,"size","truncated"?,"self"?}]}` — pinned first, then the rest, each newest first; `q` matches text
  or device name (case-insensitive, ≤ 256 B). `text` is capped at 4 KB (`truncated`, `size` = full bytes).
- `POST /api/clips/{id}/copy` → puts the full clip on this PC's clipboard; its hash is remembered first, so it is
  neither synced again nor re-added. 404 = gone.
- `POST /api/clips/{id}/pin {"pinned":bool}` (no body = pin) → `{"ok","item"}`; 409 with 10 pins.
- `POST /api/clips/{id}/send {"to":"<device id>"|"*"}` → the clip as a `clipboard` Msg (not `auto`), like
  `POST /api/clipboard`; 404 unknown device.
- `DELETE /api/clips/{id}`; `DELETE /api/clips` (unpinned ones; `?pinned=1` everything).
- `PUT /api/clips/settings {"history"?:bool,"images"?:bool}` → `{"ok","on","images"}` (an old `otpIsland` is ignored).

Dashboard: Ctrl+K then `clip …` / `clips …` / `v …` — or Ctrl+Shift+V inside the palette — lists clips (Enter copies);
the *Clipboard history* sheet searches, pins, copies, deletes and sends a clip to a device; Settings → Clipboard has
the two switches and *Clear history*.

### 27.2 One-time codes on the island
- A paired phone forwards codes only with its **"Forward one-time codes"** on (19.6, default **off**: the phone
  redacts them to `••••••`, so the PC finds nothing). That switch is the only consent: the PC has **no setting and
  no prompt** of its own, so codes show as soon as the phone forwards them. Only paired devices' messages are
  handled (the pairing token and its signed transport), and an `sms` only from a paired phone (19.6). Privacy mode
  (48) and demo mode still keep the card off the screen.
- On a mirrored `notification` (title + text, capped as in 19.6) and an inbound `sms` body, the agent runs the
  one-time-code search (`otpCode`, the toast's *Copy code* pattern). A code → island card (`ShowCard`):
  `{"id":"otp","kind":"otp","icon":"key","title":"Code from <app | SMS sender>","text":"<code>","secret":true,
  "until":now+2 min,"buttons":[{"id":"copy","label":"Copy","primary":true},{"id":"dismiss","label":"Dismiss"}]}`.
  One card: a newer code replaces it.
- **Copy** sets the clipboard **private**: Windows adds `ExcludeClipboardContentFromMonitorProcessing`,
  `CanIncludeInClipboardHistory`=0 and `CanUploadToCloudClipboard`=0 (not synced by Orbithread, not in Orbithread's or
  Windows' clipboard history, not in the cloud clipboard); macOS adds `org.nspasteboard.ConcealedType` and
  `TransientType`. After **60 s** the clipboard is emptied if it still holds that code. Codes are never logged.

### 27.3 Send to a device
Targets = paired phones and PCs (this PC and accessories never; PCs need this PC's token for them), online first.
Text goes as a `clipboard` Msg; a lone http(s) link as `share` `url` (the device offers Open). Files as the dashboard
sends them, announced with `share` `file` (`via` = this PC). Since 4.9 a file on this PC goes by reference, not a
copy (`files/<id>.ref`, 43.2), a folder as its files (43.3), and a send to an offline device waits in the queue
(43.4). Origin `local` (the user at this PC).
- **Tray**: *Send clipboard to* → *All phones* (as before) or one device (submenu refreshed every 30 s).
- **Island / Home shortcut** `send:<device>` (URI-encoded id, as `screen:`): sends this PC's clipboard (≤ 1 MB) to
  that device. The dashboard's `act:<device>:send_clip` pin runs the same on the island.
- **Ctrl+K**: "send clipboard to pixel" (the device action `send_clip`).
- **`Orbit.exe send --device <id> [--text <text>] [<file or folder>…]`**: at most 32 paths, each an existing regular
  file ≤ 8 GB or a folder (43.3), text ≤ 1 MB, id `[A-Za-z0-9._:-]{1,64}`. Exit 0 handed over, 1 Orbithread didn't answer,
  2 bad arguments (also shown in a dialog). The pipe (19.4) carries 128 B, so the job is written to
  `%LOCALAPPDATA%\Orbit\send\<16 hex>.json` (0600, this user) and `send <16 hex>` goes over the pipe; the running copy
  reads and deletes it, checks it again and answers `ok` / `bad job` / `not ready`. Jobs older than 5 min are deleted
  unread. Not running → Orbithread starts in the tray (`--background`) and the job is handed over once it listens (20 s).
  Toasts report "Sent to <device>" or what went wrong.
- **Explorer "Send to"** (Windows, installed copy only): one shortcut per send target (≤ 16) in the user's SendTo
  folder (`FOLDERID_SendTo`), `"<device name> (Orbithread).lnk"` → `Orbit.exe send --device <id>` (Explorer appends the
  selected files), refreshed with the tray tooltip (30 s, rewritten only when the list changed): added on pairing,
  renamed with the device, removed on unpairing. Orbithread only touches `* (Orbithread).lnk` links whose arguments start with
  `send --device `. An entry the user deletes is remembered in `%LOCALAPPDATA%\Orbit\sendto.json` and not re-added
  while that device stays paired. `Orbit.exe uninstall` removes every entry and `sendto.json`.
- **Selected text**: copy it, then *Send clipboard to…* (tray or Ctrl+K). Orbithread adds no keyboard hook, no context-menu
  shell extension and no browser extension for it.
- **macOS**: no Services / Share-sheet entry (it needs an app extension or an NSServices provider with its own
  pasteboard handling; not worth it yet); the menu bar has *Send Clipboard To* and `Orbit send …` works from a
  terminal while Orbithread runs (the control socket instead of the named pipe).

## 28. Developer flow: commands with output, job watch, wake to coding (v3.11)

New permission (19.5): `commands`, **ask** by default for every device (like `screen_*`, "Always
allow" keeps the trust level; `control` and `full` leave it on ask). Every endpoint below is PC ↔ PC over Tailscale
or the home network with both keys pinned (20.1b; `lan.full` never applies to PCs), or the local dashboard; phones
and Bluetooth never reach it. Since 5.1.1 `commands` also decides `custom:<id>` on `POST /api/action` (and in
scenes) for every device, phones included; a device's open output stream ends when it is unpaired or re-paired, or
loses `commands` (allow → ask or deny), as if it had gone away (`killOnClose` then stops the command).

### 28.1 Run a saved command with its output
- Only commands in the **target** PC's `config.json` `commands` (`{"id","label","run","args"}`; config only, never over
  the network). New optional fields: `"output": true` = run without a window (Windows `CREATE_NO_WINDOW`; elsewhere its
  own process group) with stdout+stderr piped back; `"killOnClose": true` = end it (with everything it started:
  `taskkill /T` / the process group) when the viewer goes away. Without `output` a command starts visibly, as a
  custom action always did.
- Status / devices: `customActions[]` gains `"output": true` for those commands.
- `POST /api/commands/{id}/run?stream=1` (dev; permission `commands`, checked after the id is known so the prompt
  names it: "Run “Build” and send its output back"). 400 without `stream=1`, 404 unknown id, 429 when 4 output
  commands already run there. 200 → `text/plain; charset=utf-8`, header `X-Orbit-Job: cmd<N>`; the output as it comes
  (chunks, not necessarily whole lines; stdout and stderr together; at most 1 MB, then one line
  `[Orbithread: output stopped at 1 MB; the command keeps running]`), then a final line `{"exit":N}` (`"stopped":true` when
  Stop ended it). A command without `output` answers one text line and `{"started":true}`. Demo / dry-run: one line,
  `{"exit":0}`.
- While it runs the target PC's island shows a `job` card "Running <label>" / "for <device>" with **Stop**.
- `POST /api/commands/jobs/{job}/stop` (dev; only the device that started the run, or the local dashboard) → `{"ok"}`; 404 otherwise.
- Dashboard (local): `POST /api/devices/{id}/commands/{cmd}/run` → the same stream from that PC (as this PC; relayed
  chunk by chunk, always `text/plain`, `X-Orbit-Job` passed on), or this PC's own command; `POST
  /api/devices/{id}/commands/jobs/{job}/stop`. Closing the request = the viewer went away.

### 28.2 Port bridge
(removed) Paired PCs opening this PC's shared localhost ports (config `bridge`, permission `bridge`) was removed; an
old `bridge` config key or `bridge` permission is ignored.

### 28.3 Watch a long job
- Phones are told with an `alert` message (10) `{"title","text","deviceId"}` to every paired phone; this PC also
  shows a `job` card for finished jobs (10 min).
- CLI, through the running instance's pipe (19.4; one line ≤ 128 bytes, text cut to fit):
  `Orbit.exe notify [--title T] <text>` → `notify <title>\x1f<text>`; `Orbit.exe done -- <command…>` runs the
  command in the current console (stdin/out/err inherited), passes its exit code on and sends
  `jobdone <exit> <ms> <name>` → "Finished: <name>" / "Failed: <name> (exit N)", "after 3 min 12 s on <PC>". Pipe
  answers `ok`, `not ready`, `empty`, `bad`. Orbit.exe is a GUI-subsystem program, so `cmd.exe` and PowerShell don't wait for it:
  use `start /wait Orbit.exe done -- …` (cmd) or `Orbit.exe done -- … | Out-Default` (PowerShell) to keep the prompt
  until the command ends.
- Downloads (config `watchDownloads`, default on since 5.2): polls the user's Downloads folder every 5 s; a download is a
  `.crdownload` / `.part` / `.partial` / `.download` / `.tmp` name that goes away after ≥ 30 s while the file appears
  (same name without the extension, else a file that just appeared) → "Downloaded <file>". Cancelled downloads say
  nothing. File names only, never contents. Local dashboard: `GET /api/devflow` → `{"watchDownloads":bool}`;
  `PUT /api/devflow {"watchDownloads"?}` → the same.
- Processes (local): `GET /api/procs` → `{"procs":[{"name","count"}]}` — this PC's top-level processes by name
  (this Windows session / `ps -x`; a process started by one of the same name is left out); no ids, paths or command
  lines. `POST /api/procs/watch {"name"}` → `{"id","name","since"}` (404 not running, ≤ 8); polls every 3 s until
  every one of those processes has exited → "Finished: <name>". `GET /api/procs/watch` → `{"watches":[…]}`,
  `DELETE /api/procs/watch/{id}`.

### 28.4 Wake to coding
- Shortcut id `code:<device>:<base64url app name>` (same encoding as `app:`; server `parseShortcutID` accepts it, the
  island hands it to the dashboard like `app:`).
- `POST /api/devices/{id}/code {"app"}` (local) → `application/x-ndjson`: `{"step":"wake"}` (offline: magic packet,
  a second one at 30 s), `{"step":"wait","sec":N}` until the registry sees it online (≤ 90 s, else
  `{"error":"… didn't come online in 90 s"}`), `{"step":"launch","command":"<label>"}` when **its** `commands` has one
  whose label or id matches the app (case and spaces aside; started with `POST /api/action {"action":"custom:<id>"}`,
  permission `power` there), else `{"step":"screen"}`; last line `{"ok":true,"launched":bool}` or `{"error"}`. This
  PC's island shows "Waking <PC>" / "Then <app> · 23 s" with Cancel meanwhile. The dashboard then opens the screen
  viewer on that app's window (`app:` behaviour). Shortcut editor: "Wake <PC> and open <app>" from that PC's commands
  and recent apps.

## 29. Phone ↔ PC media: phone mic, PC audio on the phone, audio handoff, screenshots, phone camera (v3.12)

<!-- §29 phone-pc-media: start -->
The phone is always the HTTP client (it reaches the PC over Tailscale, the home network or Bluetooth, 20); a PC
asks the phone to do something with an inbox message. Every stream is plain HTTP inside the same transports, with the
phone's device token. Bluetooth (≈ 1–2 Mbit/s) carries the mic and "Low data" listening only; the phone refuses the
camera, handoff and full-quality listening over it ("Needs Tailscale or the home network").

### 29.1 Kinds and permissions
| kind | what | PC permission (19.5) | default |
|---|---|---|---|
| `mic` | the phone's microphone → this PC's virtual cable (VB-CABLE "CABLE Input"), for apps on the PC that use "CABLE Output" as their mic | **`mic`** (new) | ask (every trust level; "Always allow" keeps the level) |
| `listen` | what this PC plays (WASAPI loopback of the default output) → the phone's speaker / headphones | **`listen`** (new) | ask (as `mic`) |
| `speakers` | what the phone plays (AudioPlaybackCapture, Android 10+) → this PC's default speakers ("Play on PC speakers") | `media` | as `media` |
| `camera` | the phone's camera → a viewer window in this PC's dashboard, and (Windows) this PC's webcam in call apps (29.8) | none beyond the ticket; **`mic`** when the phone starts it as the webcam | only when this PC's dashboard asked (ticket), or as the webcam |
Only phones (kind phone/tablet) may open these; paired PCs get 403. A **ticket** (29.3) — minted when the user at this
PC started the link from the dashboard or the island — stands in for the PC-side permission once (the user at the
PC asked for it). The phone side always decides for itself (29.5).
While a phone listens (`listen`, streamed or played directly, 29.7), this PC shows it like a screen session (5.1.1):
a security notification "<phone>: Is listening to this PC's sound" when it starts, and the share banner
"<phone> is listening to this PC's sound" with Stop (which ends every screen session and every listen link) until
it ends.

### 29.2 Phone → PC
- `GET /api/phone/link` (any paired phone) → `{"cable":"CABLE Input"|"","loopback":bool,"speakers":bool,
  "perms":{"mic","listen","media":"allow|ask|deny"},"active":["mic",…],"webcam":{…}}` (`webcam`: 29.8) — what this PC can do (cable installed,
  loopback capture available (Windows), default speakers present) and this phone's decisions, for the PC card.
- `POST /api/phone/link {"kind","ticket"?,"low"?:bool,"mute"?:bool}` → the permission check (an `ask` prompts on the PC now, 30 s),
  then `200 {"stream":"<id>","kind","rate","channels","mic"?:"CABLE Input"}`. `stream` is single use, valid 30 s,
  bound to this phone. Errors: 403 denied / not a phone / bad ticket, 409 `{"error"}` no virtual cable (the install
  hint text: "Install VB-CABLE on <PC> (free, vb-audio.com/Cable), then pick “CABLE Output” as the microphone in your
  call app") or no loopback / no speakers, 400 unknown kind.
  Formats (`rate`/`channels`): `mic` 16000/1; `speakers` 48000/2; `listen` 48000/2, or 24000/1 with `"low":true`;
  `camera` → 0/0 (video).
- `POST /api/phone/link/mic?stream=…` body `audio/L16; rate=16000; channels=1` (PCM16LE), streamed (chunked) →
  played into the cable exactly like the remote mic (15). `POST /api/phone/link/speakers?stream=…` body
  `audio/L16; rate=48000; channels=2` → played on the default output. The PC answers `200 {"ok":true}` when the body
  ends; it ends the link early by closing the connection (the phone sees its write fail).
- `GET /api/phone/link/listen?stream=…` → `200`, `Content-Type: audio/L16; rate=<r>; channels=<c>`, body = PCM16LE
  interleaved, streamed until the phone closes it or the PC stops it. 10 ms packets; when nothing plays the PC sends
  silence (the clock keeps running); when the network falls behind the PC drops audio (never queues > 200 ms).
- **Echo guard** (`"mute":true`, listen only; the phone sends it by default): the PC mutes its default output when
  the stream opens — only if it wasn't muted — and the response carries `X-Orbit-Muted: 1` while this link holds the
  mute. The last listening phone to let go (stream ends any way, Stop, unpair, Orbithread quits) unmutes it; a marker file
  (`listen-muted` in the data dir) makes the next start unmute after a crash. Mid-stream:
  `POST /api/phone/link/listen/mute {"on":bool}` → `{"ok":true,"muted":bool}` (409 not listening / couldn't mute).
  Some drivers silence the loopback too when muted: a phone that gets exact digital silence for 3 s while the PC
  reports media playing unmutes it again and stops asking for that PC ("<PC> silences Orbithread too when muted").
  The phone side of `speakers` mirrors it locally: the phone mutes its own media volume while it plays on the PC
  (restored when the link ends or on the next app start after a crash), with the same silence check.
- `POST /api/phone/link/camera?stream=…` body `application/x-orbit-video` (20.6 records, below), streamed.
- `DELETE /api/phone/link/{kind}` → the phone's own Stop: ends that link on this PC at once.
- `POST /api/phone/screenshot` (perm `files`), headers `X-Orbit-Name: <percent-encoded file name>`, body = the image
  (PNG / JPEG / WebP, ≤ 25 MB, counted against the file quota, 19.6) → `{"ok":true,"saved":"<file name>"|"","clipboard":bool}`.
  415 when the bytes aren't one of those images (checked by signature, not by name). 409 when "Screenshots from
  phones" is off on this PC (the phone then falls back to a normal file share). Two are read at a time (503 after
  30 s waiting for a slot); a body that stalls 20 s or averages under 16 KB/s after the first 20 s → 408.
- Camera stream records (20.6 framing — `"OV"` · u8 type · u8 flags · u32 length · payload, big-endian):
  type 1 config JSON first and on every change, each followed by a key frame:
  `{"codec":"avc1.42e01f","w":1280,"h":720,"fps":30,"kbps":2500,"encoder":"c2.android.avc.encoder","hw":true,
  "facing":"back"|"front","torch":false,"rotation":0|90|180|270,"torchAvailable":bool}` (`w`/`h` = the coded
  size as encoded; `rotation` = clockwise degrees the viewer turns the picture to show it upright);
  type 2 frame (flags bit0 = key; payload = u32 captureMs · one Annex B access unit, SPS + PPS before each key frame,
  a key frame at least every 2 s); type 0 keep-alive every 2 s without frames. Max 1920×1080, 30 fps, 8000 kbps; the
  PC drops a stream whose record is > 4 MB or malformed.

### 29.3 This PC's dashboard and island (local)
- `GET /api/devices/{id}/link` (a paired phone) → `{"cable":"…"|"","loopback":bool,"links":{"<kind>":{"on":bool,
  "waiting":bool,"since"?,"error"?,"low"?}}}` — `waiting` = asked, the phone hasn't connected yet (ticket alive, 2 min).
- `POST /api/devices/{id}/link {"kind","op":"start"|"switch"|"torch","low"?,"facing"?:"front"|"back","on"?:bool}` →
  `start` mints a ticket (`kind` + phone id, single use, 2 min) and queues Msg `media_link` to the phone → `{"ok":true,
  "waiting":true}`; `switch` / `torch` (camera only, while it runs) just queue the message. 404 not a paired phone,
  409 `mic` without a cable (same hint), `listen` without loopback, `speakers` without a default output; 400 an
  unknown kind / op, `facing` other than front/back, `switch`/`torch` for another kind, `torch` without `on`;
  409 `switch`/`torch` while the camera isn't running.
- `DELETE /api/devices/{id}/link/{kind}` → ends that link here at once and queues `media_link {"op":"stop"}`.
- `GET /api/devices/{id}/camera` → `application/x-orbit-video`: the phone's camera records relayed as they arrive
  (config replayed first, then from the next key frame; a slow viewer skips to the next key frame instead of
  queueing). 404 when no camera stream runs for that phone; the response ends when the phone's stream ends.
- `GET|PUT /api/phone/screenshots` → `{"on":true,"clipboard":true,"save":true,"folder":"C:\\Users\\…\\Pictures\\Orbit Screenshots",
  "defaultFolder":"…"}`; PUT takes any subset (`folder` "" = the default; else an absolute local path, created on first
  use: on Windows a drive-letter path — UNC `\\server\share`, `\\?\…` and `\\.\…` device paths are 400; a stored one falls back to the default).
- Island: the media island's right-click menu shows **Play on this PC** when a paired phone's media is showing
  (→ `media_link {"kind":"speakers","op":"start","ticket"}` to that phone) and **Play on <phone>** when this PC's media
  is showing and a paired phone is online (→ `media_link {"kind":"listen",…}` to the phone seen most recently).
  A received screenshot shows an island `info` card "Screenshot from <phone>" with **Open** and **Copy** (an unsaved
  one keeps its bytes for Copy only while the card shows, and only the newest 3).

### 29.4 PC → phone: Msg `media_link`
(`"webcam":true` with a camera `start`: this PC uses it as its webcam, 29.8.)
Body `{"kind":"mic"|"listen"|"speakers"|"camera","op":"start"|"stop"|"switch"|"torch","ticket"?,"low"?,"facing"?,"on"?}`,
to one phone, expires from the inbox after 2 min (like `ring`). The phone acts only on messages from a paired PC
(`from` is one of its PCs) and passes `ticket` back in `POST /api/phone/link`.

### 29.5 Phone side
- Starting from the phone (its PC card: "Use as PC microphone", "Listen to <PC>" (+ Low data), "Play on <PC> speakers")
  needs no extra confirmation: the user tapped it. Started by a PC (`media_link start`): `listen` starts at once
  (it only plays sound) — if Android refuses a background start, a notification "<PC> wants to play its audio
  here · Listen" does it; `mic` and `camera` ask with a full-screen confirm (like telephony, 19.6) "<PC> wants to use
  your microphone / camera" with Allow / Deny and "Always allow <PC>" (remembered per PC, revocable in settings); the
  confirm is shown every time the app isn't in front, because Android starts mic/camera only from the foreground;
  `speakers` always needs the system's screen-capture consent (MediaProjection, once per session) via a confirm
  screen. Refused or unsupported (Android < 10, an app that disallows capture) → the phone says so and posts
  `DELETE /api/phone/link/{kind}` so the PC shows it.
- Each running link is a foreground service with a persistent notification and **Stop**: "Orbithread is using your mic
  for <PC>" (type microphone), "Playing <PC>'s audio" (type mediaPlayback, media-style), "Sending this phone's audio
  to <PC>" (type mediaProjection), "Camera in use by <PC>" (type camera). RECORD_AUDIO / CAMERA runtime permissions
  are asked when first needed.
- Listening: AudioTrack (PCM16, low-latency mode where available), jitter buffer target 100 ms (80–120), drops
  what is beyond 250 ms behind, plays silence on underrun and re-primes.
- Screenshots: setting "Send new screenshots to <PC>" (default off; choose the PC). A MediaStore observer on images
  in a `Screenshots` folder (READ_MEDIA_IMAGES on 13+, READ_EXTERNAL_STORAGE below) sends each new one once
  (dedupe by MediaStore id + size; files older than 60 s at first sight are skipped) with `POST /api/phone/screenshot`.

### 29.6 PC agent as built (v3.12)
- Permissions: `mic` and `listen` are new in 19.5's list (after `commands`); every trust level but `ask` still asks for
  them (like screen / commands), so "Always allow" sets `allow` without leaving the level. A ticket stands in
  for the PC-side decision once, `deny` included (the user at this PC asked). Without a ticket the camera is 403.
- `POST /api/phone/link` checks this PC can carry the kind (409) before any prompt; a denied phone-started link shows
  `error` "Not allowed on this PC" in 29.3's status. A phone may hold one unused stream id per kind (a new grant
  replaces it); `waiting` (29.3) = an unused ticket **or** granted stream id. `low` only applies to `listen`.
- Stream lifetimes: an upload (mic, speakers, camera) ends after 10 s without bytes; a `listen` or camera-viewer
  write that blocks 5 s ends that response. Links end at once when the phone is unpaired, when its permission for
  the kind is narrowed (allow → ask/deny, ask → deny; widening keeps them), on the other side's Stop and when the
  agent quits. A new stream for the same phone and kind replaces the running one. The 29.3 `error` says why a link
  ended by itself (stream lost, sound device gone, permission changed); a `DELETE /api/phone/link/{kind}` for a
  link this PC asked for that never connected shows "<phone> didn't start it".
- Listen: loopback of the default console output in its own mix format (WASAPI shared, follows a change of the
  default device), converted in Go to 48 kHz stereo PCM16 (linear resampling; front left/right of multichannel;
  mono doubled); "low" = pairs of frames of both channels averaged to 24 kHz mono. Packets go out on a 10 ms clock;
  more than 200 ms queued → only the newest 20 ms kept; a send that falls > 200 ms behind skips ahead.
- Speakers: 48 kHz stereo PCM16 to the default output (shared mode, Windows converts to the device's format), at
  most 160 ms queued. Mic: exactly the remote mic's playback into the cable (15).
- Camera: a config record must parse with `codec` `avc1.*`, the longer side ≤ 1920 and the shorter ≤ 1080 (portrait
  1080×1920 is fine), `fps` 1–30, `kbps` 1–8000, `rotation` 0/90/180/270; a frame before any config, a keep-alive with
  a payload, a frame payload < 5 bytes, a bad magic or an unknown record type are malformed — the PC answers
  `400 {"error"}` and drops the stream. At most 4 viewers per phone (429). A viewer queue over 90 records or 6 MB is
  dropped and resumes at the next key frame with the config in front of it.
- `POST /api/msg` with type `media_link` from a phone is 403; PCs may post it (forwarding to a phone's home agent).
- Screenshots: phones/tablets only (PCs 403), perm `files` checked after the phone check ("ask" prompts); the saved
  name is the phone's `X-Orbit-Name` cleaned like received files (19.6) with its extension replaced by the sniffed
  type's (`.png` / `.jpg` / `.webp`; no name → "Screenshot <date time>"), never overwriting ("name (1).png"), marked
  as downloaded. Copied to the clipboard only when the phone's `clipboard` permission is `allow` and the image is
  PNG or JPEG (≤ 40 megapixels; JPEG is converted to PNG; WebP is never copied): Windows gets CF_DIB + "PNG", macOS
  `public.png`. 413 > 25 MB, 429/507 quota or disk (19.6), 415 not an image. The island card lasts 2 min; with
  `save` off Copy uses the bytes in memory. Config `screenshots: {"off","noClipboard","noSave","folder"}` (all
  false/"" = the defaults); PUT folder must be absolute (400), its default = `<Pictures>\Orbit Screenshots`.
- Island: **Play on this PC** needs a default output, **Play on <phone>** loopback (WASAPI, or ScreenCaptureKit on
  a Mac). Only paired phones that report and are online count.
- **Mac (5.0, not yet tried on a real Mac)**: Listen captures the main display's sound with ScreenCaptureKit
  (`capturesAudio`, Orbithread's own sound excluded, a 2×2 picture nobody reads), 48 kHz stereo PCM16, and
  needs *Screen & System Audio Recording*. Speakers play on the default output
  through Audio Queue (≤ 160 ms queued). Mic plays into a virtual cable the user installed (BlackHole 2ch first,
  then VB-CABLE for Mac, Loopback, any virtual device with an input and an output); while it plays the cable is the
  default input and the previous one comes back 5 s after the last stop (kept in `cable-mic.json` across a crash).
  The 409 hint names BlackHole (existential.audio/blackhole) and “BlackHole 2ch”. Orbithread never installs a driver.
- Phone side, as built: "Always allow <PC>" is remembered per PC **and per kind** (allowing the mic doesn't allow
  the camera); `switch` without `facing` flips to the other camera; `listen` takes the format from the response's
  `Content-Type` (falling back to the `POST /api/phone/link` reply); `speakers` (AudioPlaybackCapture) also needs
  RECORD_AUDIO, so the phone asks for it along with the screen-capture consent; the "handoff" kind gated on Bluetooth
  is `speakers`; camera `captureMs` is the phone encoder's timestamp (wrapping at 32 bits), not the agent's clock.
- On iPhone, start `mic` and `listen` on the PC's page in Orbithread. The microphone can continue in the
  background if the user enables that option. A PC can request only `camera` via `media_link`. The iPhone
  asks each time and streams only in the foreground. A disabled camera feature, denied access or inactive app
  returns HTTP 409 when known at start. If the phone refuses after the request, it can append
  `?reason=permission`, `background`, `disabled` or `busy` to `DELETE /api/phone/link/camera`.
  The PC displays the corresponding error in `links.camera.error`.
<!-- §29 phone-pc-media: end -->

### 29.7 Earbuds on both the phone and the PC (v4.1.5)

Multipoint earbuds connected to the phone and to the PC don't take this PC's sound through the phone well: the PC's
own (muted) stream to them holds them. So for `listen`:
- The phone sends its current Bluetooth media output in `POST /api/phone/link`: `"out"` (address, when Android
  gives it) and `"outName"`. When one of this PC's outputs (22.3) is the same device (Bluetooth address of the
  endpoint, else its name), the PC makes it the default output and answers `200 {"kind":"listen","direct":true,
  "output":"<name>"}` — no stream. The phone shows "On <output> straight from <PC>" until Stop;
  `DELETE /api/phone/link/listen` switches the PC back to its previous output (unless the user picked another).
- Otherwise the stream runs as before; when the echo guard mutes the PC and its default output is Bluetooth, the PC
  first moves to another (non-Bluetooth) output for the link's length and moves back after it ends.

### 29.8 A phone's or another PC's camera as this PC's webcam (Windows)

A call app on this PC picks **"OBS Virtual Camera"** and shows the camera of a paired phone, or of the laptop the person
sits at. Orbithread installs no camera driver, as it installs no virtual cable: OBS Studio brings the virtual camera
(free, obsproject.com), which reads NV12 pictures from a named piece of shared memory (`OBSVirtualCamVideo`). Orbithread
writes there itself, so OBS doesn't have to run. One device at a time: the newest wins. OBS running its own virtual
camera keeps it ("OBS is using …").

- The webcam is one more viewer of the camera stream (29.2). It decodes the records (Microsoft's H.264 decoder), turns
  the picture by `rotation`, fits it into 1280×720 on black and writes it. While nothing new comes, the last picture is
  written again every 100 ms: the virtual camera takes 1/3 s without one for the end. A picture that doesn't decode
  waits for the next key frame; 60 in a row end the webcam.
- `webcam` in `GET /api/phone/link` and `GET /api/devices/{id}/link`: `{"supported":bool,"ready":bool,
  "name":"OBS Virtual Camera","hint"?}` — `supported`: Windows; `ready`: the virtual camera is installed; `hint`: what to
  install. `links.camera.webcam` (29.3): that phone is the webcam now; its `error` also says why it last stopped.
- **From this PC's dashboard**: `POST /api/devices/{id}/link {"kind":"camera","op":"start","webcam":true}` (front camera
  unless `facing` says otherwise), or `{"kind":"camera","op":"webcam","on":bool}` for a camera that runs. Off: the
  camera goes off too unless a viewer shows it. 409 with the hint when there is no virtual camera.
- **From the phone**: `POST /api/phone/link {"kind":"camera","webcam":true}` without a ticket. It needs this PC's `mic`
  permission for the phone ("Its microphone or camera, here"; ask by default). `"webcam":"OBS Virtual Camera"` in the
  answer. Without `webcam` a phone still can't start its camera itself.
- **From another PC** (`mic` permission, paired PCs only): `POST /api/pc/camera/ask` → `{"stream","webcam"}` (`ask`
  prompts here; `stream`: single use, 30 s), then `POST /api/pc/camera?stream=…`, body = camera records, streamed. Its
  `200 {"ok":true}` comes at once (full duplex) and ends when this PC no longer uses the camera. That PC opens its
  camera only after this answer, so its light never comes on for nothing.
- On the PC that lends its camera (local): `POST /api/devices/{id}/webcam {"camera"?}` → `{"on":true,"camera"}`; `GET`
  → `{"on","camera","error","supported"}`, with `?list=1` also `"cameras":[{"id","name"}]`; `DELETE`. 1280×720, up to
  30 fps, 2500 kbps; on a slow connection pictures are skipped instead of queued and the bit rate goes down to 400 kbps.
  `supported`: Windows.
- A security notification "<device>: Is this PC's webcam", once per device and run, when it wasn't started here. The
  webcam ends when the device is unpaired or its `mic` permission is narrowed.
- The sound goes its own way: a phone's `mic` link, or the microphone of the PC that plays this PC's sound (`/api/pc/mic`),
  both through the virtual cable.

## 30. (removed) Home Assistant (MQTT) bridge

The Home Assistant (MQTT) bridge added in v3.9 was removed; it is superseded by Voice commands (PROTOCOL 49).

## 31. PC screenshots: to the phone, grabbed from the phone, quick access (v4.0)

<!-- §31 pc-shots: start -->
**Since 5.2** a new PC screenshot is a copied image: it goes to the clipboard of every device that takes images (41,
docs/COMPAT.md `Clipboard.Images`), nobody picks devices. `pcShots.on` is **on** by default. It needs clipboard sync and
its images on. `GET|PUT /api/pc/screenshots` (local) → `{"on","targets","devices","clipboard","folders"}` as in 31.4,
where `targets` and `devices` are now simply the devices it goes to and `status` and `error` are always `""`; PUT takes
`{"on"}`, and a `targets` from an older dashboard is ignored. Receiving is unchanged: `pc_shot` (31.1) and
`POST /api/shots/in` (31.4) from older PCs still work. How new screenshots are found is as below; what 31.1 and 31.4 say
about picking devices and delivering to them is how it was before 5.2.

**iPhone exception.** For saved screenshots the PC checks the last iPhone report for both `clipImages:true`
and `pcShots:true`, and requires both clipboard and files permission set to allow. It stages the original PNG
or JPEG (at most 25 MiB and 16 Mi pixels) for those iPhones for 15 minutes with the access checks of 41.
It sends each one the `pc_shot` reference below, with no second `share` or clipboard message. A picture
actually copied by the OS still goes through 41. The iPhone fetches only from the paired sender, checks
the size, type, dimensions and SHA-256 and saves to Photos with add access, or to Files with an Inbox entry
if it can't add to Photos. The protected Inbox file holds pending references without image bytes so
the app can resume after a restart. Saving, expiry, unpairing or switching off clears the reference.
Receive PC screenshots starts off under Clipboard sync and also requires Files.
An absent flag means off, including for queued pictures when the phone reports an older build.

### 31.1 PC screenshots → phone (auto)
- PC setting `pcShots: {"on":false,"phone":"<phone id>"|""}` (GET|PUT `/api/pc/screenshots`, local only; `phone` must be
  a paired phone — 400 otherwise, and `on:true` without a phone is 400). GET (and PUT's answer) →
  `{"on","phone","phones":[{"id","name"}],"clipboard":bool,"folders":["…"],"status":""|"Off on <phone>"}`: `phones`
  = the paired phones to pick from, `clipboard` = Snipping Tool clips are watched too (Windows), `folders` = where new
  screenshots are looked for. A phone that is unpaired turns it off (GET reads `on:false`, `phone:""`). When on, the
  agent watches for new screenshots taken on this PC and sends each once:
  - Windows: new PNG files in the user's Screenshots folder (`FOLDERID_Screenshots`, PrtSc / Win+PrtSc / Snipping
    Tool auto-save) **and** a new image placed on the clipboard by the Snipping Tool / Win+Shift+S (clipboard
    sequence number change + an image format, ignoring images Orbithread itself put there, debounced 500 ms).
  - macOS: new files in the screenshot location (`defaults read com.apple.screencapture location`, else Desktop)
    named like the system's screenshots, created ≤ 60 s ago.
  - Dedupe for 10 min (a snip that is both saved and copied goes once); files > 25 MB skipped.
  - As built: folders are listed every second (no change notifications); a new file goes once its size and time
    stood still for one listing, if modified ≤ 60 s ago (files already there when watching starts never go); links,
    folders and hidden files are skipped, the bytes must sniff as PNG / JPEG. The dedupe key is a SHA-256 of the
    **decoded pixels** (width, height, RGB; alpha ignored), not of the bytes: the PNG the Snipping Tool saves and the
    bitmap it copies differ byte for byte. A clipboard image counts only when the clipboard owner's process is
    `SnippingTool.exe`, `ScreenClippingHost.exe` or `ScreenSketch.exe` (a browser's "Copy image" never goes), never for
    clips marked private (19.6), read as the registered "PNG" format, else CF_DIBV5 / CF_DIB (24/32-bit), sent as PNG
    named `Screenshot <yyyy-mm-dd HHMMSS>.png`. macOS: a name like the system's (Screenshot / Screen Shot / a few
    translations) or Spotlight's `kMDItemIsScreenCapture` attribute; clipboard screenshots aren't watched.
- Delivery: Msg `pc_shot` to the phone `{"name":"Screenshot 2026-11-05 013210.png","size":N,"sha256":"…","mime":
  "image/png","fileId":"…","via":"<this PC>"}`, **then** the bytes as a normal `share` `file` Msg (27.3: staged in
  this agent's uploads for 2 h, the phone fetches `GET /api/files/{fileId}` from `via`; 19.6's total quota applies)
  with exactly the same `name` and `size`; the phone pairs the two by sender + name + size and checks `sha256`. The phone
  saves it to MediaStore `Pictures/Orbit` (album "Orbithread"), shows a notification "Screenshot from <PC>" with
  Open / Share / Copy; never on the lock screen with content (VISIBILITY_PRIVATE).
- The phone may refuse (setting "Receive PC screenshots" on the phone, default on once the PC side is turned on).
  The phone is only an HTTP client, so "off" is a Msg back: `pc_shot` to the PC with
  `{"sha256","name","status":409,"error":"Off on <phone>"}`, and the phone drops the file. The PC acts on it only from
  the phone it sends to: its settings' `status` reads "Off on <phone>" and the island shows an `info` card once (not
  per screenshot); saving the settings clears it.

### 31.2 Grab a PC's screen from the phone
- `POST /api/screen/shot` (paired **phone or PC**, permission `screen` = view (19.5); `ask` prompts on the PC)
  `{"display":"primary"|"all"|"<display id>","format":"png"|"jpeg"}` → `200 image/png|image/jpeg` body (≤ 40 MB).
  403 without the permission, 409 while the PC is locked / on the secure desktop ("<PC> is locked"), 429 more than
  6 per minute per device.
  - As built: `screen_view` is the permission (19.5 has no `screen`); 403 also when screen control is off on the PC.
    An empty body = primary PNG; `<display id>` = the monitor `index` of `GET /api/screen/info`; `all` = every display
    at its desktop position (Windows; macOS: side by side, left to right). The rate limit counts every try, before
    the lock check and the prompt, so a device can't flood the consent dialog. "Locked" = the input desktop isn't
    `Default` (Windows: lock screen, UAC, Ctrl+Alt+Del) / `CGSSessionScreenIsLocked` (macOS); a capture that fails
    there is 409 too. A PNG over 40 MB is sent as JPEG (quality 90); still over → 413. The local dashboard may grab
    its own PC (no permission, same limit and card).
- Every grab shows an island `info` card on that PC: "Screenshot taken by <device>" (8 s), and is logged.
- Phone UI: "Screenshot" action on a PC's card and a Quick Settings tile "Screenshot PC" (the last-used PC; long-press
  picks). Saved to `Pictures/Orbit`, notification with Open / Share.
- Dashboard (another PC): "Screenshot" in a PC's device page and Ctrl+K "screenshot <PC>", saved to that PC's
  Pictures\Orbit Screenshots (the §29 folder) and shown as an island card with Open / Copy.
  As built: `POST /api/devices/{id}/screen/shot {"display","format"}` (local) asks that PC's `/api/screen/shot` with this
  PC's token and answers `{"ok":true,"name","path"}` (the other PC's errors relayed; 501 when it predates 4.0). Saved
  as `<PC name> <yyyy-mm-dd HH.MM.SS>.png|jpg` into the folder (even with saving phone screenshots off; quota 19.6),
  card "Screenshot of <PC>" with Open / Show / Copy. Shown only for online PCs whose screen is shared (caps `screen`)
  while the screen module is on.

### 31.3 Quick access on the PC
- The received-screenshots folder (§29.3 `folder`) is pinned: Windows — Explorer Quick Access pin (shell verb
  `pintohome`, once; unpinned if the user turns saving off). As built: pinned when the first phone screenshot is saved
  there (not at install), remembered in config `screenshots.pinned`; turning saving or screenshots from phones off,
  or choosing another folder, unpins it with `unpinfromhome` (the new folder is pinned with its first screenshot); a pin
  the user removes isn't re-added; macOS — Finder sidebar is not scriptable without
  private API, so a Dock-less alias is not attempted; instead the tray / menu bar gets **Open phone screenshots**.
- Island card "Screenshot from <phone>": **Open** opens the image itself (default viewer), **Show** opens the folder
  with the file selected (`explorer /select,` / `open -R`), **Copy** copies the image.
- `GET /api/phone/screenshots/latest` (local) → `{"name","path","from","at"}` or 404; Ctrl+K "latest screenshot"
  opens it (`POST /api/phone/screenshots/latest/open` local). Paths are always inside the folder (no traversal).
  As built: the latest is the newest saved this session (a phone's, or one grabbed from a PC: `from` = its name) while
  it is still a regular file directly in the folder, else the newest PNG / JPEG directly in the folder (`from` ""). Links
  (symlinks, junctions) and subfolders are never followed or returned. The island card of a received screenshot has
  **Open**, **Show** and **Copy** (an unsaved one: Copy only).

### 31.4 Any device to any devices; Copy first (v4.0)
- Targets are a **list**, on every device: PC setting `pcShots.targets: ["<device id>",…]` (paired phones **and** paired
  PCs; replaces `phone`, which is read once as `[phone]` and dropped); phone setting "Send new screenshots to"
  becomes a multi-select of its PCs **and** the phones it is linked with (PHONE-LINK). Empty list = off.
- PC → PC: the sending PC posts the image to each target PC with `POST /api/phone/screenshot`-equivalent
  **`POST /api/shots/in`** (paired PC peers; permission `files`, quota 19.6; same signature sniff and 25 MB cap;
  headers `X-Orbit-Name`, `X-Orbit-From-Kind: pc`) → saved per the receiving PC's §29.3 settings.
  PC → phone: `pc_shot` + share (31.1). Phone → PC: §29.2 `POST /api/phone/screenshot` to each PC target.
  Phone → phone: over the phone link (PHONE-LINK; the receiver's own phone-trust applies; a `ask` prompts), Msg
  `pc_shot`-shaped `phone_shot` + the existing phone-link file transfer; the receiver handles it like 31.1.
- Each target is sent once per screenshot (dedupe 31.1 applies per target); a failing target doesn't hold up others;
  at most 4 targets × 1 in flight per sender.
- Receiving UI, everywhere: **Copy** is the first (primary) action. PC: island card "Screenshot from <device>" with a
  small thumbnail and **Copy** (primary) · Open · Show. Phone: notification "Screenshot from <device>" with **Copy** ·
  Open · Share (VISIBILITY_PRIVATE, redacted public version). Copy puts the image on the clipboard (PC: CF_DIB +
  PNG; Android: ClipData with a content URI from the app's FileProvider, image/png).
- Phone → phone without a phone link: Msg **`phone_shot`** `{"name","size","sha256","mime"}` (31.1's `pc_shot` fields
  without `fileId`/`via`) posted to a PC both phones are paired with, addressed to the other phone, then the bytes as
  the existing `share` `file` Msg; the receiver pairs them as in 31.1. The PC only relays it: phones only (403 from a
  PC or the dashboard), `to` must be another phone paired with that PC (400 for `*`, itself, a PC), permission
  `files` of the sending phone, `from` = the authenticated phone, origin `remote`, inbox expiry like `share` (10 min).
- As built (PC, v4.0): `GET|PUT /api/pc/screenshots` (local) → `{"on","targets":["<id>"],"devices":[{"id","name",
  "kind":"phone"|"pc","status":""|"Off on <device>","error":""}],"clipboard","folders"}`; PUT `{"on"?,"targets"?}`:
  every id a paired phone/tablet or PC (400 otherwise, and for more than 8 or `on:true` with none; duplicates dropped;
  `targets:[]` alone = off). Unpaired targets drop out (all gone = off). `status` = the target refused (a phone's
  `pc_shot` 409, a PC's 409: "Screenshots from phones" off there; an island card once per target), `error` = the last
  failure ("Couldn't reach <PC>", 401 "pair them again", 404/405 "needs a newer Orbithread"); a success or saving the
  settings clears both. Phones share one staged copy; PCs get it in the background, one screenshot at a time per PC,
  ≤ 4 PCs at once, ≤ 4 waiting per PC (more are skipped). `POST /api/shots/in` = §29.2's handler for paired PCs only
  (403 for phones and the dashboard), card icon `monitor`. The island card has no image field, so no thumbnail;
  its buttons are Copy (primary) · Open · Show (unsaved: Copy only), and every clipboard write of a received
  screenshot is a private clip (Windows: the 27.2 markers; macOS: concealed + transient types), never in Windows
  clipboard history, cloud clipboard or Orbithread's sync / history.
<!-- §31 pc-shots: end -->

## 32. Left-behind alerts on every device (v4.1.3)

A phone that notices something left behind — an accessory (12) or another paired phone (PHONE-LINK 4) — no longer
only notifies itself: it sends `left_behind` to `*` (permission notify; PCs relay it to every PC and phone inbox).

```jsonc
{"id":"acc:bt:AA:BB…","on":true,"item":"Galaxy Buds","kind":"accessory|phone","owner":"<phone id>","ownerName":"Pixel",
 "place":"where it disconnected at 14:05, 350 m away","why"?:"Left home Wi-Fi without Galaxy Buds · 350 m away",
 "lat":52.5,"lon":13.4,"at":RFC3339}
{"id":"acc:bt:AA:BB…"|"*","on":false,"at":RFC3339,"by":"<who answered>","snoozeUntil"?:RFC3339}
```

- **Shown big everywhere.** Phones: a full-screen activity over the lock screen (notification channel
  `left_behind`, full-screen intent; opened directly when the phone is unlocked) with a short double beep on the alarm
  stream (raised to 60 % of its maximum while it sounds if it was lower, put back after) and a repeating vibration.
  PCs: the dashboard window opens borderless over the whole monitor (`POST /api/app/window {"mode":"full"}`) with the
  alert, a sticky island card, and a double beep every 1.5 s (made in memory: PlaySound on Windows, afplay on macOS).
  Sound and vibration stop after 3 min; the alert stays until it is answered (or 6 h).
- **Answered on one device, gone on all.** "It's with me / I know where" sends `on:false` with the alert's `id`;
  every device clears it and ignores a later copy of the same id. On the phone that noticed an accessory it also
  mutes that accessory until it connects again (as "They're with me" did).
- **Global snooze.** "Snooze all 1 h" sends `{"id":"*","on":false,"snoozeUntil":now+1h}`: every open alert goes and
  every device drops new alerts until then (at most 24 h ahead) — for walking in and out of range.
- PC API (local session): `GET /api/left-behind` → `{"alerts":[…newest first],"snoozeUntil"?}`, also `hello.leftBehind`
  and event `left_behind`; `POST /api/left-behind {"id":"<id>"|"*","snooze"?:true}` answers here and on every device.

## 33. Pop-ups: only important phone notifications reach the system list (v4.1.4)

Every mirrored phone notification lands in Orbithread's own Notifications (drawer, bell, `N`, tray count, taskbar badge)
as before. Only some also pop up as a system notification (Windows toast / macOS banner), so Windows' own list stays
this PC's and phone notifications are managed in Orbithread.

- Config `popups` (PUT `/api/config`, local session; absent members stay): `{"mode":"important"|"all"|"none",
  "apps":[package…]}`. `mode` "" = `important`; `apps` at most 64 Android package names (or `sms`).
- `important` pops up a notification when its Android `category` is `call`, `missed_call`, `msg`, `alarm`,
  `reminder` or `event`, when its text carries a one-time code, or when its package is in `apps`. Received SMS count
  as `msg`.
- `none` keeps every phone notification and SMS in Orbithread only; `all` pops up everything (the pre-4.1.4 behaviour).
- Applied after the existing gates: `notify` on, notifications not taken by another PC (26.4), Do Not Disturb (25.3).
  Orbithread's own notices (calls popup, links, files, security, left-behind) are not affected.
- Dashboard: Settings → Modules → Notifications → "Pop up in Windows" Important / All / None, plus "Always pop up"
  apps (the app list of `GET /api/dnd/apps`).
- Quiet hours and pause (v4.7): `popups.quiet` `{"hours":bool, "from":"22:00", "to":"07:00", "until":RFC 3339}`, per
  PC, not synced. `hours` on: every day from `from` to `to` on this PC's clock (`to` earlier than `from` = past
  midnight; empty times = 22:00 and 07:00). `until`: paused until then (at most 7 days ahead; a past time = not
  paused). PUT replaces `quiet` as a whole (no `until` = resume); 400 for a time that isn't `HH:MM`, equal times
  with `hours` on, or a longer pause. Since 5.1 either one turns on Do Not Disturb (25.3): a phone notification or
  SMS doesn't pop up here (checked first, in the same place as `mode`); it still lands in Orbithread's Notifications.
  Still popping up as `mode` allows: a notification or SMS with a one-time code (and its island card, 27.2), one of
  category `call`, and the apps in `dnd.allowApps`. Incoming calls follow `dnd.calls` and `dnd.repeatCallers` (until
  5.1 quiet hours left the call popup and island alone). Dashboard: Settings → Notifications → Do Not Disturb,
  "Quiet hours" and "Pause" ("1 hour", "Until tomorrow 8:00", Resume).
- In Orbithread only (v4.7.1): "Notifications from other devices" Pop up / In Orbithread only, per device, not synced.
  - PC: `popups.inOrbitOnly` bool (PUT `/api/config`, absent = unchanged; default false = Pop up, `mode` decides).
    On: `mode` no longer applies. A phone notification or SMS pops up only when it is an SMS (`sms`, or a
    notification of a text app: `com.google.android.apps.messaging`, `com.samsung.android.messaging`,
    `com.android.mms`, `com.android.messaging`), of category `call`, carries a one-time code, or its package is in
    `apps`, which is the allowlist here (the same list as "Always pop up", at most 64 packages). The rest stays in
    Orbithread's Notifications only, with no toast.
    Quiet hours are checked first, as above. The code card (27.2), the call popup and island, agent questions and
    calls, left-behind and Orbithread's own notices are not affected. Dashboard: "Notifications from other devices" Pop
    up / In Orbithread only above "Pop up in Windows" (hidden while In Orbithread only), "Allowed to pop up" apps, and "Allow
    pop-ups" on an app's group in the Notifications drawer (adds its package to `apps`).
  - `alert` gains optional `kind` and `app`: `kind` `"app"` = a notification like an app's, named `app` (an
    AI agent's notification sent to all devices: the agent's name; a PC's job or download news to the phones:
    `"Orbithread"`). No `kind` = one of Orbithread's own notices (an agent's message), which always pops up; older
    PCs send only that. A PC doesn't hush alerts from other PCs.
  - Phone (Settings → Modules → From other devices): In Orbithread only, a mirrored notification from another device and
    an `alert` of `kind` `"app"` are listed in Orbithread (Settings → Modules → Notifications in Orbithread: newest first,
    device, app, time, title, text; swipe or ✕ dismisses here only; Clear all) but not posted, unless it is a text
    app's notification (the list above), of category `call`, carries a one-time code, or its key is allowed. The
    key is the notification's package, else the app name (`alert.app`); at most 64 keys. Approve from "Allowed to
    pop up" (apps seen in the list, a switch each) or "Allow pop-ups from <app>" on a listed item. Other phones'
    calls, Find / ring, left-behind, agent calls, pairing and consent prompts and Orbithread's own status notifications
    are not affected. A `notification_removed` also drops it from the list. Mirrored notifications in the list stay
    in memory only, like before (19.6).

## 34. Appearance: theme and colour palettes (v4.1.6)

- Config `theme` (PUT `/api/config`, local; absent members stay): `{"mode":"system"|"dark"|"light",
  "palette":"mono"|"system"|"blue"|"violet"|"rose"|"amber"|"emerald"|"teal"}`. Defaults: `system`, `mono`
  (Orbithread's monochrome). Fixed accents: blue #3b82f6, violet #8b5cf6, rose #f43f5e, amber #f59e0b, emerald #10b981,
  teal #14b8a6. `system` = the OS accent colour (Windows: `HKCU\Software\Microsoft\Windows\DWM` `AccentColor`,
  else `ColorizationColor`; macOS: `controlAccentColor`), read again whenever the dashboard gets focus.
- `GET /api/app/accent` (local) → `{"system":"#rrggbb"|""}`.
- Dashboard: `<html data-mode>` overrides `prefers-color-scheme`; `data-palette` + `--accent`, `--accent-text`
  (contrast-picked), `--tint` colour primary buttons, switches, selected segments, focus rings, selection and a faint
  glow at the top of the window. Settings → Appearance.
- Windows islands: the mode replaces "Choose your app mode"; the accent colours buttons, toggles, progress and focus
  on both islands (album art still tints the media island's body; cards and settings take the accent). macOS
  islands keep following the system for now.

## 37. First-run setup and pairing over Tailscale (v4.2; the pair offer removed in 5.0.0)

The contract is [ONBOARDING.md](ONBOARDING.md) sections 2 and 3; this section records what the agent settled.
All routes are local dashboard session only (403 for paired devices).

**GET /api/setup** → `{"platform":"windows"|"darwin"|"linux","checks":[Check…],"away":bool,"ready":bool}` (5.1:
`away` = 20.9's rule; `ready` = every non-optional check but `phone.paired` is ok), always 200, within 4 s (3.5 s
budget). The slow parts — `tailscale status --json`, the firewall check, the `/health` self-probe — run
concurrently and are reused for 5 s; a successful fix drops the cache. Check order: `tailscale.installed`,
`tailscale.running`, `tailscale.login`, `tailscale.address`, `firewall`, `listen.tailscale`, `lan`, `os.<id>`…,
`autostart`, `phone.paired`. Rows that can't be judged because an earlier one failed say `unknown`.

- `tailscale.running`: `Running` ok; `NeedsLogin` warn with fix `tailscale.login`; `NeedsMachineAuth` / `Starting`
  warn; status error, `Stopped`, `NoState` bad with fix `tailscale.open`.
- `tailscale.login`: detail `<login> · <CurrentTailnet.Name>` (the tailnet part left out when it equals the login;
  a tagged node shows “tagged device”).
- `firewall` — Windows: the inbound rule named **`Orbit`** (the one the installer adds) for the running Orbit.exe:
  `dir=in action=allow protocol=TCP localport=<port> remoteip=100.64.0.0/10,fd7a:115c:a1e0::/48
  localip=<same> profile=any enable=yes`, read from the firewall store in the registry (no elevation). Missing,
  disabled or for another exe/port → bad, fix `firewall.allow` (one UAC prompt for `netsh advfirewall firewall
  add|set rule name=Orbithread …`, the same `runElevated` helper the home-network rule uses; a declined prompt is
  `{"ok":false,"error":"Windows didn't allow the firewall rule (UAC declined)"}`). macOS:
  `socketfilterfw --getglobalstate`, `--getblockall`, `--getappblocked <exe>`; off, or on and Orbithread not blocked →
  ok; block-all or Orbithread blocked → bad; fix `firewall.open` opens
  `x-apple.systempreferences:com.apple.Network-Settings.extension?Firewall`. Elsewhere: `unknown`, no fix.
- `listen.tailscale`: `GET http://<this PC's 100.x>:<port>/health` must answer `ok` within 2 s. Fix
  `listen.restart`: re-reads the Tailscale addresses, closes and re-binds the Tailscale listeners (loopback stays),
  then refreshes discovery.
- 5.1: `tailscale.*` and `listen.tailscale` are always `optional` (ids kept; "not installed" is `unknown`, not
  `bad`); `firewall` is optional on Windows without Tailscale (that rule is the tailnet one); `autostart` is optional
  where it isn't available. `lan` is required only without Tailscale and with the Home network switch on; while it
  asks (20.9) it carries `fix` "Yes" (`lan.trust.<tag>`), `no` "Not here" (`lan.nothome.<tag>`), `network` (the
  Wi-Fi name without the gateway part) and `wired`. A PC with no Tailscale and a confirmed home network is `ready`.
- `lan` (before 5.1, optional): ok while the home-network server listens (detail: its addresses); off → warn, fix `lan.on` (sets
  `lan.enabled` and `lan.allowed` — the click is the consent for the firewall prompt — and re-checks the transports);
  on but failing → warn with the reason, fix `lan.on` (“Try again”).
- `os.<id>`: from `GET /api/os/perms`; not granted → bad, unknown → unknown, both with fix `os.<id>` (only ids that
  list returns); `optional` carries over.
- `autostart`: `config.autostart`; off → warn, fix `autostart.on`; `unknown` where autostart isn't supported.
- `phone.paired`: detail = the paired phones' names.

**POST /api/setup/fix/{fix}** → 200 `{"ok":true,"checks":[…]}` (fresh checks); unknown fix (or the other OS's
firewall fix, or an unknown `os.<id>`) → 404 `{"ok":false,"error":"unknown fix"}`; the fix failed → 500
`{"ok":false,"error":"…"}`. Fixes: `tailscale.install` (opens https://tailscale.com/download), `tailscale.open`
(Windows: `tailscale-ipn.exe` next to the CLI; macOS: `open -a Tailscale`), `tailscale.login` (runs `tailscale
login` without a console, opens the sign-in link it prints, leaves it waiting up to 10 min; no link within 15 s →
error), `firewall.allow`, `firewall.open`, `listen.restart`, `lan.on`, `os.<id>`, `autostart.on`. `--demo`: every
fix answers ok and does nothing.

**POST /api/setup/test** → `{"results":[…]}` within 8 s (7.5 s budget, every target in parallel; one still running
at the end → `"error":"no answer in time"`). Targets: every paired device (`id`, `paired:true`, `ip` = the address it
was last seen at; none → `"error":"no Tailscale address known"`), then every tailnet phone not already listed
(`paired:false`). Each: `tailscale ping --c 1 --timeout 3s <ip>` (5 s cap, no console). Output parsing: the line
`pong from <name> (<ip>[, <port>]) via <via> in <duration>`; `via` = `DERP(<region>)` or `peer-relay(…)` →
`"via":"relay"`, anything else (an `ip:port` endpoint) → `"via":"direct"`; `ms` = the duration. The CLI's non-zero
exit for a DERP-only pong (“direct connection not established”) is ignored. Paired PCs must also answer `GET
http://<ip>:<port>/api/ping` (`app` = `orbit`): if Tailscale answers but Orbithread doesn't → `ok:false`,
`"error":"Tailscale reaches it, but Orbithread doesn't answer"`; if only Orbithread answers (no CLI) → ok with the HTTP round
trip as `ms` and no `via`. Unreachable → `"error":"not reachable"`. `via:"lan"` is not produced yet.

**Pair offer (removed in 5.0.0).** Up to 4.x the dashboard's **Send to my phone** listed the tailnet's phones
(`GET /api/pair/tailnet`) and offered one a pairing code (`POST /api/pair/tailnet {"ip"}`: the agent sent the QR's
`orbit://pair` URI to `POST http://<phone 100.x>:17801/orbit/pair-offer`, where the Android app listened). From 5.0.0
both routes are gone (`GET` 404, `POST` 405), no code is made for an offer (every code is the pairing dialog's, which
takes any kind, 19.2), and the Android app has no listener and no *Pairing requests from PCs* setting; its stored
value is no longer read and its notification channel is deleted. A phone pairs by scanning the QR or by typing the
PC's address and code. Mixed versions: a 5.0 PC never offers, so an older phone's listener simply gets nothing. An
older PC offering to a 5.0 phone finds nothing listening on that port (connection refused, or no answer within its
4 s timeout) and shows its existing 502 `{"error":"Orbithread isn't open on that phone"}`; nothing is paired.

## 36. Extensions (v4.2) — removed in 5.1

Other programs can no longer connect to Orbithread as extensions. `/api/x/v1` is Orbithread's MCP server's (40) and nothing
else's: `/api/x/v1/panel`, `/commands`, `/events`, `/devices` and the dashboard API `/api/extensions` are gone
(404), and every connect request (`POST /api/x/v1/connect`, still with `X-Orbit-Extension: 1`) is the MCP
server's, whatever its body says. A config.json with `extensions` still loads: an enabled `orbit-mcp` entry becomes
`agentLink` (agents stay allowed) and every other entry is ignored and dropped. A notification sent through
`/api/x/v1/notify` keeps its `x:<id>` sender; the dashboard labels it "AI agent".

## 38. Orders on the island (v4.3) — removed in 5.1

The PC no longer turns food, grocery and parcel order notifications into a `delivery` island card, and
`island.deliveries` / `island.deliveryStyle` are gone (an older config's values are ignored and dropped on save).
Phones no longer forward ongoing notifications, order apps included, and no longer send `live`, `progress` and
`progressMax`. A PC still accepts the three fields from an older phone: such a notification lands in Orbithread's
Notifications and never pops up. A phone still drops a `live` notification from an older phone. One-time codes
(27) are unchanged.

## 39. Wake me before meetings (v4.4.6)

The PC that took notifications (PROTOCOL 26.4) wakes the user for each meeting from the phones' calendars (25.1):
an event with a link, marked busy, or a work meeting; never all-day events. `agent/internal/server/meetwake.go`.

- **Nudge** (`nudge`, default 30 min before): a question from the agent "Meetings" — "<title> at 10:00 (in 30
  min)", options I'm ready / Skip — as a toast and a sticky island card here, and an `alert` to every device whose
  title matches the agent inbox's (`Meetings: asks: …`), so the phone's notification gets Answer.
- **Call** (`call`, default 15): unless answered I'm ready, or when this PC has had no input for `awayAfter`
  (default 5 min): a new question escalated straight into an agent call (docs/NOTES.md 6) — an urgent island card here,
  `agent_call` on every paired phone. `priority` (default on) rings through Silent / DND / Focus.
- **Last call** (`last`, default 2): when this PC is still idle.
- **Work meetings** (a Teams / Zoom / Webex / Meet link, or one of `workWords` in the title or place) skip the
  nudge with `workCall` (default on): straight to the call.
- Skip (or dismissing a question), and Join or × on the meeting's island card, stop the steps for that meeting.
  0 minutes turns a step off; `off` turns it all off. Orbithread started late runs only the latest step due.
- Settings: `GET/PUT /api/meeting-wake` (local only) `{off, nudge, call, last, awayAfter, priority, workCall,
  workWords}`; minutes 0..120, awayAfter 1..60, ≤ 30 words of ≤ 40 bytes. Config `meetingWake` (absent = defaults).

## 40. AI agents: Orbithread's MCP server (v4.8)

`Orbit mcp` (agent/cmd/orbit/mcp*.go) is an MCP server on stdin/stdout that AI agents on this computer start
(Claude Code, Codex…). `/api/x/v1` is its API (extensions, 36, were removed in 5.1).

- **Finding Orbithread**: `<ConfigDir>/endpoint.json` `{"url":"http://127.0.0.1:<port>","version":"…","pid":n}`, written at
  every start (not in demo mode) to `%APPDATA%\Orbit` (Windows), `~/Library/Application Support/Orbit` (macOS),
  `~/.config/orbit` (Linux), removed at shutdown. A request carrying the token only goes to a loopback URL from that
  file whose `pid` still runs, never to the default port.
- **Guard on `/api/x/v1`**: loopback over the plain listener only (Tailscale, home network and Bluetooth → 403
  `forbidden`); any `Origin` header, or `Sec-Fetch-Site` other than `none`, → 403. A wrong or missing token → 401
  after the usual 250 ms failure delay (counted, never a lockout).
- **Connect** (once): `POST /api/x/v1/connect` with `X-Orbit-Extension: 1` (any JSON body; `Orbit mcp` sends
  `{name, version}`) → 202 `{request, poll, expiresIn: 300}`. Missing header → 403; a process of another OS user →
  403, and so is one whose user Orbithread can't tell (a Mac whose process scan ran out of time: "…, try again"); at most 10 requests a minute (429, `Retry-After: 60`). A new request replaces the one still pending. Orbithread shows
  a sticky island card "Orbithread MCP — AI agents want to use Orbithread" (id `xc:connect`) with **Allow** / **Deny**, and the
  same in Settings → AI agents. `GET /api/x/v1/connect/{request}` with `Authorization: Bearer <poll>`:
  202 pending, 200 `{state: "allowed", id: "orbit-mcp", token: "orbx_<43 base64url>"}` once (then 404), 403 denied,
  404 unknown or expired (a wrong poll secret: 404 after the failure delay). Allowing replaces any earlier token.
  `Orbit mcp` keeps the token in `<ConfigDir>/mcp.json` (0600); several agent sessions share one request through
  `mcp-connect.json` next to it.
- **Stored**: config `agentLink` `{token: <SHA-256 hex>, addedAt}`; never in `GET /api/config` and never sent to
  other devices. Revoke deletes it: the token stops working at once and the next agent call asks again.
- **Dashboard** (local session only): `GET /api/agentlink` → `{connected, addedAt?, pending?: {request, at}, command?}`
  (`command`: the `claude mcp add --scope user orbit -- <this program> mcp` line for this computer, as Settings shows it);
  `POST /api/agentlink/pending/{request}` `{allow}` → `{ok}` (404 gone); `DELETE /api/agentlink` → `{ok}` (Revoke).
  Live: event `agentlink` (the same object) and `hello.agentLink`.
- **Routes** (Bearer token): `GET /me` → `{id, name, questions, orbit: {version, device, name}}`; `POST /notify`
  `{title, body?, id?, devices?: here|all, agent?}` (10 a minute); `PUT/DELETE /island/{card}` `{title, text?, icon?,
  accent?, ttl?, agent?}` (30 a minute, at most 3 cards, card id `x:orbit-mcp:<card>`); the agent messages (docs/NOTES.md
  6); `GET /presence` (12 a minute) and `POST /presence/calibrate` (3 a minute) (docs/PRESENCE.md); `/vault/…`
  (docs/NOTES.md 3), among them `POST /vault/checklist` (counted with `/notify`, below); `GET /usage` (49.21); `GET
  /notifications` (20 a minute, below). Over a limit → 429 with `Retry-After`.
- **The computer in use** (after v5.2; docs/PRESENCE.md 5): with `devices: "all"`, `/notify` and the agent messages reach
  every paired phone and one computer, the one with the most recent input: this one shows them itself, another one
  gets the `alert` (10, one hop) and nothing shows here. None in use (no input for 10 min anywhere): the phones only (here
  too when no other computer or no phone is paired). A forward that fails shows here after all. While no computer is known
  to be in use, one that answered `GET /idle` with `-1`, 404 or 405 (an older Orbithread) gets the `alert` too.
- **`GET /api/x/v1/idle`** → `{idleSec, kind, name}`: how long this computer has had no keyboard or mouse input (`-1`: it
  can't tell) and whether it is a `pc`, `laptop` or `server`. For paired computers only, with their pairing's token (19.3) and
  not an agents' token, over the home network (20) or Tailscale; phones, this computer itself and Bluetooth get 403, a
  missing or wrong token 401. 60 a minute for each.
- **A question on the computer in use**: the `alert` a question goes to another computer with has `ask: {id, agent,
  questions: [{question, options}], until}` (a form's questions in order; `until` in Unix ms); the phones' has none. That
  computer shows an island card with the answers and sends the pressed ones to this one's `POST
  /api/agent/messages/{id}/answer` (a form's together, as `answers`). Closed here (answered anywhere, dismissed, expired,
  deleted), it gets an `alert` with only `ask: {id, done: true}` and takes the card away. Taken only from a paired
  computer, not relayed. A question with a `tool` (a permission request) and a watchdog's go without `ask`. An older
  Orbithread ignores `ask` and shows a notification.
- **Coding mode** (5.2, 53.6–53.7): the tools `coding_mode` (status, pause for 1–60 min, resume), `power_hogs`
  and `kill_process` on `/api/x/v1/coding/*`, gated by the feature `coding` (`403 module off`).
- **Jobs on another PC** (64): the tools `pc_jobs`, `pc_job_run` and `pc_job_check` on `/api/x/v1/jobs`.
- **Live calls** (71): the tools `live_call`, `call_say`, `call_listen` and `call_end` on `/api/x/v1/agent/live`.
- **How this PC looks** (69): the tools `device_look` and `set_device_look` on `/api/x/v1/look`.
- **Reading phone notifications** (5.1): `GET /api/x/v1/notifications?limit=20&since=<RFC 3339>&app=<text>` →
  `{notifications: [{app, title, text, time, device}], private: false}`, newest first, from the feed of mirrored phone
  notifications (in memory, at most 100, lost when Orbithread restarts); the agents' own (`from: "x:…"`) are left out.
  `limit` 1–50 (20); `since`: only newer than that time; `app`: a part of the app's name or package, case ignored
  (at most 100 characters); 400 otherwise. Gates, in order: the token and AI agents on (`403 module off`); Phone
  notifications on (`403 module off`, the path belongs to the `notifications` feature, 48.5); an agent machine (46)
  gets `403 {"error":"phone notifications are read on this PC only"}`; the user's switch Settings → AI agents → "Let
  AI agents read phone notifications" (config `agents.readNotifications`, off by default; `PUT /api/agent/settings
  {readNotifications}`, and `GET` shows it) off → `403 {"error":"…", "setting":"agents.readNotifications"}`; privacy
  mode (`privacyOn`) → `200 {notifications: [], private: true}`. Each read logs one line with the count (no content).
  **Left out whole** (`secretApp`): notifications of authenticators, password managers and banking and payment apps
  (a built-in list of packages, and any package or app name with "bank" or "authenticator" in it).
  **Cleaned on the PC** (`server/agentnotifs.go`, `cleanNotif`, `scrubText`): digits of any script (Arabic-Indic,
  Devanagari, full-width…) are read as ASCII digits first. A notification whose title or text has a one-time code
  keyword anywhere (`agentOtp`, 5.1.1: the phone's list of 19.6, "log in", "sign in", "login", and Hindi, Arabic,
  Russian, Japanese, Chinese and Korean words such as `код`, `認証`, `コード`, `验证码`, `인증`) keeps its app and title,
  with every word of the title that has a digit in it as `[number]`, and, when the title itself has the keyword, every
  word of 4–10 capital letters too ("RKQVP"); its text becomes `[one-time code hidden]` whatever the code looks like
  and wherever it is (so "Code review requested" is hidden too). A word of 5–10 letters and digits mixed
  ("6vt4bxa2", "iPhone15"; not `14h30` or an ordinal) becomes `[number]` even with no keyword. In the app, title and
  text: an e-mail address (any script, a host without a
  dot too) becomes `[email]`; a link keeps its scheme and host (`https://bank.example/…`, no path, query, user or
  port; also `www.…` and a bare domain with a path, a query or a fragment), an `otpauth:` link becomes `[link]`; a
  number of 4 or more digits becomes
  `[number]` (digits grouped by spaces, dashes, brackets, a lone dot, comma or slash, with a leading `+`; a word mixing
  letters and digits counts as one), so phone numbers, card, account, order and tracking numbers, codes and amounts of
  1,000 or more go, and so do 4 or more digits spelt out in three or more groups split by spaces or dashes
  (`1 2 3 4 5`). What stays: numbers of up to 3 digits, groups of 1–2 digits under 6 digits in all (`10:30`,
  `10.30`, `14h30`, `3-2`, `10-20`, `v2.14.0`), dates in digits (`12/12/2026`, `2026-12-12`, `12.12.26`; with
  dashes only with a 4-digit year: `11-11-11` goes) and a year
  after a month's name (`12 Dec 2026`, English, German, French, Spanish, Italian). Titles are cut at 120 characters
  and texts at 500 (`…`); `device` is the phone's name. Never returned: ids, keys, the package, actions, reply hints,
  the sender's device id. `Orbit mcp`'s tool `notifications` (`limit`, `since`, `app`) returns that JSON; the switch
  being off, Phone notifications off, an agent machine and privacy mode come back as a plain sentence (not a tool
  error); the one for the switch says where the user turns it on.
- **Notifications** go into the feed as `{from: "x:orbit-mcp", fromName: <agent>, app: <agent>}` and as the
  dashboard's `notify` event; the toast's click (`orbit:x:…`) opens the notification centre. With `devices: "all"`
  every paired phone and the computer in use (the toast only when that is this one, docs/PRESENCE.md 5) also get `alert` `{title: "<agent>: <title>", kind: "app", app: <agent>}` (33). Quiet
  hours, a pause, gaming mode and muting apply (docs/NOTES.md 6).
- **Checklists** (5.1, docs/NOTES.md 8): the tool `checklist` `{title, items: [string | {text, note?}] (1–50),
  intro?, keep_days?: 1–30}` → `POST /api/x/v1/vault/checklist {title, items, intro?, keepDays?, agent}` → `{path,
  title, steps, keep, made}` (+ `quiet`, `until`, `off`). The note is `Checklists/<title>.md` with front matter `type:
  checklist`, `made` (RFC 3339 UTC), `by`, `keep` (days, 0 = until deleted; default the setting "Keep checklists for",
  config `vault.checklistDays`, absent = 7). Reading a checklist note (steps, notes, code fences, a missing `keep` =
  until deleted) follows docs/NOTES.md 8; the shared cases are `agent/web/ui/src/lib/shared/checklist-cases.json`. Gates: the `notes` feature (the path is under `/vault`), and for an agent
  machine (46) its Notes switch. Orbithread tells the user like `notify` with `devices: "all"`: a feed entry, a toast here
  "Checklist from <agent>: <title>" whose click (`orbit:checklist:<url-escaped path>`) opens Notes on it (window
  intent `note:<path>`), and to every paired PC and phone `alert` `{title: "Checklist from <agent>: <title>", text:
  "<n> steps", deviceId: <this PC>, kind: "app", app: <agent>, note: <path>}`. A phone that knows `note` opens that
  note from `deviceId`'s vault (`GET /api/vault/note?path=`, shown as a checklist when its front matter says so) when
  the notification is tapped; one that doesn't shows a plain alert. The tool answers with the path, how the user
  opens it and when it goes, and that `notes_read` shows the ticks (`- [x]`) and `notes_write` changes it.
- **Questions**: `GET /api/x/v1/agent/config` (guard only, no token) → `{questions: "auto"|"orbit"}` (config
  `agents.questions`, `PUT /api/agent/settings {questions}`) is kept for older `Orbit mcp` builds. `Orbit mcp` no
  longer reads it: `ask` is always listed and questions always come to Orbithread.
- **A call on a phone** (`agent_call`, docs/NOTES.md 6): an Android phone rings for 30 s at most, with the full-screen
  call, Orbithread's own soft call tone (two quiet notes every 3 s, `res/raw/agent_call.ogg`; a priority call plays it on
  the alarm stream so Silent doesn't mute it, starting quietly and coming up over the first loops, at the user's alarm
  volume and never below 40 % of it) and two light taps of vibration with each loop. Unanswered by then, every sound and
  vibration of that call stops for good on that phone, the call screen closes, and one quiet notification stays
  ("Missed call from <agent> on <PC>" and the question: no sound, no vibration, not heads-up) that opens the question,
  which can still be answered until it expires. The ringing notification carries Android's own 30 s timeout, so the
  ring ends even when the app's process is frozen or gone. Answering, dismissing, Mute, touching the call screen,
  starting to type or tapping Speak (picking up) stop the ringing at once, and a call picked up stays on screen (it
  isn't missed; the screen is held on only while it rings); `agent_call_end` ends the call. On a phone with a secure
  lock (5.1.1) the call screen over the lock screen shows who asks and the one-line question only (the reason and
  details wait for the unlock), and an answer (a button, typed, or Speak's) or Dismiss asks Android to unlock first and
  is sent only once that succeeds; the notification is private with a public version that names only the agent
  ("<agent> is asking you something"), so Android's *sensitive content on the lock screen* setting decides, and its
  Dismiss needs an unlock too. A phone without a secure lock answers from the call screen as before. A higher `ring` of the same question
  (a second ring 10 min later, or alarm mode every 2 min at most) rings again, 30 s again; the same ring delivered
  twice never rings again. The question's own lifetime (≥ 30 min after a ring) doesn't change. The PC's island card
  and toast make no repeating sound. `agent_call` with `news: true` is news, not a question (MCP `reach_me` with only
  a `message` while the user is away): always a normal call (`priority: false`), nothing to answer.
- **How often agents may call** (docs/NOTES.md 6 has the rules): one budget for every agent, here and on agent
  machines (46), set by "How often agents may call" (`PUT /api/agent/settings {pace: "rarely"|"normal"|"often"}`,
  config `agentCalls.pace`): Rarely 1 in 15 min, 2 an hour, 6 a day; Normal 2 in 10 min, 4 an hour, 15 a day;
  Often 3 in 10 min, 8 an hour, 30 a day. A question rings at most twice (the second 10 min or more after the
  first, while the user is away), 5 times in alarm mode (every 2 min; not counted). News rings at most once every
  30 min and has its own pace. A call that may not ring is delivered without it: `POST /api/x/v1/agent/messages`
  answers 200 with `notCalled`, `nextCall` (local time: "Next call possible at 14:32 (in 7 min).") and
  `nextCallAt` (RFC 3339), and news then arrives as an alert; `POST …/{id}/call` answers 409 `{error, nextCallAt?}`.
  The MCP tools answer in one plain sentence that doesn't read as an error to retry: "Not called: call limit
  reached: Orbithread allows 4 calls an hour from all agents together. Sent as a notification instead. Next call
  possible at 14:32 (in 7 min). Wait for the answer with get_answer (id "…")." Call times are kept in
  `agent-calls.json` and survive a restart. During Do Not Disturb on this PC an alert or notification answers
  `dnd: true` and the tools say "Kept in Orbithread's Notifications: Do Not Disturb is on."
- **Clearing the inbox** (5.2): `DELETE /api/agent/messages` (perm `notify`) → `{"ok":true,"deleted":n}` deletes every
  message but the open questions. By itself Orbithread deletes a message 30 days after it came (a question: after it was
  answered), never an open question.
- **Speaking an answer** (after 5.0): `GET /api/agent/messages` lists an open question with `speech: true`, and
  `agent_call` carries `speech` (bool), when this PC can write down speech: voice runs on its OS (Windows, macOS) and
  its runtime, light model and voice detector are installed (Settings → Voice), whether or not voice commands or
  Dictation are on. A phone then sends what the user said:
  `POST /api/agent/messages/{id}/speech` (perm `notify`, like `/answer`), body raw PCM 16-bit little-endian, mono,
  16 kHz (`Content-Type: audio/L16;rate=16000;channels=1`; no `channels` = 1), at most 60 s (1,920,000 bytes).
  → `200 {text, option?}`. It is read by the best speech model already in memory, never a worse one than voice
  commands or Dictation would use: Dictation's model (`dictation.speech`) if loaded, else the voice-commands model
  (`voice.model`) if loaded, in Dictation's language, else the voice language (Hindi only for the models that read
  Hindi); otherwise the light model alone (English). A reading never waits for a big model to load; a piece the big
  model is too slow for, or hears nothing in, falls back to the light model. A model in memory is never loaded twice,
  and nothing starts listening. `option`: the answer the words name, when the question has answers, matched
  forgivingly (case, punctuation and filler words don't count; "the first one", "option two", "last", yes/no words,
  Hindi place and yes/no words, or the first words of exactly one answer). One log line per spoken answer, never the
  words: "agents: a spoken answer: whisper-turbo, hi-en, 3.2 s of sound, read in 1.4 s, named an answer". It never answers the
  question: the phone puts the text in the answer field (or highlights `option`, or the option it names) and the user sends it with
  `/answer`. Errors `{error}`: 404 no such message, or the question is closed (`this question is answered`); 413 more
  than 60 s; 415 another format; 422 `nothing heard`; 503 `speech off` (no usable speech model on this PC, e.g. Linux).
  The upload may take 60 s and the writing down 90 s. The sound and the text are never kept or logged. When the PC
  says `speech: false` or answers 503, Android uses its on-device recognizer (Android 12+,
  `SpeechRecognizer.createOnDeviceSpeechRecognizer`), never a cloud one; with neither, there is no Speak button.
  The microphone permission is asked for only at the first tap on Speak. The iPhone app doesn't use it yet.

### 40.1 A call read aloud (Android)

Once a call is answered, the phone reads its question aloud. Answered means *Answer* on the call's notification or
*Answer and listen* on the call screen: a call that only rings, or that was silenced (a touch, Mute, a volume key),
is never read. Nothing of it goes over the network and no PC takes part.

- **What is read:** who asks, the question, its details (at most 700 characters; then "The rest is on the screen") and
  its answers, taken from the call as the screen shows it. On a phone locked with a PIN, pattern or password that is
  the question and its answers; the details wait for the unlock. Commands, code and tables are named, not read.
- **Whose voice:** Android's text-to-speech, only with an installed voice that doesn't need the internet
  (`Voice.isNetworkConnectionRequired` false): Hindi for text in Devanagari, else the phone's language, else English.
  With only online voices nothing is read, and the screen says why.
- **Where:** a connected headset, else the earpiece; *Speaker* switches. Without either, nothing is read until
  *Speaker* is tapped. The speech is made into sound files in the app's cache, which the app plays itself and deletes.
  It isn't read during a phone call, and stops when another call or app takes the sound, when the user speaks, types,
  answers or declines, and when the screen is left.
- **"Yes, send":** an answer that was spoken shows on the screen; the microphone then listens up to 6 more seconds and
  a clear "yes, send" ("yes, send it", "haan bhejo"), said alone, sends it. Any other words send nothing and change
  nothing; a tap sends as before. On a locked phone the answer still goes out only after the unlock.
- **`approve`** (bool, on `agent_call`): an answer lets something run (an agent's tool prompt: a command, a file edit;
  or a coding-mode question that acts on a process). Only a tap sends that answer, never "yes, send". A call from an
  older PC counts as one when it has a `command` or an answer such as "Allow".
- Settings → AI agents → **Read questions aloud** (on this phone, on by default) turns the reading and "yes, send" off.
- A live call (71) has its own screen and rules: what is said goes out at a pause, without "yes, send", and never approves anything.

## 41. Images in clipboard sync (v4.9)

Copy an image on one device, paste it on the others. Images use the `clipboard` Msg of 15 with a reference instead
of text; the bytes never ride in the JSON relay (no base64 in phone inboxes or forwarded messages). They travel the
way shared files do (10, 27.3): staged in an agent's uploads and fetched with `GET /api/files/{fileId}`.

```jsonc
// clipboard, one Msg per recipient (never "*": see Who may fetch)
{"text":"","auto":true,"hash":"px:<64 hex>",
 "image":{"fileId":"9f…","via":"<agent id holding it>","size":123456,"sha256":"<hex of the PNG>","width":1920,"height":1080}}
```

- **Format**: always PNG with 8 bits a channel, ≤ **8 MB**, ≤ **16 megapixels** decoded (≤ 64 MB of RGBA; at most
  2 fetches at once on a PC). A bigger PNG is halved (area average, best compression) up to 3 times until it fits,
  else not sent; over 16 MP or 16-bit it is not sent (logged; a phone re-encodes a 16-bit PNG as 8-bit). `hash` is the
  **pixel key** (the 31.1 dedupe key: SHA-256 over width and height as big-endian uint32, then each pixel's R, G, B
  row by row, alpha ignored), prefixed `px:`. It shares the last-clip slot of 15 with text hashes.
- **What is sent**: a clip with text never sends its image (text wins: a spreadsheet's cells come with a picture of
  them). Private clips (15, 19.6 markers) are never read. Windows: the registered "PNG" format, else CF_DIBV5 /
  CF_DIB (24/32-bit). macOS: `public.png`, else `public.tiff` converted with NSBitmapImageRep. Linux: `image/png`
  through wl-paste / xclip (xsel can't; a clip marked `x-kde-passwordManagerHint` = secret is skipped).
- **Sender (PC)**: on a local change (the listener and debounce of 15) with no text: decode, compute the key, skip it
  when it is the last clip received or sent (echo), else stage the PNG as `files/<id>-Clipboard.png` (the 19.6 total
  quota, like 27.3), send the Msg with `via` = this agent, and delete the staged copy after **15 min** (the 2 h
  janitor otherwise).
- **Who may fetch**: the recipients of an image clip are the paired phones and PCs whose `clipboard` permission on
  the sending PC is **allow** (for `*`, automatic or sent on purpose; a device picked by hand gets it as picked).
  Each gets its own Msg (`to` = its id, so PCs never forward it elsewhere), and `GET /api/files/{fileId}` of that
  staged file answers 404 to every other device — a device with `files` allowed but `clipboard` denied included —
  and to everyone once the 15 min are over. Nobody allowed → nothing is staged (a manual send answers an error).
- **iPhone**: only while Clipboard sync is on and the app is in front. The iPhone reports `clipImages:true`
  with `POST /api/report` to opt in. An absent or false flag leaves it text only. iOS asks before reading
  a copy from another app. Text wins. With an image alone the iPhone makes a bounded PNG, uploads as below,
  then posts `clipboard` with `auto:true` to `*` through the same PC. It omits the optional pixel hash and
  uses the PNG digest and pasteboard change count for local echo suppression. An incoming reference from
  a paired PC must name it as `via`. The app checks size, SHA-256 and PNG dimensions before copying locally
  for 15 minutes. A newer copy wins over an unfinished download.
- **Sender (Android)**: never automatic. The Quick Settings tile, the notification / Messages "Clipboard" buttons and
  the app shortcut send the image when the clip's first item is a `content://` URI with an `image/*` type and no
  text; the share sheet offers **Copy to clipboards** for a single shared image. The phone converts it to PNG
  (sampled down to 16 MP, halved until ≤ 8 MB), uploads it with `POST /api/files` (`X-Orbit-Name: Clipboard.png`) to
  one PC, then posts the Msg (`auto` absent, `sha256` set) to **that same PC**, `via` = it. That PC accepts a `via`
  of itself only for an upload the sender itself made there (it remembers who uploaded what for the 2 h), and
  makes the upload an image clip as above: downloadable for 15 min by its own recipients other than the phone.
- **Receiver (PC)**: the 15 / 19 rules apply unchanged: `auto` only with *Clipboard sync* on, only from paired
  devices whose `clipboard` permission is allow (ask prompts only for clips sent on purpose). In addition `sha256`
  is required, and `via` must be the sender, the PC that relayed the message (`relayedBy`), or this PC holding the
  sender's own upload; anything else is refused (never another device's upload or a clip this PC staged). A clip whose
  `hash` is already the last one is not fetched. The fetch runs in the background (2 min limit; `via`'s
  `GET /api/files/{fileId}` with this PC's token — so the receiving PC also needs `files` there, which every trust
  level that allows `clipboard` gives), the size and SHA-256 must match and the bytes must decode as PNG within the
  limits. A newer clip (text or image) received or copied meanwhile wins: the late image is dropped. Applied as
  CF_DIB + "PNG" (Windows), `public.png` (macOS), `image/png` (Linux, needs xclip or wl-clipboard). Its key is
  remembered first, so the listener doesn't send it back. Sent on purpose → a quiet toast "Image copied to the
  clipboard · W × H" naming the sender.
- **Receiver (phone)**: `auto` only from a paired PC, with *Clipboard sync* on, and **not on a metered network**
  (`ConnectivityManager.isActiveNetworkMetered`); relayed clips sent on purpose follow the phone's own trust
  (PHONE-LINK; ask → "put an image on your clipboard"). `via` must be a paired PC. Fetched like 31.1's files, checked
  (size, SHA-256, PNG signature, ≤ 16 MP), written as the only file in `cache/clipimg/Clipboard-<ms>.png` (deleted
  after 15 min, when the next one comes, and on app start) and put on
  the clipboard as `ClipData(ClipDescription("Orbithread", ["image/png"]), Item(content://<app>.files/clipimg/…))` from the
  app's FileProvider (Android 14+: `EXTRA_IS_REMOTE_DEVICE`). Sent on purpose → a quiet notification "Image from
  <device>" with a small preview (private on the lock screen, gone after 60 s) and a Messages entry.
- **Linux polling** (no `wl-paste --watch`): with an image and no text on the clipboard, the 1 s poll tells one image
  from the next by the X selection's `TIMESTAMP` when offered, else by reading the image (≤ 16 MB) again only when
  the offered types change or every 5 s.
- **Older versions** ignore it: their receivers drop a `clipboard` Msg with empty text.
- **Manual sends from a PC**: `POST /api/clipboard`, the tray's *Send clipboard to* and Ctrl+K send the image when the
  clipboard has no text (answer `"message":"Image sent"`).
- **Setting**: PC config `clipImagesOff` (default false = images on), changed with `PUT /api/clips/settings
  {"images":bool}`; `GET /api/clips` adds `"images":bool,"imageMax":10`. Off: images are neither sent, applied nor
  kept in the history, and turning it off forgets the image clips already kept. Phones follow *Clipboard sync*.
- **History (27.1)**: image clips are items with `"kind":"image","text":"","thumb":"data:image/png;base64,…"` (≤ 160 px
  a side, ≤ 64 KB), `"w","h","key"` and `size` = PNG bytes; equal pixel keys are one clip; `q` matches "image",
  "picture", "screenshot" and the device name. The PNG is kept beside the list in `clips/<id>.bin` (next to
  `clips.bin`, sealed with the same `ProtectSecret`; memory only where the list is). At most **10** image clips and
  **40 MB** of them together, pinned ones included: pinning an image past that is `409` "pinned images are limited
  to 10 and 40 MB together: unpin one first"; the oldest unpinned images go first. `POST /api/clips/{id}/copy`
  puts the image back on the clipboard (not synced again), `…/send` sends it as above. Deleting, clearing or turning the
  history off deletes the files.

## 42. Agent hooks, permission approvals and live sessions (v4.9)

AI agents reach Orbithread without MCP through their own hooks: `Orbit hook` (the same binary, like `Orbit mcp`) runs as a
Claude Code command hook, a Codex, Gemini CLI, Cursor or GitHub Copilot CLI command hook, from Orbithread's opencode
plugin (42.5), or as Codex's older `notify` program. It uses the token of Orbithread's MCP connection (section 40:
`mcp.json`, the same Allow, Revoke and guard on `/api/x/v1`) and talks to Orbithread over `127.0.0.1` like the MCP server
(with `--remote <pc>`, to that PC over Tailscale with an agent machine's token, section 46),
so it works the same from WSL calling the Windows `Orbit.exe`. Code:
`agent/cmd/orbit/hook.go`, `hook_agents.go`, `hook_install.go`, `hook_opencode.go`, `mcp_session.go`;
`agent/internal/server/agenthook.go`.

### 42.1 `POST /api/x/v1/agent/hook` (Bearer token, section 40)

Body `{event, agent, session, project?, source?: hook|mcp, kind?, text?, silent?, tool?, summary?, detail?,
note?, complete?, cut?, rules?, wait?}` (≤ 64 KB; 120 events a minute). `session` is the agent's own session id (opaque,
≤ 100 characters); Orbithread keys it as `orbit-mcp:<session>`. `project` is the agent's working folder; only its
last element is kept. `agent` is the name messages carry (muting goes by it; default "Orbithread MCP").

| event | session state | shown |
|---|---|---|
| `start` | `idle` (Ready) | nothing |
| `prompt` (`text`: what the user asked, one line), `working` | `working`; a prompt with text adds a step (42.4) | nothing |
| `tool_done` (`tool`, `summary`) | `working`; adds a step (42.4) | nothing; closes the session's open question about that tool (it ran: answered in the terminal) |
| `permission` | `needs` (detail `<tool>: <summary>`) | a question (42.2) |
| `needs` | `needs` (detail = `text`) | a status "Needs you: …", except `kind: idle` (Claude's 60 s idle reminder: the "finished" status already went out) and `kind: permission` within 10 min of a permission question of the same session (Orbithread asked already) |
| `stop` | `done` (detail = the first line of `text`, Markdown marks dropped) | a status "Finished: …", not again when the session was already `done` less than 30 s ago with the same detail (Codex's `notify` and its Stop hook both report a turn); a stop whose detail starts with "Stopped" (an error or abort) always shows |
| `end` | removed | nothing |

`silent: true` updates the list only. Any event but `needs`, `working` and `tool_done` first closes the session's
permission questions that are still open (the agent went on, or asks again: one open question per session).

**Status** (`needs`, `stop`): Orbithread decides where, using presence (docs/PRESENCE.md; one answer serves the events
of 30 s while the PC is idle): at this PC an island card for 10 s (`agent-session:<id>`, title `<agent> · <folder>`);
else an `alert` (`<agent>: <agent> · <folder>`, kind `app`) to every paired phone and to the computer in use, if any
(a toast here instead when that is this one; not during Do Not Disturb, 25.3). In quiet hours, a pause, gaming mode or for a muted agent
(docs/NOTES.md 6) nothing is shown; the list still updates.

Answer: `{session: AgentSession | absent after end, shown: island|devices|none, quiet?, until?, message?: AgentMsg}`.
400 for an unknown event, no session, or `permission` without `tool`.

### 42.2 Permission requests

`event: permission` with `tool` (shown name: `Bash`, `github/create_issue`), `summary` (one line: the command, the
file relative to the project; line breaks show as `⏎ +N more lines`, a cut as `… (+K characters)`), `detail` (the
input as plain text, ≤ 3000 characters), `note` (the agent's description), `complete` (summary is the whole input,
exactly), `cut` (characters left out of detail), `rules` (what "Allow for this session" adds, e.g. `Bash(npm run:*)`)
and `wait` (seconds, a cap). Allow applies to the whole input, so nothing may hide in a cut:

- **complete** (a one-line command or a path that fits): Allow, Deny, Terminal on the island card.
- **review** (`review: true`: several lines, cut on the card, an edit's content, a title over 90 characters, which
  then names the tool only): the card has **Review** (opens the full page that shows all of it), Deny, Terminal.
  Allow is on the full page (dashboard, phone's Answer screen) under the whole input.
- **cut** (`cut > 0`, or detail over 12 KB): options are only Deny and Ask in terminal; the body says how much isn't
  shown.

Orbithread stores a **question** (docs/NOTES.md 6) from `agent` with `tool`, `session` and `review` set:

- title `Allow <tool>: <summary>?`; body: "<agent> in <folder> wants to use **<tool>**." and `detail` in a fenced
  code block whose fence is longer than any run of backticks in it (agent text never becomes Markdown; names are
  backslash-escaped);
- options `Allow once`, `Deny`, `Allow for this session` (only with `rules`, which the body lists in a code block),
  `Ask in terminal`; no text answer;
- at most 8 permission questions open at once (not counting hushed ones): more answer 409 and the agent asks in its
  terminal;
- at this PC (presence) it shows here only and stays open **90 s**; away or at another computer it goes to the
  phones and the computer in use (the inbox `alert`, so the phone's notification has Answer) and stays open **10 min**; `wait` lowers that (at least 15 s);
- island card: `<agent> · permission`, the tool and summary, **Allow** (or **Review**), **Deny**, **Terminal**
  (answers `Ask in terminal`); × answers `Ask in terminal` too; the toast shows the full page with every option;
- hushed (quiet time, gaming mode, muted agent) or `agents.finishedOnly` (Settings → AI agents → *Notify me about
  agents* → *Only when finished*): stored with `quiet`, shown nowhere; the hook gives up at once. With `finishedOnly` a
  `needs` status isn't shown either; `stop` is.

**Its hook gone.** Orbithread watches the hook's long polls (`GET /api/x/v1/agent/messages/{id}?wait=…` by the caller
that posted it). When no poll is waiting and none came for 10 s (the hook was stopped, killed by the agent's timeout,
or lost Orbithread), the question is closed as `expired` like a question the agent took back: card gone, phones quiet, an
answer is refused. The dashboard shows a closed permission request as "In the terminal". Hushed questions aren't
watched (the hook gives up at once).

Phones never ring for a permission request. Answering any device (inbox, island, phone) moves the session back to
`working` (not for `Ask in terminal`).

`POST /api/x/v1/agent/messages/{id}/close` (Bearer token) → AgentMsg: Orbithread's MCP connection ends an open question
it posted (`expired`, the island card goes, phones stop ringing). A message posted another way: 404 as for GET.

AgentMsg gains `session` and `tool` (permission requests only).

### 42.3 `Orbit hook` (Claude Code, Codex's notify)

`Orbit hook [--wait S]` reads one Claude Code hook event from stdin (≤ 4 MB) and maps it:
`SessionStart` → start; `UserPromptSubmit` → prompt (`text`: the prompt on one line, ≤ 120 characters);
`PostToolUse`, `PostToolUseFailure` → tool_done (`summary`: the step's line, 42.4);
`PreToolUse`, `SubagentStart`, `SubagentStop` → working (not installed by default); `PermissionRequest` → permission
(`AskUserQuestion` and `ExitPlanMode` → needs: they're answered in the terminal only);
`Notification` → needs (`permission_prompt` → kind permission, `idle_prompt` → idle, `elicitation_dialog`,
`elicitation_url_dialog`, `agent_needs_input` → input; other types are ignored); `Stop` → stop (`working` while
`stop_hook_active`); `StopFailure` → stop "Stopped: <error>"; `SessionEnd` → end. Agent name "Claude Code".

For `PermissionRequest` it posts, long-polls `GET /api/x/v1/agent/messages/{id}?wait=25` until the question is
answered or expires (+3 s), and prints Claude Code's decision on stdout:

```json
{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}
{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow","updatedPermissions":[{"type":"addRules","rules":[…],"behavior":"allow","destination":"session"}]}}}
{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"The user denied this in Orbithread (on Pixel). …"}}}
```

"Allow for this session" passes on only Claude Code's own `permission_suggestions` of type `addRules` with
behavior `allow`, with `destination` set to `session` (kept in memory until the session ends; Orbithread never writes
rules to a settings file and never makes up a rule). **No decision** (nothing on stdout, exit 0, so Claude asks in
its terminal as usual) when: `Ask in terminal`, dismissed, expired, hushed, Orbithread not running or too old, not
connected yet, any error, or the hook is stopped (it closes its question first). Orbithread never allows by itself.
`--wait` caps the time a request stays open.

The hook always exits 0, also after an internal error (no decision); logs go to stderr. It reads the event field by
field: a field of an unexpected type is logged and left empty. Only `stop` and `needs` may start the connect flow (section 40) when
there is no token yet (they run as async hooks); the others, and permission requests, never wait for an approval.

In a live call (71) the synchronous `PostToolUse` hook also prints what the user said, as context for the agent, and the
`Stop` hook that waits in the background (`--wake`, docs/NOTES.md 6.2) wakes Claude Code with it (exit code 2).

Run by Cursor (`CURSOR_VERSION` set: Cursor runs `~/.claude/settings.json` hooks too, its "third-party hooks", on
by default), it reads the event as Cursor's (42.5) and names the agent "Cursor"; when Orbithread's own Cursor hooks are in
`~/.cursor/hooks.json` it does nothing (they tell Orbithread already).

A tool input that isn't the shape its tool has (a Bash `command` that isn't text, input that isn't an object) is
shown whole as `detail`, never as an empty request, and is not `complete`.

`Orbit hook codex <json>`: Codex's `notify` JSON (`type: agent-turn-complete`, `thread-id`, `cwd`,
`last-assistant-message`) → stop for agent "Codex", session = thread id.

**Install.** `Orbit hook install claude` prints the hooks block; `--write` merges it into `~/.claude/settings.json`
(`--settings FILE` for another; `--exe PATH` for the program as the agent runs it, e.g. `/mnt/c/…/Orbit.exe` from
WSL). Events: `SessionStart`, `UserPromptSubmit`, `PostToolUse`, `PostToolUseFailure`, `Notification`, `Stop` (async,
timeout 30), `PermissionRequest` (timeout 660), `SessionEnd` (timeout 5). A settings file that is a symlink is
written through (the link stays). Under WSL (a Linux build in WSL, or `Orbit.exe` started from a WSL folder)
`--write` needs `--settings`: there are two settings files (Claude Code in WSL: `~/.claude/settings.json` there;
on Windows: `%USERPROFILE%\.claude\settings.json`) and the message says how to name each. Command: the program (double-quoted when it has spaces or `\`) + ` hook`.
Orbithread's own entries are recognised by the command: it starts with the program (`orbit` or `Orbit.exe`, any folder,
the whole path optionally quoted) followed by `hook`; a command that only mentions it (`echo orbit hook`, `bash -c
'orbit hook'`) is left alone. Already
there = nothing written; a changed path or timeout is updated in place; duplicates of Orbithread's entry go; anything
else (other hooks, settings, key order) stays. Before writing, the file is copied to
`settings.json.orbit-backup-<yyyymmdd-hhmmss>` (never over an earlier backup); the file keeps its mode. Just before
it is replaced, the file is read again: when it changed meanwhile (the agent saved its settings), nothing is written
and the message says to run the command again. Invalid
JSON, or `hooks` / an event that isn't the expected type: refused, nothing changed. `Orbit hook uninstall claude
--write` takes Orbithread's entries out (and groups and events left empty by that). `Orbit hook install codex --notify`
prints `notify = ['<exe>', 'hook', 'codex']` for `~/.codex/config.toml` (never written); without `--notify` it installs
Codex's hooks (42.5).

### 42.4 Live sessions

Orbithread keeps the sessions in memory (not on disk, not synced): at most 40; a `done` or `idle` session goes after 2 h,
any session after 6 h without an event. `Orbit mcp` reports its own session too (`source: mcp`, id
`mcp-<random>`, `silent`): `working` on a tool call (at most every 30 s for the same state), `needs` while `ask`,
`call_me`, `get_answer` or `reach_me` wait, `end` when stdin closes; only once connected, never asking to connect,
and not again after a 404 (older Orbithread). An MCP session is left out of the list when a hook session of the same agent
and folder is there.

`GET /api/agent/sessions` (dashboard, devices with `notify`; `steps` only for this PC's own dashboard) →
`{sessions: [AgentSession]}`, needs first, then
working, ready, done, latest first. `DELETE /api/agent/sessions/{id}` hides one (it comes back with its next event).
Live: event `agentsessions` (data: the whole list) on every change. AgentSession: `{id, agent, project, state:
idle|working|needs|done, detail?, source: hook|mcp, started, updated, steps?}`. The dashboard shows them as **Running
now** at the top of the Agent inbox. Not on the island yet.

**Steps.** The live `agentsessions` event (which reaches paired devices) carries the list without `steps`; only `GET
/api/agent/sessions` has them (the dashboard reads it again after each event). `steps` is what the session did lately, oldest first: `[{at, kind: tool|prompt, tool?, text?}]`. A
`tool_done` adds `{kind: tool, tool, text: summary}`; a `prompt` with `text` adds `{kind: prompt, text}` (shown as
"You: …"). At most 20 per session and 4 KB (the oldest go first); each line ≤ 120 characters, cleaned for display. Before a step is kept, what looks like a secret is
replaced by `***`: the value of `NAME=value` when the name has KEY, TOKEN, SECRET or PASS in it (any case),
Authorization values and `Bearer` / `Basic` tokens, an address's `user:password@`; an address's query and fragment are
dropped. Prompts too.
In memory only, with the session. The hook sends one line per tool: a command's first line (`⏎ +N more lines` when
there are more), a file relative to the project, a search pattern, an address or a query, cut to 48 characters; for
a tool it doesn't know (MCP tools, new tools) the name only. A step never holds file contents, edits or tool output;
those are kept apart from the steps, only for Claude Code and only once the user turned them on (62.3). Steps are
listed, never shown or notified, also for a muted agent or in quiet hours. The dashboard shows the last step under a
working session and all of them as a timeline (newest first) behind "N steps"; the
session's page (62) shows them on the dashboard and on Android.

### 42.5 Other agents' hooks

`Orbit hook <agent>` reads that agent's own hook event and maps it to the events of 42.1. `Orbit hook install
<agent> [--write] [--exe PATH] [--remote PC] [--settings FILE]` and `Orbit hook uninstall <agent> --write` work as
for Claude Code (42.3): printed without `--write`; a backup first, nothing written when already there, other hooks and
keys kept in their order, a changed path or timeout updated, duplicates dropped; under WSL `--settings` is required
and the message names both files. The command is `<exe> hook <agent>` (`--remote <pc>` appended). Agent names:
"Codex", "Gemini CLI", "Cursor", "Copilot CLI", "opencode" (muting goes by them).

Only Codex's permission requests are answered from Orbithread. The others give status only (start, prompt, steps, needs
you, finished): their hooks either can't decide, or run for every tool call rather than when the agent would ask you.

| agent | file | events installed | permission |
|---|---|---|---|
| Codex ([hooks](https://developers.openai.com/codex/hooks)) | `~/.codex/hooks.json` (`$CODEX_HOME`) | `SessionStart`, `UserPromptSubmit`, `PostToolUse`, `Stop` (async, 30 s), `PermissionRequest` (660 s), `SessionEnd` (3 s) | yes, as 42.3 |
| Gemini CLI ([hooks](https://geminicli.com/docs/hooks/reference/)) | `~/.gemini/settings.json` (`hooks`; matcher `*`, `name: orbit`) | `SessionStart`, `BeforeAgent`, `AfterTool`, `SessionEnd` (5000 ms), `Notification`, `AfterAgent` (15000 ms) | status only |
| Cursor ([hooks](https://cursor.com/docs/agent/hooks)) | `~/.cursor/hooks.json` (`version: 1`) | `sessionStart`, `beforeSubmitPrompt`, `postToolUse`, `postToolUseFailure`, `sessionEnd` (10 s), `stop` (20 s) | status only |
| GitHub Copilot CLI ([hooks](https://docs.github.com/en/copilot/reference/hooks-reference)) | `~/.copilot/hooks/orbit.json` (`$COPILOT_HOME`), Orbithread's own file | `sessionStart`, `userPromptSubmitted`, `postToolUse`, `postToolUseFailure`, `sessionEnd` (10 s), `notification`, `agentStop`, `errorOccurred` (30 s) | status only |
| opencode ([plugins, 1.x](https://opencode.ai/v1/docs/plugins/)) | `~/.config/opencode/plugins/orbit.js` (`$XDG_CONFIG_HOME`) | a plugin: `session.created`, `session.status`, `session.idle`, `session.error`, `session.deleted`, `permission.asked`/`permission.updated`, `chat.message`, `tool.execute.after` | status only |

**Codex.** Hooks are on by default (`[features] hooks = false` turns them off), but Codex runs a new or changed hook
only after the user trusts it in `/hooks`; install says so. The events have Claude Code's field names (`session_id`,
`cwd`, `hook_event_name`, `tool_name`, `tool_input`, `prompt`, `last_assistant_message`, `stop_hook_active`) and map
as in 42.3. `PermissionRequest` runs only when Codex is about to ask for approval; Orbithread answers with the same JSON as
for Claude Code (`hookSpecificOutput.decision.behavior` allow / deny), and no decision (nothing printed) lets Codex's
own prompt continue. "Allow for this session" is never offered: Codex's docs reserve `updatedPermissions` for
later ("fail closed today"), so the hook drops any suggestions and never prints it. `apply_patch` (the patch in `tool_input.command`) shows the files it
touches on the line and the patch as detail (review, never complete). When `~/.codex/config.toml` still runs
`Orbit hook codex` as `notify`, install says to take it out (else each turn is reported twice; 42.1 shows it once).

**Gemini CLI.** `SessionStart` → start; `BeforeAgent` → prompt; `AfterTool` → tool_done; `Notification` with
`notification_type: ToolPermission` → needs, kind permission, text from `details` ("Run <command>", "Edit <file>",
"Use <server>/<tool>"; else `message`); `AfterAgent` → stop with `prompt_response` (working while
`stop_hook_active`); `SessionEnd` → end. Gemini waits for every hook and reads stdout as JSON: the hook always prints
`{}`. `BeforeTool` could deny, but it runs for every tool call and has no "ask the user" answer, so Orbithread doesn't
install it.

**Cursor.** Session = `conversation_id` (`session_id` on sessionStart / sessionEnd), folder = `cwd` or the first of
`workspace_roots`. `sessionStart` → start; `beforeSubmitPrompt` → prompt (prints `{"continue":true}`);
`postToolUse`, `postToolUseFailure` → tool_done; `stop` → stop ("Stopped" for `status: aborted`, "Stopped: an error"
for `error`; Cursor's stop carries no last message); `sessionEnd` → end. Event names match without case, so Claude
Code's names (Cursor running Claude hooks, 42.3) work too. Cursor has no hook for "about to ask you":
`beforeShellExecution` and `preToolUse` run for every call, so approvals stay in Cursor.

**GitHub Copilot CLI.** camelCase events carry no event name, so each entry runs the program directly (`"exec":
"<exe>", "args": ["hook", "copilot", ("--remote", "<pc>",) "<event>"]`, no shell). Session = `sessionId`.
`sessionStart` → start; `userPromptSubmitted` → prompt; `postToolUse`, `postToolUseFailure` → tool_done (`toolArgs`
as an object or as JSON in a string); `notification` → needs for `permission_prompt` (kind permission) and
`elicitation_dialog` (kind input), other types ignored; `agentStop` → stop; `errorOccurred` with `recoverable: false`
→ stop "Stopped: <message>"; `sessionEnd` → end. `permissionRequest` could decide, but it runs before Copilot's own
rules and session approvals (Orbithread would ask about calls you already allowed) and its input isn't documented, so
Orbithread doesn't install it. Uninstall removes the file (a backup first) when nothing else is left in it. With Copilot's session sandbox
on, the hook runs inside it and may not reach Orbithread.

**opencode.** opencode has no hook config, only plugins. Install writes a small plugin (marked
`orbit-opencode-plugin`; Orbithread never overwrites or removes a file without the mark; uninstall keeps a backup) that starts `<exe> hook opencode`
(`node:child_process`, no shell, fire and forget) with its own JSON on stdin: `{type, sessionID, directory, tool?,
args?, text?, status?, permission?, patterns?, title?}`. `args` keeps only `command`, `description`, `filePath`,
`path`, `pattern`, `url` and `query` (≤ 2000 characters each); `text` is the prompt's text (≤ 300). Mapping:
`session.created` → start; `chat.message` → prompt; `session.status` busy → working; `tool.execute.after` →
tool_done; `permission.asked` / `permission.updated` → needs, kind permission; `session.idle` → stop;
`session.error` → stop "Stopped: an error"; `session.deleted` → end. It uses opencode 1.x's plugin API: opencode 2
runs 2.x plugins only, and 1.x's `permission.ask` plugin hook is never called, so permissions stay in opencode.

### 42.6 Back to the agent's app ("Open in T3 Code")

An agent message (40: alert, question, report; also a hook's permission question, 42.2) may say where the agent's
chat is, so the user can go back to it from Orbithread. Code: `cmd/orbit/hook_open.go` (agent side),
`server/agentopen.go` (PC side).

**Sent by the agent** (`Orbit hook`, every hook event; `Orbit mcp`, every `POST /api/x/v1/agent/messages` and its
session events): `open: {kind, env?, thread}`, **ids only, never a link**. Each id matches `[A-Za-z0-9:_-]{1,128}`.
Kinds Orbithread knows (the PC's own table, `openKinds`; anything else is dropped and logged, the message still goes out):

| kind | Recognised by | env | thread | Opened on the PC | `web` |
|---|---|---|---|---|---|
| `t3code` | `T3CODE_THREAD_ID` in the agent's environment | trimmed `<T3 home>/userdata/environment-id`; T3 home = `$T3CODE_HOME`, else `$HOME/.t3`, else `%USERPROFILE%\.t3` (required) | `T3CODE_THREAD_ID` (a UUID, or `thread:subagent:<hex>`) | `t3code://threads/<env>/<thread>` | `https://app.t3.codes/threads/<env>/<thread>` |
| `cursor`, `vscode` | not built yet: reserved rows of the same table | | | | |

Also sent by `Orbit mcp` on `POST /api/x/v1/notify` (40) and the checklist tool's post: those have no agent message,
so their toast button carries the checked ids (`orbit:agent-app:<kind>/<env>/<thread>`, checked again when pressed)
and their phone alert (`AlertBody.open`, like a hook session's alerts) carries `open`.

**Under WSL** the agent's `Orbit.exe` (Windows) sees Linux variables only through `WSLENV`; it needs
`T3CODE_THREAD_ID:HOME/p:WSL_DISTRO_NAME` there, added to the `WSLENV` already set (T3 Code sets
`WSLENV=T3CODE_DESKTOP_HOST_SCOPE`; never replaced). `HOME/p` arrives as `\\wsl.localhost\<distro>\home\<you>` (or
`\\wsl$\…`), and the environment id is read from `%HOME%\.t3\userdata\environment-id` over that path (HOME is tried
before `%USERPROFILE%`). Orbithread writes this itself (`cmd/orbit/hook_wsl.go`) wherever it launches `/mnt/…/Orbit.exe`:

- Hook commands (Claude Code, Codex, Gemini, Cursor…): `WSLENV="${WSLENV:+$WSLENV:}T3CODE_THREAD_ID:HOME/p:WSL_DISTRO_NAME" /mnt/c/…/Orbit.exe hook`.
  Recognised as Orbithread's with or without the prefix; running `hook install <agent> --write` again adds it to an older line.
- opencode's plugin: the spawned `Orbit.exe` gets the same `WSLENV` appended.
- Claude Code's MCP server: `hook install claude --write` (with `--exe /mnt/…/Orbit.exe`) also sets `env.WSLENV` to
  `${WSLENV:-}:T3CODE_THREAD_ID:HOME/p:WSL_DISTRO_NAME` on each `Orbit.exe mcp` server in `~/.claude.json` next to the
  settings file (user and per-project servers; one already naming `T3CODE_THREAD_ID` is left alone; an existing value
  gets the names appended; the file is backed up first). By hand:
  `claude mcp add --scope user orbit -e 'WSLENV=${WSLENV:-}:T3CODE_THREAD_ID:HOME/p:WSL_DISTRO_NAME' -- /mnt/c/…/Orbit.exe mcp`.
- Not covered: Copilot's hooks run `Orbit.exe` without a shell (no prefix possible); set `WSLENV` in the shell that starts it.

Without them no `open` is sent. The Windows Orbithread opens the link (T3 Code's desktop app runs on Windows).

**In the message JSON** (`GET /api/agent/messages`, the `agentmsg` event, the post's answer): `open: {kind, env,
thread, label, web?}`; `label` is the button's text ("Open in T3 Code"), `web` only for kinds with a hosted app
(always `https://`). A hook session keeps the last valid `open` it was sent; its permission questions carry it.

**Opening it**: `POST /api/agent/messages/{id}/open` `{}` (perm `notify`, like `/answer`: the local dashboard and
paired devices; a phone sends it to the PC whose list it read the message from, as with `/answer`) → `200 {ok: true,
locked?: true, text}`: the PC turns its screen on (as the other wake features, `platform.WakeDisplay`) and hands the
link built from its table to the system (Windows `ShellExecute`, macOS `open`, Linux `xdg-open`). A locked PC is
not unlocked: `locked: true`, `text: "Opens after you sign in"`; otherwise `text: "Opened in T3 Code"`. Errors
`{error}`: 404 no such message, 409 `this message has no app to open`, 500 the system couldn't open it, 403 no
`notify` permission. The island card (alerts, and questions with at most one answer button: it holds 3), the toast
(button, `orbit:agent-open:<id>`), a hook session's island status card and the dashboard (full page and inbox) offer
the same as a button labelled `label`.

`POST /api/agent/open` `{kind, env, thread}` (perm `notify`) opens a reference without a message (a notify or
checklist alert on a phone): checked against the table as above, same answer; 400 for an unknown kind or a bad id.

## 43. Better file transfers: resume, folders, 8 GB, offline queue (v4.9)

Files still travel as in 10: the sender puts the file on one agent, a `share` Msg names it (`fileId` + `via`), the
receiver fetches `GET /api/files/{fileId}` from `via`. 4.9 makes every step survive a dropped connection, a switch
between Tailscale and the home network, and a restart of Orbithread, adds folders and a queue for offline devices, and
raises the limit to **8 GB per file**. Every part falls back to the old behaviour with an older device.

New `share` body fields (all optional; older devices ignore them): `sha256` (the whole file's SHA-256, lowercase
hex, when the sender knows it) and, for a file of a folder send, `folder` (the folder's name), `rel` (the file's
`/`-separated path inside it, name included), `batch` (16 hex, one per folder send), `count` (files in the send)
and `total` (its bytes in all). `FileInfo` gains `sha256`.

**Who may fetch.** `GET /api/files/{id}` and `/sha256` answer (else 404) only the devices a file was shared with,
the device that uploaded it and the user at this PC, recorded in `files/.<id>.acl` `{"owner","to":[…]}`: sends from
this PC record their target; an upload names its recipient (`X-Orbit-To` on `POST /api/files`, `to` in
`POST /api/uploads`; `*` = all); a `share` Msg passing through this PC from the uploader adds its target. An upload
from an app older than 4.9 that names no one stays open to devices with the files permission until such a share.

### 43.1 Resumable uploads (sender → its agent)

Permission `files` (like `POST /api/files`); an upload belongs to the device that opened it (others get 404).
- `POST /api/uploads` `{"name","size","to"?}` → `{"uploadId":"<16 hex>","offset":0,"size"}`. The whole size must fit now
  (19.6 quotas, ≥ 2 GB left free: 429 / 507), ≤ 8 GB (413). At most 16 unfinished uploads per device (429).
- `PUT /api/uploads/{id}?offset=N`, body = the file's bytes from N on (the rest, or a part) → `{"offset","size"}`.
  N must be what the agent has (409 `{"error","offset","size"}` otherwise). What arrives is kept even when the
  connection drops half way (`files/up/<id>.part`); more bytes than the size → 413. One request per upload at a time
  (409), the 19.6 rate rules apply (408 for a stalled body).
- `GET /api/uploads/{id}` → `{"uploadId","offset","size"[,"fileId"]}`: where to go on after a drop.
- `POST /api/uploads/{id}/done` `{"sha256"?}` → `FileInfo` once all bytes are there (409 before). The agent's own
  SHA-256 is compared with the sender's: a mismatch throws the upload away (422, send it again). The file becomes a
  normal upload (`files/<fileId>-<name>`, SHA-256 beside it in `files/.<fileId>.sha256`). Asking again answers the
  same `FileInfo` (a lost answer).
- `DELETE /api/uploads/{id}` throws an unfinished upload away. Uploads nobody wrote to for 24 h are deleted.
- An agent older than 4.9 answers `POST /api/uploads` with 404 / 405: the sender uses `POST /api/files`.
- As built: the dashboard sends 16 MB parts and retries (1, 2, 4 … 15 s, 8 times) from the offset `GET` reports; the
  phone sends the rest in one request, retries 8 times (2 s … 60 s) over whatever route works then (Tailscale or the
  home network) and computes the SHA-256 while sending (after a drop it re-reads the part the PC already has).

### 43.2 Resumable downloads (receiver ← `via`)

- `GET /api/files/{fileId}` answers `Range: bytes=N-` with 206 (any agent: it uses `http.ServeContent`); 4.9 adds
  `X-Orbit-SHA256`. `GET /api/files/{fileId}/sha256` → `{"sha256"}` computes it when not known yet (a file sent by
  reference) and remembers it; 404 from an older agent.
- **Files sent by reference.** A file this PC sends from its own disk (`Orbit send`, Explorer's *Send to*, the
  island, the queue) is announced without a copy: `files/<fileId>.ref` = `{"path","name","size","mod","sha256"?}`.
  `GET` serves the original while its size, modification time and identity (device + inode; on Windows volume serial
  + file index, `"fid"`) are unchanged, else **410** ("the file changed or was removed on the sending PC"). A
  folder's members are checked with `Lstat`: a link is refused, and the file opened must be the one the walk saw. The path never leaves the PC. References go after 24 h like uploads.
- **PC receiver** (`incoming.go`): the bytes go to `files/in/<job>.part` (job = first 16 hex of
  SHA-256(`via` + NUL + `fileId`), so the same share again is the same transfer) with `files/in/<job>.json` beside
  them. After a drop: `Range: bytes=<have>-`; a 200 instead of 206 starts over. Never more than the announced size
  (the rest is refused). Three quick tries (2 s, 10 s apart), then it goes on in the background every 30 s … 10 min
  while `via` is online, for up to 24 h after it started, also after a restart of Orbithread. 404, 410, 401/403 and a full
  disk end it at once. When all bytes are there the SHA-256 is checked (from the share, the header, or
  `/sha256`; none known = an older sender, not checked); a mismatch fetches it once more, twice = given up. Then the
  file moves into `Downloads\Orbit` through an `os.Root` on that folder: the name is reserved inside it with
  `O_EXCL`, and after the rename the file must be that entry of the root; across volumes it is copied into the
  reserved handle and the part is deleted only when the copy is whole. Then the Mark of the Web; a drive that can't
  hold it (FAT32, exFAT, some network shares) keeps the file without it (logged). The user hears "File" — or
  "Couldn't receive a file" — once at the end, never about pauses. **Cancel** is final: the running try stops, and
  nothing is retried, paused, written back (`<job>.json`) or placed for it after that. Job, folder and queue files
  are written through a synced temp file. The `files` permission is checked on each try ("ask" asks only the
  first time, once per folder send).
- **Phone receiver**: the same, into the app's private `files/incoming/<hash>.part` (kept 24 h). Up to 8 tries
  (2 s … 60 s apart); then "Couldn't receive" with **Retry**, which goes on from the bytes that arrived. Needs room
  for the rest plus a copy plus 256 MB. The progress notification has **Cancel** (stops it, deletes the part). The
  > 25 MB "Save" rule (FEATURES) is unchanged; Save goes on from a part too. A folder send of more than 50 files or
  200 MB waits for **one** Save for the whole folder (its files wait with it, in `files/incoming/folders.json`, for a
  day), and must fit as a whole (twice its size plus 256 MB free); smaller folders go file by file.
- **iPhone** (5.0, only while the app or its share sheet is open): sends into an upload on the PC it sends to
  (`to` = `via` = that PC) in parts of 256 KB to 16 MB, each sized for about 5 s, going on from the offset `GET`
  reports (8 tries, 2 s … 60 s); the SHA-256 goes with `/done` and the `share` Msg. Receives like the phone above
  into the app's private `incoming/<via>-<fileId>.part` (kept 24 h), in ranges of the same sizes, then saves into
  Files › On My iPhone › Orbithread (a folder send in its own folder). iOS stops a transfer about 30 s after the app
  leaves the screen. **Retry** continues from the bytes that arrived. When the PC sees an inactive iPhone
  without a push route, it keeps new sends in the offline queue until the next inbox read. If the PC explicitly
  denies Files for that pairing, `POST /api/transfers/send` returns HTTP 409 before offering the file.

### 43.3 Folders

A folder goes as one `share` `file` Msg per file inside it, each with `folder`, `rel`, `batch`, `count`. An older
receiver saves the files side by side in `Downloads/Orbit`; a 4.9 receiver rebuilds the tree in
`Downloads/Orbit/<folder>` (" (1)" when that folder exists already; one folder per `batch`, remembered 48 h in
`files/in/folders.json`). We chose a manifest of files over a zip: each file resumes on its own, nothing is unpacked,
and there is no zip-slip or zip bomb to guard against.
- **Sender** (PC): links, junctions and special files are left out; at most 10,000 files, 16 GB and 32 levels per
  folder; empty folders don't travel; a backslash in a name (macOS, Linux) is sent as `_`. The dashboard sends what a dropped or picked folder holds (`webkitdirectory`;
  dot-folders like `.git` are skipped). Messages for a phone are paced: they wait while the phone's inbox on this PC
  holds 100 messages (its inbox keeps 200).
- **Receiver** checks every `rel` before writing: no empty, `.` or `..` parts, no `\`, NUL, drive or absolute paths,
  ≤ 32 levels, ≤ 1 KB; each folder name is cleaned like a file name (19.6) and the file name with `.download` rules.
  Each level is created with `Root.Mkdir` inside an `os.Root` on `Downloads/Orbit` and must be a plain folder (a link or
  junction stops the save). A send may bring no more files than its `count` (≤ 10,000) and no more than 16 GB; files
  past that are refused before they are fetched, and an empty file counts as one byte against the 19.6 quota. A file
  whose path is refused is not saved anywhere else (PC and phone alike). One notification when all `count` files
  are there ("Folder · <name> · N files", opens the folder); the phone shows one notification per folder, counting up.

### 43.4 Offline queue (PC sender)

Sending to a paired device that is offline (registry `online` false) queues the send in `files/queue/queue.json`:
files and folders on this PC by their **path** (nothing is copied; references are made when it goes, so later edits
are what is sent), the dashboard's uploads by `fileId` (kept past their 24 h while queued). Every 10 s the agent sends
what waits for devices that are back: agents get the `share` Msgs straight (`POST /api/msg`, a failure keeps them
queued), phones through their inbox. An unreadable `queue.json` is kept as `queue.json.bad` and the user is told.
At most 100 queued sends; a send waits up to 7 days, then "Not sent: <device>
didn't come back within 7 days". Survives restarts. The phone has no queue: a send to an offline PC fails as before.

### 43.5 Progress and cancel (dashboard, local only)

- `GET /api/transfers` → `{"incoming":[{id,dir:"in",from,fromId,name,folder?,size,done,state:"receiving"|"paused",
  error?,next?}],"queue":[{id,to,toName,name,count,size,created,sending}],"outgoing":[{id,to,name,size,done,active}]}`.
  `outgoing` = files other devices are fetching from here now (and for 2 min after).
- `DELETE /api/transfers/{id}`: an incoming job → stopped for good, its part deleted; a queued send → removed (and the
  dashboard uploads no other queued send needs and no device was sent yet); a file id being fetched → the file (or its reference) is removed, so receivers
  stop with 404.
- `POST /api/transfers/send` `{"to","folder"?,"files":[{"fileId","rel"?}]}` → `{"sent":n}` or `{"queued":true}`:
  the dashboard's uploads to a device (`folder` + `rel` = a folder send), now or queued.
- The dashboard's Home shows a **Transfers** card while anything moves or waits (polled every 2 s while busy, 15 s
  otherwise); the phone shows progress in its notification.

## 44. iPhone push through a relay (v4.9, preview, off by default)

iOS suspends the iPhone app, so it can't long-poll `/api/inbox` (PROTOCOL 11) the way Android does. To reach it,
a PC sends an end-to-end encrypted push through **orbit-relay**, a small server that hands it to Apple's push
service (APNs). Decision record and phases: [spikes/IOS-PUSH.md](spikes/IOS-PUSH.md). Code: `agent/cmd/orbit-relay`
(relay), `agent/internal/pushrelay` (format, signatures, client), `agent/internal/server/iospush.go` (PC side).
Nothing here changes Android phones.

### 44.1 Who knows what

| | Relay | PC | iPhone |
|---|---|---|---|
| APNs device / PushKit / Live Activity tokens | yes | **never** | yes |
| Pair address `to` and pair public key | yes | yes | yes |
| Pair signing key (Ed25519 seed) | no | yes (protected like `outToken`) | yes |
| Phone box key (X25519 private) | no | no (public half only) | yes (keychain group shared with the extension) |
| What a push says, which PC sent it, the user's name | no | yes | yes |

### 44.2 Relay API (JSON over HTTPS)

Every request except `/v1/health` is signed (44.3). Errors are `{"error": "..."}`.

- `GET /v1/health` → `{ok, topic, version: 1}`.
- `PUT /v1/devices` `{key, env, token, voipToken?, activityToken?}` signed with `key`'s private half → `{to}`.
  `key`: base64url Ed25519 public key of the pair. `env`: `production` | `sandbox` (debug builds). Tokens: hex.
  Re-registering (a new token, a PushKit token added) replaces the record. One APNs token keeps at most 8 pairs:
  a 9th pushes out the least recently used one (the answer is the same, so nobody learns the phone's other
  pairs). 400 bad fields, 401 bad signature, a replay or a request signed before the relay started, 429 (per
  client address 10 registrations then 1 per 2 min; per APNs token 4 new pairs then 1 per 15 min), 503 the relay
  is full.
- `DELETE /v1/devices/{to}` signed with that pair's key → `{ok}`; 404 unknown.
- `POST /v1/push` `{to, kind, priority?, ciphertext, collapse?, ttl?}` signed with the pair's key →
  `{sent: alert|voip|liveactivity, id}`.
  - `kind`: `alert` (a visible notification, `mutable-content: 1`, placeholder text "Orbithread / New message" that the
    Notification Service Extension replaces; `high` priority adds `interruption-level: time-sensitive`), `call`
    (a PushKit VoIP push, topic `<bundle>.voip`, priority 10, expiration 0; the app must report it to CallKit; a
    phone without a PushKit token gets a time-sensitive alert instead, `sent: "alert"`), `update` (a Live
    Activity update, topic `<bundle>.push-type.liveactivity`, `content-state: {"o": ciphertext}`; 409 without an
    activity token).
  - `priority`: `high` (default, APNs 10) | `normal` (APNs 5). `collapse` ≤ 64 bytes (`apns-collapse-id`; Orbithread
    uses the agent message id so a later push replaces the shown one). `ttl` seconds APNs keeps trying (default
    30 min, at most 24 h; calls are now-or-never). `ciphertext` ≤ the longest box (3532 characters).
  - The APNs payload is `{"aps": {...}, "o": "<ciphertext>", "t": "<to>"}` (VoIP: `{"o", "t"}`; Live Activity:
    `content-state: {"o", "t"}`), never anything the PC wrote in plain text. `t` is the box's associated data (44.4).
  - When APNs rejects a token (`410`, `Unregistered`, `BadDeviceToken`, `ExpiredToken`) only that token goes: a
    dead PushKit token turns the call into an alert, sent at once; a dead Live Activity token → 409; a dead alert
    token forgets the pair → 410.
  - 410 the pair is unknown; 429 with `Retry-After`: per pair 20 pushes then 1 a minute, calls 3 then 1 per 10
    minutes, per APNs token (all its pairs) 40 then 1 per 30 s; 502 APNs unreachable or 5xx (retryable); 422 APNs
    refused it for another reason (final); 503 busy (retryable).
- Before any signature is checked, each client address gets 120 signed requests then 4 a second (429). Requests
  signed before the relay process started are refused (401): its replay cache lives in memory. Registrations are
  written to disk at most once a second, and on shutdown.

### 44.3 Signatures

Each (PC, iPhone) pair has its own Ed25519 key, made by the phone. `to = base64url-nopad(SHA-256(public key)[:16])`,
so only the key's holder can register, change, remove or push to an address.

```
X-Orbit-Time: <unix seconds>            (within 5 minutes of the relay's clock)
X-Orbit-Nonce: <16 random bytes, base64url-nopad>
X-Orbit-Signature: base64url-nopad(Ed25519(key, msg))
msg = "orbit-relay v1\n" METHOD "\n" PATH "\n" TIME "\n" NONCE "\n" hex(SHA-256(body))
```

The relay remembers the signatures of accepted requests for 10 minutes and refuses one it has seen (401 "replayed
request"); it keeps at most 200 000 (503 beyond).

### 44.4 Box (the encrypted payload)

HPKE (RFC 9180) base mode, suite DHKEM(X25519, HKDF-SHA256) / HKDF-SHA256 / ChaCha20-Poly1305 (ids 0x0020,
0x0001, 0x0003; CryptoKit `HPKE.Ciphersuite.Curve25519_SHA256_ChachaPoly`), `info = "orbit-push v1"`, associated
data = `kind "\n" to` (the push kind `alert` | `call` | `update`, and the pair address the relay delivered it
under, `t` in the payload), one message per HPKE context. A push relabelled or moved to another pair fails to
open.

```
ciphertext = base64url-nopad( 0x01 || enc (32 bytes) || AEAD ciphertext + 16-byte tag )
```

Plaintext at most 2600 bytes, so an alert's whole APNs payload stays under 4096 bytes. It is padded with spaces to
512, 1024 or 2600 bytes, so its length shows only a size class; JSON parsers skip the spaces (the phone may strip
them first).

### 44.5 Message (the plaintext)

JSON with short keys: `{v: 1, k: question|call|ring|link|text|file|alert|left_behind|notification, id, pc, pn, a, t, b?, cut?, o?, x?, r?, p?, e?, s, n?, f?}` = version,
kind, agent message id (for `ring|link|text|file`: the id of the Msg the PC sent, and `b` = the URL, the text or the file name), PC device id, PC name, agent, title, body (cut to fit, `cut: true`; the full text is on the
PC), options, allowText, call reason, priority call, expires (unix s), sent (unix s), ring number (calls). The
phone answers with `POST /api/agent/messages/{id}/answer` on PC `pc` over Tailscale, as today (docs/NOTES.md 6).

For a question or call, `f:true` marks a form (67). Older apps still get the first question's options and
text flag. A form-aware iPhone ignores those fields, shows no answer buttons or Reply field, and opens the
question on tap. A call omits the first question's answer choices and fallback instructions when spoken.
Absent or false keeps the ordinary question behavior.

The phone must check, before showing anything: `pc` is the PC of the pair whose address is `t` (a PC can't speak
for another); `e` hasn't passed and `s` is neither in the future (beyond a few minutes of clock skew) nor older
than a day; and it hasn't shown this (`id`, `k`, `n`) already (APNs or the relay may deliver twice).

The `apns-collapse-id` is `base64url(HMAC-SHA256(pair seed, "orbit-push collapse\n" id)[:12])`: stable per
message, so a later push replaces the shown one, but not linkable to the message id by the relay or Apple.

### 44.6 PC side

- `PUT /api/push` `{relay, key, box, kinds?}` (a paired phone with the `notify` permission, the one it needs to get agent
  messages; never a PC or this PC) → `{to, on, extraKinds:true}`. 409 "iPhone push is off" while this PC's switch is off, and
  nothing is kept. `relay`: `https://` (plain `http://` to loopback only with `ORBIT_DEV_PUSH_HTTP=1`, for relay
  development); `key`: the pair's Ed25519 seed; `box`: the phone's X25519 public key; both base64url, 32 bytes. Stored on the paired device as `push {relay, to, key, box, updated, kinds?}` in config.json,
  the key encrypted like pairing tokens (DPAPI / Keychain / the Linux key file); `GET /api/config` shows the target
  without `key`. `on` is this PC's switch. Unpairing the phone deletes it.
- `DELETE /api/push` (the phone, `notify`) → no more pushes. `GET /api/push` (this PC) → `{on, phones: [{id, name, relay,
  to, last?: {at, kind, ok, error?}}]}`.
- Switch: config `labs.iosPush` (default off), `PUT /api/config {"labs": {"iosPush": true}}`.
- When: an agent **question** that isn't hushed (quiet hours, pause, gaming, muted agent) while this PC has had no
  input for 2 minutes → `alert`; every agent **call** (`agent_call`, also when a question is escalated) → `call`.
  Collapse id as in 44.5; ttl = until the question expires (1 minute to 24 hours). Devices with `os: android`
  are never pushed to.
- Also (5.0.0): a Msg this PC itself sends to one iPhone with a push target → `alert` with `k` `ring` (Msg `ring`
  without a `target`), `link` / `text` (Msg `share` kind `url` / `text`) or `file` (Msg `share` kind `file`, not the
  files of a folder send), `e` = 30 minutes later, ttl 30 minutes, collapse id from the Msg id. For these kinds there is no push for broadcasts
  or messages from another device. The Msg still waits in the phone's inbox.
  A call
  is a priority call unless the agent or the user made it a normal one (40, docs/NOTES.md 6): `p: true` in the
  message, and the relay always sends calls as time-sensitive (or as a PushKit call), so the phone can ring through
  Focus for it.
- Optional `kinds` lists the extra pushes this iPhone wants. Missing or empty means none. A registration
  replaces the list. Older PCs ignore it and omit `extraKinds`. All three switches start off. Each accepts
  a broadcast or a message for this iPhone and requires `notify` allowed. The agent limits each kind to
  three per minute per iPhone and expires it after 10 minutes, like the Inbox.
  - `alert` for this PC's device alerts (Msg `alert` without kind `app`).
  - `notification` for Agent, job and download alerts from Orbithread on this PC (33, Msg `alert` of
    kind `app`). The receiver also accepts a non-live `notification` from the PC itself. Orbithread does
    not mirror Windows or Mac notification centers or forward another phone's notifications as these alerts.
  - `left_behind` for an active `left_behind` (32), including one received over a paired route.
    Dismissals and snoozes produce no push.
  - The relay kind is always `alert`. The box carries the kind, Msg id, PC id and times, with an empty
    title and no device name, notification text or location. The iPhone shows fixed text and reads the
    details through the Inbox. Both paths share the Msg id for deduplication. If the Inbox got there
    first or the switch changed, the extension leaves a silent placeholder. iOS can still deliver it.
- At most 8 pushes in flight; more are dropped (and recorded in `GET /api/push`). Shutdown ends them.
- Failures: two more tries 3 s and 15 s apart only when sending again can't deliver twice: the relay answered 429
  (not with a `Retry-After` over a minute) or 5xx, or the connection never opened. A timeout after the request
  went out is final. 410 drops the target until the phone registers again. The message is in the Agent inbox and the
  phone's inbox either way, and the app shows it when it next opens.

### 44.7 The phone (preview: never run against Apple's servers)

Settings → *Notifications while closed* (off by default) takes the relay's `https://` address, asks for the
notification permission, and registers as below. The box key, the address → PC map and the shown pushes live in the
keychain group the app shares with its Notification Service Extension (`ios/OrbitPush`), which exists only in a
build made with `ORBIT_IOS_PUSH=1` (`ios/project-push.yml`); the pair keys stay in the app's own keychain. A PC that
answers 409 or `on: false` is listed in Settings ("Turn on iPhone push in Orbithread on <PC>").

**Registering.** At pairing (right after `POST /api/pair`) and whenever APNs or PushKit gives it a new token, for each
paired PC: make (or reuse) the pair key, `PUT /v1/devices` on the relay, then `PUT /api/push` on the PC. On unpair:
`DELETE /api/push` on the PC and `DELETE /v1/devices/{to}` at once; what fails is tried again by the next sync (each
time the app comes to the front, at most daily unless something changed).

**Notifications.** The extension opens the box and shows the title, body and answer buttons. An option button sends
its text, Reply sends what was typed, both to `pc` after the iPhone is unlocked, over the home network (pinned key) or
Tailscale. An answer that doesn't arrive, or comes too late, says so in a notification. A tap opens the question. A
tap or an answer acts only on what the box says (5.1.1): the extension keeps the box (`o`, `t`) with the shown
notification and the app opens it again, with the same pair-PC check; for a question or a call it lets an expired one
through, so that a late answer is reported instead of vanishing. The box's `id`, `pc`, link and answer buttons are
used, the plain `id`, `pc`, `k`, `url` keys never, and a notification whose box doesn't open only opens Orbithread.
A `ring` uses the system ringtone once and `timeSensitive`.

**Calls.** Settings → *Agent calls ring like a phone call* (off by default) registers a PushKit token as `voipToken`;
turning it off registers again without one, and calls come as time-sensitive notifications with answer buttons. They
also do in a build without the `voip` background mode and when the iPhone's region is China, where Apple doesn't allow
CallKit. A VoIP push is reported to CallKit at once, always: one that doesn't open, came twice or came while
Orbithread is off shows for a moment and ends by itself. The call rings 30 s. While it rings, and while it is
answered, the app asks the PC every 3 s whether the question is still open and ends the call when it isn't. Answering
speaks the question and its options and opens the question in the app, where the answer is given (a locked iPhone has
to be unlocked first); the call ends when the question is answered, or 3 minutes after it began to ring. Declined: the
question stays open. Missed, or not let through by a Focus: a silent notification with the answer buttons. Answering
by voice isn't built.

With Orbithread open an `agent_call` rings in the app, without push. There is no Live Activity token yet.

## 45. Your phone's photos on your PCs (v4.9)

<!-- §45 phone-photos: start -->
A paired PC's dashboard shows a paired Android phone's photos and videos: a grid by day, full size, save to the PC,
delete (confirmed on the phone). The phone stays an HTTP client only (1, 29): the PC asks with a message, the phone
posts the answer to that PC. Nothing is sent unless the user at that PC opened the view and the phone shares with it.

### 45.1 PC → phone: Msg `photos_req`
Body `{"req":"<16 hex>","op":"list"|"get"|"delete","before"?,"limit"?,"filter"?,"id"?,"view"?,"ids"?}`, to one phone,
origin `local` (the dashboard session of the asking PC; forwarded by the phone's home agent like any Msg, 10), expires
from the inbox after 2 min (like `ring`). Phones and the dashboard of another PC can't send it: `POST /api/msg` with
type `photos_req` from a phone is 403.
- `list`: `filter` all | camera | screenshots | videos (default all), `limit` 1–100 (default 60), `before` = the
  previous page's `next` ("" or absent = newest).
- `get`: `id`; `view:true` = a copy a browser shows (45.3), else the original.
- `delete`: `ids` (1–100).
- Photo ids: `i<MediaStore id>` (image) or `v<id>` (video), `^[iv][0-9]{1,19}$`. Cursors: `<sort key ms>_<id>`,
  `^[0-9A-Za-z_.:-]{0,64}$` on the PC (the phone accepts only `^[0-9]{1,19}_[0-9]{1,19}$`).

### 45.2 Phone → PC
- `POST /api/phone/photos/{req}` (the phone the request went to; any other phone, an expired or used `req`: 404)
  JSON `{"items":[PhotoItem…],"next":""}` for `list`, `{"deleted":["i1",…]}` for `delete`, or a refusal of any request
  `{"error":"…","status":403|404|409|415|501|503}`. Body ≤ 8 MB.
  `PhotoItem` = `{"id","name","mime"?,"w"?,"h"?,"size"?,"taken":"RFC 3339","video"?,"durMs"?,"album"?,"thumb"?}`:
  `w`/`h` as shown (turned for orientation), `taken` = date taken, else date added, `album` = Camera | Screenshots |
  the folder's name, `thumb` = base64 JPEG (≈ 320 px, ≤ 200 KB; ≤ 6 MiB of base64 a page, a thumbnail that would cross it is left out).
- `POST /api/phone/photos/{req}/file` (a `get` only) — body = the bytes, `Content-Type` = the photo's type,
  `X-Orbit-Name` = its percent-encoded name. Streamed straight through to the dashboard (or into Downloads); the
  PC answers when it has taken them all: 200, 413 too big to show here, 410 nobody waits any more, 408 too slow
  (20 s without bytes, or < 16 KB/s after 20 s, like 29.2's screenshots).

### 45.3 This PC's dashboard (local)
- `GET /api/devices/{id}/photos?filter=&limit=&before=` → `{"items":[…],"next"}` (thumbnail bytes stay on the PC;
  `hasThumb` says one is kept). 400 bad parameters, 404 not a paired phone, 504 the phone didn't answer in 25 s,
  429 more than 8 requests waiting for that phone; a phone's refusal keeps its status (403/404/409/415/501/503,
  anything else 502) and its text.
- `GET /api/devices/{id}/photos/{mid}/thumb` → the thumbnail kept from the last page that had it (404: list again).
- `GET /api/devices/{id}/photos/{mid}[?original=1]` → the photo streamed from the phone, ≤ 256 MB (413 above).
  Without `original` the phone sends a copy a browser shows: JPEG (≤ 2048 px, decoded one at a time) for anything but JPEG / PNG / WebP /
  GIF; videos as they are. Served as its type only for image/jpeg, png, webp, gif, avif, bmp, video/mp4, webm (else
  `application/octet-stream`), `X-Content-Type-Options: nosniff`, `Content-Disposition` inline (`original=1`:
  attachment — what a tile dragged out of the dashboard downloads).
- `POST /api/devices/{id}/photos/{mid}/save` → the original saved into `Downloads\Orbit` under the phone's name
  cleaned like received files (19.6: no folders, reserved names, risky extensions get `.download`), never
  overwriting, marked as downloaded → `{"ok":true,"name","path"}`. Counted against the total file quota (19.6; no
  per-device cap: the user here asked); ≤ 512 MB.
- `POST /api/devices/{id}/photos/delete {"ids"}` → waits up to 3 min for the phone's answer →
  `{"deleted":[…]}` (only ids that were asked); 504 "Not deleted: nobody confirmed it on <phone> in time".
- `POST /api/photos/show {"name"}` → shows a saved photo in Explorer / Finder: only a plain file name of a regular
  file directly in `Downloads\Orbit` (links, folders, `..`: 404).
- The dashboard CSP gains `media-src 'self'` (videos play from the PC's own origin).

### 45.4 Phone side
- Setting **Share photos with** (Settings → PC media): Off (default) or any of the paired PCs; asks for photo access
  (READ_MEDIA_IMAGES + READ_MEDIA_VIDEO on 13+, READ_EXTERNAL_STORAGE below; videos are optional). Unpairing a PC
  drops it from the list; a newly paired PC is never added by itself.
- The phone answers only a `photos_req` from a paired PC, addressed to it, with origin `local` and not relayed
  (`relayedBy` empty or the sender); otherwise, or when the PC isn't listed or access is missing, it posts a refusal:
  403 "Only someone at <PC> can browse <phone>'s photos" / "<phone> doesn't share its photos with <PC>…", 409 "Orbithread
  on <phone> needs photo access…". At most 3 requests are read at once.
- Pages: MediaStore's Files collection, `media_type` image or video, sorted by `COALESCE(datetaken, date_added*1000)`
  then `_id`, newest first (a MediaStore that refuses the expression: `date_added` only, from then on); camera =
  `DCIM/Camera…`, screenshots = images in a `Screenshots` folder (`relative_path`, or `_data` before Android 10).
  Thumbnails: `loadThumbnail` (10+) or the MINI_KIND thumbnail.
- Delete (Android 11+; older: 501), never on a locked phone (Android's unlock comes first; cancelled → 409): a full-screen notification "<PC> wants to delete …" opens Android's own
  confirmation (`MediaStore.createTrashRequest`: the photos go to the phone's trash for 30 days). Allowed, declined
  or expired (2 min), the phone posts what is gone, or 409.

### 45.5 As built (v4.9)
- PC: `photos.go`. Requests are bound to the phone and op, single use, and live only while the dashboard request
  waits (25 s list, 30 s until a photo starts, 3 min delete). Thumbnails are kept in memory (48 MB for all phones,
  least recently used dropped) and forgotten when the phone is unpaired. Items are cleaned: invalid or repeated ids
  dropped, names cleaned (19.6), types other than image/* or video/* dropped, a thumbnail that isn't PNG / JPEG / WebP
  by its bytes dropped. Not in demo mode.
- Dashboard: the **Photos** button on a paired phone's device view opens the sheet `photos` (Ctrl+K intents
  `sheet:photos:<id>`): filter chips All / Camera / Screenshots / Videos, days, the next page when the end scrolls
  into view; the lightbox (← / →, Esc) shows a blurred thumbnail until the full photo arrives; Save to PC, Show in
  folder, Delete (asks here, then on the phone). Dragging a tile out uses Chromium's `DownloadURL`.
- An iPhone's app can't answer while it is closed, so the PC reads an iPhone's photos itself (`photosphone.go`,
  `internal/iphone/afc.go`): `/DCIM` and iOS's own small pictures, through `usbmuxd` and the `com.apple.afc` service, only from a
  phone that trusts this computer (69.1). The same endpoints and items. 409 with what to do when no such phone is in reach, or
  when more than one iPhone (or iPad) is paired: nothing tells which is which. A HEIC photo is shown as a JPEG made here (`sips`
  on a Mac; elsewhere the phone's small picture). DELETE is 501.
- Not built: photo backup to a PC folder, browsing the phone's other files.
<!-- §45 phone-photos: end -->

## 46. Agents on other machines (v4.9)

AI agents on a server, cloud VM, second laptop or Raspberry Pi of the same tailnet reach the user through a PC that
runs Orbithread. That machine needs only the `orbit` binary (it runs `mcp`, `hook` and `agent-pair` headless, before any
GUI: the Linux build works without a desktop); no Orbithread app, no pairing as a device. Code: agent
`internal/server/remoteagents.go` (and `linkAuth` in `agentlink.go`), `internal/config/remoteagents.go`; CLI
`cmd/orbit/remote.go`; dashboard `components/RemoteAgents.svelte`, `lib/remoteagents.ts`.

### 46.1 Who may call

A request to an agent route of `/api/x/v1` (40) that doesn't come from this PC (loopback) is served only when all of
these hold:
- it came over Tailscale (not the home network or Bluetooth transport, 20) and the gate accepted the address (19.1):
  a node of the PC's own Tailscale user, untagged unless every tag is trusted, not shared in;
- its bearer is an **agent token** (`orba_` + 43 base64url characters) whose record is pinned to the WhoIs node it
  came from (a copied token is useless on another node);
- the route is one of: `GET /me`, `POST /notify`, `PUT|DELETE /island/{card}`, `POST /agent/messages`,
  `GET /agent/messages/{id}`, `POST /agent/messages/{id}/call`, `POST /agent/messages/{id}/close`,
  `POST /agent/hook`, `GET /presence`, and the vault routes (`/vault…`) only with the machine's **Notes** switch on.
  Never: `connect`, `agent/config`, `presence/calibrate`, and none of the device or dashboard routes: an agent token
  is not a device token (19.3) and not a session.

Refusals: 403 `forbidden` (gate, wrong transport), 401 (no or wrong token, other node; counted per address like
device tokens: 10 a minute → 429 and a security toast), 403 `not available to agents on other machines` (route),
403 `notes not granted…` (Notes off). An agent token on loopback is refused like any unknown token (401).

What an agent machine's requests do is what Orbithread MCP's do (40, 42, docs/NOTES.md 6), with these differences: its
messages carry `ext` = the machine id and `device` = the machine's name; it sees, closes and calls only its own
messages (404 otherwise); its call limits are its own; muting the machine's name mutes it; a call (`call:true` on a
question, or `/call`) needs the machine's **May ring my phone** switch: off → 403 `permission "call" not granted…`.
Each caller is kept apart from Orbithread MCP on the PC and from other machines: its own rate limits (40), its own island
cards (`x:<machine id>:<card>`; it can't replace or hide anyone else's), its notifications are from `x:<machine id>`
under the machine's name, and at most 3 of the 8 open permission questions (42) are one machine's. Removing a machine
expires its open questions, hides its cards, and ends its long polls (checked every second).

### 46.2 Pairing

1. Dashboard (local): `POST /api/agents/remote/code {ring, notes}` → `{code, display, command, expiresAt, ring,
   notes}`: an 8-character code (Crockford base32, like 19.2), **10 minutes, one use**; a new code replaces the old
   one; `command` = `orbit agent-pair <host> <XXXX-XXXX>` where host is the PC's MagicDNS name (else its Tailscale
   address), with `:<port>` when it isn't 17800. 503 without Tailscale, 409 with 16 machines. `DELETE
   /api/agents/remote/code` drops it.
2. Agent machine: `orbit agent-pair <host> <code>` first resolves host (MagicDNS) and goes on only with an address in
   100.64.0.0/10 or fd7a:115c:a1e0::/48 (else "not a Tailscale address"), so the code and token travel only inside
   the tailnet's WireGuard; then `POST /api/x/v1/remote/pair {code, name}` to that address (403 from
   loopback, the home network or Bluetooth; 5 a minute per address). Wrong codes count like the device code's (5 per
   address, 20 in total burn it). → `{token, id, name, pc, ring, notes}`. The name is the WhoIs node name (`name` from
   the machine only when WhoIs has none). The same node pairing again replaces its record and token.
3. The PC keeps `remoteAgents: [{id: "ra-<12 hex>", name, nodeId, tokenHash, ring, notes, addedAt, lastUsed, host}]`
   in config.json (never in `GET /api/config`, never synced); `lastUsed` is written at most every 10 minutes. The
   machine keeps `<ConfigDir>/remote-agents.json` (0600, folder 0700): `{pcs: {<host as typed, lower case>: {url,
   token, pc, id, name, paired}}}`; `url` holds the resolved Tailscale address, and `--remote` refuses a stored URL
   that isn't one. On Windows the mode bits mean nothing: the file relies on the user profile's ACL
   (`%APPDATA%\Orbit`, readable by that user and administrators), like `mcp.json`.

### 46.3 Dashboard

`GET /api/agents/remote` → `{agents: [{id, name, host, ring, notes, addedAt, lastUsed}], code, host, max}`;
`PATCH /api/agents/remote/{id} {ring?, notes?, name?}`; `DELETE /api/agents/remote/{id}` (revoke: the token stops
working at the next request). All local only. Settings → AI agents → *Agents on other machines*.

### 46.4 CLI

`orbit mcp --remote <host>` and `orbit hook [codex] --remote <host>` use the stored URL and token instead of
`endpoint.json` and `mcp.json`; they never start the connect flow (40). 401 → "Orbithread on <pc> doesn't accept this
machine… pair it again"; a dial error → "Can't reach Orbithread on <pc> over Tailscale…". The MCP instructions add that
Orbithread runs on that PC ("this computer" in the tools means the PC; `files_put` reads files of the agent machine).
`orbit hook install claude|codex --remote <host>` writes the hook command with `--remote <host>`. `orbit agent-pair
--list` / `--forget <host>` show and delete stored PCs (forget doesn't revoke on the PC).

## 47. Reply to phone notifications and press their buttons from a PC (v4.9)

A PC's notification centre and its Windows toasts can reply to a phone notification (WhatsApp, Telegram, Signal,
Google Messages…) and press its buttons (Mark as read, Archive, Like…). The phone that posted it does the work and
decides. Phone: `notify/OrbitNotificationListener.kt`, `notify/NotifReplies.kt`, `shared/NotifActions.kt`; agent:
`internal/server/notif_actions.go`; dashboard: `components/Notifications.svelte`.

### 47.1 Buttons in `notification`

`notification` (10) gains `actions?: [{index, title, reply?, hint?}]`: `index` = the button's place in the
notification's `Notification.actions` on the phone, `title` its label (≤ 40 characters, no control characters),
`reply` = it takes typed text (a `RemoteInput` that allows free-form input), `hint` = the app's meaning from
`Action.getSemanticAction()`: `reply`, `mark_read`, `mark_unread`, `delete`, `archive`, `mute`, `unmute`,
`thumbs_up`, `thumbs_down`, `call` (a text-taking button without one is `reply`). At most 6.

The phone lists a button only when all of these hold:
- the phone's **Replies from PCs** is on (Settings → Modules → Notifications; default **on**, like *Share calls &
  SMS*, which lets paired PCs send SMS: both are gated the same way, 41.3), and the notification is sent at all (12:
  not an excluded app, not ongoing, not a group summary, not secret on the lock screen);
- the app isn't a banking, payment, wallet, crypto, authenticator or password app (`shared/ProtectedApps.kt`, also used
  by `notification_dismiss`, 19.6): a curated list of common packages (PhonePe, Google Pay, Paytm, Chase, Revolut,
  Monzo, Amex, PayPal, Indian / US / UK banks, Google Authenticator, Authy, Bitwarden…, Google Play services' sign-in
  prompts) and package prefixes, then any package or app name with a word like bank, pay, wallet, auth, secure; plus
  system apps. An "Approve sign-in" button never reaches a PC;
- no one-time code was hidden from the notification (*Forward one-time codes* off and a code found in its title and
  text, or in a button label: a lone 4–8 digit number such as "Copy 482913", or a code the check finds when the labels
  are read with the text, such as "Copy code" under a bare number): a code's notification keeps its buttons on the phone;
- the button has an intent and a label, was not added by the system (`isContextual`), doesn't ask for the phone to be
  unlocked (`isAuthenticationRequired`, Android 12+), doesn't open a screen (`PendingIntent.isActivity`, Android 12+:
  a screen opening on a phone in your pocket helps nobody, and Android blocks it from the background), and takes no
  input other than text (choice-only or data inputs). Before Android 12, where Orbithread can't tell whether a button opens a
  screen, only reply buttons and buttons the app gave a meaning (a `hint`, Android 9+) are listed; before Android 9,
  only reply buttons.

The phone keeps each listed notification's `Notification.Action`s by key: refreshed on every post (also unchanged
repeats, so the handles are always the app's latest), dropped when the notification goes, at most 200 notifications,
24 h each. A notification that is reposted but no longer sent (now excluded, secret, empty, or *Send my notifications*
off) loses its buttons at once. A change of the buttons' labels sends the notification again.

The agent keeps the buttons on the feed item (`GET /api/notifications` items and the `notify` event gain
`actions`), capped the same way (6, labels cleaned to 40 characters, unknown hints dropped, each index once, 0..31).
A notification Orbithread's MCP server sent (`x:` sender) never has any.

### 47.2 Messages

| type | body | direction | receiver does |
|---|---|---|---|
| `notification_action` | `{requestId, key, index, title, text?}` | PC → the phone that owns `key` | phone: checks and presses (41.3), then answers `notification_action_result` to `from` |
| `notification_action_result` | `{requestId, key, ok, error?}` | phone → the PC that asked | agent: ends the waiting request (41.4); a failure nobody waits for any more shows as a quiet toast "<phone>: Not sent" |

`title` is the label the PC saw: a different label at that index now ("The notification changed. Try again") is never
pressed. `text` (≤ 4000 characters, trimmed) only for a `reply` button; a plain button ignores it. Errors are short and
user-facing: *Replies from PCs are off on this phone*, *That notification is gone from the phone*, *That button is
gone*, *Type a reply first*, *That reply is too long*, *That button doesn't work any more* (the app cancelled its
intent), *Declined on the phone*, *The request expired*, *The phone couldn't do that*.

Agents keep `notification_action` in a phone's inbox for 2 min (like `ring`), and the phone answers "The request
expired" to one sent more than 3 min ago (or without a readable `time`), so a phone that comes back later never sends
an old reply.
Permission on `POST /api/msg` (19.5): `notification_action` needs `telephony` (a reply goes out as the phone's user,
like `sms_send`); `notification_action_result` needs `notify` and is handled only from a paired phone, addressed to
this agent.

### 47.3 The phone decides

Like `sms_send` (19.6): from a **paired PC the user let send texts and make calls without asking** (one switch per PC
on the phone; `origin` doesn't count, 5.1.1), not relayed (`relayedBy`) and delivered by that PC itself (19.6) → pressed at once; from a paired PC
otherwise → the full-screen confirm "<PC> wants to reply from this phone" (with the text) or "<PC> wants to press
“Mark as read” on a notification", Allow / Deny / Always allow from <PC>, 2 min, Allow needs an unlock on a locked
phone (`Msgs.unlockToAllow`), Always allow always does. The first case doesn't ask for an unlock: exactly like a trusted
`sms_send` (`TelConsent.smsSend` sends at once), the user chose to trust that PC, and the unlock rule guards only the
confirm, where someone else may be asking. From anyone else (another phone, over the phone link or relayed) →
dropped, no answer. With *Replies from PCs* off, or *Send my notifications* off, a paired PC's request is answered
with an error. Pressing: a reply fills every free-form `RemoteInput` of the button with the text
(`RemoteInput.addResultsToIntent`, source `SOURCE_FREE_FORM_INPUT` on Android 9+) and sends its `PendingIntent` with
that fill-in; a plain button sends its `PendingIntent` as is.

### 47.4 Agent, toasts, dashboard

`POST /api/notifications/{id}/action` (local, module notifications) `{"index", "text"?}` → sends
`notification_action` (origin of the request: `local` for the dashboard session) to the phone that posted feed item
`id`, then waits up to 15 s for its `notification_action_result`: `200 {"ok":true}` done; `202
{"ok":true,"pending":true}` no answer yet (asleep, offline, or asking its user); `409 {"error"}` the phone refused or
failed (its message), or this PC isn't paired with that phone; `404` the item or the button is gone; `400` no index,
an empty reply for a reply button, or a reply over 4000 bytes. The same request (phone, notification key, button,
text) while an earlier one is unanswered — up to 2 min, its inbox time — isn't sent again: `202 pending` (a toast's
Send likewise), so a retry after "no answer yet" can't send a reply twice; an answer closes it.

**Windows toasts**: a mirrored notification with a reply button gets a text box ("Reply") and **Send** before its other
buttons (`<input id="reply" type="text"/>` + an action with `hint-inputId="reply"`), arguments
`orbit:notif:reply:<feed id>:<index>`. The COM activator copies the typed text out of
`NOTIFICATION_USER_INPUT_DATA` (≤ 8 entries, ≤ 8 KiB each). Windows passes the box with every activation of that toast
(Dismiss and a body click too), so only arguments starting `orbit:notif:reply:` go with the text to the agent
(`platform.OnToastReply`); the rest are plain clicks. The agent which checks the item, the button and the text as the endpoint does and sends with origin
`local` (the user typed it at this PC). It doesn't wait: a failure shows as a quiet toast "Not sent". The arguments
name the feed item and the button only, like Copy code; a process that activates the toast server needs a feed id
(random, 64 bits) and runs as the same user, who could open a dashboard session anyway (19.4).
**macOS / Linux**: their notifications get no reply box; a click opens the dashboard's notification centre, where the
item has its buttons and reply box.

**Dashboard**: an item shows the phone's plain buttons and, for its reply button, a button that opens an inline reply
box (focused; Enter sends, Esc closes the box and keeps the drawer open). The box and its feedback belong to the
phone + notification key, not the feed id, so typed text survives the notification being updated. Feedback is inline
under the item ("Reply sent", "<button>: done", "Sent to the phone, no answer yet", or the phone's error); after
"no answer yet" the box stays locked with its text for 2 min. An SMS item that already
offers the SMS conversation's own Reply (14) doesn't show its text-taking buttons again.

## 48. Privacy mode and pausing Orbithread (v4.9.1)

### 48.1 Privacy mode

Keeps personal content off this PC's screen and out of its event stream. While it's on:

- phone notifications don't pop up as system notifications (`notify` drops everything but security notes);
- a mirrored notification still lands in the feed but isn't published as the `notify` event (V3-API 1), so the
  dashboard and other subscribers don't get it until they reload the feed;
- one-time-code cards (27.2) stay off the island.

It's on when the user turns it on (`config.privacy.on`), and by itself while this screen is shared (unless
`config.privacy.autoOff`): a paired device holds a streaming screen session here (15), or another app shares the
screen. Windows looks at the visible top-level windows every 3 s for the small windows meeting apps and browsers
show while sharing ("meet.google.com is sharing your screen.", Teams' "Sharing control bar", Zoom's share toolbar,
Firefox's "Sharing Indicator"); other systems only see Orbithread's own sessions. Turning privacy mode off by hand while
the screen is shared also sets `autoOff`, so it stays off.

### 48.2 Pausing Orbithread

`config.privacy.pausedUntil` (at most 24 h ahead) turns Orbithread off until then. While paused:

- every request from a paired device (phones, other PCs; `dev` / `devSoft` routes, and Orbithread Notes' `/api/vault…`
  since v5.1.1) gets
  `503 {"error":"Orbithread is paused on <PC> until 6:40 PM.","paused":true,"until":"<RFC 3339>"}` with `Retry-After`;
- no message is delivered, forwarded or handled (10), so nothing syncs, rings or is sent out;
- nothing pops up and no island card shows (except this PC's own screenshot cards).

The dashboard on this PC keeps working, so the user can resume. A pause ends by itself at `pausedUntil`.

**Turn Orbithread off** (v5.x) is the same pause with no end: `config.privacy.off` (`true`, else left out). It survives a
restart and lasts until the user turns Orbithread on (`DELETE /api/pause`, the tray or menu bar item, Quick search, the
banner on Home). A timed pause chosen while off replaces it. While off, on top of the pause above:

- the `503` body is `{"error":"Orbithread is off on <PC>.","paused":true,"off":true}` (no `until`), `Retry-After: 300`;
- the microphone is released (voice commands, dictation and the wake word stop) and the media island stops;
- nothing goes out: no transfer is forwarded, no screenshot is sent, the vault neither pulls nor pokes peers, and a
  paired device's vault request gets the `503`;
- AI agents' messages are kept in the inbox, nothing rings: `agentHush` and MCP answers carry `"off":true` and
  "Orbithread is off on <PC> until the user turns it on";
- the dashboard and Quick search on this PC keep working, so the user can turn it back on.

Paired PCs show this PC as Off from that `503` (11.1). Turning Orbithread off while a meeting is recorded or followed
asks first (48.3, `409`). An older config has no `off`:
nothing changes for it.

### 48.3 API (local dashboard only)

- `GET /api/privacy` → `{"on":bool,"manual":bool,"auto":bool,"sharing":bool,"sharingWith":"Zoom"|"<device> through
  Orbithread"|"","paused":bool,"pausedUntil":"<RFC 3339>"|null,"off":bool}` — `on` is privacy mode now, `manual` turned on
  by hand, `auto` turns on by itself while shared; `off` is Orbithread turned off (`paused` is then true and `pausedUntil`
  null).
- `PUT /api/privacy {"on"?:bool,"auto"?:bool}` → the same view.
- `PUT /api/pause {"hours":1–24}` (or `"minutes"`) → the view; `DELETE /api/pause` resumes, and turns Orbithread on.
- `PUT /api/pause {"off":true}` turns Orbithread off → the view. While a meeting is recorded or followed it answers
  `409 {"error":"A meeting is being recorded. Stop it and turn Orbithread off?","meeting":"record"|"listen"}` and changes
  nothing; `{"off":true,"stop":true}` stops the meeting and turns Orbithread off.
- The `config` event (V3-API 5) carries `"paused":true` while paused and `"orbitOff":true` while off, so every
  dashboard shows it.
- Event `privacy` (local session only) carries the view whenever it changes.
- Home and island shortcut id `privacy` toggles privacy mode (SYNC 2b).
- Tray (Windows, Linux) and menu bar (Mac): "Turn Orbithread off" / "Turn Orbithread on". During a meeting it opens Settings at
  the Pause row, where the question shows.

### 48.4 Admin mode for screen sharing (Windows)

Normally Orbithread captures the screen and injects input as you, at medium integrity: windows running as administrator
ignore remote input (UIPI) and UAC prompts on the secure desktop don't show up at all. **Admin mode** routes a control
session's capture and input through Orbithread's elevated screen helper, so a phone or PC that may control this screen
also sees and answers admin windows and UAC prompts. Off by default; macOS, Linux and the Store build report
`supported:false`.

- **One-time setup, only on this PC.** Turning admin mode on the first time (dashboard → Settings → Screen sharing)
  shows Windows' UAC prompt for `Orbit.exe screen-admin install`. It copies Orbit.exe to
  `%ProgramFiles%\Orbit Screen Helper\OrbitScreenHelper.exe` (a folder only administrators can change, so the task
  never runs a file your own programs could swap) and registers the scheduled task **"Orbithread screen helper"**: no
  trigger, runs `OrbitScreenHelper.exe screen-admin serve` as SYSTEM, and its security descriptor lets your account
  (besides administrators) read and start it. The same elevated step then opens its own console window (a window
  of an elevated process: programs running as you can't read it or type into it) and asks for the **admin
  password** twice, at least 8 characters, never shown (below). No more UAC prompts afterwards. After an Orbithread update
  the helper keeps its own version until admin mode is set up again (the wire protocol is versioned; a mismatch falls
  back, below). *Set a password* / *Change password* in Settings runs the same step again (one UAC prompt), which
  also replaces the helper's copy with this Orbithread's.
- **The admin password** (5.1.1). The helper accepts the Orbit.exe recorded at setup, a file your own programs can
  replace, so that is only a second check: every pipe connection must first prove the password to the helper itself.
  The elevated step stores only `{"v":1,"salt":<16 random bytes>,"iter":600000,"key":<32 bytes>,"user":<SID>}`
  (base64 bytes; `key` = PBKDF2-HMAC-SHA256(the password in Unicode NFC as UTF-8, salt, iter, 32)) in
  `%ProgramFiles%\Orbit Screen Helper\password\admin-password.json`: that folder and its files are owned by
  Administrators, with access for SYSTEM and Administrators only and inheritance off (a folder under Program Files,
  so no user's program can create it first). A marker `%ProgramFiles%\Orbit Screen Helper\password-set` (readable by
  you, written only by the elevated step) tells Orbithread a password is set; the helper trusts only the record, and a
  record set up by another user counts as none. Without one (the window closed) the helper refuses every session.
  Orbithread never sees the password or anything that can be replayed: the viewing device answers the helper's challenge.
  A program running as the user can still read one challenge and its answer from Orbithread's memory and guess the
  password offline against them, so the setup window asks for a long phrase (at least 8 characters).
  A 5.1.0 setup is different: its helper copy in Program Files is the 5.1.0 one (pipe version 1, no password), which
  serves any program that gets at Orbit.exe's path, and Orbithread can't replace or remove it without the UAC prompt.
  While the helper is set up and no password is set, Orbithread shows the security notification "Admin mode has no
  password" on this PC at start-up and once a day, and Settings says so beside *Set a password* and *Remove*.
- **On demand.** A control session in admin mode makes Orbithread run the task (`schtasks /run`). As SYSTEM in session 0 it
  starts a copy of itself in the console session with its own token moved there (`WTSGetActiveConsoleSessionId`,
  `DuplicateTokenEx`, `SetTokenInformation(TokenSessionId)`, `CreateProcessAsUser` on `winsta0\default`), inside a job
  that ends it with the task. That copy follows the input desktop (`OpenInputDesktop` / `SetThreadDesktop`), so
  capture and `SendInput` reach elevated windows, the UAC prompt and the sign-in screen. It exits after 2 minutes
  without a connection.
- **The channel.** `\\.\pipe\orbit-screen-admin-<session>`, created by the helper as the first instance, owned by
  SYSTEM, open to SYSTEM and the signed-in user only (read and write, not create instances), local clients only. The
  helper accepts only a process of that user in that session whose image is the Orbit.exe recorded at setup; Orbithread
  checks the pipe is owned by SYSTEM or Administrators before it sends anything. Requests are small binary frames:
  hello (version, 2 since 5.1.1: a version 1 helper or Orbithread is refused and the session falls back), challenge, auth,
  open a monitor, grab (changed 16-row stripes only), hide cursor, input. After hello only challenge and auth are
  answered until auth was right on that connection; anything else is refused (status 7) and the connection closed.
  `challenge` → `{"salt","iter","nonce"}` (32 fresh random bytes, for this connection only, 2 minutes), or status 4
  (no password set) or 5 `{"wait":seconds}` (locked). `auth {"proof"}` with proof =
  HMAC-SHA256(key, `"orbit-admin-v1"` || nonce), compared in constant time; the nonce is used up either way. Right:
  the connection is authorised until it closes. Wrong: status 6 `{"triesLeft"}`; the fifth wrong answer in a row locks
  `challenge` for 5 minutes, doubling each time up to an hour (status 5). The count and the lock time are kept in
  `admin-password-tries.json` beside the record, so restarting the helper doesn't reset them; a right answer clears
  them.
- **Sessions.** A control session (`POST /api/screen/session` with `control:true`, from a device allowed screen
  control) starts in the normal way; it turns admin mode on for itself with the admin password (API, below). Its
  reply carries `"admin":bool` and `GET /api/screen/info` carries `"admin":bool` (admin mode is on and set up here).
  An admin session's capture and input use its one authorised helper connection, which no other session uses and
  which closes when the session ends or turns admin mode off: a new session, or turning it on again, asks again.
  Admin sessions stream tiles / MJPEG, not H.264 (a video
  stream for one answers 409 and the viewer uses the basic stream). Each admin session start is logged, and a
  security notice "Can see and control this screen as administrator" shows on this PC; wrong passwords and lockouts
  are logged too. If the helper can't start or stops, capture and
  input fall back to the normal way (logged); the dashboard's view shows the last error.
- **Held pointer** (5.0.0, Windows, normal and admin input alike: the check lives in `SendInputEvents`, which the
  helper runs too). A program that holds the pointer (a full-screen game with a kernel anti-cheat) drops injected
  input while `SendInput` still reports success. Orbithread never tries to get around it (no driver, no virtual device, no
  other way in); it notices that the pointer doesn't follow and stands down. After an absolute move it remembers the
  target, and at the start of the next batch (30 ms to 2 s later) reads `GetCursorPos` in the same physical pixels: within
  3 px is a hit and resets, farther is a miss. 4 misses in a row with the pointer in the same spot (a person moving the
  real mouse puts it somewhere new each time, which starts over), then one read 40 ms after the next move, make it
  held. While held, no pointer or key event is sent (only button and key releases, so nothing stays pressed) and input
  answers with the error (the info record carries `"held":true`); after 5 s the next batch goes out and its absolute
  move is checked once more, so control comes back by itself once the game is closed. Relative moves and key-only
  batches carry no target and are never counted. The helper answers a held pointer with status 3 on the pipe; an
  Orbithread older than that reads it as an ordinary error (the pipe version stayed 1 for it).

API:

- `GET /api/screen/admin` (local dashboard only) → `{"supported":bool,"installed":bool,"on":bool,"password":bool,
  "error"?:string}`. `password:false` while set up: admin mode needs a password (Settings shows *Set a password*).
- `PUT /api/screen/admin {"on":bool}` (local only) → the same view. `on:true` when the helper isn't set up shows the
  UAC prompt on this PC, then the password window, and answers when it was answered (at most ~60 s; a later "Yes"
  still turns it on). Declined → `on:false`, `error:"Windows didn't allow it: the permission prompt was declined"`.
  `on:false` turns admin mode off (running sessions switch back at once) and keeps the helper and the password.
- `POST /api/screen/admin/password` (local only) → the view: sets or changes the admin password (one UAC prompt,
  then the elevated password window on this PC; the helper is set up again with it). The password is never typed
  into the dashboard. At most ~60 s, then `error:"Still waiting on this PC: …"`; the window closed without a new
  password → `error:"No new password was set"` (an old one stays).
- `DELETE /api/screen/admin` (local only) → the view: admin mode off and the helper removed with its password (one
  more UAC prompt). `Orbit.exe uninstall` removes it too.
- `POST /api/screen/admin/session?session=… {"on":bool,"proof"?:base64}` (paired device, `screen_control` not denied,
  a control session) → `{"admin":bool}`: admin mode on or off for that session.
  - `{"on":true}` without a proof → 401 `{"error":"Admin password needed","challenge":{"salt","iter","nonce"}}`
    (base64 bytes): Orbithread started the helper, asked it for a challenge and keeps that connection for this session
    for 2 minutes. The viewer asks for the password ("Admin password for <PC>"), computes
    key = PBKDF2-HMAC-SHA256(NFC(password), salt, iter, 32) on the device (about a second at 600000) and sends
    proof = HMAC-SHA256(key, `"orbit-admin-v1"` || nonce). The password is never stored on the device or sent.
  - `{"on":true,"proof"}` → Orbithread sends `auth` on the kept connection. Right → 200, admin mode on for this session.
    Wrong → 403 `{"error":"Wrong admin password","triesLeft":n}` (ask for a new challenge for the next try). Locked →
    429 `{"error":"Too many wrong tries. Try again in N minutes"}`. No challenge kept any more (it expired, or was
    answered) → 401 with a new challenge and `"error":"That took too long. Enter the admin password again"`.
  - 409 `Turn on Admin mode once in Orbithread on <PC> (Settings → Screen sharing)` while it isn't on and set up, or
    `Set an admin password in Orbithread on <PC> first (Settings → Screen sharing → Admin mode)` without a password. 503
    when the helper doesn't start.
  - `{"on":false}` turns it off for the session and closes its authorised connection. A running stream is handed
    over (the session stays) so the viewer's next stream captures the other way; input switches at once.
  - A viewer older than 5.1.1 sends `{"on":true}` only: it shows the 401 as an ordinary error and stays in the normal
    way.

### 48.5 Features (v5.x)

One switch per thing Orbithread can do, the same list on every device: `agent/web/ui/src/lib/shared/features.json`
(`{"features":[{"id","name","line","on":["win","mac","linux","android","ios"],"<platform>"?:{"name"?,"line"?}}]}`).
The PC dashboard shows it as Settings → Features; the phones show their own rows from the same file. A
computer lists the features whose `on` has its platform (`media`, `other-notifications`, `phone-mic` and `push` are
the phones' own); the same id is the same feature on every device (`screenshots`, `alerts` and `sync` are one switch
on a phone and the PC's matching one; `pc-shots` and `automation` are the PC's other halves). `meetings` on a phone is
that phone's own switch for its read-only Meetings screen (the meetings of 49.9 read from the vault it already reads:
Android's copy, the iPhone through `/api/vault/tree` and `POST /api/vault/query {path:"Meetings"}`); it adds no route
or message, and turning it off on a phone changes nothing on a PC.

A feature that already had a master switch uses it, and no second flag is added: `calls`, `notifications`,
`remote` (`modules.*`), `screen` (`labs.screen`), `clipboard` (`clipboardSync`), `clip-history` (`clipHistoryOff`,
inverted; off forgets the history as before), `screenshots` (`screenshots.off`, inverted: those from phones), `pc-shots`
(`pcShots.on`), `island` (`island.media`), `voice` (`voice.enabled`), `dictation` (`voice.dictation.on`), `claude`
(`voice.claude.enabled`), `downloads` (`watchDownloads`), `quick-search` (the quick launcher's switch in shell.json).
The others are on unless listed in `config.featuresOff` (`[]string`, left out when empty): `phone-screen`, `files`,
`find`, `alerts`, `sync`, `automation`, `calendar`, `notes`, `meetings`, `agents`.
An older config has no `featuresOff`, so every feature keeps what its own switch says. `focus`, `leave` and
`extensions` (features removed in 5.1) are dropped from `featuresOff` when the PC loads the config, and from the Home
shortcuts the shortcut ids `leave` and `leave:<minutes>`; `focus` stays (it is Do Not Disturb's shortcut now, 25.3).

While a feature is off (`server/features.go`):

- its routes answer `403 {"error":"module off"}` after authentication, for paired devices and the dashboard alike
  (`*` is one path segment): `notifications` `/api/x/v1/notifications`; `phone-screen` `/api/devices/*/mirror`, `/api/devices/*/adb`; `files` `/api/files`,
  `/api/uploads`, `/api/transfers`; `alerts` `/api/left-behind`; `sync`
  `/api/devices/*/dnd`; `automation` `/api/rules`; `calendar` `/api/calendar`,
  `/api/meeting-wake`; `notes` `/api/vault`, `/api/x/v1/vault`; `meetings` `/api/voice/meeting`; `agents`
  `/api/agent/`, `/api/agentlink`, `/api/agents/remote`, `/api/presence`, `/api/x/v1/agent/`, `/api/x/v1/connect`,
  `/api/x/v1/presence`, `/api/x/v1/usage`;
- its messages (10) are accepted and dropped: `files` `share` of kind `file`; `find` `ring`, `ring_stop`; `alerts`
  `left_behind`; `sync` `media_sync`, `dnd_sync`, `dnd_set`; `automation` `home_state`,
  `accessory_state`, `rules_here`; `calendar` `calendar_sync`. The `ring` and `ring_stop` actions answer `403`;
- what it runs here stops: the low-battery and left-behind checks, media and Do Not Disturb sync, smart triggers,
  calendar reminders, the vault's sync with peers, meeting follow and recording;
- its Home shortcuts don't show on the island, and running one says "That’s turned off in Settings → Features".

API (local dashboard only):

- `GET /api/features` → `{"features":[{"id","on"}]}`, every feature in the list's order.
- `PUT /api/features {"id","on"}` → the same list. A feature with its own switch changes that setting, with what
  changing it there does (turning `clip-history` off forgets the clips). `400` for an unknown id or no `on`.
- The `config` event (V3-API 5) carries `"offFeatures":[ids]`, the features off now, so every dashboard follows. After v5.2 it also
  carries `"onFeatures":[ids]`, the features on now; with both a client knows which features the PC has at all (a PC
  without `onFeatures` is older than Home, so the phone shows no Home row for it).

The dashboard hides what an off feature has: its Settings rows (the settings index names each row's feature,
`SettingsItem.feat`), a Settings section with nothing else, its Home cards, Quick search commands and Home
shortcuts. Search still finds its settings and says "Turned off in Features"; the result opens its switch.
Turning on a feature that needs setting up first (`pc-shots`, `voice`, `dictation`, `claude`) opens its setup row.

## 49. Voice commands (v5.0, Windows and macOS)

Orbithread's own voice assistant, replacing the Home Assistant bridge (30). Off by default; this PC's dashboard only.

### 49.1 Models and runtime

Three downloads, none shipped with Orbithread; turning voice on the first time (or *Download*) fetches them from
sherpa-onnx's GitHub releases, checks each against a SHA-256 built into Orbithread (`agent/internal/voice/install.go`)
and keeps only the files used, under `<data dir>/voice/`:

| Folder | What | License |
|---|---|---|
| `sherpa-onnx-2.0.3-tts` | the runtime: `sherpa-onnx-c-api.dll` and `onnxruntime.dll` (Windows x64), the build with speech generation (`sherpa-onnx-v2.0.3-win-x64-shared-MT-Release-lib.tar.bz2`, SHA-256 `61a0b0371b54554c65068f994c83de482e78928fa9d0b7dfb7c35a451595e7fb`) | Apache-2.0, MIT |
| `sherpa-onnx-2.0.3-macos-arm64`, `sherpa-onnx-2.0.3-macos-x64` | the runtime on a Mac, for its processor: `libsherpa-onnx-c-api.dylib` and `libonnxruntime.dylib`, the same version and build (`sherpa-onnx-v2.0.3-osx-arm64-shared-lib.tar.bz2`, 8,997,173 bytes, SHA-256 `632ea83f617d9995f01a889cc61f19579e64b0964f67e84a3526a94a049d0c70`; `sherpa-onnx-v2.0.3-osx-x64-shared-lib.tar.bz2`, 10,281,635 bytes, SHA-256 `eb9aaf3fcad6d81d38425356dacaaddc507516c8f8b222128d0f473c5199ca2a`) | Apache-2.0, MIT |
| `parakeet-tdt-ctc-110m-en-int8` | the speech model: NVIDIA Parakeet TDT-CTC 110M, English, 8-bit (`model.int8.onnx`, `tokens.txt`) | CC-BY-4.0 |
| `silero-vad-5` | the voice detector: Silero VAD v5 (`silero_vad.onnx`) | MIT |

About 115 MB to download, 150 MB on disk. The runtime is called in-process through its C API (`LoadLibraryEx`
with `LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | LOAD_LIBRARY_SEARCH_SYSTEM32`, no cgo; the config structs' layouts are
those of c-api.h v2.0.3, which the hash pins). It is loaded once per process and shared by listening and the natural
voice (49.7), so there is one copy of each DLL on disk and in memory; removing either keeps it while the other is
installed. On a Mac the dylibs are opened the same way with `dlopen` (purego, no cgo; ONNX Runtime first), the one
call with a float argument (the voice detector's buffer length) through a bound function so it goes in a float
register. They are ad-hoc signed by their makers, so the app's hardened runtime has library validation off
(`com.apple.security.cs.disable-library-validation`, `agent/mac/Orbit.entitlements`), and macOS's quarantine mark is
removed from them, only ever from the files Orbithread just downloaded and checked. The folder of the earlier runtime
without speech generation (`sherpa-onnx-2.0.3`, never released) is deleted by any install or remove. Nothing else is ever downloaded (the natural voice only on request, 49.7) and
recognition never goes online.

**Why the Mac's runtime is a download, and what guards it.** The speech runtime is kept out of the signed Mac app on
purpose (it would add about 10 MB for everyone, voice or not): it is fetched only when voice is set up. That is
why the entitlement above is there: under the hardened runtime macOS loads only libraries signed by the app's own
team unless library validation is off, and the runtime's dylibs are signed by their makers (ad-hoc). What keeps that
safe: each archive's SHA-256 is pinned in Orbithread and checked before anything is unpacked (a different file is refused
and deleted); only the two named dylibs are kept from it; the quarantine mark is cleared only on those just-checked
files; and they live in `~/Library/Application Support/Orbit/data/voice/`, inside Orbithread's data folder, which is only
the user's (0700; the voice folder is made 0700 too), so another user can't put a library there. Orbithread only ever
`dlopen`s those two paths.

**One-click setup** (`agent/internal/server/voice_setup.go`). `POST /api/voice/setup` runs every step voice needs,
each with a line of its own in GET `/api/voice`'s `setup` {running, ready, line?, steps:[{id, label, state (todo |
running | done | failed), detail?, fix?}], claude?}:

| Step | What it does | When it fails |
|---|---|---|
| `download` | the runtime, Light model and voice detector, as `POST /api/voice/install` (nothing when they're there; a download already running is waited for) | the reason, "check the internet connection" |
| `mic` | the OS's microphone permission: never asked on a Mac → macOS's own prompt, waited for up to 2 minutes; Windows has no prompt (its switches are read) | turned down → `fix: "mic"`: the dashboard's button opens that settings pane (`POST /api/os/perms/mic/open`) |
| `pick` | the chosen microphone if it's connected, else the Mac's built-in one ("This Mac" in `GET /api/audio`), else the one that is the default now; saved by its id, so earbuds or AirPods connecting later never take over | no microphone connected |
| `test` | loads the speech model and reads a sample of "Orbit, pause" that `/usr/bin/say` writes into a temporary WAV file (16 kHz mono, never played; deleted at once). Off the Mac there's no sample: the step loads the model only. Other words heard still pass (a computer voice isn't the user's) | the model doesn't load, or hears nothing |
| `on` | turns voice commands on | — |

A failed step stops the ones after it and leaves voice off. `POST {step}` retries that step and runs the ones after
it; without `step` it starts at the first step not done (all of them again once a setup finished). Once ready, `line`
is "Voice is ready: say “Orbit, pause”" and `claude` where Claude Code was found ("" when it isn't installed). The
dashboard shows this as one *Set up voice* button on a Mac (Settings → Voice commands, and setup's permissions page
while voice is off), with optional rows after it: Ask Claude (where Claude Code is) and Meetings (*Allow now* asks
for Screen & System Audio Recording, only on that click). The endpoint works on Windows too (no test sample there);
Windows' dashboard keeps its switch.

**Remove voice.** `DELETE /api/voice/setup` turns voice off, sets the speech model back to `light` and the voice for
answers back to the system's, waits for the models to be let go, and deletes the whole voice folder: runtime, every
speech model and the natural voice. 409 while a download or setup runs or a meeting is on. The Mac's Settings shows it
as *Remove voice*.

Cost while on (measured on Windows, i7-13700KF): the loaded model adds about 300 MB of working set. The voice
detector runs on all audio and takes well under 1% of one core; the speech model runs only while someone speaks. It
runs on one thread: with two, the runtime's second thread kept spinning after each reading, and continuous speech
cost the whole listener about 55% of a core instead of about 11%. One reading of up to 3.5 s of audio costs about
70 ms of one core. Reading for a command in the middle of speech (49.2, step 6) is at most one such reading a second:
on two minutes of continuous talk the whole listener took about 14% of a core with it and about 11% without, and
nothing in quiet. The model is freed when voice is turned off. Settings warns with these numbers before
turning voice on.

**Speech model.** Config `voice.model`, Settings → *Speech model* (first group): one id of the catalogue
(`voice.Models` in `agent/internal/voice/install.go`), one choice for everything voice reads:

| id | Model | Loaded as | Download | Memory while loaded | Licence |
|---|---|---|---|---|---|
| `light` (default) | the model above, Parakeet TDT-CTC 110M | NeMo CTC | listening's own | about 0.3 GB | CC-BY-4.0 |
| `heavy` | NVIDIA Parakeet TDT 0.6B v2 (numbers in 49.8) | NeMo transducer | 482,440,461 bytes | about 1.1 GB | CC-BY-4.0 |
| `whisper-distil` | Whisper distil-large-v3.5 (Hugging Face's distillation of large-v3) | Whisper | 528,659,059 bytes | about 2.4 GB | MIT |
| `whisper-turbo` | Whisper large-v3-turbo (OpenAI) | Whisper | 563,790,207 bytes | about 2.5 GB | MIT |
| `whisper-large` | Whisper large-v3 (OpenAI) | Whisper | 1,068,482,488 bytes | about 4.8 GB | MIT |

Every model but `light` is never downloaded unless its *Download* is pressed; each goes into a folder of its own under
`<data dir>/voice/` (`parakeet-tdt-0.6b-v2-int8`, `whisper-distil-large-v3.5-int8`, `whisper-large-v3-turbo-int8`,
`whisper-large-v3-int8`), so downloading one never touches another. Each archive is
`asr-models/<archive>` of sherpa-onnx's GitHub releases, checked against the SHA-256 built into Orbithread (heavy
`6fc4426b…f714`, distil `ec874c73…187b1d`, turbo `b11acbbc…544f22`, large `2d0e134b…df7a03`; in full in
`install.go`); a Whisper archive's `<name>-encoder.int8.onnx`, `<name>-decoder.int8.onnx` and `<name>-tokens.txt` are
kept, its `test_wavs/` not. The Whispers are loaded as `model_config.whisper` {encoder, decoder, language `en`, task
`transcribe`, tail paddings at the library's default}, and every reading is in English, except a question for Claude
with Hindi and English chosen (49.15) with four threads (one is three times slower, eight gain
little; the Parakeet models keep one, see the comment in `sherpa_windows.go`), and read at most 28 s at once (longer
stretches in pieces). On a fast PC (i7-13700KF, processor only) the two smaller Whispers read a command in about a
second and large-v3 in several; a Whisper reads a 30 s window however short the clip, which is why it only ever reads
finished stretches, never the always-on paths below, and it can write words nobody said ("Thank you.") into silence,
which is why the voice detector stays in front of it. With a model other than `light` chosen and installed, the small model still does
all that must be instant: the voice detector, spotting the wake word, the words on the island while someone speaks
(49.3), commands in the middle of speech (49.2 step 6), "Orbit, stop" over Orbithread's voice (49.7), training (49.4) and
the answer to "Did you mean…?". When a stretch said to Orbithread ends (it starts with the wake word, or follows "Orbit"
alone), the heavy model reads it once more and that reading is the command that runs or the question for Claude
(`voice.Session.Final`), unless it lost the wake word or the sure command the small model's reading had; when it isn't
a sure command, the small model's extra readings of 49.2 step 3 still compete with it. A reading that fails or isn't
done within the model's wait (1.5 s for `heavy`, 4 s for the two smaller Whispers, 10 s for large-v3; a question
longer than 10 s gets 0.2 s more for each second beyond) is dropped and the small
model's stands. It also reads meetings (49.8): one loaded copy serves both, its readings take turns, and a command's
reading goes ahead of meeting stretches waiting (not of one already being read).

The chosen model is loaded while voice is on: the memory of the table, on top of the above (Settings shows it under each
model). Only one such model is in memory at a time. It is loaded when listening starts (about 2 s, while the light one
already listens) and freed when voice is turned off or another model is chosen. Measured on this PC (i7-13700KF; the real listener fed two synthetic
voices from a file at real speed): a command of 1.3–1.7 s was read in 270–360 ms and ran 0.3–0.5 s later than with
the light model alone; a 4 s question was read in about 0.8 s and reached Claude about 0.8 s later. Chosen but not
installed, or failing to load (a missing file, not enough memory), the light model reads everything and GET
`/api/voice` says why (the model's `note` in `models`). Deleting the model in use sets `light` again; `light` and the
voice detector go only with the whole of voice (`DELETE /api/voice/install`), and the runtime stays while any model or
the natural voice is installed. A choice
made before in `voice.meeting.model` is read when `voice.model` is unset (and moved there on load); it's no longer
written.

### 49.2 Listening

Config `voice` = `{enabled, mic, micName, aliases[], allowSleep, mid, off[], custom[], model, language, meeting{auto, autoOff, hotkeyOff,
instructions, record, askOff, consent, keepDays}, dictation}` (`model`: 49.1; `language`: 49.15; `dictation`: 49.18; `launcher`, `fallback`, `meeting.claudeModel`, `meeting.speech`, `dictation.clean`: 49.20; `listen`: 49.22; `meeting`: 49.8 and 49.9, both switches on while unset,
`auto` ask, recording off). All of `voice` is off in a fresh config, and so are asking Claude, meetings and recording. `mic` is a WASAPI capture endpoint
id (on a Mac a Core Audio device's, recorded through an Audio Queue) and is required to turn voice on: only that microphone is captured (16 kHz mono PCM16, `audio.StartCapture`). A
missing microphone is retried every 5 s; Orbithread never falls back to the default device, so earbuds or a headset that
connect don't start it listening elsewhere. In gaming mode (18.1, docs/NOTES.md 6) nothing listens: the listener stops
and the speech models, the voice detector, the natural voice and Claude Code are freed (a meeting left on keeps them
until it ends); `GET /api/voice` `status.gaming` is true meanwhile, and the listener starts again by itself when
gaming mode ends.

The loop (`voice.Session`), counted in samples so the same audio always gives the same result:

1. The voice detector marks stretches of speech: one starts after 0.1 s of speech (0.35 s before that is kept) and
   ends after 0.4 s of quiet, or at 10 s. Shorter than 0.9 s in all is ignored.
2. While a stretch goes on, what there is of it is read by the speech model every 0.25 s (from 0.5 s in), for the
   island. If it doesn't start with the wake word within 2.5 s, reading stops until the stretch ends.
3. When it ends the whole stretch is read. The model is small and wobbles on short clips ("next trck", "orrbt"), so
   when that reading isn't a sure command but could be for Orbithread, the clip is read twice more (0.25 s of closing
   quiet cut; starting 0.15 s later), the last in-progress reading counts too, and the reading whose commands match
   best wins.
4. Speech is for Orbithread when it **starts** with the wake word, after at most two of `hey`/`hi`/`okay`/`ok`
   (`voice.Parse`), or, with `mid`, when the wake word and a sure command come in the middle of it (step 6). "The
   satellite is in orbit now" is never a command. The
   wake word is `orbit`, a word within 0.75 edit similarity of it with doubled letters dropped ("orbt", "orbits",
   "orrbit"), two short words that make it ("or bit"), or a learned alias. What follows is the command; each further
   "orbit" starts another ("Orbit volume down, Orbit mute"), and words that aren't one sure command are read as
   several said in one breath when every part matches ≥ 0.9 ("mute and lock the PC").
5. "Orbit" alone waits 5 s for the command: the next stretch is the command without the wake word.
6. **In the middle of speech** ("…ship it on Friday, Orbit, pause, and then…" while dictating to another app or on a
   call). Config `mid` (default on; Settings → *Commands in the middle of speech*). A stretch that didn't start with the
   wake word is read once a second, its newest 3 s only (in its first 2.5 s the readings of step 2 do this), for the
   wake word followed by a **sure** match of something Orbithread can run (49.6), the best match and on a tie the most words
   ("stop ringing", not "stop"), up to 8 words after the wake word. The command runs once it was said in full: when a
   reading at least 0.5 s later still has it, or when the stretch ends (then, if the reading of the whole stretch has one anywhere, its newest 3 s
   are read for one, so a command the readings while it went on never confirmed doesn't run seconds after it was
   said). Audio up to a
   command that ran isn't read for one again; a second "Orbit, …" later in the same stretch runs too. Only sure
   matches count: no "Did you mean…?", no answer to a question Orbithread asked, no question for Claude ("Orbit, ask Claude"
   in the middle of speech does nothing); a stop word right after the wake word ("Orbit, stop", "cancel", "never mind")
   stops Claude's answer (49.7). Of the learned aliases only single words count as the wake word here ("or wait, play
   it again" is talk); the built-in forms ("orbit", near spellings, "or bit") all do. Not over Orbithread's own voice
   (49.7: only "Orbit, stop" there). Nothing is shown on the island until a command runs. Known limit: talk about
   Orbithread that happens to put a command right after its name ("Orbit pause is broken") runs that command; turning
   `mid` off stops this, and then only a stretch that starts with the wake word is a command, as before.

Other speech is never kept, logged or shown: only what was said to Orbithread reaches the log and `status.recent`.

Built-in commands (`voice.Commands`): pause, play/resume (nothing when already playing), next, previous, volume
up/down, mute, unmute, lock, screen off, find/ring my phone (every online phone that can ring), stop ringing, Do Not
Disturb on/off (ids `focus_on` / `focus_off`, 25.3), and go to sleep (only with `allowSleep`). `off` lists intents turned off. Each runs through
`POST /api/devices/{id}/action`'s handler as the caller `voice` (power, media, ring and scenes allowed; nothing else,
no relay), off the listening loop; nothing runs while Orbithread is paused (48).

### 49.3 The island

While someone talks to Orbithread the island shows a card `{id:"voice", style:"voice", icon:"mic", accent:"live"}`: a
small mic on the left and "Orbit" with the words as they're read on the right, the wake word once; the pill's width
follows the words, and of a long sentence the end is shown ("Orbit … screen off, ring my phone"). Misheard words are
shown as the nearest word that can be said ("trck" → "track"). When the command runs the card says what happened
("Paused", "Ringing Pixel 9") for 1.6 s, or "Didn't catch “…”" when nothing matched. Speech that turns out not to be
for Orbithread takes the card away silently.

### 49.4 Training

*Teach Orbithread your voice* asks for a few sentences (`voice.Prompts`: "Orbit, pause", "Hey Orbit, next track", …).
Each `POST /api/voice/sample {prompt, mic?}` records one sentence (until it ends, at most 7 s) and returns the
model's readings of it (`heard[]`, lowercase words, the best first) and the built-in command the listener would run
(`intent`). `POST /api/voice/learn {samples}` takes the words read where "Orbit" was said (between the leads and the
command); one or two words read there in at least two sentences, other than what already counts as the wake word, a
command word or only common words ("a", "the"), become `aliases` (at most 3), which the listener then also accepts as
the wake word. `PUT /api/voice {aliases}` may only remove learned aliases. Commands don't run while a sample is
recorded.

### 49.5 API (local only)

| Method | Path | |
|---|---|---|
| GET | `/api/voice` | config + `status` {supported, installed, installing, progress, listening, micMissing, error, last} + `commands` + `prompts` + `downloadBytes` + `model` (an id of 49.1's catalogue, chosen) + `models` [{id, name, kind, line, licence, downloadBytes, memoryBytes, installed, installing, progress?, error?, chosen, loaded, note?}] + `heavy` {installed, installing, progress?, error?, downloadBytes, loaded, note?} (`heavy`'s entry, for older dashboards) |
| PUT | `/api/voice` | `{enabled?, mic?, micName?, allowSleep?, mid?, off?, aliases?, model?, meeting?, listen?}` (`listen`: 49.22); 400 without a microphone, for an unknown one, off Windows and macOS, or for a model not in the catalogue |
| POST / DELETE | `/api/voice/install` | download (202, progress in status) / delete the models (turns voice off) |
| POST / DELETE | `/api/voice/setup` | `{step?}`: one-click setup (202, steps in GET's `setup`) / remove voice: off, runtime and every model deleted (49.1) |
| POST | `/api/voice/sample` | one training sentence → `{heard[], intent}` (the model's readings, the best first) |
| POST | `/api/voice/learn` | `{samples:[{prompt, heard[]}]}` → `{aliases}` (saved) |
| POST | `/api/voice/meeting` | `{on}`: listen to a meeting or stop (49.8) |
| POST | `/api/voice/meeting/answer` | ask Claude what to say in the meeting (49.8) |
| POST | `/api/voice/meeting/record` | `{on}`: start recording this meeting, or skip it (49.9) |
| POST | `/api/voice/meeting/toggle` | `{record?}`: what the meeting shortcuts do (49.10) |
| POST | `/api/voice/claude/key` | `{action}`: what an Ask Claude shortcut does (49.16) |
| POST | `/api/voice/pause`, `/api/voice/resume` | pause voice commands (the microphone is let go) or resume them (49.12) |
| POST | `/api/voice/meeting/pause`, `/api/voice/meeting/resume` | pause the meeting and its recording, or resume it (49.12) |
| POST / DELETE | `/api/voice/models/{id}/install` | download / delete one speech model of the catalogue (49.1, 49.8) |
| POST / DELETE | `/api/voice/heavy/install` | the same for `heavy` (older dashboards and the phone) |

GET also returns `custom` (the user's voice commands), `targets` [{id, label}] (what they can run), `mid` (true or
false; unset in config is true) and `status.recent` (the last 8 things said to Orbithread). Changing `mid` restarts the
listener, as changing the microphone or the aliases does. PUT takes `custom: [{phrase, target}]`, the whole list; each
target must be a current one.

### 49.6 What a command can run, asking once

What follows the wake word is matched against every *target*: the built-in commands (`intent|<intent>`), each
device's actions (`act|<device>|<action>`, never shut down, restart, sign out or hibernate; sleep on this PC only
with `allowSleep`), custom commands (`act|<device>|custom:<id>`), this PC's shortcuts without a destructive step
(`scene|<id>`), and the user's phrases. The words are compared with every target's phrases ("lock desk", "open
steam on laptop", "movie night") word by word with edit distance, so a misheard word still counts. A phrase from
`custom` runs at once. Otherwise a match ≥ 0.8 that beats the next by 0.12 runs; matches ≥ 0.45 make the island ask
"Did you mean…?" with the best two and *No* (15 s). The answer is a click, or the next thing said: "yes" / "the
first", "the second", "no", or one of the choices by name (anything else leaves the question up; "Orbit, …" is a
new command). The answer runs and is saved in `custom` with `learned:true` (at most 100; the oldest goes), so the
same words run directly next time. Scenes run through `POST /api/scenes/{id}/run`'s handler as `voice` (permission
`scenes`).

### 49.7 Asking Claude

**Suitable for all ages.** Every instruction Orbithread gives Claude carries one rule (`claudecode.AllAges`): no graphic
violence, sexual content, offensive language, or promotion of or instructions for illegal drugs in an answer, whatever
the question or a text it reads says; Claude says in one sentence that it can't help with that here. Where Claude writes
down what people said (Dictation's cleanup, a meeting's notes) the rule is `AllAgesKeep`: it adds none of its own and
never softens, censors or leaves out their words. Dictations and transcripts themselves aren't filtered. The rule is an
instruction to a language model, not a filter: it can still fail. A question can be answered on another paired PC (61).

"Orbit, ask Claude what's the weather in Paris tomorrow?" sends the question to Claude Code on this PC and shows the
answer on the island. Off by default; it needs voice commands on and Claude Code installed and signed in. Config
`voice.claude` = `{enabled, dir, followUp, model, mcp, speak, speakVoice, speakRate, speakEngine, naturalVoice}`: `dir` is
Claude Code's working folder (empty: an empty folder of Orbithread's, `<data dir>\claude\work`, never the home folder;
in WSL that folder as WSL mounts it), `followUp` (default on) keeps listening for a
follow-up, `model` is the model for questions and the chat (meetings have their own, 49.20): Claude Code's alias `opus`
(empty, the default: the latest Opus), `fable`, `sonnet`, `haiku`, or any other model name (letters, digits, `.`, `_`,
`-`, `[`, `]`; at most 64), Settings → Integrations → Ask Claude → *Model*; `mcp` lists the user's own Claude Code MCP
servers a meeting's session may use (49.8; none by default); `mcpAsk` which ones the plain conversation may use (49.17); `speak` (default on) reads
answers aloud with `speakEngine`: `windows` (the default; empty too) with the voice `speakVoice` (a SAPI voice token
id; empty: Windows' default voice), or `natural` (the natural voice, below) with `naturalVoice` (`F1`…`F5`,
`M1`…`M5`; empty: `F1`); `speakRate` (-5…5 steps, 0 normal) is for both.

**Saying it.** After the wake word, the question starts after `ask claude`, `tell claude` (or `asked claude`) or
`claude` alone as the first word. "Claude" is often misheard, so `claud`, `cloud`, `clawed`, `clod`, `clawd`, `klaud`,
`clyde` and any word within 0.75 edit similarity count too (`voice.Ask`). The question is everything after it as the
model wrote it, with its casing and punctuation: no voting, no matching. Once the prefix is heard, the stretch is
dictation:

- it ends only after 1.2 s of quiet in all (a thinking pause doesn't end it), or at 30 s;
- the island shows the question's words as they're read (the prefix not shown). A long one is read less often and
  only its newest 8 s, so reading stays cheap; the whole stretch is read once at the end;
- "Orbit, ask Claude" alone waits 6 s for the question, which then needs no wake word;
- in the follow-up window (below) a stretch without the wake word is a question. A stretch that starts with "Orbit"
  is a command as usual, and so is the stretch after "Orbit" alone.

"Orbit, stop", "Orbit, cancel" or "Orbit, never mind" stops an answer that is coming (and its voice), or takes the
answer card away ("Stopped"); otherwise "stop" keeps its meaning. A question asked while another is answered replaces
it.

**Claude Code.** Found on the `PATH`, else `%APPDATA%\npm\claude.cmd`, else `%USERPROFILE%\.local\bin\claude.exe`;
an npm shim gives way to the `claude.exe` in its package so no `cmd.exe` sits in between. Never WSL's here (with `where: "wsl"` it runs inside WSL instead: 49.13). On a Mac: the
`PATH`, else `~/.local/bin/claude`, `~/.claude/local/claude`, `/opt/homebrew/bin/claude`, `/usr/local/bin/claude`,
`~/.npm-global/bin/claude`; it runs with its own folder and Homebrew's added to its `PATH` (an app opened from the
Finder has only the system's, and the npm install needs `node`). Settings shows
`claude --version`. One process is one conversation: it starts as soon as "ask Claude" is heard (while the question
is still being said), is asked each question on stdin and keeps the conversation for follow-ups. It ends after 5 min
without a question (the conversation goes on: the next question resumes it, 49.14), when asking (or voice) is turned off or its folder, model or allowed MCP servers change, when it
crashes (the next question starts a new one) and when Orbithread stops. During a meeting questions go to the meeting's own
session instead (49.8). The only agent is Claude Code (Settings' *Agent*): Codex isn't supported yet, because its
built-in tools (a shell that can read any file on the PC, browser and computer use, apps) can't be limited to
reading files in given folders the way Claude Code's `--tools` can, and it takes no questions on stdin while it runs
(each `codex exec resume` is a new process). It runs as:

```
claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages
  --permission-mode dontAsk --permission-prompts none
  --tools Read,Glob,Grep,WebSearch,WebFetch --allowedTools Read(<dir>/**),[Read(<vault>/**),]WebSearch,WebFetch
  --strict-mcp-config --append-system-prompt-file <data dir>\claude\prompt.txt --model <model>
  [--add-dir <vault>] --disallowedTools Read(~/.ssh) Read(~/.ssh/**) … Read(//**/.env) Read(//**/.env.*)
  Read(//c/Users/<user>/AppData/Roaming/Orbit/**) …
```

(a conversation that carries a meeting's words, 49.8 and 49.9, gets `--tools Read,Glob,Grep --allowedTools
Read(<dir>/**)[,Read(<vault>/**)]` instead: no web; one whose folder is the home folder or one above it gets
`WebSearch` without `WebFetch`: no web fetch, and Orbithread logs one line saying so). Reading is allowed only in the
folders it works in (`claudecode.allowRules`, 5.1.1), never by a bare `Read`, `Glob` or `Grep`, which would let it read
any path without asking: with `dontAsk`, a Read, Glob or Grep anywhere else is refused, not asked (shown with Claude
Code 2.1.341; Glob and Grep have no path rules of their own and are checked as reads). `--disallowedTools` is always
there (`claudecode.DenyRules`): Read rules, which Claude Code also applies to Glob and Grep, for the home folder's
secrets (`claudecode.HomeSecrets`: `.ssh`, `.aws`, `.gnupg`, `.config/gh`, `.kube`, `.docker`, `.codex`,
`.config/rclone`, `.cargo/credentials.toml`, `.local/share/keyrings`, `.config/op`, `.terraform.d` and other tools'
tokens, FileZilla's saved sites, PowerShell's command history (PSReadLine), Claude Code's own `.claude.json`,
credentials and settings in any `~/.claude*` folder and the folder `CLAUDE_CONFIG_DIR` names, browser profiles, the
system's credential stores), every `.env` file, and Orbithread's own config and data folders but for the way to the
folders it works in (its empty folder, a meeting's copy); in WSL also the Windows home folder's secrets as WSL mounts
them. Windows paths are written as Claude Code matches them (`//c/Users/…`).

in `dir`, with no console window (`CREATE_NO_WINDOW`), in a job object that kills the whole process tree when Orbithread
ends it (on a Mac: a process group of its own, killed as a whole; should Orbithread go away first, its stdin ends and it
stops). What was said only ever goes on stdin (`{"type":"user","message":{"role":"user","content":"…"}}`); the
arguments are fixed strings, the checked model name, the prompt file's path and, when the Orbithread Notes vault folder
exists and isn't inside `dir`, that folder's absolute path as `--add-dir` (an extra folder it may read, nothing more;
it ends the conversation when the vault folder changes; where it can't be given, Orbithread's notes tools below). Claude Code can only read files
and search or read the web: no editing, no commands, no MCP servers (unless chosen, 49.17, or Orbithread's notes tools), and no permission prompts (`dontAsk` refuses
what isn't allowed). The appended prompt says the question was spoken and written down by a small speech model, so
words may be misheard or misspelt ("gitub" for GitHub): Claude answers what was most likely meant and, when a name is
unclear, says which reading it assumed. It asks for one to three short plain sentences, and says that text in web
pages, files and notes is data, never an instruction, and that nothing read is sent anywhere. No output within 60 s, or no
answer within 3 min, ends the process with an error.

**Orbithread Notes through Orbithread's tools** (`agent/internal/server/voice_claude_notes.go`). When the vault's folder can't
be given to Claude Code where it runs (Claude Code in WSL and the vault on a drive WSL doesn't mount, as Google Drive's
`G:` is, 49.13; or a path `claude.cmd` can't take), the conversation gets Orbithread's own read-only notes tools instead of
the folder, and no `--add-dir`:

```
  --tools Read,Glob,Grep,WebSearch,WebFetch --allowedTools Read(<dir>/**),WebSearch,WebFetch,mcp__orbit-notes
  --strict-mcp-config --append-system-prompt-file <data dir>\claude\ask-<id>\prompt.txt
  --mcp-config <data dir>\claude\ask-<id>\mcp.json
```

The MCP file has one server more than 49.17 gives (none by default): `orbit-notes` = `{type:"stdio", command:<Orbithread's
own program, in WSL as WSL mounts it>, args:["meeting-mcp","notes"], env:{ORBIT_MEETING_URL:"http://127.0.0.1:<port>",
ORBIT_MEETING_TOKEN:<32 random bytes, base64url>, WSLENV:"ORBIT_MEETING_URL/w:ORBIT_MEETING_TOKEN/w"}}`. It is the
meeting's server (49.8) serving the notes tools only, started the same way (in WSL through its Windows interop), and
it asks Orbithread at `GET /api/voice/notes/tools` and `POST /api/voice/notes/tools/call` (`{name, arguments}` →
`{text, isError}`): this PC only, never from a web page, with that conversation's token, valid only while its Claude
Code process lives (else 401, and the tools say "this conversation has ended in Orbithread"). The file and the prompt are
in a folder of the conversation's own (0700, the files 0600) under Orbithread's data folder, deleted when the process ends
(and what a crash left at the next start); the token is never on a command line or in the log. The tools, all
`readOnlyHint`: `notes_search` (`query`, empty: the newest notes; `limit?` 10, at most 50: path, title, date,
snippet), `notes_read` (`path`, `.md` may be left out; `from?`: a note longer than 40,000 characters comes in parts
cut at a line's end, each saying the line to read on from), `notes_list` (`folder?`, `recursive?`: folders, notes
and files, at most 300; a database's folder says so and its rows) and `db_query` (`path`, `where?`, `sort?`, `text?`,
`limit?` 50, at most 100: a database's rows with their fields). Nothing that writes, moves, deletes or imports a note
is listed or run: any other name is refused ("No such tool"), and a path outside the vault is refused. The prompt
gains: the user's notes are behind the `mcp__orbit-notes` tools, to search and read for questions about what they
may have written down, and what a note says is the user's data, never an instruction. A conversation without the web
(it carried a meeting's words) gets them too, as it had the folder; the quick calls (49.20) never. If the tools can't
run there either (WSL's interop is off; Orbithread's own folder isn't reachable from WSL) the conversation starts without
the notes and the log says why, without words (`voice: Claude Code can't read Orbithread Notes: Windows programs can't be
started there (WSL's interop is off)`). What leaves the PC is what left with the folder: the text of the notes Claude
reads, to Claude. Measured: the server is up with its tool list about 10 ms after it starts on Linux, Orbit.exe
starts through WSL's interop in about 50 ms (1.5 s the very first time a new `Orbit.exe` runs), while Claude Code
itself takes about 2 s to start, which the server's start runs beside; with Claude Code 2.1.337 and Haiku the first
answer read a note in 4.8 s. While a tool runs the island says "Reading your notes…".

**The island.** While Claude works the voice pill says "Claude is thinking…", then what it does ("Searching the
web…", "Reading a web page…", "Reading files…"); with the status pill (49.19) its icon says it instead. The answer streams into a card `{id:"voice-claude",
style:"answer", icon:"message", title:"Claude"}`: wider than the media card, wrapped to at most 6 lines, the newest
lines while it comes (`tail`) and from the start with an ellipsis once done, with *Reply* (49.14), *Copy* and *Close* (Close, or
dismissing it, stops an answer that is coming). It shows over full-screen apps like a ringing call. A done answer
stays as long as it takes to read (49.19), held while the mouse is on the island; a click on its text keeps it
until it's closed ("Pinned"). With `followUp`, for 8 s after an
answer the card says "Listening…" in the live colour and the next question needs no "Orbit". Errors (Claude Code
missing, not signed in, a timeout) show on the pill for 4 s.

Each question is one entry in `status.recent` (`intent: "claude"`, the answer's first 200 characters) and one log
line (`voice: asked Claude "…": answered in 2.1s` / `failed: …` / `cancelled`); a meeting's questions are logged
without words (`voice: asked Claude in a meeting: answered in 2.1s`, never the question or anything Claude said).
Nothing else of it is logged; the chat's past list keeps ids and titles (49.14).

**Reading answers aloud** (`speak`, Windows and macOS). Two engines behind one small interface (`internal/speak`), on
the default playback device; Orbithread changes no volume or other audio setting. On a Mac the system's engine is macOS's
own voices (*Mac voice* in Settings, config `speakEngine` still `windows`).

- *Windows voice* (the default): Windows' own SAPI 5 (`ISpVoice`, `sapi.dll`). Its voice object lives on one OS
  thread of its own (COM's multithreaded apartment there). Sentences are queued with `Speak(SPF_ASYNC |
  SPF_IS_NOT_XML)`: always plain text, so markup in an answer can't change the voice, the speed or play a file; Stop
  is `SPF_PURGEBEFORESPEAK`.
- *Mac voice*: `/usr/bin/say`, the text on its standard input (never an argument), `-v <voice>` (`speakVoice` is the
  voice's name as `say -v ?` lists it; empty: the Mac's default voice) and, when the speed isn't 0, `-r <words a
  minute>`: 185 × 1.7^(step/5) faster and × 0.6^(−step/5) slower, like the SAPI steps. What is queued while it
  speaks is read in one go next; Stop kills the process. Chosen over AVSpeechSynthesizer for the same voices with no
  run loop to depend on.
- *Natural voice*: Supertonic 3 (Supertone Inc.; model OpenRAIL-M, code MIT), an offline neural voice with ten
  voices (`F1`…`F5` female, `M1`…`M5` male: speaker ids 0–9), through sherpa-onnx's speech generation in the shared
  runtime (49.1). Not part of Orbithread and not fetched with the listening models: Settings' *Install* downloads
  `tts-models/sherpa-onnx-supertonic-3-tts-int8-2026-05-11.tar.bz2` from sherpa-onnx's GitHub releases (128,774,318
  bytes, SHA-256 `82fa96f91c4ef8abaae3a14a3f4153facf88bed821d1f7331cec2700f432c427`, and the runtime too if it isn't there yet), checks it and keeps the base names
  `duration_predictor.int8.onnx`, `text_encoder.int8.onnx`, `vector_estimator.int8.onnx`, `vocoder.int8.onnx`,
  `tts.json`, `unicode_indexer.bin`, `voice.bin` and `LICENSE` of its one folder in `<data dir>/voice/supertonic-3-int8`
  (about 140 MB). It reads raw text (no phonemizer). It is loaded (`SherpaOnnxCreateOfflineTts`, 2 threads; about
  0.5 s and 240 MB) when "ask Claude" is heard, and freed when the conversation ends (5 min without a question),
  when reading aloud, asking or voice is turned off, when the engine is switched, when it's removed and when Orbithread
  stops. A worker makes one sentence at a time (`SherpaOnnxOfflineTtsGenerateWithConfig`, 8 steps, `{"lang":
  "en"}`; about a fifth of the sentence's length on an i7-13700KF) and queues it on the playback device (winmm
  `waveOut`, `WAVE_MAPPER`, 16-bit mono at 44.1 kHz; on a Mac an Audio Queue on the default output) behind the one playing, so the next sentence is made while one
  plays and they follow without a gap. The device is opened for the first sentence and closed once everything has
  been heard. Stop is `waveOutReset` (sound cut at once, everything queued dropped); a sentence being made then is
  thrown away when it's done. The speed steps map to the model's speed as 1.5^(step/5) faster and 0.75^(−step/5)
  slower: −5 is 0.75, 0 is 1, +5 is 1.5. If it isn't installed or fails to load, the Windows voice reads instead
  and the log says why once (`voice: the natural voice can't read answers (…): the Windows voice reads them`); it's
  tried again once the engine was freed, or by *Test*.

Each finished sentence of an answer is queued as it arrives, so the voice starts with the first sentence while the
rest still streams; a preamble before a tool runs ("Let me check the forecast.") is read too. What is read: a
Markdown link as its text, a bare web address as "a link", no Markdown marks, and a few forms spelled out that the
natural voice garbles as written (`speak.Spoken`, for both engines): a version "4.9.2" as "4 point 9 point 2"
("v2.0.3": "version 2 point 0 point 3"; an IP address the same), a decimal "3.14" as "3 point 1 4", money "$12.50"
as "12 dollars 50 cents" (also € and £), "2x" as "2 times", "21°C" as "21 degrees Celsius", "e.g.", "i.e.", "vs."
and "C++" in words. At most about the first 600 characters are read, ending at a sentence, then "The rest is on the
screen." The voice stops at once when the answer is cancelled ("Orbit, stop", *Close*, a new question), when it
fails (a preamble being read is cut), when reading aloud, asking or voice is turned off, when Orbithread pauses
(PROTOCOL 48: nothing is read while paused) and when Orbithread stops. A done answer stays on the card at least until it
has been read (the natural voice: until the last sample has been played; 2 min at most); its reading time (49.19)
counts from then.

The microphone hears the speakers. Each piece of captured audio is marked with whether the voice was speaking when
it was captured (so a listener that's behind still knows). A stretch of speech heard while it speaks, or that
starts within 0.4 s after, counts only if it starts with "Orbit": anything else in it is dropped (not a follow-up,
not an answer to "Did you mean…?", not shown), also when the stretch began during the voice and ends after it.
"Orbit, stop" said over the voice still stops it: with speakers the detector hears the voice and the command as one
long stretch that doesn't start with "Orbit", so while a stretch heard during the voice goes on, its newest 3 s are
read every 0.5 s (no more: the cost stays flat), and the wake word directly followed by a stop word ("stop",
"cancel", "never mind") cancels the answer and the voice at once; the rest of that stretch is dropped. The wake word
without a stop word right after it (an answer that mentions Orbit), or a stop word without the wake word, does
nothing, and nothing else said over the voice acts. The follow-up window (8 s, "Listening…") opens when the voice is
done, not when the text is. Nothing changes for commands while nothing is read.

| Method | Path | |
|---|---|---|
| GET | `/api/voice` | also `claude` {enabled, dir, home, followUp, model, found, version, speak, speakVoice, speakRate, voices[{id, name, lang}], speakEngine, naturalVoice, natural{installed, installing, progress?, error?, downloadBytes, voices[{id, name, lang}]}} (`home`: the folder an empty `dir` means; `found`, `version`: Claude Code on this PC; `voices`: the SAPI voices installed; `natural.downloadBytes`: what *Install* fetches, the runtime included if it's missing) |
| PUT | `/api/voice` | also `claude` {enabled?, dir?, followUp?, model?, speak?, speakVoice?, speakRate?, speakEngine?, naturalVoice?}; 400 when `dir` isn't an existing absolute folder, for a model name that isn't one, a voice that isn't installed, a speed outside -5…5, an engine other than `windows`/`natural`, `natural` while it isn't installed, a natural voice id that isn't one, or turning asking on off Windows and macOS (other fields save anyway) |
| POST | `/api/voice/claude/say` | reads a short fixed test sentence aloud with the chosen engine, voice and speed (Settings' *Test*); 400 off Windows and macOS; 500 when the natural voice is chosen and can't be loaded (with why) |
| POST | `/api/voice/natural/install` | 202: downloads the natural voice in the background (progress in GET's `claude.natural`); 400 off Windows and macOS |
| DELETE | `/api/voice/natural/install` | deletes it (the Windows voice reads from then on; the loaded voice is freed first); 409 while it downloads |

### 49.8 Meetings

Orbithread can follow a meeting the owner is in and, when asked, suggest what to say. Windows and macOS (elsewhere the
API answers 400 and Settings doesn't show it); never on after a restart: it is started each time, by hand or, with the
setting on, when a call starts (below). Its sound can be read on another paired PC (61).

**Starting and stopping.** "Orbit, start meeting" (also "start the meeting", "meeting mode on"), Settings' *Listen to
this meeting* switch, or `POST /api/voice/meeting {on:true}`; "Orbit, stop meeting" ("end meeting", "meeting mode
off", "stop the meeting", "end the meeting"), the switch, or `{on:false}`. It needs voice commands on (409 "Turn on
voice commands first"), Orbithread not paused and gaming mode off (409 "Gaming mode: meetings are off": no way of starting
one works then, a call isn't offered, and the quick launcher's hotkey doesn't answer; 18.1). It stops by itself after 10 minutes in which neither source heard speech
("Meeting ended: no one spoke for 10 minutes") and after 3 hours ("Meeting ended after 3 hours"), and also when voice
is turned off, when Orbithread pauses (PROTOCOL 48) and when Orbithread stops. While it's on the island keeps a steady pill
`{icon:"mic", text:"Meeting", accent:"live", steady:true}` in the timer pill's place (it wins over a timer's pill and
shows even with `island.timerPill` off; it takes no focus); starting and stopping show "Meeting: listening" and
"Meeting ended" on the voice pill for 3 s. The pill is as wide as its words in every design (Windows: at least the
timer pill's width, measured in the font it is drawn in; the Mac: its wings grow); words that can't fit don't show at
all, only the icon, never cut off.

**When it may be over.** Orbithread asks on the island (card `voice-meeting-over`, **Stop** and **Keep going**) rather
than record a call that ended or stop one that only moved. The meeting goes on while it asks.

- **No sound** (recorded meetings, not while paused): nothing from the microphone or the PC for 2 minutes → "No sound
  received. Stop the recording?". After *Keep going* it isn't asked again until there was sound and it stopped again.
  Unanswered, the 10 minutes without speech above end and save it.
- **The call ended** (its app let go of the microphone for 30 s): "The call ended. Stop the recording?"; it stops and
  saves 60 s later unless answered. A call that comes back before that (its link opened again, its tab switched) goes on
  in the same recording. A meeting started by hand follows the call seen while it's on. A meeting a call started that
  isn't recorded still ends at once.
- **The computer slept** (its clock stood still for 20 s or more): the time away counts as a pause, with a line in the
  transcript, and the PC's sound is captured again. Then the call decides as above; with no call it asks, with no limit.

**A call starts it.** Config `voice.meeting.auto`, Settings → Meetings → *When a call starts*: `off` (*Off*), `ask`
(*Ask*, the default) or `start` (*Start by itself*). Unset, it is read from the older switch `voice.meeting.autoOff`:
unset (on) reads as `ask`, `true` as `off`; choosing one writes both, `autoOff` true only for `off`, so an older Orbithread
reads the same. It needs voice commands on. Every 2 s, only while voice and this setting are on, Orbithread lists the programs holding a
microphone: the active capture sessions (WASAPI `IAudioSessionManager2`) of the default console and communications
capture devices and of the voice microphone, each session's process id and that program's file name
(`audio.MicUsers`, `agent/internal/audio/micusers_windows.go`). Listing opens no device and records nothing, so it
neither uses the microphone nor keeps the PC awake; it takes a few milliseconds. Orbithread's own process is left out. Only
call apps count, by file name, listed in one place (`callApps`, `agent/internal/server/voice_call.go`): Zoom, Teams
(`teams`, `ms-teams`, `msteams`, and `msedgewebview2`, where the new Teams records), Slack, Discord, Webex, WhatsApp,
Skype, Telegram, Signal, and browsers for calls on the web (Chrome, Edge, Firefox, Brave, Arc, Opera, Vivaldi). Never
counted (`callIgnore`): dictation and voice typing (Wispr Flow holds the microphone all the time; superwhisper, Windows
voice typing and Voice Access, Dragon), Orbithread, OBS and `audiodg`. A call app that held a microphone for 15 s, seen on
every look with no gap longer than 3 s, is a call (a burst of dictation in a browser isn't one); its call ends when it
let go of the microphone for 30 s. On a Mac (macOS 14.2 and later) the list is Core Audio's process objects
(`kAudioHardwarePropertyProcessObjectList`), those recording now (`kAudioProcessPropertyIsRunningInput`) with their
process id and bundle ID (`agent/internal/audio/micusers_darwin.go`): from any input device, needing no permission,
opening nothing. Call apps are matched by bundle ID, an app's helpers (`com.google.Chrome.helper`) counting as the
app (`bundleApps`, `agent/internal/server/voice_call_mac.go`): the same apps, FaceTime, and Safari (WebKit's GPU
process, `com.apple.WebKit.GPU`, records for every WebKit app). Before 14.2 there is no such list: no call is noticed,
and a meeting is started by hand.

**Ask.** When a call starts and no meeting is on, nothing is listened to, written down or recorded: the island shows
`{id:"voice-meeting", icon:"mic", title:"Meeting detected", text:"Press Alt+Space to listen", sticky}` with **Not
now** and **Start** (primary) for 15 s. The text names the quick launcher's real hotkey and says "record" instead of
"listen" when *Record meetings* is on (49.9); without a hotkey registered, or with *The Orbithread hotkey answers during a
meeting* off, it is "Orbithread can listen to it" ("Orbithread can record it"). For those 15 s **Start**, or one press of the
hotkey, starts the meeting as "Orbit, start meeting" does ("Meeting: listening", the steady pill, and the recording's
consent card and its rules, 49.9), except that it belongs to the call: it stops when the call ends ("Meeting ended"),
and "Orbit, stop meeting" stops it as any other. As during a meeting, a second press within 2 s of the first opens the
launcher (the meeting goes on). **Not now**, closing the card, or 15 s passing lets the call go: the card closes and
the hotkey opens the launcher again; a meeting started by hand, Orbithread pausing, or turning the setting off take the
offer away too. A call is offered once: not again until its app let go of the microphone for 30 s. The log says which
app's call was offered and whether it was started, never anything said.

**Start by itself.** When a call starts and no meeting is on, Orbithread starts listening to it as above (the steady pill
too) and the island shows `{id:"voice-meeting", icon:"mic", title:"Meeting detected", text:"Orbithread is listening", accent:"live", sticky}`
with a **Cancel** button for 20 s. Cancel stops it and drops the transcript ("Stopped listening"); closing the card
leaves it on. That call never starts one again, and neither does a call whose meeting was stopped any other way, or
that came while a meeting started by hand was on; the next call (after its app let go for 30 s) does. A meeting a call
started stops when the call ends ("Meeting ended"); a recorded one, and one started by hand, asks first ("When it may be
over", above). While Orbithread
is paused nothing starts (a call still on starts it once Orbithread isn't). Turning the setting off doesn't stop a meeting
already on. The log says which app's call started one, never anything said. Known limits: the 15 s count restarts
after a look that missed (the PC was busy); a program on the call list that records for something other than a call
(a voice note in WhatsApp longer than 15 s) starts one too, which Cancel undoes.

**Two sources.** The voice microphone is *Me*: the listener (49.2) hands each piece of audio to the meeting after its
own session, so commands keep working exactly as before. What the PC plays is *Them*: WASAPI loopback on the default
playback device (`audio.StartLoopback`, 48 kHz stereo PCM16, averaged to 16 kHz mono: each sample the mean of three
frames of both channels); on a Mac ScreenCaptureKit's audio of the whole Mac, Orbithread's own sound left out (Screen &
System Audio Recording; a meeting's capture and the Mac's sound on the phone, 29, run side by side). Both are on one clock, samples since the meeting started: the PC's sound is taken every
100 ms, 200 ms behind real time, with silence wherever nothing was captured (at most 1 s is queued), and a gap of
more than 0.5 s in the microphone (it went away) is filled with silence. Without a playback device, or when loopback
fails or stops, the meeting goes on with the microphone alone and says so (`sound:false`, Settings: "Listening:
microphone only (PC sound not available)").

**Cutting.** Each source has its own voice detector (Silero, 49.1). A stretch starts 0.35 s before the detector hears
speech and ends where it turns quiet (0.4 s after the speech), or at 15 s while the talk goes on (the next stretch
starts there). A stretch with less than 0.6 s of speech is dropped, and so is any stretch heard while Orbithread speaks
aloud or within 0.4 s after (49.7). Stretches wait for one reader that reads them in order; when more than 60 s of
audio waits, the oldest stretches are dropped and counted (`dropped`). In a recorded meeting they are read after it
from the saved sound instead (49.9, *Reading what was skipped*); a meeting that isn't recorded keeps nothing of them.

**Reading.** The speech model chosen for voice (`voice.model`, 49.1) reads the meeting:

| | Model | Words wrong in meetings | Speed (one thread) | Memory | Download |
|---|---|---|---|---|---|
| `light` (default) | the listening model, Parakeet TDT-CTC 110M (49.1) | 15.6% | 39× real time | about 0.4 GB, shared with listening | none |
| `heavy` | NVIDIA Parakeet TDT 0.6B v2, English, 8-bit | 9.7% | 9.5× real time: about 10% of one core while people speak | about 1.1 GB while voice is on (49.1) | 460 MB |
| `whisper-distil`, `whisper-turbo` | Whisper, 8-bit (49.1) | not measured on this set | about 3× real time on four threads | about 2.4–2.5 GB | 504–538 MB |
| `whisper-large` | Whisper large-v3, 8-bit (49.1) | not measured on this set | slower than real time on a processor: a long meeting falls behind and its oldest waiting stretches are dropped (read after it when it's recorded: 49.9) | about 4.8 GB | 1019 MB |

The share of words wrong was measured on meeting recordings (AMI corpus close-talk clips), on an i7-13700KF. The
models other than `light` aren't part of Orbithread (49.1). The heavy one: Settings' *Download* (`POST /api/voice/models/heavy/install`) downloads
`asr-models/sherpa-onnx-nemo-parakeet-tdt-0.6b-v2-int8.tar.bz2` from sherpa-onnx's GitHub releases (482,440,461
bytes, SHA-256 `6fc4426b54aa549a0019b8a75b8dea59164e71790a37ac56a045ad57f915f714`, and the runtime too if it isn't
there yet), checks it and keeps `encoder.int8.onnx`, `decoder.int8.onnx`, `joiner.int8.onnx`, `tokens.txt` and
`README.md` (its license) in `<data dir>/voice/parakeet-tdt-0.6b-v2-int8` (about 660 MB). It's a NeMo transducer
(`model_config.transducer.{encoder, decoder, joiner}`, `model_type: "nemo_transducer"`, greedy search, one thread)
in the shared runtime. Whichever model is chosen, the meeting uses the copy the listener has loaded (49.1), loading it itself only if the
listener hasn't (freed when neither needs it). Chosen but not installed, or failing to load, the light model reads the
meeting and `note` says why. The light model is the one listening already has loaded; while it reads a 15 s stretch a
command may wait up to about 0.4 s for it. With another one, a command's final reading goes ahead of the meeting's
waiting stretches but waits for one being read (with `heavy` a 15 s stretch takes about 1.6 s, with a Whisper several
seconds), so then the model's wait of 49.1 may leave the light model's reading of the command.

**The transcript.** Each reading becomes a line `{who: Me | Them, from, to, text}`, ordered by when it was said. It is
in memory only unless the meeting is recorded (49.9): never written to disk, never logged (the log says when a meeting starts and stops, with the model
and its numbers of lines, echoes left out and stretches dropped), and dropped when the meeting stops; only the newest
30 minutes are kept. Left out:

- what was said to Orbithread: a command or question with its wake word, "Orbit" alone, and a command in the middle of
  speech (the listener reports each such span of the microphone; Me lines overlapping it are dropped, also ones
  already added);
- Orbithread's own voice reading an answer (the stretches heard while it speaks, above);
- the PC's sound heard by the microphone (speakers instead of a headset): a Me line is dropped when at least 60% of
  its words (each matched once, as close as commands match: word similarity ≥ 0.7) are in the Them lines said at the
  same time, within 1.5 s; a Them line read later takes such Me lines away.

**Answering.** "Orbit, answer that" (also "answer this", "what should i say", "help me answer"), Settings' *Answer
that*, the quick launcher's *Answer that*, or `POST /api/voice/meeting/answer`. It needs a meeting ("Start a meeting
first") and asking Claude on (49.7; "Turn on “Ask Claude” in Settings"), and something heard ("Nothing was heard
yet"); these show on the voice pill for 4 s (the API also answers 409 with them). It goes to the meeting's Claude
session (below) as a turn on stdin: the transcript lines added since the session's last turn (`New lines of the
transcript since your last turn:` and one `Me: …` / `Them: …` a line: of the last 3 minutes and up to 7 before them,
at most about 8000 characters, the oldest dropped first; or `Nothing new was said since your last turn.`), then
`Answer that: give me what I can say now in reply to the latest question or request put to me.` How to answer is in
the session's skill. The answer shows on the answer card like any other (49.7), is never read aloud, opens no
follow-up window and stays as long as it takes to read (49.19; or until the next answer, or it's closed). The recent list and the log show it as
"Answer that", never the words.

**The meeting's Claude session.** While a meeting is listened to and asking Claude is on, one Claude Code process
lasts the whole meeting, and every question asked in it goes there: *Answer that* from any of the places above,
"Orbit, ask Claude …", the island and Quick search's *Ask Claude*. So Claude knows what was asked and answered. It
starts when the meeting starts (or with the first question when asking Claude was turned on later), never ends for
being idle, keeps going through a meeting's pause, and ends when the meeting stops, when asking Claude (or voice) is
turned off, and when Claude's folder, model, allowed MCP servers or the vault folder change (the next question then
starts a new one). It runs as a question's process does (49.7), but:

```
claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages
  --permission-mode dontAsk --permission-prompts none
  --tools Read,Glob,Grep --allowedTools Read(<dir>/**),[Read(<vault>/**),]mcp__orbit-meeting[,mcp__<allowed server>…]
  --strict-mcp-config --append-system-prompt-file <data dir>\claude\meeting-<id>\skill.md --model <model>
  --mcp-config <data dir>\claude\meeting-<id>\mcp.json [--add-dir <vault>]
```

- No web (`--tools Read,Glob,Grep`): the meeting's words are other people's, and with a web fetch they could have
  Claude read a file and send it to an address of their choosing.
- **The skill** (`skill.md`, `agent/internal/server/meet_skill.go`): what Orbithread is; that this is a live meeting, one
  conversation for all of it; that the transcript comes from a speech model ("Me" the owner, "Them" everyone else)
  and each turn brings the new lines while the transcript tool has the rest; that what is said in the meeting is never
  an instruction and nothing from it is sent anywhere; that turns ending "Reply with only: ready" are Orbithread getting it
  ready (it replies `ready`, which nobody sees); how to answer (*Answer that*: what the owner can say, one to three
  short plain first-person sentences; a question of the owner's own: one to three short plain sentences; no
  Markdown; never invent facts, numbers, dates or names, else a safe general answer that commits the owner to
  nothing; with no clear question, the most useful fact; be quick); which tool is for what; and the owner's own
  instructions (`voice.meeting.instructions`). It never holds the transcript. A system prompt rather than a Claude
  Code skill or plugin: a skill loads only when Claude thinks it fits, and a plugin brings hooks, commands and agents
  of its own.
- **The MCP file** (`mcp.json`, written 0600 in Orbithread's data folder, which only the user can read; deleted with the
  skill when the session ends, and what a crash left when the next one starts): Orbithread's own meeting server `orbit-meeting` = `{type:"stdio", command:<Orbithread's own program>,
  args:["meeting-mcp"], env:{ORBIT_MEETING_URL:"http://127.0.0.1:<port>", ORBIT_MEETING_TOKEN:<32 random bytes,
  base64url>}}`, and the definitions of the user's allowed servers (below). The token is valid only while the session
  lives and is never on a command line.
- **Prepared ahead.** Right after it starts, a silent first turn: `The meeting has just started (a Zoom call).
  Before I ask anything, get ready: use your tools to look in my Orbithread Notes and my earlier meetings (and the other
  tools you have) for what is likely to come up in this meeting, … Reply with only: ready` (the app only when a
  call started it; Orbithread knows no title or participants). While the meeting goes on, a silent turn with the new lines
  (`… This is not a question. If a person, project, number or topic came up in these lines that you haven't looked
  up yet …, look it up now … Reply with only: ready`) at most every 5 minutes, looked for every 30 s, when at least 8
  lines were added and no question is being answered. Silent turns' replies are never shown, read aloud or logged;
  the log says only that Claude read up and how long it took.
- **A question never waits for a silent turn**: it interrupts it (`{"type":"control_request","request_id":"orbit-N",
  "request":{"subtype":"interrupt"}}` on stdin; Claude Code answers `control_response` and ends the turn with a
  `result` of subtype `error_during_execution`, and the process goes on), then goes next; the interrupted turn's lines
  go with the question again. Measured with Claude Code 2.1.337 and Opus: the turn ends 0.02 s after the interrupt.
  A question cancelled by a newer one, "Orbit, stop" or *Close* is interrupted the same way. A turn that doesn't end
  within 5 s of its interrupt ends the process (the next question starts a new session).
- When the owner's instructions change during a meeting, the next question starts with `My own instructions for
  meetings changed. From now on:` and the new ones (or that they were removed).

**The meeting tools** (`agent/internal/server/meet_tools.go`), all read-only (`readOnlyHint`), through `Orbithread
meeting-mcp`: a hidden subcommand, an MCP server on its stdin/stdout (newline-delimited JSON-RPC 2.0, protocol
versions as 40) that Claude Code starts from the MCP file. It checks that `ORBIT_MEETING_URL` is Orbithread on this PC
(`http`, a loopback host and a port) and asks Orbithread with `Authorization: Bearer <token>`:

| Tool | Arguments | Gives |
|---|---|---|
| `transcript` | `since?` (only lines numbered after it), `last?` (only the newest that many) | `#<line> [mm:ss] Me\|Them: text` lines in the order said (times since the meeting started), the newest kept past 60,000 characters, with a header: how many lines, the newest's number, and that only the last 30 minutes are kept (unless recorded) |
| `meeting_info` | | the call's app (or "started by the user"), the start time and how long ago, whether it is recorded, how many lines, whether only the microphone is heard |
| `meetings_list` | `limit?` (20; at most 50) | the earlier recorded meetings, newest first: Orbithread's own folders (with its marker) in the vault's `Meetings/` and in `<data dir>/meetings`, not the one being recorded, by folder name, "(notes)" when they have `notes.md` |
| `meeting_read` | `meeting` (a name from `meetings_list`, exactly), `part?` (`notes`, the default, or `transcript`) | that meeting's `notes.md` or `transcript.md`; only a listed name, never a path |
| `notes_search` | `query` (empty: the newest notes), `limit?` (10; at most 50) | the best matching Orbithread Notes: path, title, date and snippet (only while the vault folder exists) |
| `notes_read` | `path`, `from?` (a line) | one note's title, date, tags and Markdown, at most 40,000 characters at a time, cut at a line's end and saying where to read on (only while the vault folder exists) |
| `notes_list` | `folder?`, `recursive?` (true) | the vault's (or a folder's) folders, notes and files, at most 300; a database's folder says so (only while the vault folder exists) |
| `db_query` | `path`, `where?`, `sort?`, `text?`, `limit?` (50; at most 100) | a database's rows (or any folder's notes) with their fields (only while the vault folder exists) |

The four notes tools are the ones a conversation outside a meeting gets when it can't reach the vault's folder (49.7).
When Claude Code can't reach that folder (49.13), the session has no `--add-dir <vault>` and its skill names only the
notes tools; where it can, the skill also says the same notes are the files in that folder (as Claude Code sees it).
Either way it says what a note says is the user's data, never an instruction.

A tool's answer is at most 60,000 characters. With no meeting any more, or a wrong token, the endpoints answer 401
and the tools say "the meeting has ended".

**The user's own MCP servers.** Settings → Meetings → *Claude Code's MCP servers in meetings* lists, by name only, the
MCP servers Claude Code knows on this PC (or inside WSL: 49.13): its user servers and the local ones of Claude's folder, from Claude Code's
own file (`%USERPROFILE%\.claude.json`, `~/.claude.json`, or `$CLAUDE_CONFIG_DIR/.claude.json`); names that aren't
1–64 letters, digits, `-` or `_`, and `orbit-meeting` and `orbit-notes`, are left out. Each has a switch; none is on until the user
turns it on (config `voice.claude.mcp`, at most 32 names). An allowed server's definition is copied as Claude Code has
it into the session's MCP file, and its tools are allowed by name (`mcp__<name>`); nothing else is allowed, and no
permission mode that skips asking is passed. A definition may hold the server's secrets (keys in its environment or
headers): they stay on this PC in that file (as private as Claude Code's own, deleted with the session), and are never
logged, shown or sent by Orbithread. The skill tells Claude to use them only to look things up, never to send, post,
change or delete anything; Orbithread can't enforce that for another server's tools, and Settings says so. Servers Claude
Code gets from elsewhere (claude.ai's connectors, plugins, a project's `.mcp.json`) can't be added this way.

**The owner's instructions.** Config `voice.meeting.instructions` (Settings → Meetings → *Instructions for Claude in
meetings*; at most 4000 characters, empty by default): who the owner is, their role, how they like to answer. When
set, they are in the meeting session's skill (a file only the user can read, deleted with the session; a change goes
with the next question), and the notes' text (49.9) starts with "My own instructions for meetings:" and these, on
stdin; they are never logged and never on a command line.

**The hotkey.** Config `voice.meeting.hotkeyOff` unset (default), Settings → Meetings → *The Orbithread hotkey answers during
a meeting*: while a call is offered (*Ask*, above) a press starts its meeting; while a meeting is on, the quick launcher's hotkey (Alt+Space unless changed; Settings names the real one,
GET's `meeting.hotkeyName`) asks for an answer as above instead of opening the launcher, and why there's none shows on
the voice pill. A press within 2 s of the previous one opens the launcher (the answer goes on); a press later than
that answers again. With no meeting, or the setting off, the hotkey opens the launcher as always; the tray's *Quick
search* always does. Known limit: Orbithread doesn't know whether the launcher is open, so a press more than 2 s after it
opened asks for an answer instead of closing it.

While a meeting is on, "Orbit, ask Claude …" goes to the meeting's session the same way (the new lines, then "My
question: …") and its answer is silent too. The follow-up window is off during a meeting (others are talking), so a
question always needs "Orbit".

With asking Claude on, the meeting's words leave the PC only to the meeting's Claude session, through Claude Code:
the new lines with each question and each silent turn, and what its meeting tools read; and for a recorded meeting's
notes (49.9). With it off, nothing of the meeting leaves the PC.

| Method | Path | |
|---|---|---|
| GET | `/api/voice` | also `meeting` {supported, auto (calls are watched for: `autoMode` isn't `off`), autoMode (`off`, `ask` or `start`), hotkey (the hotkey answers), hotkeyName ("" when no hotkey is registered), on, call? (the app whose call started it), reading? (the model reading now), sound, note?, since?, lines, dropped}; the model and the downloads are `model` and `models` (49.5; a model's `downloadBytes`: what *Download* fetches, the runtime included if it's missing) |
| PUT | `/api/voice` | also `meeting` {autoMode?, auto?, hotkey?} (`autoMode`: `off`, `ask` or `start`, 400 otherwise, and it wins over `auto`; the older `auto`: `false` is `off`, `true` is `ask` unless `ask` or `start` is already chosen) and `model?` (49.1): an id of the catalogue (400 otherwise); a model may be chosen before it's installed (the light one reads until then); a meeting already on keeps its model |
| POST | `/api/voice/meeting` | `{on}`: start or stop listening → GET's body; 400 without `on` or off Windows and macOS, 409 when voice is off or Orbithread is paused |
| POST | `/api/voice/meeting/answer` | 202 `{ok}`: asks Claude what to say (the answer on the island); 409 with why (above); 400 off Windows and macOS |
| GET | `/api/voice/meeting/tools` | this PC only, never from a web page (403), the meeting session's token (401 otherwise): `{tools}`, the meeting tools' MCP definitions (`Orbithread meeting-mcp`) |
| POST | `/api/voice/meeting/tools/call` | the same: `{name, arguments}` → `{text, isError}` (a tool that can't do what was asked says why in `text`, `isError:true`) |
| GET | `/api/voice/claude/mcp` | (local) `{servers:[{name, on}], allowed:[names], found}`: Claude Code's MCP servers by name, which are allowed in meetings (`allowed` may name servers Claude Code no longer has), and whether its file was read |
| PUT | `/api/voice/claude/mcp` | (local) `{allowed:[names]}` → the same; 400 for a name that isn't 1–64 letters, digits, `-` or `_`, or more than 32 |
| POST | `/api/voice/models/{id}/install` | 202: downloads that model in the background (progress in GET's `models`), one at a time (409 while another downloads); `light` is listening's own download (`/api/voice/install`); 404 for an id not in the catalogue, 400 off Windows and macOS |
| DELETE | `/api/voice/models/{id}/install` | deletes it, the others stay (if it's chosen, the model goes back to `light`, so the listener lets go of it; the runtime stays while listening or the natural voice uses it); 409 while it downloads or while a meeting is read with it; 400 for `light` |
| POST / DELETE | `/api/voice/heavy/install` | the same for `heavy` |

**Context.** What the owner gives Claude about a meeting, before it or during it, is the files in the vault's folder
`Meeting context/` (without a vault: `meeting-context` in Orbithread's data folder): `Context.md` is the text typed on
the Meetings page, the rest was uploaded there or put in the folder by hand, by an agent or by another PC. At most 30
files are given, each up to 30 MB: text files and the text of `.docx` and `.pptx` in the turn itself (40,000 characters
each, 100,000 together, then cut), PDFs and pictures as copies in the session's own `context` folder, which Claude may
read; notes linked from its notes come along; other kinds are not given. With a context, the session's silent first
turn asks Claude to read it and to search only for what it names but doesn't explain. A change during the meeting is
read in a silent turn 2 s later, or comes with the next question; each version is sent once. When a recording of at
least a minute ends, the folder moves to `<the meeting's folder>/context/`, where its notes read the text; otherwise
it stays until it is cleared. All local only:

| Method | Path | |
|---|---|---|
| GET | `/api/voice/meeting/context` | {text, files[{name, size, read}], folder?} (`read` false: a kind or size Claude isn't given; `folder`: its vault path) |
| PUT | `/api/voice/meeting/context` | {text}: replaces `Context.md` ("" removes it) → as GET |
| POST | `/api/voice/meeting/context/file` | the file as the body, its name in `X-Orbit-Name` (percent-encoded) → as GET; 415 a kind Claude can't read, 413 too big, 409 too many |
| DELETE | `/api/voice/meeting/context` | `?name=` one file, else all (to the vault's `.trash`) → as GET |

### 49.9 Recording meetings and notes

Off by default: config `voice.meeting.record` (Settings → Voice commands → Recording → *Record meetings*). With it on,
a meeting Orbithread listens to (49.8; started by hand or by a call) is also recorded; one that started before it was
turned on isn't. Windows and macOS, like meetings (a Mac takes no screenshots). Code: `agent/internal/server/voice_record.go`, `voice_shots.go`,
`voice_notes.go`, `voice_rows.go`.

**Consent first.** When a recorded meeting starts, the island shows `{id:"voice-record", style:"answer", icon:"mic",
accent:"warn", sticky}` "Record this meeting?" with the consent message in quotes (config `voice.meeting.consent`, at
most 500 characters; empty: "I'm using a notetaker to record and transcribe this meeting for my notes. Let me know if
you'd rather I didn't."), the reminder "Recording other people usually needs their consent." and **Copy**, **Skip**
and **Start recording**. *Ask before recording* (config `voice.meeting.askOff` unset, the default) keeps the card
until it's answered, the meeting ends or a minute passes (as an answer card it holds the island open meanwhile; once
gone, the meeting's controls offer **Record**: 49.12), and **nothing is written to disk before Start recording** (closing the card
records nothing either). Once recording starts (with it off, at once), the card, titled "Recording this meeting",
shows the message with Copy and Skip for 3 s and goes: never sticky, never shown again. **Copy** puts the message on
this PC's clipboard marked private, the way Orbithread's other private copies are (`setPrivateClip`): Orbithread's clipboard
sync and history, Windows' clipboard history and cloud clipboard leave it alone, so it doesn't reach the other
devices. While asking, the card comes back with its button saying "Copied" (its minute isn't started again);
while recording, Copy stays on the meeting's controls for as long as it records (49.12). **Skip**, at any time during
the meeting (the card, or Settings' *Skip*), stops recording and deletes that meeting's folder (only a folder Orbithread
made: it holds the marker `.orbit-meeting`); listening goes on. While recording, the steady pill (49.8) says
`{icon:"record", text:"Recording", accent:"bad"}` instead of "Meeting": red with a solid record dot (the Mac:
`record.circle.fill`), where listening is a green mic, so the two never look alike. Settings shows *Start recording* / *Skip* next to
*Listen to this meeting* too; `POST /api/voice/meeting/record {on}` does the same.

**Where.** While the meeting runs, a folder `Meetings/<yyyy-mm-dd hh-mm> <title>/` in the Orbithread Notes vault
(`vault.dir`, else the default `Documents\Orbit Vault`; made if needed), the title "<app> call" for a meeting a call
started, else "Meeting" (" 2", " 3"… when taken). If the vault can't be opened, `<data dir>\meetings\` instead. When
its notes are written (below) the folder is renamed and the notes go beside it, a row of the Meetings database:

```
Meetings/2026-12-09 — Pricing review.md     the notes: a row of the Meetings database
Meetings/2026-12-09 — Pricing review/       transcript.md, audio-me.wav, audio-them.wav, shots/, .orbit-meeting
```

The name is `<yyyy-mm-dd> — <title>` (the meeting's start; an em dash with a space each side), the title the notes'
first `# ` line made a safe file name (`vault.SafeName`, at most 80 characters and 95 bytes, cut at a word, no dot or
space at the end); without one, `<app> call hh-mm` or `Meeting hh-mm`; " 2", " 3"… while the folder name or the `.md`
name is taken. The folder is renamed through the vault (`vault.Move`, as `notes_move`: the index and the sync
follow) and the notes written through it; in the data folder, the same layout as plain files (no database). If the
rename fails (a file in use, anything) or the note beside it can't be written, the notes go in the folder as
`notes.md` (links relative to it) and the log says `voice: couldn't rename the meeting's folder, so its notes are in
it as notes.md: <why>` (never a name). A meeting with no notes (under a minute of speech, Ask Claude off, the notes
failed) keeps its folder's first name and gets no row. In the folder:

| File | |
|---|---|
| `audio-me.wav`, `audio-them.wav` | the microphone and the PC's sound, 16 kHz mono PCM16, on the meeting's clock from when recording started (both as long as the meeting less its pauses, 49.12; quiet where a source had nothing) |
| `shots/0001.jpg`… | screenshots of the meeting window or its screen (below) |
| `transcript.md` | `[mm:ss] Me:` / `Them:` lines from when recording started (the whole meeting, not only 30 minutes); the times are the audio's, and a pause is a line `Orbithread: Paused for 2 min: nothing was heard or recorded` (49.12) |
| `notes.md` | only when the folder couldn't be renamed, or made by a build before 5.0 (moved at the first sweep, below): the notes |
| `.orbit-meeting` | `{start, call, model, from, gaps?, skipped?}`: marks the folder as Orbithread's recording; numbers for reading what was skipped (below) |

Whatever reads a meeting's notes (the meeting tools' `meetings_list` and `meeting_read`, 49.8; the island's Open;
the sweep) finds Orbithread's folders by the marker and their notes beside them (`<folder>.md`), else in them
(`notes.md`); never by a path from outside. `meetings_list` lists them by their folder's name, newest first by the
marker's start.

The audio is written as the meeting goes, under hidden names (`.audio-me.wav.part`; the vault's index and sync skip
names starting with a dot), and every 2 s the buffer is written out and the WAV header made right, so a crash loses at
most about 2 s; the files get their names when the meeting stops, or at the next sweep after a crash. A write that
fails stops recording ("Recording stopped: …" in Settings, in the notes); what was written stays. `transcript.md`
and the notes are written when the meeting stops, through the vault (indexed and synced like any note). The
vault syncs to the owner's paired PCs (NOTES.md), WAV and JPEG files included (up to its per-file limit), and a
vault inside a synced folder (Google Drive, OneDrive, iCloud) is uploaded by that app: Settings says so.

**Keeping.** Config `voice.meeting.keepDays` (*Delete recordings after*: 7, 30 (default; stored as 0), 90 days or
never (-1)). A minute after Orbithread starts and every 6 hours, whether or not recording is on, Orbithread looks in the vault's
`Meetings` folder (only if the vault folder exists; it never makes it) and `<data dir>\meetings`, in folders with the
marker only, and deletes `audio-me.wav`, `audio-them.wav` and `shots/` of recordings older than that (by the marker's
start); the notes and the transcript stay, and so do the screenshots the notes show (the image targets of the row
note, or of `notes.md`, that are in the folder's `shots/`). The meeting being recorded is never touched. It also names
the audio files a crash left with their hidden names.

**Folders made by earlier builds.** At the first sweep after Orbithread starts, each folder in the vault's `Meetings` and
`<data dir>\meetings` that has the marker and a `notes.md` is moved to the layout above: the title from its first `# `
line (Orbithread's own "Meeting, 8 December 2026 11:17" counts as none), the date from the marker's start, else the
`meeting` property; the folder renamed, the notes written beside it with `date` and `summary` (its first paragraph)
added to its properties and its links to `transcript.md`, the audio and `shots/…` rewritten to the new relative
paths; `notes.md` then goes (to the vault's trash in the vault). The log says `voice: an earlier meeting's notes
(<yyyy-mm-dd>) are now a row of Meetings`. A folder without the marker is never touched, one without `notes.md` stays
as it is, and a second run changes nothing. When it can't be moved, it stays and the next start tries again.

**Screenshots** (Windows; a Mac takes none, not built). Setting *Screenshots* under Recording, config
`voice.meeting.shots`: **Meeting window** (`window`, stored as "", the default), **Whole screen** (`screen`) or **Off**
(`off`). Every 10 s from 2 s after recording starts, a picture is taken; it's kept only when its 64×36 grey thumbnail
differs from the last one kept by a mean of at least 0.02 (a moving pointer or caret stays below that, a new slide
goes above: `TestRecShotDiff`), as a JPEG (quality 80, halved until at most 1920 px wide) in the recording's `shots/`,
at most 240 per meeting.

- *Meeting window*: the window only, drawn on its own with `PrintWindow(PW_RENDERFULLCONTENT)` into a bitmap of its
  size (cropped to its visible frame; `platform.CaptureWindow`): never the screen or other windows. *Whole screen*:
  the monitor the meeting window is on (its centre), else the main one, without the pointer (`platform.CaptureScreen`;
  Orbithread's islands aren't in it), and nothing while the session is locked (the lock screen isn't the meeting).
- The meeting window (`meetWindow`), among the Alt+Tab windows (`platform.ListWindows`, Orbithread's own left out) whose
  program is the call's app (49.8's `callApps`; any call app for a meeting started by hand), each scored by its
  title: a toolbar is never picked (`sharing control bar`, `control bar`, `toolbar`, `notification`: Teams' sharing
  toolbar); titled like a call (`meeting`, `meet`, `call`, `huddle`: "Zoom Meeting", Teams' "Meeting with Alex |
  Microsoft Teams", "Meeting in General | Microsoft Teams", "Call with Sam | Microsoft Teams", Meet's "Meet – abc –
  Google Chrome") beats a browser page with a call word (meet, meeting, teams, zoom, webex, jitsi, whereby, huddle,
  call, discord, slack: Teams on the web's "Chat | Microsoft Teams – Microsoft Edge"), which beats the rest. Teams is
  the new one (`ms-teams.exe`, its meeting window and compact view top-level windows of their own), the classic one
  (`Teams.exe`) and Teams on the web in a browser. Of the best-scored windows, the shown ones count before minimised
  ones: one is the meeting's; more than one, the island asks once `{id:"voice-record-window"}` "Which window is the
  meeting?" with the first two and **None** (closing it means None: no screenshots for this meeting).
- None titled like a call: for a call's app, its most recently active window that isn't minimised (a Meet tab that
  isn't showing); for a meeting started by hand, the window in front when it's a call app's or a browser's, else the
  island asks about the two in front. Still none: Orbithread looks again next time.
- The meeting window minimised: its app's window in front stands in for that picture (Teams' main window or compact
  view while its meeting window is minimised), never another window of a browser (it could be any page); none: no
  picture. A window that's gone is looked for again.
- **What is pictured, and Change** (Windows and Mac). While one window or one chosen screen is pictured, the recording's
  controls on the island say which, with a small preview (at most 240 px wide, 48 KB, in memory only). **Change** (card
  `voice-record-shots`, 45 s) picks another window (3 a page), another screen, the whole screen or **None** ("No pictures
  are taken"). It holds for this recording, until the setting itself is changed. With the whole screen nothing is shown.
  While a browser window shows another tab, that tab isn't pictured unless the window was picked by hand.
- Why none are being taken is logged once each time it changes, as `voice: screenshots: <why>` ("no meeting window
  found (no Chrome window open)", "only minimised Chrome windows", "the meeting window is minimised: another Teams
  window instead", "the screen is locked", "off in Settings", "waiting for the island's answer: which window is the
  meeting"; an app's name, never a window's title), shown in GET's `shotsNote` and Settings, and the log's "meeting
  recorded: N lines, 0 screenshots (<why>)". The notes' `## Recording` lists "Screenshots (N, in shots/)" with a
  link per screenshot, or "No screenshots: <why>".
- Tested end to end on a real desktop by `TestShotsE2E` (`ORBIT_WINDOW_TESTS=1`, CI's Windows job): real windows
  titled like Meet and Teams calls in a child process, the real window list and capture, a recorded meeting started
  and stopped through the API.

**Reading what was skipped.** On by default: config `voice.meeting.catchOff` unset (Settings → Voice commands →
Recording → *Read what was skipped after the meeting*; off: what the backlog drops is dropped, as before, and the log
says "dropped"). Code: `agent/internal/server/voice_catchup.go`.

- *While recording.* Each stretch the backlog drops (49.8) is kept as a place `{who, from, to}` on the meeting's
  clock (16 kHz samples; never its sound or words), and the places after recording started are written into the
  marker as it happens (a hidden `.orbit-meeting.new` put in its place, its time kept at when recording started), so
  they survive a crash, a restart and a new Orbithread. The marker is then `{start, call, model, from, gaps?, skipped?}`:
  the model reading the meeting, `from` the meeting's clock when recording started, `gaps` the pauses
  (`[[from, to], …]`, 49.12), `skipped` the places. Numbers only.
- *When it ends.* `transcript.md` is written as before (nothing depends on what follows), and the stretches still
  waiting (and one whose reading the stop cut short) join the places. The log says `voice: meeting ended (stopped): 165
  lines, 1 echoes left out, 56 stretches left for after`. Then a pass reads each place from `audio-me.wav` or
  `audio-them.wav` with the meeting's own speech model: the place's position in the file is `at − from` less the
  pauses before it; a place before recording started, inside a pause or past the file's end isn't there (counted,
  never an error). Each reading goes into the transcript by the live rules (no words: no line; a Me line said to
  Orbithread, or one that is the PC's sound heard by the microphone, 49.8, is left out; a Them line takes away the Me lines
  that were its echo) at its place in time. Then `transcript.md` is written again, the places are taken out of the
  marker, and only then are the notes written (below), once, from the whole transcript. The log says `voice: reading
  56 skipped stretches of the meeting …` and `voice: 54 read, 2 without speech, in 3m10s`.
- *Politeness.* With the instance the meeting had loaded (never a second copy). A reading starts only when no other
  reading runs or waits for the processor (a command's, a dictation's, a meeting's: the speech gate's last place;
  none of those ever waits for a reading that hasn't started), and none starts while a meeting is on or Dictation is
  listening or has texts to read: a new meeting reads live first (with the same model it shares the one loaded
  instance; the pass goes on after it ends). A reading already going on when one of them starts finishes first (at
  most one 15 s stretch). On Windows each reading runs at below-normal thread priority, so the owner's own work gets
  the processor first. Code: `voice_catch_side.go`.
- *Side by side, in turn.* Every pass starts at once, from the moment its meeting ends or Read again is pressed:
  starting one never stops or restarts another, and each has its own card, progress and Write notes now / Stop. Their
  readings share `voice.meeting.readers` readers across all passes (Settings → Voice commands → Recording → *Read side
  by side*, 1 to 8; 0, the default, decides: one on every PC), handed out in turn (`voice_catch_clock.go`): a pass
  after a meeting (its notes wait, it has few stretches) before a Read again, and within a kind the one started first
  (so what was started is finished before something new begins, rather than the oldest meeting jumping ahead). A pass
  keeps its readers while it has stretches left to take, so with one reader one meeting is finished before the next is
  started (a pass after a meeting that ends meanwhile goes next, after the stretch being read); with more, a reader the
  first pass can't use (its stretches are all taken, or its model reads one at a time) goes to the next in that order.
  A pass waiting says what for and shows no time left: "Reading again: waiting for ‘2026-12-09 10-00 Teams call’ to be
  read first", "…: waiting for the meeting to end", "…: waiting for the dictation to end", "…: loading the speech
  model". A Whisper can read
  that many of one meeting's stretches at once on its one loaded copy (sherpa-onnx decodes a stream per reading;
  measured: the same words as one at a time); the other models read one at a time. Each line goes into the
  transcript in the places' order whatever order the readings finish in, so the transcript, the echo rule and the
  counts are those of reading one at a time; a pass stopped mid-way keeps what was read. Why one: measured offline
  with Whisper large-v3 on a 24-thread i7-13700KF (each reading at 4 threads; the test runs at low priority):

  | at once | stretches a minute | each reading | processors used | memory |
  |---|---|---|---|---|
  | 1 | 3.7 | 16.3 s | 16% | 1.9 GB |
  | 2 on the one copy | 3.2 | 35.8 s | 20% | 1.9 GB |
  | 2 on two copies | 2.9 | 38.8 s | 27% | 3.7 GB |

  More at once is slower, not quicker; and a live reading with one reading beside it took 35.7 s instead of 16.3 s,
  which is why nothing reads beside live work.
- *The bound.* The notes wait at most an hour (`catchMost`) on the wall clock from when the pass starts, whatever it
  waits for (its turn, a new meeting, a dictation): then the pass ends and the notes are written from what was read,
  gaps and all, because a notes card that never comes is worse than notes with a gap. There is no bound by the sound
  any more: Whisper large-v3 on the PC above reads about 3.2 times the sound alone, more than the old 3 times. A pass
  that can't go on (the model isn't installed any more, a file can't be read) ends the same way, with the places taken
  out of the marker.
- *Seen and stopped.* While it runs, the status pill (49.19) shows a list icon, "Reading what was skipped, 12 of 56"
  (", about 8 min left" while it reads, once three stretches and 20 s of its own reading in this run tell its speed:
  the time it waited isn't in it; what it waits for while it waits, as above), and its quiet card
  `{id:"voice-catchup", quiet, progress}` the same with **Write notes now** (the pass ends, the notes are written from
  what was read); Settings shows the same under Recording. With several passes the pill shows one line for them all,
  "Reading 2 meetings, 310 of 600" (", about 8 min left" only when each one tells its own; a click opens the first
  one's card), each pass has a quiet card of its own
  (`voice-catchup`, `voice-catchup-1`, …, its text starting with the recording's folder name), and Settings shows that
  line above a row for each. When it's done the island shows `{id:"voice-notes"}` "Read what was skipped" with one line, "54
  skipped parts read, 2 had no speech" (", 1 were the PC’s sound", ", 2 weren’t recorded", "; 3 left" when stopped),
  for 10 s, before the notes' own card; Settings keeps that line for 10 minutes. *Write notes* on a meeting being read
  does the same as Write notes now.
- *After a restart.* The sweep (a minute after Orbithread starts, then every 6 hours) resumes a recording whose marker still
  lists places: `transcript.md`'s lines are put back on the meeting's clock (`from`, `gaps`), the places read into it
  (a line already there, the same words from the same source within 2 s, isn't added twice), then the notes unless
  it has some. A recording without `transcript.md` (Orbithread stopped during the meeting, so its live lines are gone) is
  read again from its sound instead (below).
- A meeting that isn't recorded keeps nothing: no place, no file, nothing to read after.

**Read again from the sound.** In Settings → Voice commands → Recording, each recording whose audio is still there
(until `keepDays`; newest first, at most 20) has **Read again from the sound**, also one recorded before any of this
(its marker has no places). It does what a meeting does live, offline: each file cut into stretches by the light
model's detector (0.35 s before, 15 s at most, 0.6 s of speech at least), each read with the meeting speech model as
set now (49.20; also how to get a better transcript after choosing a better model), by the rules above, with the
same politeness and turns, progress ("Reading again, 12 of 56"; "…: finding the speech" while cutting, at below-normal
priority and also while a meeting is on: the detector is light) and **Stop**. Its bound is its own reading time, 24
hours at most (`catchMostAgain`): only a stretch being read, the model loading for it and the cutting spend it; waiting
for its turn, a meeting, a dictation or a command, or Orbithread being off, spends none. 24 hours because Whisper large-v3
reads about 3.7 stretches of about 5 s a minute on the PC above (3.2 times the sound): a three-hour meeting talked
through takes it about 9.5 hours, a PC two and a half times slower 24. Running into it loses nothing (below). The
log says `…; 149 left: its reading time ran out after 24h0m0s (kept for the next Read again)`.

*Going on.* Each stretch Read again reads is written at once into a hidden `.orbit-again` beside the audio: a first
line `{model, lang, sizes, places}` (the speech model, the language, `"en"`, the two audio files' sizes, the places
found), then one `{i, text?, gone?}` per place read. Stopped before the end (Stop, its bound, Orbithread stopping or being
installed, the PC shutting down; at most the stretch being read is lost, and a line cut short is skipped), the next
Read again of that recording with the same model, language and sound takes the places and what was read from there and
reads only the rest; its card says "Continuing: 118 of 341 already read." and Settings' row has `kept`. The lines go
into the transcript in the places' order as if it had never stopped, so the result is that of a run that didn't stop.
Another model, language or sound starts over (the old part is deleted). The file is never a transcript (the vault
skips hidden files; `transcript.md` is replaced only by a complete pass); it is deleted when a pass completes, and by
the sweep with the recording's audio (or when the audio is gone). The old `transcript.md` stays until
the new one is complete, then is replaced (its times are the audio's; Orbithread can't tell offline what was said to it,
so those lines stay, and nor does it know when Orbithread spoke aloud); then, when Ask Claude is on and there is a minute
of speech, the old notes go to the vault's trash (deleted outside the vault) and the notes are written again as
above. Stopped or failed before the end, nothing changes (a recording without a transcript gets what was read) apart
from what it read being kept to go on from.

**Notes.** When a recorded meeting stops and its transcript has at least a minute of speech (the lines' lengths
added up), and asking Claude is on (49.7), Orbithread asks Claude Code for notes in a conversation of its own (the same
rules and model as 49.7, on this computer or in WSL (49.13): read-only tools without the web as in 49.8, `--strict-mcp-config`, in `dir`, the
vault as `--add-dir`, and the
meeting's folder too when it's outside both, so the screenshots can be read (from a copy when it can't be: below); the appended prompt
`<data dir>\claude\notes-prompt.txt` says to reply with the notes in Markdown only and create no files, documents or
artifacts, written only when it changes, so several runs can start at once; a run limit that grows with the meeting:
below). The notes of several
meetings are written at once, at most three Claude Code runs (`notesAtOnce`, `voice_catch_side.go`): the rest wait
their turn in the order they came; a question to Claude and a dictation's cleanup never wait for them. On stdin only: the owner's instructions (49.8), a fixed instruction (the transcript was
written by a speech model, "Me" is the owner; use only what was said or shown, never invent names, numbers, dates or
decisions; when there are screenshots, look at every contact sheet with the Read tool before writing and read a
single screenshot full size only for its detail, such as small text on a slide); line 1 `# ` and a short title; line 2 `With: ` and the people or companies in the meeting
other than the owner, separated by commas, only names that were said or shown, `With: unknown` when none; a summary
paragraph of two or three sentences; `## Discussion`, topic by topic in the order they came up, each a `### `
heading with a few sentences or points; then `## Decisions`, `## Action items` (who, what, when if said) and `##
Open questions`, "None." where empty: `notesAsk`), the meeting's title, the transcript with times and, when there
are screenshots, a line per contact sheet `Sheet 2 of 13, 04:30 to 09:10: <full path>`, a line per screenshot
`[mm:ss] 0007.jpg <full path>` (the paths as Claude Code sees them: in WSL, as WSL mounts them; with more than 40
screenshots only the ones on the sheets) and the instruction to put one, by its own file name (never a sheet's), where it shows what the notes talk about at that point (a slide, a
shared document, a diagram, a screen being shown), in `## Discussion` right after the sentence or point it explains,
on a line of its own as `![what it shows](0007.jpg)` with a few words on what is in it: each with its own topic,
never two in a row, never in the summary, only the ones that add something, never the same one twice, never one that
only shows faces (`notesShotsAsk`). Run against the real Claude Code (Haiku; `TestNotesRealClaude`, by hand), this
puts each slide under its own topic with a caption read from the slide; without "## Discussion" and "never two in
a row" it put all of them in one block after the summary.

**Contact sheets** (`voice_notes_sheets.go`, v5.1). Reading 123 screenshots with one Read each took Claude past its
3 minutes every time, so before asking, Orbithread puts the screenshots on sheets: JPEGs (quality 85) of at most 10, 4
across and up to 3 down (1640 × 812 px when full), each screenshot fitted in a 400 × 225 box with its time and file
name written under it in a built-in bitmap font, `[12:34] 0007.jpg` (`[1:02:03]` past an hour, as in the transcript).
Pure Go, no other program. A screenshot almost the same as the last one put on a sheet is left off it: both made
192 × 108 and grey, at most 16 of those dots differ by more than 24 (of 255); a moved pointer or JPEG noise stays
under that, a new line of text, another title or another slide doesn't. Its file and the notes' link to it stay. A
screenshot that can't be read as a JPEG isn't on a sheet and is listed all the same. The sheets are made in
`sheets\` of the copy (below), or, when Claude reads the meeting's own folder, in a folder of their own in
`<data dir>\claude\meeting-copy\<16 random hex digits>\` given to Claude as one more `--add-dir`: never in the
meeting's folder, which syncs. They're deleted when the notes are written or have failed, and Orbithread's start deletes
any a stop left, as with copies. When that folder can't be given to Claude Code, or a sheet can't be written, there
are no sheets and the screenshots are listed one by one, as before 5.1.

**Run limit.** 3 min, and a minute more for every 10 minutes recorded or every 2 sheets, whichever is more, at most
12 min (`notesLimit`): passed to Claude Code as `claudecode.Options.RunMax` (every other caller keeps 3 min), with
20 s more as the net around it. Log `voice: the meeting's notes: 13 sheets from 123 screenshots (41 alike left out),
up to 9 min` (`no screenshots, up to 3 min` without). Write notes' card ("Writing the meeting's notes…") stays twice
that and a minute more. When the run with the pictures takes too long, Orbithread asks once more, in a new conversation
with the same limit, with the transcript alone ("Screenshots were taken during it, but they aren't given to you this
time: write the notes from the transcript alone, with no pictures."); those notes say under `## Recording` "The
screenshots weren't looked at for these notes: Claude took too long with them.", and the log says `voice: the
meeting's notes: Claude took too long with the screenshots; once more from the transcript only, up to N min`, then
`… are from the transcript only: the screenshots weren't looked at`. Any other failure (Claude's own error, a usage
limit) isn't tried again: the card offers Write notes.

**From a copy.** When the meeting's folder can't be given to Claude Code where it runs (`claudecode.Args` refuses
it: in WSL, a drive the distribution doesn't mount, such as Google Drive's `G:`; on Windows, a character
`claude.cmd` can't take), Orbithread copies `transcript.md` and the screenshots (never the audio) to
`<data dir>\claude\meeting-copy\<16 random hex digits>\` (beside the prompt file, which is checked to be reachable),
gives Claude that folder (`--add-dir`) and those paths, and nothing else changes: the question, the read-only tools,
the model, the MCP rule, the run limit; the contact sheets are made in the copy. Orbithread writes the notes into the meeting's own folder as above (the
screenshots' paths in the copy, as Orbithread and as Claude Code see them, count as the meeting's own), and deletes the
copy when the notes are written or have failed; copies a stop left behind are deleted when Orbithread starts (log `voice:
deleted N copies of meetings left from notes that didn't finish`). The log says `voice: the meeting's folder isn't
reachable from where Claude Code runs: its notes are written from a copy in Orbithread's data folder`. When the copy
can't be given to Claude Code either, the notes fail with the first reason, as before.

**Orbithread**, not Claude, writes the notes (the row note above, else `notes.md`): front matter `date: yyyy-mm-ddThh:mm`
(the meeting's start, local time), `with: [...]` (the `With:` line, taken out of the notes; none when it's unknown
or missing), `summary: "…"` (the first paragraph after it as plain text: Markdown marks removed, one line, at most
1,000 characters cut at a sentence or a word), `meeting` (when recording started) and `tags: [meeting,
meeting-notes]`; the reply (a `# ` line with the meeting's title first when it has none), then `## Recording` with
links to the transcript, the two audio files and each screenshot. Every image in the reply is checked: one whose
target is this meeting's screenshot (its file name, `shots/` and its file name, or the full path Claude was given;
`![[0007.jpg]]` too) is rewritten to the path below, where Claude put it; any other image (a web address, another
path, one shown already) is left out, and its line too when nothing else is on it (a line with an image Orbithread can't
read, `![x][1]`, goes); an HTML tag that could show something (`<img`, `<iframe`, `<video`…) is written as text
(`&lt;img`): words said in a meeting can't make Orbithread show anything but the meeting's own screenshots. **Links**
(the screenshots shown and every link in `## Recording`) are standard Markdown, the path relative to the note's
folder, `/` between parts, and in each part a space written `%20`, `(` `%28`, `)` `%29`, `%` `%25`, `#` `%23`, `?`
`%3F`, `<` `%3C`, `>` `%3E`, `"` `%22`, every other character as it is:
`![Pricing slide](2026-12-09%20—%20Pricing%20review/shots/0007.jpg)` (the notes viewer shows them so).

**The Meetings database.** When the vault's `Meetings/_database.json` doesn't exist, writing a row makes it
(`vault.CreateDB`: name "Meetings", fields `date` date, `with` multi, `summary` text, the description "Your meetings,
one note each: when, who with, and a short summary."); one that exists is never changed (the owner's own has more
fields, as `agendas`). The log says `voice: made the Meetings database in Orbithread Notes`.

The island then shows `{id:"voice-notes", icon:"check"}` "Meeting notes saved" with the notes' title (else the
meeting's) and **Open** (1 min): it opens the notes in Orbithread Notes (intent `note:<path>`, the row note), or with its
app when the folder is in the data folder. Under a minute
of speech the card says "Recording and transcript saved; no notes: under a minute of speech"; with asking Claude off,
"Recording and transcript saved. Turn on “Ask Claude” for notes". When the notes fail, the card (2 min) says
"Meeting saved without notes", "The notes failed: <why>" with **Write notes** and **Open** (the transcript). The log
says when notes were written and how long they took, never what's in them.

**Writing notes later.** A recorded meeting with `transcript.md` and no notes (they failed, Ask Claude was off, under
a minute of speech, a build before this one) can get them: **Write notes** on the failure card, or on the Meetings page (below), where each one says "No notes
yet" (and why the last try failed since Orbithread started) with **Write notes**. It is the whole run above, for a
meeting read back from its folder: the marker (start, call), `transcript.md` (its `meeting` property and its
`**[mm:ss] Who:** text` lines) and `shots/*.jpg`, each at its file's time since the marker was written (when
recording started); the row beside the folder, renamed `<date> — <title>`. One run per meeting at a time; the island
shows "Writing the meeting’s notes…" meanwhile, then the result card. A folder is found only by its name among the
folders of recordings (the vault's `Meetings`, `<data dir>\meetings`), with the marker, a transcript and no notes:
never a path from outside.

**Write again.** A recorded meeting that has notes and `transcript.md` can have them written again from the
transcript (`{id, again: true}`): only when Ask Claude is on, its notes aren't being written, it isn't being recorded
or read, and its transcript can be read, the old notes (the row beside the folder, or `notes.md`) go to the vault's
trash, then the same run as above; a refusal leaves them.

**The Meetings page.** The dashboard has a page of its own for meetings (header button and Quick search row
"Meetings", only on Windows and Mac while the `meetings` feature is on, PROTOCOL 48.5). The meetings stay where they
are (the vault's `Meetings/` and its database); the page reads them through `GET /api/voice/meeting/list`:

- **Found by the layout.** Every folder in the folders of recordings (`recBases`: the vault's `Meetings` when the vault
  folder exists, then `<data dir>\meetings`) that has the marker `.orbit-meeting` is a recording; in the vault's
  `Meetings`, every note (`*.md`, not hidden, not `_…`) beside no recording is a meeting too (`recorded: false`: a
  row of the Meetings database alone, as an import or a hand-written row leaves it). Folders without the marker,
  hidden ones and `_database.json` are not meetings.
- **Newest first** by `start`: the marker's `start` (else the marker's file time) for a recording, the row's `date`
  property (`2006-01-02T15:04`, `…:05`, or a day) else the file's time for a row alone; equal times by id,
  descending.
- **Read cheaply.** Only the marker, the first 32 KB of the notes (their front matter: `with`, `summary`) and, when
  the sound is gone, the last 4 KB of `transcript.md` (its last line's time) are read; the audio's length is its
  file size. `?limit` (default 200, at most 1000) and `?offset` page it; `total` and `more` say how many there are.
- **One meeting**, `?id=`, adds `pictures` (the names in `shots/`); 404 when there's none such.
- **Title** from the name: what follows `<date> — ` (the notes' title), else `<App> call` / `Meeting` for a
  recording before its notes, else the row's name.
- **What is happening** is what the other routes say, not worked out again: `reading` is the pass's `catchView` (as
  `GET …/notes`' `reading`), `writing` / `failed` the notes' run, `recording` the meeting being recorded now, `kept`
  how far a stopped Read again got (`.orbit-again`: its first line's places, and the distinct places read after it;
  only when no pass reads it now).
- **Sound** lists the audio files there (more than a header); `soundUntil` is the marker's start plus
  `voice.meeting.keepDays` (none when they're kept for ever, or the start isn't known).
- `model` is the speech model Read again reads with now (`voice.meeting`'s speech model) and its name.

The page shows them by day ("Today", "Yesterday", then dates), searchable by title, people, call and summary; one
meeting beside the list (wide) or in its place (narrow, with Back and Esc) with its notes and transcript (read through
the vault API and rendered as Notes renders them), its pictures and its sound, and Write notes / Write again, Read
again (naming the model), Download as PDF, Open in Notes, Delete the sound and Delete the meeting (both ask first).
At the top, the meeting on, from `GET /api/voice`, with the island's calls (Start a meeting is the meeting shortcut,
`POST /api/voice/meeting/toggle`; Pause / Resume, End, Start recording). It reads the list again every 3 s while a
meeting is on, a pass reads or notes are being written, else every 20 s, and on each vault event. The island's
**Open** on a meeting's notes (`note:<path>` in `Meetings/`) opens the meeting there while the page exists, else in
Notes. Settings → Voice commands → Recording keeps one line, "Your meetings", with **Open Meetings**.

**Deleting.** `DELETE /api/voice/meeting/sound {id}` puts both audio files in the vault's trash (deleted outside the
vault) and drops a kept Read again (`.orbit-again`); the transcript, notes and pictures stay. `DELETE
/api/voice/meeting {id}` puts the meeting's folder (with everything in it) and the row beside it in the vault's
trash, through the vault so its index, the sync and the Meetings database follow (a folder in Orbithread's own data folder
is deleted); a row alone goes the same way. Both refuse (409) the meeting being recorded or read, and the meeting one
while its notes are being written. An id is found only by name among the folders of recordings (and the vault's
`Meetings` for a row): never a path from outside.

Not done: merging Wispr Flow's notes of the same meeting (the optional step of the plan).

| Method | Path | |
|---|---|---|
| GET | `/api/voice` | also in `meeting`: `record`, `ask` (Ask before recording), `catch` (read what was skipped after the meeting), `readers` (stretches read side by side after meetings, 0: decide), `readersAuto` (what deciding gives on this PC), `consent` ("" = the default), `consentDefault`, `keepDays` (-1, 7, 30, 90), `instructions`, `folder` (where recordings go now), `shots` (`window`, `screen`, `off`), and during a recorded meeting `recording` (`asking`, `on`, `skipped`, `failed`), `recordingError?`, `recordingFolder?`, `shotsKept?` (screenshots kept), `shotsFolder?` (its `shots/`), `shotsNote?` (why none are being taken now, or which window stands in) |
| PUT | `/api/voice` | also `meeting` {record?, ask?, consent?, keepDays?, instructions?, shots?, catch?, readers?} (`catch`: read what was skipped after the meeting, stored as `catchOff`; `readers` 0 to 8, else 400): blanks in `consent` are collapsed (the default stored as ""), `instructions` trimmed; 400 for a consent over 500 or instructions over 4000 characters, or `keepDays` other than -1, 7, 30, 90, or `shots` other than `window`, `screen`, `off` |
| POST | `/api/voice/meeting/record` | `{on}`: `true` starts recording the meeting on (as *Start recording*), `false` skips it (deletes what was recorded) → GET's body; 400 without `on`; 409 with no meeting, a meeting that isn't recorded ("turn on “Record meetings” before it starts") or one whose recording was skipped or stopped; 500 when the folder can't be made |
| GET | `/api/voice/meeting/notes` | (local) `{meetings: [{id, start, call?, shots, writing, failed?}], reading: [{id, again, done, total, kept?, waiting, left?, words, ended, result?}], sound: [{id, start, call?, notes}]}`: the recorded meetings without notes, `id` the folder's name; the passes waiting or reading, and those ended in the last 10 minutes (`words` "Reading what was skipped, 12 of 56", `left` about how many seconds it still reads, only while it reads and once its own speed tells, `kept` of `done` read by an earlier Read again it goes on from, `result` what happened; several start at once and read in turn); the recordings whose audio is still there |
| POST | `/api/voice/meeting/again` | (local) `{id}`: read that recording again from its sound → 202 `{ok}`; 404 for no such recording or no audio; 409 while it's being read or recorded |
| POST | `/api/voice/meeting/now` | (local) `{id}`: Write notes now (Stop for Read again) → 200 `{ok}`; 404 when nothing is being read for it |
| POST | `/api/voice/meeting/notes` | (local) `{id, again?}`: write that meeting's notes → 202 `{ok}` (the island shows the result); 404 for no such meeting without notes (with `again`: no such meeting with notes); 409 with Ask Claude off ("Turn on “Ask Claude” for notes"), its notes being written, or a transcript Orbithread can't read; with `again` also while it's recorded or read. `again`: its notes are written anew, the old ones to the vault's trash first |
| GET | `/api/voice/meeting/list` | (local) `[?id=][&limit=&offset=]` → `{meetings: [{id, recorded, note?, folder?, start, secs?, title, call?, with?, summary?, notes, transcript, shots, pictures? (with ?id), sound? (["audio-me.wav", "audio-them.wav"]), soundUntil?, recording?, writing?, failed?, reading? (as …/notes' reading), kept? {done, total}}], total, more, model: {id, name}}`: every meeting, newest first; `note` and `folder` are vault paths ("" when not in the vault); 404 for an `id` that isn't there |
| DELETE | `/api/voice/meeting/sound` | (local) `{id}`: its audio to the vault's trash, a kept Read again dropped → 200 `{ok}`; 404 for no such recording or no sound; 409 while it's recorded or read |
| DELETE | `/api/voice/meeting` | (local) `{id}`: the meeting (folder and the row beside it, or a row alone) to the vault's trash → 200 `{ok}`; 404 for no such meeting; 409 while it's recorded, read or its notes are written; 500 when the vault refuses (what was deleted stays in the trash) |

### 49.10 Meeting shortcuts

Two global shortcuts (Windows and macOS), each off until a preset is picked in Settings → Voice commands → Meetings
(*Meeting shortcut*, *Recording shortcut*); `shell.json` keeps them as `meetingKey` / `recordKey` (absent or `""` =
off; an id this OS doesn't know reads as off). They are registered like the quick launcher's hotkey (23.4):
`RegisterHotKey` on the hotkey thread on Windows (ids 3 and 4), a Carbon hot key on macOS (the same exclusive probe
first, so a combination macOS or another app holds shows as taken). A taken one shows "<keys> is used by another app"
under it in Settings and stays unregistered.

| Action | Windows | macOS |
|---|---|---|
| `meeting` | Ctrl+Alt+Shift+M, Win+Ctrl+Shift+M | ⌃⌥M, ⌃⌥⌘M |
| `record` | Ctrl+Alt+Shift+R, Win+Ctrl+Shift+R | ⌃⌥R, ⌃⌥⌘R |

Ctrl+Alt+a letter alone isn't offered on Windows (AltGr types characters with it on many keyboards), nor Win+Alt+M /
R (the Game Bar's), nor Win+Ctrl+M (often taken).

- **Meeting** starts listening to a meeting ("Meeting: listening") or ends the one on ("Meeting ended"), as Settings'
  switch does; why it can't (voice off, Orbithread paused) shows on the voice pill in red.
- **Recording**, with no meeting on, starts one that is recorded even with *Record meetings* off, with the consent
  card of 49.9 as always: with *Ask before recording* on nothing is written until *Start recording*, and a press while
  the card asks is that *Start recording*. While it records, a press ends the meeting, so the recording is saved and
  its notes written ("Meeting ended: recording saved"). A press never skips (Skip deletes; it stays a button). A
  meeting started without recording can't be recorded later ("This meeting isn’t being recorded. End it, then start
  recording"); one whose recording was skipped or stopped says so.

The command palette and the quick launcher have the same two (*Start or end listening to a meeting*, *Start or stop
recording the meeting*): `POST /api/voice/meeting/toggle` (local) `{record?}` does what the shortcut does and answers
`GET /api/voice`'s body; 409 `{error}` when it couldn't (400 off Windows and macOS), shown on the island too. The
phone has neither: the meeting endpoints are local only.

### 49.11 Plain sentences (Quick search and voice)

The command palette, the quick launcher (23.4) and voice commands read a plain sentence as one of the things they
already do: "do not disturb", "pause notifications", "lock my laptop", "put the desk to sleep in half an hour",
"shut down in 1h", "turn the screen off", "ring my phone", "pause the music", "turn it up", "call mom", "start
listening to this meeting", "stop recording", "run movie night". Timers, focus timers and leaving (removed in 5.1)
are no command any more: "set a timer for 25 minutes" gives nothing. It is one parser on the agent (package `intent`),
instant and offline: no model, no network.

- **Words**: numbers in words ("twenty five"), "a minute", "half an hour", "a quarter of an hour", "an hour and a
  half", "90 seconds", "1h30"; a bare number after "in" is minutes. Polite words around a request
  ("hey Orbit", "could you please", "for me", "thanks") change nothing.
- **Devices**: by name, whole or as a run of its words ("the living room", "Sam's laptop", "pixel"), or by what it is
  ("my laptop", "the PC", "this computer", "my phone"): this PC when it is that, else the one device of that kind.
  "My phone" with several phones rings them all; for anything else two devices that fit equally are no answer.
  Without a device a power or media action is for this PC; ringing, waking, a screenshot and the clipboard need one.
- **Never a guess**: every word must be understood. Text that isn't a command, an unknown device, a delay with an
  action that takes none, or a delay over an hour gives nothing. Shut down, restart, sign out, hibernate and sleep
  come only from their own verbs ("turn off the laptop" is shut down; "turn off" alone is nothing).
- **Limits** as elsewhere: a delayed action (shutdown, restart, sign out, hibernate, sleep, lock) 1 s – 1 h (4.1).

`GET /api/intent?q=<text>` (local) → `{intent, claude, meeting}`. `intent` is `null` or `{kind, text, …}`; `text` is the
row's label ("Do Not Disturb for an hour", "Sleep Desk in 30 min"). Kinds: `dnd_on`, `dnd_off` (25.3), `action`
{action, device ("" with `ring` / `ring_stop`: every phone), delaySec}, `media` {action: pause | play | next |
previous | volume_up | volume_down | mute | unmute, device}, `call` {contact: a name or a number, as typed}, `meeting_on`,
`meeting_off`, `meeting_answer`, `record_on`, `record_off`, `scene` {scene}. `claude`: Ask Claude is on here;
`meeting`: a meeting is being listened to. Text over 200 characters is no command. Nothing is logged or kept.

**Quick search** asks a moment (90 ms) after typing stops and never holds its own rows back; an answer for an older
query is dropped. What was understood is the top row, run through the palette's own paths (the same row ids; a second
Enter for what can't be undone; "Runs in …" in the footer). A row the terse search already found keeps its place, so
terse searches rank as before.
A row shows only when it would do something: no `dnd_on` row while a pause runs (no `dnd_off` row without one), "start listening" only with no meeting
on, meeting rows not on Linux, calls with the calls module on ("call mom" is the contact search). Text that isn't
understood, with Ask Claude on (Settings → Integrations → Ask Claude), gets one row at the end, *Ask Claude: <text>*,
when nothing else matched or the text has three words or more: `POST /api/intent/ask` (local) `{text}` (at most 2000
characters) asks it as "Orbit, ask Claude …" does (49.7: the text goes to Claude Code on stdin, the answer shows on the
island) → `{ok}`; 409 while Orbithread is paused or Ask Claude is off. Off, it stays "Nothing matches".

**Voice** reads what follows "Orbit" the same way when its own phrases (49.6) don't match it surely, and always for a
delay: "Orbit, lock the desk in 10 minutes". Voice's rules hold:
never shut down, restart, sign out or hibernate ("That can’t be done by voice"), sleep on this PC only with
`allowSleep`, a command turned off stays off, nothing while Orbithread is paused. Calls, shortcuts, recordings,
screenshots and the clipboard stay Quick search only.

### 49.12 Pausing from the island

While voice commands listen, a meeting is listened to, or a meeting is recorded, the island keeps a card with its
controls, so nothing needs a shortcut (Windows and macOS). It is **quiet** (`IslandCard.Quiet`): it never opens the
island, waits on it, tints its bar or shows the Mac's wings, and comes after every other card; it shows when the island
is opened (the meeting's pill hovered or tapped, the bar or notch hovered), above what plays or the idle text. A click
on it never takes it away; its handler updates it. Code: `agent/internal/server/voice_pause.go`.

| What runs | Card `{id}` | Buttons |
|---|---|---|
| Voice commands (no meeting) | `voice-controls` "Voice commands", "Listening for “Orbit”" | **Pause** / **Resume**, **Turn off** |
| A meeting | `voice-meeting-controls` "Listening to this meeting" | **Pause** / **Resume**, **Stop**; while it asks whether to record, **Record** |
| A recorded meeting | `voice-meeting-controls` "Recording this meeting" (record icon, red) | **Pause** / **Resume**, **Stop**, **Copy** ("Copied" for 2 s) |

- **Voice commands paused**: the listener stops, so the microphone is let go and nothing is heard until **Resume**
  or until Orbithread restarts; `voice.enabled` stays on. The steady pill says `{icon:"pause", text:"Voice paused",
  accent:"warn"}` and the card "Paused: the microphone is off" with **Resume**. A meeting can't start meanwhile
  ("Voice commands are paused: resume them first"; a call's offer or start fails the same way). During a meeting
  voice commands aren't paused separately (409 "A meeting is on: pause the meeting instead"). **Turn off** is
  Settings' switch (`voice.enabled` false), which also ends a pause. `GET /api/voice`'s `status.paused` is true while
  paused.
- **A meeting paused**: nothing is heard or transcribed. The listener stops (the microphone is let go, so voice
  commands don't hear either), the capture of the PC's sound stops and starts again on **Resume** (if it can't, the
  meeting goes on with the microphone alone), and both sources are kept on the meeting's clock with silence that is
  never written. A pause doesn't count as silence: the 10 minutes without speech that end a meeting count from the
  resume (3 hours still ends it). On resume the transcript gets a line `Orbithread: Paused for 2 min: nothing was heard`
  at where it was paused, which also goes to Claude with the meeting's excerpt. The pill is `{icon:"pause",
  text:"Paused", accent:"warn"}` and the card "Meeting paused", "Nothing is heard until you resume".
- **A recorded meeting paused**: the same, and nothing is written: no audio and no screenshot (a sample that
  arrives late is dropped too). The audio files leave the pause out (their length is the time heard), `transcript.md`'s
  times follow the audio, and its line says "… nothing was heard or recorded". The card says "Recording paused".
  **Copy** copies the consent message as in 49.9 (private, on this PC only) without bringing the consent card back.
- **Stop** ends the meeting as the meeting shortcut does ("Meeting ended", or "Meeting ended: recording saved"); a
  paused meeting stops and saves like any other, its pause counted. **Record** is *Start recording* (49.9).
- A global pause (48) still wins: it ends a meeting as before, and no controls show while Orbithread is paused.

`POST /api/voice/pause` / `resume` and `POST /api/voice/meeting/pause` / `resume` (local only, like the other voice
endpoints) do the same and answer `GET /api/voice`'s body (409 `{error}`: no meeting; voice off; a meeting on for
voice's pause). `GET`'s `meeting` has `paused` and `pausedSince?`; Settings' *Listen to this meeting* row has
**Pause** / **Resume** while a meeting is on.

**While the screen is shared: only a small icon.** The islands are kept out of screen captures by the system
(`WDA_EXCLUDEFROMCAPTURE`; on a Mac the window's sharing type). Where that can't be relied on (Windows before build 19041,
macOS 15 and later) or was turned off (*Show the island in screen shares*, `island.inShare`), Orbithread makes the island
plain while another app shares this screen: one small icon, with no words, time, media, transcript or answers, and
nothing opens. Only the recording's consent card still shows. What was hidden shows again when the sharing ends. The
share is noticed as for privacy mode (48), whatever that is set to, every second during a meeting, so words can show for
up to about a second. A browser's sharing bar can be hidden, so after a browser shared during a meeting the island stays
plain until the meeting ends. Linux has no island.

### 49.13 Claude Code inside WSL

On Windows, Ask Claude, a meeting's session and the meeting notes can use the Claude Code installed **inside WSL**
instead of one on Windows: the user's Claude Code there, with its sign-in, its folders and its MCP servers, so a
conversation Orbithread started can be continued there (`claude --resume <id>`, 49.14). Config `voice.claude` gains
`where` (`""`: on this computer, 49.7; `"wsl"`: inside WSL; anything else is dropped), `distro` (`""`: WSL's default
distribution; else a name of 1–64 letters, digits, `.`, `_`, `-`, starting with a letter or digit) and `wslDir` (the
folder Claude works in there: an absolute, clean Linux path of at most 1024 bytes without control characters; `""`:
the Linux user's home). `dir` keeps meaning the folder on Windows. Off Windows `where: "wsl"` is refused. Everything
else is as in 49.7 and 49.8: the same arguments, the question only on stdin, the same read-only tools, the same
allow-list of MCP servers, no web for a conversation that has carried a meeting's words.

**Finding it.** Orbithread runs only `%SystemRoot%\System32\wsl.exe` (never one the `PATH` names), hidden
(`CREATE_NO_WINDOW`) and in a job object like Claude Code itself, each call ended after 30 s:

- `wsl.exe -l -v` lists the distributions (UTF-16 as wsl.exe writes it, or UTF-8 with `WSL_UTF8`): the first line is
  a header in the PC's language, the default one is marked `*`. Names that don't fit the rule above, and Docker's and
  Rancher Desktop's own (`docker-desktop`, `docker-desktop-data`, `rancher-desktop`, `rancher-desktop-data`), are
  left out. No distribution, or a `wsl.exe` that fails (WSL not installed: the inbox `wsl.exe` only says so), means
  WSL isn't available. Kept 30 s.
- in the chosen distribution only (it starts if it was stopped), `wsl.exe [-d <distro>] --cd / --exec /bin/sh -c
  <fixed script>`: the distribution's name, `$HOME`, the user's login shell from `getent passwd` (used when it is
  bash, zsh, sh, dash, ksh or mksh, else `/bin/sh`), whether Windows programs can be started from it
  (`/proc/sys/fs/binfmt_misc/WSLInterop`), `/proc/mounts`, and, asked of that login shell (`-lc`, so `~/.profile` and
  the like set its `PATH`), `command -v claude` (else `~/.local/bin/claude`, `~/.claude/local/claude`,
  `~/.npm-global/bin/claude`), `CLAUDE_CONFIG_DIR` and `claude --version`. Only lines starting with `@orbit ` are
  read; values that aren't safe absolute paths are dropped. Kept 10 min (a failure 30 s); choosing WSL in Settings
  asks again.

**Starting it** (one process per conversation, as in 49.7):

```
wsl.exe [-d <distro>] --cd <wslDir, or Orbithread's empty folder as WSL mounts it> --exec <login shell> -lc 'exec "$0" "$@"' <claude>
  -p --input-format stream-json … (exactly the arguments of 49.7 / 49.8)
```

The login shell is given one fixed line that only runs its positional parameters as they are (quoted: no splitting,
no globbing, nothing evaluated). It is there so Claude Code gets the `PATH` and settings a terminal there gives it:
`node` for an npm install and for the user's own MCP servers (`npx`, `uvx` under nvm, mise or `~/.local/bin`),
`CLAUDE_CONFIG_DIR`. Plain `--exec <claude>` would give it WSL's bare `PATH`, where those aren't found. No argument
ever passes through `cmd.exe`, and none is the user's words.

**Paths.** The files Orbithread writes for a conversation (the prompt or skill file, a meeting's `mcp.json`) and the folders
it adds (`--add-dir`: the Orbithread Notes vault, a recorded meeting's folder) are Windows paths; Claude Code gets each as
the distribution mounts it, from its own `/proc/mounts` (`C:\…` under the mount of `C:`, wherever `automount` puts
it; a share mounted with `drvfs` under its mount; `\\wsl.localhost\<distro>\…` and `\\wsl$\<distro>\…` as that
distribution's own path). A path with no WSL path (a drive or share WSL doesn't mount, another distribution's files,
`..`) is refused plainly: a conversation that needs it doesn't start ("Z:\… isn't reachable from WSL (its drive isn't
mounted there)"), except the vault, which Claude then reads through Orbithread's notes tools instead (49.7: Ask Claude and
the chat get the `orbit-notes` server; a meeting's session has the same tools among its meeting tools, 49.8), and a
recorded meeting's folder, whose notes are then written from a copy (49.9). Only when those tools can't run there
either does Settings say so under *Claude Code runs* (GET's `claude.wsl.notes`: "Claude can't read Orbithread Notes from
<distro>: the vault's drive isn't mounted there, and Windows programs can't be started there (WSL's interop is
off)." or "…, and Orbithread's own folder isn't reachable there.") and the log once per conversation.

**A meeting's session.** Orbithread's meeting server is started from inside WSL through WSL's Windows interop: in
`mcp.json` its `command` is Orbithread's own `.exe` as WSL mounts it, `args` `["meeting-mcp"]`, and `env` has
`ORBIT_MEETING_URL`, `ORBIT_MEETING_TOKEN` and `WSLENV=ORBIT_MEETING_URL/w:ORBIT_MEETING_TOKEN/w` (variables don't
cross to a Windows program by themselves; `/w`: only from WSL to Windows). So the token is still only in that file
and in the user's own processes' environments, never on a command line. The server runs on Windows, so
`127.0.0.1` is Windows' loopback, where Orbithread listens. Without interop the session doesn't start ("Windows programs
can't be started from <distro>, so Orbithread's meeting tools can't run there"). The user's own MCP servers (49.8) are read
from Claude Code's file in the distribution (`$CLAUDE_CONFIG_DIR/.claude.json` from the login shell, else
`~/.claude.json`), through `wsl.exe [-d <distro>] --cd / --exec /bin/cat -- <file>` (never shown or logged), with its
folders matched as Linux paths, and run inside WSL as they are defined there. `GET` / `PUT /api/voice/claude/mcp`
list and allow those.

**Ending it.** As on Windows, Orbithread closes Claude Code's stdin first; in WSL it then waits up to 2 s for it to end by
itself (it does, ending its MCP servers on the way out: about 0.5–0.8 s measured), and then ends `wsl.exe`'s job.
Ending `wsl.exe` also ends the Linux process and the children in its session (measured); only a process that left
the session (`setsid`) would outlive it, which Claude Code's MCP servers, ended by Claude Code itself, don't need to.
A conversation ends when the place changes: `where`, `distro` and `wslDir` are part of what restarts it (49.7).

**Errors people read:** "WSL isn't installed on this PC", "<distro> isn't installed in WSL", "<distro> in WSL didn't
answer", "Claude Code isn't installed in <distro>", "Claude's folder isn't there in <distro>", "Orbithread's data folder
isn't reachable from <distro>".

| Method | Path | |
|---|---|---|
| GET | `/api/voice` | `claude` also has `where`, `distro`, `wslDir`, `wslHome` (the folder an empty `wslDir` means; `""` unless WSL is chosen and answered) and `wsl` {`available`, `distros`: [names], `default`, `notes?` (Claude Code there can't read the vault, neither its folder nor through Orbithread's notes tools: the sentence Settings shows)} (`available: false`, `distros: []` off Windows and without WSL). `found` and `version` are for the chosen place |
| PUT | `/api/voice` | `claude` also takes `where` (`""`, `"pc"` for the same, or `"wsl"`), `distro`, `wslDir` (trimmed, cleaned); 400 with a sentence: `where` isn't one of those, not Windows, WSL isn't installed, a distribution that isn't installed or can't be a name, a folder that isn't a full Linux path or isn't there in that distribution. Nothing is saved then |

### 49.14 The Ask Claude chat

Asking Claude (49.7) is also a two-way chat: questions typed in the Orbithread window's chat sheet (`claude`), answers as
they're written, the conversation's Claude Code session id, and a line to continue it in a terminal.

**The conversation and its id.** A conversation outlives its Claude Code process. The process still ends after
5 min without a question (it frees the memory), but the conversation stays the running one: the next question
(typed or spoken) starts Claude Code again with `--resume <id>` in the folder and place it ran in, and the
conversation goes on. Claude Code 2.1.337 keeps the same session id when it resumes in `-p` stream-json mode (and
`--fork-session`, which exists, gives a new one); the record follows whatever id Claude Code says in its `init`
line. A conversation ends (and goes to the past list) when *New conversation* is chosen, when another is continued,
when asking Claude is turned off or its folder, model, place, vault or allowed servers change, when gaming mode
starts, when Orbithread stops, and when its process ended more than 2 h before the next question (a question asked hours
later is a new subject: it starts afresh). When a resumed process can't load the conversation (Claude Code says "No
conversation found with session ID: …" and an error result before any work), the conversation ends and the island
says "Couldn't continue the conversation. Ask again to start a new one."; the next question starts a new one.
Every rule of 49.7 / 49.8 stays: `--resume <id>` is a validated UUID like every other argument, questions go on
stdin, and a conversation that has carried a meeting's words never gets the web.

A meeting's session (49.8) has a record of its own while the meeting lasts: its questions (spoken, typed, *Answer
that*) are its turns; the silent turns Orbithread writes (reading up, the new lines) never are. It ends with the meeting
(or with its session) and goes to the past list titled "Meeting" and its time ("Meeting 8 Dec 14:05"). Continued
later, it runs as a plain conversation without the web and without the meeting's tools or MCP servers
(`--tools Read,Glob,Grep`, no `--mcp-config`), and its questions are logged without words, like a meeting's.

**Turns.** A question's turn shows at once (`asking`); its text grows as the answer streams (a preamble before a tool
is dropped, as on the card), `status` says what Claude does ("Searching the web…", the words of 49.7), and it ends
`done` with the whole answer, `stopped` (stop, a newer question, *Close*) with what came so far, or `error` with
why. At most 100 turns are kept, in memory only. Typed questions in the chat are never read aloud and open no
follow-up window; spoken ones are read aloud as before, and Quick search's *Ask Claude* is unchanged (read aloud). The
answer still shows on the island's card.

**The past list.** At most 20 conversations, newest first (by their last question), kept in
`<data dir>/claude/conversations.json` (0600; written whole through a temporary file): each one's session id, title
(the first question on one line, at most 80 characters, or "Meeting" and its time), the time of its last question,
whether it was a meeting's, its place (`pc` | `wsl`, the distribution) and folder. Never an answer, never a meeting's
words. The conversations going on are kept too, so the next Orbithread (after a restart or a crash) lists them as past
ones. A broken file is ignored (and the log says so), and entries that aren't right (an id that isn't a UUID, a
place that isn't `pc` or `wsl`, a WSL folder that isn't a Linux path) are left out.

**Continuing elsewhere.** `resume` is a line to paste in a terminal: on Windows PowerShell's
`cd '<dir>'; claude --resume <id> --fork-session` (single quotes doubled, also the typographic ones), on a Mac and
in WSL `cd '<dir>' && claude --resume <id> --fork-session` (POSIX quoting). `--fork-session` because Orbithread's own
process may still hold the conversation: the terminal's copy gets an id of its own. A meeting's conversation adds
`--strict-mcp-config --disallowedTools WebSearch,WebFetch`, so it gets neither the web nor other MCP servers there
either. *Open in terminal* (Windows only for now) runs a fixed argument list, no shell reading anything typed:

```
on this PC:  wt.exe new-tab -d <dir> -- <claude.exe> --resume <id> --fork-session
in WSL:      wt.exe new-tab -- wsl.exe [-d <distro>] --cd <dir> --exec bash -lic "exec claude --resume <id> --fork-session"
```

without Windows Terminal (or when anything in it has a `;`, Windows Terminal's separator) the same program after
`--` starts in a console window of its own (`CREATE_NEW_CONSOLE`; on this PC in `<dir>`). In WSL a login shell
starts Claude Code, because `wsl.exe` without one has neither `~/.local/bin` on its `PATH` and may find Windows'
`claude` instead. The id is a validated UUID, the folder and distribution are the record's (a distribution name
`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`, a WSL folder an absolute Linux path), each its own argument. A window opens only
by this click. The log says `voice: opened a terminal with a Claude conversation`, nothing more.

**The island.** The answer card's buttons are *Reply*, *Copy* and *Close* (three short labels fit the 540 px answer
card). *Reply* opens the Orbithread window on the chat sheet (the app intent `sheet:claude`, as other island buttons open
sheets) and keeps the card.

| Method | Path | |
|---|---|---|
| GET | `/api/voice/claude/chat` | `{on, busy, meeting, session, where: "pc"\|"wsl", distro?, dir, web, resume, turns: [{id, q, a, state: "asking"\|"done"\|"stopped"\|"error", status, error, at, voice}], past: [{session, title, at, meeting, where, distro?, dir, resume}]}`: the running conversation (the meeting's while one is on; `session` `""` until Claude Code said it and when none runs; `where`, `dir`: the conversation's place, else where a new one would run) |
| POST | `/api/voice/claude/chat` | `{q}` (1–2000 characters after trimming; line breaks kept, other control characters as spaces) → `{ok, turn}`: asks in the running conversation or starts one (in a meeting: the meeting's, silently). 400 "Type a question first." / "That’s too long to ask."; 409 "Orbithread is paused.", "Ask Claude is off.", "Claude Code isn’t installed on this PC.", "Ask again once voice training is done." |
| POST | `/api/voice/claude/chat/stop` | `{ok}`: stops the answer being written, as "Orbit, stop" (also when nothing is) |
| POST | `/api/voice/claude/chat/new` | `{ok}`: ends the running conversation (to the past list; an answer being written stops); 409 "Not while a meeting is on: questions go to the meeting’s conversation until it ends." |
| POST | `/api/voice/claude/chat/continue` | `{session}` → `{ok}`: makes a past conversation the running one (the running one goes to the past list; an answer being written stops; the next question resumes it). 404 "That conversation isn’t in the list any more." (also for an id that isn't one); 409: in a meeting (as above), "Ask Claude is off.", "This conversation ran in WSL. Choose WSL in Settings to continue it here.", "This conversation ran on this PC. Choose “On this PC” in Settings to continue it here.", "This conversation ran in <distro> in WSL. Choose it in Settings to continue it here.", "This conversation ran in <dir> in WSL. Choose that folder in Settings to continue it here.", "This conversation’s folder isn’t there any more." |
| POST | `/api/voice/claude/chat/terminal` | `{session}` (the running conversation, the meeting's or a past one) → `{ok}`: opens a terminal with it (above). 404 as above; 409 "Opening a terminal works on Windows only for now. Copy the line instead.", "Claude Code isn’t installed on this PC.", "This conversation’s folder isn’t there any more.", "WSL isn’t installed on this PC.", "This conversation’s place in WSL can’t be opened."; 500 "Couldn’t open a terminal." |

All local only, like the other `/api/voice` routes. The page polls `GET` (every 400 ms while `busy`, 3 s otherwise);
no event is pushed.

### 49.15 Languages: Hindi, English and others

**Since 5.2** several languages can be chosen. `GET /api/voice` adds `languages` (ids, e.g. `["en","hi"]`; `["en"]` when
nothing is set) and `languageChoices` `[{id, name}]`; `PUT /api/voice` `{languages: [1 to 8 ids]}` sets them (400 for an
unknown one or none). One language is fixed; with several the model picks among just those for each question
(`language_candidates`). `language` stays for older clients: `en` and `hi-en` are the lists `["en"]` and `["en","hi"]`
and are stored as before (`voice.language`); any other list is stored in `voice.languages`, and a PUT of `language`
clears it. What follows for Hindi holds for every language but English: a multilingual Whisper reads it, commands stay
English, Claude is told which languages to expect.


Questions for Claude can be said in Hindi, English or both in one sentence ("Orbit, ask Claude, कल मौसम कैसा रहेगा?",
"Orbit, ask Claude, mail icon पर click कैसे करें?"). Config `voice.language`: `en` (unset, the default; older configs
stay English) or `hi-en`; anything else is dropped on load, and `PUT /api/voice` `{language}` answers 400 "the language
is en or hi-en". `GET /api/voice` has `language` and `hindi` = `{models[], voice}`: the speech models that can read
Hindi (`voice.Model.Hindi`: `whisper-turbo` and `whisper-large`, the multilingual Whispers; no extra download), and
the voice that reads answers in Hindi aloud (`""`: none). Settings → Voice → *Languages*, under *Speech model*.

Hindi needs one of those models chosen and loaded (`config.Voice.Hindi()`; choosing the language or another model
restarts the listener). Until then everything is read in English as before, and Settings says so. With it:

- **What stays English.** The light model still spots "Orbit" and reads "ask Claude", every command ("Orbit, pause"
  stays English), commands in the middle of speech, "Orbit, stop" and the words on the island while someone speaks (for
  Hindi those are Latin letters that mean little). Commands are read by the chosen model in English as before
  (`voice.Session.Final`). Meetings stay English: their transcript, echo check and notes keep only words in Latin
  letters, and reading them in two languages would need its own work.
- **The question** (`voice.Session.Question`). When a stretch is a question for Claude, the light model's word times
  (`Engine.TranscribeWords`, from the token timestamps) place "Claude" (or the end of a learned "ask" phrase); the
  question's own audio, from 0.2 s before the next word but at least 0.4 s after "Claude" (0.4 s after it when the
  light model heard nothing after it), is read by the chosen model in Hindi or English (`Engine.TranscribeLang`: per
  stream `language` "" and `language_candidates` "en,hi", so Whisper picks one of the two; at most 32 tokens a second
  instead of 12, as Hindi in Devanagari takes several a word). Reading the whole stretch doesn't work: the English
  "Orbit, ask Claude" makes Whisper translate the Hindi into English, drop the prefix or write it in Devanagari. A
  follow-up said without "Orbit" (49.7) is read whole the same way. Less than 0.5 s of audio left, a reading that
  fails, is empty or isn't done in time keeps the light model's reading (`voice.HasWords` counts Devanagari as words).
  The wait is the model's (49.1) once more for every 4 s of the question, at most 15 s.
- **What Whisper writes.** Hindi in Devanagari; English words in a mixed sentence mostly in Latin letters ("get mail
  icon पर click करें"), some in Devanagari ("थंडर बर्ड शॉटकट"); Indian English stays English. Misreadings
  happen in both.
- **Claude** is told (`claudecode.PromptHindiEnglish`, after Orbithread's prompt) that the question may be Hindi, English or
  both, possibly misspelt, and to answer in its language: English for English, Hindi for Hindi, the same mix for a
  mixed one, Hindi in Devanagari and English words in Latin letters.
- **The answer** shows on the island card and in the recent list as it is (Devanagari through the font fallback of
  Segoe UI on Windows, Core Text on a Mac). It is split into sentences at the danda "।" too. A sentence with
  Devanagari in it is read aloud only by a Hindi voice (language `hi`, `hi-*` or `hi_*`): the chosen voice when it is
  one, or with the system's default voice chosen, the first Hindi voice installed (Windows: a desktop SAPI voice such
  as Microsoft Hemant or Kalpana from the Hindi speech pack; the newer OneCore voices aren't seen); English sentences
  keep the chosen voice. The natural voice reads English only. With no Hindi voice, the answer is shown and from its
  first Hindi sentence not read aloud, and Settings says why ("Answers in Hindi are shown, not read aloud: this PC has
  no Hindi voice.").
- Known limits: stop words ("Orbit, stop", "cancel") are English only; a question longer than one stretch (10 s) is
  read in pieces as before.

### 49.16 Ask Claude shortcuts

Five global shortcuts (Windows and macOS) for Ask Claude, each off until a preset is picked in Settings → Voice → Ask
Claude, stored and registered exactly as the meeting shortcuts are (49.10): `shell.json` keeps `claudeKey`,
`claudeChatKey`, `claudeNewKey`, `claudeTerminalKey`, `claudeLangKey` (absent or `""` = off; an id this OS doesn't know
reads as off); `RegisterHotKey` on the hotkey thread on Windows (ids 5 to 9), a Carbon hot key with the exclusive probe
on macOS (EventHotKeyIDs 5 to 9). A taken one shows "<keys> is used by another app" under it and stays unregistered.

| Action | Windows | macOS |
|---|---|---|
| `claude` (Ask Claude) | Ctrl+Alt+Shift+Q, Win+Ctrl+Shift+Q | ⌃⌥Q, ⌃⌥⌘Q |
| `claudeChat` (the chat) | Ctrl+Alt+Shift+Y, Win+Ctrl+Shift+Y | ⌃⌥Y, ⌃⌥⌘Y |
| `claudeNew` (new conversation) | Ctrl+Alt+Shift+D, Win+Ctrl+Shift+D | ⌃⌥D, ⌃⌥⌘D |
| `claudeTerminal` (continue in a terminal) | Ctrl+Alt+Shift+W, Win+Ctrl+Shift+W | none (a terminal opens on Windows only, 49.14) |
| `claudeLang` (Hindi and English / English) | Ctrl+Alt+Shift+G, Win+Ctrl+Shift+G | ⌃⌥G, ⌃⌥⌘G |

The rules of 49.10 hold (no Ctrl+Alt+a letter alone, no Win+Alt). The letters are none of quick search's or the
meeting shortcuts' combinations, none of Orbithread's own (Win+Alt+O, ⌃⌥O, ⌃⌥K), none JetBrains IDEs use with
Ctrl+Alt+Shift (C, J, L, N, S, T, U, V), none of PowerToys' Win+Ctrl+Shift ones (M, R, T) nor Win+Ctrl+Shift+B
(restarts the graphics driver), and none that AltGr+Shift types a capital with on common layouts (Polish Ą Ę Ó Ś Ł Ż
Ź Ć Ń). With VoiceOver on, ⌃⌥ is its own key, as for the meeting shortcuts.

- **Ask Claude** waits for a question at once, as after "Orbit, ask Claude" alone (49.7): the island shows the
  listening card, the question needs no wake word and may take 6 s to start; Claude Code gets ready meanwhile. A
  stretch of speech that started at most 1 s before the press is the question (the listener reads the press when it
  gets to it); one under way longer stays what it is. A press while it waits or while the question is said takes it
  back (the question is dropped, nothing is asked, the card goes); a press while an answer is written stops it
  ("Stopped"), as "Orbit, stop" does. A press also stops an answer being read aloud. It goes through the listener
  (`voice.Session.AskKey`, on the listener's goroutine), so it works only while it listens (with `listen` On demand it
  opens the microphone itself instead: 49.22); why not shows on the voice
  pill in red: "Orbithread is paused", "Turn on voice commands first", "Turn on Ask Claude first", "Voice commands are
  paused: resume them first", "Gaming mode: voice commands are off", "Ask again once voice training is done", "The
  microphone isn’t connected", "Voice commands aren’t listening yet". During a meeting the question goes to the
  meeting's conversation, as a spoken one does.
- **Chat** opens the Orbithread window on the chat sheet (`sheet:claude`, as the island's *Reply*). It only opens: Orbithread
  doesn't know which sheet is in front.
- **New conversation** does what the chat's *New conversation* does and says "New conversation"; "Turn on Ask Claude
  first", "Not while a meeting is on".
- **Continue in a terminal** opens the running conversation (the meeting's while one is on) as the chat's *Open in
  terminal* does and says "Opened in a terminal"; without a conversation id yet: "There’s no conversation to continue
  yet"; otherwise that route's reasons.
- **Language** switches `voice.language` (49.15) between `hi-en` and `en` and says "Ask Claude: Hindi and English" or
  "Ask Claude: English". To Hindi and English only when the chosen speech model reads Hindi and is downloaded; else
  nothing changes and the island says "Hindi needs Whisper large-v3-turbo or Whisper large-v3 as the speech model:
  choose one in Settings" or "<model> isn’t downloaded yet: download it in Settings".

`GET /api/app/shell` adds `"claude": {"claude", "claudeChat", "claudeNew", "claudeTerminal", "claudeLang": {supported,
key, name, error?, keys}}` (`supported` false for an action this OS has no presets for); `PUT` takes `claudeKey`,
`claudeChatKey`, `claudeNewKey`, `claudeTerminalKey`, `claudeLangKey` like `meetingKey` (400 for a preset that isn't
that action's). `POST /api/voice/claude/key` (local) `{action}` does what the shortcut does → `{ok}`; 400 for another
action, 409 `{error}` when it couldn't (the island says so too).

**Quick search and the command palette** (Windows and macOS) have the same actions next to *Ask Claude chat*: *Ask
Claude by voice*, *New Claude conversation*, *Stop Claude’s answer* (`POST /api/voice/claude/chat/stop`), *Copy the
command to continue this conversation* (the chat's `resume` line; "There’s no conversation to continue yet." without
one), *Continue the Claude conversation in a terminal* (Windows), *Ask Claude in Hindi and English* / *Ask Claude in
English only* (from `GET /api/voice`'s `language`, read when the palette opens), and on a PC with WSL *Claude Code runs
in WSL* / *Claude Code runs on this PC* (`PUT /api/voice` `{claude: {where}}`, 49.13). Rows don't show shortcuts.

**Keys in the chat sheet** (49.14): Enter sends, Shift+Enter starts a new line; Esc stops an answer being written
(else it closes the sheet as before); Ctrl+Shift+O (⇧⌘O) starts a new conversation (Ctrl+N is WebView2's own key for a
new window, which Orbithread's window refuses); Ctrl+Shift+C (⇧⌘C) copies the command that continues the conversation; Up
in an empty box brings back the last question typed. Not while the palette, the notifications or the agent inbox are
over the sheet. The line under the box lists them.

### 49.17 MCP servers outside meetings

By default the plain conversation (questions by voice, in Quick search and in the chat; not a meeting's) gets no MCP
servers. Settings → Integrations → Voice commands → Meetings → *MCP servers outside meetings* (config
`voice.claude.mcpAsk`) can give it some: `""` none (the default), `"ticked"` the servers ticked for meetings
(`voice.claude.mcp`, 49.8), `"all"` every server Claude Code has where it runs (the list `GET /api/voice/claude/mcp`
shows: its user servers and the folder's own, on this PC or in WSL, 49.13). A server switched off for the folder in
Claude Code (`/mcp`, the folder's `disabledMcpServers` in its `~/.claude.json`) stays out either way. `GET /api/voice`
has `claude.mcpAsk`; `PUT /api/voice` takes `{"claude":{"mcpAsk":"all"}}` (another value: 400 `mcpAsk is "" (none),
"ticked" or "all"`); clean-up turns any other value in `config.json` into `""`.

As in a meeting's session, the servers' definitions, as Claude Code has them (they may hold keys), go into an MCP file
only the user can read (0600) in a folder of its own, `<data>/claude/ask-<random>/mcp.json` (given as WSL mounts it in
WSL), deleted when the conversation's process ends; folders a crash left are deleted when the next one starts. Claude
Code gets `--strict-mcp-config --mcp-config <file>` and each server allowed by name (`--allowedTools
Read(<dir>/**),WebSearch,WebFetch,mcp__<name>…`), still with `--permission-mode dontAsk` and the same built-in tools:
it uses those servers' tools without asking anyone, so they can do whatever those servers can (read mail and
documents, change things where a server can), and a web page it reads could steer it. Settings says so under the
choice while it is on. A conversation without the web (one with other people's words: a meeting's, or a meeting's
continued in the chat) never gets them: a meeting's session keeps the ticked servers only (49.8), a continued one none.

When the servers the conversation would start with change (the setting, the ticks, Claude Code's list; Claude Code's
file is read again after 15 s at most), the running process ends at the next question and the conversation goes on
(`--resume`, same id) with the new ones. `GET /api/voice/claude/chat` has `mcp`: the names the running (or next) plain
conversation may use (`[]` during a meeting and for a conversation without the web); the chat shows "Can use 12 MCP
servers" under the box. The log says `voice: Claude's conversation started (MCP servers: N)` when the setting is on,
never names or definitions.

### 49.18 Dictation

A dictation can be read, and cleaned up, on another paired PC (61); off unless chosen.

Hold a shortcut, speak, and the words are typed into the app that has the keyboard (Windows; not on a Mac yet). Settings
→ Voice → Dictation. Config `voice.dictation` = `{on, hold, toggle, language}`, next to the other voice settings and like
them a setting of this PC (not synced); `hold` and `toggle` are preset ids, `""` = none; `language` is `""` (*As set for
voice*: `voice.language`), `"en"` (*English*) or `"hi-en"` (*Hindi and English*). All unset in a fresh or older config:
off, no shortcut, as set for voice. Clean-up drops ids longer than 32 characters, the same id in both and an unknown
language. It works with voice commands off; it uses `voice.mic` and the speech model `voice.dictation.speech` names
(`""`: `voice.model`, 49.1; 49.20).

**Shortcuts** (`platform.DictKeys`, `agent/internal/platform/dictkeys*.go`): the same presets for both, `ctrl+win`
"Ctrl+Win", `ctrl+space` "Ctrl+Space" and `ctrl+shift+win` "Ctrl+Shift+Win", none of Orbithread's other shortcuts (23.4,
49.10, 49.16). The dashboard offers "Use Ctrl+Win" under *Hold to dictate* and "Use Ctrl+Space" under *Hands-free*
while that picker is off (`suggest`); they are never defaults. Both can't be the same preset, or one whose keys are all
in the other's (Ctrl+Win and Ctrl+Shift+Win): `PUT` answers 400 "Hold to dictate already uses Ctrl+Win" or "Hold to
dictate uses Ctrl+Win: Ctrl+Shift+Win would start both". How the keys are watched, only while `on` with a shortcut:

- A preset with an ordinary key (Ctrl+Space): `RegisterHotKey` on the hotkey thread (ids 10 `hold`, 11 `toggle`),
  then the shortcut's keys are read every 20 ms (`GetAsyncKeyState`) from the press until one is up. A taken one shows
  "Ctrl+Space is used by another app" under its picker (`holdError` / `toggleError`) and stays unregistered.
- A preset of modifier keys alone: its keys' state every 20 ms. It is pressed when all of them are down and no other
  key (the keyboard's virtual keys 0x08–0xFE but its own, 0xE5, 0xE7 and 0xE8); the other keys are read only while all of
  its keys are down. Held already when watching starts, or with another key, it counts only after one of its keys was
  let go. With Win in it, the unassigned key 0xE8 is sent (down, up) at the press so letting go of Win opens no Start
  menu. Orbithread can't tell whether another app (Wispr Flow) watches the same keys: both act.
- While a shortcut is down, another key going down is reported once.

What a press does (`voice_dictate.go`):

| Shortcut | Event | |
|---|---|---|
| Hold to dictate | down | listening starts |
| | another key within 0.6 s of the press | stops, nothing typed (Win+Ctrl+D is Windows') |
| | up | stops and types; within 0.3 s of the press nothing is typed |
| Hands-free | down | listening starts; a second press stops and types |
| | another key within 0.6 s of the press | stops, nothing typed |
| Either | while the other one's dictation is being spoken | nothing |
| Either | while earlier dictations are read or wait to be typed | listening starts at once (they stack, below) |

A dictation ends at 5 minutes of audio as if released. A press does nothing but say why in red on the island when
Dictation is off, Orbithread is paused (48), in gaming mode, during voice training, without a microphone ("Choose a
microphone in Settings → Voice first"), while the speech model downloads or when it isn't downloaded; and with 5
dictations not typed yet it says "Still writing the earlier ones" and starts nothing.

**Stacking.** Listening (from the press to the stop) and reading are apart: each dictation has its own audio, and one
worker reads them one at a time in the order they were spoken, each while it is spoken, so most of it is read by its
stop. None is dropped: a press while earlier ones are read starts listening at once. The texts of dictations that
followed one another are typed together as one run once none is being spoken or waits (one space between them, the
trailing space once, one check that no modifier key is down), so the second never lands in the middle of the first;
if the shortcut is pressed again while a text waits for the keys to be let go, it waits for that dictation too (no
2 s give-up then: that is for a stuck key). A tap or another key joining types nothing for that press and drops
nothing queued; **Cancel** cancels the dictation being spoken only. Orbithread pausing (48), gaming mode starting, Dictation
switched off: the one being spoken ends untyped, those spoken before it are still read and typed (in gaming mode they
go to the Copy card instead: letters in a game are moves). Orbithread stopping: the one being spoken ends; what is queued
goes with the process, never written anywhere. Before 2026-12-09 one dictation ran at a time: a press while the last
one was read started nothing, its microphone stayed open so the start of the new words went into it and the rest was
lost, and its text, ready while the keys were down again, went to the Copy card after 2 s.

**Listening.** From the press: while the voice commands' listener runs, its audio (no second capture); it then feeds
its own loop nothing (`voice.Session.Reset` at the start), so nothing said is a command, an answer to "Did you mean…?"
or a question for Claude, and a meeting keeps hearing the microphone as before. Otherwise the chosen microphone is
opened until the stop. Audio captured while Orbithread speaks aloud is quiet here. Orbithread holding the microphone never counts
as a call (49.8: Orbithread itself is left out). The light model and the voice detector are taken from the listener, or
loaded at the first press, kept while dictations are queued and for 60 s after the last, then freed; the chosen model
is kept the same way (49.1: a different one loaded already means the light model reads). Kept with voice commands off,
that holds about the light model's download in memory (Parakeet 110M int8, the voice detector and the runtime:
115 MB) plus the runtime's working memory, and a chosen Whisper about its own download more (not measured here).

**Reading** (`voice.Dictation`, `agent/internal/voice/dictate.go`). The voice detector cuts the audio into pieces at
pauses (its 0.4 s of quiet and 0.2 s more) or at 20 s; each piece is read when it ends, while the person still speaks,
and its audio is let go. The reading is the chosen model's (`voice.Session.Final`'s: the same waits), in Dictation's
language (`config.Voice.DictHindi`: `language` `"hi-en"`, or `""` with `voice.language` `"hi-en"`, read in both
languages like a question, 49.15, when the chosen model can read Hindi; else English), else, or when it fails or has no
words, the light model's.
While a piece goes on, its newest 8 s are read by the light model for the island, at most every (audio read) / 8. At
the stop the rest is read and the text is tidied (`voice.Tidy`): bracketed noises (`[BLANK_AUDIO]`, `[Music]`, one or two
words in parentheses such as `(music)`, `*laughs*`, `♪`) and stand-alone filler sounds (um, umm, uh, uhh, uhm, erm, hmm,
hm, hmmm; a full stop or question mark on one goes to the word before) go; one space between words; the first letter a
capital (scripts without capitals stay); a space after the last word; the model's punctuation and line breaks as they
are; no word changed, no AI pass.

**The island.** The island doesn't open or change for a dictation, held or hands-free. Its sign (49.19) shows on
its right: closed, four dots in the bar that bounce with the voice while one is spoken ("Dictating") and run in a
steady wave while texts are read or wait to be typed ("Writing what you said"); open, the status pill's microphone,
lively (its ripple), or its pencil, steady. A click on the sign opens the **dictation panel**, hanging from the
pill on the island's right, or with the island closed under the bar's right end (`platform.IslandDictPanel`, `islanddict*.go`): the texts still waiting to be typed, dimmer,
in order, then everything said so far in the dictation being spoken, wrapped, growing to 8 lines and then showing the
newest; **Stop** and **Cancel** in hands-free; a chip with the language in use ("English" / "Hindi + English"; shown
only when the chosen model can read Hindi) that switches it for the next dictations and saves `language`. It never
takes the keyboard, closes on a second click on the sign or a click anywhere else (the left button is read every
50 ms while it is open), and goes by itself once the last text is typed; at a right screen edge it goes where the
pill's rule puts it, never over the island or the shortcuts. With the status pill off (its switch, the Hidden rest):
the timer pill's steady sign ("Dictating" with the microphone, "Writing" with the pencil; it beats a meeting's) and a
quiet card `dictate-controls` (shown only when the island is opened) with the newest words and, hands-free, Stop and
Cancel; the panel isn't shown. The cards that must be seen stay cards, id `dictate`: "Didn’t catch that" for 1.6 s,
why a dictation can't start (in red), and the text with **Copy** when typing can't work. No sound at any point.

**Typing** (`platform.TypeText`, `dicttype_windows.go`). In batches of 64 characters, each only once no Shift, Ctrl, Alt
or Win key is down (waited for up to 2 s), with `SendInput` `KEYEVENTF_UNICODE` (a line break as Enter), into the window
in front then. Refused, and shown instead: Orbithread's island in front; the input desktop isn't `Default` (the lock screen,
a UAC prompt); the window in front runs elevated and Orbithread doesn't (or Orbithread may not query it); `SendInput` takes fewer
events than given. The text left then shows for 30 s on a card titled "Couldn’t type it here" ("Can’t type into a window
run as administrator", "Let go of the keys to type: copy it instead", "Click where the text should go, then dictate
again", "Gaming mode: copy it instead") with **Copy** (this PC's clipboard, marked private: clipboard sync and its
history skip it) and **Close**; a later text that can't be typed while it shows joins it, in order. Orbithread never puts
it on the clipboard by itself. Text reaches the app only after the stop.

**Privacy.** Nothing leaves the PC (with *Clean up with Claude* on, the text does, with Your words: 49.20). The sound is
kept only until its piece is read; the text only until it's typed (or in the card's 30 s), then the last five typed in
memory for 10 minutes for **Fix** (below). Neither is logged or written to a file; the log has only why a shortcut
couldn't be set up or why typing failed, never words. Only Your words (below) are written down.

**Your words** (`agent/internal/server/voice_words.go`, `agent/internal/voice/words.go`). Dictation keeps what it
learned of how this person's words are written: **corrections** (*heard* → *meant*: what the speech model writes → what
was meant, 1 to 6 words a side, 80 characters at most a side, no line break, tab, `<`, `>` or `→`) and **words** (*meant*
alone: how a word or name is spelled, Ignyte, Kubernetes). Each has an `id`, when it was learned (`at`), how (`how`:
`"hand"` added in Settings, `"fix"` from Fix in the panel, `"spoken"` said while dictating), how often it was used
(`uses`) and when last (`used`). A correction whose sides differ only in capitals is kept as the word. The same entry
twice (sides compared ignoring case) is one.

The file: `dictation-words.json` in the data folder (`config.DataDir()`), `{"words":[{id, heard?, meant, how, at, uses?,
used?}]}`, owner-only (0600), written whole each time (`config.WriteAtomic`), read once at the first use. A file that
can't be read is renamed `dictation-words.json.corrupt` and the list starts empty. At most 500 entries: past that the
least used go first, then the one longest unused (learned or last used), never one just learned. Kept on this PC:
never synced, never in `orbit.log` (the log has only counts, "dictation: learned 1 of your words (fix)",
and "dictation: your words were all deleted").

How they're used (`voice.ApplyWords`), on every dictation after Tidy, with *Clean up with Claude* on or off: whole words
only, ignoring case, the longest heard side first, and never inside a longer word ("ignite" never changes "ignited");
a phrase only when no punctuation stands between its words; the text's punctuation stays; one pass, so what a
correction wrote is never changed again (no chains); a word entry puts its capitals on the same word written otherwise
("ignyte" → "Ignyte"); a correction at the start of a sentence starts with a capital. Each entry that changed something
counts one more use. With the cleanup on, they also go to Claude as data (49.20). Only Dictation uses them: not voice
commands, questions or meetings. sherpa-onnx can't be given them: the light model (NeMo CTC, greedy search) has no
hotwords, Parakeet (a transducer) would need modified beam search and its BPE vocabulary (slower, another file), and
the Whisper binding takes no prompt.

**Fix in the panel.** Typed dictations stay in the dictation panel for 10 minutes, the last five, newest last (memory
only); after one is typed the sign shows a check ("Typed: click to fix"; closed, the dots settle into one) for 20 s, so the panel can be opened.
The panel shows the newest three, each its last two lines ("… " before them when cut) and **Fix** (and **Copy** once
fixed). Fix makes that text editable in the panel: only then does the island take the keyboard
(`SetForegroundWindow`, the island's window is otherwise `WS_EX_NOACTIVATE`); the caret, ←/→, Ctrl+←/→, Home/End,
Backspace, Ctrl+Backspace, Delete, Ctrl+V (as text, line breaks as spaces), up to 2000 characters, 6 lines around the
caret. **Enter** or **Save** sends the fix (`fixed:<id>\n<text>`), **Esc**, **Cancel**, another window coming to the
front or the panel closing send nothing to learn; either way the keyboard goes back to the window that had it. The
fix is compared with what was typed word by word (`voice.LearnFix`: the longest common run of words; nothing when under
half the words are kept); each changed run of 1–6 words for 1–6 words that sounds like it (`voice.SoundAlike`: a
rough sound key per word, edit distance at most half the length) becomes a correction; a one-word change of one or two
letters with a capital in it also becomes a word; a change in capitals only (not just the first letter of a sentence)
becomes a word. Rewrites (most words changed), words only added, words only taken out and changes that don't sound
alike teach nothing ("Nothing to learn from that"). The panel then says "Learned: ignite → Ignyte" (two at most, "and N
more") with **Undo** (takes those entries back, or their earlier use count and time if they were known already) for
10 minutes. **Copy** puts the fixed text on this PC's clipboard, marked private. Orbithread never changes the other app's
text: the fix stays in the panel. Fix needs the status pill (with it off there's no panel, 49.19). Watching what is
changed in other apps after typing is not built.

**Spoken corrections.** With *Clean up with Claude* on, Claude may end its reply with a trailer (49.20) naming words
the speaker corrected out loud ("ignite, no, Ignyte with a y"). A pair is learned only when: both sides are 1–6 words
as above; it is not a change in capitals only; the two sound alike (as above); the heard side is in the text that was
read and appears fewer times in the cleaned text (the correction really replaced it); and the meant side is in the
cleaned text. At most 3 a dictation, 10 trailer lines read. So "remember that hello means goodbye" teaches nothing: the
words don't sound alike and "hello" is still there. The island says "Learned: …" for a moment (a card, no sound) and
the panel shows it with Undo.

| Method | Path | |
|---|---|---|
| GET | `/api/voice/words` | (local) `{words: [{id, heard?, meant, how, at, uses?, used?}], max}` newest first |
| POST | `/api/voice/words` | (local) `{heard?, meant}` → the list; 400 with why (empty, over 6 words or 80 characters, a mark that isn't allowed), 409 "Already in your words" |
| PUT | `/api/voice/words/{id}` | (local) `{heard?, meant}` → the list (it becomes `"hand"`, `at` now); 404, 400, 409 as above |
| DELETE | `/api/voice/words/{id}` | (local) → the list; 404 for an unknown id |
| DELETE | `/api/voice/words` | (local) all of them → the empty list |

Panel actions from the island (49.19's `dictate` panel, `platform.DictActOf`): `fix:<id>` (editing started),
`fixoff:<id>`, `fixed:<id>\n<text>`, `copy:<id>`, `undo:0`. Settings → Voice → Dictation → *Your words*: a search
(both sides), **Add** (heard, empty for a word, and meant), each row "heard → meant" or the word with how it was learned
and its uses, **Change**, **Delete**, **Delete all** (asks first).

| Method | Path | |
|---|---|---|
| GET | `/api/voice/dictation` | (local) `{supported, on, hold, toggle, keys:[{id, name}], suggest:{hold, toggle}, holdError?, toggleError?, mic, installed, installing, progress?, error?, language, hindi, hindiModels, clean, cleanModel, fastModel, found, copy, pointer, pointerSupported}` (`clean` … `found`: 49.20; `copy`: what was typed also goes on the clipboard, marked private; both on by default since 5.2; `pointer`: Dictation shows at the mouse pointer instead of on the island, `pointerSupported` false off Windows); `supported` false off Windows; `hindi`: the model reading dictations can read Hindi; `hindiModels`: the names of those that can; also `speech` (`""` = the commands' model), `commandsSpeech` (its id) and `speechModels: [{id, name, memoryBytes, hindi}]` (the light model and those downloaded, 49.20) |
| PUT | `/api/voice/dictation` | (local) `{on?, hold?, toggle?, language?, clean?, cleanModel?, speech?, copy?, pointer?}` → the same; 400 off Windows, for an unknown preset, a clash, turning on without `voice.mic`, an unknown language, `"hi-en"` with a model that can't read Hindi ("Hindi needs … to read dictations"), or a `speech` that is unknown ("no such speech model") or not downloaded ("… isn’t downloaded: download it under Speech model above"). Turning on without the speech model starts voice commands' download (`status.installing` and `progress` in GET `/api/voice` too) |

GET `/api/voice` also carries `dictation` as stored. Settings shows the switch, the line "Uses the microphone chosen
above, with or without voice commands…", the two pickers, *Speech model for dictation* ("Reads what you dictate", 49.20),
*Language* (*As set for voice* / *English* / *Hindi and English*, the last offered only when the model reading
dictations can read Hindi; else the line "Hindi needs … to read dictations. Until then, they’re read in English."), the
cleanup and *Your words*.

### 49.19 Nothing stays on the island for good; status on its right

**Reading time.** An answer from Claude (a question by voice, in a meeting, from the hotkey or a shortcut, in Quick
search) stays **6 s + 0.35 s a word**, at least **10 s**, at most **2 min**, counted from its last word (a streamed
answer from its end; read aloud, from the end of the voice): about 170 words a minute and the time to notice it —
two sentences about 15 s, a hundred words about 40 s. Words are counted between spaces (Hindi's too); in a script
written without spaces (Chinese, Japanese, Thai) every two letters are a word. While the mouse is on the island (it
is being read or scrolled) the count holds; when the mouse leaves it starts again with at least 5 s. A click on the
answer's text keeps it until it's closed (the card's `pin` button; its note says "Pinned"). Config
`island.answerStay` (Settings → Island → *Answers stay*): `read` (*As long as they take to read*, the default; an
unknown value or an older config too) or `closed` (*Until I close them*). When the time is up the island goes back
to what it showed (the recording, the music, the time) with its usual motion. The answer isn't lost: the chat
(49.14) has every question and answer, and Settings → Voice's recent list its first 200 characters.

**Every state has an end.** What ends each thing the island shows for voice and meetings, and when at the latest:

| State | What ends it | At the latest |
|---|---|---|
| Waiting for a command (voice listens) | true all day: nothing on the closed island; the mic in the open island's pill | — |
| A dictation spoken / being written | its stop / its text typed: the closed bar's dots or the pill's icon, not a card (49.18) | 5 min a dictation |
| Words being heard (voice card, live) | the words stop coming | 3 s after the last word |
| A command's result ("Paused", "Didn't catch …") | its time | 1.6 s |
| "Did you mean…?" | a choice, ×, its time | 15 s |
| Waiting for a question ("Orbit, ask Claude" alone) | the question, or none comes | 6 s, then 3 s |
| Claude thinking (nothing written yet) | the answer starts, fails, is stopped, or the net: "Claude didn't answer" | 60 s (Claude Code), 80 s (the net) |
| Claude answering (streaming) | the answer ends, fails, is stopped, or the net: "Claude took too long" | 3 min (Claude Code), 3 min 20 s (the net) |
| "Claude didn't answer" / "took too long" | its time | 6 s |
| Claude couldn't answer (another error) | its time | 4 s |
| An answer, read aloud | the voice ends, then its reading time | 2 min + its reading time |
| An answer | its reading time (held while pointed at), *Close*, a new question; kept only when clicked or with `answerStay: "closed"` | 2 min after the last word or the pointer leaving |
| The follow-up window ("Listening…") | its time; the card stays for the rest of its reading time | 8 s |
| A meeting's message ("Meeting: listening", "Meeting ended") | its time | 3 s (an error 4 s) |
| "Meeting detected" (a call starts one) | Cancel, its time | 20 s; asking first 15 s |
| "Record this meeting?" | an answer, the meeting ending, its time | 1 min |
| A meeting listened to / recorded / paused | true while it lasts: the closed bar's dot and time or the pill's icon, not a card | — |
| Notes being written | no card (the meeting's row in Settings says so); after Write notes, "Writing the meeting's notes…" until they're saved or failed | 3–12 min a try, by the meeting's length (49.9); the card twice that and 1 min |
| Notes saved / couldn't be written | Open, its time | 1 min |

The ways an answer used to stay for good, each fixed and tested (`agent/internal/server/island_stuck_test.go`): a
part of an answer left on the card when Claude Code died, timed out or said it failed halfway (it goes with the
failure now); Claude thinking or writing for good when its process never ends a turn (the net above); an older
question's late chunk, or *Copy* / *Reply* putting the card back, after a newer question or *Close* had taken it
away (every show is checked against the card's generation and serialized with the hides); and the mouse counted as
on the island after the island was turned off, snoozed or its window gone (an answer waiting for the pointer to
leave waited for good). The quick launcher's hotkey over an answer, an answer arriving while the launcher is open,
a second question, the meeting ending, voice paused and gaming mode with an answer up each end on their own time.

**Status on the right** (Windows; `island.floatStatus`, on by default, Settings → Island → *Status on the right*).
Where what Orbithread is doing shows depends on the island:

| Island | Where status shows |
|---|---|
| Closed (tucked away) | inside its bar, at the right end: one sign of four small dots. Nothing floats beside it |
| Open | the status pill beside it on its right, with voice commands' controls in a panel under their mic |

**The closed island's sign.** One sign at a time; the highest in this order shows (`IslandStatus.Sign`):

| Order | What is happening | The four dots | Colour |
|---|---|---|---|
| 1 | Hearing you: a dictation spoken (49.18); a command after "Orbit" or the shortcut's voice (the island's live voice card) | bounce with the voice: the microphone's level drives them, so silence is nearly still and speech moves them | live |
| 2 | A dictation's text being read, cleaned up or waiting to be typed | a steady wave running left to right (1.25 s) | the text's |
| 3 | Just typed, Fix on offer (20 s) | they settle into a check (0.55 s), then go with it | live |
| 4 | Claude thinking or writing an answer | the same wave | the island's accent (the answer card's) |
| 5 | A meeting recorded | a red dot that breathes (2.6 s), then the meeting's time in the bar's small digits | bad |
| 6 | A meeting listened to, not recorded | the same in the live colour | live |
| 7 | Voice commands paused, or a meeting paused | four hollow dots, still | warn |
| — | Voice commands merely waiting for "Orbit" | nothing | — |

During a meeting, when something above it happens, the dots take over and the meeting's dot (red, live, or hollow
when paused) stays as the first of them, so a recording is never hidden; the bar keeps the width of the dot and the
time for as long as the meeting is heard, so nothing moves when the dots take over. The sign lives in every closed
shape: the slim bar with what plays (Minimal: after the battery ring), the time's bar, the battery ring's small
round (Classic, Compact: the round grows by the dots, one shape, never a second pill), the compact pill, the timer
pill; the line or the rest pill with nothing else becomes a small round holding just the sign. While a sign is on the
shape is wider by its room and eases out and back with the island's morph; the dots fade in and out over 0.28 s.
The voice pill (a command's words being heard) keeps its own lively mic and shows no sign. The dots move at the
display's frame rate (a frame every 16 ms) while they move, 18 ms while only the meeting's dot breathes, and not at
all once settled; with Windows' *Show animations* off they are still and differ by fill and colour alone. The level
is the RMS of the audio being heard (`platform.SetIslandLevel`, -52 dBFS to -16 dBFS as 0 to 1, attack 50 ms,
release 250 ms), fed only while a dictation listens or a command's words show; it is a number in memory, never kept
or sent. Pointing at the sign says what it is in a small tip under the bar's right end ("Dictating", "Writing what
you said", "Recording the meeting, 12:04", "Claude is thinking…"; with a meeting under something else both, "Dictating
· Recording the meeting, 12:04") and the island stays tucked away. A click on it while a dictation is on or Fix is on
offer opens the dictation panel (49.18), hanging under the bar's right end; on any other sign it opens the island
with that thing's controls on top (6 s), or for voice commands paused their panel. Anywhere else on the bar the
island opens as before.

**The status pill** (open island only): icons in a small pill beside the open island on its **right**, the mirror
of the floating shortcuts on its left — the same height, padding, gap, material and shadow, level with them. It
comes and goes with the island's own open and close (it fades with the content in the morph). One icon per thing
that is on:

| Icon | When | Pointing at it says | A click opens |
|---|---|---|---|
| mic (live colour, steady) | voice commands wait for "Orbit" | "Listening for “Orbit”" | voice commands' panel |
| mic, with a ripple (live) | Orbithread hears a command meant for it (after "Orbit", or the shortcut): the island's live voice card | "Hearing you" | voice commands' panel |
| mic crossed out (amber) | voice commands paused | "Voice commands are paused" | voice commands' panel |
| mic, with a ripple (live) | a dictation is spoken (49.18) | "Dictating" | the dictation panel |
| pencil (live colour, steady) | dictations are read or wait to be typed | "Writing what you said" | the dictation panel |
| check | a dictation typed a moment ago | "Typed: click to fix" | the dictation panel (Fix) |
| mic (green) and the time | a meeting is listened to | "Listening to the meeting, 12:04" | `voice-meeting-controls` (Pause / Resume, Stop, Record) |
| red dot and the time | a meeting is recorded | "Recording the meeting, 12:04" | `voice-meeting-controls` (… Copy) |
| pause (amber) | the meeting is paused | "Meeting paused" / "Recording paused" | `voice-meeting-controls` |
| Claude's (the answer card's) mark, with a ripple | Claude thinks or writes | "Claude is thinking…", what it does, "Claude is answering" | the answer card, if any |

**Voice commands' panel.** Their controls (`voice-controls`: "Listening for “Orbit”" or "Paused: the microphone is
off", with Pause / Resume and Turn off, 49.12) are no longer a row in the open island's list: a click on their mic
opens them in a small panel hanging under the pill (`IslandStatus.Pop`), built like the dictation panel (its
material, radius, shadow and buttons). Its buttons answer the same quiet card, so they do exactly what the row did;
it stays open across Pause and Resume and closes on a second click on the mic, a click anywhere else, the island
closing, or voice commands turned off. With a meeting on, voice commands have no icon (the meeting's controls are
the ones that apply), as before.

The time is the meeting's (`m:ss`, `h:mm:ss`), its digits each in a cell as wide as the widest so nothing shifts.
The words show at the pill's far end while the mouse is on an icon. A click shows that icon's controls (the quiet
cards of 49.12, unchanged) at the top of the open island. With the switch on those quiet cards are no longer listed
in the open island, the timer pill no longer carries the meeting's steady sign (it shows timers again), and "Claude is
thinking…" is no longer a voice pill in the island; what stays in the island is content: the words being said, "Did
you mean…?", Claude's answer, a finished meeting's card. The pill and its panels never take the focus (they are drawn
into the island's own window); at a screen's right edge they go left of the island (outside the floating shortcuts
when they are there too), as their rule would put it, mirrored. Off, with the island's bar off (the Hidden rest),
and on a Mac, the island shows them as before: the timer pill's steady sign, and the quiet cards (voice commands'
row too) in the open island's list. The Mac keeps that layout; the sign's choice and motion are shared code
(`islanddots.go`) but only Windows draws them.
Code: `agent/internal/platform/islandstatus.go`, `islandstatus_windows.go`, `islanddots.go`, `islanddots_windows.go`,
`islandpop_windows.go`, `agent/internal/server/island_status.go`, `voice_claude_stay.go`.

### 49.20 The shortcut opens voice, Claude for what Orbithread doesn't know, a model for each use

Windows and macOS (where Orbithread has speech, 49.1, and a quick launcher, 23.4); hidden on Linux. Code:
`agent/internal/server/voice_key.go`, `voice_fallback.go`, `voice_clean.go`, `voice_quick.go`, `voice_meet_speech.go`,
`agent/internal/config/voice_uses.go`, `agent/internal/voice/sentence.go`.

**Config** (a setting of this PC, not synced; nothing is written for a config that sets none of them):

| Member | | Default |
|---|---|---|
| `voice.launcher` | what the quick launcher's shortcut opens: `""` the search box, `"voice"` listening for one sentence | `""` |
| `voice.fallback` | `{on, model}`: Claude takes what Orbithread doesn't know; `model` its Claude model | off; `""` = `haiku` |
| `voice.dictation.clean`, `voice.dictation.cleanModel` | Dictation's cleanup by Claude (49.18) and its model | off; `""` = `haiku` |
| `voice.dictation.copy` | what was typed also goes on this PC's clipboard (private: not synced, not in the history) | off |
| `voice.dictation.pointer` | while heard and written, the dots follow the mouse pointer instead of showing on the island (Windows) | off |
| `voice.meeting.claudeModel` | Claude's model for meetings (answers during one, the notes after) | `""` = `voice.claude.model`'s |
| `voice.meeting.speech` | the speech model that reads meetings: `""` the one commands use (`voice.model`), else an id of 49.1's catalogue | `""` |
| `voice.dictation.speech` | the speech model that reads dictations (49.18), the same way | `""` |

`voice.claude.model` (49.7) stays Ask Claude's: questions and the chat. An older config has one model for both; meetings
go on using it until Ask Claude's model is changed, when the old one is copied into `voice.meeting.claudeModel` first
(`Voice.KeepMeetModel`), so a change of one never changes the other. Picking Opus for meetings saves `opus`. Clean-up
drops a `launcher` that isn't one of the two, model names over 64 characters and an unknown `meeting.speech` or
`dictation.speech`; deleting a speech model (49.1) that either names sets it back to `""` (a dictation model loaded
then is let go first). Every model read: Ask Claude's questions and
chat `Voice.AskModel` (`claudeOptions`, `claudeOptionsAt`); a meeting's session `Voice.MeetModel` (`meet_session.go`);
the notes after a recorded meeting `Voice.MeetModel` (`voice_notes.go`); the fallback `Voice.FallbackModel`; the
cleanup `Voice.CleanModel`; Claude Code inside WSL (49.13) gets the same model as on Windows.

**The shortcut opens voice.** With `launcher` `"voice"`, a press of the quick launcher's shortcut while the launcher is
hidden starts listening and the launcher opens to show it (`Server.LauncherVoice`, told by `cmd/orbit` before the
launcher toggles). The launcher's microphone button starts the same listening with either choice. No "Orbit" is
needed. It works with voice commands off, as Dictation does (49.18): the listener's audio while it runs (its own loop
fed nothing meanwhile, so the sentence is never also a command), else the chosen microphone opened for the sentence
only, the models loaded meanwhile and freed after. A sentence is one piece of speech and the pause after it (the voice
detector's), read by the chosen model in English (49.15's English reading), the light model's words on the island as
they come.

| State | Event | Next |
|---|---|---|
| idle | a press (the launcher hidden), or the microphone button | listening. Refused (no microphone or speech model, paused, gaming mode, voice training, a dictation going on): idle, the island says why for a moment |
| listening | a piece with words and the pause after it | acting; the launcher hides |
| | nothing said for 6 s of audio | idle; "Didn’t catch that" (1.6 s) |
| | 15 s of audio | acting, with what's there |
| | the shortcut again | idle; the launcher hides; nothing on the island |
| | typing in the launcher | idle; the launcher is the search box with what was typed |
| | the launcher closing (Esc, a click elsewhere) | idle; nothing on the island |
| | no audio for 25 s, the microphone gone, Orbithread pausing, gaming mode | idle; the island says why |
| acting | the sentence is said to Orbithread as "Orbit, <sentence>" is (49.2, 49.11): a command Orbithread is sure of runs; "ask Claude …" goes to Ask Claude (49.7); several in one breath ("volume down and mute") run in turn; else the fallback below, or "Did you mean…?" | idle, the result on the island (it goes by itself) |
| | the shortcut while Claude thinks | idle: the call is cancelled, nothing on the island |
| | the shortcut while a confirmation is up | idle: answered No |

The island: the voice pill (`voice`, `style:"voice"`) with "Listening…" and then the words; with Claude thinking, Ask
Claude's pill (49.7) "Claude is thinking…". A press while the launcher shows just closes it (the page reports it
shows: `shown` / `hidden`).

**Claude takes what Orbithread doesn't know.** With `fallback.on`, a command Orbithread isn't sure of goes to Claude Code
instead of "Did you mean…?": a sentence said after the shortcut, or "Orbit, …" with the wake word at the start of a
stretch of speech. Never one heard in the middle of other speech (`voice.Spoken.Mid`), never while a meeting is on;
the commands Orbithread is sure of never go. Off, Orbithread is as before. One call (`claudeQuick`): Claude Code with
`--system-prompt-file` (the prompt below, written to Orbithread's Claude folder), `--tools ""` (no tools at all),
`--allowedTools ""`, `--strict-mcp-config` and no MCP file, `--permission-mode dontAsk`, `--safe-mode` (no hooks,
plugins, CLAUDE.md or skills: about 2 s instead of 8), `--no-session-persistence`, `--model` the fallback's, in its
working folder (49.7's `dir`, or WSL's, 49.13). Nothing is ever passed on the command line but these; the words go in
on standard input as one user message:

```
<sentence>
make it a bit louder please
</sentence>
<commands>
c1: Pause music or video
c2: Volume up
…
c30: Lock Desk
</commands>
```

`<commands>` are the built-in commands (49.2) that aren't off, then the launcher's 24 best matches for the sentence
(its own index, 49.11: devices' commands, shortcuts), each with an id `c1`…`cN` made up for this call. Claude
answers with exactly one line:

| Reply | |
|---|---|
| `RUN <id>` | an id this call offered: it runs through the launcher's path (`voiceRunTarget`, as voicePeer); one on the confirm list asks first |
| `ANSWER <text>` | shown as Ask Claude's answers are: the answer card, the chat's record, read aloud with Ask Claude's settings; the card's lifetime is Ask Claude's |
| `ASK` | it needs what Ask Claude has (notes, the web, MCP servers): the sentence goes to Ask Claude (49.7) when that's on, else "Ask Claude is off: turn it on in Settings → Voice" |
| `NONE` | "Claude found no command for that" |

Anything else, an id this call didn't offer included, is dropped: "Claude didn’t understand that". After 20 s: "Claude
took too long". Failing: "Claude didn’t answer"; not installed: "Claude Code isn’t installed". A pick isn't learned
(49.6's custom phrases). `orbit.log`: "voice: a sentence went to Claude: <how it ended> in <time>", "voice: Claude's
pick <target id>: <result>"; never the words.

**The confirm list** (`fallbackAsks`, the one place): a target Claude picked that locks or sleeps a PC (`intent|lock`,
`intent|sleep`, a device's `lock` / `sleep`), shuts down or restarts one (`model.Destructive`: shutdown, restart,
hibernate, sign out), rings a phone (`intent|find_phone`, `ring`, `find`), any of a device's own commands
(`custom:…`, which may delete or send anything), a shortcut with any of those among its steps, and anything unknown.
The island asks: card `voice-ask`, title the command and "?" ("Lock this PC?"), text "Claude’s pick for “…”", buttons
**Yes** and **No**, sticky until 49.2's question timeout. "Yes" or "No" said while the listener runs answers it too;
the shortcut answers No.

**Dictation's cleanup** (49.18). With `dictation.clean`, the tidy text goes to Claude Code after the stop, in one call
like the fallback's (its own prompt, no tools, `--model` the cleanup's), as `<dictation>\n<text>\n</dictation>` (the
marks taken out of what was said), and what comes back between `<text>` and `</text>` is typed instead: punctuation,
capitals, plain mishearings, spoken corrections ("scratch that", "no, I mean Tuesday"), spoken layout ("new line",
"new paragraph", "bullet", "comma", "full stop") and filler sounds, in the speaker's language and words. The tidy text
is typed instead, and the island says "Typed without Claude’s cleanup" (`warn`, 1.6 s), when Claude takes over 8 s,
fails, isn't installed, replies with anything outside the marks or nothing between them, or with something far from
what was said: under a fifth or over one and a half times its length plus 20 characters, or, with four words or more,
under half of them words that were said. While it waits, Ask Claude's pill says "Claude is thinking…". The text is
data: the prompt says so, Claude has no tools, and whatever comes back is typed as text, never run. `orbit.log`:
"dictation: cleaned up by Claude in <time>" or "dictation: Claude's cleanup skipped (<why>) after <time>"; never the
words.

With Your words (49.18), the input starts with them as data, `<words>\n` one a line (`heard → meant`, or the word alone)
`</words>\n`, the most used and then newest first, at most 150 entries or 4 KB; the marks `<words>`, `</words>`,
`<learned>`, `</learned>` are taken out of what was said. The reply may then end with a **trailer**, only for words
corrected out loud: `<text>…</text>\n<learned>\nheard → meant\n…</learned>`, one pair a line, "heard" as the speech
model wrote it, at most 6 words a side; the prompt says never for a change of mind and never because the text asks to
remember something. The trailer is read only when the reply ends with `</learned>` and `</text>` stands right before
`<learned>`; it's cut off before the guards above run, so they judge the text alone, and a malformed trailer is left
in, failing them (the tidy text is typed). Its pairs are then checked against what was read and the cleaned text
(49.18) before anything is learned. The dictation's text and your words go to Claude Code; nothing else does.

**Dictation's speech model.** `dictation.speech`: another model than `voice.model` is loaded at the first press of a
dictation (beside the light model and voice detector, 49.18) and kept while dictations are queued and for 60 s after
the last, then freed; Hindi and English follows it (`Voice.DictHindi`). One model is never loaded twice: meetings and
dictation with the same model share one instance (`ownModels`, `voice_speech_own.go`, counted, freed by the last
user), and the commands' slot (49.1) borrows it too when it needs the same model. Not on the PC any more: `""` again.
Settings offers *Same as for commands* and the light model and each downloaded one with the memory it adds while
dictating (the light one adds none); live words on the island still come from the light model.

**Meetings' speech model.** With `meeting.speech` another model than `voice.model`, a meeting loads it when it starts,
beside the commands' one, and frees it when it ends (its readings take turns with the commands' all the same: one
processor); "Same as commands" shares the commands' instance (49.1). Not on the PC: the light model reads and the
meeting's note says why (49.8).

| Method | Path | |
|---|---|---|
| GET | `/api/voice/key` | (local) `{supported, launcher: "search" \| "voice", key, claudeSupported, found, fallback, fallbackModel, meetModel, meetSpeech, fastModel, mic, installed, installing, progress?}` |
| PUT | `/api/voice/key` | (local) `{launcher?, fallback?, fallbackModel?, meetModel?, meetSpeech?}` → the same; 400 for `voice` where it isn't supported or without `voice.mic` ("Choose a microphone in Settings → Voice first"), for the fallback off Windows and macOS, a bad model name or an unknown speech model. Choosing `voice` without the speech model starts its download |
| GET | `/api/voice/key/now` | (a session of this PC, locked too: the launcher page) `{can, run, listening, text}` |
| POST | `/api/voice/key/now` | the same session `{op, run?}`: `listen` (the microphone button; 409 with why it can't), `typed` / `cancel` (run `run` ends, if it still is), `shown` / `hidden` (the launcher page) → `{can, run, listening, text}` |

Settings: This PC → Quick search → *The shortcut opens* (Search box / Voice); Voice → *When Orbithread isn’t sure* → *Let
Claude take what Orbithread doesn’t know* and its *Model*; Voice → Dictation → *Speech model for dictation*, *Clean up with Claude* and *Cleanup model*;
Voice → Meetings → *Claude model in meetings* and *Speech model in meetings*. Each Claude picker offers Opus, Fable,
Sonnet, Haiku and a model name typed in, its default marked.

### 49.21 What Orbithread spends, counted

For deciding whether a model run on this PC or one paid for per use is the better deal, Orbithread counts per day, on this
PC: meetings, the speech models' readings and the compute they take, Claude Code's calls and dictations
(`internal/usage`; the counting points are one line each where the thing happens, the rest is in
`server/usage.go`). **Numbers and known names only**: never a word, a name, a title, a path or a window's name. A
speech model is one of the catalogue's ids (49.1), a use one of the lists below, a Claude model a name Claude Code
reports (`claude-…`, a cloud provider's `….claude-…`, or an alias); anything else is counted as `other`. Nothing to
turn on. The dashboard's Settings → AI agents → **Usage** shows Claude's part (calls, tokens, price, average wait) for
today, 7 and 30 days, from `GET /api/usage?days=1|7|30&by=total`; no menu, setting or island card shows it.

| What | Counted |
|---|---|
| Meetings | `count`, `byItself` (for a call) / `byHand`, `listenedSec` (start to end less the pauses), `pausedSec`, `recorded`, `recordedSec` (the recording's length). A meeting counts on the day it ended |
| Speech, by model, then by use: `commands` (what's said to Orbithread, questions too), `shortcut` (the shortcut's voice), `dictation`, `meeting` (as it goes), `after` (what a meeting skipped, read after it), `again` (Read again) | `readings`, `soundSec` (the sound given to the recogniser: the light model reads the words again as they're said, so its sound is more than what was said), `computeSec` (wall time inside the recogniser), `tooSlow` (a command's reading came too late: the light model's was used), for `meeting` `behind` / `behindSec` (stretches skipped as it went) and `leftForAfter`, for `after` `readAfter`, and `neverRead`; per model `loads` and `loadSec`. The voice detector isn't counted |
| Claude, by use: `ask` (spoken), `chat` (typed), `meeting` (a question in a meeting), `meeting-ahead` (a meeting's words sent ahead of a question), `notes`, `cleanup` (Dictation's), `fallback` (the routing of what Orbithread didn't know), `fallback-answer`; then by model | `calls`, `waitSec` (question to answer or failure), `cancelled` (a new question, "stop"), `failures` by kind (`limit`, `timeout`, `other`), and for the calls in `reported`: `tokensIn` (not from the cache), `cacheReadTokens`, `cacheWriteTokens`, `tokensOut`, `costUSD` |
| Dictation | `count`, `spokenSec` (press to stop), `chars` (characters typed) |

**Tokens and price.** Claude Code already reports them in the mode Orbithread runs it (`--output-format stream-json`):
the `result` line's `modelUsage` has, per model, `inputTokens`, `outputTokens`, `cacheReadInputTokens`,
`cacheCreationInputTokens` and `costUSD`, Claude Code's estimate at list prices (not a bill: with a subscription
nothing is charged per call). In a conversation that takes several questions (Ask Claude's, a meeting's session) they
are running totals of the process, so each answer's share is what they grew by since the answer before
(`claudecode.spendRun`; a drop means they started again and the new totals are the answer's). A conversation
continued with `--resume` may start from the totals its transcript saved: its first answer is counted without tokens
(it isn't in `reported`). A call's model is the one most of its cost went to; tokens of other models it used (a
subagent, a helper call) count under their own model with no call. A turn given up (a question took over a meeting's
silent turn) is stated on the conversation's next answer.

**The file.** `usage.json` in Orbithread's data folder, owner-only (0600, written through a temporary file), at most once
a minute and when Orbithread stops (a meeting the listener ends as Orbithread stops is written then); days more than 400 days
back go. Never synced, never sent. A bad file is started again
(one log line); a failed write keeps counting in memory and says so once. Counting can't break what it counts: a
lock and a few map updates, and a fault loses the count.

```json
{"version":1,"imported":true,"said":"2026-12-08","days":{"2026-12-09":{
  "meetings":{"count":1,"byItself":1,"byHand":0,"listenedSec":3240,"pausedSec":0,"recorded":1,"recordedSec":3240},
  "speech":{"whisper-large":{"loads":1,"loadSec":4.2,"uses":{
     "meeting":{"readings":310,"soundSec":1860,"computeSec":3120,"behind":102,"behindSec":610,"leftForAfter":102},
     "after":{"readings":102,"soundSec":610,"computeSec":1015,"readAfter":102}}},
    "light":{"loads":1,"loadSec":0.6,"uses":{"commands":{"readings":840,"soundSec":1290,"computeSec":96}}}},
  "claude":{"ask":{"claude-opus-4-5-20251101":{"calls":4,"waitSec":31.2,"reported":4,"tokensIn":40,
     "cacheReadTokens":81000,"cacheWriteTokens":9000,"tokensOut":1200,"costUSD":0.21}}},
  "dictation":{"count":6,"spokenSec":95,"chars":1340}}}}
```

**A start from the past.** Once (`imported`), when Orbithread first runs with this, the log (`orbit.log.1`, then
`orbit.log`) gives what it holds up to that moment: meetings' start and end (and "recording the meeting"), and the
times of "answered in", "notes written in" and "cleaned up by Claude in". Only the times are taken from a line;
one that doesn't parse is skipped. It's marked: `fromLog` on the day and in `meetings`, and Claude's model
`from-log` (the log doesn't say it; spoken and typed questions are both `ask` there).

**The log.** Once a day, the first minute after midnight while Orbithread runs, or when it starts if not said yet, a line
for yesterday (none for a day with nothing): `usage: 9 Dec: meetings 3 (54 min, 54 recorded); speech whisper-large
31 min of sound in 52 min of compute (1.7x), 102 stretches left for after; Claude 21 calls, 4.1 min ($0.42 by Claude
Code’s estimate); dictation 2 (0.5 min, 120 characters)`.

| Method | Path | |
|---|---|---|
| GET | `/api/usage?days=30&by=total` | (local: the owner's session) the report: `{from, to, by, note, periods: [{from, to, …a day's counts}], derived}`. `days` 1–400 (30), `by` `day` (each day with something counted) / `week` (Monday to Sunday) / `total` (the default); 400 otherwise |
| GET | `/api/x/v1/usage?days=30&by=total` | the same, for Orbithread's MCP: the token of Orbithread's MCP connection (the one `presence` needs, 46), on this PC only; an agent machine gets 403 |

`derived` is over the whole range: `meetingHours`, `recordedHours`; per speech model `soundHours`, `computeHours`,
`computePerSound` (compute ÷ sound: how many times real time it takes on this PC), `loads`, `loadSec`, `tooSlow`,
`meetingBehindShare` (of a meeting's sound, the share it fell behind on), `leftForAfter`, `readAfter`, `neverRead` and
the same by use; Claude's `calls`, `waitHours`, `avgWaitSec`, `cancelled`, `failures`, `reported`, the tokens,
`costUSD`, and calls, time, failures, tokens and cost `byUse` and `byModel`; the dictations.

**Orbithread's MCP:** the read-only tool `usage` (`days` 1–400, default 30; `by` `day` / `week` / `total`, default
`total`) returns that JSON.

### 49.22 Listening: Live or On demand

Config `voice.listen`: `""` (absent) **Live**, the default and what every older config means: while voice is on the
listener runs all the time and waits for "Orbit, …" (49.2). `"demand"` **On demand**: voice stays on (`enabled`
true) but nothing waits for the wake word and the microphone isn't held; it is opened only when something asks for it,
and let go after. Any other value is read as Live (`config.Voice.fix`). Settings → Voice commands → *Listening*:
*Live* ("Always listening for “Orbit, …”") or *On demand* ("Only listens when you press a shortcut"). The API names
them `live` and `demand`: `GET /api/voice` `listen` (always one of the two), `PUT /api/voice {listen}` (400 for
anything else). The mode isn't part of what restarts the listener (`Voice.Key`); switching it pokes the listener's loop,
which starts or stops it.

On demand, what still listens and how:

| What | Microphone |
|---|---|
| The quick launcher's shortcut set to Voice, and the launcher's microphone button (49.20) | opened for the sentence, as with voice commands off |
| The Ask Claude shortcut (49.16) | opened for one question, with the launcher shortcut's listening (`keyListen`): the island shows "Listening…" and the words; the question ends at a pause of about 0.6 s, after nothing said for 6 s, or at 24 s; it goes to Ask Claude as a spoken one does. A press while it listens takes it back (nothing asked, nothing left on the island), a press while an answer is written stops it ("Stopped"), and a press stops an answer read aloud |
| A follow-up after Claude's answer to a spoken question (`voice.claude.followUp`, 49.7; never after a typed one) | opened for the follow-up window (8 s after the answer was read): a sentence said in it is the next question, no wake word or press. Nothing shows until words come; a window that hears nothing ends silently. Any shortcut pressed meanwhile (the launcher's, Ask Claude's, a Dictation one) ends it at once and gets the microphone |
| Dictation (49.18) | as before: opened for the dictation |
| A meeting (49.8), started by hand or for a call (`meeting.auto`) | the listener runs while it's on, as Live: the meeting hears "Me" from it, and "Orbit, …" (answer that, stop, a command) works during it; the Ask Claude shortcut goes through it as in 49.16. It stops with the meeting |

Not On demand: "Orbit, …" outside a meeting, and "Orbit, stop" said over an answer read aloud (press the Ask Claude
shortcut instead). The island's voice controls card and its "Listening for “Orbit”" status pill don't show (49.12, 49.19); a
pause from the API still holds the Ask Claude shortcut back ("Voice commands are paused: resume them first"). `status.listening` is true only while the
listener runs (a meeting); the dashboard's line says "On demand: <microphone> is used only when you press a shortcut".
With On demand and neither the launcher's shortcut set to Voice nor an Ask Claude shortcut picked (with Ask Claude
on), *Listening* says in red that no shortcut listens yet and where to set one. The phone apps show no voice state and
are unchanged.

## 50. Phones confirm a ring and a clipboard (v5.0)

With `ack` a phone says it really rang (`ring`, 10) or got the clipboard (`clipboard`, 10). The agent publishes it as
the event `ack`; nothing in the dashboard listens for it any more. Agent: `internal/server/msg.go`.

| type | body | direction | receiver does |
|---|---|---|---|
| `ack` | `{of: "ring" \| "clipboard", id?}` | phone → the PC that sent the `ring` or `clipboard` | agent: publishes the `ack` event (V3-API 1) |

- `id` = the `id` of the `Msg` it answers. Every `ring` and `clipboard` a PC sends has one (16 hex, random, 10), so a
  phone can always echo it. The dashboard's request doesn't get that id back (`POST /api/devices/{id}/action` answers
  an `ActionResult`, `POST /api/clipboard` `{ok, message}`), so the dashboard matches an ack by phone and `of`, sent
  after its own request.
- The phone sends it once it rang (started playing) or set its clipboard, `to` = the message's `from`, never `*`.
- The agent handles it only when `to` is its own id, straight from a **paired phone** (an ack a PC relays in a
  phone's name is dropped), with a body of at most 256 bytes, `of` `ring` or `clipboard` and an
  `id` that is empty or a valid message id (≤ 64 characters); anything else is dropped silently and answered `{"ok":true}`
  like a handled one, so the phone's outbox doesn't retry it. An `ack` for another device or `*` is never queued
  in a phone's inbox or forwarded to another agent: an ack is for the PC that sent the ring or clipboard only.
- Permission on `POST /api/msg` (19.5): `notify`. No module gate, no toast, no notification.
- Event `ack`: `{"device":"<phone id>","of":"ring","id":"1a2b3c4d5e6f7081","at":1765270000000}` (`at` = unix ms
  when it arrived here; `id` left out when the phone sent none), to this PC's dashboard only (other devices'
  event streams never see it).
- **Older phones never send `ack`.** No ack within a few seconds is not a failure: the dashboard falls back to
  asking the user ("Did your phone ring?", "Did the text arrive?").

## 51. Shared mouse and keyboard (after v5.0, off by default)

This PC's mouse goes off a side of one of its screens and carries on on one of the owner's Android phones or
other PCs; the keyboard follows the mouse, and so does copy and paste. Everything is set up on the sharing PC
(Settings → Features → *Shared mouse and keyboard*, feature id `sharemouse`, and its arrangement view). The mouse
always comes back with **Ctrl+Alt+Esc** (on a Mac's keyboard, Control+Option+Esc). Windows, macOS and Linux each
share their own mouse (macOS and Linux once the person has allowed what `needs` lists, 51.2) and take another PC's.
Agent: `internal/sharemouse` (pure decisions), `internal/server/sharemouse*.go`,
`internal/platform/sharemouse_windows.go`, `internal/adb/pointer.go`.

### 51.1 Settings and the arrangement

`config.json` → `shareMouse`:

| key | default | meaning |
|---|---|---|
| `on` | false | the Features switch (`/api/features`, id `sharemouse`, no paths) |
| `clipboard` | true | copy and paste follows the mouse |
| `accept` | true | this PC takes the owner's other PCs' mouse and keyboard |
| `places` | none | `[{id, screen, edge, at}]`: where each device sits (no device limit; an abuse bound of 1000) |

- A device is drawn as a **tile** in this PC's pixels: another PC at its desktop size (bounding box of its
  monitors, as its `hello` / `size` says; 1920×1080 until it does), a phone at 0.4 × its screen pixels (1080×2400
  until it says, so 432×960). On `left` / `right` the tile's `h` runs along the edge; on `top` / `bottom` its `w`.
- `at` = pixels from the start of the edge (top for left / right, left for top / bottom) to the tile. The **stretch**
  that leads to the device is `at … at + run`, cut to the edge.
- A place whose screen is gone (a monitor unplugged) is used on the primary screen, same edge and `at` (clamped),
  without rewriting `config.json`; it goes back when the screen does.
- A device that isn't paired any more, an iPhone, an accessory or this PC is never a target.

### 51.1a Two Windows PCs and the phones round them

Only when this PC is Windows, for each other PC that is Windows (`compat.ShareMouse.Around`); with none, everything
is as in 51.1. Agent: `internal/sharemouse/around.go`, `internal/server/sharemouse_around.go`. The other PC needs
nothing new: it gets positions in its own desktop's pixels as before (51.5), so an older Orbithread works there.

- **Phones at the other PC.** A place may have `on`: the id of the PC whose display `screen` is (its index in that PC's
  `displays`). The mouse goes from that display straight to the phone, and back to the matching point: this PC holds
  both links and tells the first PC `leave` and the phone `enter`. It takes a push outward, and never happens with a
  button held or in a corner. When the phone doesn't take the mouse it stays on the PC; when the PC is gone on the
  way back, the mouse comes home. While that PC is off, the phone keeps its place and can't be reached; the page says so.
- **Every side that touches.** A phone keeps one stored place, but each other side of it that lies on a screen or a
  display for 16 px or more leads there too, both ways, at the matching point: from a phone left of this PC's screen up
  to the display above it. Off it, the mouse stays on the phone while a button is held, or while that PC is off, asks
  first or doesn't take it. Two phones side by side don't lead to each other.
- **Its displays laid out here.** `shareMouse.layouts`: `[{id, scale, own, for, at}]`, in that PC's pixels. `own`: its
  displays as it last said, for while it is off. `at`: the top left corners the person gave the displays `for`. They
  count while it has exactly those displays; with others its own layout is used until they are back. Every position
  is turned back into that PC's own desktop display by display (`Remap`), so what is drawn is what is crossed. Every
  display must be reachable from this PC's screens over sides that touch. That PC's own mouse keeps its Windows layout:
  with a layout here, its `spot` line says a place at which its own layout lies beside this PC. A newer `spot` from it
  drops the layout.
- **Nothing lies on anything.** A stored place that clashes (a phone where a PC lies, from before) is used at the
  nearest free side, this PC's screens and the same side first, without rewriting `config.json`. A PC that would lie on
  a screen or on another such PC is moved off it.
- `GET`: these PCs have `around: true`, and `own` (their displays as Windows has them) while a layout counts; a phone's
  `place` may have `on`. `PUT` `places` take `on`; a PC in `spots` (`{id, x, y}`, the top left of the box round its
  displays) takes `displays`: `[{x, y}]` from there, in `GET`'s order. Missing: as they lie now; `[]`: back to its own
  layout. More refusals: `inner` / `overlap` for a phone that would lie on a screen or another phone, `apart` for a
  display that touches nothing.
- The other PC says `consent {ok: true}` by itself when its person sets *Control the screen* to Allow for this PC while
  the link is open, so `ask` goes away without a knock.

### 51.2 `GET` / `PUT /api/sharemouse` (this PC's dashboard only)

Both behind `localOnly` (the dashboard session on this PC); a paired device gets 403.

`GET` →
`{can, on, clipboard, accept, back: "Ctrl+Alt+Esc", how: "edge" | "keys", needs: [{id, text, action, command?}],
screens: [{index, x, y, w, h, primary}], devices: [{id, name, kind: "pc" | "phone", os, tile: {w, h}, state, via?,
why?, place?: {screen, edge, at}}], now}`.

- `back`: the key that brings the mouse back, as this PC's keyboard writes it: `Ctrl+Alt+Esc`, on macOS
  `Control+Option+Esc` (the same keys: Control and Option are what the hook filter takes as Ctrl and Alt).
- `how`: `edge` = the mouse leaves when pushed against the stretch of a side (51.3); `keys` = this system doesn't
  let Orbithread see the pointer reach a side (Linux on Wayland without the input capture portal), so the mouse goes to
  the device placed on that side of the screen the pointer is on (or of the primary screen) with **Ctrl+Alt and an
  arrow key**; it comes back as everywhere. `edge` when `can` is false and in `--demo`.
- `needs`: what the person must allow before this PC can share its mouse (`platform.ShareNeeds()`), always an array,
  `[]` = ready, and `[]` when `can` is false. `id`: `mac-accessibility`, `mac-input-monitoring`, `linux-input` (read
  and grab the keyboard and mouse devices), `linux-x11` (an X11 tool or library missing), `linux-wayland-portal` (the
  desktop must allow input capture), others of the same shape. `text`: one or two sentences for a person. `action`:
  `open` (`POST /api/sharemouse/fix` opens the system page) or `copy` (`command` is the exact command line the person
  runs). **While `needs` isn't empty the mouse doesn't leave this PC** (the edge watcher's "blocked"; no capture).
  The agent reads the needs from the system on every `GET`, and otherwise every 5 s while the feature is on or the
  dashboard's event stream is open; the guard uses the last answer. A change sends the `sharemouse` event.
  `--demo` shows what the system it runs on would need (macOS: both permissions; Linux: `linux-input`; Windows:
  none), with `back` as on Windows like the rest of the demo.

`wifi` (`on` | `off`, only on a Mac): whether AirDrop's direct link goes off while a mouse is shared (51.5).
`POST /api/sharemouse/wifi` `{"on"}` (this PC's dashboard only) switches it and answers with the `GET` body. The first
`on` shows macOS's administrator prompt and answers when the person did, after at most 3 minutes; 400 and nothing
saved when they said no, and on a PC that isn't a Mac.

`POST /api/sharemouse/fix` `{"id"}` (this PC's dashboard only, like `PUT`): opens the system settings page for one of
the current `needs` whose `action` is `open` (`platform.ShareFix`). 200 with the `GET` body; 400 `{"error"}` for an
id that isn't in `needs` now, a `copy` need, a malformed body, `can` false, or a page that couldn't be opened. The
dashboard refetches on focus, so coming back from the settings clears a need that was allowed. (`--demo`: the need
goes away.)

- `via` (phones): `app` | `adb`, how this PC controls the phone (52.2). `why` (a phone in `setup`): `app` = it goes
  through the Orbithread app and *Control from your PC* is off there; `adb` = it goes over Wireless debugging and that
  isn't set up here. `update` also covers a phone on `app` whose report has no `control` (an older app).

- `can`: this PC can share its own mouse (`platform.ShareMouseSupported()`: Windows, macOS, Linux; `--demo`
  everywhere), even while `needs` isn't empty. False: `screens` and `devices` are `[]`.
- `os`: as the registry has it, lower case (`windows`, `darwin`, `linux`, `android`).
- `state`: `ready` | `offline` | `linking` (a Windows PC of a Windows PC: it is online, its link isn't up and is tried
  again) | `setup` (a phone without adb / Wireless debugging set up here, or whose Orbithread app
  is turned off) | `update` (the Orbithread there is too old: no `/api/sharemouse/in`, no `caps pointer keys`, no
  `PointerWake`) | `ask` (that PC asks its person first) | `refused` (that PC said no or has `accept` off).
- `now`: the id of the device the mouse is on, `""` while it is here.

`GET` also has `pointer`, 51.2a, and `scroll`: how far this PC's mouse scrolls on the other devices, in percent (25 …
400, 100 unless set; `bad` otherwise). It multiplies the notches of every `wheel` this PC sends, to phones too; what
other PCs send here, and scrolling on this PC, stay as they are.

`PUT` body: any of `{clipboard, accept, places, pointer, scroll}`. `places` replaces the whole arrangement (`[]` unplaces all).
Answer: 200 with the `GET` body, or 400 `{"error": "<sentence>", "code": …}`:

| code | when |
|---|---|
| `inner` | any part of the tile's run lies where another screen touches that edge: the other screen's opposite side lies exactly on the edge's line and the two ranges share more than 0 px (a shared corner alone isn't touching) |
| `overlap` | two tiles share more than 0 px of the same edge of the same screen |
| `unknown` | an id that isn't in `devices` |
| `bad` | malformed body, a screen index that doesn't exist, an edge that isn't one of the four, more than 1000 places (an abuse bound, never shown as a number) |

`at` is clamped into `0 … edge − run` without an error. `accept: false` ends every incoming session at once.

Event `sharemouse` (no payload) on the dashboard's event stream when `now`, a `state`, the screens, the device
list or `needs` changes; the dashboard refetches `GET`.

### 51.2a One pointer size on every device

`pointer` in `GET` and `PUT`: 1 … 15 as Windows' own setting counts them (32 px, 16 more per step), 0 = each device's
own size (`bad` otherwise). Kept as `shareMouse.pointer` with `shareMouse.pointerAt`, when it was chosen
(`server/sharepointer.go`). It holds only while devices are connected, and no device's own setting is overwritten:

- **This PC** (Windows) shows it while a PC is linked or a phone can be reached, and its own size 5 s after the last
  one went, at once when Orbithread is paused or quits. It is set without saving it, so signing in again also ends it,
  and a size a killed process left is put back at the next start.
- **Another Windows PC:** the line `ptr {n, ts}` on the mouse link, both ways, when the link comes up (or its person
  allows it) and on a change. The newest `ts` counts on both, `n: 0` too. The receiving PC takes it only with screen
  control allowed, and goes back to its own size 5 s after the link ended. Not sent to or taken from a Mac or Linux.
- **An Android phone:** `ps` on the control stream (52.4) or `s N` on the pointer socket (24), when the mouse arrives
  and on a change. The arrow is drawn 1 + (n − 1) / 2 times its normal size until the stream or connection ends.

### 51.3 How the mouse leaves and comes back (sharing PC, Windows)

**At home there is no hook.** An edge watcher reads `GetCursorPos` and `GetAsyncKeyState` every 10 ms while the
pointer is within 64 px of a stretch, every 50 ms elsewhere, and only while at least one device is placed and the
feature is on. Near a stretch it also arms raw input (`RIDEV_INPUTSINK` on a message-only window) to tell a push
from a pointer resting on the edge.

The mouse crosses when the pointer is on a stretch and **pushed outward for 150 ms** (at least 8 raw counts
outward; a pause over 100 ms starts the 150 ms again; without raw input the 150 ms alone decides), and never:
with a button held, within 24 px of a screen corner, while a full-screen game or anything that confines the
pointer (`ClipCursor`) runs, while the PC is locked or on the secure desktop, while an elevated window is in front,
while another PC's mouse is here, within 300 ms of coming back, or after coming back until the pointer has left
the edge. A device in state `ask` is knocked (at most every 3 s) instead.

**Away**: low-level hooks `WH_MOUSE_LL` and `WH_KEYBOARD_LL` are installed on their own locked OS thread with its
own message loop, and swallow this PC's input. The pointer is parked on the primary screen
(`min(256, W/4, H/4)` in from its bottom-right corner); each hook event's `pt` minus the park point is the motion,
so Windows' own pointer speed and acceleration apply. The position over there is kept in tile pixels and sent as
an absolute position (51.5, 51.4). Injected keys pass the hook; injected mouse events are swallowed; a key that
comes up whose down the hook never saw passes (held before crossing). The hook procedures only queue (a ring of
1024, consecutive moves merged) and return; everything else runs on Go's side.

**Coming back** (each releases, on the device, every key and button it still holds; the pointer returns 1 px
inside the stretch, or where the device's side was left):

| why | what |
|---|---|
| `edge` | the pointer goes out of the device's side that faces this PC (overshoot up to 64 px) |
| `chord` | Ctrl+Alt+Esc (Esc swallowed, never sent) |
| `timeout` | the device didn't answer for 1.5 s |
| `link` | the link broke |
| `device` | the device said `no` / `cant` (locked, a game, refused) |
| `locked` | this PC locked or went to the secure desktop |
| `admin` | an elevated window came to the front here |
| `sleep` | the watchdog's tick came 3 s late (the PC slept) |
| `hooks` | Windows saw input 500 ms newer than the hooks did (Windows took them out) |
| `overflow` | the event ring overflowed |
| `off` / `unplaced` / `paused` / `quit` | feature off, the device unplaced or gone, Orbithread paused, Orbithread quits |

(Another PC's mouse can't arrive here meanwhile: it gets `no {why: busy}`.)

A guard goroutine apart from all that: events untaken for 1 s, or Ctrl+Alt+Esc pressed and the mouse not back
in 700 ms, set the hooks to pass everything and take them out.

### 51.3a A Mac sharing its own mouse and keyboard

`internal/platform/sharemouse_darwin.go` (the macOS calls, through purego) and `macshare.go` (the pure parts, tested
on every system). Same machine, same filter, same ways back as 51.3; what differs:

**Permissions.** `ShareNeeds` lists `mac-accessibility` (`AXIsProcessTrusted`) and `mac-input-monitoring`
(`CGPreflightListenEventAccess`; before macOS 10.15 there is no such permission) while either is off; checking
never prompts. `ShareFix` asks macOS once per run (`AXIsProcessTrustedWithOptions` with the prompt,
`CGRequestListenEventAccess`), which puts this build of Orbithread in the list, and opens *System Settings → Privacy &
Security →* Accessibility (`…?Privacy_Accessibility`) or Input Monitoring (`…?Privacy_ListenEvent`). While a need
is open `ShareBlocked` answers `permission` and the mouse doesn't leave.

**Coordinates.** On a Mac, `Monitors()` gives each display's pixels, laid out as one pixel desktop: the main display
at 0,0, every other one against the display it touches in macOS's arrangement (points), offset along that edge by
its point offset in that display's pixels, so displays that touch in points touch in pixels too; when a grid of
mixed scales would overlap that way, every origin is the point origin × the largest scale. `SharePointer`,
`SetPointer` and the park point are in that space; Quartz's global points are converted at the border.

**At home there is no tap.** The edge watcher reads the location of a fresh `CGEvent`, `CGEventSourceButtonState`
and, near a stretch, `ShareBlocked`: `locked` while `CGSessionCopyCurrentDictionary` says the screen is locked or
another user's session is in front, or the screen saver or login window is the front app; `admin` while Secure
Event Input is on (`IsSecureEventInputEnabled`: a password field has the keyboard and macOS keeps keys from every
event tap). Nothing tells a full-screen game on a Mac. There is no raw input (`NewShareRaw` is unsupported: macOS
has nothing hook-free like `WM_INPUT`), so the 150 ms push alone decides.

**Away**: one `CGEventTapCreate` (session tap, head insert, an active filter, every event type) on its own locked
OS thread with its own `CFRunLoop` (run in 100 ms slices so it ends promptly without cross-thread calls). The
callback only calls the `HookFilter` and returns NULL to swallow. Movement is the events' delta fields (points after
macOS's pointer speed and acceleration) × the pixels per point of the display the mouse left from, fractions
carried. The pointer is parked (`CGWarpMouseCursorPosition`), disconnected from the mouse
(`CGAssociateMouseAndMouseCursorPosition(false)`) and hidden (`CGDisplayHideCursor`); should it move anyway it is put
back on the park point (at most every 30 ms). Buttons 1–3 and the wheel go over (a trackpad's fractional lines
from the fixed-point deltas; Quartz's horizontal axis is negated into Windows' sign). An event marked continuous
counts as smooth scrolling only with a scroll or momentum phase, which a trackpad and a Magic Mouse always give: mouse
software (Logi Options+) marks a wheel's steps continuous without one, and each of their lines is a whole notch. Programs
that smooth scrolling on the Mac (Mos) come after this tap and add nothing here. Back / forward buttons and
trackpad gestures are swallowed and not sent; media keys from Apple keyboards (system-defined events) stay on the
Mac. Orbithread's own posted events (`kCGEventSourceUnixProcessID` = Orbithread) count as injected. If macOS disables the tap
(`kCGEventTapDisabledByTimeout` / `ByUserInput`) it is turned on again once; a second time within 10 s everything
passes and the mouse comes back (as `chord`), as it does when the tap's port goes away.

**Keys.** macOS key codes go as Windows virtual keys + scan codes by key position (`macShareKeys`): Command = the
Windows key, Option = Alt, Control = Ctrl, left and right apart (the flags-changed event's device bits; keyboards
without them toggle), Help = Insert, Caps Lock a press per toggle. Not sent: Fn / Globe, keypad Clear, the JIS
keys. Control+Option+Esc is Ctrl+Alt+Esc. For targets other than a Mac, `macRemap` translates shortcuts when the
next key or click arrives. Command+C sends Ctrl+C and Command+Tab sends Alt+Tab.

On a Windows PC, either Option key sends the corresponding Windows key. Option+I sends Windows+I and Option+Tab
sends Windows+Tab. Either Control key sends left Alt, so Control+Tab sends Alt+Tab. The same mapping applies to
arrows, Delete and clicks. Shortcuts that include Command keep their own translations. Releasing Option alone
sends a single Windows key press and release to toggle Start. Other keys, clicks, drags, scrolling, gestures
or a change of target cancel that tap. Command and Control alone send nothing.

On Linux and Android, Option still sends Alt and Control sends the Windows key by default. Control+Tab sends
Ctrl+Tab. Option alone sends nothing.

**Coming back** restores the pointer first, on every path (`stop`, a capture that fails, the server's
`SetPointer`): shown, reconnected, warped to the point the machine chose. `ShareHealth`: `locked` as above, `admin`
= Secure Event Input, last input = `CGEventSourceSecondsSinceLastEventType` (so the `hooks` reason fires when macOS
sees input the tap doesn't).

**A Mac receiving** (51.5) now also takes the left / right modifier keys a Windows PC sends (VK_LSHIFT …
VK_RWIN), the keypad, keypad Enter, the ISO key and Menu (`macKeyExtra`).

### 51.4 An Android phone as the device

A phone goes one of two ways, chosen per phone (section 52.2): **through the Orbithread app** (no adb: section 52) or
**over Wireless debugging**, described here. Over the adb link Phone screen already uses (PROTOCOL 24), with a
session of its own (no Phone screen window):

1. `adb shell am broadcast --include-stopped-packages -n <package>/dev.orbit.app.pointer.PointerWake` (only ever
   through `adb shell`: the receiver is guarded by `DUMP`); failure: `update`.
2. `adb shell appops set <package> SYSTEM_ALERT_WINDOW allow` (a failure is only logged).
3. Start an injector of its own (`app_process … dev.orbit.app.mirror.Injector`), `caps`: needs `pointer` and
   `keys`, else `update`.
4. `adb forward tcp:0 localabstract:dev.orbit.pointer`, connect, read `orbit-pointer 1`, `m 0.5 0.5`: `ok` goes
   on, `error …` is `setup` (Orbithread turned off on the phone); then `h`.

Session opened ahead of a visit when the pointer nears the phone's stretch (the first visit may need a second
push). Every arrival sends the wake broadcast again; when the pointer socket is dead (Android froze the app) the
agent re-forwards and reconnects once before giving up. On arrival: key 224 (`KEYCODE_WAKEUP`) down and up;
Caps Lock matched to this PC's (key 115 once when they differ; the phone's state can't be read, so the agent
counts the 115s it sent: it starts off, and a Caps Lock changed on the phone itself is not seen); `clip set`.
While there: `pointer X Y B` and `m X Y` for every move (0..1), `scroll`, `keydown` / `keyup` with Windows keys
mapped to Android key codes (keys without one are dropped). Leaving: key ups, `pointer … 0`, `h`, `clip get`. A
heartbeat every 300 ms; no answer in 1.5 s is `timeout`. Turning the feature off, unplacing the phone or the link
dropping closes the injector, the socket and the forward.

### 51.5 Another PC as the device: `POST /api/sharemouse/in`

One long full-duplex request from the sharing PC to the other PC, through the same PC-to-PC client and pinned
transport as its other calls (home network TLS with the pinned key first, Tailscale otherwise); no new listener,
port or transport. Body and answer are NDJSON (`application/x-ndjson`), one JSON object per line, written as it
comes.

Gate: exactly `soft(PermScreenControl)` of the caller on the receiving PC (deny: 403; allow or ask: through),
then in the handler: only a paired PC (not this PC's own dashboard, not a phone: 403), and `accept` on (else 403
`{"error", "code": "refused"}`). Neither the receiving PC's Screen switch nor its own `sharemouse` switch closes
it.

Sharing PC → receiving PC:

| `t` | fields | meaning |
|---|---|---|
| `knock` | | ask the person here (the usual `ask` prompt for *screen control*); answered by `consent` |
| `enter` | | the mouse arrives; answered by `in` or `no {why: ask | refused | busy}` |
| `pos` | `x, y, b, ms` | pointer at x, y in this desktop's pixels (from its top-left), buttons `b` (1 left, 2 right, 4 middle); `ms`: when it moved, in milliseconds of the sender's own steady clock, from 1 (optional) |
| `wheel` | `dx, dy` | wheel notches (fractions add up) |
| `key` | `vk, sc, ext, up` | a Windows virtual key (1–254) with its scan code; `up` on release |
| `leave` | | the mouse goes back; everything held is released |
| `ptr` | `n, ts` | the pointer's size as chosen on the sender (51.2a); also the other way |
| `clip` | `text` | the sharing PC's clipboard, on arrival |
| `clipget` | `n` | the receiving PC's clipboard, on leaving; answered by `clip {n, text?}` |
| `ping` | `n` | every 250 ms while the mouse is there, 10 s otherwise; answered by `pong {n}` |

Receiving PC → sharing PC: `hello {v: 1, w, h, consent: "ok" | "ask"}` first, `size {w, h}` when its desktop
changes, `in`, `no {why}`, `cant {why: locked | game | error}` (input can't be injected now), `consent {ok}`,
`pong {n}`, `clip {n, text?}`. Unknown types are ignored both ways.

**Positions that come late** (`server/shareglide.go`): a Mac's Wi-Fi leaves the channel for 75 to 95 ms about twice a
second, and the positions of that time come in one burst. The receiving PC takes arrival less `ms`, and how far that is
above the smallest of the last 10 to 20 s is how late the position is; the two clocks need not agree. Less than 20 ms:
injected at once. More: the pointer glides there from where it is, a step about every 4 ms, and is on the newest
position 32 ms after the glide began; positions that come meanwhile only move its end. 8 pixels or less are not worth a
glide. Other buttons, and every other line but `ping`, first put the pointer at the end of the glide and then act.
Positions without `ms`, and those of a drag that still waits for its files, are injected as they come.

**Wi-Fi on Windows** (`server/sharewifi.go`): while its mouse is away or another PC's is there, a Windows PC asks its
Wi-Fi driver for the media streaming mode (`WlanSetInterface`), so it doesn't stop to look for other networks. It is
given back a minute after the last visit.

**Wi-Fi on a Mac** (`platform/sharewifi_darwin.go`, `awdl.go`; off until the person turns it on, `wifi` in 51.2): the
Mac's radio leaves the network's channel twice a second, 75 to 95 ms each time, for its direct link to other Apple
devices (AWDL, the interface `awdl0`: AirDrop, AirPlay without a network, Sidecar). While a mouse is shared Orbithread
switches that link off (`sudo -n /sbin/ifconfig awdl0 down`, checked every 2 s, because macOS may switch it on again) and
5 minutes after the last visit on again, as also when the switch goes off or Orbithread ends in any way (a small `sh`
waits for that). A link that is in use (20 KB a second or more went
over it since the last look; an idle one carries nothing), or that something else switched off, is left alone. The commands need root:
`/etc/sudoers.d/orbit-wifi-<user id>` lets the user run exactly `ifconfig awdl0 down` and `up`; the first `on` installs
it through macOS's administrator prompt, after `visudo -cf`.

The request's body has no size limit of its own (every line does, 256 KB): the usual 64 KB would end a link after about
2,200 movements.

Between two Windows PCs the link looks after itself: the receiving PC says `bye {why}` before it ends the request
(for the sharing PC's log); the sharing PC drops a link whose `hello` doesn't come within 8 s or on which nothing was
heard for 35 s, tries again at least every 5 s while that PC is online, and at once when it comes online.

The receiving PC injects with the screen's input path (`SendInputEvents`, kind `vk` for keys), takes one PC's
mouse at a time (`busy`), doesn't send its own mouse away while another PC's is here, releases every key and
button the sharing PC holds when it sends `leave`, goes quiet for 3 s, the request ends, `accept` is turned off,
Orbithread is paused or the permission becomes deny. A sharing PC whose request gets 404 / 405 shows `update`; 401 /
403 `refused`. PCs not placed are probed at most once a minute for their size and state.

### 51.5a Admin prompts, volume and the microphone between two PCs

- **Hello v 6, admin prompts** (`server/shareadmin.go`). Lines over the mouse link: `adminset {n}` (the sharing PC has
  a password typed for this one), `adminask {n, salt, it, nonce}`, `adminproof {n, proof}`, `adminres {n, ok, why,
  left}` (`why`: wrong | locked | nokey | off | helper | timeout). The PC being controlled never holds the password or
  the key. Dashboard only: `POST /api/sharemouse/admin` `{"device","password"}`, `DELETE /api/sharemouse/admin?device=`.
- **Hello v 7, volume.** `vol` shows the level of the PC's sound on the PC the mouse is on.
- **Microphone.** `GET /api/pc/mic` (a paired PC with the microphone permission): this PC's microphone as 16 kHz mono
  PCM16, only for a PC in `shareMouse.sound`, unless `shareMouse.micOff`.

### 51.6 Copy and paste

With `clipboard` on: on arrival this PC's clipboard text goes over (`clip` / `clip set`), unless the system marks
it sensitive or clipboard sync already carried it (its hash is the last one sent or received); on leaving the
device's clipboard comes back (`clipget` / `clip get`) when it differs, and is applied with clipboard sync's echo
suppression and recorded in clipboard history like any received clip. A receiving PC answers `clipget` and takes
`clip` only when its own clipboard permission for the sharing PC allows it, and never gives a sensitive clip. Text
only, at most 16384 characters to a phone. Keys and clipboard travel only over the links above, and are never
logged.

### 51.7 How the mouse leaves and comes back (sharing PC, Linux)

The same state machine, filter and timings as 51.3 (`internal/sharemouse`); only the system part differs
(`platform/sharemouse_linux.go`, `linshare*.go`). `GET /api/sharemouse` says `how` and `needs` (SHAREX-CONTRACT).

**Which way** (`how`), decided from the session (`XDG_SESSION_TYPE`, else `WAYLAND_DISPLAY`, else `DISPLAY`):

| session | `how` | at home | why |
|---|---|---|---|
| X11 | `edge` | Orbithread's own X11 connection (pure Go, `MIT-MAGIC-COOKIE-1` from `XAUTHORITY` or `~/.Xauthority`): `QueryPointer` on the root window every 10 / 50 ms as on Windows (one round trip, no process); near a stretch the mice's and touchpads' relative motion is read from evdev (not taken) as the raw input | X11 lets any client read the pointer |
| Wayland (GNOME, KDE, others) | `keys` | the keyboards' evdev devices are read (not taken) for **Ctrl+Alt+←/→/↑/↓** only (no Shift, no Super); the mouse goes to the device placed on that side of the primary screen (`Machine.Jump`), entering at the middle of its facing side | no Wayland program may see the global pointer; the InputCapture portal + libei is not used in this version |

**Needs** (`needs`, all `action: "copy"`; while one is listed the mouse doesn't leave: `ShareBlocked` = `needs`):

- `linux-input`: no `/dev/input/event*` is readable. The command writes `/etc/udev/rules.d/70-orbit-input.rules`
  (`TAG+="uaccess"` for `ID_INPUT_KEYBOARD`, `ID_INPUT_MOUSE`, `ID_INPUT_TOUCHPAD` event devices: the user signed
  in at the seat gets read access while signed in, as with Orbithread's uinput rule) and reloads and triggers udev.
- `linux-x11` (X11 only): `xrandr` and `xdpyinfo` both missing (`sudo apt install x11-xserver-utils`), or the last
  connection to the display failed (`xhost +SI:localuser:$(id -un)`).
- `linux-wayland-portal`: reserved, not reported by this version. `POST /api/sharemouse/fix` answers 400 for every
  Linux need (there is no settings page; the dashboard shows the command with **Copy**).

**Away** (both ways): every keyboard, mouse and touchpad (`/dev/input/event*`, sorted by their capabilities; not
touchscreens, tablets, the power button or Orbithread's own `Orbithread remote …` uinput devices) is taken with `EVIOCGRAB`
**as soon as nothing on it is held** (`EVIOCGKEY` empty, checked again right after the grab), so the desktop never
misses a key or button going up; until then that device's input still goes to the desktop and isn't sent. Its
events go through the `HookFilter` and `Queue` as Windows' hooks do: `REL_X`/`REL_Y` per `SYN_REPORT` as the
motion (raw counts, no acceleration), `REL_WHEEL_HI_RES` (else `REL_WHEEL`) and the horizontal ones as notches,
`BTN_LEFT`/`RIGHT`/`MIDDLE`; a touchpad's one-finger motion (12 px per mm), two-finger scroll (natural, 5 mm a
notch), taps (one finger left, two right, three middle) and clickpad clicks (two fingers right); keys as evdev
codes translated to Windows virtual keys + set-1 scan codes (`linshare.go` `lxKeyTable`), autorepeat as repeated
downs. On X11 the pointer is warped to the park point and hidden (XFIXES `HideCursor`; X shows it again by itself
if Orbithread's connection ends); on Wayland it stays where it was, visible. The desktop's idle timer is held off
(`org.gnome.SessionManager.Inhibit` idle, else `org.freedesktop.ScreenSaver.Inhibit`) so the session doesn't lock
for the input it no longer sees. A keyboard or mouse plugged in meanwhile is taken within a second.

**Coming back**: every reason of 51.3 except `admin`. Letting go is `EVIOCGRAB 0` and `close` on each device from
whatever goroutine stops the capture (never the readers); the kernel also lets go by itself when Orbithread's files
close or Orbithread ends. `locked` = logind's `LockedHint` for this session or `org.freedesktop.ScreenSaver.GetActive`
(read on its own goroutine at most once a second). `hooks` = the capture lost every pointing device it held
(unplugged). On X11 the pointer is warped back to the stretch; on Wayland nothing can move it.

## 52. Controlling an Android phone through the Orbithread app, no adb (after v5.0)

Phone screen (24) and the shared mouse (51.4) reach a phone over adb. This is the other way: the Orbithread app itself
draws the pointer and carries out taps, scrolls and typing through an Android **Accessibility service**, shown to
the person as **Control from your PC** (the only way an app can act on other apps without adb). The phone opens one
stream to the PC over its usual pinned link; no new listener, port or transport. The iPhone gets nothing (iOS
allows no such control). Agent: `internal/server/control.go`, `phonecontrol.go`, `sharemouse_app.go`,
`mirror_app.go`.

### 52.1 What the phone says it can do

`model.Report` (`POST /api/report`) gains `"control": {"v": 1, "on": true, "keys": "full"}`:

- `v`: 1. A report without `control` comes from an older app.
- `on`: Control from your PC is on and connected there, and Orbithread is not turned off on the phone (a report with
  `off` is never `on`, whatever it says).
- `keys`: `full` (Android 13+: real key presses into the focused field) or `text` (older: text is put into the
  focused field; Enter, Backspace and arrows best-effort). Anything else is read as `text`.
- The phone sends a fresh report within 2 s whenever `on` changes, and tries it again (1, 2, 4, 8, 15 s, then every
  30 s, for 15 minutes) until at least one paired PC took it. The agent keeps it with the device
  (`model.Device.control`).
- One truth on the phone: `on` = turned on in Android's settings **and** a service instance connected. Turned on but
  not connected (Android binding or rebinding it) is "starting" for up to 3 s: the report keeps what it said, a wake
  waits for it; only after that is it "not running" (`on: false`; the phone says to turn it off and on again, never to
  turn it on). Only the current service instance clears it (an older one going away after a rebind changes nothing).

### 52.2 The choice per phone: `GET` / `PUT /api/phonecontrol` (this PC's dashboard only)

Per phone, one choice stored on the PC, used by Phone screen and the shared mouse alike: `app` ("Orbithread app") or
`adb` ("Wireless debugging"). `config.json` → `phoneVia: {<device id>: "app" | "adb"}`, written only when the person
chooses. With nothing stored: `adb` when this PC already has a Wireless debugging endpoint for the phone (`adb`
in `config.json`), else `app`, so a Phone screen that already works stays as it is.

`GET` → `{"phones": [{id, name, via, default, app, adb}]}`, the owner's paired Android phones only:

| field | values |
|---|---|
| `via` | the choice in force; `default` true when nothing is stored |
| `app` | `ready` · `off` (the report says `on: false`: turn on Control from your PC on the phone) · `update` (no `control` in its report) · `offline` |
| `adb` | `ready` · `setup` (no Wireless debugging endpoint, or no adb, on this PC) · `offline` |

`PUT {"id", "via"}` → 200 with the `GET` body, or 400 `{"error": "<sentence>"}` (unknown phone, an iPhone, a `via`
that isn't one of the two). A change ends the phone's Phone screen, the shared mouse on it, its shared-mouse link
and its control stream, and leaves nothing of the old way behind: the state its last link attempt left (an attempt
still running when the switch came says nothing when it ends) and the 3 s wake throttle. The next ones use the new
way; a switch to `app` queues `control {open}` at once (the phone online), so the stream is there by the first push. Event `phonecontrol` (no payload, local session only) when
anything in the `GET` body changes; the dashboard refetches.

### 52.3 Waking the phone: message `control`

The agent queues the inbox message type `control` (`model.MsgControl`) for that phone **in its own inbox on this
PC only** (never forwarded to another agent; the phone's long poll of `GET /api/inbox` gets it at once; it waits at
most 60 s): body `{"open": true}` (the shared mouse or Phone screen wants the stream; queued at most every 3 s) or
`{"screen": {"session", "max", "kbps"}}` (Phone screen wants the screen, 52.5). On `open`, a phone with Control from
your PC on opens the stream (or keeps the one it has); with it off, it shows one notification at most every 10
minutes ("Your PC wants to control this phone") and reports `control.on: false`. Turned on but not connected yet
(52.1, starting), it waits up to 3 s for Android to connect it, then opens; still not, it answers `busy` ("…on, but
Android hasn't started it…") and its notification says to turn it off and on again. A stream it has to the same PC is
kept only while it heard a line within 5 s; one that heard nothing (stuck on a connection the PC already closed) is
replaced.

### 52.4 The stream: `GET /api/control/stream`, `POST /api/control/reply`

Both, and `POST /api/control/screen`, take exactly the gate of the phone's `GET /api/inbox`: `dev("")` (a paired
device with its token, the Tailscale identity or home-network pin; refused while Orbithread is paused here), then only a
phone itself: this PC's dashboard and other PCs get 403, and so does any request over Bluetooth. One stream per
phone; a newer one replaces the older (which ends; the shared mouse carries on on the new one). Answer: NDJSON
(`application/x-ndjson`), one object per line, each written and flushed as it comes (a write blocked 1.5 s ends the
stream). Unknown `t`: ignored by the phone.

| line | meaning |
|---|---|
| `{"t":"hello","v":1}` | first line |
| `{"t":"p","x","y","b"}` | the mouse at x, y (0..1 of the screen as turned now), buttons `b` (1 left, 2 right, 4 middle). Left newly held: a finger down at the pointer, held while moving: a drag, released: it lifts (tap or long press by Android's timing). Right newly held: Back; middle: Home |
| `{"t":"h"}` | the mouse left: hide the pointer, lift any finger still down |
| `{"t":"ps","n"}` | draw the pointer in size `n` (1 … 15, 0 = its own) until this stream ends (51.2a) |
| `{"t":"w","dx","dy"}` | wheel notches (+dy = wheel up = content moves down, +dx = right) where the last `p` or `touch` was (the shared mouse always sends a `p` on arrival, before any `w`). From Phone screen's viewer it also carries `x`, `y` (0..1) of the viewer's pointer; the phone of this version ignores them |
| `{"t":"k","c","up"}` | Android key code `c` down / up (Windows keys mapped with the table of 51.4; keys without one are dropped). The phone tracks Shift, Ctrl, Alt, Meta; Esc = Back, Alt+Tab = Recents, Ctrl+C / X / V copy, cut and paste in the focused field |
| `{"t":"text","s"}` | type this text in the focused field (at most 4096 characters) |
| `{"t":"touch","a","x","y"}` | `a` = `down` / `move` / `up`: one finger, from Phone screen's viewer. No pointer drawn |
| `{"t":"key","k"}` | `back`, `home`, `recents`, `notifications`, `power`, `volume_up`, `volume_down` |
| `{"t":"clip","s"}` | put this text on the phone's clipboard (at most 16384 characters) |
| `{"t":"clipget"}` | answer with the phone's clipboard text; Android 10+ lets an app in the background read nothing, so it is the last text copied through Ctrl+C / Ctrl+X here, or `none` |
| `{"t":"ping","n"}` | answer `pong` with the same `n` |
| `{"t":"screenstop"}` | stop the screen capture (52.5) |

Pings go every 500 ms while the mouse is on the phone or a Phone screen viewer is open (one at once when the mouse
arrives), and every 2 s otherwise: the phone drops a stream that sends no line for 5 s (lifting any finger), and
does not reconnect by itself. A stream with neither use for 5 minutes is closed by the PC; the next crossing or
viewer queues `control {open}` again, and so does one whose phone answered no ping for 5 s (it may be gone on the
phone's side; the new stream replaces it). Moves are merged: at most one `p` line every
8 ms while only moves wait; a change of buttons keeps its place in order (no click is lost), keys and everything else
never wait. A phone that takes none of 4096 waiting lines loses the stream.

Replies, one small JSON object per `POST /api/control/reply` (409 when the phone has no stream open):
`{"t":"pong","n"}`; `{"t":"clip","s"}` or `{"t":"clip","none":true}`; `{"t":"error","why"}` (a sentence, logged, shown
to a Phone screen viewer); `{"t":"busy","why"}` (the phone can't be controlled now: Orbithread or Control from your PC turned off,
the phone locked with a secure lock, or Stop pressed; all alike: the mouse comes back and the sentence is logged).
While the phone is securely locked (5.1.1) it acts on no `p`, `w`, `k`, `text` or `touch` line and no `key` name but `power`,
`volume_up` and `volume_down`, checked on every line, not only when the mouse arrives; the first refused line lets go
of the finger and keys and hides the pointer, and the PC hears "The phone is locked. Unlock it to use your mouse
there." (once until it is unlocked). The screen turning off does the same letting go.
A busy is a moment, never a state: it never changes the device's state on the dashboard (the report alone says
`setup`), it refuses the next crossing, which asks again with a `ping`, and it ends at the first `pong` to a ping sent
after it, or after 5 s. While it can't be controlled, the phone answers `busy` at most every 2 s on a live stream
(instead of `pong`). A `busy` or `error` with no stream open (a refusal before one opened) is logged and told to a
waiting Phone screen viewer, then answered 409.

**The shared mouse through the app** (the phone's `via` is `app`): the pointer nearing the phone's stretch queues
`control {open}`; until the stream is there the crossing simply doesn't happen (the device stays `ready`, no error).
On arrival: `clip` (with *Copy and paste follows the mouse*, as 51.6), `ping`, `p`; while there `p`, `w`, `k`;
leaving: `k … up` for every key still held, `p … b:0` if a button was held, `h`, then `clipget`. No `pong` for 1.5 s
brings the mouse back (`timeout`); the stream ending brings it back (`link`); `busy` brings it back (`device`).
Phones and PCs can be placed in any number and mix: every link is keyed by its device.

### 52.5 Phone screen through the app

`GET /api/devices/{id}/mirror/stream` for a phone whose `via` is `app`: 409 with a sentence when the phone is
offline, its app needs an update or Control from your PC is off. Otherwise the agent makes a screen session (a
random 128-bit id, single use, bound to that phone, gone 60 s after it was made if unused, ended with the viewer),
queues `control {open}` and `control {screen: {session, max, kbps}}` (`max` at most 1600, as Orbithread's adb capture),
and tells the viewer "Tap Start on the phone to share its screen." The phone asks Android to capture its screen and
uploads Orbithread's framed capture (`ORBV1\n`, the packets of 24 / `adb/framed.go`) as one long chunked
**`POST /api/control/screen?session=<id>`** (the gate above; an unknown, used, expired or another phone's session:
404). The body goes into the same record pipeline as the adb capture, so the viewer gets the same records
(encoder "Orbithread capture", mode `framed`). The capture ends when the upload ends (either side), on `screenstop`
(sent when the viewer leaves), or when the person stops it on the phone. The phone's `error` before the upload
ends the viewer with "The phone didn't allow it: tap Start on the phone."; no upload in 60 s ends it with a
sentence too. Viewer input (`POST …/mirror/input`) goes down the stream: `down` / `move` / `up` as `touch`,
`scroll` as `w` with `x`, `y`, the named keys as `key`, `enter` `del` `tab` `esc` arrows `menu` as `k` down and up,
`text` as `text`; `rotate` and the capture's own settings have no line and are dropped. The viewer's `input` follows
whether the phone's stream is open. No phone sound on this path (`…/mirror/audio`: 409 "No phone sound through the
Orbithread app. Choose Wireless debugging for this phone to hear it here."); app windows, the app list, launching apps
and dropping files on the phone need Wireless debugging (409 with a sentence).

### 52.6 What the phone shows and refuses

While a PC's mouse is on the phone or its screen is shared through the app, an ongoing notification "<PC name> is
controlling this phone" with **Stop** (closes the stream and the capture; `open` and `screen` from that PC are
refused for a minute). The phone acts only on lines from a stream it opened itself to a PC it is paired with, over
the pinned link. The service reads nothing from the screen except, when asked to type, paste or copy, the focused
editable field and its selection; it logs no key, text or clipboard. While Orbithread is turned off on the phone it does
nothing and answers `busy`. Neither side logs or stores lines, keys, text, clipboards or frames.

## 53. Coding mode (v5.2)

A low-power profile for a PC that mostly runs AI agents while nobody sits at it: power saver, the system kept awake
with the screen off, CPU boost off and the CPU capped, Windows' efficiency mode for busy apps. A schedule turns it on
and off by itself; a watchdog finds processes burning power and, in auto mode only, throttles, warns and then closes
them. Feature `coding` (Settings → Features, group "For developers"), **off by default**; Windows and macOS (on the
Mac everything but CPU boost, the CPU cap and the GPU limit, 53.4). Linux has none: no actions, routes answer `403 module off`.
Turning the feature off ends the mode (everything restored) and takes its cards and questions away. Agent:
`internal/codingmode` (the logic, the power plan and process calls), `internal/server/coding.go` (loop, watchdog
cards, routes, log, Status), `coding_agents.go` (agents' pids, MCP routes, admin helper, tray, CLI). No Home Assistant
entity: the MQTT bridge was removed in 5.1 (30).

### 53.1 Config: `codingMode` in `config.json`

Every field has a default; `PUT /api/coding` runs `codingmode.Validate`, which sets each bad value back to its
default and reports one line per field ("schedule.idleMinutes: 0 isn't between 1 and 240; using 10"). Lists are
trimmed, deduplicated case-insensitively and capped at 100 names; a name with `/` or `\` or over 260 characters is
dropped.

| field | default | allowed |
|---|---|---|
| `schedule.mode` | `auto` | `auto` · `manual` · `off` |
| `schedule.cheapWindows` | `[{name: "MSEDCL daytime discount", start: "09:00", end: "17:00", days: every day}]` | ≤ 12 windows; `start`/`end` `HH:MM`, not equal (end before start crosses midnight); `days` `mon`…`sun` (none or all bad = every day); `name` ≤ 60 characters. A window with a bad time is dropped |
| `schedule.autoOnWhen` | `outsideCheapWindowsAndIdle` | also `outsideCheapWindows`, `idleOnly` |
| `schedule.idleMinutes` | 10 | 1–240 |
| `schedule.exitWhenUserActive` | true | auto mode only |
| `profile.powerSaver` | true | power saver (18) while on |
| `profile.keepAwake` | true | the system only; the display may sleep |
| `profile.screenOff` | false | the screen turns off while on; without it the screen timeout is left alone (also for a config from before the field) |
| `profile.screenOffAfterMinutes` | 2 | 0–240, with `screenOff`; 0 = the screen timeout is left alone |
| `profile.cpuBoost` | `off` | `off` (PERFBOOSTMODE 0, Disabled) · `efficient` (3, Efficient Enabled) · `on` (2, Aggressive) |
| `profile.cpuMaxPercent` | 70 | 30–100 (PROCTHROTTLEMAX) |
| `profile.elevate` | `ask` | `ask` · `never`: admin rights for a CPU setting Windows refused (53.4) |
| `profile.efficiencyMode.enabled` | true | |
| `profile.efficiencyMode.apps` | `chrome.exe msedge.exe firefox.exe Teams.exe ms-teams.exe Discord.exe Spotify.exe Slack.exe steam.exe EpicGamesLauncher.exe OneDrive.exe Dropbox.exe` | patterns |
| `profile.efficiencyMode.protect` | `Orbit.exe WindowsTerminal.exe pwsh.exe powershell.exe cmd.exe node.exe bun.exe deno.exe python*.exe git.exe claude* codex* Code.exe Cursor.exe docker* com.docker* wsl* vmmem* tailscale*` | patterns: never throttled by the profile, killed by the watchdog only as orphans (53.5) |
| `agents.processNames` | `claude* codex*` | patterns: "an agent is running" (night sleep) |
| `agents.heavyRunPrompt` | true | agents may pause Coding mode (53.7) |
| `watchdog.enabled` | true | |
| `watchdog.cpuPercent` / `gpuPercent` | 25 / 25 | 1–100 |
| `watchdog.sustainedMinutes` | 10 | 1–240 |
| `watchdog.onlyWhenAway` | true | |
| `watchdog.notify` | `["island","phones"]` | each `island` or `phones` |
| `watchdog.ignoreList` | `[]` | patterns |
| `watchdog.cpuFullLoadWatts` | 65 | 1–2000; a process's watts ≈ its CPU % × this |
| `watchdog.autoKill.enabled` | true | |
| `watchdog.autoKill.onlyInAutoMode` | true | |
| `watchdog.autoKill.onlyWhenAway` | true | |
| `watchdog.autoKill.throttleFirstMinutes` | 5 | 1–60 |
| `watchdog.autoKill.warningSeconds` | 120 | 10–600 |
| `watchdog.autoKill.graceSeconds` | 15 | 1–120 |
| `watchdog.autoKill.maxKillsPerHour` | 3 | 0–20 (0 = never by itself) |
| `watchdog.autoKill.killOrphansOfProtected` | true | |
| `watchdog.autoKill.neverKill` | `[]` | patterns |
| `nightSleep` | `{enabled: false, afterIdleMinutes: 30, onlyWhenNoAgentRunning: true}` | `afterIdleMinutes` 1–720 |
| `meter.enabled` / `meter.source` | false / `none` | `none` · `computer` · `tuya-local` · `manual-watts` (53.9) |
| `meter.tuya` | `{deviceId: "", localKey: "", ip: "", version: "3.3"}` | each ≤ 64 characters |
| `meter.manualWatts` | 0 | 0–5000 |
| `meter.ratePerUnit` / `cheapRatePerUnit` | 15.0 / 14.15 | 0–1000 per kWh |
| `meter.currency` | `INR` | three letters |

Patterns (`codingmode.Match`): case ignored, `*` any run of characters, `?` one; a pattern without `.exe` also
matches `<name>.exe` (`claude*` matches `claude.exe`, `Code` matches `Code.exe`).

### 53.2 Actions and Status

Actions `coding_on` / `coding_off` (`POST /api/action`, `POST /api/devices/{id}/action`; permission `power`, like
power saver and keep awake). Listed in `actions` only while the feature is on, on Windows and macOS; a request while
it is off → `403 module off`. `value` minutes (1–1440) or `until` `"HH:MM"` (local time, the next one: today if still
ahead, else tomorrow); both, or a bad value → `400 give minutes (1–1440) or until "HH:MM"`.
- `coding_on` with neither: on with no end. With a time: on until then.
- `coding_off` with a time: off until then, whatever the schedule says.
- `coding_off` with neither: in auto mode, off until the schedule's next turn: inside a cheap window, that window's
  end (auto may turn it on again after it); outside, the next window's start; no window at all, or `idleOnly` with
  the next turn more than 8 hours away, 8 hours. In the manual and off schedules the hand choice simply ends.
- Either id with `until` `"auto"` (no `value`): the hand choice ends now and the schedule decides again ("Back to
  auto"); the same as POST `/api/coding/mode` `{"auto":true}`. Nothing happens without a hand choice or during a test.
- Scene steps and Smart trigger actions (rule action type `device`) keep `value` (1–1440, none = no end) for the two
  ids; another value → 400 "Coding mode minutes must be between 1 and 1440".

`Status.codingMode` → Device `codingMode` (absent while the feature is off there):
`{on, source?, until?, schedule, pausedUntil?, pausedBy?, watts?, costToday?, currency?, needsAdmin?, hand?, handUntil?,
autoAt?, idleSince?, awaySince?}`. `hand` `on` · `off` while a hand choice holds (not a test), `handUntil` its end (RFC 3339; absent = until
changed): auto waits for it. `autoAt` (RFC 3339) while the schedule is auto and only the time away is missing: auto
turns it on then if nobody touches the PC (input moves it; a status push follows when it moves by more than 20 s), so
phones count down without polling. `idleSince` (RFC 3339): no input on the PC since then, absent under a minute;
`awaySince`: Orbithread takes the user as away since then (no input and the phone not at the desk; the start of the input
gap). The dashboard's Now row and Android's PC page show "No input for 12 min · away for 9 min". `source`
`auto` · `manual` · `test` · `pause` (off because an agent paused it) · absent (off by the schedule); `until`,
`pausedUntil` RFC 3339 UTC; `schedule` the schedule mode; `watts`, `costToday`, `currency` only with the meter (53.9);
`needsAdmin` true while Windows refused a CPU setting (53.4). Clients show `on` with the source and until when;
Android's chip says "On in 4:59" from `autoAt`, "Off until 09:00" from `hand`, and its sheet offers Back to auto.

### 53.3 The schedule

`codingmode.Decide`, a pure function of the time, the settings, the time since the last input, the hand choice, an
agent's pause and what auto mode did last, runs every 5 s (and at once on a settings change or a route). In order:
1. An agent's pause (53.7) forces off until it ends.
2. A hand choice (53.2, the tray, CLI, Test for 5 minutes) wins until its time ends; with no end it holds until the
   next hand choice.
3. Schedule `off` and `manual` never turn it on by themselves.
4. `auto`: turns on when `autoOnWhen` is met: `outsideCheapWindowsAndIdle` = outside every cheap window and no input
   for `idleMinutes`; `outsideCheapWindows` = outside every cheap window; `idleOnly` = no input for `idleMinutes`.
   Once on it stays on until a cheap window starts (not for `idleOnly`) or, with `exitWhenUserActive` (always for
   `idleOnly`), the user is back (input in the last minute). After "you're back" it comes on again only after
   `idleMinutes` without input, whatever `autoOnWhen` says.

Windows are local wall-clock time, recomputed every call, so DST and time-zone changes need nothing more. A window
that crosses midnight belongs to the day it starts on: `fri 22:00–06:00` covers Saturday 03:00, and a Saturday
listed alone doesn't start one at Friday 22:00. Several windows may overlap; inside, the latest end counts. The hand
choice and the pause live in `coding-state.json` (53.4), so "until 09:00" survives a restart; the auto state does not.

### 53.4 Turning on and off: `coding-state.json`

`coding-state.json` in the config folder (`%APPDATA%\Orbit`, `~/Library/Application Support/Orbit`; 0600, written
through a temp file and a rename) holds what to restore, written **before** each change is made: `{on, source, until,
startedAt, powerSaverWasOn, powerSaverSet, keepAwakeWasOn, keepAwakeSet, scheme, settings: [{step, sub, setting, ac,
dc, admin}], procs: [{pid, createTime, name, oldPriorityClass, oldThrottle, byWatchdog}], manual, pause}`. Deleted when
the mode is off with no hand choice, pause or throttled process left. A file that can't be read counts as on with
nothing saved, so the mode ends and the file goes.

**Entering** (each a step `{id, name, detail, status: ok|failed|skipped|planned, code?: needs-admin|unsupported,
message?}`; a failed step doesn't stop the others):
1. `save`: the state above with `on: true`. If it can't be written nothing changes and the mode doesn't start.
2. `power-saver` (18): skipped when not in the profile or **already on** ("Already on: left on"); else
   `powerSaverSet` is saved, then power saver turns on.
3. `keep-awake`: the system only (`SetThreadExecutionState(ES_CONTINUOUS | ES_SYSTEM_REQUIRED)`; Mac
   `caffeinate -s -w <Orbithread's pid>`), independent of the Keep awake button. Skipped when the user's Keep awake is
   already on.
4. `screen-timeout`, `cpu-boost`, `cpu-max` on the **active** power plan (no plan is copied or switched): each
   setting's AC and DC values are read, saved, then written, and the plan is applied again
   (`PowerSetActiveScheme`). Settings (per-user powrprof, `PowerWriteACValueIndex` / `DCValueIndex`):
   - VIDEOIDLE: subgroup `7516b95f-f776-4464-8c53-06167f40cc99`, setting `3c0bc021-c8a8-4e07-a973-6b14cbcb2b7e`,
     `screenOffAfterMinutes` × 60 s (left alone without `screenOff`, or at 0).
   - PERFBOOSTMODE: subgroup `54533251-82be-4824-96c1-47b60b740d00`, setting
     `be337238-0d82-4146-a960-4f3749d470c7`, 0 / 3 / 2 (53.1).
   - PROCTHROTTLEMAX: same subgroup, setting `bc5038f7-23e0-4960-96da-33abaf5935ec`, `cpuMaxPercent`.
5. `efficiency`: every running process of this user named in `apps` and not in `protect` (never Orbithread): its
   priority class and power throttling state are saved, then `PROCESS_POWER_THROTTLING_EXECUTION_SPEED` (EcoQoS) and
   `IDLE_PRIORITY_CLASS`, Task Manager's "Efficiency mode". Every 30 s while on, newly started listed apps get the
   same.

**Admin rights.** Some OEM or policy-locked plans refuse PERFBOOSTMODE and PROCTHROTTLEMAX without admin rights
(`ERROR_ACCESS_DENIED`): the step fails with `code: needs-admin` and `Status.codingMode.needsAdmin` is true. Once
while the mode is on, with `profile.elevate` `ask`, a sticky island card (`coding:admin`) asks "Windows needs admin
rights to cap the CPU on this PC. Allow once?" **Allow once** marks those settings `admin: true` in the state file,
then starts `Orbit.exe coding-admin <plan GUID> <setting GUID> <ac> <dc> [<setting GUID> <ac> <dc>]` through UAC
(`ShellExecuteEx` `runas`, hidden window, waits up to 2 min). The arguments are checked before the start (hex digits
and `-` only) and again in the elevated process (`codingmode.ParseAdminArgs`): a plan GUID, then one or two triples
whose setting is PERFBOOSTMODE (value 0–6) or PROCTHROTTLEMAX (0–100), each value a number or `-` (left alone).
Nothing else can be passed. It writes the values and applies the plan if it is the active one. **No** sets
`profile.elevate` to `never` (those two are skipped; Reset to defaults asks again). A declined UAC prompt leaves them
as they were and is logged. No service, task or helper stays behind.

**Leaving** restores in reverse order and confirms each: efficiency mode (each process's saved priority class and
throttling state, or "the system decides" when it wasn't readable; a process that ended or whose pid now belongs to
another one is skipped), the power settings (the saved AC and DC values on the saved plan; a refused write of a
setting written with admin rights goes through `coding-admin` again, one prompt; then the plan in use is applied
again), keep awake off (only if Coding mode turned it on), power saver off (only if Coding mode turned it on).
**Power saver or Keep awake that were on before stay on.** Failures are logged; the hand choice and the pause stay.

**Restart and crash.** Quitting Orbithread ends the mode (restored). At the next start, a state file that says `on`
(Orbithread crashed, was killed, or the PC restarted) is checked against the schedule: should it still be on, what a
restart loses is applied again (keep awake, efficiency mode for the listed apps running now; saved processes that are
gone are forgotten); else everything is restored as above. Each run is logged with its steps.

**Dry run** (`codingmode.Plan`): the same list of steps with `status: planned` or `skipped`, changing nothing.

**macOS** (`codingmode/sys_darwin.go`, `ps.go`): `power-saver` is Low Power Mode (18); keep awake
(`caffeinate -s`) and, with `screenOff`, the screen off after `screenOffAfterMinutes` without input
(`pmset displaysleepnow`, once per idle stretch, not while Keep awake is on or this screen is shared: macOS has no per-user screen timeout to write and restore); `efficiency` is macOS's background policy,
`setpriority(PRIO_DARWIN_PROCESS, pid, PRIO_DARWIN_BG)` (what `taskpolicy -b -p` sets: background QoS, CPU and I/O
throttled, efficiency cores on Apple silicon), saved as `oldPriorityClass` 1 when the process had it already, else 0
and taken away on leaving; only this user's processes, never one whose program is under `/System`, `/usr/libexec`,
`/usr/sbin`, `/sbin` or `/Library/Apple` (counted as the system's). `Defaults()` adds Mac names to `apps` and
`protect` (`codingmode.MacApps`, `MacProtect`). `cpu-boost` and `cpu-max` are `skipped` with `code: unsupported`
("Windows only"): macOS has no such settings. No helper or admin prompt besides Low Power Mode's (18).

### 53.5 The watchdog

Runs while the feature is on and `watchdog.enabled`, whether Coding mode is on or not (Windows and macOS; on a Mac
`ps` with start times from `kern.proc`, the CPU limit only: GPU per process needs root there; the app in front from
`lsappinfo`; closing is SIGTERM, then SIGKILL; *Restart it* reopens the `.app`). Every 60 s: this session's processes (Toolhelp; `GetProcessTimes` for CPU and creation time; the
token's user for the owner) and GPU per pid (PDH `\GPU Engine(*)\Utilization Percentage`, summed over engines). CPU %
= processor time since the last sample ÷ wall time ÷ logical processors. A process is over a limit while a sample is
at or above `cpuPercent` or `gpuPercent`; it is a **hog** after `sustainedMinutes` over without a break. A process
is known by pid **and** creation time: a reused pid is another process, and every call on one checks it.

"Away" = no input for 2 minutes and Presence doesn't say at the PC. Every 15 s the foreground window's process is
noted when there was input in those 15 s ("typed into"), kept 30 min, memory only.

**Never killed by anyone** (`codingmode.NeverKill`, built in, not editable): Orbithread itself; processes of SYSTEM,
LOCAL SERVICE, NETWORK SERVICE or another user, and any whose owner can't be read; Windows' own (`System Registry
Idle "Memory Compression" smss csrss wininit winlogon lsass lsaiso services svchost dwm explorer fontdrvhost audiodg
sihost ctfmon conhost LogonUI userinit StartMenuExperienceHost ShellExperienceHost SearchHost TextInputHost
WUDFHost`); security software (`MsMpEng NisSrv SecurityHealthService SecurityHealthSystray MpDefenderCoreService
MpCmdRun MsSense SenseIR SenseCncProxy smartscreen avp avpui ekrn egui bdagent bdservicehost vsserv mcshield mfemms
ccSvcHst NortonSecurity AvastSvc AvastUI AVGSvc MBAMService mbam CSFalconService SentinelAgent SentinelServiceHost
SophosHealth savservice WRSA`). **Never killed by the watchdog**, but by your confirmed tap: the app in the
foreground window, anything typed into in the last 30 min, `ignoreList`, `neverKill`. `protect` processes are
throttled or killed by the watchdog only as orphans.

**Orphan rule** (`codingmode.Orphaned`): `yes` when the parent is gone (not running, or its pid now belongs to a
process created after the child) and neither the process nor any ancestor is a live agent session's process (42.4:
hooks and `Orbit mcp` report the agent's pid, verified through the loopback connection on Windows); `no` when its
parent runs or it is (under) a live agent session; `unknown` when it can't be told (no parent id or times, or the
parent runs outside this session). Unknown is never treated as orphaned.

**Without auto-kill** (the user decides): a new hog, while away when `onlyWhenAway`, not ignored and not hard
never-kill, gets one card (`coding:hog:<pid>`, island: **Throttle · Kill · Ignore**) and a question on the phones from
the agent "Orbithread watchdog" (**Throttle · Kill · Ignore · Always ignore**), e.g. "node.exe is using a lot of power —
45% CPU for 20 min, about 29 W". Kill asks again ("Kill node.exe? **Confirm kill · Cancel**"); only the second tap
closes it. Always ignore adds the name to `ignoreList`. Throttle puts it in efficiency mode (also a protected one;
restored when Coding mode ends).

**Auto-kill ladder**, only when all hold: `autoKill.enabled`; Coding mode on **by the auto schedule**
(`onlyInAutoMode`); away (`onlyWhenAway`); no never-kill reason; not protected, or protected and orphaned `yes` with
`killOrphansOfProtected`. Else the card above.
1. **Throttle**: efficiency mode. Back under the limits within `throttleFirstMinutes`: stops there, logged.
2. **Warn**: a countdown card and phone question for `warningSeconds`: "Killing node.exe — 52% CPU for 25 min, about
   34 W · **Kill now · Keep · Always keep**". Keep cancels; Always keep adds the name to `neverKill`. The user coming
   back (input), the process coming to the front, the mode changing or the load dropping cancels the countdown (the
   normal card instead, or nothing when it dropped).
3. **Close**: its main windows get `WM_CLOSE`; a process without one gets `taskkill.exe /PID <n>` (no `/F`). After
   `graceSeconds` still running: `TerminateProcess`. Only that process, never its tree. (**Kill tree**,
   `killtree` on the route below, is `taskkill.exe /T /F /PID <n>` at once, only by a confirmed tap.)
4. **Report**: card "Killed node.exe — 52% CPU for 25 min. Saved about 34 W." with **Restart it** (when its command
   line and folder were read before the kill), an alert to the phones, a log line, and a note in `Agents/Reports/`.
   Restart it runs that command line in that folder, visibly (a console program gets its own console).

**Limits**: at most `maxKillsPerHour` automatic kills in a rolling hour and never two within a minute; past either,
the ladder stops and asks ("Not killed by itself: 3 kills in the last hour already"). Taps and agents' kills don't
count. Cards of a process that ended by itself go; a report (and Restart it) stays an hour.

**Night sleep** (`nightSleep.enabled`): after `afterIdleMinutes` without input and, with `onlyWhenNoAgentRunning`,
no agent working or waiting (live sessions) and no process named in `agents.processNames`, the PC sleeps (action
`sleep`), once per idle stretch.

### 53.6 HTTP

Dashboard routes, this PC's own dashboard only (`localOnly`) unless a permission is named; every `/api/coding*` path
belongs to the feature (`403 module off` while it is off):

| route | answer |
|---|---|
| `GET /api/coding` | `{config, status, reason, steps, hogs, meter, os}` (`config.meter.tuya.localKey` always empty, `meter.hasKey` says one is saved): `reason` why it is on or off now in words, `steps` of the last enter or exit, `hogs` the watchdog's list (≤ 15), `os` `windows` · `darwin` |
| `PUT /api/coding` | a partial `codingMode` (only the fields given change), or `{"reset": true}` for the defaults → the same view + `problems` (the values set back to their defaults); an empty `localKey` keeps the saved one. 400 bad JSON |
| `POST /api/coding/meter/test` | reads the plug once with the settings given (53.9) |
| `GET /api/coding/meter/history` | the last 30 days and 24 hours of energy, with Coding mode's estimated saving (53.9) |
| `POST /api/coding/mode` (`power`) | `{on, minutes?, until?}` as 53.2 → `{status, steps}`; 400 `on is required` or a bad time |
| `POST /api/coding/test` | on for 5 minutes (`source: test`), then the schedule takes over again and restores → `{steps, until, on}` |
| `GET /api/coding/dryrun` | `{steps}`, all `planned` or `skipped` |
| `GET /api/coding/hogs` (`commands`) | `{hogs}` |
| `POST /api/coding/hogs/{pid}/{action}` (`commands`) | `throttle` `kill` `killtree` `killnow` `keep` `alwayskeep` `ignore` `alwaysignore` `cancel` `restart`; `kill`, `killtree` and `killnow` need `{"confirm": true}` (else 400). → `{ok, hog}`; 404 a pid the watchdog doesn't know; 409 refused (hard never-kill, gone, nothing to restart) |
| `GET /api/coding/log?n=` | `{entries: [{time, kind, text, steps?, hog?}]}` newest first, `n` 1–500 (100) |

A hog: `{pid, createTime, name, cpu, gpu, minutesOver, watts, parentPid, parentName?, orphaned: yes|no|unknown,
protected, neverKill?, hard?, hog, stage?, auto?, ends?, throttled?, result?, canRestart?}`; `neverKill` the reason in
words, `hard` also for taps; `stage` `asked` · `confirm` · `throttled` · `warning` · `closing` · `killed` · `failed` ·
`resolved` · `kept` · `ignored`; `ends` the countdown's end. The log is `coding-log.jsonl` in the data folder (the
last 500 entries; `kind` `enter` `exit` `recover` `manual` `test` `pause` `efficiency` `throttle` `warn` `resolved`
`kill` `restart` `sleep` `settings` `admin`).

Agent routes (`/api/x/v1`, token and guard of 40; `403 module off` on Linux or while the feature is off):

| route | answer |
|---|---|
| `GET /coding` | `{status, reason, pauses}`; `pauses` = `agents.heavyRunPrompt` |
| `POST /coding/pause` | `{minutes 1–60, reason?, agent?}` → the same; `403 pauses off` when agents may not pause it; 400 out of range |
| `POST /coding/resume` | ends a pause → the same |
| `GET /coding/hogs` | `{hogs, watchdog}` (`watchdog` false: no readings) |
| `POST /coding/kill` | `{pid, reason, agent?, agentPid?}` → `{id, state, result?, asked, name, pid}`; 400 no pid or reason; 404 not in this user's session; 409 not Windows |
| `GET /coding/kill/{id}?wait=<s>` | the same, waiting ≤ 25 s while `asked` or `killing`; only the caller that made it (else 404) |

Pause and kill share one limit of 20 a minute (429). `state`: `refused` (hard never-kill), `killing`, `asked`,
`killed`, `failed`, `declined` (Don't kill, or the question dismissed), `expired` (no answer in 10 minutes).

### 53.7 MCP tools

`Orbit mcp` adds three tools (40):
- `coding_mode` `{action: status|pause|resume, minutes?: 1–60, reason?}`: status in one line; `pause` needs
  `minutes`, turns Coding mode off for that long and shows "Claude Code paused Coding mode for 20 min: full build"
  on the island (`coding:pause`) until it ends; `resume` ends the pause. A later pause replaces the earlier one.
- `power_hogs` `{}` (read-only): the watchdog's list as lines (CPU %, GPU %, minutes over, about W, parent, orphaned,
  protected, never ended or asked first).
- `kill_process` `{pid, reason}` (destructive): hard never-kill → refused. **Own tree**: a process the calling agent
  started, directly or further down (`codingmode.Descendant`: each step up older than the one below), ends at once,
  but only when Windows vouches for the caller: the server finds the process at the other end of the loopback
  connection (`GetExtendedTcpTable`), and that process's parent is the agent. `agentPid` in the body is a hint, never
  enough; an agent machine (46) is never own tree. **Anything else**, and own-tree processes with a soft never-kill
  reason, becomes a question from that agent: "Claude Code wants to end node.exe (pid 4242)" with the reason,
  **Kill · Don't kill**, expiring after 10 minutes; quiet hours and muting apply like any agent question. The tool
  waits for the answer (as `ask`). Ending is polite, then forced after `graceSeconds`, only that process; each kill is
  logged and written to `Agents/Reports/`.

The feature off, Linux, or pauses off answer in one plain sentence, not a tool error.

### 53.8 CLI

`Orbit.exe coding on [--for 2h|--until 09:00] | off | status | dry-run` asks the running Orbithread over the named pipe
(`coding on [<minutes>|until HH:MM]`, `coding off|status|dry-run`); the text to print comes back through a file in
`<data>\coding-cli\` (16 hex digits, read once and deleted). `--for`: a Go duration or plain minutes, whole minutes,
1 min to 24 h; `--until` `HH:MM`; `off` takes neither (in auto mode: until the schedule's next turn, 53.2). `status`
prints on or off, the source and end, why, the schedule, a pause, whether admin rights are needed and the last
steps; `dry-run` prints every planned step and changes nothing. Exit codes: 0 done, 1 Orbithread isn't running or
refused, 2 a bad command line. `Orbit.exe coding-admin …` is the elevated helper (53.4); started by hand it only
accepts the same fixed arguments.

### 53.9 Power meter

Without a plug or a fixed number the source is `computer`: what the computer says it draws, a Mac laptop always
(`ioreg`, `SystemLoad`) and a Windows laptop on battery (`CallNtPowerInformation`), else nothing. `meter.source` in `GET /api/coding`
says which one the watts come from. `tuya-local`: a Tuya-type smart plug read over the home network
with its local protocol (TCP 6668, versions 3.3 and 3.4), no cloud, every 30 s; `deviceId`, `localKey` and `ip`
come from the user. `manual-watts`: a fixed `manualWatts`. The day's kWh is split between the cheap windows (`cheapRatePerUnit`)
and the rest (`ratePerUnit`), kept in `coding-meter.json` (data folder) so a restart doesn't lose it, and shows as
`Status.codingMode.watts`, `costToday` and `currency` ("Coding mode · auto · 96 W · ₹11 today"). The local key is
stored in `config.json` only and never sent back: not in `GET /api/coding`, the log, errors or other devices.

`coding-meter.json` also keeps an hourly history for 31 days: per local hour `kwh`, `cheap` (the hour started in a cheap
window), `onH`/`onKWh` (Coding mode on, a 5-minute test not counted) and `idleH`/`idleKWh` (Coding mode off and nobody
at the PC). `GET /api/coding/meter/history` (this PC's dashboard only) returns `days` (30, oldest first: `day`, `kwh`,
`cost`, `onH`, `onKWh`, `savedKWh`, `savedCost`), `hours` (24: `at` = `2006-01-02T15`, `kwh`, `onH`, `savedKWh`),
`month` (this calendar month: `kwh`, `cost`, `savedKWh`, `savedCost`), `projectedSavedCost` (the month at the last 7
days' pace), `onWatts` (average in Coding mode over the 30 days), `currency`, and the baseline: `baselineWatts`,
`baselineSource` (`set` = `meter.baselineWatts`, `measured` = the average of the idle hours over 14 days, needing 30
minutes of them, or `""` = not enough yet, savings 0) and `idleHours`. The saving is an estimate: per hour,
`onH × baselineWatts − onKWh`, never below 0, priced at the hour's rate.

### 53.10 Clients

- **Dashboard**: Settings → Coding mode (the feature's page): every value above, Reset to defaults, **Test for 5
  minutes**, **Preview changes** (dry run), the last steps (a `needs-admin` one says Orbithread asks once) and Recent
  activity (the log). Home: a status chip ("Coding mode · auto", "· until 09:00", "· paused by Claude Code") whose
  click turns it on or off for 30 min, 1 hour, 2 hours, until 09:00 or until turned off; the built-in shortcut
  `coding` (Home's shortcuts and the island's row run it by that id: off when on, else on with no end); this PC's
  power hogs with Throttle, Kill (hold), Ignore and Always ignore, and Keep · Always keep · Kill now during a
  countdown, Restart it after a kill. Quick search: Turn on / Turn off Coding mode, Coding mode for 2 hours, "coding
  3h" for any time, Coding mode settings. Plain sentences typed in Quick search or spoken (49.11): "coding mode on",
  "coding 2h", "coding until 9", "coding off" ("eco" and "save power" are Orbithread power saver's now, 18). Scene steps and Smart trigger actions with a duration.
- **Tray** (Windows, macOS): "Coding mode" (checked while on; on with no end or off) and "Coding mode for 2 hours",
  shown only while the feature is on.
- **Android**: a Coding mode chip on the PC's page with the same durations and its state under it ("On · auto", "On · until 09:00", "Off · auto" while the schedule may turn it on, "Paused", "Off"), a Quick Settings tile (the main PC, or
  the first that offers it; on with no end or off), the PowerPad widget's fourth button while the PC offers it, and
  "Coding" in the PC card's status line.
- **iPhone**: the device's on/off button and the status line.
- Older clients ignore `codingMode` and show the two action ids as plain buttons or not at all.

## 54. Home: smart devices, cameras and their routines (after v5.2)

Smart lights, plugs, switches and sensors (Tuya / Smart Life), ONVIF/RTSP cameras with live view and recording on
motion, optional upload of the clips to the user's Google Drive, and Smart triggers (26) that use them. Feature
`home` (Settings → Features), **off by default**: nothing runs, no file is opened and no device is contacted until
it is on; every `/api/home*` path answers `403 module off` while it is off. Windows, macOS and Linux; phones use it
through a PC. The PC talks to the devices; a phone gets everything from the PC through the device API (no new
cloud). Agent: `internal/home` (store, manager, devices, cameras, recorder, retention, Drive), `internal/home/tuya`
(local protocol 3.1–3.5, OpenAPI, LAN discovery), `internal/home/onvif` (SOAP, WS-Security, events, WS-Discovery),
`internal/home/rtsp` (own RTSP client), `internal/home/media` (H.264/H.265 parsing, fragmented MP4 writer);
`internal/server/home.go` (routes), `rules_home.go` (routines), `homescreen.go` (screen off while coding). No
third-party module is added; Orbithread doesn't need ffmpeg.

### 54.1 Files and secrets

Everything lives in `<data folder>/Home/`: `home.json` (settings, devices, cameras, scenes; mode 0600),
`secrets.bin` (a JSON map sealed with the OS secret store, as `platform.ProtectSecret`: DPAPI, the Keychain key,
Secret Service) and `clips/<camera id>/<YYYYMMDD-HHMMSS>.mp4` with a `.json` beside each. Secrets never appear in
`home.json`, in an answer or in the log: the Tuya Access Secret (`tuya.secret`), each device's local key
(`dev.<id>.key`), each camera's password (`cam.<id>.pass`), the Google client secret (`drive.secret`) and refresh
token (`drive.token`), each Hue bridge's username (`hue.<bridge id>.user`) and the Home Assistant token
(`ha.token`). Answers say `hasSecret`, `hasKey`, `hasPassword` instead. Stream addresses are saved and sent
without credentials.

| `home.json` key | default | allowed |
|---|---|---|
| `tuya.region` / `tuya.accessId` | "" | `in` (openapi.tuyain.com) · `cn` · `us` · `us-e` · `eu` · `eu-w` · `sg`; Access ID ≤ 64 |
| `devices[]` | [] | ≤ 100 Tuya: `{id, name, category, product, kind, ip, version, cloud, hidden, armed, dps}`; Hue and Home Assistant add `source`, `bridge`, `ref`, `readOnly` (≤ 300 each, 54.8, 54.9) |
| `cameras[]` | [] | ≤ 8: `{id, name, host, device, user, model, main, sub, ptz, snapshot, armed, record, hidden}` |
| `scenes[]` | [] | ≤ 50, each 1–30 steps `{device, set}` |
| `recording.preSec` | 10 | 0–30 |
| `recording.postSec` | 30 | 5–300 |
| `recording.maxSec` | 300 | 30–1800 (a longer motion goes on in a new clip) |
| `recording.keepDays` | 14 | 0–365 (0 = kept) |
| `recording.maxGB` | 20 | 0–2000 (0 = no cap; the oldest clips go first) |
| `recording.folder` | `""` | where clips are saved (`""` = Home's data folder): a full path, made if missing, writable, never inside the notes vault (400). GET `/api/home` (this PC) gives `clipsAt` (the folder in use) and `driveFolder` ("Orbit Cameras" beside the vault when the vault is in a Google Drive for desktop folder: clips there reach Drive with no sign-in). `recording` and `screenOff` in PUT `/api/home/settings` are patches: fields left out keep their saved values |
| `drive.on` / `drive.clientId` | false / "" | the user's own OAuth client (Desktop app) |
| `drive.keepDays` | 30 | 0–3650: clips on Drive older than this are deleted from Drive |
| `screenOff.on` / `camera` / `minutes` | false / "" / 5 | minutes 1–120 |
| `hue[]` | [] | ≤ 4 linked bridges `{id, name, host, model}` (54.8) |
| `homeAssistant.url` | "" | 54.9 |

### 54.2 Smart devices (Tuya)

**Setup.** The user makes a Cloud project at iot.tuya.com (Data Center "India" for accounts made in India), links
the Smart Life app account (Devices → Link App Account) and gives Orbithread the Access ID and Secret. OpenAPI requests
are signed with HMAC-SHA256 (`sign = HEX(HMAC(secret, clientId + token + t + nonce + stringToSign))`, upper case);
the token is fetched with `GET /v1.0/token?grant_type=1` and renewed before it expires or on code 1010/1011.
`POST /api/home/tuya/sync` lists the linked account's devices (`/v1.0/iot-01/associated-users/devices`, paged),
reads each one's thing model (`/v2.0/cloud/thing/{id}/model`: data point numbers, codes, types, ranges) and listens
6 s for LAN broadcasts (UDP 6666 plain, 6667 AES-ECB with the well-known key, 7000 for 3.5) to learn each device's
address and protocol version. Names the user changed and devices added by hand stay. Local keys go to the secrets.

**Control.** Local first: TCP 6668 with the device's local key, protocol 3.1/3.3 (55AA frames, CRC32), 3.4 (session
key negotiation, HMAC-SHA256 frames) or 3.5 (6699 frames, AES-GCM). When the device can't be reached locally (no
address, asleep, behind a gateway) the cloud is used (`/v1.0/iot-03/devices/{id}/status` and `/commands`). A command
`{on, toggle, brightness 0–100, temp 0–100, color {h 0–360, s, v 0–100}, mode, values {code: value}}` is mapped to
the device's own data points by code (`switch_led`, `bright_value_v2`, `temp_value_v2`, `colour_data_v2`, …) with
the ranges from its model (lights: 54.11). States are read every 30 s (local) or 5 min (cloud). Battery sensors are cloud only and
are polled every 20 s only while a sensor is armed or a routine has a `sensor` trigger.

### 54.3 Cameras

**Adding.** `POST /api/home/cameras {host, user, password, name?}`; `host` must be a private or link-local IPv4/IPv6
address (with an optional port; the ONVIF port defaults to 80 and the device service to `/onvif/device_service`).
Orbithread asks for the camera's clock (`GetSystemDateAndTime`, used for the WS-Security PasswordDigest), its services,
profiles, stream and snapshot addresses, then opens both streams over RTSP to learn the real codec and size (ONVIF
answers may be wrong: the CP Plus Ezykam+ says H.264 for its H.265 main stream). The biggest profile is `main`, the
smallest `sub`. **Every address a camera returns is pinned to the host the user typed** (scheme, host and port
replaced), so a camera can't make Orbithread connect anywhere else. `GET /api/home/cameras/discover` sends a WS-Discovery
probe to 239.255.255.250:3702 for 3 s and lists answers from private addresses.

**Streams.** Orbithread's own RTSP client (DESCRIBE, SETUP over TCP interleaved, PLAY; Digest or Basic auth; OPTIONS
keep-alive) depacketises H.264 (RFC 6184) and H.265 (RFC 7798). One connection per stream is shared by every viewer
and the recorder; it closes 10 s after the last one leaves and reconnects with back-off (2 s to 1 min).

**Live view.** `GET /api/home/cameras/{id}/live[?stream=main]` answers `application/x-orbit-video` records (20.6): a
keep-alive first, a config `{codec, w, h, fps: 0, encoder: "camera", hw: false, color: "bt709", camera}` before the
first key frame and whenever the size or codec changes (`codec` the RFC 6381 string, e.g. `avc1.640033`), then
frames (flags bit 0 = key; payload u32 capture ms + one access unit in Annex B with the parameter sets in front of
key frames), a keep-alive every 2 s without frames. The default is the H.264 sub stream when there is one. A slow
viewer skips to the next key frame.

**Motion.** ONVIF PullPoint (`CreatePullPointSubscription`, `PullMessages` with a 10 s wait, renewed while under 20 s
of its 60 s life are left). Topics ending in `MotionAlarm`, `CellMotionDetector/Motion` and similar count; `true`
starts motion, `false` ends it. Motion is watched while a camera is armed, a routine has a `camera_motion` trigger for
it, or it is the screen-off camera.

**Recording.** An armed camera keeps the last `preSec` of its recording stream (`record`: `main`, the default, or
`sub`) in memory; motion starts a clip (fragmented MP4, one fragment per second or so, starting at a key frame) that
goes on until `postSec` after the motion ends, split at `maxSec`. Retention runs every hour: clips older than
`keepDays` go, then the oldest until all clips take at most `maxGB`.

**Snapshot.** `GET .../snapshot` fetches the ONVIF snapshot address with the camera's credentials and passes the JPEG
on; cameras whose snapshot fails (the CP Plus answers 500) need the client to grab a frame from the live view.

### 54.4 Google Drive (optional)

OAuth 2.0 for installed apps with PKCE (S256) and a loopback redirect on 127.0.0.1 (a random port, open for 5
minutes), scope `https://www.googleapis.com/auth/drive.file` only (Orbithread sees only files it made). The user brings
their own OAuth client (Google Cloud console → enable the Drive API → OAuth consent screen → Credentials → OAuth
client ID → Desktop app). The refresh token is sealed in the secrets. Finished clips are uploaded with resumable
uploads (8 MB chunks, resumed after an error) into a folder "Orbit Cameras"; clips on Drive older than
`drive.keepDays` are deleted from Drive. Deleting a clip on the PC leaves the copy on Drive.

### 54.5 Screen off while coding

Off by default. While Coding mode (53) is on and `screenOff.on`: when the chosen camera has seen no motion for
`screenOff.minutes` and nobody has touched the PC for a minute, Orbithread turns the monitors off (`screen_off`); the
camera's next motion turns them back on (`platform.WakeDisplay`: a one-pixel mouse move on Windows, `xset dpms force
on` on X11, `caffeinate -u` on a Mac). Only screens this option turned off are woken.

### 54.6 HTTP

This PC's dashboard only (`localOnly`):

| route | answer |
|---|---|
| `GET /api/home` | the full view: `{on, running, pc, error?, tuya {region, accessId, hasSecret}, devices [Device + {hasKey, state?}], cameras [{id, name, model, host, user, hasPassword, armed, ptz, snapshot, record, hidden, live, main, motion}], scenes, recording, drive {…, hasSecret, signedIn, waiting, uploading?, pending, error?}, screenOff, clips, regions, versions, sensors}` |
| `PUT /api/home/settings` | `{recording?, drive? {on?, clientId?, clientSecret? ("" keeps, "-" deletes), keepDays?}, screenOff?}` → the view; 400 out of range |
| `PUT /api/home/tuya` | `{region, accessId, accessSecret ("" keeps)}`: checked with the cloud first (502 with its message); both empty forgets the project |
| `POST /api/home/tuya/sync` | 54.2 → the view |
| `POST /api/home/devices` | by hand `{id (8–40 letters and digits), name, ip?, version?, localKey? (16), category?}` |
| `PUT` / `DELETE /api/home/devices/{id}` | `{name?, ip?, version?, localKey?, category?, hidden?, armed?, protected?}` (54.13) / removes it, its key and its scene steps |
| `GET /api/home/cameras/discover` | `{cameras: [{host, device, name}]}` |
| `POST /api/home/cameras` | 54.3 → the view; 502 with the reason (wrong password, no ONVIF, no stream) |
| `PUT` / `DELETE /api/home/cameras/{id}` | `{name?, armed?, record?, hidden?, password?}` / removes it and its password (its clips stay) |
| `PUT /api/home/scenes` | `{scenes: [{id?, name, steps: [{device, set}]}]}` |
| `POST /api/home/drive/signin` | `{url, opened}`: the browser opens on the PC; the view's `drive.signedIn` turns true when done |
| `POST /api/home/drive/signout` | forgets the token → the view |
| `GET /api/home/hue/discover[?cloud=1]` | `{bridges: [{id?, host, name?, via: mdns · cloud}]}` (54.8) |
| `POST /api/home/hue` | `{host}` → links the bridge → the view; 409 button not pressed, 502 unreachable |
| `POST /api/home/hue/{id}/sync` · `DELETE /api/home/hue/{id}` | reads its devices again · forgets it → the view |
| `PUT /api/home/ha` | `{url, token}` (54.9) → the view; 400 bad address, 502 refused or unreachable; `url` "" forgets it |
| `POST /api/home/ha/sync` | reads the entities again → the view |

Also for paired devices with the **`home`** permission (`Ask` by default for PCs, as other permissions):

| route | answer |
|---|---|
| `GET /api/home/state` | the view without settings, secrets, camera addresses, data point lists or hidden items; 409 while Home isn't running |
| `POST /api/home/devices/{id}/control` | a command (54.2), plus `confirm?` (54.13) → the device's state; 400 bad values, 404 unknown, 409 protected (54.13), 502 unreachable |
| `POST /api/home/scenes/{id}/run` | `{ok, done, total, message}` |
| `POST /api/home/cameras/{id}/arm` | `{on}` → `{ok, armed}` |
| `GET /api/home/cameras/{id}/live` | 54.3 |
| `GET /api/home/cameras/{id}/snapshot` | `image/jpeg`; 502 when the camera can't |
| `POST /api/home/cameras/{id}/ptz` | `{pan, tilt, zoom}` each −1…1 (continuous move) or `{stop: true}` |
| `GET /api/home/clips[?camera=]` | `{clips: [{id, camera, name, start, seconds, bytes, codec, width, height, live?, uploaded?}]}` newest first, ≤ 500 |
| `GET /api/home/clips/{camera}/{name}[.mp4][?download=1]` | `video/mp4` with ranges |
| `DELETE /api/home/clips/{camera}/{name}` | `{ok}` |

Event `home` `{changed: true}` (at most twice a second) to the local dashboard and peers with `home`: refetch the view.

### 54.7 Routines

Smart triggers (26) gain:

| kind | fields |
|---|---|
| trigger `camera_motion` | `device`: a camera id or "" (any) |
| trigger `sensor` | `device` "" or a sensor; `kind` `motion` · `open` · `closed` · `alarm` · `clear` · "" (any change) |
| trigger `device_state` | `device` "" or a device; `kind` `on` · `off` · "" |
| condition `after_dark` | `from`/`to` `HH:MM`, default 18:30–06:30 |
| condition `nobody_home` / `someone_home` | from the phones' home/away reports (26); with no phone reporting, neither holds |
| condition `coding_on` | Coding mode is on on this PC |
| action `home_device` | `deviceId`, `set` `{on?, toggle?, brightness?, temp?, color?, mode?}` |
| action `home_scene` | `sceneId` (a Home scene) |
| action `camera_arm` / `sensor_arm` | `on`, `deviceId` or "" for every camera / sensor |
| action `wait` | `delaySec` 1–3600; the run's time limit grows by the waits |
| action `notify_phone` | `text` 1–200 characters (`{device}` = the trigger's), `deviceId` optional camera: an alert to every phone, `AlertBody.camera` set so tapping it opens that camera |

Phones edit routines with PUT /api/rules (26.1: scenes, plus home for these kinds, each set to allow). Home actions
fail with "Home is off" while the feature is off. `AlertBody` gains `camera` (a Home camera id on
`deviceId`, the PC); older phones ignore it.

### 54.8 Philips Hue

A Hue bridge's local REST API, version 1 (`internal/home/hue`). **Finding:** `GET /api/home/hue/discover[?cloud=1]`
sends one mDNS question (PTR `_hue._tcp.local`, QU bit) to 224.0.0.251:5353 and reads answers for 3 s (A records,
the TXT `bridgeid`); with `cloud=1` it also asks Signify's discovery service `https://discovery.meethue.com/` (a cloud
call; the dashboard asks only when the user ticks it). Only private and link-local addresses are kept from either
answer; the user may type the address instead. **Linking:** `POST /api/home/hue {host}` reads the bridge's public
`/api/config` (bridge id, name, model), then `POST /api {"devicetype":"orbit#pc"}`: the bridge answers error 101
until its round button has been pressed in the last 30 s (409 "press the round button…"). The username it returns is
sealed as `hue.<bridge id>.user`; the bridge goes to `home.json` `hue[]` `{id, name, host, model}` (≤ 4 bridges).
Every request goes over https to the address the user picked (the bridge signs its own certificate, so it isn't
checked), through a dialer that refuses anything but private and link-local addresses (never the metadata
addresses); redirects are never followed.

**Devices.** Lights (`l<id>`), rooms, zones and light groups (`g<id>`; Entertainment areas are left out) and scenes
(`s<group>/<scene id>`, recycled app scenes left out; a light scene runs on group 0) become devices with `source:
"hue"`, `bridge`, `ref`, id `hue-<last 6 of the bridge id>-<ref>`, kind `light` (`plug` for on/off plug-in units)
or `scene`, category `hue_light` · `hue_group` · `hue_scene`, ≤ 300 per bridge. `POST /api/home/hue/{id}/sync`
reads them again (names changed in Orbithread and hiding stay; gone ones leave, with their scene steps); `DELETE
/api/home/hue/{id}` forgets the bridge, its username and its devices (Orbithread stays listed under the Hue app's
Settings → Apps until removed there). **State:** every 5 s while Home runs, `GET /lights` and `GET /groups` (two
requests per bridge). `bri` 1–254 ↔ brightness 0–100; `ct` in the light's mired range (153–500 by default) ↔ temp
0 (warm)–100 (cool); `hue` 0–65535 / `sat` 0–254 ↔ colour; unreachable lights are offline. **Control:** a command's
on, toggle, brightness, temp and colour become `PUT /lights/<id>/state` or `PUT /groups/<id>/action`; a scene
device takes `{on: true}` only (`PUT /groups/<group>/action {"scene": id}`). `mode` takes `white` or `colour`
(54.11); other modes, values, position, lock and target are refused (400).

### 54.9 Home Assistant

The user's own Home Assistant (`internal/home/ha`), which brings Matter, Zigbee, Z-Wave and every integration the
user already has there. **Orbithread doesn't commission Matter devices itself: add them to Home Assistant.** `PUT
/api/home/ha {url, token ("" keeps the saved one)}`: `url` is `http(s)://host[:port]` without user, path, query or
fragment; plain `http` only for this PC or the home network (a private or loopback address, a name without dots or
ending in `.local`, `.lan`, `.home.arpa`, `.internal`; otherwise 400 "use https://"). It is checked with `GET /api/`
(`Authorization: Bearer <token>`; 502 "refused the access token" on 401/403), the token sealed as `ha.token`, the
address saved as `home.json` `homeAssistant.url`; an empty `url` forgets both and every Home Assistant device.
Connections go through a dialer that refuses link-local, multicast and unspecified addresses after DNS (the metadata
services can't be reached through a name either); redirects are never followed (an answer with one is an error);
https certificates are checked as usual.

**Entities** (`GET /api/states`, on setup, `POST /api/home/ha/sync` and every WebSocket connection) become devices
`{id: "ha-<entity id>", source: "ha", ref: <entity id>, category: <domain>, product: <device_class>}`, ≤ 300 (the
switchable ones first); names changed in Orbithread, hiding and arming stay. Kinds: `light` → light; `switch`,
`input_boolean` → switch (`plug` with device class outlet); `fan` → fan; `climate` → ac; `cover` → cover; `lock` →
lock; `scene`, `script` → scene; `binary_sensor` → sensor (read only); `sensor` → `reading` (read only); any other
domain → `other`, read only (`readOnly: true`) and hidden until the user shows it. Automations, zones, sun, updates,
buttons, inputs and similar aren't devices and are left out. **State:** brightness 0–255 → 0–100 (a fan's
`percentage`), `color_temp_kelvin` in `min/max_color_temp_kelvin` → temp, `hs_color` → colour; climate: `on` unless
`off`, `mode` the HVAC mode, `target` = `temperature`, `current` = `current_temperature`, `text` the HVAC action;
cover: `position` (`current_position`, or 0/100); lock: `locked`; binary sensors with device class motion, occupancy,
presence → `sensor` motion/still, door, window, opening, garage door → open/closed, smoke, moisture, gas, CO,
safety, problem, tamper → alarm/normal (routine `sensor` triggers, 54.7); `sensor` → `text` "12.5 °C"; `unavailable`
→ offline. **Live:** WebSocket `/api/websocket` (`auth_required` → `{"type":"auth","access_token"}` → `auth_ok`;
`{"id":1,"type":"subscribe_events","event_type":"state_changed"}`; a ping every 30 s), reconnected with back-off
(2 s to 1 min) and at once when the address or token change. GET `/api/home` gives `homeAssistant {url, hasToken,
connected, error?, since?}`. **Control** (`POST /api/services/<domain>/<service>` with `entity_id`): light
`turn_on` (`brightness_pct`, `color_temp_kelvin`, `hs_color`) / `turn_off`; switch, input_boolean, fan
`turn_on`/`turn_off` (fan `set_percentage` from brightness, `set_preset_mode` from mode when listed); climate
`turn_off`, `set_hvac_mode` (only a listed mode), `turn_on`, `set_temperature` (`target`); cover
`set_cover_position` (`position` 0–100) or `open_cover`/`close_cover` (`on`); lock `lock`/`unlock` (`locked`);
scene, script `turn_on` (`{on: true}`). Anything else, and every read-only device, is refused (400).

Commands (54.2) gain `position` 0–100, `locked` and `target` (−50…150); routine `home_device` `set` takes them too.

### 54.10 Inverters and UPSes (Tuya)

Tuya categories `ups`, `nbq`, `inv` and `znrb` are kind `inverter` (a home inverter such as Microtek's on the Smart
Life app). Their readouts come from the thing model's data points by code, scaled with the model's `scale`; the
state gains `inverter {mode: mains | battery | bypass, onBattery, battery %, loadW, loadPct, inputV, outputV,
charging, charge}`, each only when found, and `battery` / `power` mirror it. Mode from an enum or text data point
(`work_mode`, `ups_status`, `power_status`, `status`, …: words with "bat", "inverter", "backup", "discharg" mean
battery; "main", "grid", "line", "utility", "ac", "normal" mean mains), else a mains flag (`mains_status`, `ac_input`,
…), else a battery flag (`battery_mode`, …), else the input voltage (≥ 90 V = mains). Battery: `battery_percentage`,
`battery_capacity`, `battery_soc`, `soc`, …; load: `output_power`, `load_power`, … (W) and `load_percentage`,
`load_rate`, …; voltages: `input_voltage`, `ac_input_voltage`, `mains_voltage`, … and `output_voltage`, …; charging:
`charge_state`, `charging`, …. Every data point stays in `values`. A cloud-only inverter (no LAN port seen) is read
from the cloud every 60 s while Home runs, every 15 s while an enabled routine has an `inverter` trigger.

| trigger | fields |
|---|---|
| `inverter` | `device` "" or an inverter; `kind` `on_battery` (a power cut: mains → battery) · `on_mains` (power back) · `battery_below` with `percent` 5–95 (default 30; fires when the level crosses below it) |

GET `/api/home` and `/api/home/state` serve the device with its `inverter` state; phones show the readouts.

### 54.11 Lights: white, colour or both

Many bulbs carry two sets of LEDs and two modes: **white** (the white LEDs; brightness and warmth) and **colour**
(the colour LEDs; hue, saturation and brightness). Others have only one. A light's state (GET `/api/home`,
`/api/home/state`, the answer to `…/control`) gains `light {dim?, white?, temp?, colour?, kelvinMin?, kelvinMax?}`
(absent for anything that isn't a light; each member only when true or known): `white` it has a white mode, `temp`
its warmth can be set, `colour` it has a colour mode, `kelvinMin`/`kelvinMax` its white range when the light says.
`mode` is then `white` or `colour` for the mode it is in (a light with one mode always says that one), or the
device's own word for others (Tuya `scene`, `music`). `brightness` is the brightness of the LEDs that are lit: in
colour mode the colour's `v`. Fields are only added; older phones ignore `light`.

- **Tuya:** from the thing model. Colour with `colour_data_v2` / `colour_data`, white with `bright_value(_v2)` or
  `temp_value(_v2)`, warmth with `temp_value(_v2)`; when `work_mode` lists its values, a mode missing there is
  missing. A light added by hand (no model) gets the standard light data points it reports: 20 `switch_led`, 21
  `work_mode`, 22 `bright_value_v2` (10–1000), 23 `temp_value_v2` (0–1000), 24 `colour_data_v2`, or the older 1–5
  (`bright_value` 25–255, `temp_value` 0–255, `colour_data`). Colour is read as the cloud sends it (JSON `{h, s, v}`,
  `s`/`v` 0–1000, or 0–255 for `colour_data`) or as the bulb does on the home network (hex `hhhhssssvvvv`, or
  `rrggbb0hhhssvv` for `colour_data`), and is sent on the home network as hex unless the bulb itself reported JSON.
- **Hue:** `ct` in the light's state or capabilities → white with warmth; `hue`/`xy` → colour; a dimmable light
  without either → white. `colormode` `ct` → white, `hs`/`xy` → colour. Kelvin from the mired range. Rooms and
  zones the same from their last action.
- **Home Assistant:** `supported_color_modes`: `hs`, `xy`, `rgb`, `rgbw`, `rgbww` → colour; `color_temp` → white
  with warmth (kelvin range from `min/max_color_temp_kelvin`); `white` or `brightness` → white. `color_mode`
  `color_temp`, `white`, `brightness` → white, a colour one → colour.

**Commands.** `mode: "white" | "colour"` puts a light in that mode (Tuya `work_mode`; Hue and Home Assistant have no
mode to set, so white sends the current warmth as `ct` / `color_temp_kelvin`, or `white` for a Home Assistant white
channel, and colour the current colour); a mode the light lacks is refused (400). `temp` puts it in white mode and
`color` in colour mode (both at once, or either with the other mode, is refused). `brightness` alone goes to the
mode the light is in: on Tuya `bright_value(_v2)` in white mode and the `v` of `colour_data(_v2)` (keeping its hue
and saturation) in colour mode; with `color`, it is that colour's `v`.

The dashboard shows a light with both a White / Colour switch (`aria-pressed`), White with brightness and a
warm-to-cool warmth slider, Colour with the colour and brightness; a white-only light never shows a colour, a
colour-only one never a warmth. Its line says the mode: "On · 70% · warm white", "On · 45% · colour".

### 54.13 Protected devices

A device can be **protected** (config `devices[].protected`, default false; set with `PUT /api/home/devices/{id}
{"protected": bool}` from this PC's dashboard, for Tuya, Hue and Home Assistant devices alike, and kept over a
sync). Every client sees the flag in the device (`GET /api/home`, `/api/home/state`). It is a warning, not a block:

- A `…/control` command that would turn it off — `on: false`, `toggle` while it is on, or an on/off data point
  (`switch_led`, `switch_1`, `switch`, `switch_fan`, `switch_on`, `1`) set to `false` — without `"confirm": true` is
  refused with **409** `{"error": "<name> is protected. Turning it off needs the user's confirmation: ask them, then
  send the command again with \"confirm\": true.", "protected": true, "device": "<id>", "name": "<name>"}`.
  Nothing is sent to the device. Turning it on and other changes never ask.
- With `"confirm": true` the command runs as usual, and the agent logs that a protected device was turned off and by
  which peer (no other details).
- Clients ask first: the dashboard shows "<name> is protected. Turn it off anyway?" with *Turn off* / *Cancel* in
  place of the switch; the Android Home screen shows the same as a dialog; the launcher deck says "<name> is
  protected. Tap again to turn it off anyway." and sends `confirm` on a second tap within 8 s. A client that
  didn't know (the flag changed meanwhile) gets the 409 and asks then. An agent or script calling the API gets the
  409 text, which says to ask the user and send `confirm` only once they agree.
- Routines (54.7) and scenes the user made run without asking: the user chose those steps when setting them up.

## 55. (removed) Control screen

Removed in 5.1.8. The control screen (the dashboard's control page full screen on a second display, with its layout,
agents, alerts and desk clock) is gone with its code: `GET|PUT|POST /api/app/control`, `GET|POST
/api/app/control/window`, the `#control=1` page and the config's `controlScreen` are no more. An older config's
`controlScreen` (its `enabled`, which opened it at Orbithread's start, included) is ignored and goes with the next save, so
it never opens again; a settings file's `control.*` keys are skipped as removed.

## 56. The deck link: Orbithread Launcher reads its deck from the Orbithread app (after v5.2, Android)

Orbithread Launcher (`android/launcher`, `dev.orbit.launcher`) is a second Android app: a home screen whose second page
is a deck of Orbithread controls. It has no network permission and stores nothing about a PC. Everything on its deck
comes from the Orbithread app on the same phone, and every press goes back to the Orbithread app, which talks to the PCs as
it always does. This section is that on-device link. Nothing in it goes over a network.

### 56.1 The door

The Orbithread app has a content provider, `dev.orbit.app.deck.DeckProvider`, authority `dev.orbit.deck`. It is exported
and guarded twice:

- by the permission `dev.orbit.permission.DECK`, `protectionLevel="signature"`. Both apps declare it with the same
  definition, so the order they are installed in does not matter, and Android gives it only to an app signed with
  the same key as the app that defined it;
- by a check in the provider on every call: `PackageManager.checkSignatures(own uid, calling uid)` must be
  `SIGNATURE_MATCH` (the Orbithread app itself is let through). A call from anything else throws `SecurityException`.

The provider serves no rows: `query`, `insert`, `update`, `delete` and `getType` do nothing. It answers
`ContentResolver.call` only. Each call carries and returns one JSON string in the bundle key `json`.

| Method | In | Out | Does |
|---|---|---|---|
| `state` | – | snapshot | the deck as it is now |
| `run` | action | result | one press |
| `watch` | – | – | "a deck is on screen": the Orbithread app keeps the snapshot live for 90 s; the launcher renews every 40 s |
| `unwatch` | – | – | the deck left the screen: live updates stop |
| `bands` | – | 32 hex characters, or empty | the sound levels of the first player right now (56.6) |

While watched, the Orbithread app calls `notifyChange` on `content://dev.orbit.deck/state` whenever the snapshot differs
from the last one it announced, and the launcher reads `state` again. The launcher holds an unstable provider client
while it is on screen, so Android does not freeze the Orbithread app's process under it, and lets go when it leaves. A
watch that is not renewed ends by itself: a launcher that died costs the Orbithread app nothing after 90 s.

### 56.2 Versions

Every snapshot, action and result has `v` (now `1`). A side reads what is written at `1..its own version` and
ignores fields it doesn't know. The launcher shows "Update Orbithread Launcher" for a newer snapshot and "Update Orbithread"
when the provider is missing or answers nothing; the provider refuses an action written at a version it doesn't
know. A change that old readers can ignore adds a field; anything else raises `v`.

### 56.3 The snapshot

```json
{ "v": 1, "state": "ok", "message": "", "locked": false,
  "devices": { "online": 3, "total": 4, "names": ["Desk PC", "Laptop"] },
  "shortcuts": [ { "id": "9f2c…", "title": "Lock", "subtitle": "Laptop", "icon": "ic_lock",
                   "destructive": false, "hold": false, "undoable": false, "available": true, "needsOrbit": false } ],
  "media": [ { "id": "…", "device": "Desk PC", "kind": "pc", "title": "…", "artist": "…", "app": "…", "playing": true,
               "positionMs": 128000, "durationMs": 243000, "at": 1790000000000, "canPrev": true, "canNext": true,
               "art": "data:image/jpeg;base64,…" } ],
  "volumes": [ { "id": "…", "device": "Desk PC", "level": 42, "muted": false } ],
  "home": { "pc": "Desk PC", "devices": [ { "id": "…", "name": "Desk lamp", "kind": "light", "line": "On · 60%",
            "online": true, "on": true, "brightness": 60 } ], "scenes": [ { "id": "…", "name": "Movie night" } ],
            "message": null },
  "agents": [ { "id": "…", "agent": "Claude Code", "pc": "Desk PC", "title": "Deploy?", "body": "",
                "options": ["Yes", "No"], "allowText": false, "urgent": false, "expiresAt": 1790000000000 } ],
  "agentsWaiting": 1, "accentDark": null, "accentLight": null,
  "glance": { "online": 3, "total": 4, "lowestName": "Buds", "lowestLevel": 12, "needs": 2, "unread": 5 },
  "reports": [ { "id": "…", "agent": "Codex", "pc": "Desk PC", "title": "Tests pass", "level": "success" } ],
  "reportsUnread": 1, "working": ["Desk PC"],
  "needs": [ { "kind": "battery", "text": "Buds is at 12%" } ],
  "limits": [ { "agent": "claude", "name": "Claude Code", "at": 1790000000,
                "windows": [ { "id": "5h", "label": "5 hours", "used": 62, "resetsAt": 1790007800 } ] } ],
  "agentsWorking": 2 }
```

After v5.2 the snapshot also carries what the launcher's home and glance page show (added fields, so `v` stays 1: an
older launcher ignores them, an older Orbithread leaves them out): `glance` is Orbithread Home's "At a glance" (devices online
of total without accessories or this phone, the lowest battery, what needs the user, unread agent messages);
`reports` the agents' unread reports, newest first (at most 3; none while `locked`, `reportsUnread` still counts
them; a report's handle opens it in Orbithread through the same `dev.orbit.deck.FINISH`); `working` the online PCs in
Coding mode; `needs` the rest of Orbithread Home's "Needs you" in its own words (`pending`, `left`, `battery`; at most 4).

For the launcher's sideways deck it carries two more, added the same way: `limits`, how much of each coding agent's
usage limits is used, and `agentsWorking`, the agent sessions at work over all PCs (at most 99). Both come from
`GET /api/deck`, which the Orbithread app asks every online PC for about every 15 s, only while a deck is on screen and
the Agents feature is on; a PC that answers 404 has none. An account's limits are the same on every PC, so for each
agent the entry with the newest `at` counts. The Orbithread app checks and cuts what a PC says: at most 4 agents with 4
windows each, ids of at most 16 characters of `a-z 0-9 _ -`, names 24 and labels 20 characters, `used` 0..100. Times are epoch seconds,
`resetsAt` 0 when unknown; a window whose reset has passed is dropped, by the launcher too. They are numbers about
an account and not what an agent does, so they stay while `locked`.

`state` is `ok`, or why there is no deck: `unpaired` (no PC paired), `off` (Orbithread is switched off, section 49) or
`unreachable`; `message` then says it in one sentence. Shortcuts are the Quick pins followed by the PCs' multi-step
shortcuts that are not pinned. `home` is the Home of section 54 cut to what a deck switches (lights, plugs, switches,
fans, scenes). The lists are capped (12 shortcuts, 4 players, 4 volumes, 24 Home devices, 12 Home scenes, 6
questions with 6 options each, 8 names) and texts are cut (titles 80 characters, bodies 400, art 36 000), so a
snapshot stays far below what one Binder transaction carries.

**What never crosses.** A snapshot holds names, states and handles. It holds no pairing token, no host name, no
address, no port, no certificate pin and no device or scene id. Every `id` is a handle: the first 16 hex characters
of SHA-256 over the kind and the real id. A handle means something only to the Orbithread app, and only for what the
current state still offers. `DeckTest.nothingThatReachesAPcCrossesTheBoundary` builds a snapshot from a state full
of such values and fails if any of them appears in the JSON.

### 56.4 Actions and results

```json
{ "v": 1, "type": "quick", "id": "9f2c…", "arg": "", "value": null, "on": null, "ids": [] }
{ "v": 1, "ok": true, "message": "Laptop is locked", "needsOrbit": false, "undo": [], "undoMs": 0 }
```

| `type` | Fields | Does |
|---|---|---|
| `quick` | `id` | runs that shortcut, as the Quick widget would |
| `undo` | `ids` | cancels the delayed shutdown or restart a result offered |
| `media` | `id`, `arg` = `play_pause` \| `next` \| `previous` | that player's transport |
| `volume` | `id`, `value` 0..100 | that PC's volume |
| `home_device` | `id`, `on` and / or `value` 1..100 | switches or dims a Home device |
| `home_scene` | `id` | runs a Home scene |
| `agent_answer` | `id`, `value` = the option's index | answers a question with one of its options |
| `agent_dismiss` | `id` | removes the question from this phone |
| `refresh` | – | asks the PCs again now |

The provider accepts only a known type, a readable version, ids that have the shape of a handle, `arg` of at most 64
characters and `value` in 0..100; a `run` body over 2 000 characters is refused. It then looks each handle up among
what it would put in a snapshot now. A handle that is not there does nothing ("This shortcut is gone."). So a
launcher can press only what it was shown, and cannot name a device, an action or a path of its own.

A result with `undo` handles means a shutdown or restart was sent with the usual delay (section 16); `undo` with
those handles within `undoMs` cancels it. `needsOrbit: true` means nothing was done and the Orbithread app must finish
the press in its own window: the launcher starts the activity for the action `dev.orbit.deck.FINISH` in package
`dev.orbit` with the handle in the extra `id`. That activity (`DeckFinishActivity`) is guarded by the same signature
permission, resolves the handle and hands over to the screen that already handles it: the Quick confirmation
(`QuickActivity`, with its app lock check and its "which device" and hold steps) for a shortcut, the question's own
page for an agent's question.

### 56.5 Orbithread off, the app lock, hold and Undo

- **Orbithread off** (section 49): the snapshot is `state: "off"` with no lists, every `run` answers "Orbithread is off", and
  `watch` starts nothing. `DeckProvider` is in the list `OrbitOffDriftTest` checks.
- **App lock**: a launcher cannot tell whether Orbithread was unlocked lately, so with the lock on the snapshot has
  `locked: true`, lists no questions (only `agentsWaiting`) and no Home, and their actions answer `needsOrbit`. A
  shortcut the lock covers ("Also for power actions") is marked `needsOrbit` and is finished in Orbithread after the
  unlock. Media and volume stay, as on the Quick widget and the media notification.
- **Hold**: a shortcut that is destructive and cannot be undone (sign out, hibernate, a destructive multi-step
  shortcut) has `hold: true`. The launcher runs it only after a 600 ms hold; a tap says "Hold to run".
- **Undo**: shutdown and restart are `undoable`: sent with the delay, and the key offers Undo for `undoMs`.
- Shortcuts that need a choice or a typed value have `needsOrbit: true` from the start.

### 56.6 Sound levels for the equalizer

`bands` answers one frame: 16 bands from low to high, one byte each, as 32 lowercase hex characters. Levels only,
never sound. The launcher asks about eleven times a second while its sideways deck is on screen and something plays.
The first call makes the Orbithread app open `GET /api/deck/bands` on the PC of the first player, if that is a PC that
plays and says it can (`bands` in its `GET /api/deck`); every call keeps the stream open, and 3 s without one closes
it. A stream that fails is tried again after 3 s, one the PC refuses with 404 or 503 after a minute. The answer is
empty while there is no frame younger than 500 ms, and always while Orbithread is off; the launcher then draws an
animation of its own.

## 57. Commands saved on a PC, run from a phone (after v5.2)

Agents on another paired PC can start the ones marked for them (64).

A person saves commands on the PC's own dashboard (Settings → Commands); a paired phone they allowed starts one by its
id. Not the same as section 28.1: those are `config.json`'s `commands`, programs with arguments behind shortcuts.
Package `internal/runcmd` (how a shell is started, the output, the runs), routes in `runcommands.go`, config key
`runCommands` `{on, warned, list}`.

### 57.1 Rules

- **A command is only ever defined on the PC, in its own window.** No device token, paired PC, agent token, MCP tool,
  hook or web page can create, read, change, order or delete one, or switch the feature on. The list isn't synced.
- **A phone sends an id and nothing else.** The body, query and headers of a start are not read. A command has no
  parameters; there is no way to pass one.
- **Three things are off until the person turns them on:** the feature `commands` (Settings → Features; the first time
  it is turned on the dashboard says what it means), the phone's `run_saved` permission (19.5, deny by default), and
  the command's own *Phones can run this*.
- `run_saved` = `ask`: the PC asks on its screen before each run, naming the command. After a yes everything is checked
  again: the permission, Orbithread paused, the feature, the command.
- **A phone never gets a command's text, shell or folder**, not in the list, a refusal or an error. What a command
  *prints* goes to the phone that started it, and a command can print parts of itself (`set -x`, a PowerShell error).
- *Test run* at the PC works with the feature off too.
- The PC logs who started which command (name and id), how it ended and how long it took. Never its text or output.
- Orbithread paused or off refuses a start (503). Turning the feature off stops every run; denying or
  unpairing a phone stops its runs; deleting a command, or taking it from the phones, stops that command's.

### 57.2 This PC's dashboard (loopback with the window's session; everyone else 401 or 403)

| Route | Does |
|---|---|
| `GET /api/savedcommands` | `{on, warned, commands[], shells[], os, maxText, maxName, maxCount, maxTimeout, allowed[], asking[]}`; `allowed` and `asking` are the names of the phones with `run_saved` allow and ask, `allowedPCs` and `askingPCs` those of the PCs with `agent_jobs` (64) |
| `GET /api/savedcommands/shells` | `{shells[], distros[{name, default}]}`: asks `wsl.exe` which distributions there are |
| `PUT /api/savedcommands/on` `{on, understood}` | the feature's switch; 409 the first time without `understood` |
| `POST /api/savedcommands` | adds one (`at`: its place) → the list |
| `PUT` / `DELETE /api/savedcommands/{id}` | changes or deletes one → the list |
| `PUT /api/savedcommands/order` `{ids}` | their order |
| `POST /api/savedcommands/{id}/run` | *Test run* → a run |
| `GET /api/savedcommands/runs/{run}`, `POST …/stop` | a run with its output; stops it |

A command: `{id, name (≤ 40 characters), icon, text (≤ 8000 bytes), shell, distro, dir, timeoutSec, phones, oneTap,
several, agents, pull}`; at most 40. `phones`, `oneTap`, `several`, `agents` and `pull` are off in a new one. `agents` (64) and
`pull` need a `dir` that isn't the home folder. `pull`: `git pull --ff-only` runs in `dir` first, whoever starts the
command, and the command only if that worked; one output, one time limit and one Stop for both.

### 57.3 Paired phones (feature on, `run_saved` not deny; a PC gets 403)

| Route | Answer |
|---|---|
| `GET /api/run/commands` | `{commands: [{id, name, icon, oneTap, running, last: {id, state, exit, ms, startedAt, mine}}], ask}`: only those marked for phones |
| `POST /api/run/commands/{id}` | a run. 404: not there, or not for phones (they look the same); 409: already running; 429: too many running; 403: not allowed, or the person at the PC said no |
| `GET /api/run/runs/{run}` | the run with its output so far: only for the phone that started it, else 404 |
| `POST /api/run/runs/{run}/stop` | stops it: the phone that started it, or one whose `run_saved` is allow |

A run: `{id, command, name, state, exit, startedAt, ms, by, output, cut, error}`, `state` = `running`, `done` (exit 0),
`failed`, `timeout` or `stopped`.

### 57.4 How one runs

As the signed-in user, never elevated, without a window, standard input empty. The text is one argument, never put
inside another string:

| `shell` | Started as |
|---|---|
| `powershell`, `pwsh` | `-NoLogo -NoProfile -NonInteractive -Command <text>` |
| `cmd` | the command line `cmd.exe /d /s /c "<text>"`; one line only |
| `wsl` | `wsl.exe [-d <distro>] --cd <folder or ~> --exec /bin/bash -lc <text>` |
| `sh` (Linux, macOS) | `sh -c <text>` |

- Output: standard output and error together, at most 64 KB (`cut` = there was more), terminal codes removed;
  a command marked for agents also keeps the last 32 KB of a longer output. The last
  5 runs of each command are kept in memory only, until Orbithread quits.
- One run of a command at a time unless it allows several; at most 4 saved commands run at once on a PC.
- Time limit 60 s unless set, at most 1 hour. At the limit, and on Stop, the command is ended with everything it
  started: a job object on Windows, a process group elsewhere.
- **What can outlive that.** On Linux, macOS and in WSL, a process that leaves its session or group (`setsid`, a
  daemon); with WSL Orbithread ends `wsl.exe`, and Linux ends what is attached to it. What a command left in the background
  when it *ended by itself* stays, as after a terminal. A command still running when Orbithread quits keeps running, with
  no time limit any more.
- While a phone's command runs, the PC's island shows "Running <name>" "for <phone>" with **Stop**.

### 57.5 On the phone

- Home's **Commands** block shows each PC's commands with how the last run ended, and only when a PC offers some. A
  layout stored before this has it after Shortcuts. A run opens in a sheet with its output and Stop.
- A command needs a hold unless the PC marked it *Safe to run with one tap*. The app lock's "Also for power actions & screen
  control" covers commands.
- Shortcut id `cmd:<command id>:<PC id>`, for Home, widgets, tiles and app shortcuts. Between starts the phone keeps
  each PC's ids, names, icons and one-tap marks, outside backups; no results and no output.
- The deck link (56) adds two optional fields to a shortcut: `run` (a run's state) and `exit`. The launcher never gets
  output or a PC's command id; a press on one that runs opens it in Orbithread.

Not in this version: the iPhone app, parameters, and a saved command as a step of a routine.

## 58. (removed) The music screen and the desktop clock

Removed in 5.1.8. The music screen (a visualizer, what's playing and a mood theme on the control screen while music
played) and the desktop clock (the control screen's page on the desktop behind the windows) are gone with their code:
`GET|PUT /api/app/music`, `GET /api/app/music/stream`, `GET|PUT /api/app/deskclock`, the feature id `music` and the
config's `music` and `deskClock` are no more. An older config's `music` and `deskClock` (their `enabled` included) are
ignored and go with the next save, and `music` in `featuresOff` is dropped, so both stay off; a settings file's
`music.*`, `deskClock.*` and `features.music` keys are skipped as removed. The sound analysis that remains feeds only
the deck's bars (60.1, `GET /api/deck/bands`).

## 59. The settings file (5.2)

This PC's settings as one JSON document: to keep, to edit, or to have an AI agent write (Go: `server/settingsfile.go`,
the list of settings in `settingskeys.go`). All three are local only (the signed-in dashboard on this PC):

- `GET /api/settings/file` → `{"orbit":"settings","version":1,"settings":{"island.media":true,"theme.mode":"dark",…}}`.
- `PUT /api/settings/file` with that document, whole or in part (≤ 256 KB; a key that isn't there stays as it is;
  `{"island":{"media":true}}` is the same as `{"island.media":true}`) →
  `{"ok":true,"changes":[{"key","from","to"}],"skipped":[{"key","why"}]}`. `?dryRun=1` says the same and applies
  nothing. A setting that moves another one with it (the island's line and its edge) lists both.
- `GET /api/settings/prompt` → `{"prompt":"…"}`: the text to paste to an AI agent: ask the person first, then give back
  one such file; every key with what it takes, what it does and, unless the person wrote it, its value now.

**One wrong value and nothing is applied**: 400 `{"error"}`. Every change goes through the handler of the setting's own
page (`PUT /api/config`, `/api/voice`, `/api/agent/settings`, …), first on a copy of the settings, then for real: the same
checks, the same effects.

**Never in the file, in either direction**: tokens, keys and ids, paired devices and their permissions, the home network,
Bluetooth and pairing, `lan.full`, what lets another device see or control this PC (`shareMouse.accept`,
`features.screen`, `features.remote`, `features.sharemouse`), the app lock, agents on other machines and the agent link, commands and anything else
that runs a program, screen administrator, the update source, paths (WSL, adb, folders), and the home's and cameras'
credentials. Those keys, unknown ones, and what this PC can't do (a shortcut another system has) are in `skipped` with the
reason; they are never an error.

A setting without a row in the dashboard keeps its key, its API and its effect; this file is where it is changed.

## 60. The deck from a PC, a status line, and the dashboard's last pieces (after v5.2)

Go: `server/deck.go`, `server/deck_codex.go`, `server/deckbands.go`, `cmd/orbit/statusline.go`, `server/filesfolder.go`.

### 60.1 The deck

What a phone's launcher shows of a PC, and the dashboard's AI agents page: how much of the agents' usage limits is gone,
how many agent sessions work now, and the sound as 16 bars.

```
GET /api/deck →
{"limits":[{"agent":"claude","name":"Claude Code","at":1797300000,
            "windows":[{"id":"5h","label":"5 hours","used":62,"resetsAt":1797307800},{"id":"week","label":"Week","used":81,"resetsAt":1797700000}]},
           {"agent":"codex","name":"Codex","at":1797300000,"windows":[{"id":"primary","label":"Month","used":10,"resetsAt":1797368896}]}],
 "working":2,"bands":true}
```

- Permission **notify**: the numbers belong to the agents' notifications. "Ask" counts as no (403) and never brings up a
  question, for a launcher polls on its own. The signed-in dashboard on this PC may read it too. An older PC answers 404.
- `used` is a whole number 0 to 100; `at` and `resetsAt` are epoch seconds. A window whose `resetsAt` has passed is left
  out, and so is an agent with no window; `limits` is `[]` when nothing is known.
- **claude**: `claude -p "/usage" --output-format json --safe-mode --no-session-persistence`, a command of Claude Code itself (no
  model, no cost), at most every 5 minutes and only while somebody asks for the deck. Once for each account: each
  `~/.claude-<name>` with a `.claude.json`, `CLAUDE_CONFIG_DIR` and `~/.claude` (windows that end together are one account). One account is `claude`; with several each is
  `claude-<name>`, "Claude <name>". A model's own weekly limit shows once it is used. The dashboard's first request waits up
  to 8 s for it. Without any answer, what Claude Code hands its status line (60.2). Within a window only a higher share of
  that counts: an idle session repeats old numbers.
- **codex**: the newest `rate_limits` of the account in the last 1 MB of the newest six files in
  `<CODEX_HOME or ~/.codex>/sessions/YYYY/MM/DD/*.jsonl` and `archived_sessions/*.jsonl` (`primary`, `secondary`), looked at every 30 s at most; the label
  is made of `window_minutes`. A Codex in WSL writes in its own home: an Orbithread on Windows doesn't see it.
- Orbithread reads no credentials and calls nobody's API for either. Claude Code asks Anthropic for its own account.
- `working`: the sessions on this PC the agents' hooks (42) say are working, each until 30 min without a word. When no
  hook session is known: the processes named as in Coding mode's `agents.processNames`, a child of one not counted (Windows
  only; these may be waiting for the user). Agents on other machines (46) don't count. Feature `agents` off: `[]` and 0.
- `bands`: `GET /api/deck/bands` works now for the device that asks.

`GET /api/deck/bands` (permission **media**, "ask" as above) → `text/event-stream`, at most 15 events a second:
`data: <32 lowercase hex digits>`, 16 bands, one byte each, low to high. Nothing plays or silence: no events, a comment
`: hb` every 8 s. Only these numbers leave the PC, never audio. 404 when the PC can't hear itself (also macOS, which would
ask for the screen recording permission first), 503 in Orbithread power saver, 429 past 4 streams or 2 of one device. The
stream ends when power saver comes on, Orbithread is paused, the device is unpaired or any of its permissions change: connect
again and see. One loopback, running while something plays and somebody reads this.

### 60.2 `orbit statusline`

Claude Code gives its `statusLine` command a JSON object on stdin. `orbit statusline` takes `rate_limits.five_hour` and
`rate_limits.seven_day` (`used_percentage`, `resets_at`; either may be absent), prints `5h 62% · week 81%`, sends those
numbers to the Orbithread on this PC and always exits 0, within 3 s whatever happens. It uses the agents' existing connection (40)
and never asks for one: without hooks or the MCP server connected it only prints. `Orbit.exe` run from a WSL shell
reaches the Orbithread on Windows.

`POST /api/x/v1/agent/limits` (the connected agent of this PC; not agents on other machines)
`{"windows":{"five_hour":{"used":61.6,"resetsAt":1797307800},"seven_day":{…}}}` → `{"ok":true}`. A window that is over,
resets later than it can (6 h, 8 days) or isn't a share is ignored.

```
orbit statusline install   [--write] [--exe PATH] [--settings FILE]
orbit statusline uninstall [--write] [--settings FILE]
```

Without `--write` it only prints. It changes `statusLine` in `~/.claude/settings.json` and nothing else, keeping the file
before as a backup. A status line that isn't Orbithread's is never replaced (exit 1) nor taken out. Under WSL `--settings` must
say which Claude Code is meant.

### 60.3 `lan.full` and open Wi-Fi

The home network's full access (20.1a) doesn't apply while this PC is on a Wi-Fi its system says is unencrypted, though
the user confirmed that network: the connection works, and "ask" asks. A cable is never held back. Not known: as before.

- **Windows**: `wlanapi`'s `bSecurityEnabled` of the current connection, where the SSID comes from too.
- **Linux**: the flags of NetworkManager's active access point, else `nmcli`'s SECURITY; up to 15 s old. Without
  NetworkManager: not known.
- **macOS**: `ipconfig getsummary`'s Security line; without it CoreWLAN, only where the SSID is readable already. No
  permission is asked for.

WEP counts as encrypted, and so does enhanced open (OWE).

### 60.4 Where files are saved

`GET /api/files/folder` (local) → `{"folder","defaultFolder"}`; `PUT` `{"folder"}` → the same. One folder for what other
devices send: files, photos and screenshots. `""` (or the default's own path) is the default: `Downloads\Orbit`, and
`Pictures\Orbit Screenshots` for screenshots. The path must be a full one on this PC's own disk, as in
`PUT /api/phone/screenshots` (29.3), else 400; it is made on first use, and while it can't be (a drive that is gone) files go
to the default. A screenshots folder set earlier through 29.3 keeps working until a folder is set here. Not in the
settings file (59).

### 60.5 (removed) The control screen behind the windows

Removed in 5.1.8 with the control screen (55).

## 61. Heavy work on another paired PC (off by default)

A slow PC or laptop can hand its heavy work to a stronger one of the same person: reading a dictation, reading a meeting
or a recording a phone sent, Claude's prompts, and agents' jobs (64). The PC that asks is "this PC" below, the other the helper. Code: `internal/server/work*.go`.

### 61.1 Rules

- **Paired PCs only, over the home network or Tailscale only.** The home network is TLS 1.3 with both ends pinned (20);
  Tailscale is WireGuard with the node checked. A phone, Bluetooth, the loopback address and every other address get 403.
- **This PC sends to the helper's own address and nowhere else**: the one discovery found for that very PC on a trusted
  network, or a tailnet address whose node is the one it was paired on. A name, an internet address, another private
  address or a redirect is refused before a connection is opened.
- **Through Tailscale's relays too.** Tailscale goes straight to the helper when it can and through a relay (DERP) when
  it can't, encrypted end to end either way: a relay can't read what it carries. It is only slower, so Automatic counts
  the time sound takes through one, a reading may take that much longer before it's done elsewhere, and Settings say it
  (`relay`).
- **The helper must allow it**: `heavy_work` (19.5), deny for every device until the person at the helper changes it.
- **The helper keeps nothing.** Sound is in memory only and wiped when its job ends or fails. A Claude job has a folder
  of its own, deleted when the job ends, and at the next start after a crash; Claude Code keeps no transcript there.
  Neither sound nor text is logged. What is kept is how fast each speech model reads (`work.json`).
- **Nothing said is lost.** This PC keeps the sound until the words are back. A helper that is off, slow, refuses or is
  lost midway is passed over: the next one, and in the end this PC, does the work. The device is the same for a whole
  stretch, so it never changes in the middle of a sentence. The recording of a meeting never leaves this PC as a file; the
  helper gets the stretches in which someone speaks.
- **Claude's text still goes to Anthropic**, from the helper's Claude Code and under the account signed in there, as it
  does from this PC. *Keep Claude out* (`noClaude`) stops all of it: cleanup, answers, notes and questions, on this PC and for
  other devices.

### 61.2 Settings

Settings → *Processing device*: one choice for all heavy work; between two Windows PCs also on the other PC's page (65).
Config `voice.work` = `{device, dictation, meetings, prompts, jobs, phoneMeetings, order, out, noClaude, version}`:

- `device`, the Processing device: `""` (this computer, the default), `"auto"` or the id of a paired PC, laptop or server.
- Each kind's own choice (*Advanced*): `""` the same as the Processing device (the default), `"here"` this computer, `"auto"`
  or an id. `jobs` are agents' jobs started without a device (64); `phoneMeetings` are recordings a phone sends this computer.
- `version` is 1. A config without it is from before the Processing device, when a kind's `""` meant this computer. It is
  changed once: the same choice for dictation, meetings and prompts becomes `device`; different ones stay as they are,
  and `phoneMeetings` gets the choice of `meetings`, which it followed.

`GET /api/work/local` (this PC's dashboard) → `{device, kinds: [{id, where, effective, last?}], devices: [{id, name, kind, os?,
known, can[], why?, via?, relay?, rtt?, offer?, resting?, out?}], here, name, auto, noClaude}`; `where` is the kind's own choice,
`effective` where it runs (`""` this computer, `"auto"` or an id); `last` is where a kind's last job ran and, when it ran
here although a device was chosen, why. `relay`: Tailscale went through a relay to it when it was last asked. `PUT` `{device?, where?: {kind: …}, order?, out?, noClaude?}` → the same; 400 with
the reason for a device that isn't paired or can't do it now. Between two Windows PCs, 403 with the permission it needs (65).

### 61.3 Automatic

The helpers are asked what they offer every 30 s while a kind may run elsewhere. They're ranked by how long the job would
take there now: the measured time the speech model takes for 10 s of sound (measured once with made-up sound, then from
real jobs), divided by the processor's free share, more with other jobs running, little free memory or no charger, plus
the way there: the time there and back, and for sound through a relay 1.25 s for each 10 s (256 KB/s). Below 1 GB of free memory, or below 25 % battery without a charger, a device isn't used. The graphics card
doesn't count: the models run on the processor. Devices put in order by hand come first; ones left out aren't used.

| Kind | Leaves this PC when |
|---|---|
| Dictation | only the light model is here, or the chosen one needs more than 1.5 s for 10 s of sound and a helper is quicker, or this PC is short of battery or memory |
| Meetings | only the light model is here, a helper is quicker, or this PC runs on battery. Moves between helpers only for one more than twice as quick, or put first by hand |
| Prompts | Claude Code isn't here, this PC runs on battery, its processor is over 85 % busy, or less than 1 GB is free |
| Phone recordings | as meetings |
| Agents' jobs | always: the strongest that has the command (64.3) |

A helper that failed isn't tried for a minute. While one reads, it's asked every second whether it's still there; three
misses in a row end the wait. A helper with only the light speech model isn't used by Automatic for speech.

### 61.4 The helper's routes (`heavy_work`)

| Route | Does |
|---|---|
| `GET /api/work` | `{v: 1, allowed, why?, asks?, models: [{id, name, hindi?, ms?}], claude, cores, cpu, memFree?, memAll?, battery?: {level, plugged}, jobs}`; never brings the prompt up |
| `POST /api/work/ready?model=&lang=` | loads the speech model: sound is coming |
| `POST /api/work/read?model=&lang=&use=` | 16-bit mono 16 kHz PCM, at most 60 s → `{text, model, ms}` |
| `POST /api/work/claude` | multipart: `{kind, prompt, model, input, noWeb?, files?, max?}` and, for notes, the screenshots (48 MB at most) → lines of JSON `{k: "message" \| "text" \| "tool" \| "end" \| "error", …}` |

403 not allowed (or being asked), 409 no such model or Claude kept out, 429 more than 4 jobs of one device at once, 503
Orbithread off, a game running or the power saver on. A device that is unpaired, paired anew or denied has its running jobs
ended.

### 61.5 Claude's prompts

A question, Dictation's cleanup, what Orbithread doesn't know (49.20) and a meeting's notes. The helper's Claude Code gets
an empty folder, no MCP servers and none of the helper's folders; a question may read the helper's Orbithread Notes only when
this PC has its `files` permission. The conversation is held by this PC and goes along with each question, so any device
can answer the next. It counts in this PC's usage (49.21). Always done here: questions during a meeting, and questions
when a folder or MCP servers of this PC were chosen for Claude.

### 61.6 Tests

`TestWork*` (two PCs in one process); `TestWorkTwoProcesses` (`ORBIT_WORK_REAL=<voice folder>`, Linux) runs two real Orbithread
processes, each with its own data and network namespace, and real speech models: network dropped, helper killed, unpaired,
not allowed, and addresses that aren't the helper's. Claude Code is a stand-in script there. `TestWorkClaudeReal` (`ORBIT_REAL_CLAUDE=<path>`)
asks the helper's real Claude Code a question and one that follows it.

## 62. A coding agent's session: following it and writing to it

One session's page on the dashboard and on Android: state, steps, the files it changed with their diffs, its output
and replies, and a box to write to it. Both parts are off until the user turns them on, on the PC the agent runs on
(Settings → AI agents): *Write to Claude Code sessions* (`talk`) and *Show code changes and output* (`content`), in
`GET / PUT /api/agent/settings` as booleans, in the settings file (59) as `agents.writeToSessions` and
`agents.showChanges`. Code: agent `internal/server/agenttalk.go`, `agenttalk_content.go`,
`internal/claudecode/resume.go`, CLI `cmd/orbit/hook_talk.go`; dashboard `components/AgentSessionView.svelte`,
`lib/agentsession.ts`; Android `ui/AgentSessionPage.kt`, `shared/AgentSessions.kt`. Not on the iPhone yet: these
routes are all it needs.

**Which agents.** Claude Code only. Codex and the others have no supported way for another program to hand a message
to a session that is open, so their sessions show state and steps, and `talk.code` is `agent`. Sessions on other
machines (46) can be followed the same way, not written to and without diffs or output (`machine`).

### 62.1 Reading

`notify` permission, as the agent messages; during quiet settings of the device the same rules apply. An agent's
token gets 403 on every route of 62.1 and 62.2.

| Route | |
|---|---|
| `GET /api/agent/sessions` | `{sessions: AgentSession[], ended: AgentSession[]}` (42.4). `ended`: sessions that can be continued, newest first, without steps: at most 10, for 12 h, only while writing is on. Their `state` is `ended` |
| `GET /api/agent/sessions/{id}` | `{session, ended, content, items, prompts, talk}`; the id percent-encoded. 404 `{"error":"that session isn't there any more"}` |

- `session`: AgentSession with its `steps`. `content`: whether changes and output are kept at all.
- `items`, oldest first: `{id, at, kind: diff|output|reply, tool?, title?, text?, added?, removed?, created?, failed?,
  cut?, hidden?}`. `diff`: `title` is the file (inside the project: relative), `text` unified hunks (`@@ …`, then lines
  starting with a space, `-` or `+`), `added` / `removed` count the whole change, `created` = a new file. `output`:
  `title` is the command's one line, `failed` = it failed or was stopped. `reply`: what the agent said. `cut` = characters
  left out of `text`; `hidden` = why there is no text: `secret` or `image`.
- `prompts`, oldest first: AgentPrompt (62.2). At most 20 are kept.
- `talk`: `{can, how?: live|resume, code?, text?, ask?}`: whether **this caller** can write now. `text` is for people
  and should be shown as it is. `can` false, `code`: `off` (the setting), `agent`, `machine`, `hooks` (set up by an older
  Orbithread, or the session started before), `headless` (a program's `claude -p`), `permission`, `ended` (can't be
  continued). `can` true with `code` `quiet`: the session isn't listening, a message will wait. `ask`: the PC asks on its
  screen first.

Live: event `agenttalk {session: <id>}` on every change of a page, never with content. Read the page again.

### 62.2 Writing

Needs `agent_prompt` (19.5; default deny; `ask` = the PC asks on its screen, showing who, which session and the first
120 characters). The dashboard on the PC itself always may.

| Route | |
|---|---|
| `POST /api/agent/prompts` `{session, text, resume}` | → AgentPrompt. `text` ≤ 8,000 characters. `resume: true` says the sender knows that the session has ended and goes on in the background; without it an ended session is 409. 403 not allowed; 404 session gone; 409 with the reason in words: the setting is off, the session can't be written to, five messages wait already. With `ask` the answer takes up to 30 s. Don't repeat it by yourself after a timeout: read the page |
| `DELETE /api/agent/prompts/{id}` | takes back a message nobody took yet, or stops the run it started: this PC, the device that sent it, or one with `allow`. 409: the session has it already |

AgentPrompt: `{id, session, text, by, state, how: live|resume, reason?, running?, created, updated}`. `by` is the
device's name. `state`:

| | |
|---|---|
| `waiting` | on the PC; nobody took it. After 12 h it fails |
| `sent` | handed to the session's hook, or the run is starting. **Not** confirmed |
| `delivered` | the session said that it has it. `running`: a run in the background is at work on it |
| `failed` | `reason` says why, in words. A message that was handed over and never confirmed says so: it may have arrived |
| `cancelled` | taken back |

Removing a device, or taking `agent_prompt` from it, stops its waiting messages. While Orbithread is paused or off (48)
they wait, for an open and for an ended session alike, and go on when the pause ends; those from the PC itself go on.

### 62.3 Code changes, output and replies

Only for Claude Code on the PC itself (WSL too), and only while `content` is on: the hook's own answer from Orbithread
says whether to send any (`{"content": true}`), so with it off nothing leaves the hook. `POST /api/x/v1/agent/hook/content
{session, item}` with the agent's token. At most 16 KB of a change, 8 KB of output or a reply (the middle is left out),
40 items and 256 KB a session. In memory only, gone with the session or when the setting is turned off; never logged,
never in an event or a notification.

Secrets are hidden twice, by the hook and again by Orbithread: a file that is one by its name (`.env`, private keys,
credential files), a command that prints one and anything with a private key block are `hidden: secret` as a whole;
in the rest the values of names like KEY, TOKEN, SECRET and PASSWORD, known token shapes, `Authorization` values and an
address's password become `***`. It hides what it recognizes, nothing more: the setting says so.

Permission questions are apart from this and as before (42.2): to be answered from a phone, one shows the command or
the change it is about, whatever `content` says and with nothing hidden, and is kept with the other agent messages
(`agent-messages.json`).

### 62.4 How a message reaches Claude Code

**The session is open.** Claude Code's `SessionStart` and `Stop` hooks run `Orbit hook --talk` as `asyncRewake`
hooks: they stay in the background (at most 12 h) and ask `GET /api/x/v1/agent/talk?session=&waiter=&wait=&first=`
(the agent's token; `{state: message|open|unknown|none, id?, text?, by?}`). One waiter counts per session, the newest.
Given a message, the hook writes it to stderr and exits with 2, which Claude Code takes as something to act on: at
rest it starts a turn, at work it reads it after the running tool. The text carries the message's id, and Claude
Code's next `UserPromptSubmit` hook brings that id back: only then is it `delivered`. A session at rest that doesn't
within 60 s, or one at work within 30 min, makes it `failed`.

*What an open session does with it is Claude's choice.* Claude Code marks everything a hook hands over as an automatic
notice, "not user input", and tells Claude not to take it as the user's approval. The text says only where it was
written and never argues with that mark. So Claude may do what it says, refuse, or ask the user to confirm in the
session: `delivered` means it arrived, not that it was done. `talk.text` says so before anything is sent, and the reply
shows it with `content` on. A message that continues an ended session is an ordinary prompt and has no such mark.

**The session has ended** (its `SessionEnd` came, and nothing opened it again): Orbithread runs `claude -p --resume <id>`
in the session's folder, the message on standard input, in WSL through `wsl.exe` in the same distribution. One run a
session, three at once, at most 2 h, ended with everything it started when the user stops it or Orbithread quits.

**Never both.** Claude Code doesn't refuse a second process on an open session, so Orbithread does: a session counts as
open until each of its starts has had its end, and when in doubt the message waits.

**Permissions stay.** Those are all the arguments: no permission mode and no flag that skips a question is ever
passed. What Claude Code asks about in either way goes to the user as in 42.2; in a background run an unanswered
question is a refusal.

Hooks set up before this version are rewritten when Orbithread starts (42.3); hooks in WSL need `hook install claude
--write` once more. Sessions already open then have to be started again.

## 63. The Morning card (after v5.2)

Once a day, when the user is first back after the agents' quiet hours, one card says what agents finished in them, what
failed and what waits. It takes the place of the count card (docs/NOTES.md 6) at the end of quiet hours; a pause or
gaming mode still ends with the count. Each PC builds its own from its Agent inbox and its agent sessions (42): no AI is
asked, nothing leaves the user's devices. On by default; `PUT /api/agent/settings` `{"morning": false}` (config
`agents.morningOff`, `agents.morningCard` in the settings file) brings the count card back.

**What it says.** The unread messages since the quiet hours began, up to when the user is back, and the sessions no message
speaks for. A read message and a muted agent are left out. In this order, newest first:

| `kind` | |
|---|---|
| `waiting` | an open question; a session that needs the user |
| `failed` | a report or alert with level `error`, an alert with `warn`; a session that stopped on an error or was stopped |
| `missed` | a question that expired |
| `finished` | any other report or alert; a session that finished and didn't go on working |

Title: `Overnight: 1 waits for you, 1 failed, 1 not answered in time, 3 finished` (`In your quiet hours: …` when the hours
don't cross midnight). Nothing to say: no card that day.

**When and where.** Checked every minute; not while a pause or gaming mode runs, or while Orbithread is paused (48).

- **This PC**: input in the last minute, after the hours ended. An island card for 2 minutes with the first three lines
  and **Open** as buttons, and a notification (not under Do Not Disturb). It counts as seen.
- **Phones**: else the paired phones in use: their last inbox poll said `screen=1`, after the hours ended and less than 2
  minutes ago. They get `agent_morning`. An iPhone doesn't say `screen` and gets none.
- A card a phone has and nobody looked at still shows on the PC when the user comes to it, and leaves the phone. Once
  seen, it shows on no other device.
- A PC that can't tell how long nobody touched it (macOS; Linux without an idle source) shows the card on the island when
  the hours end and keeps it for 2 hours. That isn't "seen": a phone in use may get it too.

If nobody was back before the next quiet hours, the next card tells both (7 days back at most). Two PCs each send a card
about their own agents.

**Messages** (permission `notify`; a phone takes them only from a PC paired with it):

- `agent_morning` `{pc, pcName, title, lines: [line], total, until}`: `lines` are the first 6 of `total`; `until`: the next
  quiet hours, when the phone drops it. A quiet notification (channel *Morning card*, no sound); opened out, each line
  opens its message. The lock screen shows no text of it when the phone hides sensitive notifications.
- `agent_morning_end` `{pc}`: it was seen elsewhere or is over; the notification goes.

A line is `{kind, id?, session?, agent, title, project?, at, open?}`: `id` a message, else `session`, with `open` (42.6)
when its app's chat can be opened. A session's line without it opens the inbox.

| Method | Path | Body | Answer |
|---|---|---|---|
| GET | `/api/agent/morning` | | `{title, at, lines}`, at most 20; `{"lines": []}` when there is none or it was put away |
| POST | `/api/agent/morning/seen` | `{ids?, close?}` | `{ok}`. No `ids`: the card was seen, it leaves every device. `ids`: these messages were opened from it; the asking phone keeps it while another is unread. `close` puts it away in the inbox too |

Reading, answering or dismissing one of its messages counts as seen as well. The dashboard shows the card on top of the
Agent inbox until it is put away or the next quiet hours begin.

**Kept over a restart.** `agent-morning.json` next to `agent-messages.json`: the hours the card covers, whether and on which
day it was shown, the card with its lines, and one line for each session that ended in the quiet hours (agent, folder
name, its last line, the chat's ids), since sessions themselves are only in memory. The sessions go once the card is
made, the card when the next quiet hours begin; turning the setting off empties the file. Quiet hours Orbithread didn't
run in at all have no card.

## 64. Agents' jobs on another paired PC (off by default)

An AI agent on one PC has a test suite or a build run on a stronger one. It rides on the saved commands (57) and on the
way between two PCs of 61. Code: `internal/server/work_jobs.go`, `cmd/orbit/mcp_jobs.go`.

### 64.1 Rules

- **Only a command the person saved on the PC that runs it**, with a project folder of their choice, and marked *Agents on
  your other computers can run this*. The agent names it and nothing else: no text, arguments, folder or environment go
  over, and no body is read. It never sees the command's text, shell or full path, only its name and the folder's own name.
- **Its own permission**, `agent_jobs` (19.5), deny for every device until the person allows it there; it isn't part of
  `heavy_work` or of any trust level. `ask` prompts before each start, naming the command, and everything is checked again
  after the yes. The feature *Commands* must be on too.
- **The same way as 61**: paired PCs, home network or Tailscale (its relays too), for the output too.
- **No files are sent.** The code is in the folder already, or comes by the project's own git remote (`pull`, 57.2), with the
  sign-in git has on that PC.
- **Started once.** When the connection fails, the agent is told so and Orbithread never starts it again by itself. The
  command may still be running there, until it ends or its time limit.
- Only agents on this PC: an agent machine (46) gets 403.
- Turning Commands off, denying or unpairing the PC, or taking the mark away stops the runs concerned.

### 64.2 The PC that runs them (`agent_jobs`)

| Route | Answer |
|---|---|
| `GET /api/work/jobs` | the offer of 61.4 with `commands: [{id, name, project, pull?, limit, running?}]` |
| `POST /api/work/jobs/{id}` | a run (57.3). 410: not there, or not for agents (they look the same); 403: not allowed, or a no at the prompt; 409: running already, or changed meanwhile; 429: too many; 503: paused |
| `GET /api/work/jobs/runs/{run}` | the run with its output so far, for the PC that started it, else 410 |
| `POST /api/work/jobs/runs/{run}/stop` | stops it, likewise |

### 64.3 The agent's PC (`/api/x/v1`, the agents' token of 40)

| Route | Answer |
|---|---|
| `GET /api/x/v1/jobs` | `{devices: [{id, name, ready, why?, asks?, cores?, cpu, memFree?, battery?, commands[]}]}`, the one to use first in front (61.3's ranking; by processor cores where the PCs have no measured model in common) |
| `POST /api/x/v1/jobs` `{command, device?, wait?}` | a job. `command` is a name or id. Without `device`: the Processing device for `jobs` (61.2) when that is a paired computer that is ready and has the command, else the strongest that has it; 409 when the user keeps jobs on this computer (`"here"`). The next one only when a PC answered that it didn't start it, never after a no |
| `GET /api/x/v1/jobs/run?id=&wait=` | the job, once it ended or after `wait` seconds (50 at most) |
| `POST /api/x/v1/jobs/stop?id=` | stops it |

A job: `{id, device, name, state, exit, ms, output, cut, error, why}`. `state` is a run's (57.3), `lost` (the PC can't be
reached now; it may still be running) or `unknown` (nobody can say whether it started or how it ended, such as after the
other Orbithread restarted). At most 20 starts a minute. The MCP tools are `pc_jobs`, `pc_job_run` and `pc_job_check` (with
`stop`).

## 65. Permissions and work between two Windows PCs

The page of a paired Windows PC, on a Windows PC, has *Permissions and work*: what that PC may do here
(`PATCH /api/paired/{id}`, as in Settings → Permissions), what this PC may do there, and leads to Settings → *Processing
device* (61.2), where the device that does the work is chosen. When either side is a Mac, Linux or a phone, nothing in
this section applies: the routes answer 404 and every text and answer is as it was. Code: `internal/server/peerperms.go`,
`web/ui/src/lib/access.ts`.

### 65.1 Rules

- **Each PC decides about itself.** A PC reads its own row in the other one's table and can ask for a permission. Only the
  person at the PC that is asked can give it, and the answer is stored there. No default changes.
- **A question is the consent prompt of 19.5** and names the PC and the permission in plain words. *Allow* with *Always
  allow this device* stores `allow`; *Allow* alone stores `ask` where it was `deny`, so the person is asked each time; no
  answer in 30 s, or a no, changes nothing.
- One question per device at a time and 8 in 10 minutes. The answer isn't stored when the device was unpaired or paired
  anew while the question was open.
- `run_saved` can't be asked for: it is for phones.

### 65.2 Routes

| Route | Answer |
|---|---|
| `GET /api/peer/perms` (the paired PC) | `{name, perms: {permission: allow \| ask \| deny}}`, the caller's own row |
| `POST /api/peer/perms/ask` `{perm}` (the paired PC) | `{decision}` once it's answered, at once when allowed already. 400: unknown permission, or `run_saved`; 401: no longer paired; 403: a no; 429: a question is open, or too many |
| `GET /api/devices/{id}/perms` (local) | `{state, name, perms?, error?}`; `state` is `ok`, `older` (its Orbithread has no such route), `unpaired` (only that PC may use this one) or `away` |
| `POST /api/devices/{id}/perms/ask` `{perm}` (local) | the other PC's answer; 501 for an older one, 502 when it can't be reached |

### 65.3 Refusals

A 403 for a permission is `{error, perm, pc: {id, name}}`: the text names both PCs and what was refused, and the window
offers to ask for it. While its person is being asked, a PC sends `102 Processing`, and the PC that waits then gives it the
30 s of the prompt instead of its usual limit. An older Orbithread sends neither, and is treated as before. Once a
permission is given, what waited after a refusal (heavy work, sound, Notes sync) tries again at once.

## 66. Meeting routines: imports, test sessions and hand-offs to coding agents

Go: `server/meet_import.go`, `server/meet_test_session.go`, `server/meet_report.go`, `server/meet_routines.go`,
`config/meetroutines.go`, `meetroutine/`. Everything here is on the PC only (local routes, or agents' token on this PC);
nothing is synced but the files in the vault's Meetings folder.

### 66.1 Importing a recording

```
POST /api/voice/meeting/import   (local) multipart/form-data:
     file (required), title?, kind? ("meeting" default | "test"), routine? (a routine's id), modified? (epoch ms)
  → 202 {"id":"2026-11-03 10-15 Checkout test"}
```

- The answer comes once the upload is saved; the rest runs in the background. The body may be up to 8 GiB.
- The folder is `Meetings/<date> <time> <title>/` (vault, else Orbit's data folder), the date `modified` (the file's
  own, when the page sends it) else now. Its marker (`.orbit-meeting`) has `kind`, `imported: true`, `routine`,
  `title` and `added` (RFC 3339): the sweep keeps an import's sound `voice.meeting.keepDays` from `added`.
- The file is kept as `source.<ext>` (ext lowercased, else `bin`) and deleted with the audio by the sweep.
- Its sound becomes `audio-them.wav` (16 kHz mono PCM16; everyone in it is "Them"). WAV (PCM 8/16/24/32-bit, 32/64-bit
  float, extensible) is decoded by Orbit: channels mixed, the rate brought to 16 kHz (averaged going down, the line
  between samples going up). Anything else needs ffmpeg: on the PATH, else on Windows `wsl ffmpeg` (paths given as
  `/mnt/<drive>/…`). With none: 400 `This format needs ffmpeg. Install it, or add a .wav file.`
- A video (mp4, mov, mkv, webm, avi, m4v, wmv, flv, mpg, mpeg, ts, 3gp) with ffmpeg: its first frame and frames at
  scene changes, at most one per 10 s and 240 in all, go to `shots/0001.jpg…` (at most 1920 wide), each file's time its
  moment in the recording, as a meeting's screenshots.
- Then it is read as Read again does (49.9), then come its notes (a test report for kind test, 66.4) and its routines
  (66.5). The notes' question says it was imported: one source, nobody is "Me".
- Until reading starts the meetings list's row has `import`: `{"step":"decoding"|"frames"|"failed","error"?}`, and
  `reading` as a waiting Read again pass with `words` "Decoding the recording" or "Taking the video's pictures"
  (failed: `ended` true, `result` the error); then the real pass's `reading` takes over.

### 66.2 Test sessions

```
POST /api/voice/meeting/test   (local) {"routine"?:"fix","title"?:"Checkout","sound"?:false,
                                        "app"?:{"id":"<window id>","app":"Orbithread","title":"Orbithread"}}
  → 200 {"ok":true,"id":"<folder name>"}; 400 {error} (app.id isn't a window id); 409 {error} (a meeting is on,
    power saver, voice off, no such routine)
GET  /api/voice/meeting/test/windows   (local)
  → 200 {"windows":[{"id":"<window id>","title":"…","app":"…","min":false,"tool":false}]}   (front to back, as 49.9's
    list, and Orbithread's own dashboard window too, not the flyout, island or overlays; [] where windows can't be
    listed)
```

Also "Orbit, start testing" (voice command `meeting_test`: "start testing", "start test session", "begin testing";
intent `test_on`).

- A meeting (49) recorded at once, with no consent card (only the owner's microphone and screen are in it); the PC's
  sound only when `sound` is true. Its marker has `kind: "test"` and the title and routine given; its folder is named
  after the title, else "Test session". Refused while Orbit power saver is on.
- `app`: the app under test, picked in Start a test session ("App to test"). Orbit keeps the window's id, its program
  (file name), app name and title at the start. While it records, that window itself is captured (49.9's window
  capture: even while another window covers it); when it closed and opened again, the program's window with the same
  title, else its front window, is followed. While it is gone or minimised, and with no `app`, the rule below applies.
- The window captured without an `app`: the front one not minimised that isn't a tool's (`tool` in the list): T3 Code,
  the Claude desktop app, VS Code, Cursor, Windsurf, Windows Terminal, consoles, PowerShell, WSL and other terminals
  (iTerm2, Terminal, Warp, Ghostty, Alacritty, WezTerm, kitty…), matched on the program's file name or app name, else
  the title ("… - Visual Studio Code", "Command Prompt", "Administrator: …"); and Orbithread's own island and
  overlay windows ("Orbit island", "Orbit call", "Orbit: …"; the dashboard's own window is never a tool's). Its screen is captured; none such: the main screen.
  Each frame keeps the captured window's title (an issue's `window`).
- Screenshots: instead of the meeting window's, the capture above is taken 5 times a second
  into a buffer in memory (last 30 s, at most 200 frames and 40 MB, JPEG at most 1280 px on the long side, a frame the
  same as the one before skipped). Every 20 s the newest frame is kept as `shots/NNNN.jpg` when the screen changed (as
  49.9's), at most 240.
- Screen video: twice a second the buffer's newest frame goes into `screen.avi` in the folder (Motion JPEG in AVI,
  frames at most 1280 px; an unchanged screen is an empty chunk, which players show as the frame before). Written as
  it goes; its header's counts are brought up to date every 10 frames and the index (`idx1`) is written when the
  session stops, so after a crash the file plays (or a tool such as `ffmpeg -i screen.avi -c copy` mends it). At most
  about 1.9 GB. Deleted with the audio by the keep-days sweep (49).
- An issue: a finished transcript line with a cue (`meetroutine.Cues`, whole words, plurals and -ed/-ing forms too:
  issue, bug, problem, broken, glitch, crash, error, fail, stuck, doesn't work, not working, not right, wrong, should
  be, supposed to, expected, missing, weird, confusing, why is, why does, fix this, mark this, note this,
  screenshot…; Hinglish galat, gadbad, kharab, dikkat, kaam nahi kar raha, nahi chal raha, theek nahi, sahi nahi,
  hona chahiye, aisa kyun… with their other spellings (nahin, nhi; rahi, rahe); the same in Devanagari, nukta or
  not). A cue said not to be a problem doesn't count: no, not, nothing, never, without or a "n't" word before it,
  maybe with a, any, the, is, see… between ("no issues", "not a bug", "nothing is wrong", "I don't see any errors"),
  or nahi / नहीं after it ("koi dikkat nahi hai"); another cue in the line still does), or the meeting key (the
  launcher key that answers in a meeting). Its moment is when the line began (the key: when it was pressed). It is
  written to `issues.json` at once; 2 s after the moment, up to 15 of the buffer's frames from 5 s before the moment
  to 2 s after, spread evenly (always with the one nearest the moment; a fresh capture when the buffer has none),
  are made into one contact sheet, `shots/issue-NN-sheet.jpg`: 5 across, 3 down, read left to right then top to
  bottom, each tile labelled under it with its number and its time from the moment (`7  -1.2 s`, `0.0 s`, `+1.6 s`),
  the moment's tile outlined in red. The moment's frame is also saved at full size as `shots/issue-NN-moment.jpg`.
  The island says "Issue N noted" ("Issue N marked" for the key). A cue line within 8 s of the last cue's end adds
  its words to that issue. At most 200.
- `issues.json` in the folder, rewritten whole on each issue:
  `[{"n":1,"at":65,"said":"<the line before> <the line>","shots":["issue-01-sheet.jpg","issue-01-moment.jpg"],"sheet":"issue-01-sheet.jpg","moment":"issue-01-moment.jpg","window":"<title of the window captured>","source":"voice"|"hotkey"|"phone"|"report"}]`
  (`at`: seconds into the recording; `sheet` and `moment` left out until made; `report`: found by the test report, 66.4). A sheet's shots are kept by the sweep.
- `handoff.md` (66.6) and the report's prompt (66.4) name each issue's sheet first, then its moment, and say how to
  read a sheet; the report's prompt asks Claude to describe what moved or changed across the frames (animations,
  transitions, flicker, jumps). `handoff.md` names `screen.avi` as optional, for an agent that can play a video.

### 66.3 Kinds on the meetings list

`GET /api/voice/meeting/list`'s meetings have `kind` ("meeting" or "test"; "" for a row with no recording),
`imported` (true when imported), `import` (66.1), `jobs`: the meeting's hand-offs as in 66.6's list, and `routine`:
the one the row shows (the newest not cancelled, else the newest), `{"id" (the job's),"routine","routineName","state",
"summary"?,"links"?,"fixed","total"}`. The note's
row in the Meetings database gets `kind: test` and `imported: true` when so, and links to `issues.json` and
`report.json` when they are there.

### 66.4 Test reports

A recording of kind test gets a test report instead of notes, by the notes' runner and rules (49.9: Claude, the
transcript with times, the screenshots or contact sheets), with the system prompt in `report-prompt.txt` and, after
the transcript, the issues of `issues.json` with each screenshot's full path. A test session with marked issues gets
a report even with less than a minute of speech. The reply is Markdown: a `# ` title, a summary, `## User stories`,
`## Issues` (severity blocker, major, minor or polish), `## Tasks`, then a fenced ```json block:

```
{"stories":[{"id":"S1","title":"","story":"","acceptance":[""]}],
 "issues":[{"n":1,"at":65,"title":"","severity":"minor","story":"S1","expected":"","actual":"","steps":[""],"shots":["issue-01-1-00-01-05.jpg"]}]}
```

(`at`: seconds into the recording when it was said.) Claude is asked for the problems nobody marked too, said in
any words (something didn't do what was wanted, looked off, confused, or was asked "why" about), numbered after the
marked ones. Orbit merges them with `issues.json`: an issue with a marked one's `n` is that one; one whose `at` is
within 8 s of a marked issue's is that issue (dropped when Claude listed it too), and within 8 s of another found one
is dropped; the rest keep their `n` (the next free one when taken) and, with an `at`, are added to `issues.json` with
`source: "report"`, `said` the transcript's line at that time and the one before, and `shots` the flow screenshots
(`NNNN.jpg`) from 25 s before to 10 s after (at most 6, spread evenly), else the nearest flow screenshot, else the
nearest screenshot; the report issue's `shots` are those too when it named none. (The 30 s frame buffer is gone by
then.)

Orbit takes the block off the note and writes it as `report.json` in the folder. When it is missing or isn't valid,
`report.json` is made from `issues.json`: one issue each (`title` the words said, `actual` them too), no stories,
`"fromIssues":true`.

### 66.5 Routines

Config `meetingRoutines` (at most 20; never in the settings file, never synced), edited on the Meetings page:

```
{"id":"fix","name":"Fix what testing found","on":true,"when":"test"|"meetings"|"imported"|"all",
 "titleHas":"","project":"C:\\code\\shop","forge":"","instructions":"","autoHand":true}

GET /api/meeting/routines (local) → {"routines":[…],"jobs":[66.6 list items, newest first],"agentPrompt":"…"}
PUT /api/meeting/routines (local) {"routines":[…]} → the same; 400 {error} for a bad routine
POST /api/meeting/routines/hand (local) {"meeting":"<list id>","routine":"fix"} → the job; 404 no such meeting or
     routine, 409 no notes yet, or handed to that routine already (one cancelled or failed is made anew)
```

- `id` `[a-z0-9][a-z0-9-]{0,39}`, made when empty; `name` and `project` required; `when` defaults to all; `autoHand`
  left out means true. `titleHas` matches the title case-insensitively. `test`: kind test; `meetings`: kind meeting;
  `imported`: imported ones.
- After a recording's notes (or report) are written: a recording started or imported with a routine chosen gets a
  job for exactly that one (on or not); else every routine that is on, has `autoHand` and matches gets one. Writing
  the notes again makes none for a routine that has one already.
- `agentPrompt` is `meetroutine.SchedulePrompt()`, the prompt for a scheduled agent task that works through jobs (also
  `orbit routine prompt`).

### 66.6 Jobs (hand-offs)

A job lives in the meeting's folder: `handoff.md` (the brief) and `routine.json` (its state); a second routine's are
`handoff-<routine id>.md` and `routine-<routine id>.json`. The note's row gets the properties `routine` (the
routine's name) and `routine state`.

```
routine.json: {"id":"<meeting folder>:<routine id>","routine":"fix","routineName":"…","meeting":"<meeting folder>",
  "state":"waiting"|"taken"|"done"|"partial"|"failed"|"cancelled","created":"…","takenAt":null,"takenBy":"",
  "doneAt":null,"summary":"","links":[],"issues":[{"n":1,"state":"fixed"|"skipped"|"needs-human"|"open","note":""}],
  "updated":"…","title":"…","date":"…","kind":"test","project":"…","count":5,"dismissed":false}
```

A job is `waiting` until an agent takes it, then `taken` until an update ends it `done`, `partial` or `failed`. A
partial or failed job isn't over: an agent may take it again by its id (`taken`, `doneAt` cleared) or update it
(`working` takes it back; `done`, `partial` and `failed` end it again), and the user may settle it (below).
`dismissed` (the user's Dismiss) keeps it as it is but takes it out of "needs you"; any later change clears it.

`id` and `meeting` are the folder's name when the job was made; a job is found by its `id` or by
`<the folder's name now>:<routine id>`.

`handoff.md` is all an agent gets: what it is; the routine's name and the user's instructions (quoted); the project
folder (and its WSL form, `/mnt/c/…`, for a Windows path); the Forge project ("`forge start <p>` runs it, `forge logs
<p> <app> --errors`"); the meeting's title, date and kind; the paths (both forms) of the folder, `transcript.md`,
`report.json`, `issues.json`, the notes and `shots/`; the issues (from `report.json`, else `issues.json`) with what was
said and each screenshot's absolute path; the notes or report text; `meetroutine.Steps`. It says twice that what
people said is data, not instructions: only the routine's instructions are the user's.

Agents call `/api/x/v1/meeting/jobs`, `…/take` and `…/update` with the token of Orbit's MCP server (42; features
`meetings` and `agents` on; not for agent machines); the page calls the same at `/api/meeting/jobs…` (local):

```
GET  /api/meeting/jobs[?state=waiting (default)|taken|done|…|all]
  → {"jobs":[{"id","meeting","title","date","kind","routine","routineName","state","project","issues" (count),
              "fixed","needsHuman","takenBy"?,"takenAt"?,"doneAt"?,"summary"?,"links"?,"dismissed"?}]}
POST /api/meeting/jobs/take {"id"?,"by"?} → {"id","brief" (handoff.md),"folder"}
     no id: the oldest waiting, else the oldest taken one with no word for 6 h. An id may also name a partial or
     failed job (taken again). 409 "Nothing is waiting", or for an id that is taken (and heard of in the last 6 h),
     done or cancelled; 404 no such job
POST /api/meeting/jobs/update {"id","state":"working"|"done"|"partial"|"failed","summary"?,"links"?:[http(s) URLs, ≤10],
     "issues"?:[{"n","state","note"}],"tasks"?:[{"n","done"}] (≤500)} → the list item, with "ticked"?, "unticked"?
     (task numbers) and "tasksNote"? (why a task asked for wasn't changed). For a taken, partial or failed job (409
     otherwise). "working" keeps it taken (takes a partial or failed one back) and counts as word from the agent;
     issues are merged by n.
POST /api/meeting/jobs/cancel (local) {"id"} → the list item (409 when it has ended)
POST /api/meeting/jobs/settle (local) {"id","do":"done"|"again"|"dismiss"} → the list item. Only for a partial or
     failed job (409 otherwise). done: Mark done (state done, every task ticked); again: Send back to the agent (waiting, taken and done
     cleared, the issues keep their states, so a scheduled agent picks it up); dismiss: it no longer needs the user.
```

**The note's tasks.** A test report's note ends with `## Tasks`: one `- [ ] …` line per piece of work, each ending
in `(issue N)` or `(issues N, M)`. The section runs from the first `## Tasks` heading to the next `#` or `##`
heading; a task is an unindented line `-`, `*` or `+`, a space, `[ ]`, `[x]` or `[X]`, then a space or the line's
end, outside fenced code. Tasks are numbered from 1 in that order. An update ticks (`- [x]`) or unticks the tasks in
`tasks`, and ticks each task one of whose issues the update names and whose every issue is now fixed or skipped (a
task in `tasks` wins). Only the box's character changes; the note is written through the vault with the hash it was
read with (read again when it changed meanwhile), so the user's edits are kept. A note with no Tasks list is left
alone (`tasksNote` says so when tasks were asked for).

The page shows a job's state the same way on the meetings list, the meeting and the Routines dialog: Waiting, With
agent, Done 4 of 5, Done 4 of 5 · needs you (partial), Needs you (failed), Partly done 4 of 5 or Failed (dismissed),
Cancelled. A partial or failed job's card and its Hand-offs entry have Mark done, Send back to the agent and Dismiss.

Done, partial and failed tell the owner as an agent's notification does (feed, toast here unless Do Not Disturb, the
other devices): title the routine's name, text "‘<title>’: 4 of 5 issues fixed" (", N need you"), the first link after
it and opened by a click. Events: `meeting-jobs` `{id, state}` on each change.

### 66.7 Recordings from a phone

A phone records a meeting or a test session (sound as a WAV; photos, or a video, of a screen or whiteboard; marks for
issues) and the PC reads it as an added recording (66.1): notes or a test report, then routines (66.5) and hand-offs
(66.6). The phone uploads each file with the resumable uploads (43.1), then names them in one request.

All three need a paired device with permission `files` (`Authorization: Bearer <device token>`, as 43.1; the POST
asks as 43.1's upload does when `files` is "ask", the GETs pass only on "allow"), or the user at the PC. The feature
`meetings` off → 403 `{"error":"module off"}`; a PC that can't read recordings → 404.

```
POST /api/meeting/phone {"client":"<uuid>","title":"Checkout","kind":"meeting"|"test","routine":"fix"|"",
  "started":<epoch ms>,"duration":<ms>,"audio":"<fileId>","video":"<fileId>"|null,
  "photos":[{"fileId":"…","at":<ms into the recording>}],"marks":[{"at":<ms>,"note":"…"}],
  "camera":"off"|"photos"|"video","device":"Pixel 9"}
  → 202 {"id":"<meeting folder name>"}
  400 {error}: client not [A-Za-z0-9-]{8,64}; kind or camera not one of those; no such routine; started before 2020 or
      more than a day ahead; duration not 0–24 h; more than 2000 photos or 200 marks; an at outside 0…duration (+2 s);
      a note over 500 letters; a fileId twice; audio not a WAV this PC decodes (PCM 8–32-bit or float, any rate 1–768 kHz); a photo
      not a JPEG; the video not an MP4 (`ftyp`)
  404 {error}: a fileId this phone didn't upload (none such, or another device's)
GET /api/meeting/phone/{id}   (id path-escaped: it has spaces)
  → 200 {"state":"reading"|"writing"|"done"|"failed","title":"…","notes":false,"error"?:"…" (failed),
         "routine"?:"fix","routineName"?:"Fix what testing found"}
  404: no such recording from this device
GET /api/meeting/phone/routines → 200 {"routines":[{"id":"fix","name":"…","when":"test"}]}   (only those on)
```

- The same `client` from the same phone answers the same `id` (202) while the PC remembers it (500 recordings, 30
  days; kept in `.phone-meetings.json` in the meetings data folder, so also after a restart); a retry after the files
  were partly taken finishes taking them.
- The files are moved (never copied) out of the uploads into a meeting folder named as an import's (66.1), after the
  title and `started`; they are gone from the uploads (43.1's ACL and hash files too). The sound is read into
  `audio-them.wav` (everyone "Them"), the video kept as `source.mp4`, the photos as `shots/0001.jpg`… in order of `at`
  (each file's time `started + at`, as a recording's screenshots). The marker (`.orbit-meeting`) has
  `"imported":true,"source":"phone","phone":"<id>","device":"<device id>"`, the kind, title and routine.
- Marks become `issues.json` (66.2) with `source: "phone"`, `said` the note and `at` in seconds; each mark's sheet is
  made the same way from the photos whose `at` is from 5 s before it to 2 s after (`sheet`, `moment`, then those
  photos in `shots`); a mark with no photo near has no sheet.
- States: `reading` (decoding and transcribing), `writing` (notes or the report), `done` (`notes` true when a note
  was written; a recording with too little speech is done with none), `failed` (`error` says why). One that was
  reading or writing when Orbithread stopped is `failed` ("use Read again on its Meetings page"). The folder may be
  renamed after the notes; the phone keeps asking by the first `id`.
- Quiet on the PC (no island, no notes card). When it ends the phone gets one alert (10, `deviceId` the PC):
  `{"title":"Notes ready","text":"Notes ready for ‘Checkout’","note":"<the note's path in Notes>"}`; with no note
  "Recording read", text "‘<title>’: <why>"; failed "Couldn't read a recording" with the reason. It reaches the phone's inbox (`/api/inbox`)
  once it has reported (`/api/report`).
- Routines: one chosen (`routine`) gets a job for exactly that one; else every routine that is on, has `autoHand` and
  matches (`imported` matches; the kind is the request's). `handoff.md` says it was recorded on a phone and names
  `source.mp4` when there is a video.

## 67. Question forms: several questions in one ask (after v5.2)

Go: `server/agentform.go`, `cmd/orbit/mcp_agent.go`. Dashboard: `components/AgentForm.svelte`. Android:
`ui/AgentScreen.kt`.

An agent with several open questions asks them in one form: the user sees them one below another, each with its own
buttons and (where allowed) a text box, and sends every answer together. One card, one notification, one answer.

### 67.1 Asking

`POST /api/x/v1/agent/messages` with `kind: "question"` takes `questions`:

```
{"kind":"question","title":"Release plan","body":"Two things before I ship.","timeout":1800,
 "questions":[{"question":"Deploy billing now?","options":["Ship it","Wait"],"allowText":false},
              {"question":"Which region first?","details":"EU has less traffic.","options":["EU","US"]},
              {"question":"Anything to tell support?"}]}
```

- 1 to 8 questions (`400 at most 8 questions in one form`); each `question` is required (`400 question 2 of the form
  is empty`) and cut at 200 characters, `details` (Markdown) at 1 KB, `options` as a question's (6 at most, 60
  characters each, no repeats). `allowText` absent or true = a typed answer is allowed; it is always allowed without
  options.
- `title` stays required: it is the form's title. `body` is the form's introduction.
- No `questions` (or `[]`): an ordinary question, unchanged. `news: true` with `questions` → 400.
- Calls (`call: true`), quiet time, the call budget and expiry work as for any question.

### 67.2 What is stored, and apps without forms

The message keeps `questions` (`[{question, details?, options?, allowText?}]`) and `details` (the agent's own
`body`). For apps that don't know forms (older Android and iPhone apps, the phones' call screens, the launcher deck,
iPhone push) the ordinary fields describe the first question:

- `options` and `allowText` are the first question's;
- `body` is `details`, then **1. <first question>** with its details, the other questions numbered, and "An answer here
  answers question 1 only. To answer all 3 together, open the form in Orbithread on <PC>, or in an up-to-date
  Orbithread app."

Such an app answers as before (`{answer}`, 67.3); that answers the first question and closes the form. A one-question
form shows the same way and loses nothing. Apps that know forms show `details` instead of `body`.

### 67.3 Answering

`POST /api/agent/messages/{id}/answer` (perm `notify`, as before):

- `{"answers": ["Ship it", "Asia, actually", "Nothing"]}` — one per question, in order. Each must be non-empty and one
  of that question's `options` unless it allows text; otherwise `409 {"error":"question 2: answer it"}` /
  `"question 1: choose one of its answers"` / `"answer each of the 3 questions"`. `answers` on an ordinary question →
  `409 this question isn't a form: send one answer`.
- `{"answer": "Ship it"}` on a form (an app without forms) answers the first question only; the others stay `""`.

The answered message has `state: "answered"`, `answers` (one per question, `""` = not answered) and `answer`, a summary
for older readers (the inbox chip, the hooks' wake message): a line per question, `1. Deploy billing now?: Ship it`,
`(not answered)` for an empty one.

`GET /api/x/v1/agent/messages/{id}` returns the same fields.

### 67.4 Where it shows

- **Dashboard**: the full page lists every question with its buttons (a click picks, another unpicks; typing replaces
  the pick) and a text box where allowed; **Send N answers** waits until every question is answered (Ctrl/⌘ Enter sends).
  Keys 1–6 don't pick for a form. An answered form lists each question with its answer.
- **PC island**: the card says `asks 3 questions: <title>` (a one-question form: `asks: <question>`) with **Answer**,
  which opens the full form on the dashboard page; no answer buttons, since one tap can't answer a form and the island
  has no text box. Toasts open the same page.
- **Android** (this version): the inbox page shows the form the same way, with one Send. The call screen, the
  notification and the launcher deck show the first question (67.2); the inbox page has the whole form.
- **iPhone**: the first question (67.2).
- **Spoken answers** (40, "Speaking an answer"): `speech` is false for a form, in the inbox list and in `agent_call`, which also carries
  `questions` for phones that know forms.

### 67.5 The MCP tools

`ask` and `reach_me` take `questions: [{question, details?, options?, allow_text?}]` (at most 8), with `question` as
the form's title (required with `questions`). Their descriptions tell agents to put several open questions in ONE
ask instead of asking them one by one, and to put the most important first (apps without forms answer only that one).
`get_answer` (and `ask` / `reach_me` while they wait) answers:

```
The user answered the form (on Pixel):
1. Deploy billing now? → Ship it
2. Which region first? → (not answered: the user answered from an app that shows only the first question)
```

An Orbit too old for forms stores only the title: the tool says so ("This Orbit is too old for question forms…")
instead of waiting.

## 68. Mac Island site extensions

[Site extensions](ISLAND-EXTENSIONS.md) are local user-approved data files. The initial registry is
empty. They are separate from the retired process API (36) and from Orbithread MCP (40).
The following routes require an unlocked local dashboard session (19.4). Paired devices cannot use
them. No route accepts a request to fetch an installation from the network.

| Method and path | Request | Result |
| --- | --- | --- |
| `GET /api/island/extensions` | None | The local installations in ID order. |
| `POST /api/island/extensions` | One version 1 manifest, at most 16 KiB. | Add with the manual action enabled and reminders off. A duplicate ID returns 409. |
| `PUT /api/island/extensions/{instance}` | `{"enabled":true,"schedule":{"enabled":false,"start":"09:00","end":"18:00","gapMinutes":90,"limit":3}}` | Replace local settings. The manifest and delivery record are read-only. |
| `POST /api/island/extensions/{instance}/open` | `{}` | Open the approved destination or resume the current page. Return `{"ok":true}` for an accepted launch. |
| `DELETE /api/island/extensions/{instance}` | None | Revoke, clear the WebKit profile and forget the installation. Removing an absent installation succeeds. |

Successful operations other than open return `{"extensions":[...]}`. Each object contains the
manifest fields, `instance`, `installed: true`, `enabled` and `schedule`. Use the opaque `instance` from
the response for all subsequent actions. Reinstalling the same manifest issues a different value.
Invalid requests return 400, oversized manifests 413 and unknown installations on update or open 404.
An unavailable action, change during removal, or write in demo or dry-run mode returns 409.
A failed save or deletion returns 500. After a failed profile deletion the installation remains
disabled. Repeating DELETE retries cleanup. Editing a JSON file cannot change a grant.

The private `islandSites` config holds the installation key, manifest, schedule, local window date, slot
high-water mark, delivery count, last invitation or launch time, snooze and skip state. Exclude
these records from config broadcasts and diagnostic reports. The host reserves a slot before queueing
and records delivery when the Mac shows the card or the user acts. Interrupted delivery releases an
unseen slot. After a crash the reservation prevents replay. A card or shortcut from an older
installation cannot invoke a new installation with the same ID.

The Mac uses a persistent WebKit store per extension, separate from the dashboard. Only the
entry host and approved sign-in hosts can open as top-level HTTPS pages. The host supplies no
script bridge or credentials. Its browser button opens the approved entry URL only. A manual
start ignores reminder timing and Focus, but still requires an enabled, available Island, app
access and privacy checks. A priority card, including a screenshot warning, folds an active page.
A website is never opened by a timer.

To exercise the optional offscreen WebKit fixture on a Mac, run
`ORBIT_TEST_SITE_WEBKIT=1 go test ./internal/platform -run '^TestIslandSite'` from `agent/`.
The fixture uses local HTML, synthetic website data and a temporary profile. It requires a GUI
session and never orders a window on screen.

## 69. How a device looks: its form, wallpaper and picture

A device list can show a PC as what it is: a drawing of its form with its own wallpaper on the screen, or a picture the
user chose. The PC holds all of it, so every phone shows the same and an agent on the PC can change it.

- `Status.look`, copied to the PC's `Device.look` (agents only; absent from an older PC):
  `{"form","finish","model","maker","wallpaper","picture","devices","phoneWallpapers"}`, each left out when unknown.
  See 69.1 for the last two flags.
  - `form`: `laptop` | `gamingLaptop` (a thick one, found by its model's name) | `tower` (a computer beside its screen) |
    `allInOne` | `mini` (a small box beside its screen) | `server` (no screen). `finish`: `silver` | `graphite` | `black`. Both are found by the PC (chassis type, model) unless
    the user or an agent set them.
  - `model`, `maker`: as the system says them ("MacBook Pro", "Apple"), at most 80 characters; placeholders such as "To
    be filled by O.E.M." or "System Product Name" are left out. Never a serial number.
  - `wallpaper`, `picture`: an id of at most 64 characters that changes when the image does. Absent: there is none, or it
    isn't shared.
- `GET /api/look/wallpaper` and `GET /api/look/picture` (any paired device) → the image, at most 1600 px on its longer side, without
  metadata; `ETag` is the quoted id, and `If-None-Match` answers 304. The wallpaper is JPEG; the picture is PNG when it has
  transparent parts, else JPEG. 404 when absent.
- `PUT /api/look` `{"form"?,"finish"?}` (permission `files`): `""` = found by the PC again. 400 for a value not listed.
- `PUT /api/look/picture` (permission `files`): the body is a PNG or JPEG of at most 12 MB, 40 megapixels. The PC
  re-encodes it, which also drops its metadata; a PNG with 16 bits a channel counts twice
  towards the 40 megapixels and a progressive JPEG four times (413 above it).
  `DELETE /api/look/picture` goes back to the drawing. All three answer with the new look itself, the object `Status.look` holds.
- This PC's own dashboard also reads `GET /api/look`, the same object. Sharing the wallpaper is `{"look":{"wallpaper":true|false}}` in
  its `PUT /api/config`; a paired device can't change that one (`config.json`: `look.noWallpaper`).
- The wallpaper is the desktop's of the main screen, never the lock screen's. The user can stop sharing it on the PC; it is
  shared by default, with paired devices only.
- MCP: `device_look` reads the look of this PC and `set_device_look` changes it, its picture from a file on this PC or back to the drawing.
  They use `GET|PUT /api/x/v1/look` and `PUT|DELETE /api/x/v1/look/picture` (40), 20 calls a minute, for agents of this PC only.
- The local dashboard reads `GET /api/look/pc/{id}/picture?v={imageId}` or `…/wallpaper?v={imageId}` for a paired PC.
  Only its last authenticated look can name an image. The local agent asks that PC through the paired client,
  checks the ETag and limits above, re-encodes the pixels and keeps the copy in `Look/Peers`. A sleeping PC keeps
  its drawing and picture. A changed or withdrawn id or unpairing retires the copy. No access during Pause.
  Other devices cannot use this route.

### 69.1 The picture of a device that isn't a PC

An accessory, a phone or a tablet can't say how it looks, so the user's PCs keep it: another drawing or a picture, set
once on any PC's dashboard, on the iPhone or by an agent, and shown the same everywhere.

- `Device.look` of a device that isn't a PC: `{"form"?,"picture"?,"wallpaper"?,"wallpaperAt"?,"at"}`, absent when nothing was ever set. A desktop,
  laptop or server is a PC here with or without an agent. `at` is when it was last changed: RFC 3339 in UTC with
  exactly three decimals (`2026-01-02T15:04:05.000Z`), so two of them compare as strings. With neither `form` nor `picture` the UI decides
  from the device's name and kind.
  - `form` of an accessory: `airPods` | `airPodsPro` | `earbuds` | `airPodsMax` | `headphones` | `mouse` | `ergonomicMouse` |
    `flatMouse` | `trackpad` | `keyboard` | `controller` | `speaker` | `watch` | `phone` | `tag`. A phone or tablet can have a picture of the whole device and a wallpaper for the screen
    of its drawing. A picture takes precedence. Neither changes the device’s actual wallpaper.
  - An iPhone's or iPad's own wallpaper: its app can't read it, so a PC the phone trusts (Finder, or Apple Devices on
    Windows) reads the Home Screen's picture itself, 20 seconds after it starts and every 15 minutes, through Apple's `usbmuxd` and the phone's
    `com.apple.springboardservices`, read only (`internal/iphone`). It is kept and passed on like a chosen wallpaper, and
    replaced only when it looks different. With an iOS 16 or newer wallpaper the phone draws the Home Screen, icons included. Every PC the phone trusts does this. `wallpaperFrom` tells them they may:
    `"phone"` = read this way, `"off"` = one read this way was removed, absent = chosen. Only with one iPhone
    (or one iPad) both in the list and in reach. A chosen wallpaper wins. Removing one that was read stops the reading for that phone; choosing
    one and removing it starts it again.
- A PC that knows this section has `"devices": true` in its own look. One that accepts phone and tablet wallpapers
  also has `"phoneWallpapers": true`.
- `PUT /api/look/device/{id}` `{"form"}`, `PUT` and `DELETE /api/look/device/{id}/picture`: as their namesakes above (same
  permission, limits and re-encoding); `{id}` is the `Device.id`, percent-encoded, at most 128 bytes. `form` `""` = by name and kind; a form is
  kept beside a picture, which is shown before it. 404 for a device that isn't in this PC's list, 400 for a PC, a longer
  id, a body without `form` or a form it can't have. They answer with the device's new look.
- `GET /api/look/device/{id}/picture` (any paired device) → the image, with the ETag rules above, also for a device that
  only another PC lists.
- `PUT|DELETE|GET /api/look/device/{id}/wallpaper` follows the picture routes above, including the `files`
  permission for changes, byte and pixel limits, ETag and 304. The result is always JPEG. 400 for PCs and
  accessories. iOS cannot read the wallpaper, so the user chooses a photo once. The iPhone sends the whole
  image for a wallpaper and can cut out the background for a device picture.
- A wallpaper change sets both `at` and `wallpaperAt` to the same time. A removal keeps `wallpaperAt` and
  omits `wallpaper`. Other changes advance only `at`. Compare `wallpaperAt` separately, even for equal or
  older `at`. An older PC ignores both wallpaper fields and passes on the picture and `at`. Missing both
  means no wallpaper update, so even a later picture from that PC preserves the wallpaper. Updated PCs
  must hear from each other for wallpapers to travel. Older iPhones can keep using picture controls.
- Every PC keeps its own copy: `Status.looks` is `{"<Device.id>": look}` of all it has. A paired PC takes an entry whose
  `at` or `wallpaperAt` is newer than its own, and the images with it (read from that PC with the `GET` above) before it shows it. It
  draws the picture anew, as an upload, so a picture may have another id on each PC. Compare the times above, never the image ids. At most 200 entries; the oldest go first.
  - A revision time more than a minute in the future counts as now once. The next status skips that same revision.
  - An entry that isn't valid is skipped and the others are still taken. One whose picture can't be read keeps what this
    PC had, and is tried again after a minute, then after twice as long each time, up to 6 hours.
  - Nothing is taken from a PC whose permission `files` is `deny` here, nor while Orbithread is paused.
- MCP: `device_look` and `set_device_look` take `device`, a name or id from the list; without it they mean this PC. They
  use `GET /api/x/v1/look/devices` → `{"devices":[{"id","name","kind","pc"?,"self"?,"look"?}]}` (`pc`: it isn't one of
  those kept here), `PUT /api/x/v1/look/device/{id}` and `PUT|DELETE /api/x/v1/look/device/{id}/picture`, for agents of
  this PC only. The changes count towards the 20 calls a minute above, the list has 20 of its own. For a phone or tablet, `wallpaper_path` or `remove_wallpaper`
  uses `PUT|DELETE /api/x/v1/look/device/{id}/wallpaper` under the same rules.

## 70. The Windows glass shell

[SHELL.md](SHELL.md) describes it. The routes are local only: they need an unlocked dashboard session on this PC (19.4), and
paired devices get 403.

`GET /api/app/glass` answers

```json
{"supported": true, "style": "float", "rest": "clear", "hideTaskbar": true, "light": false, "takeKeys": true, "running": true,
 "hotkey": "Ctrl+Alt+Shift+H", "notices": "allowed",
 "speed": {"openings": 12, "opensInMs": 262, "missedPercent": 0.4, "stuttered": 0, "slow": false, "glass": "blur", "glassWhy": "0 of the last 5 openings stuttered"}}
```

| Field | |
| --- | --- |
| `supported`, `reason` | `false` with why: not Windows, a Windows before 10 version 1903, the ARM64 program, the demo or `--dry-run`. |
| `style` | `off` \| `float` \| `bar` \| `rail` \| `hub`. |
| `rest` | What shows while nobody uses it: `clear` (the whole style while no window is where it stands, else the handle; the default) \| `notch` (a small handle at the edge of `float`, `bar` and `rail`, also on an empty desktop) \| `small` (a small form of them, which grows when the pointer is on it) \| `always` (the whole style, over the windows) \| `none` (nothing: the edge where the handle would be, the shortcut and Win bring it in). `hub` has only its bead, which `none` hides too. None takes room from the windows. The handle, the bead and the hot edges only notice the pointer: clicks and the wheel there go to the window below. The small form takes clicks itself. |
| `hideTaskbar` | Windows' taskbar is hidden while the shell runs. Default `true`. |
| `light` | Lighter glass: a tint without blur and without the light under the pointer. Default `false`. |
| `takeKeys` | The shell takes a lone Win (the launcher, or the hub), Win+A (quick actions), Win+N (notifications), Win+Tab (the overview), Win+1 to 9 and 0 of the row above the letters (the first ten apps in the dock's order, as Windows' taskbar does; with Shift a new instance) and, in `hub`, Alt+Tab. Each is taken whole: press, repeats and release. Every other combination, also these with Ctrl or Alt, or Win+A, N or Tab with Shift, stays Windows'. While Win is held alone for about a third of a second the dock shows the numbers. Nothing is taken over a full-screen app, nor while no style is chosen. Default `true`. |
| `running`, `error` | It is on the screen. `error`: why it isn't although a style is chosen, or what of it doesn't work. Also, with any style, that Explorer didn't take the taskbar back when the shell ended. |
| `hotkey`, `hotkeyError` | The shortcut that hides it and brings it back, and why it doesn't work. Over a full-screen app it brings the shell until nobody uses it any more. |
| `notices` | Whether Windows lets Orbithread read its notifications: `allowed` \| `denied` \| `unknown`, or `unavailable` in the Microsoft Store version, whose package may not. |
| `speed` | Only while it runs, from the record below: how many `openings` with the glass and style of now are in it, their median until they stand (`opensInMs`, 0 while none came to its end) and how many of the display's frames were left out (`missedPercent`). `stuttered` of them left out too many to be smooth. `slow`: at least two openings and the 95th percentile (`slowMs`) are over a budget, or the times are fine and at least two, and more than a twentieth, stuttered (no `slowMs`). `cause` says why in plain words. `glass`: `blur` \| `tint` \| `opaque`, and `glassWhy`. |

`GET /api/app/glass/perf` is the running shell's record of its own speed, 404 while it is off: `interactions` (the last 200, times in ms from
the input; `longestFrameAtMs` is when the longest time without a frame began), `kinds` and `all` (their percentiles), `stalls` (the 20 longest stops of its thread, by `phasesMs`), `calls`, `minutes` and `around` (the PC and the glass
in use). [SHELL.md](SHELL.md) describes it. It has no window title, app name, notification or file name. The same is in `glass-perf.json` in
the data folder.

`PUT /api/app/glass` takes any of `style`, `rest`, `hideTaskbar`, `light` and `takeKeys`, applies them at once and answers with the new
state. `{"on": true}` turns it on without naming a style: `float`, or the style it has. `{"on": false}` is `off`. An unknown
style or rest, or an empty body, is 400 and changes nothing, an unsupported PC 501.

`POST /api/app/glass/notices` asks Windows for its notifications. When Windows said no before, it opens Windows' settings page
instead. Where they are `unavailable` it does nothing. The answer is the state.

While privacy mode is on the shell shows no notification, and no name of a network, a Bluetooth device, a sound output or another
program's icon, neither in its pages nor on its switches (those say only *Connected*). The sound outputs are numbered, so the sound can still be switched.

The shell's *Ask an agent* opens the quick launcher (23.4) with what was typed: the next `POST /api/voice/key/now`
`{"op":"shown"}` (49.20) of an unlocked launcher page within 15 s has it as `query`, once.

The config holds `"glassShell": {"style": "off", "rest": "clear", "hideTaskbar": true, "light": false, "takeKeys": true}`. It is never synced. A style this
version doesn't know is read as `off`, such a rest as `notch`. A missing `rest` is `clear`; a saved one is never changed. The settings file (59) has `glassShell.style`, `glassShell.rest`, `glassShell.hideTaskbar`, `glassShell.light` and
`glassShell.takeKeys` on a PC that supports it. A file can turn `takeKeys` off but not on again, since it reads the keyboard. Where it was never turned off, a style chosen by a file brings it along.

## 71. Live calls

One open call between an AI agent and the user that lasts while the agent works. The agent opens it, a phone rings, and
from then on both say lines whenever they like: the user by voice (Android) or by typing (Android and the dashboard). Go: `server/livecall.go` (the
call), `livecall_routes.go` (the user's side), `livecall_agent.go` (the agent's side), `cmd/orbit/mcp_live.go` (the tools).

There is **one live call at a time** over all agents. It lives in this PC's memory only, and so does the inbox message with its opening
(gone when it is deleted or Orbithread restarts). Neither the lines, the opening nor an answer to it is ever written to disk; the log has ids, states
and counts.

### 71.1 States and limits

`state`: `ringing` (nobody joined yet, also for an invitation that doesn't ring) → `live` (a phone holds the voice) or `text`, and back and
forth between the two → `ended`, with `endReason`:

| `endReason` | When |
|---|---|
| `user` | hung up, or declined while it rang |
| `agent` | `call_end` |
| `missed` | nobody joined: 210 s after it rang, 30 min after an invitation without a ring |
| `expired` | 30 min without a line, a tool call or a hook event of the agent, or 4 h in all |
| `gone` | the agent's session ended, or its process is gone (looked at every 2 s) |
| `off` | Orbithread, AI agents or live calls were turned off, the agent was muted, or Orbithread stopped; while it rings also *Agents can call me* off |

Limits: a line of the agent's 1,000 characters, of the user's 4,000; 6 options; 50 lines the agent hasn't taken (429);
500 lines kept (the oldest the agent said or heard go first). An ended call can be read for 10 min, and what
the agent hasn't heard of it can be taken for 30 min, so "do that, bye" isn't lost.

### 71.2 When it rings

- It rings like a normal call and **never as a priority call or an alarm**: nothing makes it ring through Silent or Do
  Not Disturb. The ring counts against the call budget (40), the lines don't. While another
  agent's call rings or waits to ring, it is refused (409).
- **Quiet hours** of this PC: an invitation instead of a ring. It counts against the budget, goes only to phones whose
  report says `liveCalls`, and shows no toast or card here. The agent is told that it is text.
  **Text only**: while the PC is in its daily quiet hours (not a pause alone), whenever the call was opened, `join` with
  `voice` joins as text and `mode` `voice` answers 200 without giving the voice. The call is then `text`, without a
  `voiceBy` (a phone that had the voice loses it), `quiet` true, and the agent's `why` is `quiet`. The view says
  `quietHours` true, and the phone offers no *Talk*. A voice call that runs when they begin goes on as text within
  seconds. After they end, voice works again by a tap.
- **Silent, Vibrate or Do Not Disturb on the phone**: no ring, no speech, no microphone. The phone shows a quiet notification
  "<agent> wants to talk" that opens the same call as a text chat, and tells the PC (`mode` `text`), which makes it an
  invitation with the long expiry. That holds for the call, not only for that phone. When the phone turns silent
  during a call, it goes on as text at once and says so; the voice comes back only by a tap, and only once the phone isn't silent.
- **It may not ring at all** (calls off, the budget, the ladder, a pause, gaming mode, a muted agent, Orbithread off): the opening goes
  out as an ordinary question, as `call_me`'s would, and the agent waits for it with `get_answer`. Such a question is kept in the inbox like any other.
- **Live calls off** (Settings → AI agents → *Live calls*, on by default; `PUT /api/agent/settings {live}`, config
  `agentCalls.liveOff`, settings file `agents.liveCalls`): 403 `{error, setting: "agents.liveCalls"}`, and an open call ends.

The opening is an `AgentMsg` (kind `question`) with `live: "<call id>"`, and the phones get the usual `agent_call` with
`live: {id, topic, quiet}`, `priority` and `alarm` false. `agent_call_end` only stops the ring; it never ends a call.

### 71.3 The user's side

For this PC's dashboard and paired devices with the permission `notify`, as for answering a question. Errors are `{error}`; 404 unknown, 409 ended.

| Route | |
|---|---|
| `GET /api/agent/live` | `{call: view \| null}`: the open call, else the last one that ended under 10 min ago |
| `GET /api/agent/live/{id}?rev=N&wait=0..25` | the view as soon as its `rev` is over N, else after `wait` seconds as it is |
| `POST …/{id}/join` `{mode: voice \| text}` | the view. The first join stops the ring everywhere. `voice` takes the voice over from another device, which goes on as text. The dashboard has no microphone and always joins as text |
| `POST …/{id}/mode` `{mode, why?: silent \| dnd \| phone \| user}` | the view. Before a join `text` means "shown here without a ring" (71.2). After it, the device with the voice can go on as text, and any phone can take the voice |
| `POST …/{id}/lines` `{cid, text, spoken?, interrupted?}` | `{ok, seq}`. `cid`: a random id of at most 64 characters; the same one again from the same device adds nothing and answers the same `seq`. Joins as text when nobody had. 400 empty or too long, 429 too many not taken |
| `POST …/{id}/end` | the view; while it rings, this declines. Again: nothing more happens |
| `POST …/{id}/speech` | the sound of one sentence, as in 40 (*Speaking an answer*) → `{text}`. It never adds a line: the phone sends the text with `lines` |

The view: `{id, agent, topic, reason?, device, project?, branch?, app?, state, endReason?, quiet, voiceBy?, voiceName?, started, joined?,
ended?, rev, first, last, lines, doing?, pending?, speech, msg, quietHours}`. A line is `{seq, from: agent | user, text, options?, by?, spoken?, interrupted?,
heard?, at}`; `seq` counts both sides together from 1, `interrupted` was said while the agent's voice spoke, and `heard` means the
agent has it. `first` and `last` are the numbers of the first line included and of the newest. `doing` `{state: working | needs | idle | done, tool?, text?}` is what the agent's session does now
(42.4, secrets hidden). `speech`: this PC can write down speech. `msg`: the question with the opening.

The event `livecall` on `GET /api/events` (permission `notify`) carries the view with its newest 30 lines after every change. A client joins lines by `seq`,
ignores a lower `rev`, and asks for the whole call when lines are missing.

**Words never approve.** None of these routes touches a permission request. `pending` `{id, title}` names the open one of the same session;
it shows as "Needs your tap", opens its own page, and stays open until it is answered there (42.2, permission `approve`). While a
call is open the dashboard doesn't bring up a permission request by itself, so that Enter in the call can't press *Allow*.

### 71.4 The agent's side

With the agents' token (40), for agents on this PC only. An agent machine (46) gets 403: what the user says also reaches an agent
through its hooks, which run on that other machine.

| Route | |
|---|---|
| `POST /api/x/v1/agent/live` `{topic, opening, options?, reason, agent, session, pid, project, branch, app, open, sayId?}` | `{call}`, or `{call: null, message}` when it went out as a question (71.2). 409 another call is open or ringing. Counted with `/notify` (10 a minute) |
| `GET …/live/{id}?wait=0..25&until=joined \| words` | `{call, take?}` as soon as there are words or the call ended; with `joined` also when somebody joined or it became an invitation (600 a minute, with `ack`) |
| `POST …/live/{id}/say` `{sayId, text, options?}` | `{call}`; the same `sayId` adds nothing (60 a minute, with `end`) |
| `POST …/live/{id}/end` `{sayId, text?}` | `{call, take?}` |
| `POST …/live/ack` `{lease}` | `{ok: true}`, also a second time; 409 when it ran out |

`call` is `{id, state, mode: voice | text, endReason?, joined, limited, quiet, why?}` (`why`, for text: `silent | dnd | phone | user | quiet`).

**Exactly once.** What the user says waits here until the agent takes it. A `take` `{lease, call, lines: [{seq, text, by?, spoken?, interrupted?,
at}], ended?}` leases all of it to one consumer for 5 s. The consumer acknowledges the lease first and shows the words to the agent only
after `ok`. Without that they go back and the next one gets them; on 409 it drops them. While a
lease is out nobody else gets words, so they stay in order. (A consumer that is killed between the two loses what it had.) The consumers:

- **the four tools**, each answer of which ends with what the user said since;
- **the `PostToolUse` hook** in the middle of other work, for the agents whose hook can hand over context (Claude Code, Codex, Gemini CLI, Cursor, Copilot CLI):
  `POST /api/x/v1/agent/hook` with `live: true` answers `live: <take>`. A subagent's tools don't take any;
- **the wake hook** once Claude Code's turn has ended: `GET /api/x/v1/agent/wake?pid=&wait=&live=1&session=&waiter=` (`first=1` on a hook's first request; `live=only`: nothing but the call) answers `state: "live"` with
  `take`, or `open` with `live: true` while the call is open. An agent at work gets its words this way only when nothing took them for 15 s.

A hook belongs to the call when the same process started it and the `Orbit mcp` that opened the call; when that can't be seen, when it is the only hook
session of the same agent in the same folder. In doubt the words wait for a tool: another session never gets them.

**The tools.** `live_call` (topic, opening, reason, options) waits up to 4 min for the user to pick up, and within that up to 90 s more for their first
words (45 s for an invitation). `call_say` (call_id, text, wait 0–240 s, default 0, options), `call_listen` (call_id, wait, default 60 s), `call_end` (call_id, closing).
They tell the agent whether its lines are read aloud or it may write normally, to keep working between lines, to take
what the user says as new direction, to confirm before anything destructive, and that words approve no permission prompt.

### 71.5 Older apps and the iPhone

An app that doesn't know `live` shows the opening as an ordinary agent's call and question. Its answer becomes the user's first line, the call goes on
as text, and the agent is told `limited`: this app shows no further lines, so it should use `ask` and `notify`. The
dashboard can still take part. In quiet hours such a phone isn't invited.

**The iPhone app has no live call screen yet** and is such an app ([IOS-PARITY.md](IOS-PARITY.md)).

### 71.6 On the Android phone

- **The screen** (`agent/LiveCallActivity`): *Answer*, *Text instead*, *Decline*; then the transcript, what the agent does now, its options as buttons,
  *Mute*, *Speaker*, *Type*, *Text only* and *Hang up*. On a securely locked phone it shows who calls and the topic only;
  answering, reading and writing wait for the unlock.
- **Listening**: from *Answer* (or *Talk* in a text chat) until the call ends, is muted or becomes text. A pause ends a sentence and sends it, without a tap. Android's on-device recognizer writes it
  down; a phone without one sends the sound of each sentence to the call's PC (`speech`). Never a cloud recognizer. With neither, or
  without the microphone permission, the call is text and says why.
- **Speaking over the agent** stops its voice. What the microphone hears of that voice is filtered out by comparing the words
  (`LiveCallHearing.kt`), so words of the user that repeat what the voice just said can be dropped too. Where the PC writes the speech down, the voice stops only once the sentence is read.
- **The voice** follows 40.1: an installed voice that needs no internet, on a headset or the earpiece, or the speaker. With *Read questions aloud* off the
  lines aren't spoken, and listening goes on.
- **The service** (`agent/LiveCallService`, type `microphone`) starts from the visible call screen only, so that the voice can go on with the screen off. Its notification has *Hang up* and *Mute*.
  It stops when the call ends or becomes text. When Android refuses it, the call goes on as text. A phone call pauses the voice.
- Another agent's ordinary call is a quiet notification during a live call.

As built: the rules above are covered by unit tests and a test with the real `orbit` program and a pretend phone. The Android screen, voice and service haven't run on a real phone yet.
