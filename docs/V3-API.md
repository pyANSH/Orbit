# Orbithread 3 — API contract between agent, dashboard and phone

This is the shared contract the v3 workstreams build against (plan: `docs/REDESIGN.md`). Everything in
`docs/PROTOCOL.md` keeps working unless this file says otherwise; v3 only **adds**. When a workstream needs to
change something here, it edits this file in the same change.

## 1. Live event stream — `GET /api/events`

- Auth: same as `GET /api/devices` (paired device token or the dashboard session). Implemented in
  `agent/internal/server/events.go`.
- Server-Sent Events, `Content-Type: text/event-stream`, a `: keep-alive` comment every 20 s, no write timeout.
- First event is always `hello` with a snapshot; afterwards only changes. A client that reconnects gets a fresh
  `hello` — clients never need to replay.
- A slow client drops its oldest events; correctness comes from `hello` + full-object events (no deltas).
- Go: `s.events.Publish(type, data)` (everyone), `s.events.PublishLocal(type, data)` (dashboard session only),
  `s.events.PublishPerm(type, perm, data)` (devices with perm = allow, and the session); per-subscriber data with
  `s.events.publishWith(type, func(sub *eventSub) (any, bool))` (`sub.peer`, `sub.local()`). Features add to the
  snapshot with `snapshotParts = append(snapshotParts, func(s *Server, r *http.Request, snap map[string]any) {...})`
  in `init()`. Device changes: call `s.devicesChanged()` (coalesced + diffed in `v3_devices.go`).
- Phone: subscribes while the app or a call surface is visible; the background service keeps the existing inbox
  long-poll. Web: `EventSource('/api/events')` (cookie session), reconnect with back-off 1 → 2 → 5 → 10 s.

| event | data | when |
|---|---|---|
| `hello` | `{devices:[Device], calls:[Call], config:{labs, modules, lanPrompt?}, now:RFC3339}` (keys only present when the feature registered a part) | on connect |
| `devices` | `{devices:[Device]}` — the full list, same shape as `GET /api/devices` (`trust` only to the session; `location` only to the session and devices with the `location` permission, PROTOCOL 19.5) | any device field changed (online, battery, network, media, pending, volume…), coalesced to ≤ 4/s; timestamps, latency and a playing track's position alone don't count |
| `action` | `Action` (section 2) | each action state change |
| `call` | `Call` (section 4) | each call state change |
| `calls` | `{calls:[Call]}` | a call appeared or disappeared |
| `notify` | `FeedItem` (PROTOCOL 13) | new mirrored notification (only to subscribers with the notify permission; a phone or tablet gets only its own) |
| `config` | `{labs:{screen:bool}, modules:{calls:bool, notifications:bool, remote:bool}, lanPrompt?:true, island:{…}, sync:{media, dnd, at?}}` (`island`/`sync`: docs/SYNC.md 1) | settings changed, or `lanPrompt` flipped (section 5) |
| `ack` | `{device, of:"ring"\|"clipboard", id?, at}` (`at` = unix ms it arrived) | a paired phone confirmed it rang or got the clipboard this PC sent it (PROTOCOL 50); to this PC’s dashboard only |

## 2. Action lifecycle

`POST /api/devices/{id}/action` and `POST /api/action` accept an optional `actionId` (client generated, ≤ 64
chars `[A-Za-z0-9_-]`). Responses are unchanged. **Retries are safe**: the same caller + path + `actionId` within
2 min runs once — a retry waits for the first (≤ 30 s) or gets its answer replayed (`v3_dedupe.go`; the phone-link
server does the same). Clients retry once on connection reset / abort / EOF, never on an HTTP error.
In addition the agent publishes:

```json
{"actionId":"a1b2","device":"<deviceId>","action":"lock","state":"pending|done|failed","message":"Laptop locked","error":"…","undoUntil":"RFC3339?"}
```

- `pending` when accepted (after the permission check — a refusal is only the HTTP 403), `done`/`failed` when it
  was answered (relayed actions: the target's answer; the target agent gets the same `actionId`). `done` means
  started: lock/sleep/shutdown run 300 ms after the answer, and if that fails a second `failed` follows.
- Published for every action; `actionId` is omitted when the client sent none. A malformed id → `400`.
- Shutdown/restart keep the v2 10 s delay; `undoUntil` says until when `cancel` undoes it.
- UI rule: optimistic on tap → ring sweep; `done` → success animation; `failed` → shake + message.

## 3. Device additions

`Device` (PROTOCOL 3) gets:

- `caps: [string]` — what this device can do, so UIs render only that:
  `power` (lock/sleep/shutdown/restart/signout/hibernate/screen_off), `wake`, `media`, `volume`, `ring`,
  `send` (clipboard/link/file), `remote` (trackpad+keyboard), `screen` (only when labs.screen is on), `calls`
  (phone with telephony that this PC can relay), `notify`.
  As built: `send` = paired agents and phones (not this PC); `media`/`volume` on a phone only while it reports
  media; `remote` needs `modules.remote` **and** `labs.screen`, since trackpad + keyboard ride the screen session
  (PROTOCOL 19.6: input needs an open stream) — until that changes, Remote is effectively a lab too; `calls` and
  `notify` need their module on. Another agent's `screen`/`remote` also need *its* labs.screen (its `screen` action).
- `trust: "everything" | "full" | "control" | "ask" | "custom"` — the paired device's trust level (only on paired devices, local
  session).
- `dnd: bool`, `dndSettable?: true`, `dndFollowing?: string` — Do Not Disturb (docs/SYNC.md 4). Caps `dnd` = Orbithread can switch it there
  (`POST /api/devices/{id}/dnd {"on":bool}`, local session; phones get a `dnd_set` message). Windows PCs: read-only.
- `off?: true` (5.x) — Orbithread was turned off on that device (PROTOCOL 11.1): `online` is false and it is not an error;
  UIs show "Off" where they show "Seen … ago". Left out otherwise, so an older UI just shows it offline.
- `primary: string` — the action id the tile shows as its one button (server picks: offline+wake → `wake`,
  media playing → `play_pause`, PC → `lock`, phone/accessory → `ring`; learned usage may override).
  Accessories get `caps:["ring"]` + `primary:"ring"` only when they can ring now (section 8), else `caps:[]` and no
  `primary` (no button).

## 4. Calls (v3)

`Call`:

```json
{"phoneId":"…","phoneName":"S24","callId":"…","name":"Mom","number":"+91…","incoming":true,
 "state":"ringing|answering|active|ended","since":"RFC3339"}
```

`callId`, `name` and `number` are optional. The call always stays on the phone; a PC shows the call and
controls it.

- States: `ringing` → (`answering` → `active`) or `ended`. `answering`: the answer command was sent from a PC and
  the agent waits for the phone's offhook; `active`: the call is live on the phone. `ended` is published once (with
  duration in `since`→now), then the call disappears from `calls`.
  Implemented in `agent/internal/server/call_state.go` (one owner: the call lock; every change → `call`).
- `POST /api/calls/{phoneId}/answer` (no body) answers on the phone; the audio stays there. `/decline`, `/hangup`
  and `/dial {"number"}` work the same way (a dialled call starts on the phone).
- `GET /api/calls?v=3` → `{"calls":[Call]}` (plain `GET /api/calls` keeps the v2 rows). `call`, `calls` and the
  `hello` part `calls` go only to the local session and PCs with the telephony permission (like `GET /api/calls`).
  All call routes answer `403 {"error":"module off"}` while `modules.calls` is off.
- Media: when a call is answered or placed (not while it rings) each PC pauses its media session if it is playing,
  and when the last call ends resumes it — only if it is still the same app, paused.
- Windows `tel:` links: `Orbit.exe dial <tel-uri>` → opens the call island with the number, Call button (never
  dials without a click). Install offers Orbithread for `tel:`/`callto:` in Default apps (`platform.RegisterTelHandler`,
  HKCU ProgID `Orbit.tel` + RegisteredApplications); it never sets itself as the default.

## 5. Config additions — `GET/PUT /api/config`

```json
{"labs":{"screen":false},
 "modules":{"calls":false,"notifications":false,"remote":true},
 "lanAuto":true,
 "island":{"media":true,"thisPc":true,"snoozeUntil":null,"snoozedDevices":[],"pos":null},
 "sync":{"media":false,"dnd":false}}
```

`island` and `sync`: docs/SYNC.md 1 (media island, cross-device media / Do Not Disturb sync).

- `featuresOff` (v5.x, `[]string`, left out when empty): features turned off in Settings → Features that have no
  switch of their own (PROTOCOL 48.5). `GET /api/features` lists every feature with `on`; `PUT /api/features
  {"id","on"}` turns one on or off (local only). The `config` event (and `hello.config`) carries `"offFeatures":[ids]`,
  every feature off now, whichever switch holds it.
- `privacy.off` (v5.x, `true` or left out): Orbithread turned off until turned on (PROTOCOL 48.2). The `config` event
  carries `"paused":true` while paused or off and `"orbitOff":true` while off.

- `labs.screen` (default **false**): screen view/control routes answer `404` and `screen` is never in `caps`
  while off. Existing users who used screen sharing are **not** migrated on — it's explicit opt-in.
- `modules.*`: hide the module from UIs and refuse its routes with `403 {"error":"module off"}` when off.
  Migration: a v2 config that had the feature in use turns the module on once.
- `modules` as built: `calls` gates `/api/calls*`, `/api/contacts/*`; `notifications` gates `/api/notifications*`;
  `/api/sms/*` is open while either is on. Phone messages of a module that is off (`notification*`, `call`,
  `contacts_sync`, `sms*`) are accepted and dropped. Migration: a v2 config with a paired phone gets `calls` (unless
  its old `callReady` switch was off) and `notifications` (if `notify`); `remote` on. In-memory configs (demo, tests) start all on.
- `labs.screen` 404 comes after authentication (unpaired callers still get 401/403). `/api/screen/*`,
  `/api/devices/{id}/screen/*` and the `screen` action are all covered.
- `lanAuto`: when this PC has no Tailscale, the home-network transport turns on automatically (still pinned key,
  TLS 1.3, trusted networks only — with no trusted network nothing happens); with Tailscale it stays as configured.
- **lanAuto never raises the Windows firewall UAC prompt by itself.** While it wants the transport and the firewall
  rule isn't allowed yet, the `config` event (and `hello.config`) carries `"lanPrompt": true` and
  `GET /api/connections` shows `lan: {"auto": true, "prompt": true, "error": "waiting for you to allow Orbithread on
  this network"}`. The dashboard shows *"Allow Orbithread on your home network?"*; its button calls
  `POST /api/connections/lan/allow` (local) → `{"ok":true}`, which stores `lan.allowed: true` and starts the
  transport (Windows asks for the firewall rule now). `lanPrompt` then goes false (another `config` event).
  Switching the transport on by hand (`lan.enabled`) prompts as before.

## 6. Trust levels

`PATCH /api/paired/{id} {"trust":"everything"|"full"|"control"|"ask"}` maps onto the v2 per-permission table:

- `everything`: every permission allowed, nothing asks — screen view/control, commands, mic, listen, approve, home
  and run_saved included (relay stays denied for phones, where it means nothing). A table reads as `everything`
  only when every permission is allow, run_saved too; permissions added in later versions join it as allow.
- `full`: everything allowed except screen view/control, which still ask (unless "always allow" was given).
- `control`: power, media, ring, wake, scenes/shortcuts, relay allowed; clipboard, files, notify, telephony,
  location denied; screen asks.
- `ask`: every permission = ask.

A v2 table that doesn't match one level shows as `custom` (read-only label; picking a level replaces it).

As built: `relay` follows the device kind in `full` and `control` (PCs allow, phones deny — it means nothing for a
phone), so a default phone reads `full`. Screen view/control at `allow` ("Always allow") keep `full`/`control`.
`GET /api/paired` adds `trust` per device and `"trust":["everything","full","control","ask"]`; `PATCH` takes `trust` and `perms`
together (perms applied after the level). Go: `auth.TrustPerms(level, kind)`, `auth.TrustOf(perms, kind)`.

## 7. Shortcuts

Scenes and Quick merge into Shortcuts. `GET/PUT /api/scenes` stays the storage; a Shortcut is a scene with one or
more steps. Quick pins become the shortcut order. No new endpoints.

## 8. Bluetooth accessories of PCs (2026-11-04)

A PC lists **every** Bluetooth device paired with it (connected or not) in `Status.accessories`, so they reach every
client as accessory devices after their host, like a phone's (details: PROTOCOL 12, "PC accessories"). Wear OS is
dropped (docs/REDESIGN.md 9.6): a watch is a plain accessory (`kind:"watch"`, no ring).

Accessory `Device` (one row of `GET /api/devices` / the `devices` event), e.g. headphones on this PC and a
controller that dropped from a laptop:

```json
{"id":"acc:bt:F8DF15A1B2C3","name":"WH-1000XM5","kind":"headphones","source":"accessory","agent":false,
 "parentId":"<agentId>","connected":true,"online":true,"battery":{"level":70},"lastConnected":"RFC3339",
 "actions":["ring","ring_stop"],"caps":["ring"],"primary":"ring","hidden":false,"updatedAt":"RFC3339"}
{"id":"acc:bt:3C000000A1F2","name":"Xbox Wireless Controller","kind":"controller","source":"accessory",
 "parentId":"<laptopId>","connected":false,"online":false,"lastConnected":"RFC3339",
 "location":{"lat":12.97,"lon":77.64,"accuracyM":40,"time":"RFC3339","source":"disconnect"},
 "actions":[],"caps":[],"hidden":false,"updatedAt":"RFC3339"}
```

- `kind`: `headphones | earbuds | speaker | mouse | keyboard | controller | phone | watch | tag | other` (new: `tag`,
  `phone` for someone else's phone; the user's own Orbithread phones are never listed as accessories).
- `battery` only while connected; `online` = host online && connected; `lastConnected` always when known;
  `location` only while disconnected and only from a laptop with location on (where it was when it dropped).
- `ring` / `caps:["ring"]` only for a connected accessory with an audio output on its PC (headphones, earbuds,
  speakers). The PC then plays a find tone on that device's own output (not the default speaker), ramping up, ≤ 30 s,
  until `ring_stop`. Mice, keyboards, controllers, tags, disconnected devices: no ring, no `primary`.
- Actions: `POST /api/devices/acc:bt:…/action {"action":"ring"|"ring_stop","actionId"?}` on **any** agent — the same
  call as for a phone's accessory. Its own PC answers `200` (`"Ringing WH-1000XM5"`) or `409` when it can't play there;
  other agents relay it as the `ring` Msg re-targeted to the parent agent (PROTOCOL 10), answering `200` at once.
  The `action` event follows the usual lifecycle.
- `Accessory.ring` (Status/Report wire, optional bool): "the host can ring it now". Agents only offer ring for an
  agent's accessories that set it; for a phone's accessories `ring:true` adds ring to kinds other than
  earbuds/headphones (e.g. a speaker).
- **Tags of a phone** (docs/PHONE-LINK.md 5, v3.1). A plain Bluetooth tag is a phone accessory `kind:"tag"` with
  `ring:true` while the phone has it connected → `caps:["ring"]`, `primary:"ring"`, relayed to the phone like an
  earbud ring. A Find Hub tag is `{"id":"fh:<8 hex>","kind":"tag","source":"findhub","connected":false}` in the
  Report → Device (`source` stays `"accessory"`) with `caps:["findhub"]`, `primary:"find"`, no actions. `find` is
  not an agent action: the phone opens the Find Hub app, the dashboard opens `https://www.google.com/android/find`
  (`POST /api/app/open`). Meta line "In Find Hub", static ring, no battery, no map.
- No left-behind for PC accessories. UIs: tile after the host with kind icon, battery while connected, meta line
  "With Desk PC" / "Last connected 10:42 · this PC" (host name on other devices), a map link when `location` is set,
  ring button with the ring animation when `caps` has `ring`.
