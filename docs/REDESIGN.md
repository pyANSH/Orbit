# Orbithread 3 — rethink plan

Status: plan only, nothing implemented yet. Written 2026-11-03.

## 1. Where Orbithread is today

Orbithread 2.x works and does a lot: ~40k lines of Go, ~22k Kotlin, a 4.5k-line vanilla JS dashboard, ~240 listed
features (`docs/FEATURES.md`), three transports (Tailscale, home network TLS, Bluetooth RFCOMM), 13 per-device
permission switches, 3 widgets, 3 QS tiles, a watch app + tile, and a phone home screen that stacks search, a
notification strip, Quick, Scenes and Devices above a 4-tab bar.

From a user's point of view that is the problem:

- **Too many concepts on the first screen.** Quick, Scenes, pinned actions, learned top-3 actions, search,
  notifications, devices, and the bottom bar all compete. A new user can't tell what Orbithread *is* in 3 seconds.
- **Flat and static.** The design brief is "nothing decorative, 120–160 ms motion only". It looks tidy but
  lifeless; state changes (device comes online, starts charging, shuts down) are text changes, not moments.
- **Setup is heavy.** Tailscale account required, then a long permission checklist per phone, Unrestricted
  battery, restricted settings, auto-launch, notification access, etc. — before anything feels good.
- **Polling, not live.** Phone refreshes every 10 s; actions feel "sent" rather than "done".
- **Calls feel scattered.** There are three surfaces for one call (native popup, toast fallback, dashboard bar).

The goal of Orbithread 3 is not more features. It is **the same core, fewer concepts, live state, and motion that
explains what is happening.**

## 2. Product principles

1. **Glance, tap, done.** Every device's state is readable at a glance; the common action is one tap; anything
   else is one tap deeper. No menus to hunt in.
2. **One object per thing.** A device is one tile that becomes its own control surface. A call is one island that
   morphs through its states. No duplicate popups/toasts/bars for the same thing.
3. **Motion is information.** Every animation answers "what just happened?" (sent, done, failed, moving, waiting).
   No decorative loops. Reduced-motion users get instant state changes with the same meaning.
4. **Optimistic and live.** UI reacts on touch, the server confirms over a live stream, and the UI reconciles.
5. **Off by default, discoverable when needed.** Optional modules (calls, notifications, remote control) are
   off until the user turns them on, and only then ask for their permissions.
6. **Small and auditable.** It's going open source: a contributor should understand the app in an afternoon.

## 3. Scope: keep, merge, park

Nothing new unless it removes friction. Parked items stay in git history / a `labs` flag, not in the default UI.

**Core (always on)**
- Devices with live status: online, battery, charging, network.
- Power: wake, lock, sleep, screen off, restart, shut down (+ Undo), sign out/hibernate (hold).
- Media + volume per device, one now-playing player.
- Ring / find any device.
- Send: clipboard, link, file (share sheet, drag & drop).

**Modules (off until enabled, each with its own one-screen setup)**
- **Calls** (rethought, see §6) — absorbs SMS reply.
- **Notifications** mirror — SMS threads become an expanded SMS notification, not a separate tab.
- **Remote** — trackpad + keyboard, screen view as an option inside it.

**Merge**
- Quick + Scenes + pinned actions + learned top-3 → **Shortcuts**: one list of pinned actions, an action can be a
  single command or a sequence. Learned ordering stays invisible (it just picks each tile's primary action).
- 3 widgets → **1 resizable widget** (small = one device's ring + primary action, large = all devices).
- 3 QS tiles + app shortcuts → keep only *Send clipboard* tile and the shortcuts generated from Shortcuts.
- 13 permission switches → **3 trust levels per device**: *Full*, *Control only* (no clipboard/files/calls/
  notifications), *Ask every time*. Screen control always asks unless "always allow".
- Messages tab + Calls tab on phone → gone. Send lives on each device; calls live in the island.

**Park (labs or removed from default build)**
- Contacts A–Z browser and recents list (dial through search/palette instead).
- Walk-away lock, charge-limit reminders, left-behind alerts, last-seen location map, power-saver plan switching.
- Remote mic over VB-CABLE, screen quality monitor overlay.
- Bluetooth RFCOMM *data* transport.
- ~~Wear OS app → tile only~~ — superseded: Wear OS dropped entirely (§9.6).

Decision needed: see §9.

## 4. Experience design

### 4.1 Signature: the orbit ring

Each device is drawn as a glyph inside a ring.

- Ring arc = battery level, colored by level; AC devices show a full thin ring.
- Online = ring is lit; offline = dimmed ring on a dashed track + "seen 2 h ago" (readable without colour).
- Charging = a small dot orbits the ring (slow, 4 s period; static bolt with reduced motion). On Home the dot runs
  one lap when charging starts and a bolt chip stays on the ring: nothing loops while Home just sits there.
- Busy (action in flight) = ring sweeps; done = ring flashes and settles; error = shake + red tick.
- Wake = ring "ignites" from the bottom as the device comes online.
- Shut down = ring drains and dims.

One component, same on PC, phone and widget. It replaces the separate dot, battery bar, spinner and
✓/✕ states of v2.

### 4.2 Phone app — two screens

```
Home (Overview look)                   Device (shared-element expand from the ring)
┌──────────────────────────────┐       ┌──────────────────────────────┐
│ ⌕              ▦  ✦  ✎  ⚙   │       │ ←        Desk PC          ⋯   │
│ Good morning                 │       │          ( ◯ big ring )       │
│ Wednesday, 9 December        │       │      Ethernet · 6 ms · AC    │
│ (● Laptop is offline  ›)     │       │                              │
│ At a glance                  │       │  [ Lock ][ Sleep ][ Screen ] │
│ ┌───────────┐┌───────────┐   │       │  ─── volume ──────●─────     │
│ │3 of 4  ◔  ││12%  Buds ◔│   │       │  ▶ Now playing card           │
│ └───────────┘└───────────┘   │       │  [ Send ][ Ring ][ Remote ]  │
│ Needs you · Main PC ·        │       │                              │
│ Shortcuts · Devices ·        │       │  ◁ slide to shut down ▷       │
│ Agents · Notes  (one page)   │       │    restart in menu            │
│ ┌──────────────────────────┐ │       └──────────────────────────────┘
│ │ ♪ Desk PC · Song   ⏮ ⏯ ⏭│ │  ← floating mini player, morphs into full player
│ └──────────────────────────┘ │
└──────────────────────────────┘
```

- **Home** (5.0): one scrolling page of sections, how things are first, what to do second, the devices third. The
  greeting always comes first, then whatever is urgent (calls, consent, banners, pairing, a connection problem),
  then the sections in the user's order: **At a glance** (devices online, the lowest battery, what needs you, unread
  agent messages; each number leads to what it counts), **Needs you**, **Main PC** (its big buttons), **Shortcuts**,
  **Devices**, **Agents** (the two newest messages) and **Notes** (the three changed last). Six **looks** start
  the page off, each with its own order, styles, corners and surfaces: Overview (default: filled panels, numbers
  first), Focus (big greeting, only what needs you and the PC), Board (outlined tiles on two columns), Console (flat,
  dense, hairlines, tabular numbers), Rings (the devices around Orbithread on top) and Cards (a card per device, as in
  4.x). **Customise** (the ▦ icon in Home's bar, or Settings → Appearance → Home look) picks a look, reorders the
  sections by drag (or Move up / Move down for TalkBack), switches each on or off, picks each section's style
  (greeting: large / title / compact; glance: tiles / row; PC: card / compact; shortcuts: chips / grid / list;
  devices: list / cards / rings / batteries / one line) and one of six accents, which colours the whole app's
  online / charging / selected colour; ok, warn, bad and danger never change. Stored as one JSON value
  (`home_layout`, HomeLayout.kt) that is read whatever it holds. Rings carry the battery arc, a bolt chip while
  charging, a dashed track offline and a count badge. Accessories are listed after the rest. No tab bar. Pull down
  → search/palette ("lock laptop", "call mom"). The page settles in once per start (40 ms stagger, arcs draw to
  their value).
- **iPhone Home** (5.0): the same page, looks, styles, accents and stored JSON (`home_layout` in UserDefaults,
  Core/HomeLayout.swift, the same tests). iOS's own ways where it has them: Customise is a full-height sheet whose
  sections reorder with the list's handles (and VoiceOver's Move up / Move down), a hold on a device opens its
  actions as a context menu, pull down refreshes. Shortcuts are the PCs' scenes (no pinned actions or Focus on
  iPhone), Notes is one "Open Notes" row (notes live on the PCs; Home doesn't fetch them) and the accent colours Home
  only.
- **Long-press a device** → radial action menu around the ring (4–6 actions, haptic ticks, drag-to-select or tap).
  Accessible alternative: TalkBack custom actions. A tip under the devices says so until the first long-press.
- **Device view**: control deck. Big targets, real sliders, slide-to-shut-down with Undo snackbar, `⋯` for rename/
  hide/trust level/remove.
- **Settings**: one sheet from the header: This phone, Paired devices, Modules (Calls, Notifications, Remote),
  Appearance, About.
- **Onboarding**: 3 screens max — welcome (animated rings), scan QR on PC, done. Module permissions are asked
  only when a module is switched on.

### 4.3 PC — tray flyout first

- **Left-click tray** → flyout above the tray (like Windows quick settings): this PC header, device rings in a
  row/grid, Shortcuts, mini player. Click a ring → device view slides in inside the flyout. This is the main UI.
- **Full window** = the same app at larger width (two columns, notification panel if enabled).
- Ctrl+K palette, 1–9 shortcuts, Win+Alt+O hotkey stay.
- Call island is a separate native window (see §6).

### 4.4 Motion system

Defined once as tokens, implemented on both platforms:

| token | use | web (CSS `linear()` spring / ms) | Compose |
|---|---|---|---|
| `snappy` | press, toggle, chip | ~180 ms, no overshoot | `spring(dampingRatio=1, stiffness=Medium)` |
| `smooth` | expand tile → device, sheets | ~320 ms, slight overshoot | `spring(0.85, MediumLow)` |
| `bouncy` | success tick, ring ignite | ~450 ms | `spring(0.6, Low)` |
| `ambient` | charging orbit dot | 4 s linear loop | `infiniteRepeatable` |

- Shared-element transitions: tile → device view (Compose `SharedTransitionLayout`, web View Transitions API —
  WebView2 is Chromium so it's available).
- List reorders animate (FLIP / `animateItem`), new devices fade + scale in.
- Every interactive press scales 0.97 with `snappy`; haptics on Android for confirm, success, error, radial ticks.
- `prefers-reduced-motion` / Android "remove animations": crossfade only, no loops, no overshoot.
- Performance budget: 60 fps on a mid-range phone, flyout opens < 100 ms, idle CPU ~0 (ambient loops pause
  when hidden).

### 4.5 Visual refresh

Keep Geist, keep dark-first and the zinc base, but allow depth: layered surfaces (bg → panel → raised), soft
large-radius cards (20 dp tiles), subtle glass on the flyout and mini player (Mica/Acrylic on Windows 11),
one accent color for "live" (online/charging), status colors only for battery/errors. `docs/DESIGN.md` gets
rewritten against these tokens; tokens move to one `design/tokens.json` that generates CSS variables and a
Compose theme file so the two never drift.

## 5. Architecture changes (only what the UX needs)

1. **Live event stream.** Agent exposes `GET /api/events` (SSE; WebSocket later if needed). Clients subscribe
   while visible; background phone keeps the existing long-poll. Device state, action results, call state,
   now-playing all flow through it. This is what makes motion truthful.
2. **Action lifecycle.** Every action gets an id and emits `pending → done | failed(reason)` on the stream.
   UI shows optimistic state on tap, confirms on `done`, rolls back with a shake on `failed`.
3. **Capability model.** Each device advertises capabilities (`power`, `media`, `ring`, `remote`, `calls`, …);
   UI renders only what exists. Modules map to capabilities and are toggled in one place.
4. **Transports.** Default: Tailscale (as today) **or** direct LAN with QR pairing + pinned key + mDNS discovery
   (the home-network path exists already; it would become a first-class default instead of an opt-in fallback).
   Drop RFCOMM data. See decision §9.1.
5. **PC UI rewrite.** Replace the 4.5k-line `app.js` with a small component framework compiled to static files and
   still `go:embed`-ed (recommendation: Svelte 5 — tiny output, built-in `flip`/`spring`/transitions; TypeScript).
   Go agent stays; remove endpoints that only parked features use.
6. **Android UI rewrite** of `ui/` on Compose with Material 3 motion APIs; data layer (`OrbitRepository`,
   shared module) kept and pointed at the event stream. Glance widget rebuilt as one widget.
7. **Trim permissions code** to the 3 trust levels; keep the security properties (per-device tokens, Tailscale
   identity or pinned key, consent for screen control, no secrets in logs).

## 6. Calls, rethought

The call always stays on the phone; the PC shows the call and controls it. "Fluid" means: **show one surface
that morphs through the call.**

### 6.1 One call island

A single floating pill (PC: native topmost window, top-center, no focus steal; phone: `Notification.CallStyle`
for the second phone / a compact in-app banner). It morphs, it never closes and reopens:

```
ringing      ( ◯ Mom · S24 )   [ Decline ]  [ Answer on phone ]   avatar ring pulses
answering    ( ◯ Mom )   ◌ answering on the phone…                ring sweeps
active       ( ◯ Mom  02:14 · on phone ) [ end ]                  compact, can be hidden
ended        ( Mom · 4:02 )  fades out after 2 s, [ Call back ] [ Text ]
```

Hover/click expands it (keypad, text reply); otherwise it stays a pill.

### 6.2 Media during calls

- Media on every PC pauses when a call starts and **resumes** when it ends (only what Orbithread paused).

### 6.3 Outgoing and messages

- Dial from the palette (`call mom`), from the island's "Call back", or by clicking any `tel:` link: register
  Orbithread as the Windows `tel:` handler (small, high value — the one addition in this plan). The call starts on the
  phone.
- SMS: incoming SMS notification expands to the thread with an inline reply; no separate Messages screen.

### 6.4 Engineering

- One explicit call state machine in the agent (`ringing, answering, active, ended`), single owner goroutine, all
  transitions emitted on the event stream. The island and dashboard only render it.
- A fake phone in tests to drive every transition, including the phone hanging up while answering.
- Measure: ring → island visible (< 300 ms), answer tap → caller connected (< 1 s).

## 7. Phases

| # | Phase | Output |
|---|---|---|
| 0 | Decide scope + design | Answers to §9, `design/tokens.json`, an HTML motion prototype of ring, tile → device, call island |
| 1 | Foundation | Event stream, action lifecycle, capabilities, trust levels, tokens pipeline; parked features behind `labs` |
| 2 | PC UI | Svelte flyout + window, device view, palette, mini player |
| 3 | Phone UI | Home grid, device view, radial menu, shared transitions, settings sheet, 3-step onboarding, one widget |
| 4 | Calls | State machine, call island (PC + phone), `tel:` handler |
| 5 | Modules | Notifications (with SMS in it), Remote; enable-time permission flows |
| 6 | Open source release | Cleanup, README with GIFs, CONTRIBUTING, CI builds, release signing out of the repo, large demo media out of git |

Each phase ships a usable build; v2 features not yet ported keep working until their phase lands or are parked.

## 8. Open-source hygiene (phase 6, noted now)

- `LICENSE` choice, `CONTRIBUTING.md`, issue templates, architecture overview (one page).
- CI: Go tests, Android unit tests, web tests, reproducible `build.sh`.
- Signing keys and update keys never in the repo; document how forks sign their own builds.
- `demo/` audio/video (~30 MB of wav/mp4) out of git → release assets.

## 9. Decisions (2026-11-04)

1. **Connection**: Tailscale stays the recommended path; the home-network transport turns on automatically when a
   PC has no Tailscale (`lanAuto`, docs/V3-API.md 5). Bluetooth data transport is parked.
2. **Park list** approved, **except left-behind alerts** — they stay (part of Find).
3. **PC UI**: Svelte 5 + TypeScript, built to static files and embedded in `Orbithread.exe`.
4. **Screen view/control**: experimental flag `labs.screen`, off by default.
5. **Antivirus / transparency** is a release requirement: see `docs/TRANSPARENCY.md` (no packers, no obfuscation,
   no hidden process tricks, every system change visible and reversible, readable version info, published hashes).
6. **Wear OS dropped** (2026-11-04): Orbithread is phone + PC only. No watch app, tile or `Orbithread-watch.apk`; the Data
   Layer protocol (PROTOCOL 7, 13) is removed. A watch paired over Bluetooth shows up as a generic accessory.
7. **All Bluetooth devices of a PC** (2026-11-04): a PC lists every Bluetooth device paired with it (connected or not)
   as accessories after it, like a phone's; connected headphones/earbuds/speakers can be rung on their own output;
   PCs keep no left-behind alert (the phone keeps its own). Contract: docs/V3-API.md 8.

Contracts the workstreams share: `docs/V3-API.md` (API/events), `design/tokens.json` (+ `design/gen-tokens.mjs`).
